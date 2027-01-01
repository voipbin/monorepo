package actionhandler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/action"
)

// Test_ActionFetchGet_internalDestination checks that the handler, as built for production, never
// connects to a server on an internal address.
func Test_ActionFetchGet_internalDestination(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`[{"type":"hangup"}]`))
	}))
	defer ts.Close()

	h := NewActionHandler()
	act := &action.Action{Option: map[string]any{"event_url": ts.URL}}

	res, err := h.ActionFetchGet(context.Background(), act, uuid.Nil, uuid.Nil)
	if err == nil || res != nil {
		t.Errorf("Wrong match. expect: error and no actions, got: %v, %v", err, res)
	}
	if hits.Load() != 0 {
		t.Errorf("Wrong match. expect: 0 requests, got: %d", hits.Load())
	}
}
