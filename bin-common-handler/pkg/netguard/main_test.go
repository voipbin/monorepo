package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func Test_IsAllowedIP(t *testing.T) {
	tests := []struct {
		name string
		ip   string
		want bool
	}{
		{"public v4", "8.8.8.8", true},
		{"public v4 2", "93.184.216.34", true},
		{"public v6", "2606:4700:4700::1111", true},
		{"mapped public", "::ffff:8.8.8.8", true},

		{"unspecified v4", "0.0.0.0", false},
		{"this network", "0.1.2.3", false},
		{"loopback", "127.0.0.1", false},
		{"loopback other", "127.5.5.5", false},
		{"private 10", "10.0.0.1", false},
		{"private 172", "172.16.0.1", false},
		{"private 192", "192.168.1.100", false},
		{"link local", "169.254.169.254", false},
		{"carrier grade nat", "100.64.0.1", false},
		{"carrier grade nat end", "100.127.255.255", false},
		{"protocol assignment", "192.0.0.8", false},
		{"documentation 1", "192.0.2.1", false},
		{"documentation 2", "198.51.100.1", false},
		{"documentation 3", "203.0.113.5", false},
		{"benchmark", "198.18.0.1", false},
		{"6to4 relay", "192.88.99.1", false},
		{"multicast", "224.0.0.1", false},
		{"reserved", "240.0.0.1", false},
		{"broadcast", "255.255.255.255", false},
		{"unspecified v6", "::", false},
		{"loopback v6", "::1", false},
		{"unique local", "fd00::1", false},
		{"link local v6", "fe80::1", false},
		{"site local", "fec0::1", false},
		{"zone", "2606:4700:4700::1111%eth0", false},
		{"mapped loopback", "::ffff:127.0.0.1", false},
		{"mapped private", "::ffff:10.0.0.1", false},
		{"mapped metadata", "::ffff:169.254.169.254", false},
		{"translated", "::ffff:0:10.0.0.1", false},
		{"compatible", "::10.0.0.1", false},
		{"nat64", "64:ff9b::a00:1", false},
		{"nat64 local", "64:ff9b:1::a00:1", false},
		{"6to4", "2002:a00:1::1", false},
		{"teredo", "2001::1", false},
		{"documentation v6", "2001:db8::1", false},
		{"multicast v6", "ff02::1", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ip := netip.MustParseAddr(tt.ip)
			if got := IsAllowedIP(ip); got != tt.want {
				t.Errorf("Wrong match. ip: %s, expect: %v, got: %v", tt.ip, tt.want, got)
			}
		})
	}
}

func Test_Control(t *testing.T) {
	tests := []struct {
		name    string
		address string
		want    bool
	}{
		{"public v4", "8.8.8.8:443", true},
		{"public v6", "[2606:4700:4700::1111]:8080", true},
		{"internal", "10.0.0.1:443", false},
		{"internal v6", "[::1]:443", false},
		{"no port", "8.8.8.8", false},
		{"name", "example.com:443", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Control("tcp", tt.address, nil)
			if tt.want != (err == nil) {
				t.Errorf("Wrong match. address: %s, expect allowed: %v, got: %v", tt.address, tt.want, err)
			}
			if err != nil && !errors.Is(err, ErrBlocked) {
				t.Errorf("Wrong match. expect: ErrBlocked, got: %v", err)
			}
		})
	}
}

type fakeResolver struct {
	addrs []netip.Addr
	err   error
}

func (r *fakeResolver) LookupNetIP(_ context.Context, _, _ string) ([]netip.Addr, error) {
	return r.addrs, r.err
}

func Test_Resolve(t *testing.T) {
	addr := netip.MustParseAddr

	tests := []struct {
		name string

		host     string
		resolver *fakeResolver

		expect    []netip.Addr
		expectErr error
		expectAny bool
	}{
		{name: "public literal", host: "8.8.8.8", expect: []netip.Addr{addr("8.8.8.8")}},
		{name: "mapped literal", host: "::ffff:8.8.8.8", expect: []netip.Addr{addr("8.8.8.8")}},
		{name: "internal literal", host: "10.0.0.1", expectErr: ErrBlocked},
		{
			name: "ipv4 first", host: "a.test",
			resolver: &fakeResolver{addrs: []netip.Addr{addr("2606:4700:4700::1111"), addr("::ffff:1.1.1.1"), addr("8.8.8.8")}},
			expect:   []netip.Addr{addr("1.1.1.1"), addr("8.8.8.8"), addr("2606:4700:4700::1111")},
		},
		{
			name: "ipv4 stays first", host: "a.test",
			resolver: &fakeResolver{addrs: []netip.Addr{addr("8.8.8.8"), addr("2606:4700:4700::1111"), addr("1.1.1.1")}},
			expect:   []netip.Addr{addr("8.8.8.8"), addr("1.1.1.1"), addr("2606:4700:4700::1111")},
		},
		{name: "name resolves inside", host: "a.test", resolver: &fakeResolver{addrs: []netip.Addr{addr("10.0.0.1")}}, expectErr: ErrBlocked},
		{name: "one of the addresses is inside", host: "a.test", resolver: &fakeResolver{addrs: []netip.Addr{addr("8.8.8.8"), addr("127.0.0.1")}}, expectErr: ErrBlocked},
		{name: "no address", host: "a.test", resolver: &fakeResolver{}, expectAny: true},
		{name: "lookup failure", host: "a.test", resolver: &fakeResolver{err: fmt.Errorf("boom")}, expectAny: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Resolve(context.Background(), tt.resolver, tt.host)
			if tt.expectErr != nil || tt.expectAny {
				if err == nil || (tt.expectErr != nil && !errors.Is(err, tt.expectErr)) {
					t.Errorf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if fmt.Sprint(res) != fmt.Sprint(tt.expect) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, res)
			}
		})
	}
}

// testControl treats 127.0.0.1 as a public address and everything else as an internal one.
func testControl(_ string, address string, _ syscall.RawConn) error {
	if host, _, err := net.SplitHostPort(address); err != nil || host != "127.0.0.1" {
		return ErrBlocked
	}
	return nil
}

// startServer starts a server on the given IP and counts the connections it receives.
func startServer(t *testing.T, ip string, port string, handler http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()

	l, err := net.Listen("tcp", net.JoinHostPort(ip, port))
	if err != nil {
		t.Skipf("could not listen on %s: %v", ip, err)
	}

	count := &atomic.Int32{}
	s := httptest.NewUnstartedServer(handler)
	_ = s.Listener.Close()
	s.Listener = l
	s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			count.Add(1)
		}
	}
	s.Start()
	t.Cleanup(s.Close)

	return s, count
}

// startDNS starts a name server that answers every A query with the given addresses.
func startDNS(t *testing.T, ips ...string) *net.Resolver {
	t.Helper()

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("could not listen: %v", err)
	}
	t.Cleanup(func() { _ = pc.Close() })

	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, errRead := pc.ReadFrom(buf)
			if errRead != nil {
				return
			}

			var req dnsmessage.Message
			if req.Unpack(buf[:n]) != nil || len(req.Questions) == 0 {
				continue
			}

			res := dnsmessage.Message{
				Header:    dnsmessage.Header{ID: req.ID, Response: true, Authoritative: true},
				Questions: req.Questions,
			}
			if q := req.Questions[0]; q.Type == dnsmessage.TypeA {
				for _, ip := range ips {
					res.Answers = append(res.Answers, dnsmessage.Resource{
						Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET},
						Body:   &dnsmessage.AResource{A: netip.MustParseAddr(ip).As4()},
					})
				}
			}
			out, errPack := res.Pack()
			if errPack != nil {
				continue
			}
			_, _ = pc.WriteTo(out, from)
		}
	}()

	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "udp", pc.LocalAddr().String())
		},
	}
}

func Test_NewHTTPClient_internalAddress(t *testing.T) {
	s, count := startServer(t, "127.0.0.1", "0", func(w http.ResponseWriter, _ *http.Request) {})

	res, err := NewHTTPClient(5 * time.Second).Get(s.URL)
	if err == nil {
		_ = res.Body.Close()
	}
	if !errors.Is(err, ErrBlocked) {
		t.Errorf("Wrong match. expect: ErrBlocked, got: %v", err)
	}
	if count.Load() != 0 {
		t.Errorf("Wrong match. expect: 0 connections, got: %d", count.Load())
	}
}

func Test_NewHTTPClient_noProxy(t *testing.T) {
	transport, ok := NewHTTPClient(time.Second).Transport.(*http.Transport)
	if !ok || transport.Proxy != nil {
		t.Errorf("Wrong match. expect: a transport without a proxy, got: %#v", transport)
	}
}

func Test_newHTTPClient_destinations(t *testing.T) {
	public, publicCount := startServer(t, "127.0.0.1", "0", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/inside":
			_, port, _ := net.SplitHostPort(r.Host)
			http.Redirect(w, r, "http://127.0.0.2:"+port+"/x", http.StatusFound)
		case "/inside-name":
			http.Redirect(w, r, "http://127.0.0.2.invalid-redirect.test/x", http.StatusTemporaryRedirect)
		case "/ftp":
			http.Redirect(w, r, "ftp://example.com/x", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/moved":
			http.Redirect(w, r, "/ok", http.StatusMovedPermanently)
		default:
			_, _ = w.Write([]byte("ok"))
		}
	})
	_, port, _ := net.SplitHostPort(public.Listener.Addr().String())
	_, internalCount := startServer(t, "127.0.0.2", port, func(w http.ResponseWriter, _ *http.Request) {})

	tests := []struct {
		name string

		url string
		dns []string

		expectBlocked  bool
		expectErr      string
		expectInternal int32
	}{
		{name: "public address", url: "http://127.0.0.1:" + port + "/ok"},
		{name: "redirect to an allowed page", url: "http://127.0.0.1:" + port + "/moved"},
		{name: "name resolves inside", url: "http://inside.test:" + port + "/ok", dns: []string{"127.0.0.2"}, expectBlocked: true},
		{name: "one of the addresses is inside", url: "http://mixed.test:" + port + "/ok", dns: []string{"127.0.0.2", "127.0.0.1"}},
		{name: "redirect to an internal address", url: "http://127.0.0.1:" + port + "/inside", expectBlocked: true},
		{name: "redirect to an internal name", url: "http://127.0.0.1:" + port + "/inside-name", dns: []string{"127.0.0.2"}, expectBlocked: true},
		{name: "redirect to another scheme", url: "http://127.0.0.1:" + port + "/ftp", expectBlocked: true},
		{name: "endless redirect", url: "http://127.0.0.1:" + port + "/loop", expectErr: "stopped after 10 redirects"},
		{name: "another scheme", url: "file:///etc/hostname", expectErr: "unsupported protocol scheme"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publicBefore := publicCount.Load()

			client := newHTTPClient(5*time.Second, testControl, startDNS(t, tt.dns...))
			defer client.CloseIdleConnections()

			res, err := client.Get(tt.url)
			if err == nil {
				_ = res.Body.Close()
			}

			switch {
			case tt.expectBlocked:
				if !errors.Is(err, ErrBlocked) {
					t.Errorf("Wrong match. expect: ErrBlocked, got: %v", err)
				}
			case tt.expectErr != "":
				if err == nil || !strings.Contains(err.Error(), tt.expectErr) {
					t.Errorf("Wrong match. expect: %s, got: %v", tt.expectErr, err)
				}
			default:
				if err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
				if publicCount.Load() == publicBefore {
					t.Errorf("Wrong match. expect: a connection to the public server")
				}
			}

			if got := internalCount.Load(); got != tt.expectInternal {
				t.Errorf("Wrong match. expect internal connections: %d, got: %d", tt.expectInternal, got)
			}
		})
	}
}
