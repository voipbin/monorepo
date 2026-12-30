package linehandler

import (
	"errors"
	"net/url"
	"strings"
)

// defaultHookBaseURL is the webhook receiver that is registered when no address is configured.
const defaultHookBaseURL = "https://hook.voipbin.net"

// parseHookBaseURL returns the base of the webhook addresses that are registered at LINE.
// An empty value means the default. A value must be "https://<host>[:port]", trailing slashes are
// removed. The errors are fixed texts: the value can hold a password, and the error of url.Parse
// quotes its input.
func parseHookBaseURL(value string) (string, error) {
	if value == "" {
		return defaultHookBaseURL, nil
	}
	res := strings.TrimRight(value, "/")

	u, err := url.Parse(res)
	switch {
	case err != nil:
		return "", errors.New("the value is not a valid URL")
	case u.Scheme != "https":
		return "", errors.New("the scheme is not https")
	case u.User != nil:
		return "", errors.New("user information is not allowed")
	case u.Hostname() == "":
		return "", errors.New("the host is empty")
	case strings.HasSuffix(u.Host, ":"):
		return "", errors.New("the port is empty")
	case u.Path != "":
		return "", errors.New("a path is not allowed")
	case u.RawQuery != "" || u.ForceQuery:
		return "", errors.New("a query is not allowed")
	case strings.Contains(res, "#"):
		return "", errors.New("a fragment is not allowed")
	}

	return res, nil
}
