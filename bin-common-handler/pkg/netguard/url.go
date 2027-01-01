package netguard

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// ErrInvalidURL marks a URL that is not accepted as it is written. Its text never holds the URL.
var ErrInvalidURL = errors.New("the url is not valid")

// ParseURL parses a URL that another program is going to connect to. It accepts only what every parser
// reads the same way: http or https, at most one "@", and as the host either an IP address in its usual
// notation or an ASCII host name. An IP address that is not allowed is refused with ErrBlocked.
func ParseURL(raw string) (*url.URL, error) {
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return nil, fmt.Errorf("%w: it holds a control character or a backslash", ErrInvalidURL)
		}
	}

	u, err := parseHTTPURL(raw)
	if err != nil {
		return nil, err
	}

	hostport, err := writtenHostPort(raw)
	if err != nil {
		return nil, err
	}

	if port := u.Port(); port != "" {
		if n, errPort := strconv.Atoi(port); errPort != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("%w: the port is out of range", ErrInvalidURL)
		}
	}

	host := u.Hostname()
	if strings.HasPrefix(hostport, "[") {
		ip, errIP := netip.ParseAddr(host)
		if errIP != nil || !ip.Is6() {
			return nil, fmt.Errorf("%w: the brackets do not hold an IPv6 address", ErrInvalidURL)
		}
		if !IsAllowedIP(ip) {
			return nil, ErrBlocked
		}
		return u, nil
	}

	if err := checkHost(host); err != nil {
		return nil, err
	}

	return u, nil
}

// writtenHostPort returns the host and port of the URL as they are written: what follows "//" up to the
// path, the query or the fragment, without the user information.
func writtenHostPort(raw string) (string, error) {
	// a URL with a host has "://".
	_, authority, _ := strings.Cut(raw, "://")
	if i := strings.IndexAny(authority, "/?#"); i >= 0 {
		authority = authority[:i]
	}
	if strings.Count(authority, "@") > 1 {
		return "", fmt.Errorf("%w: more than one @", ErrInvalidURL)
	}

	hostport := authority[strings.LastIndex(authority, "@")+1:]
	for _, r := range hostport {
		if r <= 0x20 || r > 0x7e || r == '%' {
			return "", fmt.Errorf("%w: the host holds a character that is not allowed", ErrInvalidURL)
		}
	}

	return hostport, nil
}

// CheckSourceURL judges a URL that this platform downloads itself with NewHTTPClient, before it is stored.
// It refuses a scheme other than http and https and an IP address that is not allowed. A host name is
// accepted here: its addresses are judged when the connection is made.
func CheckSourceURL(raw string) error {
	u, err := parseHTTPURL(raw)
	if err != nil {
		return err
	}

	host := u.Hostname()
	if ip, errIP := netip.ParseAddr(host); errIP == nil {
		if !IsAllowedIP(ip) {
			return ErrBlocked
		}
		return nil
	}

	if isNumericHost(host) {
		return fmt.Errorf("%w: the IP address is not in its usual notation", ErrBlocked)
	}

	return nil
}

// parseHTTPURL parses an absolute http or https URL with a host.
func parseHTTPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		// the error of url.Parse holds the whole URL
		return nil, fmt.Errorf("%w: could not parse it", ErrInvalidURL)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%w: only http and https are allowed", ErrInvalidURL)
	}
	if u.Opaque != "" || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: it has no host", ErrInvalidURL)
	}

	return u, nil
}

// checkHost judges a host without brackets.
func checkHost(host string) error {
	if ip, err := netip.ParseAddr(host); err == nil {
		if !IsAllowedIP(ip) {
			return ErrBlocked
		}
		return nil
	}

	if host == "" {
		return fmt.Errorf("%w: it has no host", ErrInvalidURL)
	}
	for _, r := range host {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !isAlnum && r != '.' && r != '-' && r != '_' {
			return fmt.Errorf("%w: the host name holds a character that is not allowed", ErrInvalidURL)
		}
	}
	if isNumericHost(host) {
		return fmt.Errorf("%w: the IP address is not in its usual notation", ErrInvalidURL)
	}

	return nil
}

// isNumericHost reports whether a parser may read the host as an IPv4 address: its last label is a
// decimal number or starts like a hexadecimal one.
func isNumericHost(host string) bool {
	host = strings.TrimRight(host, ".")
	last := strings.ToLower(host[strings.LastIndex(host, ".")+1:])

	if strings.HasPrefix(last, "0x") {
		return true
	}

	return last != "" && strings.Trim(last, "0123456789") == ""
}
