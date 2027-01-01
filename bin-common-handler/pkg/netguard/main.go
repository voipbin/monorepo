// Package netguard keeps connections to destinations that a customer supplied on public addresses.
//
// A service that connects to such a destination uses NewHTTPClient, or Control as the hook of its own
// net.Dialer, so that the address of every connection is judged at the moment it is made. A service
// that only hands a destination over to another program uses Resolve and ParseURL.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"syscall"
	"time"
)

// ErrBlocked marks a destination that is not allowed.
var ErrBlocked = errors.New("the address is not allowed")

// maxRedirects is the number of requests of one redirect chain, the same as the default of net/http.
const maxRedirects = 10

// refusedPrefixes are the ranges that are refused although they are global unicast addresses to net/netip.
// They follow the IANA IPv4 and IPv6 Special-Purpose Address Registries: documentation, translation, tunnel,
// reserved, shared-address, protocol-assignment, anycast and benchmarking ranges, and two deprecated ranges.
// Private, loopback, link-local, multicast, unspecified and broadcast addresses are refused by the
// classifiers of net/netip.
var refusedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"),
	netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.175.48.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),

	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("::ffff:0:0:0/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("100:0:0:1::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2620:4f:8000::/48"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("5f00::/16"),
	netip.MustParsePrefix("fec0::/10"),
}

// IsAllowedIP returns true if a connection to the address is allowed.
// An IPv4-mapped IPv6 address is judged as the IPv4 address it carries.
func IsAllowedIP(ip netip.Addr) bool {
	ip = ip.Unmap()

	if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}

	for _, p := range refusedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}

	return true
}

// Control is a net.Dialer.Control hook: address is the resolved peer address of one connection attempt.
// Every address of a host name is judged on its own, so a refused address is never connected to.
func Control(network string, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: could not parse the dial address", ErrBlocked)
	}

	ip, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: the dial address is not an IP address", ErrBlocked)
	}
	if !IsAllowedIP(ip) {
		return fmt.Errorf("%w: %s (%s)", ErrBlocked, ip, network)
	}

	return nil
}

// Resolver looks up the addresses of a host name. *net.Resolver is one.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Resolve returns the addresses of the host, which is a host name or an IP address, IPv4 addresses first.
// If any of them is not allowed the whole host is refused with ErrBlocked.
// It is for a caller that cannot judge the address at the moment of the connection.
func Resolve(ctx context.Context, resolver Resolver, host string) ([]netip.Addr, error) {
	var addrs []netip.Addr

	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		res, errLookup := resolver.LookupNetIP(ctx, "ip", host)
		if errLookup != nil {
			return nil, fmt.Errorf("could not resolve the host name: %w", errLookup)
		}
		addrs = res
	}

	if len(addrs) == 0 {
		return nil, errors.New("the host name has no address")
	}

	res := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if !IsAllowedIP(a) {
			return nil, ErrBlocked
		}
		res = append(res, a.Unmap())
	}

	slices.SortStableFunc(res, func(a, b netip.Addr) int {
		switch {
		case a.Is4() == b.Is4():
			return 0
		case a.Is4():
			return -1
		default:
			return 1
		}
	})

	return res, nil
}

// NewHTTPClient returns a client that connects only to allowed addresses. It uses no proxy, follows
// redirects to http and https only, and judges the address of every connection it makes.
// timeout limits a whole request including the reading of the body.
func NewHTTPClient(timeout time.Duration) *http.Client {
	return newHTTPClient(timeout, Control, nil)
}

// newHTTPClient is NewHTTPClient with the address hook and the resolver of the dialer given, for tests.
func newHTTPClient(timeout time.Duration, control func(string, string, syscall.RawConn) error, resolver *net.Resolver) *http.Client {
	dialer := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   control,
		Resolver:  resolver,
	}

	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         dialer.DialContext,
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        20,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
		},
		CheckRedirect: checkRedirect,
	}
}

// checkRedirect limits the length of a redirect chain and refuses a redirect to another scheme.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return fmt.Errorf("%w: redirect to a scheme other than http and https", ErrBlocked)
	}

	return nil
}
