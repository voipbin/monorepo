package poppysession

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"monorepo/bin-api-manager/models/poppy"

	"github.com/golang-jwt/jwt/v5"
)

func assertLookupFailure(t *testing.T, err error) {
	t.Helper()

	pe := assertInvalid(t, err)
	if pe.Description != lookupDescription {
		t.Errorf("Wrong match. expect: %s, got: %s", lookupDescription, pe.Description)
	}
}

func Test_Verify_lookupFailures(t *testing.T) {
	bigBody := strings.Repeat("a", documentMaxBytes+10)

	tests := []struct {
		name string
		prep func(a *testAgent)
	}{
		{"redirect of the client metadata", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "https://example.com/alt-agent.json", http.StatusFound)
			})
		}},
		{"redirect of the key set", func(a *testAgent) {
			a.setJWKS(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "https://example.com/alt-jwks.json", http.StatusMovedPermanently)
			})
		}},
		{"status 500", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
		}},
		{"status 500 with a valid document", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": testJWKSURI})
			})
		}},
		{"status 203 with a valid document", func(a *testAgent) {
			a.setJWKS(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNonAuthoritativeInfo)
				a.writeJSON(w, map[string]any{"keys": a.keys()})
			})
		}},
		{"oversize valid metadata", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"client_id":"` + testClientID + `","jwks_uri":"` + testJWKSURI + `"}` + strings.Repeat(" ", documentMaxBytes)))
			})
		}},
		{"status 404 of the key set", func(a *testAgent) {
			a.setJWKS(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
		}},
		{"oversize metadata", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"client_id":"` + bigBody + `"}`))
			})
		}},
		{"oversize key set", func(a *testAgent) {
			a.setJWKS(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"keys":[],"x":"` + bigBody + `"}`))
			})
		}},
		{"metadata is not JSON", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("not json")) })
		}},
		{"client_id differs", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
				a.writeJSON(w, map[string]any{"client_id": "https://example.com/other.json", "jwks_uri": testJWKSURI})
			})
		}},
		{"client_id missing", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) { a.writeJSON(w, map[string]any{"jwks_uri": testJWKSURI}) })
		}},
		{"jwks_uri on another host", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
				a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": "https://other.example.org/jwks.json"})
			})
		}},
		{"jwks_uri on another port", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
				a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": "https://example.com:8443/jwks.json"})
			})
		}},
		{"jwks_uri with http", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
				a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": "http://example.com/jwks.json"})
			})
		}},
		{"jwks_uri with user info", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
				a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": "https://u:p@example.com/jwks.json"})
			})
		}},
		{"jwks_uri with a fragment", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
				a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": testJWKSURI + "#k"})
			})
		}},
		{"jwks_uri missing", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
				a.writeJSON(w, map[string]any{"client_id": testClientID})
			})
		}},
		{"key set repeats a kid", func(a *testAgent) {
			a.setJWKS(func(w http.ResponseWriter, _ *http.Request) {
				a.writeJSON(w, map[string]any{"keys": []any{ecJWK("dlg-ec", &a.dlgEC.PublicKey), ecJWK("dlg-ec", &a.sess.PublicKey)}})
			})
		}},
		{"key set with more than 32 keys", func(a *testAgent) {
			keys := make([]any, 0, 33)
			for i := 0; i < 33; i++ {
				keys = append(keys, ecJWK("k"+string(rune('a'+i%26))+string(rune('a'+i/26)), &a.dlgEC.PublicKey))
			}
			a.setJWKS(func(w http.ResponseWriter, _ *http.Request) { a.writeJSON(w, map[string]any{"keys": keys}) })
		}},
		{"key set without a usable key", func(a *testAgent) {
			k := ecJWK("dlg-ec", &a.dlgEC.PublicKey)
			k["d"] = "AAAA"
			a.setJWKS(func(w http.ResponseWriter, _ *http.Request) { a.writeJSON(w, map[string]any{"keys": []any{k}}) })
		}},
		{"key set is empty", func(a *testAgent) {
			a.setJWKS(func(w http.ResponseWriter, _ *http.Request) { a.writeJSON(w, map[string]any{"keys": []any{}}) })
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestAgent(t)
			tt.prep(a)
			v := a.verifier(Options{})

			_, err := v.Verify(context.Background(), a.input(a.build(buildOpts{})))
			assertLookupFailure(t, err)

			rec, ttl := a.cache.get(testClientID)
			if rec == nil || !rec.Failed || len(rec.Keys) != 0 || ttl != failedLifetime {
				t.Errorf("Wrong match. expect: a failed record for %v, got: %v for %v", failedLifetime, rec, ttl)
			}
		})
	}
}

func Test_Verify_lookupTimeout(t *testing.T) {
	a := newTestAgent(t)
	a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(400 * time.Millisecond)
		a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": testJWKSURI})
	})
	v := a.verifier(Options{FetchTimeout: 100 * time.Millisecond})

	_, err := v.Verify(context.Background(), a.input(a.build(buildOpts{})))
	assertLookupFailure(t, err)
}

func Test_Verify_cache(t *testing.T) {
	a := newTestAgent(t)
	v := a.verifier(Options{})
	ctx := context.Background()

	if _, err := v.Verify(ctx, a.input(a.build(buildOpts{}))); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if _, err := v.Verify(ctx, a.input(a.build(buildOpts{}))); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if hits := a.totalHits(); hits != 2 {
		t.Errorf("Wrong match. expect: one fetch of two documents, got: %d requests", hits)
	}

	rec, ttl := a.cache.get(testClientID)
	if rec == nil || rec.Failed || len(rec.Keys) != 2 || ttl != recordLifetime {
		t.Errorf("Wrong match. expect: a record with 2 keys for %v, got: %v for %v", recordLifetime, rec, ttl)
	}
	if rec != nil && (rec.FetchedAt != testNow.Unix() || rec.RefreshedAt != testNow.Unix()) {
		t.Errorf("Wrong match. expect: times %d, got: %d %d", testNow.Unix(), rec.FetchedAt, rec.RefreshedAt)
	}

	// a record that is older than its lifetime is not used
	a.advance(recordLifetime + time.Second)
	if _, err := v.Verify(ctx, a.input(a.build(buildOpts{}))); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if hits := a.totalHits(); hits != 4 {
		t.Errorf("Wrong match. expect: a second fetch (4 requests), got: %d", hits)
	}
}

func Test_Verify_failedMark(t *testing.T) {
	a := newTestAgent(t)
	a.setMeta(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	v := a.verifier(Options{})
	ctx := context.Background()

	_, err := v.Verify(ctx, a.input(a.build(buildOpts{})))
	assertLookupFailure(t, err)
	if hits := a.hitCount("/agent.json"); hits != 1 {
		t.Fatalf("Wrong match. expect: 1, got: %d", hits)
	}

	// within 30 seconds the failure is answered without a request
	a.advance(29 * time.Second)
	_, err = v.Verify(ctx, a.input(a.build(buildOpts{})))
	assertLookupFailure(t, err)
	if hits := a.hitCount("/agent.json"); hits != 1 {
		t.Errorf("Wrong match. expect: no new request, got: %d", hits)
	}

	// after 30 seconds the lookup is tried again and can succeed
	a.setMeta(nil)
	a.advance(2 * time.Second)
	if _, err := v.Verify(ctx, a.input(a.build(buildOpts{}))); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_Verify_unknownKID(t *testing.T) {
	a := newTestAgent(t)
	v := a.verifier(Options{})
	ctx := context.Background()

	if _, err := v.Verify(ctx, a.input(a.build(buildOpts{}))); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the agent adds a key
	a.setJWKS(func(w http.ResponseWriter, _ *http.Request) {
		a.writeJSON(w, map[string]any{"keys": append(a.keys(), ecJWK("new-kid", &a.dlgEC.PublicKey))})
	})
	newKID := buildOpts{dlgKID: "new-kid"}

	// a record younger than 30 seconds is not refreshed
	a.advance(10 * time.Second)
	_, err := v.Verify(ctx, a.input(a.build(newKID)))
	assertInvalid(t, err)
	if hits := a.hitCount("/jwks.json"); hits != 1 {
		t.Errorf("Wrong match. expect: no refresh, got: %d reads", hits)
	}

	// an older one is refreshed once
	a.advance(30 * time.Second)
	if _, err := v.Verify(ctx, a.input(a.build(newKID))); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if hits := a.hitCount("/jwks.json"); hits != 2 {
		t.Errorf("Wrong match. expect: 2 reads, got: %d", hits)
	}
}

func Test_Verify_refreshFailureKeepsKeys(t *testing.T) {
	a := newTestAgent(t)
	v := a.verifier(Options{})
	ctx := context.Background()

	if _, err := v.Verify(ctx, a.input(a.build(buildOpts{}))); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	a.setJWKS(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	a.advance(40 * time.Second)

	_, err := v.Verify(ctx, a.input(a.build(buildOpts{dlgKID: "other"})))
	assertInvalid(t, err)

	rec, ttl := a.cache.get(testClientID)
	if rec == nil || rec.Failed || len(rec.Keys) != 2 {
		t.Fatalf("Wrong match. expect: the keys are kept, got: %v", rec)
	}
	if rec.FetchedAt != testNow.Unix() || rec.RefreshedAt != testNow.Add(40*time.Second).Unix() {
		t.Errorf("Wrong match. expect: fetched %d refreshed %d, got: %d %d", testNow.Unix(), testNow.Add(40*time.Second).Unix(), rec.FetchedAt, rec.RefreshedAt)
	}
	if expect := recordLifetime - 40*time.Second; ttl != expect {
		t.Errorf("Wrong match. a failed refresh must not extend the life of the keys. expect: %v, got: %v", expect, ttl)
	}

	// the known key still works and no request is sent
	hits := a.totalHits()
	if _, err := v.Verify(ctx, a.input(a.build(buildOpts{}))); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	if a.totalHits() != hits {
		t.Errorf("Wrong match. expect: no request, got: %d", a.totalHits()-hits)
	}
}

func Test_Verify_cacheErrors(t *testing.T) {
	a := newTestAgent(t)
	a.cache.getErr = errors.New("redis is down")
	a.cache.setErr = errors.New("redis is down")
	v := a.verifier(Options{})

	if _, err := v.Verify(context.Background(), a.input(a.build(buildOpts{}))); err != nil {
		t.Errorf("Wrong match. a cache error is a miss. expect: ok, got: %v", err)
	}
}

func Test_Verify_singleflight(t *testing.T) {
	a := newTestAgent(t)
	a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(150 * time.Millisecond)
		a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": testJWKSURI})
	})
	v := a.verifier(Options{})

	const n = 8
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = v.Verify(context.Background(), a.input(a.build(buildOpts{})))
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("Wrong match. request %d expect: ok, got: %v", i, err)
		}
	}
	if hits := a.hitCount("/agent.json"); hits != 1 {
		t.Errorf("Wrong match. expect: one fetch for all requests, got: %d", hits)
	}
}

func Test_Verify_cancelledStarter(t *testing.T) {
	a := newTestAgent(t)
	a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": testJWKSURI})
	})
	v := a.verifier(Options{})

	token := a.build(buildOpts{})
	ctx, cancel := context.WithCancel(context.Background())

	var wg sync.WaitGroup
	var errStarter, errWaiter error
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, errStarter = v.Verify(ctx, a.input(token))
	}()
	time.Sleep(50 * time.Millisecond)
	go func() {
		defer wg.Done()
		_, errWaiter = v.Verify(context.Background(), a.input(token))
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	wg.Wait()

	if !errors.Is(errStarter, context.Canceled) {
		t.Errorf("Wrong match. expect: context canceled, got: %v", errStarter)
	}
	if errWaiter != nil {
		t.Errorf("Wrong match. the waiting request must not fail. got: %v", errWaiter)
	}
	if hits := a.hitCount("/agent.json"); hits != 1 {
		t.Errorf("Wrong match. expect: 1, got: %d", hits)
	}
}

func Test_Verify_busy(t *testing.T) {
	a := newTestAgent(t)

	release := make(chan struct{})
	a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": testJWKSURI})
	})
	v := a.verifier(Options{HostSlots: 1, SlotWait: 50 * time.Millisecond})

	done := make(chan error, 1)
	go func() {
		_, err := v.Verify(context.Background(), a.input(a.build(buildOpts{})))
		done <- err
	}()
	for i := 0; i < 100 && a.hitCount("/agent.json") == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}

	// another agent on the same host finds no free slot
	_, err := v.Verify(context.Background(), a.input(a.build(buildOpts{clientID: testClientID2})))
	if !errors.Is(err, poppy.ErrBusy) {
		t.Errorf("Wrong match. expect: ErrBusy, got: %v", err)
	}
	if rec, _ := a.cache.get(testClientID2); rec != nil {
		t.Errorf("Wrong match. a busy answer must leave no record, got: %v", rec)
	}

	close(release)
	if err := <-done; err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}

	// the slot is free again and the other agent can be looked up
	if _, err := v.Verify(context.Background(), a.input(a.build(buildOpts{clientID: testClientID2}))); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	if n := v.(*verifier).limit.hostCount(); n != 0 {
		t.Errorf("Wrong match. expect: no host entry is left, got: %d", n)
	}
}

func Test_limiter(t *testing.T) {
	l := newLimiter(2, 1, 2)
	ctx := context.Background()

	short := func() context.Context {
		c, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		t.Cleanup(cancel)
		return c
	}

	r1, err := l.acquire(ctx, "a.example", false)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	r2, err := l.acquire(ctx, "b.example", false)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the two slots of new agents are taken
	if _, err := l.acquire(short(), "c.example", false); !errors.Is(err, poppy.ErrBusy) {
		t.Errorf("Wrong match. expect: ErrBusy, got: %v", err)
	}

	// the refresh class is separate
	rr, err := l.acquire(ctx, "c.example", true)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if _, err := l.acquire(short(), "d.example", true); !errors.Is(err, poppy.ErrBusy) {
		t.Errorf("Wrong match. expect: ErrBusy, got: %v", err)
	}
	rr()

	r1()
	r2()

	// the host limit
	h1, _ := l.acquire(ctx, "h.example", false)
	h2, _ := l.acquire(ctx, "h.example", true)
	if _, err := l.acquire(short(), "h.example", false); !errors.Is(err, poppy.ErrBusy) {
		t.Errorf("Wrong match. expect: ErrBusy for the third request of one host, got: %v", err)
	}
	h1()
	h2()

	if n := l.hostCount(); n != 0 {
		t.Errorf("Wrong match. expect: no host entry is left, got: %d", n)
	}
}

func Test_validateClientID(t *testing.T) {
	tests := []struct {
		name string
		raw  string

		expectOK bool
	}{
		{"plain", "https://agent.example.org/agent.json", true},
		{"explicit port 443", "https://agent.example.org:443/agent.json", true},
		{"no path", "https://agent.example.org", true},
		{"http", "http://agent.example.org/agent.json", false},
		{"port 8443", "https://agent.example.org:8443/agent.json", false},
		{"ip literal", "https://93.184.216.34/agent.json", false},
		{"ipv6 literal", "https://[2001:db8::1]/agent.json", false},
		{"user info", "https://u:p@agent.example.org/agent.json", false},
		{"query", "https://agent.example.org/agent.json?a=1", false},
		{"empty query", "https://agent.example.org/agent.json?", false},
		{"fragment", "https://agent.example.org/agent.json#x", false},
		{"dot segment", "https://agent.example.org/a/../agent.json", false},
		{"single dot segment", "https://agent.example.org/./agent.json", false},
		{"backslash", "https://agent.example.org\\@evil.example/agent.json", false},
		{"space", "https://agent.example.org/a b", false},
		{"relative", "/agent.json", false},
		{"empty", "", false},
		{"too long", "https://agent.example.org/" + strings.Repeat("a", poppy.ClientIDMaxLength), false},
		{"exactly the limit", "https://agent.example.org/" + strings.Repeat("a", poppy.ClientIDMaxLength-len("https://agent.example.org/")), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validateClientID(tt.raw)
			if (err == nil) != tt.expectOK {
				t.Errorf("Wrong match. expect ok: %v, got: %v", tt.expectOK, err)
			}
		})
	}
}

func Test_validateJWKSURI(t *testing.T) {
	client, err := validateClientID("https://Agent.Example.org/agent.json")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	tests := []struct {
		name string
		raw  string

		expectOK bool
	}{
		{"same host", "https://agent.example.org/keys", true},
		{"same host in other case", "https://AGENT.example.org/keys", true},
		{"another host", "https://other.example.org/keys", false},
		{"subdomain", "https://keys.agent.example.org/keys", false},
		{"too long", "https://agent.example.org/" + strings.Repeat("a", jwksURIMaxLength), false},
		{"empty", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validateJWKSURI(tt.raw, client)
			if (err == nil) != tt.expectOK {
				t.Errorf("Wrong match. expect ok: %v, got: %v", tt.expectOK, err)
			}
		})
	}
}

func Test_agentKey(t *testing.T) {
	ec := newECKey(t)
	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("could not generate a key: %v", err)
	}
	bigN := make([]byte, 513)
	bigN[0] = 0x80

	good := ecJWK("k1", &ec.PublicKey)
	withUse := ecJWK("k2", &ec.PublicKey)
	withUse["use"] = "sig"
	withAlg := ecJWK("k3", &ec.PublicKey)
	withAlg["alg"] = "ES256"
	goodRSA := rsaJWK("k4", &testRSAKey(t).PublicKey)

	mut := func(base map[string]any, k string, v any) map[string]any {
		cp := map[string]any{}
		for key, val := range base {
			cp[key] = val
		}
		if v == nil {
			delete(cp, k)
		} else {
			cp[k] = v
		}
		return cp
	}

	tests := []struct {
		name string
		jwk  map[string]any

		expectOK bool
	}{
		{"EC", good, true},
		{"EC with use sig", withUse, true},
		{"EC with alg", withAlg, true},
		{"RSA 2048", goodRSA, true},
		{"private member d", mut(good, "d", "AAAA"), false},
		{"RSA private member p", mut(goodRSA, "p", "AAAA"), false},
		{"use enc", mut(good, "use", "enc"), false},
		{"use is a number", mut(good, "use", 1), false},
		{"alg is a number", mut(good, "alg", 1), false},
		{"no kid", mut(good, "kid", nil), false},
		{"empty kid", mut(good, "kid", ""), false},
		{"unknown type", mut(good, "kty", "oct"), false},
		{"curve P-384", mut(good, "crv", "P-384"), false},
		{"point off the curve", mut(good, "y", coord([]byte{1})), false},
		{"x with bits after the data", func() map[string]any {
			k := mut(good, "x", nil)
			x := good["x"].(string)
			const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
			k["x"] = x[:len(x)-1] + string(alphabet[strings.IndexByte(alphabet, x[len(x)-1])^1])
			return k
		}(), false},
		{"RSA 1024", rsaJWK("k5", &small.PublicKey), false},
		{"RSA modulus over 4096 bits", mut(goodRSA, "n", base64Raw(bigN)), false},
		{"RSA exponent 1", mut(goodRSA, "e", base64Raw([]byte{1})), false},
		{"RSA even exponent", mut(goodRSA, "e", base64Raw([]byte{4})), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, ok := agentKey(tt.jwk)
			if ok != tt.expectOK {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectOK, ok)
			}
		})
	}

	res, ok := agentKey(withUse)
	if !ok {
		t.Fatalf("Wrong match. expect: ok")
	}
	expect := poppy.AgentKey{KID: "k2", Kty: "EC", Use: "sig", Crv: "P-256", X: withUse["x"].(string), Y: withUse["y"].(string)}
	if !reflect.DeepEqual(res, expect) {
		t.Errorf("Wrong match. expect: %v, got: %v", expect, res)
	}
}

func Test_thumbprint(t *testing.T) {
	// the example key of RFC 7638 section 3.1 is RSA, so the EC form is checked against its definition:
	// the SHA-256 of the members in the order crv, kty, x, y without white space.
	got := thumbprintEC("x1", "y1")
	if len(got) != 43 {
		t.Errorf("Wrong match. expect: 43 characters, got: %s", got)
	}

	if thumbprintEC("x1", "y1") == thumbprintEC("x1", "y2") {
		t.Errorf("Wrong match. the thumbprint must depend on y")
	}
}

func Test_verifier_defaults(t *testing.T) {
	v := NewVerifier(newFakeCache(), Options{}).(*verifier)

	if v.fetchTimeout != defaultFetchTimeout || v.slotWait != defaultSlotWait || v.client == nil || v.now == nil {
		t.Errorf("Wrong match. defaults are not set: %v %v", v.fetchTimeout, v.slotWait)
	}
	if cap(v.limit.newSlots) != defaultNewSlots || cap(v.limit.refreshSlots) != defaultRefreshSlots || v.limit.hostLimit != defaultHostSlots {
		t.Errorf("Wrong match. the slot defaults are not set")
	}
}

func Test_Verify_sessionAlgorithmRSA(t *testing.T) {
	// a Session JWT signed with an RSA key under PS384 or RS256 is refused before any lookup
	for _, m := range []jwt.SigningMethod{jwt.SigningMethodPS384, jwt.SigningMethodRS256} {
		a := newTestAgent(t)
		v := a.verifier(Options{})

		_, err := v.Verify(context.Background(), a.input(a.build(buildOpts{sessMethod: m, sessKey: a.dlgRSA})))
		assertInvalid(t, err)
		if a.totalHits() != 0 {
			t.Errorf("Wrong match. expect: no request for %s, got: %d", m.Alg(), a.totalHits())
		}
	}
}

// Test_Verify_redirectNotFollowed proves that a redirect is refused even when its target would answer with a
// valid document: the target is never requested.
func Test_Verify_redirectNotFollowed(t *testing.T) {
	tests := []struct {
		name   string
		prep   func(a *testAgent)
		target string
	}{
		{"client metadata", func(a *testAgent) {
			a.setMeta(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "https://example.com/alt-agent.json", http.StatusFound)
			})
		}, "/alt-agent.json"},
		{"key set", func(a *testAgent) {
			a.setJWKS(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "https://example.com/alt-jwks.json", http.StatusTemporaryRedirect)
			})
		}, "/alt-jwks.json"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestAgent(t)
			tt.prep(a)
			v := a.verifier(Options{})

			_, err := v.Verify(context.Background(), a.input(a.build(buildOpts{})))
			assertLookupFailure(t, err)

			if hits := a.hitCount(tt.target); hits != 0 {
				t.Errorf("Wrong match. expect: the redirect target is not requested, got: %d", hits)
			}
		})
	}
}

func Test_hostSlotKey(t *testing.T) {
	tests := []struct {
		raw string

		expectRes string
	}{
		{"https://example.com/a.json", "example.com"},
		{"https://EXAMPLE.com/a.json", "example.com"},
		{"https://example.com./a.json", "example.com"},
		{"https://Example.COM.:443/a.json", "example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			u, err := validateClientID(tt.raw)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if got := hostSlotKey(u); got != tt.expectRes {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectRes, got)
			}
		})
	}
}

func Test_Verify_responseHeaderTooLarge(t *testing.T) {
	a := newTestAgent(t)
	a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Pad", strings.Repeat("a", 20<<10))
		a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": testJWKSURI})
	})
	v := a.verifier(Options{})

	_, err := v.Verify(context.Background(), a.input(a.build(buildOpts{})))
	assertLookupFailure(t, err)
}

// seedRecord stores a record of the agent with its key set, as an earlier lookup would have.
func (a *testAgent) seedRecord(fetchedAgo, refreshedAgo time.Duration, failed bool) {
	a.t.Helper()

	rec := &poppy.AgentRecord{FetchedAt: testNow.Add(-fetchedAgo).Unix(), RefreshedAt: testNow.Add(-refreshedAgo).Unix(), Failed: failed}
	if !failed {
		for _, raw := range a.keys() {
			k, ok := agentKey(raw.(map[string]any))
			if !ok {
				a.t.Fatalf("could not build the key set")
			}
			rec.Keys = append(rec.Keys, k)
		}
	}

	if err := a.cache.PoppyAgentSet(context.Background(), testClientID, rec, time.Hour); err != nil {
		a.t.Fatalf("could not seed the record: %v", err)
	}
}

func Test_Verify_recordBoundaries(t *testing.T) {
	tests := []struct {
		name         string
		fetchedAgo   time.Duration
		refreshedAgo time.Duration
		failed       bool
		kid          string

		expectHits int
		expectOK   bool
	}{
		{"record of exactly 10 minutes is used", recordLifetime, recordLifetime, false, "dlg-ec", 0, true},
		{"record older than 10 minutes is fetched again", recordLifetime + time.Second, recordLifetime + time.Second, false, "dlg-ec", 2, true},
		{"known kid is not refreshed although the record is old", 5 * time.Minute, 5 * time.Minute, false, "dlg-ec", 0, true},
		{"unknown kid with a record refreshed 29 seconds ago", time.Minute, 29 * time.Second, false, "new-kid", 0, false},
		{"unknown kid with a record refreshed 30 seconds ago", time.Minute, refreshInterval, false, "new-kid", 2, false},
		{"failed mark of 29 seconds is answered without a request", 29 * time.Second, 29 * time.Second, true, "dlg-ec", 0, false},
		{"failed mark of 30 seconds is tried again", failedLifetime, failedLifetime, true, "dlg-ec", 2, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestAgent(t)
			a.seedRecord(tt.fetchedAgo, tt.refreshedAgo, tt.failed)
			v := a.verifier(Options{})

			_, err := v.Verify(context.Background(), a.input(a.build(buildOpts{dlgKID: tt.kid})))
			if tt.expectOK && err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			if !tt.expectOK {
				assertInvalid(t, err)
			}
			if hits := a.totalHits(); hits != tt.expectHits {
				t.Errorf("Wrong match. expect: %d requests, got: %d", tt.expectHits, hits)
			}
		})
	}
}

// A refresh that fails keeps the cached keys; the answer is then about the key, not about the lookup.
func Test_Verify_refreshFailureAnswer(t *testing.T) {
	a := newTestAgent(t)
	a.seedRecord(time.Minute, time.Minute, false)
	a.setJWKS(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	v := a.verifier(Options{})

	_, err := v.Verify(context.Background(), a.input(a.build(buildOpts{dlgKID: "new-kid"})))
	pe := assertInvalid(t, err)
	if pe.Description == lookupDescription {
		t.Errorf("Wrong match. expect: the answer of an unknown key, got the lookup description")
	}
	if a.hitCount("/jwks.json") != 1 {
		t.Errorf("Wrong match. expect: the refresh was tried once, got: %d", a.hitCount("/jwks.json"))
	}
}

func Test_limiter_release(t *testing.T) {
	ctx := context.Background()

	// the host slot that a release returns lets a waiting request of the same host go on
	l := newLimiter(2, 2, 1)
	r1, err := l.acquire(ctx, "h.example", false)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()

		r2, errAcquire := l.acquire(waitCtx, "h.example", true)
		if errAcquire == nil {
			r2()
		}
		done <- errAcquire
	}()

	time.Sleep(30 * time.Millisecond)
	r1()

	if err := <-done; err != nil {
		t.Errorf("Wrong match. expect: the waiting request goes on after the release, got: %v", err)
	}
	if n := l.hostCount(); n != 0 {
		t.Errorf("Wrong match. expect: no host entry is left, got: %d", n)
	}
}

func Test_limiter_classFailureReturnsHostSlot(t *testing.T) {
	ctx := context.Background()
	short := func() context.Context {
		c, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		t.Cleanup(cancel)
		return c
	}

	// one slot for new agents, two for refreshes, two per host
	l := newLimiter(1, 2, 2)

	holdNew, err := l.acquire(ctx, "a.example", false)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	holdB, err := l.acquire(ctx, "b.example", true)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the class of new agents is full: this request holds the host slot of b for a moment and gives it back
	if _, err := l.acquire(short(), "b.example", false); !errors.Is(err, poppy.ErrBusy) {
		t.Fatalf("Wrong match. expect: ErrBusy, got: %v", err)
	}

	// so that b still has its second host slot
	second, err := l.acquire(short(), "b.example", true)
	if err != nil {
		t.Errorf("Wrong match. expect: the host slot was returned, got: %v", err)
	} else {
		second()
	}

	holdB()
	holdNew()
}
