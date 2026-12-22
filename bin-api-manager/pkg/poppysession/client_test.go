package poppysession

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"
)

func Test_ClientDocument(t *testing.T) {
	a := newTestAgent(t)
	a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
		a.writeJSON(w, map[string]any{
			"client_id":     testClientID,
			"client_name":   "Juniper Assistant",
			"redirect_uris": []any{"https://agent.example.com/cb", 7, "", "http://127.0.0.1:1/cb"},
		})
	})
	v := a.verifier(Options{})

	for range 2 {
		doc, err := v.ClientDocument(context.Background(), testClientID)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if doc.Name != "Juniper Assistant" || !slices.Equal(doc.RedirectURIs, []string{"https://agent.example.com/cb", "http://127.0.0.1:1/cb"}) {
			t.Errorf("Wrong match. got: %+v", doc)
		}
	}
	if a.hitCount("/agent.json") != 1 {
		t.Errorf("Wrong match. the document is cached. hits: %d", a.hitCount("/agent.json"))
	}
	for _, ttl := range a.cache.docTTLs {
		if ttl != 5*time.Minute {
			t.Errorf("Wrong match. ttl: %v", ttl)
		}
	}
	if len(a.cache.recs) != 0 {
		t.Errorf("Wrong match. the key records are not touched")
	}
}

func Test_ClientDocument_refused(t *testing.T) {
	tests := []struct {
		name string
		meta http.HandlerFunc
	}{
		{"another client id", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"client_id":"https://evil.example/agent.json"}`))
		}},
		{"not found", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }},
		{"redirect", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/alt-agent.json", http.StatusFound) }},
		{"too large", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(make([]byte, documentMaxBytes+2)) }},
		{"not JSON", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestAgent(t)
			a.setMeta(tt.meta)
			v := a.verifier(Options{})

			for range 2 {
				if _, err := v.ClientDocument(context.Background(), testClientID); !errors.Is(err, ErrClientDocument) {
					t.Fatalf("Wrong match. expect: %v, got: %v", ErrClientDocument, err)
				}
			}
			if a.hitCount("/agent.json") != 1 {
				t.Errorf("Wrong match. the failure is cached. hits: %d", a.hitCount("/agent.json"))
			}
		})
	}
}

func Test_ClientDocument_invalidID(t *testing.T) {
	a := newTestAgent(t)
	v := a.verifier(Options{})
	for _, id := range []string{"", "http://agent.example.com/agent.json", "https://127.0.0.1/agent.json", "https://agent.example.com:8443/a"} {
		if _, err := v.ClientDocument(context.Background(), id); !errors.Is(err, ErrClientDocument) {
			t.Errorf("Wrong match. id: %s, got: %v", id, err)
		}
	}
	if a.totalHits() != 0 {
		t.Errorf("Wrong match. nothing is fetched")
	}
}
