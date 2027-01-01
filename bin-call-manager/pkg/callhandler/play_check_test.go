package callhandler

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"monorepo/bin-common-handler/pkg/netguard"
)

// playCheckNet is the network of a checker test: every name and address is public or internal by the
// rules of netguard, and the dial function leads the public addresses to a local test server.
type playCheckNet struct {
	mu     sync.Mutex
	dialed []string
	routes map[string]string // dialed address -> address of the local server
	errs   map[string]error  // dialed address -> dial error
}

func (n *playCheckNet) dial(ctx context.Context, address string) (net.Conn, error) {
	n.mu.Lock()
	n.dialed = append(n.dialed, address)
	n.mu.Unlock()

	if err, ok := n.errs[address]; ok {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: err}
	}
	target, ok := n.routes[address]
	if !ok {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ENETUNREACH}
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", target)
}

func (n *playCheckNet) dials() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return strings.Join(n.dialed, ",")
}

func newTestPlayChecker(n *playCheckNet, names map[string][]string) *playChecker {
	return &playChecker{
		resolver: &fakeHostResolver{addrs: names},
		dial:     n.dial,
		timeout:  playCheckTimeout,
	}
}

func Test_playChecker_Check(t *testing.T) {
	var mu sync.Mutex
	var requests []string

	slow := make(chan struct{})
	t.Cleanup(func() { close(slow) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, _ := r.BasicAuth()
		mu.Lock()
		requests = append(requests, r.Method+" "+r.Host+r.URL.Path)
		mu.Unlock()

		redirect := func(code int, location ...string) {
			for _, l := range location {
				w.Header().Add("Location", l)
			}
			w.WriteHeader(code)
		}

		switch r.URL.Path {
		case "/audio.wav", "/final.wav":
			_, _ = w.Write([]byte("RIFF"))
		case "/missing.wav":
			w.WriteHeader(http.StatusNotFound)
		case "/chain":
			redirect(http.StatusFound, "http://raw.test/final.wav")
		case "/relative":
			redirect(http.StatusMovedPermanently, "final.wav")
		case "/protocol-relative":
			redirect(http.StatusSeeOther, "//raw.test/final.wav")
		case "/no-location":
			w.WriteHeader(http.StatusNotModified)
		case "/inside":
			redirect(http.StatusFound, "http://10.0.0.1/x")
		case "/inside-name":
			redirect(http.StatusTemporaryRedirect, "http://inside.test/x")
		case "/inside-300":
			redirect(http.StatusMultipleChoices, "http://127.0.0.1/x")
		case "/inside-protocol-relative":
			redirect(http.StatusFound, "//169.254.169.254/x")
		case "/slashes":
			redirect(http.StatusFound, "///127.0.0.1/x")
		case "/backslash":
			redirect(http.StatusFound, `/\\127.0.0.1/x`)
		case "/scheme":
			redirect(http.StatusFound, "ftp://raw.test/x")
		case "/two-at":
			redirect(http.StatusFound, "http://a@b@raw.test/final.wav")
		case "/two-locations":
			redirect(http.StatusFound, "http://raw.test/final.wav", "http://10.0.0.1/x")
		case "/empty-location":
			redirect(http.StatusFound, "")
		case "/unparsable":
			redirect(http.StatusFound, "http://raw.test/%zz")
		case "/loop":
			redirect(http.StatusFound, "/loop")
		case "/auth":
			if user != "user" || password != "secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			redirect(http.StatusFound, "http://10.0.0.1/x")
		case "/slow":
			select {
			case <-slow:
			case <-r.Context().Done():
			}
		default:
			redirect(http.StatusFound, r.URL.Path+"x")
		}
	}))
	t.Cleanup(srv.Close)
	local := srv.Listener.Addr().String()

	names := map[string][]string{
		"play.test":    {"93.184.216.34"},
		"raw.test":     {"93.184.216.35"},
		"inside.test":  {"10.1.1.1"},
		"mixed.test":   {"93.184.216.34", "127.0.0.1"},
		"refused.test": {"93.184.216.40", "93.184.216.41"},
		"partly.test":  {"93.184.216.40", "93.184.216.42"},
		"second.test":  {"93.184.216.40", "93.184.216.34"},
		"timeout.test": {"93.184.216.43"},
		"empty.test":   {},
	}

	tests := []struct {
		name string
		urls []string

		expectOK      bool
		expectErr     error
		expectErrText string
	}{
		{name: "public file", urls: []string{"http://play.test/audio.wav"}, expectOK: true},
		{name: "no url", urls: []string{}, expectOK: true},
		{name: "the same url twice", urls: []string{"http://play.test/audio.wav", "http://play.test/audio.wav"}, expectOK: true},
		{name: "answer without audio", urls: []string{"http://play.test/missing.wav"}, expectOK: true},
		{name: "redirect to a public host", urls: []string{"http://play.test/chain"}, expectOK: true},
		{name: "relative redirect", urls: []string{"http://play.test/relative"}, expectOK: true},
		{name: "protocol relative redirect", urls: []string{"http://play.test/protocol-relative"}, expectOK: true},
		{name: "3xx without a location", urls: []string{"http://play.test/no-location"}, expectOK: true},
		{name: "3xx with an empty location", urls: []string{"http://play.test/empty-location"}, expectOK: true},
		{name: "second address answers", urls: []string{"http://second.test/audio.wav"}, expectOK: true},
		{name: "first server refuses the connection", urls: []string{"http://refused.test/audio.wav"}, expectOK: true},

		{name: "internal address", urls: []string{"http://10.0.0.1/audio.wav"}, expectErr: netguard.ErrBlocked},
		{name: "internal name", urls: []string{"http://inside.test/audio.wav"}, expectErr: netguard.ErrBlocked},
		{name: "one address is internal", urls: []string{"http://mixed.test/audio.wav"}, expectErr: netguard.ErrBlocked},
		{name: "one url of several is internal", urls: []string{"http://play.test/audio.wav", "http://inside.test/a.wav"}, expectErr: netguard.ErrBlocked},
		{name: "decimal address", urls: []string{"http://2130706433/"}, expectErr: netguard.ErrInvalidURL},
		{name: "hexadecimal address", urls: []string{"http://0x7f000001/"}, expectErr: netguard.ErrInvalidURL},
		{name: "local sound name", urls: []string{"hello-world"}, expectErr: netguard.ErrInvalidURL},
		{name: "unknown name", urls: []string{"http://unknown.test/a.wav"}, expectErrText: "no such host"},
		{name: "name without address", urls: []string{"http://empty.test/a.wav"}, expectErrText: "no address"},
		{name: "one address refuses and one is unreachable", urls: []string{"http://partly.test/a.wav"}, expectErr: syscall.ENETUNREACH},
		{name: "connection times out", urls: []string{"http://timeout.test/a.wav"}, expectErr: syscall.ETIMEDOUT},
		{name: "redirect to an internal address", urls: []string{"http://play.test/inside"}, expectErr: netguard.ErrBlocked},
		{name: "redirect to an internal name", urls: []string{"http://play.test/inside-name"}, expectErr: netguard.ErrBlocked},
		{name: "300 redirect to an internal address", urls: []string{"http://play.test/inside-300"}, expectErr: netguard.ErrBlocked},
		{name: "protocol relative redirect inside", urls: []string{"http://play.test/inside-protocol-relative"}, expectErr: netguard.ErrBlocked},
		{name: "redirect with three slashes", urls: []string{"http://play.test/slashes"}, expectErr: netguard.ErrInvalidURL},
		{name: "redirect with a backslash", urls: []string{"http://play.test/backslash"}, expectErr: netguard.ErrInvalidURL},
		{name: "redirect to another scheme", urls: []string{"http://play.test/scheme"}, expectErr: netguard.ErrInvalidURL},
		{name: "redirect with two at signs", urls: []string{"http://play.test/two-at"}, expectErr: netguard.ErrInvalidURL},
		{name: "redirect with two locations", urls: []string{"http://play.test/two-locations"}, expectErrText: "more than one location"},
		{name: "redirect that cannot be parsed", urls: []string{"http://play.test/unparsable"}, expectErr: netguard.ErrInvalidURL},
		{name: "endless redirect", urls: []string{"http://play.test/loop"}, expectErrText: "stopped after 8 redirects"},
		{name: "redirect behind basic auth", urls: []string{"http://user:secret@play.test/auth"}, expectErr: netguard.ErrBlocked},
		{name: "server does not answer", urls: []string{"http://play.test/slow"}, expectErr: context.DeadlineExceeded},
		{
			// more urls than can be checked at the same time: the ones that do not start are refused too.
			name: "urls that do not start in time",
			urls: []string{
				"http://play.test/slow?1", "http://play.test/slow?2", "http://play.test/slow?3",
				"http://play.test/slow?4", "http://play.test/slow?5", "http://play.test/slow?6",
			},
			expectErr: context.DeadlineExceeded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := &playCheckNet{
				routes: map[string]string{"93.184.216.34:80": local, "93.184.216.35:80": local},
				errs: map[string]error{
					"93.184.216.40:80": syscall.ECONNREFUSED,
					"93.184.216.41:80": syscall.ECONNREFUSED,
					"93.184.216.42:80": syscall.ENETUNREACH,
					"93.184.216.43:80": syscall.ETIMEDOUT,
				},
			}
			h := newTestPlayChecker(n, names)
			h.timeout = 500 * time.Millisecond

			err := h.Check(context.Background(), tt.urls)
			switch {
			case tt.expectOK:
				if err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
			case tt.expectErr != nil:
				if !errors.Is(err, tt.expectErr) {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
			default:
				if err == nil || !strings.Contains(err.Error(), tt.expectErrText) {
					t.Errorf("Wrong match. expect: %s, got: %v", tt.expectErrText, err)
				}
			}
			if err != nil && (strings.Contains(err.Error(), "http://") || strings.Contains(err.Error(), "secret")) {
				t.Errorf("Wrong match. the error holds a url: %v", err)
			}

			// no connection to an internal address, whatever the url and the redirects are.
			for _, dialed := range strings.Split(n.dials(), ",") {
				if dialed != "" && !strings.HasPrefix(dialed, "93.184.216.") {
					t.Errorf("Wrong match. dialed an internal address: %s", dialed)
				}
			}
		})
	}

	mu.Lock()
	defer mu.Unlock()
	for _, r := range requests {
		if !strings.HasPrefix(r, "GET play.test") && !strings.HasPrefix(r, "GET raw.test") && !strings.HasPrefix(r, "GET second.test") {
			t.Errorf("Wrong match. unexpected request: %s", r)
		}
	}
}

// Test_playChecker_Check_redirectRefused checks that a refused connection is accepted on the first
// address only.
func Test_playChecker_Check_redirectRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://down.test/a.wav", http.StatusFound)
	}))
	defer srv.Close()

	n := &playCheckNet{
		routes: map[string]string{"93.184.216.34:80": srv.Listener.Addr().String()},
		errs:   map[string]error{"93.184.216.40:80": syscall.ECONNREFUSED},
	}
	h := newTestPlayChecker(n, map[string][]string{"play.test": {"93.184.216.34"}, "down.test": {"93.184.216.40"}})

	err := h.Check(context.Background(), []string{"http://play.test/a.wav"})
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("Wrong match. expect: ECONNREFUSED, got: %v", err)
	}
}

func Test_playChecker_Check_https(t *testing.T) {
	var serverName string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverName = r.TLS.ServerName
		http.Redirect(w, r, "http://10.0.0.1/x", http.StatusFound)
	}))
	srv.StartTLS()
	defer srv.Close()

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())

	n := &playCheckNet{routes: map[string]string{"93.184.216.34:443": srv.Listener.Addr().String()}}
	// the certificate of the test server is for example.com
	h := newTestPlayChecker(n, map[string][]string{"example.com": {"93.184.216.34"}, "other.test": {"93.184.216.34"}})
	h.tls = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}

	if err := h.Check(context.Background(), []string{"https://example.com/a.wav"}); !errors.Is(err, netguard.ErrBlocked) {
		t.Errorf("Wrong match. expect: ErrBlocked, got: %v", err)
	}
	if serverName != "example.com" {
		t.Errorf("Wrong match. expect server name: example.com, got: %s", serverName)
	}
	if err := h.Check(context.Background(), []string{"https://other.test/a.wav"}); err == nil {
		t.Errorf("Wrong match. expect: a certificate error, got: ok")
	}
}

// Test_newPlayChecker checks that the production dialer refuses an internal address by itself.
func Test_newPlayChecker(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("could not listen: %v", err)
	}
	defer func() { _ = l.Close() }()

	h := newPlayChecker()
	conn, err := h.dial(context.Background(), l.Addr().String())
	if conn != nil {
		_ = conn.Close()
	}
	if !errors.Is(err, netguard.ErrBlocked) {
		t.Errorf("Wrong match. expect: ErrBlocked, got: %v", err)
	}
	if h.timeout != 3*time.Second {
		t.Errorf("Wrong match. expect: 3s, got: %v", h.timeout)
	}
}

// Test_playChecker_Check_limits checks the limit of one connection attempt, the number of URLs that are
// checked at the same time and the refusal of a check that has no time left.
func Test_playChecker_Check_limits(t *testing.T) {
	var running, most atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := running.Add(1)
		defer running.Add(-1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}))
	defer srv.Close()

	n := &playCheckNet{routes: map[string]string{"93.184.216.34:80": srv.Listener.Addr().String()}}
	h := newTestPlayChecker(n, map[string][]string{"play.test": {"93.184.216.34"}})

	urls := []string{}
	for i := range 12 {
		urls = append(urls, fmt.Sprintf("http://play.test/%d.wav", i))
	}
	if err := h.Check(context.Background(), urls); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	if most.Load() != playCheckConcurrency {
		t.Errorf("Wrong match. expect: %d checks at the same time, got: %d", playCheckConcurrency, most.Load())
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := h.Check(ctx, urls); !errors.Is(err, context.Canceled) {
		t.Errorf("Wrong match. expect: context.Canceled, got: %v", err)
	}

	var left time.Duration
	h.dial = func(ctx context.Context, _ string) (net.Conn, error) {
		deadline, _ := ctx.Deadline()
		left = time.Until(deadline)
		return nil, syscall.ENETUNREACH
	}
	if err := h.Check(context.Background(), urls[:1]); err == nil {
		t.Errorf("Wrong match. expect: error, got: ok")
	}
	if left <= 0 || left > playCheckDialTimeout {
		t.Errorf("Wrong match. expect a connection attempt limited to %v, got: %v", playCheckDialTimeout, left)
	}
}
