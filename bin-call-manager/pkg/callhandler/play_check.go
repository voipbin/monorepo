package callhandler

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"monorepo/bin-common-handler/pkg/netguard"
)

// Asterisk connects to a play URL by itself, so the URL is checked before it is handed over.
const (
	playCheckTimeout     = 3 * time.Second         // limit of the check of all URLs of one play
	playCheckDialTimeout = 1500 * time.Millisecond // limit of one connection attempt
	playCheckConcurrency = 5                       // URLs that are checked at the same time
	playCheckRedirects   = 8                       // max_redirects default of the Asterisk http media cache
)

// playURLChecker judges the URLs of a play before they are handed to Asterisk.
type playURLChecker interface {
	Check(ctx context.Context, urls []string) error
}

// playChecker is the playURLChecker of the service.
type playChecker struct {
	resolver netguard.Resolver
	dial     func(ctx context.Context, address string) (net.Conn, error)
	tls      *tls.Config
	timeout  time.Duration
}

// newPlayChecker returns the checker that connects to public addresses only.
func newPlayChecker() *playChecker {
	dialer := &net.Dialer{
		Timeout: playCheckDialTimeout,
		Control: netguard.Control,
	}

	return &playChecker{
		resolver: net.DefaultResolver,
		dial: func(ctx context.Context, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", address)
		},
		timeout: playCheckTimeout,
	}
}

// Check returns nil if every URL leads to public addresses only, following its redirects.
// A URL that is not checked in time is refused. No error holds a URL.
func (h *playChecker) Check(ctx context.Context, urls []string) error {
	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()

	var wg sync.WaitGroup
	var once sync.Once
	var res error
	fail := func(index int, err error) {
		once.Do(func() {
			res = fmt.Errorf("the play url is refused. index: %d: %w", index, err)
			cancel()
		})
	}

	slots := make(chan struct{}, playCheckConcurrency)
	seen := map[string]bool{}
	for i, u := range urls {
		if seen[u] {
			continue
		}
		seen[u] = true

		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if errCtx := ctx.Err(); errCtx != nil {
			fail(i, errCtx)
			break
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()

			if err := h.checkURL(ctx, u); err != nil {
				fail(i, err)
			}
		}()
	}
	wg.Wait()

	return res
}

// checkURL requests the URL and every URL it redirects to.
func (h *playChecker) checkURL(ctx context.Context, raw string) error {
	target, err := netguard.ParseURL(raw)
	if err != nil {
		return err
	}

	for hop := 0; ; hop++ {
		conn, err := h.connect(ctx, target)
		if err != nil {
			// The first server refuses the connection: it has sent nothing, and Asterisk may still
			// play the file from its cache while that server is down.
			if hop == 0 && errors.Is(err, syscall.ECONNREFUSED) && ctx.Err() == nil {
				return nil
			}
			return err
		}

		next, err := h.request(ctx, target, conn)
		if err != nil {
			return err
		}
		if next == nil {
			return nil
		}
		if hop >= playCheckRedirects {
			return fmt.Errorf("stopped after %d redirects", playCheckRedirects)
		}
		target = next
	}
}

// connect resolves the host of the URL and connects to one of its addresses.
// It returns syscall.ECONNREFUSED only if every address refused the connection.
func (h *playChecker) connect(ctx context.Context, target *url.URL) (net.Conn, error) {
	addrs, err := netguard.Resolve(ctx, h.resolver, target.Hostname())
	if err != nil {
		return nil, err
	}

	port := target.Port()
	if port == "" {
		port = "80"
		if target.Scheme == "https" {
			port = "443"
		}
	}

	var refused, other error
	for _, addr := range addrs {
		conn, err := h.dialOne(ctx, addr, port)
		switch {
		case err == nil:
			return conn, nil
		case errors.Is(err, syscall.ECONNREFUSED):
			refused = err
		default:
			other = err
		}
	}

	if other != nil {
		return nil, fmt.Errorf("could not connect: %w", other)
	}

	return nil, fmt.Errorf("could not connect: %w", refused)
}

func (h *playChecker) dialOne(ctx context.Context, addr netip.Addr, port string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, playCheckDialTimeout)
	defer cancel()

	return h.dial(ctx, net.JoinHostPort(addr.String(), port))
}

// request sends the GET request over the given connection and returns the redirect target of the
// answer, or nil if the answer is not a redirect. The body of the answer is not read.
func (h *playChecker) request(ctx context.Context, target *url.URL, conn net.Conn) (*url.URL, error) {
	defer func() { _ = conn.Close() }()

	var used bool
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			// one connection to the address that has been judged, and no other one
			if used {
				return nil, errors.New("the connection has been used")
			}
			used = true
			return conn, nil
		},
		TLSClientConfig:        h.tls,
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 64 << 10,
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, errors.New("could not create the request")
	}
	// libcurl sends the user information of the URL, so the check does the same.
	if target.User != nil {
		password, _ := target.User.Password()
		req.SetBasicAuth(target.User.Username(), password)
	}

	resp, err := transport.RoundTrip(req)
	if err != nil {
		return nil, fmt.Errorf("could not get an answer: %w", err)
	}
	_ = resp.Body.Close()

	// libcurl follows the Location of every 3xx answer.
	if resp.StatusCode < 300 || resp.StatusCode > 399 {
		return nil, nil
	}

	return redirectTarget(target, resp.Header.Values("Location"))
}

// redirectTarget returns the URL that the Location of a redirect answer leads to, or nil without one.
func redirectTarget(base *url.URL, locations []string) (*url.URL, error) {
	if len(locations) == 0 {
		return nil, nil
	}
	if len(locations) > 1 {
		return nil, errors.New("the redirect has more than one location")
	}

	location := locations[0]
	if location == "" {
		return nil, nil
	}
	if strings.HasPrefix(location, "///") || strings.Contains(location, `\`) {
		return nil, fmt.Errorf("%w: the redirect location", netguard.ErrInvalidURL)
	}

	ref, err := url.Parse(location)
	if err != nil {
		return nil, fmt.Errorf("%w: the redirect location", netguard.ErrInvalidURL)
	}

	// a location with its own authority is judged as it is written, because writing it again
	// changes what another parser reads.
	switch {
	case ref.Scheme != "":
		return netguard.ParseURL(location)
	case strings.HasPrefix(location, "//"):
		return netguard.ParseURL(base.Scheme + ":" + location)
	default:
		return netguard.ParseURL(base.ResolveReference(ref).String())
	}
}
