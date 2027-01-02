package eval

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"monorepo/bin-ai-manager/pkg/engine_openai_handler"
)

// wireServer is a fake provider that keeps the raw body of every request and answers with content.
func wireServer(t *testing.T, content string) (string, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("could not decode the request: %v", err)
		}
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"message":       map[string]any{"role": "assistant", "content": content},
			"finish_reason": "stop",
		}}})
	}))
	t.Cleanup(srv.Close)

	return srv.URL, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return bodies
	}
}

// The simulator takes its model from the operator of the tool, so only the reasoning effort is a
// default here. The expected value is a literal on purpose: a changed default must fail here.
func Test_SimulateUser_wire(t *testing.T) {
	url, bodies := wireServer(t, "hello")

	engine := engine_openai_handler.NewEngineOpenaiHandlerWithConfig(func(context.Context) (string, error) { return "test-key", nil }, url)
	cfg := DefaultSimConfig()
	cfg.Model = "simulator-model"

	if _, _, err := SimulateUser(context.Background(), engine, cfg, Persona{}, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := bodies()
	if len(got) != 1 || got[0]["reasoning_effort"] != "minimal" {
		t.Errorf("expect: one request with minimal, got: %v", got)
	}
}
