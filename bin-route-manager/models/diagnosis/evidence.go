package diagnosis

// Evidence keys. A key listed in helperEvidenceKeys may go to the LLM helper, every other key may not.
const (
	EvHostnameEmpty      = "hostname_empty"
	EvHostnameHasPort    = "hostname_has_port"
	EvHostnameBadChars   = "hostname_bad_chars"
	EvCodecInvalidCount  = "codec_invalid_count"
	EvHeaderSkippedCount = "header_skipped_count"
	EvHeaderNames        = "header_names"
	EvRequestURIShape    = "request_uri_shape"
	EvRequestURI         = "request_uri" // admin only
	EvHeaders            = "headers"     // admin only (values)
	EvCodecHeader        = "codec_header"
	EvRoutesTotal        = "routes_total"
	EvProviderPosition   = "provider_position"
	EvDNSResult          = "dns_result"
	EvIPs                = "ips" // admin only
	EvIPCount            = "ip_count"
	EvAttemptCodes       = "attempt_codes"
	EvAttemptRTTMs       = "attempt_rtt_ms"
	EvRTTMsMax           = "rtt_ms_max"
	EvCheckDetail        = "check_detail"
	EvSignalingAddress   = "signaling_address" // admin only
	EvNotAllowedCount    = "not_allowed_count"
	EvNotAllowedIPs      = "not_allowed_ips" // admin only
	EvIPsOmitted         = "ips_omitted"
	EvNumberFound        = "number_found"
	EvFlowSet            = "flow_set"
	EvObserveUntil       = "observe_until"
	EvArrived            = "arrived"
	EvFlowStarted        = "flow_started"
	EvSourceIP           = "source_ip" // admin only
	EvSourceIPKnown      = "source_ip_known"
	EvCallID             = "call_id" // admin only
	EvOutcome            = "outcome"
	EvFinalCode          = "final_code"
	EvProvisional        = "provisional"
	EvFirstResponseMs    = "first_response_ms"
	EvFinalMs            = "final_ms"
	EvHeadersOmitted     = "headers_omitted"
	EvHangupReason       = "hangup_reason"
	EvAnswered           = "answered"
	EvRingMs             = "ring_ms"
	EvTalkMs             = "talk_ms"
	EvDigitsReceived     = "digits_received"
	EvInboundPackets     = "inbound_packets"
	EvOutboundPackets    = "outbound_packets"
	EvNegotiatedCodec    = "negotiated_codec"
	EvMOS                = "mos"
	EvPacketLossPct      = "packet_loss_pct"
	EvJitter             = "jitter"
)

// helperEvidenceKeys is the allowlist of evidence keys per step that may go to the LLM helper (AC9).
// Values are numbers, booleans, fixed words, SIP codes and header NAMES. A destination, a source,
// a request URI, a header value, an address or a call id is not in any list.
var helperEvidenceKeys = map[string][]string{
	StepStaticFields:      {EvHostnameEmpty, EvHostnameHasPort, EvHostnameBadChars, EvCodecInvalidCount, EvHeaderSkippedCount},
	StepStaticPreview:     {EvRequestURIShape, EvHeaderNames, EvHeaderSkippedCount, EvRoutesTotal, EvProviderPosition},
	StepSignalDNS:         {EvDNSResult, EvIPCount, EvCheckDetail},
	StepSignalOptions:     {EvAttemptCodes, EvRTTMsMax, EvCheckDetail},
	StepInboundAllowlist:  {EvIPCount, EvNotAllowedCount, EvCheckDetail},
	StepInboundNumber:     {EvNumberFound, EvFlowSet},
	StepInboundObserve:    {EvArrived, EvFlowStarted, EvSourceIPKnown},
	StepInviteProbeResult: {EvOutcome, EvFinalCode, EvProvisional, EvFirstResponseMs, EvFinalMs, EvHeadersOmitted, EvCheckDetail},
	StepRealCallConnect:   {EvHangupReason, EvAnswered, EvRingMs},
	StepRealCallDTMF:      {EvDigitsReceived},
	StepRealCallMedia:     {EvInboundPackets, EvOutboundPackets, EvNegotiatedCodec, EvMOS, EvPacketLossPct, EvJitter},
}

// HelperStep is a step reduced to the allowlisted fields.
type HelperStep struct {
	ID       string         `json:"id"`
	Scenario Scenario       `json:"scenario"`
	Status   StepStatus     `json:"status"`
	Summary  string         `json:"summary"`
	HintCode string         `json:"hint_code,omitempty"`
	Evidence map[string]any `json:"evidence,omitempty"`
}

// HelperSteps returns the steps of the report reduced to what may go to the LLM helper.
// The one line summary is the rule text of the step: it is written from fixed strings and codes
// and never holds a number, address or header value (the step builders keep to this, and a test pins it).
func (d *Diagnosis) HelperSteps() []HelperStep {
	res := make([]HelperStep, 0, len(d.Steps))
	for _, s := range d.Steps {
		allowed := map[string]struct{}{}
		for _, k := range helperEvidenceKeys[s.ID] {
			allowed[k] = struct{}{}
		}
		ev := map[string]any{}
		for k, v := range s.Evidence {
			if _, ok := allowed[k]; ok {
				ev[k] = v
			}
		}
		res = append(res, HelperStep{
			ID:       s.ID,
			Scenario: s.Scenario,
			Status:   s.Status,
			Summary:  s.Summary,
			HintCode: s.HintCode,
			Evidence: ev,
		})
	}
	return res
}
