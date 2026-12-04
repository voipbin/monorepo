package translatehandler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
				if gotReq.Model != "test-model" || gotReq.Temperature != 0 || len(gotReq.Messages) != 2 {
					t.Errorf("Wrong request: %+v", gotReq)
				}
				if !strings.Contains(gotReq.Messages[0].Content, "Spanish") || gotReq.Messages[1].Content != "Hello world" {
					t.Errorf("Wrong messages: %+v", gotReq.Messages)
				}
			}
		})
	}
}
