package dialroutestat

// HangupReasonNone is the key of the calls that have no hangup reason in Stats.HangupReasons.
const HangupReasonNone = "none"

// Stats is the count of outgoing calls that ended on a set of dial routes in a time window.
// It holds numbers only: no call id, number or customer.
type Stats struct {
	// Total is the number of hung up outgoing calls of the window, without the calls cancelled by the originator.
	Total int `json:"total"`
	// Answered is the number of those calls that were answered (tm_progressing is set).
	Answered int `json:"answered"`
	// HangupReasons counts the calls by hangup reason. A call without a reason is counted under HangupReasonNone.
	HangupReasons map[string]int `json:"hangup_reasons"`
}
