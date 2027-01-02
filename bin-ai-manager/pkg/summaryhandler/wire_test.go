package summaryhandler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/spf13/cobra"

	"monorepo/bin-ai-manager/internal/config"
	"monorepo/bin-ai-manager/models/summary"
	"monorepo/bin-ai-manager/pkg/engine_openai_handler"
)

// flagDefault returns a function that gives the default of a configuration flag as the service
// registers it.
func flagDefault(t *testing.T) func(name string) string {
	t.Helper()
	cmd := &cobra.Command{}
	if err := config.Bootstrap(cmd); err != nil {
		t.Fatalf("could not bind the config: %v", err)
	}
	return func(name string) string { return cmd.PersistentFlags().Lookup(name).DefValue }
}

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

// checkWire pins the model and the reasoning_effort that went over the wire. The expected values are
// literals on purpose: a changed default must fail here.
func checkWire(t *testing.T, bodies []map[string]any, count int) {
	t.Helper()
	if len(bodies) != count {
		t.Fatalf("wrong number of requests. expect: %d, got: %d", count, len(bodies))
	}
	for i, b := range bodies {
		if b["model"] != "gemini-helium" || b["reasoning_effort"] != "minimal" {
			t.Errorf("request %d. expect: gemini-helium and minimal, got: %v and %v", i, b["model"], b["reasoning_effort"])
		}
	}
}

// A summary in a language other than English sends a generate request and a language verify request.
func Test_contentGet_wire(t *testing.T) {
	// long enough for the language verification to run
	url, bodies := wireServer(t, strings.Repeat("yes ", 100))

	defaultOf := flagDefault(t)
	engine := engine_openai_handler.NewEngineOpenaiHandlerWithConfig(func(context.Context) (string, error) { return "test-key", nil }, url)
	h := &summaryHandler{
		engineOpenaiHandler: engine,
		model:               defaultOf("summary_model"),
		reasoningEffort:     defaultOf("summary_reasoning_effort"),
	}

	if _, err := h.contentGet(context.Background(), uuid.Nil, summary.ReferenceTypeCall, nil, "ko-KR"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := bodies()
	if len(got) < 2 {
		t.Fatalf("expected a generate and a verify request, got: %d", len(got))
	}
	checkWire(t, got, len(got))
}
