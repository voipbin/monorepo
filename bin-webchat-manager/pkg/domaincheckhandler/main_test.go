package domaincheckhandler

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"monorepo/bin-webchat-manager/models/poppy"
)

const (
	testDomain         = "example.com" // the name of the certificate of httptest servers
	testPoppyJSON      = `{"protocol_version":"1.0","organization":{"name":"Acme","domain":"example.com"},"auth":{"disabled":true,"issuer":"https://api.example.net/poppies/acme-support"}}`
	testProtectedRsrc  = `{"resource":"https://example.com","authorization_servers":["https://api.example.net/poppies/acme-support"]}`
	testShortTimeout   = 300 * time.Millisecond
	testOverSizeBytes  = maxDocumentBytes + 1
	testExactSizeBytes = maxDocumentBytes
)

func newTestRequest(ctx context.Context, url string) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
}

// newTestHandler returns a handler whose client runs through newGuardedClient (the transport, the redirect
// policy and the limits of production) but dials the test server and trusts its certificate.
func newTestHandler(t *testing.T, srv *httptest.Server, timeout time.Duration) *handler {
	t.Helper()

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())

	dialer := &net.Dialer{Timeout: timeout}
	dial := func(ctx context.Context, network string, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, srv.Listener.Addr().String())
	}

	return newHandler(newGuardedClient(timeout, dial, &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}))
}

// docServer serves the two documents. A nil body answers 404.
func docServer(t *testing.T, poppyJSON, resource *string) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	serve := func(body *string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			if body == nil {
				http.NotFound(w, nil)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(*body))
		}
	}
	mux.HandleFunc(pathPoppyJSON, serve(poppyJSON))
	mux.HandleFunc(pathProtectedResource, serve(resource))

	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)

	return srv
}

func sp(s string) *string { return &s }

func Test_Check(t *testing.T) {
	tests := []struct {
		name     string
		poppy    *string
		resource *string

		expectVerified bool
		expectPoppy    poppy.CheckReason
		expectResource poppy.CheckReason
	}{
		{
			name:  "both documents match",
			poppy: sp(testPoppyJSON), resource: sp(testProtectedRsrc),
			expectVerified: true, expectPoppy: poppy.CheckReasonOK, expectResource: poppy.CheckReasonOK,
		},
		{
			name:  "reformatted documents match",
			poppy: sp("\n" + strings.ReplaceAll(testPoppyJSON, ",", ",\n  ") + "\n"), resource: sp(" " + testProtectedRsrc + "\n"),
			expectVerified: true, expectPoppy: poppy.CheckReasonOK, expectResource: poppy.CheckReasonOK,
		},
		{
			name:  "the protected resource document is missing: 404 is not an answer of no issuer",
			poppy: sp(testPoppyJSON), resource: nil,
			expectPoppy: poppy.CheckReasonOK, expectResource: poppy.CheckReasonNotFound,
		},
		{
			name:  "the poppy.json is missing",
			poppy: nil, resource: sp(testProtectedRsrc),
			expectPoppy: poppy.CheckReasonNotFound, expectResource: poppy.CheckReasonOK,
		},
		{
			name:  "both are missing",
			poppy: nil, resource: nil,
			expectPoppy: poppy.CheckReasonNotFound, expectResource: poppy.CheckReasonNotFound,
		},
		{
			name:  "the poppy.json has an access hint",
			poppy: sp(strings.Replace(testPoppyJSON, `"auth"`, `"access":"signed_in","auth"`, 1)), resource: sp(testProtectedRsrc),
			expectPoppy: poppy.CheckReasonMismatch, expectResource: poppy.CheckReasonOK,
		},
		{
			name:  "the protected resource names another issuer",
			poppy: sp(testPoppyJSON), resource: sp(strings.ReplaceAll(testProtectedRsrc, "acme-support", "other")),
			expectPoppy: poppy.CheckReasonOK, expectResource: poppy.CheckReasonMismatch,
		},
		{
			name:  "the protected resource is not json",
			poppy: sp(testPoppyJSON), resource: sp("<html>welcome</html>"),
			expectPoppy: poppy.CheckReasonOK, expectResource: poppy.CheckReasonMismatch,
		},
		{
			name:  "a repeated key",
			poppy: sp(strings.Replace(testPoppyJSON, `"auth"`, `"protocol_version":"1.0","auth"`, 1)), resource: sp(testProtectedRsrc),
			expectPoppy: poppy.CheckReasonMismatch, expectResource: poppy.CheckReasonOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := docServer(t, tt.poppy, tt.resource)
			h := newTestHandler(t, srv, 3*time.Second)

			res := h.Check(context.Background(), testDomain, []byte(testPoppyJSON), []byte(testProtectedRsrc))
			if res.Domain != testDomain {
				t.Errorf("Wrong match. domain: %s", res.Domain)
			}
			if res.Verified != tt.expectVerified {
				t.Errorf("Wrong match. verified expect: %v, got: %v", tt.expectVerified, res.Verified)
			}
			if res.PoppyJSONCheck.Reason != tt.expectPoppy || res.PoppyJSONCheck.Verified != (tt.expectPoppy == poppy.CheckReasonOK) {
				t.Errorf("Wrong match. poppy.json check expect: %s, got: %+v", tt.expectPoppy, res.PoppyJSONCheck)
			}
			if res.OAuthProtectedResourceCheck.Reason != tt.expectResource || res.OAuthProtectedResourceCheck.Verified != (tt.expectResource == poppy.CheckReasonOK) {
				t.Errorf("Wrong match. protected resource check expect: %s, got: %+v", tt.expectResource, res.OAuthProtectedResourceCheck)
			}
		})
	}
}

func Test_Check_statuses(t *testing.T) {
	tests := []struct {
		name   string
		status int
		header map[string]string
		expect poppy.CheckReason
	}{
		{"moved permanently", http.StatusMovedPermanently, map[string]string{"Location": "https://www.example.com/.well-known/poppy.json"}, poppy.CheckReasonRedirect},
		{"found", http.StatusFound, map[string]string{"Location": "https://example.org/x"}, poppy.CheckReasonRedirect},
		{"temporary redirect to http", http.StatusTemporaryRedirect, map[string]string{"Location": "http://example.com/.well-known/poppy.json"}, poppy.CheckReasonRedirect},
		{"permanent redirect without a location", http.StatusPermanentRedirect, nil, poppy.CheckReasonRedirect},
		{"not found", http.StatusNotFound, nil, poppy.CheckReasonNotFound},
		{"forbidden", http.StatusForbidden, nil, poppy.CheckReasonStatus},
		{"internal server error", http.StatusInternalServerError, nil, poppy.CheckReasonStatus},
		{"no content", http.StatusNoContent, nil, poppy.CheckReasonStatus},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				atomic.AddInt32(&hits, 1)
				for k, v := range tt.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tt.status)
			}))
			defer srv.Close()

			h := newTestHandler(t, srv, 3*time.Second)
			res := h.Check(context.Background(), testDomain, []byte(testPoppyJSON), []byte(testProtectedRsrc))
			if res.Verified || res.PoppyJSONCheck.Reason != tt.expect || res.OAuthProtectedResourceCheck.Reason != tt.expect {
				t.Errorf("Wrong match. expect: %s on both, got: %+v", tt.expect, res)
			}

			// a redirect is never followed: one request per document
			if got := atomic.LoadInt32(&hits); got != 2 {
				t.Errorf("Wrong match. expect: 2 requests, got: %d", got)
			}
		})
	}
}

func Test_Check_bodySize(t *testing.T) {
	// a document of exactly the limit is read completely (and does not match); one more byte is too large
	tests := []struct {
		name   string
		size   int
		expect poppy.CheckReason
	}{
		{"exactly the limit", testExactSizeBytes, poppy.CheckReasonMismatch},
		{"one byte over the limit", testOverSizeBytes, poppy.CheckReasonTooLarge},
		{"far over the limit", 4 * testOverSizeBytes, poppy.CheckReasonTooLarge},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := strings.Repeat("a", tt.size)
			srv := docServer(t, &body, &body)
			h := newTestHandler(t, srv, 5*time.Second)

			res := h.Check(context.Background(), testDomain, []byte(testPoppyJSON), []byte(testProtectedRsrc))
			if res.PoppyJSONCheck.Reason != tt.expect || res.OAuthProtectedResourceCheck.Reason != tt.expect {
				t.Errorf("Wrong match. expect: %s, got: %+v", tt.expect, res)
			}
		})
	}
}

func Test_Check_slowServer(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(2 * time.Second)
		_, _ = w.Write([]byte(testPoppyJSON))
	}))
	defer srv.Close()

	h := newTestHandler(t, srv, testShortTimeout)

	start := time.Now()
	res := h.Check(context.Background(), testDomain, []byte(testPoppyJSON), []byte(testProtectedRsrc))
	if res.Verified || res.PoppyJSONCheck.Reason != poppy.CheckReasonUnreachable || res.OAuthProtectedResourceCheck.Reason != poppy.CheckReasonUnreachable {
		t.Errorf("Wrong match. expect: unreachable on both, got: %+v", res)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Errorf("Wrong match. the timeout did not cut the requests. elapsed: %v", elapsed)
	}
}

func Test_Check_slowBody(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(2 * time.Second)
		_, _ = w.Write([]byte(testPoppyJSON))
	}))
	defer srv.Close()

	h := newTestHandler(t, srv, testShortTimeout)

	// the timeout of the client covers reading the body
	res := h.Check(context.Background(), testDomain, []byte(testPoppyJSON), []byte(testProtectedRsrc))
	if res.PoppyJSONCheck.Reason != poppy.CheckReasonUnreachable {
		t.Errorf("Wrong match. expect: unreachable, got: %+v", res.PoppyJSONCheck)
	}
}

func Test_Check_connectionRefused(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	dialer := &net.Dialer{Timeout: time.Second}
	dial := func(ctx context.Context, network string, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, addr)
	}
	h := newHandler(newGuardedClient(time.Second, dial, &tls.Config{MinVersion: tls.VersionTLS12}))

	res := h.Check(context.Background(), testDomain, []byte(testPoppyJSON), []byte(testProtectedRsrc))
	if res.Verified || res.PoppyJSONCheck.Reason != poppy.CheckReasonUnreachable || res.OAuthProtectedResourceCheck.Reason != poppy.CheckReasonUnreachable {
		t.Errorf("Wrong match. expect: unreachable on both, got: %+v", res)
	}
}

func Test_Check_certificateNotTrusted(t *testing.T) {
	srv := docServer(t, sp(testPoppyJSON), sp(testProtectedRsrc))

	dialer := &net.Dialer{Timeout: time.Second}
	dial := func(ctx context.Context, network string, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, srv.Listener.Addr().String())
	}
	// no trusted root: the server certificate is verified and refused
	h := newHandler(newGuardedClient(2*time.Second, dial, &tls.Config{MinVersion: tls.VersionTLS12}))

	res := h.Check(context.Background(), testDomain, []byte(testPoppyJSON), []byte(testProtectedRsrc))
	if res.Verified || res.PoppyJSONCheck.Reason != poppy.CheckReasonUnreachable {
		t.Errorf("Wrong match. expect: unreachable, got: %+v", res)
	}
}

// Test_Check_blockedMapping checks that an address refusal of the dialer becomes `blocked`, while other
// connection errors become `unreachable`.
func Test_Check_blockedMapping(t *testing.T) {
	dial := func(_ context.Context, network string, _ string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: network, Err: checkAddress(network, "10.0.0.5:443", nil)}
	}
	h := newHandler(newGuardedClient(time.Second, dial, &tls.Config{MinVersion: tls.VersionTLS12}))

	res := h.Check(context.Background(), testDomain, []byte(testPoppyJSON), []byte(testProtectedRsrc))
	if res.Verified || res.PoppyJSONCheck.Reason != poppy.CheckReasonBlocked || res.OAuthProtectedResourceCheck.Reason != poppy.CheckReasonBlocked {
		t.Errorf("Wrong match. expect: blocked on both, got: %+v", res)
	}
}

func Test_Check_refusedDomains(t *testing.T) {
	var dials int32
	dial := func(_ context.Context, _ string, _ string) (net.Conn, error) {
		atomic.AddInt32(&dials, 1)
		return nil, net.ErrClosed
	}
	h := newHandler(newGuardedClient(time.Second, dial, &tls.Config{MinVersion: tls.VersionTLS12}))

	tests := []struct {
		name   string
		domain string
	}{
		{"ip address", "10.0.0.5"},
		{"ip address with a port", "10.0.0.5:443"},
		{"domain with a port", "example.com:8443"},
		{"domain with a path", "example.com/x"},
		{"domain with user information", "user@example.com"},
		{"single label host", "localhost"},
		{"upper case", "Example.com"},
		{"empty", ""},
		{"scheme", "https://example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := h.Check(context.Background(), tt.domain, []byte(testPoppyJSON), []byte(testProtectedRsrc))
			if res.Verified || res.PoppyJSONCheck.Reason != poppy.CheckReasonBlocked || res.OAuthProtectedResourceCheck.Reason != poppy.CheckReasonBlocked {
				t.Errorf("Wrong match. expect: blocked on both, got: %+v", res)
			}
		})
	}

	if got := atomic.LoadInt32(&dials); got != 0 {
		t.Errorf("Wrong match. a refused domain must never be dialed. dials: %d", got)
	}
}

func Test_Check_canceledContext(t *testing.T) {
	srv := docServer(t, sp(testPoppyJSON), sp(testProtectedRsrc))
	h := newTestHandler(t, srv, 3*time.Second)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res := h.Check(ctx, testDomain, []byte(testPoppyJSON), []byte(testProtectedRsrc))
	if res.Verified || res.PoppyJSONCheck.Reason != poppy.CheckReasonUnreachable {
		t.Errorf("Wrong match. expect: unreachable, got: %+v", res)
	}
}

func Test_Check_requestHeaders(t *testing.T) {
	var got http.Header
	var gotMethod, gotPath string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		gotMethod = r.Method
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	h := newTestHandler(t, srv, 3*time.Second)
	_ = h.checkDocument(context.Background(), testDomain, pathPoppyJSON, nil)

	if gotMethod != http.MethodGet || gotPath != pathPoppyJSON {
		t.Errorf("Wrong match. method: %s, path: %s", gotMethod, gotPath)
	}
	if got.Get("Accept") != "application/json" || got.Get("User-Agent") != userAgent {
		t.Errorf("Wrong match. headers: %v", got)
	}
	if got.Get("Authorization") != "" || got.Get("Cookie") != "" {
		t.Errorf("Wrong match. no credential may be sent: %v", got)
	}
}

func Test_newGuardedClient(t *testing.T) {
	client := newGuardedClient(time.Second, nil, nil)
	if client.Timeout != time.Second {
		t.Errorf("Wrong match. timeout: %v", client.Timeout)
	}

	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Wrong match. transport: %T", client.Transport)
	}
	if tr.Proxy != nil {
		t.Errorf("Wrong match. no proxy may be used")
	}
	if !tr.DisableCompression || !tr.DisableKeepAlives || tr.ForceAttemptHTTP2 {
		t.Errorf("Wrong match. compression, keep-alive and HTTP/2 must be off")
	}
	if tr.MaxResponseHeaderBytes != 16<<10 {
		t.Errorf("Wrong match. header limit: %d", tr.MaxResponseHeaderBytes)
	}
	if err := client.CheckRedirect(nil, nil); err != http.ErrUseLastResponse {
		t.Errorf("Wrong match. a redirect must not be followed. got: %v", err)
	}
}

func Test_NewDomainCheckHandler(t *testing.T) {
	res := NewDomainCheckHandler()

	h, ok := res.(*handler)
	if !ok || h.client == nil || h.client.Timeout != requestTimeout {
		t.Errorf("Wrong match. got: %#v", res)
	}
}

// Test_Check_ignoresProxyEnvironment sets the proxy variables of the process: the requests still go to
// the dialed server, never to the proxy.
func Test_Check_ignoresProxyEnvironment(t *testing.T) {
	var proxyHits int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&proxyHits, 1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()

	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("https_proxy", proxy.URL)
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("ALL_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")

	srv := docServer(t, sp(testPoppyJSON), sp(testProtectedRsrc))
	h := newTestHandler(t, srv, 3*time.Second)

	res := h.Check(context.Background(), testDomain, []byte(testPoppyJSON), []byte(testProtectedRsrc))
	if !res.Verified {
		t.Errorf("Wrong match. expect: verified, got: %+v", res)
	}
	if got := atomic.LoadInt32(&proxyHits); got != 0 {
		t.Errorf("Wrong match. the proxy must not be used. hits: %d", got)
	}
}

// Test_Check_http2NotNegotiated uses a server that offers HTTP/2: the guarded client stays on HTTP/1.1.
func Test_Check_http2NotNegotiated(t *testing.T) {
	var proto string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proto = r.Proto
		_, _ = w.Write([]byte(testPoppyJSON))
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	h := newTestHandler(t, srv, 3*time.Second)
	res := h.checkDocument(context.Background(), testDomain, pathPoppyJSON, []byte(testPoppyJSON))
	if !res.Verified {
		t.Fatalf("Wrong match. expect: verified, got: %+v", res)
	}
	if proto != "HTTP/1.1" {
		t.Errorf("Wrong match. expect: HTTP/1.1, got: %s", proto)
	}
}
