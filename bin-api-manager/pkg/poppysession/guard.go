package poppysession

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// errBlockedAddress marks a connection that the address guard refused.
var errBlockedAddress = errors.New("the address is not allowed")

const allowedPort = "443"

// refusedPrefixes are the ranges that are refused although they are global unicast addresses to net/netip.
// They follow the IANA IPv4 and IPv6 Special-Purpose Address Registries (retrieved 2026-12-22, last updated
// 2025-10-09): documentation, translation, tunnel, reserved, shared-address, protocol-assignment, anycast
// (/128 anycast addresses inside 2001::/23, AS112, AMT) and benchmarking ranges. An agent has no
// reason to resolve to any of them, so the globally reachable ones are refused too. Private, loopback,
// link-local, multicast, unspecified and broadcast addresses are refused by the classifiers of net/netip.
// The two entries marked as not in the registry are deprecated ranges that are refused as well.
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

	netip.MustParsePrefix("::/96"), // not in the registry: deprecated IPv4-compatible addresses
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
	netip.MustParsePrefix("fec0::/10"), // not in the registry: deprecated site-local addresses
}

// isAllowedIP returns true if a connection to the address is allowed.
// An IPv4-mapped IPv6 address is judged as the IPv4 address it carries.
func isAllowedIP(ip netip.Addr) bool {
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

// checkAddress is the net.Dialer.Control hook: address is the resolved peer address of one connection
// attempt. Every address of a host name is judged on its own, so a refused address is never connected
// to, whatever the other addresses of the name are.
func checkAddress(network string, address string, _ syscall.RawConn) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: could not parse the dial address", errBlockedAddress)
	}
	if port != allowedPort {
		return fmt.Errorf("%w: port %s (%s)", errBlockedAddress, port, network)
	}

	ip, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: the dial address is not an IP address", errBlockedAddress)
	}
	if !isAllowedIP(ip) {
		return fmt.Errorf("%w: %s (%s)", errBlockedAddress, ip, network)
	}

	return nil
}

// newGuardedClient builds the client of the agent lookups; production and tests use it alike, so a test runs
// the same redirect policy, transport settings and limits as production and replaces only the dial and TLS roots.
//
// No proxy is used and compression is off. A custom dial function together with a TLS config keeps the
// transport on HTTP/1.1. A redirect answer is returned as it is (and never followed).
func newGuardedClient(timeout time.Duration, dial func(ctx context.Context, network, addr string) (net.Conn, error), tlsConfig *tls.Config) *http.Client {
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            dial,
		TLSClientConfig:        tlsConfig,
		DisableCompression:     true,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 16 << 10,
	}

	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// newProductionClient returns the client that connects only to allowed addresses.
func newProductionClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout: timeout,
		Control: checkAddress,
	}

	return newGuardedClient(timeout, dialer.DialContext, &tls.Config{MinVersion: tls.VersionTLS12})
}
