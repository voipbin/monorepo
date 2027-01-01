package raghandler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Test_documentDownloadURL_internalDestination checks that the handler, as built for production, never
// connects to a server on an internal address and reports only a fixed text.
func Test_documentDownloadURL_internalDestination(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("internal"))
	}))
	defer srv.Close()

	h := NewRagHandler(nil, nil, nil, nil, "").(*ragHandler)

	_, _, _, err := h.documentDownloadURL(context.Background(), srv.URL+"/a.txt")
	if err == nil || err.Error() != "the URL address is not allowed" {
		t.Errorf("Wrong match. expect: the fixed blocked text, got: %v", err)
	}
	if hits.Load() != 0 {
		t.Errorf("Wrong match. expect: 0 requests, got: %d", hits.Load())
	}
}
