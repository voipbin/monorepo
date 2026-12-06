package config

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func Test_IsTranslateKeyConfigured(t *testing.T) {
	tests := []struct {
		name   string
		key    string
		expect bool
	}{
		{"set", "fake-key-for-test", true},
		{"empty", "", false},
		{"spaces", "   ", false},
		{"unresolved placeholder", "[[BIN_MANAGER__GOOGLE_API_KEY]]", false},
		{"placeholder with spaces", " [[BIN_MANAGER__GOOGLE_API_KEY]] ", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &Config{GoogleAPIKey: tt.key}
			if res := c.IsTranslateKeyConfigured(); res != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, res)
			}
		})
	}
}

func Test_Bootstrap_defaults(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	for _, env := range []string{"INTERPRET_TRANSLATE_MODEL", "INTERPRET_MAX_SESSIONS_PER_CUSTOMER", "GOOGLE_API_KEY", "REDIS_ADDRESS", "REDIS_DATABASE"} {
		t.Setenv(env, "")
	}

	cmd := &cobra.Command{Use: "test"}
	if err := Bootstrap(cmd); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	res := newConfigFromViper()
	if DefaultTranslateModel != "gemini-3.5-flash-lite" || DefaultMaxSessionsPerCustomer != 20 {
		t.Errorf("Wrong defaults. model: %s, max: %d", DefaultTranslateModel, DefaultMaxSessionsPerCustomer)
	}
	if res.TranslateModel != DefaultTranslateModel {
		t.Errorf("Wrong match. expect: %s, got: %s", DefaultTranslateModel, res.TranslateModel)
	}
	if res.MaxSessionsPerCustomer != DefaultMaxSessionsPerCustomer {
		t.Errorf("Wrong match. expect: %d, got: %d", DefaultMaxSessionsPerCustomer, res.MaxSessionsPerCustomer)
	}
	if res.IsTranslateKeyConfigured() {
		t.Errorf("Wrong match. an empty key must not be configured")
	}
	if res.RedisAddress != "127.0.0.1:6379" || res.RedisDatabase != 1 {
		t.Errorf("Wrong match. redis: %s/%d", res.RedisAddress, res.RedisDatabase)
	}
}

func Test_Bootstrap_env(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	t.Setenv("INTERPRET_TRANSLATE_MODEL", "test-model")
	t.Setenv("INTERPRET_MAX_SESSIONS_PER_CUSTOMER", "3")
	t.Setenv("GOOGLE_API_KEY", "fake-key-for-test")

	cmd := &cobra.Command{Use: "test"}
	if err := Bootstrap(cmd); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	res := newConfigFromViper()
	if res.TranslateModel != "test-model" || res.MaxSessionsPerCustomer != 3 || !res.IsTranslateKeyConfigured() {
		t.Errorf("Wrong match. got: model %s, max %d, key configured %v", res.TranslateModel, res.MaxSessionsPerCustomer, res.IsTranslateKeyConfigured())
	}

	// a non positive limit falls back to the default
	t.Setenv("INTERPRET_MAX_SESSIONS_PER_CUSTOMER", "0")
	if res := newConfigFromViper(); res.MaxSessionsPerCustomer != DefaultMaxSessionsPerCustomer {
		t.Errorf("Wrong match. expect: %d, got: %d", DefaultMaxSessionsPerCustomer, res.MaxSessionsPerCustomer)
	}
}
