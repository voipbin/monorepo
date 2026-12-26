package call

// Dial timeout override of an outgoing dial.
//
// The value is given in milliseconds. 0 means "use the default dial timeout". Any other value must be
// within [DialTimeoutMin, DialTimeoutMax].
const (
	DialTimeoutMin = 5000   // minimum dial timeout override in milliseconds
	DialTimeoutMax = 120000 // maximum dial timeout override in milliseconds

	// ReasonInvalidDialTimeout is the error reason of a rejected dial timeout.
	ReasonInvalidDialTimeout = "INVALID_DIAL_TIMEOUT"
	// MessageInvalidDialTimeout is the error message of a rejected dial timeout.
	MessageInvalidDialTimeout = "The dial_timeout must be 0 or between 5000 and 120000 milliseconds."
)

// IsValidDialTimeout returns true if the given milliseconds value is an acceptable dial timeout.
func IsValidDialTimeout(ms int) bool {
	return ms == 0 || (ms >= DialTimeoutMin && ms <= DialTimeoutMax)
}

// DialTimeoutSeconds converts the given milliseconds value into the seconds to dial with.
// The value is rounded up, so the call never rings shorter than requested. It returns defaultSeconds
// for 0 and for an out of range value, so the result is never 0 (a 0 timeout would ring without a limit).
func DialTimeoutSeconds(ms int, defaultSeconds int) int {
	if ms == 0 || !IsValidDialTimeout(ms) {
		return defaultSeconds
	}

	return (ms + 999) / 1000
}
