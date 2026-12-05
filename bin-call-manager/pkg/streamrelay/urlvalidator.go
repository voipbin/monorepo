package streamrelay

import (
	"fmt"
	"net"
	"net/url"
	"syscall"
)

// blockedNetworks is the superset used for the push target check (section 3.8 of the
// design doc). It covers everything bin-webhook-manager's validateWebhookURL checks plus
// multicast and the IPv6 transition ranges, because this check also runs per resolved
// address inside net.Dialer.Control (DNS rebinding and multiple A/AAAA records), not only
// once before the dial like the webhook checker.
var blockedNetworks = []net.IPNet{
	// IPv4
	{IP: net.IPv4(0, 0, 0, 0), Mask: net.CIDRMask(8, 32)},          // "this network" (0.0.0.0/8)
	{IP: net.IPv4(10, 0, 0, 0), Mask: net.CIDRMask(8, 32)},         // RFC 1918
	{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)},      // CGN (RFC 6598)
	{IP: net.IPv4(127, 0, 0, 0), Mask: net.CIDRMask(8, 32)},        // loopback
	{IP: net.IPv4(169, 254, 0, 0), Mask: net.CIDRMask(16, 32)},     // link-local / cloud metadata
	{IP: net.IPv4(172, 16, 0, 0), Mask: net.CIDRMask(12, 32)},      // RFC 1918
	{IP: net.IPv4(192, 0, 0, 0), Mask: net.CIDRMask(24, 32)},       // IETF protocol assignments
	{IP: net.IPv4(192, 0, 2, 0), Mask: net.CIDRMask(24, 32)},       // TEST-NET-1
	{IP: net.IPv4(192, 168, 0, 0), Mask: net.CIDRMask(16, 32)},     // RFC 1918
	{IP: net.IPv4(198, 18, 0, 0), Mask: net.CIDRMask(15, 32)},      // benchmarking (RFC 2544)
	{IP: net.IPv4(198, 51, 100, 0), Mask: net.CIDRMask(24, 32)},    // TEST-NET-2
	{IP: net.IPv4(203, 0, 113, 0), Mask: net.CIDRMask(24, 32)},     // TEST-NET-3
	{IP: net.IPv4(224, 0, 0, 0), Mask: net.CIDRMask(4, 32)},        // multicast
	{IP: net.IPv4(240, 0, 0, 0), Mask: net.CIDRMask(4, 32)},        // reserved for future use
	{IP: net.IPv4(255, 255, 255, 255), Mask: net.CIDRMask(32, 32)}, // broadcast

	// IPv6
	{IP: net.ParseIP("::"), Mask: net.CIDRMask(96, 128)},          // unspecified and IPv4-compatible (::/96)
	{IP: net.ParseIP("100::"), Mask: net.CIDRMask(64, 128)},       // discard-only (RFC 6666)
	{IP: net.ParseIP("fec0::"), Mask: net.CIDRMask(10, 128)},      // site-local (deprecated)
	{IP: net.ParseIP("2001:2::"), Mask: net.CIDRMask(48, 128)},    // benchmarking (RFC 5180)
	{IP: net.ParseIP("2001:10::"), Mask: net.CIDRMask(28, 128)},   // ORCHID (deprecated)
	{IP: net.ParseIP("2001:20::"), Mask: net.CIDRMask(28, 128)},   // ORCHIDv2
	{IP: net.ParseIP("::1"), Mask: net.CIDRMask(128, 128)},        // loopback
	{IP: net.ParseIP("64:ff9b::"), Mask: net.CIDRMask(96, 128)},   // NAT64 (RFC 6052)
	{IP: net.ParseIP("64:ff9b:1::"), Mask: net.CIDRMask(48, 128)}, // NAT64 local use (RFC 8215)
	{IP: net.ParseIP("2001::"), Mask: net.CIDRMask(32, 128)},      // Teredo
	{IP: net.ParseIP("2001:db8::"), Mask: net.CIDRMask(32, 128)},  // documentation (RFC 3849)
	{IP: net.ParseIP("2002::"), Mask: net.CIDRMask(16, 128)},      // 6to4
	{IP: net.ParseIP("fc00::"), Mask: net.CIDRMask(7, 128)},       // unique local (RFC 4193)
	{IP: net.ParseIP("fe80::"), Mask: net.CIDRMask(10, 128)},      // link-local
	{IP: net.ParseIP("ff00::"), Mask: net.CIDRMask(8, 128)},       // multicast
}

var (
	_, net6to4, _  = net.ParseCIDR("2002::/16")
	_, netNat64, _ = net.ParseCIDR("64:ff9b::/96")
)

const (
	customerURLMaxLength = 2048
	customerURLScheme    = "wss"
)

// ValidateCustomerURLSyntax runs the synchronous, pre-goroutine checks of a push target URL
// (section 3.8): scheme, host, userinfo, length and, for a literal IP host, the blocked
// ranges. It does not resolve a hostname; that happens per address in the dialer Control hook
// so it also covers DNS rebinding and multiple records.
func ValidateCustomerURLSyntax(raw string) error {
	if raw == "" {
		return fmt.Errorf("the url is empty")
	}
	if len(raw) > customerURLMaxLength {
		return fmt.Errorf("the url is longer than %d bytes", customerURLMaxLength)
	}

	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("could not parse the url. err: %w", err)
	}
	if u.Scheme != customerURLScheme {
		return fmt.Errorf("unsupported scheme: %s. only wss is allowed", u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("the url must not contain userinfo")
	}

	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("the url has no host")
	}

	port := u.Port()
	if port != "" {
		if errPort := validatePort(port); errPort != nil {
			return errPort
		}
	}

	// if the host is a literal IP, reject it here without a DNS lookup. A hostname is
	// checked again, per resolved address, by the dialer Control hook at connect time.
	if ip := net.ParseIP(host); ip != nil && isBlockedIP(ip) {
		return fmt.Errorf("the url host resolves to a blocked address: %s", ip)
	}

	return nil
}

func validatePort(port string) error {
	n := 0
	for _, c := range port {
		if c < '0' || c > '9' {
			return fmt.Errorf("invalid port: %s", port)
		}
		n = n*10 + int(c-'0')
		if n > 65535 {
			return fmt.Errorf("invalid port: %s", port)
		}
	}
	if n < 1 {
		return fmt.Errorf("invalid port: %s", port)
	}
	return nil
}

// isBlockedIP reports whether ip (including an IPv4-mapped IPv6 address, which Go's
// net.IPNet.Contains matches against the IPv4 ranges directly) falls in a blocked range,
// or an embedded IPv4 address inside a 6to4/NAT64 address does.
func isBlockedIP(ip net.IP) bool {
	for _, network := range blockedNetworks {
		if network.Contains(ip) {
			return true
		}
	}

	if embedded := embeddedIPv4(ip); embedded != nil {
		return isBlockedIP(embedded)
	}

	return false
}

// embeddedIPv4 extracts the IPv4 address embedded in a 6to4 (2002::/16) or
// NAT64 (64:ff9b::/96) IPv6 address, if any.
func embeddedIPv4(ip net.IP) net.IP {
	ip16 := ip.To16()
	if ip16 == nil {
		return nil
	}

	if net6to4.Contains(ip16) {
		return net.IPv4(ip16[2], ip16[3], ip16[4], ip16[5])
	}
	if netNat64.Contains(ip16) {
		return net.IPv4(ip16[12], ip16[13], ip16[14], ip16[15])
	}

	return nil
}

// DialControl is the net.Dialer.Control hook that re-checks every resolved address at
// connect time (DNS rebinding and multiple A/AAAA records). A string that does not parse
// as host:port is rejected (fail closed).
func DialControl(_, address string, _ syscall.RawConn) error {
	return dialControlCheck(address)
}

// dialControlCheck is the address check without the net.Conn parameter.
func dialControlCheck(address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("could not parse dial address %q. err: %w", address, err)
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("dial address host is not a literal ip: %q", host)
	}
	if isBlockedIP(ip) {
		return fmt.Errorf("dial address is blocked: %s", ip)
	}
	return nil
}
