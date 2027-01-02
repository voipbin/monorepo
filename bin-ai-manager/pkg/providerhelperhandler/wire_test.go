package providerhelperhandler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"go.uber.org/mock/gomock"

	"monorepo/bin-ai-manager/pkg/builderhandler"
	"monorepo/bin-ai-manager/pkg/cachehandler"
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

func Test_Interpret_wire(t *testing.T) {
	url, bodies := wireServer(t, goodReply)

	engine := engine_openai_handler.NewEngineOpenaiHandlerWithConfig(func(context.Context) (string, error) { return "test-key", nil }, url)
	cache := cachehandler.NewMockCacheHandler(gomock.NewController(t))
	cache.EXPECT().ProviderHelperCountIncr(gomock.Any(), customerID, gomock.Any()).Return(int64(1), nil)
	h := NewProviderHelperHandler(engine, cache, builderhandler.DefaultConfig(), builderhandler.Options{KeyConfigured: keyCheck(true), DailyLimit: 10, MaxConcurrent: 2})

	if _, err := h.Interpret(context.Background(), customerID, testReq()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	checkWire(t, bodies(), 1)
}
