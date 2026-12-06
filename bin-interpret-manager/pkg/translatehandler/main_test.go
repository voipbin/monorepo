package translatehandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func Test_Translate(t *testing.T) {
	tests := []struct {
		name string

		key      string
		status   int
		response string

		expectRes string
		expectErr bool
	}{
		{name: "normal", key: "test-key", status: 200, response: `{"choices":[{"message":{"role":"assistant","content":"  Hola mundo \n"}}]}`, expectRes: "Hola mundo"},
		{name: "no key", key: " ", status: 200, response: `{}`, expectErr: true},
		{name: "status error", key: "test-key", status: 429, response: `{"error":"rate"}`, expectErr: true},
		{name: "no choice", key: "test-key", status: 200, response: `{"choices":[]}`, expectErr: true},
		{name: "empty content", key: "test-key", status: 200, response: `{"choices":[{"message":{"content":" "}}]}`, expectErr: true},
		{name: "broken json", key: "test-key", status: 200, response: `{`, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotReq chatRequest
			var gotAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAuth = r.Header.Get("Authorization")
				_ = json.NewDecoder(r.Body).Decode(&gotReq)
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.response))
			}))
			defer srv.Close()

			h := NewTranslateHandler(srv.URL+"/", "test-model", func() string { return tt.key })

			res, err := h.Translate(context.Background(), "Hello world", "en-US", "es-ES")
			if (err != nil) != tt.expectErr {
				t.Fatalf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
			}
			if res != tt.expectRes {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.expectRes, res)
			}

			if !tt.expectErr {
				if gotAuth != "Bearer "+tt.key {
					t.Errorf("Wrong authorization header: %q", gotAuth)
				}
				if gotReq.Model != "test-model" || gotReq.Temperature != 0 || len(gotReq.Messages) != 2 || gotReq.ReasoningEffort != "none" {
					t.Errorf("Wrong request: %+v", gotReq)
				}
				if !strings.Contains(gotReq.Messages[0].Content, "Spanish") || gotReq.Messages[1].Content != "Hello world" {
					t.Errorf("Wrong messages: %+v", gotReq.Messages)
				}
			}
		})
	}
}

func Test_Translate_reasoningEffortOnTheWire(t *testing.T) {
	var raw map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&raw)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()

	h := NewTranslateHandler(srv.URL, "test-model", func() string { return "k" })
	if _, err := h.Translate(context.Background(), "Hello", "en-US", "es-ES"); err != nil {
		t.Fatal(err)
	}
	if raw["reasoning_effort"] != "none" {
		t.Errorf("reasoning_effort = %v, want none", raw["reasoning_effort"])
	}
}

func Test_Translate_reasoningEffortByModel(t *testing.T) {
	tests := []struct {
		model string

		expectField  bool
		expectEffort string
	}{
		{"gemini-3.8-flash", true, "none"},
		{"gemini-3.1-flash-lite", true, "none"},
		{"gemini-3.5-flash-lite", false, ""},
		{"gemini-3.5-flash", true, "none"},
		{"gemini-3.5-flash-lite-preview", true, "none"},
		{"Gemini-3.5-Flash-Lite", true, "none"},
	}

	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			var raw map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewDecoder(r.Body).Decode(&raw)
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
			}))
			defer srv.Close()

			h := NewTranslateHandler(srv.URL, tt.model, func() string { return "k" })
			if _, err := h.Translate(context.Background(), "Hello", "en-US", "es-ES"); err != nil {
				t.Fatal(err)
			}

			got, ok := raw["reasoning_effort"]
			if ok != tt.expectField {
				t.Fatalf("Wrong match. the field present: %v, expect: %v", ok, tt.expectField)
			}
			if ok && got != tt.expectEffort {
				t.Errorf("Wrong match. expect: %s, got: %v", tt.expectEffort, got)
			}
			if raw["model"] != tt.model {
				t.Errorf("Wrong match. model: %v", raw["model"])
			}
		})
	}
}

func Test_Translate_errorClass(t *testing.T) {
	const secretText = "my secret sentence 123-456"
	const secretKey = "sk-very-secret-key"

	tests := []struct {
		name string

		key      string
		status   int
		response string

		expectClass string
		expectErr   string
	}{
		{name: "not found enum", status: 404, response: `{"error":{"code":404,"message":"model not found for ` + secretText + `","status":"NOT_FOUND"}}`, expectClass: "http_404_NOT_FOUND", expectErr: "translation request returned status 404"},
		{name: "array wrapped enum", status: 400, response: `[{"error":{"code":400,"message":"` + secretText + `","status":"INVALID_ARGUMENT"}}]`, expectClass: "http_400_INVALID_ARGUMENT", expectErr: "translation request returned status 400"},
		{name: "no error object", status: 429, response: `{"error":"` + secretText + `"}`, expectClass: "http_429", expectErr: "translation request returned status 429"},
		{name: "non json body quoting the input", status: 500, response: "oops " + secretText, expectClass: "http_500", expectErr: "translation request returned status 500"},
		{name: "enum with lower case rejected", status: 400, response: `{"error":{"status":"not found"}}`, expectClass: "http_400"},
		{name: "enum with quoted input rejected", status: 400, response: `{"error":{"status":"` + secretText + `"}}`, expectClass: "http_400"},
		{name: "enum too long rejected", status: 400, response: `{"error":{"status":"` + strings.Repeat("A", 41) + `"}}`, expectClass: "http_400"},
		{name: "enum of 40 characters accepted", status: 400, response: `{"error":{"status":"` + strings.Repeat("A", 40) + `"}}`, expectClass: "http_400_" + strings.Repeat("A", 40)},
		{name: "broken json", status: 200, response: `{`, expectClass: "parse_error"},
		{name: "no choice", status: 200, response: `{"choices":[]}`, expectClass: "empty_response"},
		{name: "empty content", status: 200, response: `{"choices":[{"message":{"content":" "}}]}`, expectClass: "empty_response"},
		{name: "key not configured", key: " ", status: 200, response: `{}`, expectClass: "key_not_configured"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.response))
			}))
			defer srv.Close()

			key := secretKey
			if tt.key != "" {
				key = tt.key
			}
			h := NewTranslateHandler(srv.URL, "test-model", func() string { return key })

			_, err := h.Translate(context.Background(), secretText, "en-US", "es-ES")
			if err == nil {
				t.Fatal("expected an error")
			}

			if got := ErrorClass(err); got != tt.expectClass {
				t.Errorf("Wrong class. expect: %s, got: %s", tt.expectClass, got)
			}
			if tt.expectErr != "" && err.Error() != tt.expectErr {
				t.Errorf("Wrong message. expect: %s, got: %s", tt.expectErr, err.Error())
			}

			// neither the error string nor the class may carry the request text, the key or provider text
			for _, out := range []string{err.Error(), ErrorClass(err)} {
				if strings.Contains(out, secretText) || strings.Contains(out, secretKey) || strings.Contains(out, "not found for") {
					t.Errorf("the output leaks content: %q", out)
				}
			}
		})
	}
}

func Test_Translate_errorClass_transport(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-release
		}))
		defer srv.Close()
		defer close(release)

		h := NewTranslateHandler(srv.URL, "test-model", func() string { return "k" })
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()

		_, err := h.Translate(ctx, "Hello", "en-US", "es-ES")
		if got := ErrorClass(err); got != "timeout" {
			t.Errorf("Wrong class. expect: timeout, got: %s (%v)", got, err)
		}
	})

	t.Run("connection refused", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := srv.URL
		srv.Close()

		h := NewTranslateHandler(url, "test-model", func() string { return "k" })
		_, err := h.Translate(context.Background(), "Hello", "en-US", "es-ES")
		if got := ErrorClass(err); got != "request_failed" {
			t.Errorf("Wrong class. expect: request_failed, got: %s", got)
		}
	})

	t.Run("canceled", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		defer srv.Close()

		h := NewTranslateHandler(srv.URL, "test-model", func() string { return "k" })
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := h.Translate(ctx, "Hello", "en-US", "es-ES")
		if got := ErrorClass(err); got != "request_failed" {
			t.Errorf("Wrong class. expect: request_failed, got: %s", got)
		}
	})
}

func Test_ErrorClass(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		expect string
	}{
		{"nil", nil, "request_failed"},
		{"plain", errors.New("boom"), "request_failed"},
		{"status only", &TranslateError{Status: 503}, "http_503"},
		{"status and class", &TranslateError{Status: 404, Class: "NOT_FOUND"}, "http_404_NOT_FOUND"},
		{"wrapped", fmt.Errorf("stage: %w", &TranslateError{Status: 404, Class: "NOT_FOUND"}), "http_404_NOT_FOUND"},
		{"wrapped key", fmt.Errorf("x: %w", errKeyNotConfigured), "key_not_configured"},
		{"deadline", context.DeadlineExceeded, "timeout"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ErrorClass(tt.err); got != tt.expect {
				t.Errorf("Wrong class. expect: %s, got: %s", tt.expect, got)
			}
		})
	}
}
