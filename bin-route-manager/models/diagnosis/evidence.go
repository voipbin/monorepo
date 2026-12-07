package diagnosis

import "regexp"

// safeToken is the form of a string that may go to the helper: a short word, a code, a header name or a fixed shape.
// A carrier text does not fit it (spaces, long text). A string of digits (a number), an IPv4 or IPv6 address and a URI with a number as its user part do not pass
// either: see isSafeToken.
var safeToken = regexp.MustCompile(`^[A-Za-z0-9_.:<>@/-]{1,80}$`)

var (
	digitsOnly = regexp.MustCompile(`^\+?[0-9*#-]{5,}$`)
	// dottedAddr is an IPv4 address anywhere in the string (a bare address, "user@203.0.113.9", "sip:203.0.113.9").
	dottedAddr = regexp.MustCompile(`(^|[^0-9])[0-9]{1,3}(\.[0-9]{1,3}){3}($|[^0-9])`)
	// ipv6Addr is two colons around hex groups ("2001:db8::1", "::1", "sip:2001:db8::1"). A word followed by one colon
	// ("sip:<host>") does not match.
	ipv6Addr = regexp.MustCompile(`(^|[^0-9A-Za-z])[0-9A-Fa-f]{0,4}:[0-9A-Fa-f]{0,4}:`)
	// numericUser is a number as the user part of a URI ("sip:15550100@host", "tel:15550100", "15550100@host").
	numericUser = regexp.MustCompile(`(^|:)\+?[0-9*#-]{5,}(@|$)`)
)

func isSafeToken(s string) bool {
	return safeToken.MatchString(s) && !digitsOnly.MatchString(s) && !dottedAddr.MatchString(s) &&
		!ipv6Addr.MatchString(s) && !numericUser.MatchString(s)
}

// safeEvidenceValue returns the value in a form that may go to the helper. Numbers and booleans pass. A string must be a
// safe token. A list keeps its safe elements. Anything else is dropped.
func safeEvidenceValue(v any) (any, bool) {
	switch t := v.(type) {
	case bool, int, int32, int64, float32, float64:
		return t, true
	case string:
		if isSafeToken(t) {
			return t, true
		}
		return nil, false
	case []string:
		out := make([]string, 0, len(t))
		for _, e := range t {
			if isSafeToken(e) {
				out = append(out, e)
			}
		}
		return out, true
	case []int:
		return t, true
	case []any:
		out := make([]any, 0, len(t))
		for _, e := range t {
			if safe, ok := safeEvidenceValue(e); ok {
				switch safe.(type) {
				case []string, []int, []any:
					continue
				}
				out = append(out, safe)
			}
		}
		return out, true
	}
	return nil, false
}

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
	EvCallID             = "call_id"      // admin only: the VoIPBin call id (inbound.observe and real_call.connect)
	EvSIPCallIDs         = "sip_call_ids" // admin only: SIP Call-IDs of the probes (signal.options, invite_probe.result)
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
	EvVoipbinBilled      = "voipbin_billed"        // real call connect: always false, the call is excluded from VoIPBin billing
	EvCarrierCost        = "carrier_cost_possible" // real call connect: always true, the provider can charge the call
	EvInboundPackets     = "inbound_packets"
	EvOutboundPackets    = "outbound_packets"
	EvNegotiatedCodec    = "negotiated_codec"
	EvMOS                = "mos"
	EvPacketLossPct      = "packet_loss_pct"
	EvJitter             = "jitter"

	// static.tech
	EvTechPrefixBadChars   = "tech_prefix_bad_chars"
	EvTechPostfixBadChars  = "tech_postfix_bad_chars"
	EvTechHeaderCount      = "tech_header_count"
	EvTechHeaderControlCnt = "tech_header_control_count"

	// static.health
	EvHealthStatus     = "health_status"
	EvHealthResultCode = "health_result_code"
	EvHealthAgeSec     = "health_age_sec"
	EvHealthStale      = "health_stale"
	EvHealthCheckedAt  = "health_checked_at" // admin only

	// signal.options
	EvRTTMsThreshold = "rtt_ms_threshold"

	// inbound.allowlist
	EvIPv6Count = "ipv6_count"

	// history.calls
	EvHistoryWindowHours = "history_window_hours"
	EvHistoryRoutes      = "history_routes"
	EvCallsTotal         = "calls_total"
	EvCallsAnswered      = "calls_answered"
	EvCallsFailed        = "calls_failed"
	EvCallsFailedPct     = "calls_failed_pct"
	EvCallsAnsweredPct   = "calls_answered_pct"
	EvHangupReasons      = "hangup_reasons" // admin only

	// real_call.media
	EvMOSLow          = "mos_low"
	EvLossHigh        = "loss_high"
	EvJitterHigh      = "jitter_high"
	EvCodecNotOffered = "codec_not_offered"
	EvQualitySkipped  = "quality_skipped"
	EvCodecSkipped    = "codec_skipped"
	EvProviderCodecs  = "provider_codecs"
)

// helperEvidenceKeys is the allowlist of evidence keys per step that may go to the LLM helper (AC9).
// Values are numbers, booleans, fixed words, SIP codes and header NAMES. A destination, a source,
// a request URI, a header value, an address or a call id is not in any list.
var helperEvidenceKeys = map[string][]string{
	StepStaticFields:      {EvHostnameEmpty, EvHostnameHasPort, EvHostnameBadChars, EvCodecInvalidCount, EvHeaderSkippedCount},
	StepStaticPreview:     {EvRequestURIShape, EvHeaderNames, EvHeaderSkippedCount, EvRoutesTotal, EvProviderPosition},
	StepStaticTech:        {EvTechPrefixBadChars, EvTechPostfixBadChars, EvTechHeaderCount, EvTechHeaderControlCnt},
	StepStaticHealth:      {EvHealthStatus, EvHealthResultCode, EvHealthAgeSec, EvHealthStale},
	StepSignalDNS:         {EvDNSResult, EvIPCount, EvCheckDetail},
	StepSignalOptions:     {EvAttemptCodes, EvRTTMsMax, EvRTTMsThreshold, EvCheckDetail},
	StepInboundAllowlist:  {EvIPCount, EvIPv6Count, EvNotAllowedCount, EvCheckDetail},
	StepInboundNumber:     {EvNumberFound, EvFlowSet},
	StepInboundObserve:    {EvArrived, EvFlowStarted, EvSourceIPKnown},
	StepInviteProbeResult: {EvOutcome, EvFinalCode, EvProvisional, EvFirstResponseMs, EvFinalMs, EvHeadersOmitted, EvCheckDetail},
	StepRealCallConnect:   {EvHangupReason, EvAnswered, EvRingMs},
	StepRealCallDTMF:      {EvDigitsReceived},
	StepRealCallMedia:     {EvInboundPackets, EvOutboundPackets, EvNegotiatedCodec, EvMOS, EvPacketLossPct, EvJitter, EvMOSLow, EvLossHigh, EvJitterHigh, EvCodecNotOffered, EvQualitySkipped, EvCodecSkipped, EvProviderCodecs},
	StepHistoryCalls:      {EvHistoryWindowHours, EvHistoryRoutes, EvCallsTotal, EvCallsAnswered, EvCallsFailed, EvCallsFailedPct, EvCallsAnsweredPct, EvCheckDetail},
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
			if _, ok := allowed[k]; !ok {
				continue
			}
			if safe, ok := safeEvidenceValue(v); ok {
				ev[k] = safe
			}
		}
		hint := s.HintCode
		if hint != "" && !isSafeToken(hint) {
			hint = ""
		}
		res = append(res, HelperStep{
			ID:       s.ID,
			Scenario: s.Scenario,
			Status:   s.Status,
			Summary:  s.Summary,
			HintCode: hint,
			Evidence: ev,
		})
	}
	return res
}
