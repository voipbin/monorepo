package poppyhandler

import (
	"net/netip"
	"net/url"
	"strings"
)

// parseIssuerBase returns the normalized base URL of the issuers (https://<host>), or an empty string when
// the configured public API address can not carry issuers: the scheme is not https, the host is not a
// name, the port is not 443, or the address has user information, a query, a fragment or a path.
func parseIssuerBase(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Opaque != "" {
		return ""
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return ""
	}
	if u.Path != "" && u.Path != "/" {
		return ""
	}
	if port := u.Port(); port != "" && port != "443" {
		return ""
	}

	host := strings.ToLower(u.Hostname())
	if host == "" || strings.Contains(host, ":") {
		return ""
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return ""
	}

	return "https://" + host
}
