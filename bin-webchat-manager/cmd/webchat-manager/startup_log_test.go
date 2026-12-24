package main

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	joonix "github.com/joonix/log"
	"github.com/sirupsen/logrus"

	"monorepo/bin-webchat-manager/internal/config"
	"monorepo/bin-webchat-manager/models/poppy"
)

// Test_logStartup checks the real joonix output of the startup log: no credential value of the
// config may appear in it, and every other setting appears under its flag name.
func Test_logStartup(t *testing.T) {
	// secrets are the Config fields that must never be logged.
	secrets := []string{
		"DatabaseDSN",
		"RabbitMQAddress",
		"RedisPassword",
	}

	// logged maps every other Config field to the key it is logged under.
	logged := map[string]string{
		"PrometheusEndpoint":      "prometheus_endpoint",
		"PrometheusListenAddress": "prometheus_listen_address",
		"RedisAddress":            "redis_address",
		"RedisDatabase":           "redis_database",
		"APIPublicBaseURL":        "api_public_base_url",
		"PoppyPublicBaseURL":      "poppy_public_base_url",
	}

	var cfg config.Config
	v := reflect.ValueOf(&cfg).Elem()
	typ := v.Type()

	if len(secrets)+len(logged) != typ.NumField() {
		t.Fatalf("secrets and logged must cover all %d Config fields, got %d and %d", typ.NumField(), len(secrets), len(logged))
	}

	isSecret := map[string]bool{}
	for _, name := range secrets {
		isSecret[name] = true
	}

	expected := map[string]any{}
	secretValues := []string{}
	nextInt := 1000
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		key, isLogged := logged[name]
		if isSecret[name] == isLogged {
			t.Fatalf("Config field %s must be in exactly one of secrets and logged", name)
		}

		var value any
		switch v.Field(i).Kind() {
		case reflect.String:
			s := "SENTINEL_" + name + "_END"
			v.Field(i).SetString(s)
			value = s
			if isSecret[name] {
				secretValues = append(secretValues, s)
			}
		case reflect.Int:
			nextInt++
			v.Field(i).SetInt(int64(nextInt))
			value = float64(nextInt)
		default:
			t.Fatalf("Config field %s has the unsupported kind %s", name, v.Field(i).Kind())
		}

		if isLogged {
			expected[key] = value
		}
	}

	var buf bytes.Buffer
	logger := logrus.New()
	logger.SetOutput(&buf)
	logger.SetFormatter(joonix.NewFormatter())

	logStartup(logger.WithField("func", "runDaemon"), &cfg)
	out := buf.String()

	for _, s := range secretValues {
		if strings.Contains(out, s) {
			t.Errorf("the startup log contains a secret value: %s", s)
		}
	}

	// the sentinel addresses can not carry issuers, so an error line follows the startup line
	got := map[string]any{}
	if err := json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &got); err != nil {
		t.Fatalf("the startup log is not a json line. err: %v", err)
	}

	for key, want := range expected {
		if got[key] != want {
			t.Errorf("the startup log key %s: expected %v, got %v", key, want, got[key])
		}
	}

	if msg, _ := got["message"].(string); !strings.HasPrefix(msg, "Starting webchat-manager") {
		t.Errorf("unexpected message: %v", got["message"])
	}

	// The call in runDaemon must use logStartup and must not log the config as one field again.
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("could not read main.go. err: %v", err)
	}
	if !regexp.MustCompile(`(?m)^\s*logStartup\(`).Match(src) {
		t.Errorf("main.go does not call logStartup")
	}
	if regexp.MustCompile(`WithField\(\s*"config"`).Match(src) {
		t.Errorf("main.go logs the config as one field")
	}
}

// Test_logStartup_poppyIssuerBase checks the address in effect and the error of an address that can
// not carry issuers. The error names the setting and does not repeat the value.
func Test_logStartup_poppyIssuerBase(t *testing.T) {
	tests := []struct {
		name          string
		api           string
		poppy         string
		expectBase    string
		expectSetting string
	}{
		{"api address", "https://api.example.invalid", "", "https://api.example.invalid", ""},
		{"poppy address", "https://api.example.invalid", "https://poppy.example.invalid", "https://poppy.example.invalid", ""},
		{"unusable poppy address has no fallback", "https://api.example.invalid", "http://poppy.example.invalid", "", "POPPY_PUBLIC_BASE_URL"},
		{"unusable api address", "http://api.example.invalid", "", "", "API_PUBLIC_BASE_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := logrus.New()
			logger.SetOutput(&buf)
			logger.SetFormatter(joonix.NewFormatter())

			logStartup(logger.WithField("func", "runDaemon"), &config.Config{APIPublicBaseURL: tt.api, PoppyPublicBaseURL: tt.poppy})
			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")

			got := map[string]any{}
			if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
				t.Fatalf("the startup log is not a json line. err: %v", err)
			}
			if got["poppy_issuer_base"] != tt.expectBase {
				t.Errorf("Wrong match. expect: %q, got: %v", tt.expectBase, got["poppy_issuer_base"])
			}

			if tt.expectSetting == "" {
				if len(lines) != 1 {
					t.Errorf("Wrong match. expect: no error log, got: %v", lines[1:])
				}
				return
			}
			if len(lines) != 2 || !strings.Contains(lines[1], "setting: "+tt.expectSetting) || strings.Contains(lines[1], "example.invalid") {
				t.Errorf("Wrong match. expect: one error naming %s, got: %v", tt.expectSetting, lines[1:])
			}
		})
	}
}

// Test_composePoppyPublicBaseURL checks that the address set in the stack can carry issuers.
func Test_composePoppyPublicBaseURL(t *testing.T) {
	src, err := os.ReadFile("../../komodo/docker-compose.yml")
	if err != nil {
		t.Fatalf("could not read the compose file. err: %v", err)
	}

	m := regexp.MustCompile(`(?m)^\s*- POPPY_PUBLIC_BASE_URL=(.*)$`).FindSubmatch(src)
	if m == nil {
		t.Fatalf("the compose file does not set POPPY_PUBLIC_BASE_URL")
	}
	if got := poppy.ParseIssuerBase(string(m[1])); got != "https://poppy.voipbin.net" {
		t.Errorf("Wrong match. expect: https://poppy.voipbin.net, got: %q", got)
	}
}

// Test_newPoppyHandlers checks that both handlers that build issuers take the address of Poppy.
func Test_newPoppyHandlers(t *testing.T) {
	poppyHandler, signinHandler := newPoppyHandlers(nil, nil, &config.Config{
		APIPublicBaseURL:   "https://api.example.invalid",
		PoppyPublicBaseURL: "https://poppy.example.invalid",
	})

	for name, h := range map[string]any{"poppy": poppyHandler, "sign-in": signinHandler} {
		if got := reflect.ValueOf(h).Elem().FieldByName("issuerBase").String(); got != "https://poppy.example.invalid" {
			t.Errorf("Wrong match. handler: %s, expect: https://poppy.example.invalid, got: %q", name, got)
		}
	}
}
