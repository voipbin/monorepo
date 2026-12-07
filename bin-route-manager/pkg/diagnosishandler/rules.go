package diagnosishandler

import (
	"fmt"
	"regexp"
	"strings"

	cmdialspec "monorepo/bin-call-manager/models/dialspec"
	cmrtpstat "monorepo/bin-call-manager/models/rtpstat"
	"monorepo/bin-common-handler/pkg/requesthandler"
	tmsipmessage "monorepo/bin-timeline-manager/models/sipmessage"

	"monorepo/bin-route-manager/models/diagnosis"
)

// Hint codes. The screen and the interpretation helper reason on these, so they never change meaning.
const (
	hintHostnameEmpty      = "hostname_empty"
	hintHostnameHasPort    = "hostname_has_port"
	hintHostnameBadChars   = "hostname_bad_chars"
	hintCodecInvalid       = "codec_invalid"
	hintTechHeaderSkipped  = "tech_header_skipped"
	hintProviderNotInRoute = "provider_not_in_route"

	hintCheckUnavailable  = "check_unavailable"
	hintProbeUnavailable  = "probe_unavailable"
	hintProbeBusy         = "probe_busy"
	hintProbeInputRefused = "probe_input_refused"
	hintBudgetExceeded    = "budget_exceeded"

	hintDNSFailure          = "dns_failure"
	hintNetworkOrFirewall   = "network_or_firewall"
	hintCarrierRejectsOurIP = "carrier_rejects_our_ip_or_needs_auth"
	hintCarrierFailure      = "carrier_failure_or_overload"
	hintIntermittent        = "intermittent"

	hintAllowListUnreadable = "allow_list_unreadable"
	hintInboundIPNotAllowed = "inbound_ip_not_allowed"
	hintNoCallFlow          = "no_call_flow"
	hintNoInboundSeen       = "no_inbound_seen"

	hintAnsweredBillable       = "answered_billable"
	hintNoProvisionalResponse  = "no_provisional_response"
	hintNoProgress             = "no_progress"
	hintAuthOrIP               = "auth_or_ip"
	hintNumberOrTechPrefix     = "number_or_tech_prefix"
	hintCodecMismatch          = "codec_mismatch"
	hintProviderRejected       = "provider_rejected"
	hintDestinationUnavailable = "destination_unavailable"

	hintCalleeBusy            = "callee_busy"
	hintNoAnswer              = "no_answer"
	hintCallFailed            = "call_failed"
	hintCallNotAnswered       = "call_not_answered"
	hintDTMFNotReceived       = "dtmf_not_received"
	hintNoInboundRTP          = "no_inbound_rtp"
	hintNoOutboundRTP         = "no_outbound_rtp"
	hintMediaStatsUnavailable = "media_stats_unavailable"

	hintRunnerPanic   = "runner_panic"
	hintRunnerLost    = "runner_lost"
	hintShutdown      = "shutdown"
	hintRunnerStopped = "runner_stopped"
)

// requestURIShape is the fixed shape shown for the request URI. It holds no hostname, because it may go to the helper.
const requestURIShape = "sip:<prefix><number><postfix>@<host>"

// stepResult is the verdict of one step, produced by the pure rules below.
type stepResult struct {
	Status   diagnosis.StepStatus
	Summary  string
	Hint     string
	Evidence map[string]any
}

// withSIPCallIDs returns the result with the SIP Call-IDs of the packets the step sent, whatever its verdict is.
// The key is admin only: it is not in helperEvidenceKeys.
func withSIPCallIDs(res stepResult, ids []string) stepResult {
	if len(ids) == 0 {
		return res
	}

	ev := make(map[string]any, len(res.Evidence)+1)
	for k, v := range res.Evidence {
		ev[k] = v
	}
	ev[diagnosis.EvSIPCallIDs] = ids
	res.Evidence = ev

	return res
}

// optionsProbeIDs returns the probe ids of the attempts, in the order of the attempts.
func optionsProbeIDs(attempts []requesthandler.KamailioOptionsAttempt) []string {
	res := []string{}
	for _, a := range attempts {
		if a.ProbeID != "" {
			res = append(res, a.ProbeID)
		}
	}

	return res
}

func skipped(hint, summary string, ev map[string]any) stepResult {
	return stepResult{Status: diagnosis.StepStatusSkipped, Summary: summary, Hint: hint, Evidence: ev}
}

// skippedBy returns the skipped result for a hint code that has a fixed sentence.
func skippedBy(hint string, detail string) stepResult {
	ev := map[string]any{}
	if detail != "" {
		ev[diagnosis.EvCheckDetail] = diagnosis.Truncate(detail)
	}

	var summary string
	switch hint {
	case hintProbeUnavailable:
		summary = "The probe service is not available, so the check was not run."
	case hintProbeBusy:
		summary = "The probe service is busy, so the check was not run. Try again later."
	case hintProbeInputRefused:
		summary = "The probe input could not be sent, so the check was not run."
	case hintBudgetExceeded:
		summary = "The time budget of this diagnosis was used up, so the step was not run."
	case hintAllowListUnreadable:
		summary = "The inbound allow list could not be read, so the check was not run."
	case hintCallNotAnswered:
		summary = "The call was not answered, so this check was not run."
	case hintMediaStatsUnavailable:
		summary = "The media statistics of the call were not available."
	case hintDNSFailure:
		summary = "OPTIONS was not sent, because the hostname of the provider does not resolve."
	case hintRunnerStopped:
		summary = "The step was stopped before it finished."
	default:
		hint = hintCheckUnavailable
		summary = "The check could not be run, so there is no verdict for this step."
	}

	return skipped(hint, summary, ev)
}

// skippedForCheckFailed is the skipped result of a probe that could not run: busy is not a provider state.
func skippedForCheckFailed(detail string) stepResult {
	if detail == "busy" {
		return skippedBy(hintProbeBusy, detail)
	}
	return skippedBy(hintCheckUnavailable, detail)
}

// ---- static ----

var (
	regHostnameChars = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)
	regHostnamePort  = regexp.MustCompile(`:[0-9]{1,5}$`)
	regCodecName     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
)

// codecInvalidCount returns how many names of the comma separated codec list are not valid names.
func codecInvalidCount(codecs string) int {
	if strings.TrimSpace(codecs) == "" {
		return 0
	}

	count := 0
	for _, c := range strings.Split(codecs, ",") {
		if !regCodecName.MatchString(strings.TrimSpace(c)) {
			count++
		}
	}
	return count
}

// ruleStaticFields judges the stored fields of the provider that need no network.
func ruleStaticFields(hostname, codecs string) stepResult {
	empty := strings.TrimSpace(hostname) == ""
	hasPort := false
	badChars := false

	if !empty {
		host := hostname
		if regHostnamePort.MatchString(host) {
			hasPort = true
			host = regHostnamePort.ReplaceAllString(host, "")
		}
		if !regHostnameChars.MatchString(host) {
			badChars = true
		}
	}
	invalidCodecs := codecInvalidCount(codecs)

	ev := map[string]any{
		diagnosis.EvHostnameEmpty:     empty,
		diagnosis.EvHostnameHasPort:   hasPort,
		diagnosis.EvHostnameBadChars:  badChars,
		diagnosis.EvCodecInvalidCount: invalidCodecs,
	}

	switch {
	case empty:
		return stepResult{diagnosis.StepStatusFail, "The hostname of the provider is empty.", hintHostnameEmpty, ev}
	case badChars:
		return stepResult{diagnosis.StepStatusFail, "The hostname of the provider has characters that a host name cannot have.", hintHostnameBadChars, ev}
	case invalidCodecs > 0:
		return stepResult{diagnosis.StepStatusFail, "The codec list of the provider has a name that is not valid.", hintCodecInvalid, ev}
	case hasPort:
		return stepResult{diagnosis.StepStatusWarn, "The hostname of the provider has a port. The port is part of the host and breaks the lookup.", hintHostnameHasPort, ev}
	}

	return stepResult{diagnosis.StepStatusPass, "The fields of the provider look valid.", "", ev}
}

// routeOrder is where the provider stands in the route list of the requesting customer for the destination country.
type routeOrder struct {
	Known    bool // false when the route list could not be read
	Total    int
	Position int // 1 based, 0 when the provider is not in the list
}

// ruleStaticPreview judges the dial preview of the provider.
func ruleStaticPreview(spec *cmdialspec.DialSpec, order routeOrder) stepResult {
	names := make([]string, 0, len(spec.Headers))
	headers := make([]map[string]any, 0, len(spec.Headers))
	for _, h := range spec.Headers {
		names = append(names, h.Name)
		headers = append(headers, map[string]any{"name": diagnosis.Truncate(h.Name), "value": diagnosis.Truncate(h.Value)})
	}

	ev := map[string]any{
		diagnosis.EvRequestURIShape:    requestURIShape,
		diagnosis.EvRequestURI:         diagnosis.Truncate(spec.RequestURI),
		diagnosis.EvHeaderNames:        names,
		diagnosis.EvHeaders:            headers,
		diagnosis.EvHeaderSkippedCount: len(spec.SkippedHeaders),
	}
	if spec.CodecHeader != nil {
		ev[diagnosis.EvCodecHeader] = map[string]any{
			"name":     diagnosis.Truncate(spec.CodecHeader.Name),
			"value":    diagnosis.Truncate(spec.CodecHeader.Value),
			"internal": true,
			"note":     "removed before the carrier",
		}
	}
	if len(spec.SkippedHeaders) > 0 {
		ev["skipped_headers"] = spec.SkippedHeaders
	}
	if order.Known {
		ev[diagnosis.EvRoutesTotal] = order.Total
		if order.Position > 0 {
			ev[diagnosis.EvProviderPosition] = order.Position
		}
	}

	switch {
	case len(spec.SkippedHeaders) > 0:
		return stepResult{diagnosis.StepStatusWarn, "A tech header of the provider is not sent, because its name is reserved.", hintTechHeaderSkipped, ev}
	case order.Known && order.Position == 0:
		return stepResult{diagnosis.StepStatusWarn, "The provider is not in the route list of the customer for the country of the destination.", hintProviderNotInRoute, ev}
	}

	return stepResult{diagnosis.StepStatusPass, "The dial preview was built. The request URI and the headers are in the evidence.", "", ev}
}

// ---- signal ----

// ruleDNS judges the DNS part of the options diagnosis.
func ruleDNS(dns requesthandler.KamailioDNSResult) stepResult {
	ev := map[string]any{diagnosis.EvDNSResult: dns.ResultCode}
	if dns.Detail != "" {
		ev[diagnosis.EvCheckDetail] = diagnosis.Truncate(dns.Detail)
	}

	switch dns.ResultCode {
	case "ok":
		ips := make([]string, 0, len(dns.IPs))
		for _, ip := range dns.IPs {
			ips = append(ips, diagnosis.Truncate(ip))
		}
		ev[diagnosis.EvIPs] = ips
		ev[diagnosis.EvIPCount] = len(ips)
		return stepResult{diagnosis.StepStatusPass, "The hostname of the provider resolves.", "", ev}
	case "dns-failure":
		return stepResult{diagnosis.StepStatusFail, "The hostname of the provider does not resolve.", hintDNSFailure, ev}
	}

	res := skippedForCheckFailed(dns.Detail)
	res.Evidence[diagnosis.EvDNSResult] = dns.ResultCode
	return res
}

// optionsClass names the class of one OPTIONS answer. "" means the attempt has no usable answer.
func optionsClass(code string) string {
	switch {
	case code == "no-response":
		return "no-response"
	case code == "401" || code == "403" || code == "407":
		return code
	case len(code) == 3 && code[0] == '5' && isDigits(code):
		return "5xx"
	case code == "" || code == "check-failed" || code == "dns-failure":
		return ""
	case len(code) == 3 && isDigits(code):
		return "ok" // another SIP answer: the provider is reachable
	}
	return "" // not a SIP code and not a known word: no usable answer
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

func classIsAuth(class string) bool {
	return class == "401" || class == "403" || class == "407"
}

// ruleOptions merges the attempts of the options diagnosis into one verdict. signalingAddress is shown only for
// the answers that mean the carrier does not accept our address.
func ruleOptions(attempts []requesthandler.KamailioOptionsAttempt, signalingAddress string) stepResult {
	codes := make([]string, 0, len(attempts))
	rtts := make([]int, 0, len(attempts))
	rttMax := 0
	classes := []string{}
	for _, a := range attempts {
		codes = append(codes, diagnosis.Truncate(a.ResultCode))
		rtts = append(rtts, a.RTTMs)
		if a.RTTMs > rttMax {
			rttMax = a.RTTMs
		}
		if c := optionsClass(a.ResultCode); c != "" {
			classes = append(classes, c)
		}
	}

	if len(classes) == 0 {
		return skippedBy(hintCheckUnavailable, "")
	}

	ev := map[string]any{
		diagnosis.EvAttemptCodes: codes,
		diagnosis.EvAttemptRTTMs: rtts,
		diagnosis.EvRTTMsMax:     rttMax,
	}

	// distinct classes in a fixed order
	distinct := map[string]bool{}
	for _, c := range classes {
		distinct[c] = true
	}

	if len(distinct) == 1 {
		class := classes[0]
		switch {
		case class == "ok":
			return stepResult{diagnosis.StepStatusPass, "The provider answers OPTIONS.", "", ev}
		case class == "no-response":
			return stepResult{diagnosis.StepStatusFail, "The provider did not answer OPTIONS.", hintNetworkOrFirewall, ev}
		case classIsAuth(class):
			if signalingAddress != "" {
				ev[diagnosis.EvSignalingAddress] = diagnosis.Truncate(signalingAddress)
			}
			return stepResult{diagnosis.StepStatusFail, "The provider answers OPTIONS with a refusal. It may not accept our signaling address or may need authentication.", hintCarrierRejectsOurIP, ev}
		default:
			return stepResult{diagnosis.StepStatusFail, "The provider answers OPTIONS with a server error.", hintCarrierFailure, ev}
		}
	}

	// mixed
	for _, class := range []string{"401", "403", "407"} {
		if distinct[class] {
			if signalingAddress != "" {
				ev[diagnosis.EvSignalingAddress] = diagnosis.Truncate(signalingAddress)
			}
			return stepResult{diagnosis.StepStatusFail, "The provider answers OPTIONS with a refusal in some attempts. It may not accept our signaling address or may need authentication.", hintCarrierRejectsOurIP, ev}
		}
	}
	if distinct["5xx"] {
		return stepResult{diagnosis.StepStatusFail, "The provider answers OPTIONS with a server error in some attempts.", hintCarrierFailure, ev}
	}

	return stepResult{diagnosis.StepStatusWarn, "The answers of the provider to OPTIONS are intermittent.", hintIntermittent, ev}
}

// ---- inbound ----

// allowlistInput is what the allow list step learned.
type allowlistInput struct {
	IPs        []string // the addresses that were checked
	Omitted    int      // addresses that were not checked
	NotAllowed []string
}

// ruleAllowlist judges the allow list check. Allowed is necessary, not sufficient.
func ruleAllowlist(in allowlistInput) stepResult {
	ev := map[string]any{
		diagnosis.EvIPs:             in.IPs,
		diagnosis.EvIPCount:         len(in.IPs) + in.Omitted,
		diagnosis.EvNotAllowedCount: len(in.NotAllowed),
	}
	if in.Omitted > 0 {
		ev[diagnosis.EvIPsOmitted] = in.Omitted
	}
	if len(in.NotAllowed) > 0 {
		ev[diagnosis.EvNotAllowedIPs] = in.NotAllowed
		return stepResult{diagnosis.StepStatusWarn, "An address of the provider is not on the inbound allow list. The inbound call is accepted only for a pstn.<domain> request domain from an allowed address.", hintInboundIPNotAllowed, ev}
	}

	return stepResult{diagnosis.StepStatusPass, "The addresses of the provider are on the inbound allow list. This is necessary but not enough: the inbound call is accepted only for a pstn.<domain> request domain.", "", ev}
}

func ruleAllowlistDNSFailure() stepResult {
	return stepResult{diagnosis.StepStatusFail, "The hostname of the provider does not resolve to an IPv4 address.", hintDNSFailure, map[string]any{diagnosis.EvIPCount: 0}}
}

// ruleInboundNumber judges the inbound number.
func ruleInboundNumber(flowSet bool) stepResult {
	ev := map[string]any{diagnosis.EvNumberFound: true, diagnosis.EvFlowSet: flowSet}
	if !flowSet {
		return stepResult{diagnosis.StepStatusWarn, "The number exists, but it has no call flow, so an inbound call has nothing to run.", hintNoCallFlow, ev}
	}

	return stepResult{diagnosis.StepStatusPass, "The number exists and has a call flow.", "", ev}
}

// observeInput is the result of the observation of the inbound call.
type observeInput struct {
	Arrived        bool
	CallID         string
	FlowStarted    bool
	SourceIP       string
	AllPollsFailed bool
}

// ruleObserve judges the observation of an inbound call.
func ruleObserve(in observeInput) stepResult {
	if in.Arrived {
		ev := map[string]any{
			diagnosis.EvArrived:       true,
			diagnosis.EvCallID:        in.CallID,
			diagnosis.EvFlowStarted:   in.FlowStarted,
			diagnosis.EvSourceIPKnown: in.SourceIP != "",
		}
		if in.SourceIP != "" {
			ev[diagnosis.EvSourceIP] = diagnosis.Truncate(in.SourceIP)
		}
		return stepResult{diagnosis.StepStatusPass, "An inbound call to the number arrived.", "", ev}
	}
	if in.AllPollsFailed {
		return skippedBy(hintCheckUnavailable, "")
	}

	return stepResult{diagnosis.StepStatusFail, "No inbound call to the number arrived in the observation window.", hintNoInboundSeen, map[string]any{diagnosis.EvArrived: false}}
}

// ---- invite probe ----

// probeOutcome is the outcome of the probe with what the rules need.
func ruleInviteProbe(res *requesthandler.KamailioInviteProbeResult, headersOmitted []string) stepResult {
	out := ruleInviteProbeVerdict(res, headersOmitted)
	if res.ProbeID == "" {
		return out
	}

	return withSIPCallIDs(out, []string{res.ProbeID})
}

func ruleInviteProbeVerdict(res *requesthandler.KamailioInviteProbeResult, headersOmitted []string) stepResult {
	ev := map[string]any{
		diagnosis.EvOutcome:     res.Outcome,
		diagnosis.EvProvisional: res.Provisional,
	}
	if res.FinalCode != 0 {
		ev[diagnosis.EvFinalCode] = res.FinalCode
	}
	if res.FirstResponseMs != 0 {
		ev[diagnosis.EvFirstResponseMs] = res.FirstResponseMs
	}
	if res.FinalMs != 0 {
		ev[diagnosis.EvFinalMs] = res.FinalMs
	}
	if len(headersOmitted) > 0 {
		ev[diagnosis.EvHeadersOmitted] = headersOmitted
	}
	if res.Detail != "" {
		ev[diagnosis.EvCheckDetail] = diagnosis.Truncate(res.Detail)
	}

	late := ""
	if res.Detail == "late_read_failed" {
		late = " A late answer may have been missed."
	}

	switch res.Outcome {
	case "answered":
		return stepResult{diagnosis.StepStatusWarn, "The probe was answered. The call can be billed. The route works." + late, hintAnsweredBillable, ev}
	case "ringing":
		return stepResult{diagnosis.StepStatusPass, "The provider rang. The route to the destination appears to work." + late, "", ev}
	case "rejected":
		switch res.FinalCode {
		case 403:
			return stepResult{diagnosis.StepStatusFail, "The provider rejected the probe because of the address or the authentication.", hintAuthOrIP, ev}
		case 404, 484:
			return stepResult{diagnosis.StepStatusFail, "The provider rejected the probe because it does not know the number. Check the number format and the tech prefix.", hintNumberOrTechPrefix, ev}
		case 488:
			return stepResult{diagnosis.StepStatusFail, "The provider rejected the media offer of the probe. Check the codecs.", hintCodecMismatch, ev}
		case 480, 486, 600, 603:
			// the signaling path works: the provider reached the point of asking the destination
			return stepResult{diagnosis.StepStatusWarn, "The provider answered the probe with a final code that says the destination is unavailable or busy. The route to the destination appears to work.", hintDestinationUnavailable, ev}
		}
		return stepResult{diagnosis.StepStatusFail, "The provider rejected the probe.", hintProviderRejected, ev}
	case "no-response":
		return stepResult{diagnosis.StepStatusFail, "The provider sent no provisional response." + late, hintNoProvisionalResponse, ev}
	case "timeout":
		return stepResult{diagnosis.StepStatusWarn, "The provider answered but made no progress before the timeout." + late, hintNoProgress, ev}
	case "dns-failure":
		return stepResult{diagnosis.StepStatusFail, "The host of the request URI does not resolve.", hintDNSFailure, ev}
	}

	res2 := skippedForCheckFailed(res.Detail)
	res2.Evidence[diagnosis.EvOutcome] = res.Outcome
	return res2
}

// probeRefund is true when the probe result means that nothing was sent, so the counter is given back.
func probeRefund(res *requesthandler.KamailioInviteProbeResult) bool {
	if res.Outcome == "dns-failure" {
		return true
	}
	return res.Outcome == "check-failed" && res.Detail == "busy"
}

// ---- probe input pre-check ----

var (
	regProbeUser       = regexp.MustCompile(`^[A-Za-z0-9+*#._~%-]+$`)
	regProbeHeaderName = regexp.MustCompile(`^[A-Za-z0-9-]{2,}$`)
)

const (
	probeMaxHeaders     = 8
	probeMaxHeaderValue = 200
	probeMaxSDPBytes    = 1200
)

// probeRefusedHeaders are the header names (lower case) the Kamailio probe API refuses in X-Probe-Hdr (the list of
// voip-kamailio-docker/docs/provider-probe-api.md in monorepo-voip; keep both in step). A provider tech
// header with one of these names is left out of the probe and reported as omitted, instead of failing the whole probe.
var probeRefusedHeaders = map[string]struct{}{
	"via": {}, "from": {}, "to": {}, "call-id": {}, "cseq": {}, "max-forwards": {}, "contact": {}, "route": {},
	"record-route": {}, "authorization": {}, "proxy-authorization": {}, "proxy-require": {}, "require": {},
	"supported": {}, "allow": {}, "expires": {}, "min-expires": {}, "session-expires": {}, "min-se": {},
	"replaces": {}, "refer-to": {}, "referred-by": {}, "event": {}, "subscription-state": {}, "rseq": {}, "rack": {},
}

// isProbeRefusedHeader reports whether the probe API refuses the header name (case-insensitive, Content-* included).
func isProbeRefusedHeader(name string) bool {
	n := strings.ToLower(name)
	if strings.HasPrefix(n, "content-") {
		return true
	}
	_, refused := probeRefusedHeaders[n]
	return refused
}

// checkProbeInput checks the input against the contract of the probe before it is sent. headers are the kept
// header lines, omitted are the names of the headers the probe API refuses and of the headers over the maximum. ok is false when the input cannot be sent.
func checkProbeInput(requestURI string, headers []cmdialspec.Header) (kept []string, omitted []string, ok bool) {
	rest, found := strings.CutPrefix(requestURI, "sip:")
	if !found {
		return nil, nil, false
	}
	user, host, found := strings.Cut(rest, "@")
	if !found || host == "" || !regProbeUser.MatchString(user) {
		return nil, nil, false
	}

	for _, h := range headers {
		if !regProbeHeaderName.MatchString(h.Name) || !printableASCII(h.Value, 1, probeMaxHeaderValue) {
			return nil, nil, false
		}
		if isProbeRefusedHeader(h.Name) || len(kept) >= probeMaxHeaders {
			omitted = append(omitted, h.Name)
			continue
		}
		kept = append(kept, fmt.Sprintf("%s: %s", h.Name, h.Value))
	}

	return kept, omitted, true
}

func printableASCII(s string, minLen, maxLen int) bool {
	if len(s) < minLen || len(s) > maxLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// buildProbeSDP builds the minimal audio offer from the provider codecs. No media is expected: the address is a
// documentation address.
func buildProbeSDP(codecs string) string {
	type pt struct {
		num  string
		name string
	}
	table := map[string]pt{
		"pcmu": {"0", "PCMU/8000"}, "ulaw": {"0", "PCMU/8000"},
		"pcma": {"8", "PCMA/8000"}, "alaw": {"8", "PCMA/8000"},
		"g722": {"9", "G722/8000"}, "g729": {"18", "G729/8000"},
	}

	chosen := []pt{}
	seen := map[string]bool{}
	for _, c := range strings.Split(codecs, ",") {
		if p, ok := table[strings.ToLower(strings.TrimSpace(c))]; ok && !seen[p.num] {
			seen[p.num] = true
			chosen = append(chosen, p)
		}
	}
	if len(chosen) == 0 {
		chosen = []pt{table["pcmu"], table["pcma"]}
	}

	nums := make([]string, 0, len(chosen))
	maps := make([]string, 0, len(chosen))
	for _, p := range chosen {
		nums = append(nums, p.num)
		maps = append(maps, fmt.Sprintf("a=rtpmap:%s %s", p.num, p.name))
	}

	lines := []string{
		"v=0",
		"o=- 0 0 IN IP4 192.0.2.1",
		"s=-",
		"c=IN IP4 192.0.2.1",
		"t=0 0",
		"m=audio 9 RTP/AVP " + strings.Join(nums, " "),
	}
	lines = append(lines, maps...)

	return strings.Join(lines, "\r\n") + "\r\n"
}

// ---- real call ----

// ruleRealConnect judges the connect step. unknown is true when the call state could not be read.
func ruleRealConnect(answered bool, hangupReason string, ringMs int, unknown bool) stepResult {
	if unknown {
		return skippedBy(hintCheckUnavailable, "")
	}

	// The call carries the provider diagnosis mark, so VoIPBin does not bill it. The carrier can still charge it.
	ev := map[string]any{diagnosis.EvAnswered: answered, diagnosis.EvVoipbinBilled: false, diagnosis.EvCarrierCost: true}
	if hangupReason != "" {
		ev[diagnosis.EvHangupReason] = diagnosis.Truncate(hangupReason)
	}
	if answered {
		if ringMs > 0 {
			ev[diagnosis.EvRingMs] = ringMs
		}
		return stepResult{diagnosis.StepStatusPass, "The call was answered.", "", ev}
	}

	switch hangupReason {
	case "busy":
		return stepResult{diagnosis.StepStatusFail, "The destination is busy.", hintCalleeBusy, ev}
	case "noanswer", "dialout":
		return stepResult{diagnosis.StepStatusFail, "The destination did not answer.", hintNoAnswer, ev}
	case "failed":
		return stepResult{diagnosis.StepStatusFail, "The call attempt did not reach the phone network.", hintCallFailed, ev}
	}

	return stepResult{diagnosis.StepStatusFail, "The call was not answered.", hintCallNotAnswered, ev}
}

// ruleRealDTMF judges the key press of the destination.
func ruleRealDTMF(answered bool, digits string) stepResult {
	if !answered {
		return skippedBy(hintCallNotAnswered, "")
	}
	if digits != "" {
		return stepResult{diagnosis.StepStatusPass, "A key press of the destination was received. Audio from the destination to us works.", "", map[string]any{diagnosis.EvDigitsReceived: true}}
	}

	return stepResult{diagnosis.StepStatusWarn, "No key press was received. The destination may not have pressed a key, or audio from the destination does not reach us.", hintDTMFNotReceived, map[string]any{diagnosis.EvDigitsReceived: false}}
}

// ruleRealMedia judges the RTP counters. rtcp is the quality of the call when the timeline had it.
func ruleRealMedia(answered bool, stats *cmrtpstat.Stats, rtcp *tmsipmessage.RTCPStats) stepResult {
	if !answered {
		return skippedBy(hintCallNotAnswered, "")
	}
	if stats == nil || !stats.Available {
		return skippedBy(hintMediaStatsUnavailable, "")
	}

	ev := map[string]any{
		diagnosis.EvInboundPackets:  stats.InboundPackets,
		diagnosis.EvOutboundPackets: stats.OutboundPackets,
	}
	if stats.Codec != "" {
		ev[diagnosis.EvNegotiatedCodec] = diagnosis.Truncate(stats.Codec)
	}
	if rtcp != nil {
		ev[diagnosis.EvMOS] = rtcp.MOS
		ev[diagnosis.EvPacketLossPct] = rtcp.PacketLossPct
		ev[diagnosis.EvJitter] = rtcp.Jitter
	}

	switch {
	case stats.InboundPackets <= 0:
		return stepResult{diagnosis.StepStatusFail, "No audio packets were received from the provider.", hintNoInboundRTP, ev}
	case stats.OutboundPackets <= 0:
		return stepResult{diagnosis.StepStatusFail, "No audio packets were sent to the provider. A packet count on our side does not prove that the destination heard it.", hintNoOutboundRTP, ev}
	}

	return stepResult{diagnosis.StepStatusPass, "Audio packets flow in both directions.", "", ev}
}

// ---- report ----

// scenarioResult returns the worst verdict of the steps of the scenario, for the metric.
func scenarioResult(steps []diagnosis.Step, scenario diagnosis.Scenario) string {
	rank := map[diagnosis.StepStatus]int{
		diagnosis.StepStatusRunning: 0,
		diagnosis.StepStatusPass:    1,
		diagnosis.StepStatusSkipped: 2,
		diagnosis.StepStatusWarn:    3,
		diagnosis.StepStatusFail:    4,
	}

	worst := ""
	for _, s := range steps {
		if s.Scenario != scenario {
			continue
		}
		if worst == "" || rank[s.Status] > rank[diagnosis.StepStatus(worst)] {
			worst = string(s.Status)
		}
	}
	if worst == "" {
		return "none"
	}
	return worst
}
