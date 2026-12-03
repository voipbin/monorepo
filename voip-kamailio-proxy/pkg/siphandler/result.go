package siphandler

import (
	"errors"
	"strconv"
)

// Status is the health verdict of a provider.
type Status string

// Status values. Unknown means the probe means itself failed, not that the
// provider is in doubt.
const (
	StatusHealthy   Status = "healthy"
	StatusUnhealthy Status = "unhealthy"
	StatusUnknown   Status = "unknown"
)

// Result codes that are not a SIP response code.
const (
	CodeNoResponse  = "no-response"
	CodeDNSFailure  = "dns-failure"
	CodeCheckFailed = "check-failed"
)

// Errors returned by Prober methods.
var (
	// ErrNotConfigured is returned when the Kamailio probe address or token is not set.
	ErrNotConfigured = errors.New("kamailio probe is not configured")
	// ErrProbeUnavailable is returned when the Kamailio probe API could not be used.
	ErrProbeUnavailable = errors.New("kamailio probe is unavailable")
)

// InputError is a caller input that the probe cannot accept. Detail is a short
// name such as invalid_ruri.
type InputError struct {
	Detail string
}

// Error implements error.
func (e *InputError) Error() string { return "invalid input: " + e.Detail }

// Classify maps the final SIP response code of an OPTIONS probe to a health
// verdict and a result code. 401, 403, 407 and 500-599 are unhealthy and every
// other response is healthy; a code that cannot be a final SIP response means
// the probe could not be interpreted.
func Classify(code int) (Status, string) {
	switch {
	case code < 200 || code > 699:
		return StatusUnknown, CodeCheckFailed
	case code == 401 || code == 403 || code == 407 || (code >= 500 && code <= 599):
		return StatusUnhealthy, strconv.Itoa(code)
	default:
		return StatusHealthy, strconv.Itoa(code)
	}
}

// HealthCheckResult is the verdict of one health check.
type HealthCheckResult struct {
	Status     Status
	ResultCode string
}
