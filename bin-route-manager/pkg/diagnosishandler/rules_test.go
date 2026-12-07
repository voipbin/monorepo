package diagnosishandler

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	cmdialspec "monorepo/bin-call-manager/models/dialspec"
	cmrtpstat "monorepo/bin-call-manager/models/rtpstat"
	"monorepo/bin-common-handler/pkg/requesthandler"
	tmsipmessage "monorepo/bin-timeline-manager/models/sipmessage"

	"monorepo/bin-route-manager/models/diagnosis"
)

func att(codes ...string) []requesthandler.KamailioOptionsAttempt {
	res := []requesthandler.KamailioOptionsAttempt{}
	for i, c := range codes {
		res = append(res, requesthandler.KamailioOptionsAttempt{ResultCode: c, RTTMs: 10 * (i + 1)})
	}
	return res
}

func Test_ruleStaticFields(t *testing.T) {
	tests := []struct {
		name     string
		hostname string
		codecs   string
		status   diagnosis.StepStatus
		hint     string
	}{
		{"ok", "sip.example.com", "pcmu,pcma", diagnosis.StepStatusPass, ""},
		{"ok no codecs", "sip.example.com", "", diagnosis.StepStatusPass, ""},
		{"empty hostname", "", "", diagnosis.StepStatusFail, hintHostnameEmpty},
		{"blank hostname", "  ", "", diagnosis.StepStatusFail, hintHostnameEmpty},
		{"port", "sip.example.com:5060", "", diagnosis.StepStatusWarn, hintHostnameHasPort},
		{"bad chars", "sip_example.com", "", diagnosis.StepStatusFail, hintHostnameBadChars},
		{"bad chars with space", "sip example.com", "", diagnosis.StepStatusFail, hintHostnameBadChars},
		{"port and bad chars", "sip_example.com:5060", "", diagnosis.StepStatusFail, hintHostnameBadChars},
		{"codec invalid", "sip.example.com", "pcmu,p cma", diagnosis.StepStatusFail, hintCodecInvalid},
		{"codec empty element", "sip.example.com", "pcmu,,pcma", diagnosis.StepStatusFail, hintCodecInvalid},
		{"codec invalid beats port", "sip.example.com:5060", "p cma", diagnosis.StepStatusFail, hintCodecInvalid},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ruleStaticFields(tt.hostname, tt.codecs)
			if res.Status != tt.status || res.Hint != tt.hint {
				t.Errorf("Wrong match. expect: %s %q, got: %s %q", tt.status, tt.hint, res.Status, res.Hint)
			}
			if res.Summary == "" {
				t.Errorf("the summary must not be empty")
			}
		})
	}
}

func Test_ruleStaticPreview(t *testing.T) {
	spec := &cmdialspec.DialSpec{
		RequestURI:  "sip:00" + "821055550100@sip.example.com;transport=udp",
		Headers:     []cmdialspec.Header{{Name: "X-Account", Value: "secret-value"}},
		CodecHeader: &cmdialspec.Header{Name: "VBOUT-CODECS", Value: "pcmu"},
	}

	t.Run("pass with position", func(t *testing.T) {
		res := ruleStaticPreview(spec, routeOrder{Known: true, Total: 3, Position: 2})
		if res.Status != diagnosis.StepStatusPass {
			t.Fatalf("got %s", res.Status)
		}
		if res.Evidence[diagnosis.EvProviderPosition] != 2 || res.Evidence[diagnosis.EvRoutesTotal] != 3 {
			t.Errorf("wrong route evidence: %v", res.Evidence)
		}
		if res.Evidence[diagnosis.EvRequestURIShape] != requestURIShape {
			t.Errorf("wrong shape")
		}
		ch, _ := res.Evidence[diagnosis.EvCodecHeader].(map[string]any)
		if ch["internal"] != true || ch["note"] != "removed before the carrier" {
			t.Errorf("wrong codec header: %v", ch)
		}
		if !reflect.DeepEqual(res.Evidence[diagnosis.EvHeaderNames], []string{"X-Account"}) {
			t.Errorf("wrong names")
		}
	})

	t.Run("skipped header warns", func(t *testing.T) {
		s := *spec
		s.SkippedHeaders = []string{"Via"}
		res := ruleStaticPreview(&s, routeOrder{Known: true, Total: 1, Position: 1})
		if res.Status != diagnosis.StepStatusWarn || res.Hint != hintTechHeaderSkipped || res.Evidence[diagnosis.EvHeaderSkippedCount] != 1 {
			t.Errorf("wrong: %v %q", res.Status, res.Hint)
		}
	})

	t.Run("not in route warns", func(t *testing.T) {
		res := ruleStaticPreview(spec, routeOrder{Known: true, Total: 2})
		if res.Status != diagnosis.StepStatusWarn || res.Hint != hintProviderNotInRoute {
			t.Errorf("wrong: %v %q", res.Status, res.Hint)
		}
		if _, ok := res.Evidence[diagnosis.EvProviderPosition]; ok {
			t.Errorf("no position expected")
		}
	})

	t.Run("route list unknown passes without route evidence", func(t *testing.T) {
		res := ruleStaticPreview(&cmdialspec.DialSpec{RequestURI: "sip:1@h"}, routeOrder{})
		if res.Status != diagnosis.StepStatusPass {
			t.Errorf("got %s", res.Status)
		}
		if _, ok := res.Evidence[diagnosis.EvRoutesTotal]; ok {
			t.Errorf("no routes_total expected")
		}
		if _, ok := res.Evidence[diagnosis.EvCodecHeader]; ok {
			t.Errorf("no codec header expected")
		}
	})
}

func Test_ruleDNS(t *testing.T) {
	tests := []struct {
		name   string
		dns    requesthandler.KamailioDNSResult
		status diagnosis.StepStatus
		hint   string
	}{
		{"ok", requesthandler.KamailioDNSResult{ResultCode: "ok", IPs: []string{"192.0.2.1", "192.0.2.2"}}, diagnosis.StepStatusPass, ""},
		{"dns failure", requesthandler.KamailioDNSResult{ResultCode: "dns-failure", Detail: "invalid_hostname"}, diagnosis.StepStatusFail, hintDNSFailure},
		{"check failed", requesthandler.KamailioDNSResult{ResultCode: "check-failed", Detail: "dns_error"}, diagnosis.StepStatusSkipped, hintCheckUnavailable},
		{"check failed busy", requesthandler.KamailioDNSResult{ResultCode: "check-failed", Detail: "busy"}, diagnosis.StepStatusSkipped, hintProbeBusy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ruleDNS(tt.dns)
			if res.Status != tt.status || res.Hint != tt.hint {
				t.Errorf("Wrong match. expect: %s %q, got: %s %q", tt.status, tt.hint, res.Status, res.Hint)
			}
		})
	}

	res := ruleDNS(requesthandler.KamailioDNSResult{ResultCode: "ok", IPs: []string{"192.0.2.1", "192.0.2.2"}})
	if res.Evidence[diagnosis.EvIPCount] != 2 {
		t.Errorf("wrong ip count")
	}
}

func Test_ruleOptions(t *testing.T) {
	tests := []struct {
		name     string
		attempts []requesthandler.KamailioOptionsAttempt
		status   diagnosis.StepStatus
		hint     string
		addr     bool // the signaling address is shown
	}{
		{"all 200", att("200", "200", "200"), diagnosis.StepStatusPass, "", false},
		{"all 404 passes", att("404", "404", "404"), diagnosis.StepStatusPass, "", false},
		{"6xx passes", att("603", "603", "603"), diagnosis.StepStatusPass, "", false},
		{"ok and 404 and 6xx all pass", att("200", "404", "603"), diagnosis.StepStatusPass, "", false},
		{"all no-response", att("no-response", "no-response", "no-response"), diagnosis.StepStatusFail, hintNetworkOrFirewall, false},
		{"all 401", att("401", "401", "401"), diagnosis.StepStatusFail, hintCarrierRejectsOurIP, true},
		{"all 403", att("403", "403", "403"), diagnosis.StepStatusFail, hintCarrierRejectsOurIP, true},
		{"all 407", att("407", "407"), diagnosis.StepStatusFail, hintCarrierRejectsOurIP, true},
		{"all 503", att("503", "503", "503"), diagnosis.StepStatusFail, hintCarrierFailure, false},
		{"mixed 500 502 is mixed fail", att("500", "502", "500"), diagnosis.StepStatusFail, hintCarrierFailure, false},
		{"mixed ok no-response warns", att("200", "no-response", "200"), diagnosis.StepStatusWarn, hintIntermittent, false},
		{"mixed 404 no-response warns", att("404", "no-response"), diagnosis.StepStatusWarn, hintIntermittent, false},
		{"mixed ok 403 fails", att("200", "403", "200"), diagnosis.StepStatusFail, hintCarrierRejectsOurIP, true},
		{"mixed ok 401 fails", att("200", "401"), diagnosis.StepStatusFail, hintCarrierRejectsOurIP, true},
		{"mixed ok 503 fails", att("200", "503", "200"), diagnosis.StepStatusFail, hintCarrierFailure, false},
		{"mixed no-response 503 fails", att("no-response", "503"), diagnosis.StepStatusFail, hintCarrierFailure, false},
		{"mixed 403 503 prefers the address hint", att("503", "403"), diagnosis.StepStatusFail, hintCarrierRejectsOurIP, true},
		{"only unusable attempts", att("check-failed", ""), diagnosis.StepStatusSkipped, hintCheckUnavailable, false},
		{"no attempts", nil, diagnosis.StepStatusSkipped, hintCheckUnavailable, false},
		{"unusable ones are left out", att("check-failed", "200"), diagnosis.StepStatusPass, "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ruleOptions(tt.attempts, "203.0.113.5:5060")
			if res.Status != tt.status || res.Hint != tt.hint {
				t.Fatalf("Wrong match. expect: %s %q, got: %s %q", tt.status, tt.hint, res.Status, res.Hint)
			}
			_, has := res.Evidence[diagnosis.EvSignalingAddress]
			if has != tt.addr {
				t.Errorf("signaling address shown: %v, expect %v", has, tt.addr)
			}
		})
	}

	// no configured address: nothing to show
	res := ruleOptions(att("403"), "")
	if _, ok := res.Evidence[diagnosis.EvSignalingAddress]; ok {
		t.Errorf("no address expected")
	}

	// evidence
	res = ruleOptions(att("200", "no-response"), "")
	if !reflect.DeepEqual(res.Evidence[diagnosis.EvAttemptCodes], []string{"200", "no-response"}) ||
		!reflect.DeepEqual(res.Evidence[diagnosis.EvAttemptRTTMs], []int{10, 20}) ||
		res.Evidence[diagnosis.EvRTTMsMax] != 20 {
		t.Errorf("wrong evidence: %v", res.Evidence)
	}
}

func Test_ruleSignal(t *testing.T) {
	ok := &requesthandler.KamailioOptionsDiagnoseResult{
		Outcome:  "completed",
		DNS:      requesthandler.KamailioDNSResult{ResultCode: "ok", IPs: []string{"192.0.2.1"}},
		Attempts: att("200", "200", "200"),
	}

	tests := []struct {
		name    string
		res     *requesthandler.KamailioOptionsDiagnoseResult
		err     error
		dnsStat diagnosis.StepStatus
		dnsHint string
		optStat diagnosis.StepStatus
		optHint string
	}{
		{"ok", ok, nil, diagnosis.StepStatusPass, "", diagnosis.StepStatusPass, ""},
		{"503", nil, &requesthandler.KamailioProbeError{StatusCode: 503}, diagnosis.StepStatusSkipped, hintProbeUnavailable, diagnosis.StepStatusSkipped, hintProbeUnavailable},
		{"400", nil, &requesthandler.KamailioProbeError{StatusCode: 400, Detail: "invalid_hostname"}, diagnosis.StepStatusSkipped, hintCheckUnavailable, diagnosis.StepStatusSkipped, hintCheckUnavailable},
		{"other error", nil, context_err{}, diagnosis.StepStatusSkipped, hintCheckUnavailable, diagnosis.StepStatusSkipped, hintCheckUnavailable},
		{"check failed", &requesthandler.KamailioOptionsDiagnoseResult{Outcome: "check-failed", Detail: "forbidden"}, nil, diagnosis.StepStatusSkipped, hintCheckUnavailable, diagnosis.StepStatusSkipped, hintCheckUnavailable},
		{"busy", &requesthandler.KamailioOptionsDiagnoseResult{Outcome: "check-failed", Detail: "busy"}, nil, diagnosis.StepStatusSkipped, hintProbeBusy, diagnosis.StepStatusSkipped, hintProbeBusy},
		{"dns failure", &requesthandler.KamailioOptionsDiagnoseResult{Outcome: "completed", DNS: requesthandler.KamailioDNSResult{ResultCode: "dns-failure"}}, nil, diagnosis.StepStatusFail, hintDNSFailure, diagnosis.StepStatusSkipped, hintDNSFailure},
		{"dns check failed", &requesthandler.KamailioOptionsDiagnoseResult{Outcome: "completed", DNS: requesthandler.KamailioDNSResult{ResultCode: "check-failed", Detail: "dns_error"}}, nil, diagnosis.StepStatusSkipped, hintCheckUnavailable, diagnosis.StepStatusSkipped, hintCheckUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dns, opt := ruleSignal(tt.res, tt.err, "")
			if dns.Status != tt.dnsStat || dns.Hint != tt.dnsHint {
				t.Errorf("dns: expect %s %q, got %s %q", tt.dnsStat, tt.dnsHint, dns.Status, dns.Hint)
			}
			if opt.Status != tt.optStat || opt.Hint != tt.optHint {
				t.Errorf("options: expect %s %q, got %s %q", tt.optStat, tt.optHint, opt.Status, opt.Hint)
			}
		})
	}
}

type context_err struct{}

func (context_err) Error() string { return "transport" }

func Test_ruleAllowlist(t *testing.T) {
	res := ruleAllowlist(allowlistInput{IPs: []string{"192.0.2.1", "192.0.2.2"}})
	if res.Status != diagnosis.StepStatusPass || !strings.Contains(res.Summary, "pstn.<domain>") {
		t.Errorf("wrong pass: %v %q", res.Status, res.Summary)
	}

	res = ruleAllowlist(allowlistInput{IPs: []string{"192.0.2.1", "192.0.2.2"}, NotAllowed: []string{"192.0.2.2"}, Omitted: 3})
	if res.Status != diagnosis.StepStatusWarn || res.Hint != hintInboundIPNotAllowed || !strings.Contains(res.Summary, "pstn.<domain>") {
		t.Errorf("wrong warn: %v %q", res.Status, res.Hint)
	}
	if res.Evidence[diagnosis.EvIPCount] != 5 || res.Evidence[diagnosis.EvIPsOmitted] != 3 || res.Evidence[diagnosis.EvNotAllowedCount] != 1 {
		t.Errorf("wrong evidence: %v", res.Evidence)
	}

	res = ruleAllowlistDNSFailure()
	if res.Status != diagnosis.StepStatusFail || res.Hint != hintDNSFailure {
		t.Errorf("wrong dns failure")
	}
}

func Test_ruleInboundNumber(t *testing.T) {
	if res := ruleInboundNumber(true); res.Status != diagnosis.StepStatusPass {
		t.Errorf("wrong pass")
	}
	if res := ruleInboundNumber(false); res.Status != diagnosis.StepStatusWarn || res.Hint != hintNoCallFlow {
		t.Errorf("wrong warn")
	}
}

func Test_ruleObserve(t *testing.T) {
	res := ruleObserve(observeInput{Arrived: true, CallID: "c1", FlowStarted: true, SourceIP: "192.0.2.77"})
	if res.Status != diagnosis.StepStatusPass || res.Evidence[diagnosis.EvSourceIPKnown] != true || res.Evidence[diagnosis.EvSourceIP] != "192.0.2.77" {
		t.Errorf("wrong arrived: %v", res)
	}

	res = ruleObserve(observeInput{Arrived: true, CallID: "c1"})
	if res.Evidence[diagnosis.EvSourceIPKnown] != false || res.Evidence[diagnosis.EvFlowStarted] != false {
		t.Errorf("wrong unknown source: %v", res.Evidence)
	}
	if _, ok := res.Evidence[diagnosis.EvSourceIP]; ok {
		t.Errorf("no source ip expected")
	}

	if res := ruleObserve(observeInput{}); res.Status != diagnosis.StepStatusFail || res.Hint != hintNoInboundSeen {
		t.Errorf("wrong none")
	}
	if res := ruleObserve(observeInput{AllPollsFailed: true}); res.Status != diagnosis.StepStatusSkipped {
		t.Errorf("wrong all failed")
	}
}

func Test_ruleInviteProbe(t *testing.T) {
	tests := []struct {
		name   string
		res    requesthandler.KamailioInviteProbeResult
		status diagnosis.StepStatus
		hint   string
	}{
		{"answered", requesthandler.KamailioInviteProbeResult{Outcome: "answered"}, diagnosis.StepStatusWarn, hintAnsweredBillable},
		{"ringing", requesthandler.KamailioInviteProbeResult{Outcome: "ringing", FinalCode: 487}, diagnosis.StepStatusPass, ""},
		{"rejected 403", requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 403}, diagnosis.StepStatusFail, hintAuthOrIP},
		{"rejected 404", requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 404}, diagnosis.StepStatusFail, hintNumberOrTechPrefix},
		{"rejected 484", requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 484}, diagnosis.StepStatusFail, hintNumberOrTechPrefix},
		{"rejected 488", requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 488}, diagnosis.StepStatusFail, hintCodecMismatch},
		{"rejected 486", requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 486}, diagnosis.StepStatusWarn, hintDestinationUnavailable},
		{"rejected 480", requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 480}, diagnosis.StepStatusWarn, hintDestinationUnavailable},
		{"rejected 600", requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 600}, diagnosis.StepStatusWarn, hintDestinationUnavailable},
		{"rejected 603", requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 603}, diagnosis.StepStatusWarn, hintDestinationUnavailable},
		{"rejected 503", requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 503}, diagnosis.StepStatusFail, hintProviderRejected},
		{"rejected 500", requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 500}, diagnosis.StepStatusFail, hintProviderRejected},
		{"no-response", requesthandler.KamailioInviteProbeResult{Outcome: "no-response"}, diagnosis.StepStatusFail, hintNoProvisionalResponse},
		{"timeout", requesthandler.KamailioInviteProbeResult{Outcome: "timeout", Provisional: []int{100}}, diagnosis.StepStatusWarn, hintNoProgress},
		{"dns-failure", requesthandler.KamailioInviteProbeResult{Outcome: "dns-failure"}, diagnosis.StepStatusFail, hintDNSFailure},
		{"check-failed", requesthandler.KamailioInviteProbeResult{Outcome: "check-failed", Detail: "transport"}, diagnosis.StepStatusSkipped, hintCheckUnavailable},
		{"check-failed busy", requesthandler.KamailioInviteProbeResult{Outcome: "check-failed", Detail: "busy"}, diagnosis.StepStatusSkipped, hintProbeBusy},
		{"unknown outcome", requesthandler.KamailioInviteProbeResult{Outcome: "weird"}, diagnosis.StepStatusSkipped, hintCheckUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ruleInviteProbe(&tt.res, nil)
			if res.Status != tt.status || res.Hint != tt.hint {
				t.Errorf("Wrong match. expect: %s %q, got: %s %q", tt.status, tt.hint, res.Status, res.Hint)
			}
		})
	}

	// late read failure is said in the summary
	res := ruleInviteProbe(&requesthandler.KamailioInviteProbeResult{Outcome: "timeout", Detail: "late_read_failed"}, []string{"X-Extra"})
	if !strings.Contains(res.Summary, "late answer may have been missed") {
		t.Errorf("late read not said: %q", res.Summary)
	}
	if !reflect.DeepEqual(res.Evidence[diagnosis.EvHeadersOmitted], []string{"X-Extra"}) {
		t.Errorf("headers omitted missing")
	}
}

func Test_probeRefund(t *testing.T) {
	tests := []struct {
		res    requesthandler.KamailioInviteProbeResult
		expect bool
	}{
		{requesthandler.KamailioInviteProbeResult{Outcome: "dns-failure"}, true},
		{requesthandler.KamailioInviteProbeResult{Outcome: "check-failed", Detail: "busy"}, true},
		{requesthandler.KamailioInviteProbeResult{Outcome: "check-failed", Detail: "transport"}, false},
		{requesthandler.KamailioInviteProbeResult{Outcome: "answered"}, false},
		{requesthandler.KamailioInviteProbeResult{Outcome: "no-response"}, false},
	}
	for _, tt := range tests {
		if got := probeRefund(&tt.res); got != tt.expect {
			t.Errorf("%s/%s: expect %v, got %v", tt.res.Outcome, tt.res.Detail, tt.expect, got)
		}
	}
}

func Test_checkProbeInput(t *testing.T) {
	good := "sip:0082" + "1055550100@sip.example.com;transport=udp"

	tests := []struct {
		name    string
		uri     string
		headers []cmdialspec.Header
		ok      bool
		kept    int
		omitted int
	}{
		{"ok", good, []cmdialspec.Header{{Name: "X-Account", Value: "abc"}}, true, 1, 0},
		{"no headers", good, nil, true, 0, 0},
		{"not sip", "tel:+8210", nil, false, 0, 0},
		{"no host", "sip:1234@", nil, false, 0, 0},
		{"no at", "sip:1234", nil, false, 0, 0},
		{"bad user", "sip:12 34@host", nil, false, 0, 0},
		{"bad user char", "sip:12<34@host", nil, false, 0, 0},
		{"name too short", good, []cmdialspec.Header{{Name: "X", Value: "a"}}, false, 0, 0},
		{"name bad char", good, []cmdialspec.Header{{Name: "X_Name", Value: "a"}}, false, 0, 0},
		{"empty value", good, []cmdialspec.Header{{Name: "X-Name", Value: ""}}, false, 0, 0},
		{"crlf value", good, []cmdialspec.Header{{Name: "X-Name", Value: "a\r\nb"}}, false, 0, 0},
		{"non ascii value", good, []cmdialspec.Header{{Name: "X-Name", Value: "é"}}, false, 0, 0},
		{"long value", good, []cmdialspec.Header{{Name: "X-Name", Value: strings.Repeat("a", 201)}}, false, 0, 0},
		{"refused name", good, []cmdialspec.Header{{Name: "Supported", Value: "100rel"}, {Name: "X-Account", Value: "abc"}}, true, 1, 1},
		{"refused name, case-insensitive", good, []cmdialspec.Header{{Name: "ALLOW", Value: "INVITE"}}, true, 0, 1},
		{"refused Content-*", good, []cmdialspec.Header{{Name: "Content-Disposition", Value: "x"}}, true, 0, 1},
		{"max value", good, []cmdialspec.Header{{Name: "X-Name", Value: strings.Repeat("a", 200)}}, true, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kept, omitted, ok := checkProbeInput(tt.uri, tt.headers)
			if ok != tt.ok || len(kept) != tt.kept || len(omitted) != tt.omitted {
				t.Errorf("Wrong match. got ok=%v kept=%d omitted=%d", ok, len(kept), len(omitted))
			}
		})
	}

	// every name the probe API refuses is left out
	for _, name := range []string{"Via", "From", "To", "Call-ID", "CSeq", "Max-Forwards", "Contact", "Route", "Record-Route",
		"Content-Type", "Content-Length", "Authorization", "Proxy-Authorization", "Proxy-Require", "Require", "Supported",
		"Allow", "Expires", "Min-Expires", "Session-Expires", "Min-SE", "Replaces", "Refer-To", "Referred-By", "Event",
		"Subscription-State", "RSeq", "RAck"} {
		kept, omitted, ok := checkProbeInput(good, []cmdialspec.Header{{Name: name, Value: "v"}})
		if !ok || len(kept) != 0 || !reflect.DeepEqual(omitted, []string{name}) {
			t.Errorf("refused header %s: %v %v %v", name, ok, kept, omitted)
		}
	}

	// refused headers do not use up the maximum of 8
	mixed := []cmdialspec.Header{{Name: "Via", Value: "v"}, {Name: "Allow", Value: "v"}}
	for i := 0; i < 9; i++ {
		mixed = append(mixed, cmdialspec.Header{Name: "X-M" + string(rune('A'+i)), Value: "v"})
	}
	kept, omitted, ok := checkProbeInput(good, mixed)
	if !ok || len(kept) != 8 || !reflect.DeepEqual(omitted, []string{"Via", "Allow", "X-MI"}) {
		t.Errorf("wrong mixed omit: %v %v %v", ok, kept, omitted)
	}

	// more than 8 headers: the rest is named
	headers := []cmdialspec.Header{}
	for i := 0; i < 10; i++ {
		headers = append(headers, cmdialspec.Header{Name: "X-H" + string(rune('A'+i)), Value: "v"})
	}
	kept, omitted, ok = checkProbeInput(good, headers)
	if !ok || len(kept) != 8 || !reflect.DeepEqual(omitted, []string{"X-HI", "X-HJ"}) {
		t.Errorf("wrong omit: %v %v %v", ok, kept, omitted)
	}
	if kept[0] != "X-HA: v" {
		t.Errorf("wrong line: %q", kept[0])
	}
}

func Test_buildProbeSDP(t *testing.T) {
	tests := []struct {
		codecs string
		expect string
	}{
		{"", "m=audio 9 RTP/AVP 0 8\r\n"},
		{"pcma", "m=audio 9 RTP/AVP 8\r\n"},
		{"PCMU, pcma", "m=audio 9 RTP/AVP 0 8\r\n"},
		{"alaw,ulaw", "m=audio 9 RTP/AVP 8 0\r\n"},
		{"opus,speex", "m=audio 9 RTP/AVP 0 8\r\n"},
		{"pcmu,pcmu", "m=audio 9 RTP/AVP 0\r\n"},
	}
	for _, tt := range tests {
		sdp := buildProbeSDP(tt.codecs)
		if !strings.Contains(sdp, tt.expect) {
			t.Errorf("%q: %q does not hold %q", tt.codecs, sdp, tt.expect)
		}
		for _, want := range []string{"v=0\r\n", "o=- 0 0 IN IP4 192.0.2.1\r\n", "c=IN IP4 192.0.2.1\r\n", "a=rtpmap:"} {
			if !strings.Contains(sdp, want) {
				t.Errorf("%q: missing %q", tt.codecs, want)
			}
		}
		if strings.Contains(sdp, "\n") && strings.Count(sdp, "\r\n") != strings.Count(sdp, "\n") {
			t.Errorf("a bare LF in the SDP")
		}
		if len(sdp) > probeMaxSDPBytes {
			t.Errorf("SDP too long")
		}
	}
	if !strings.HasPrefix(buildProbeSDP(""), "v=0") {
		t.Errorf("SDP must start with v=0")
	}
}

func Test_ruleRealConnect(t *testing.T) {
	tests := []struct {
		name     string
		answered bool
		reason   string
		unknown  bool
		status   diagnosis.StepStatus
		hint     string
	}{
		{"answered", true, "normal", false, diagnosis.StepStatusPass, ""},
		{"busy", false, "busy", false, diagnosis.StepStatusFail, hintCalleeBusy},
		{"noanswer", false, "noanswer", false, diagnosis.StepStatusFail, hintNoAnswer},
		{"dialout", false, "dialout", false, diagnosis.StepStatusFail, hintNoAnswer},
		{"failed", false, "failed", false, diagnosis.StepStatusFail, hintCallFailed},
		{"cancel", false, "cancel", false, diagnosis.StepStatusFail, hintCallNotAnswered},
		{"empty reason", false, "", false, diagnosis.StepStatusFail, hintCallNotAnswered},
		{"unknown state", false, "", true, diagnosis.StepStatusSkipped, hintCheckUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ruleRealConnect(tt.answered, tt.reason, 1200, tt.unknown)
			if res.Status != tt.status || res.Hint != tt.hint {
				t.Errorf("Wrong match. expect: %s %q, got: %s %q", tt.status, tt.hint, res.Status, res.Hint)
			}
		})
	}

	res := ruleRealConnect(true, "normal", 1200, false)
	if res.Evidence[diagnosis.EvRingMs] != 1200 || res.Evidence[diagnosis.EvHangupReason] != "normal" {
		t.Errorf("wrong evidence: %v", res.Evidence)
	}
	// the evidence says that VoIPBin does not bill the call and the carrier can (the base of the UI warning)
	for _, answered := range []bool{true, false} {
		res := ruleRealConnect(answered, "busy", 0, false)
		if res.Evidence[diagnosis.EvVoipbinBilled] != false || res.Evidence[diagnosis.EvCarrierCost] != true {
			t.Errorf("wrong billing evidence. answered: %v, evidence: %v", answered, res.Evidence)
		}
	}
}

func Test_ruleRealDTMF(t *testing.T) {
	if res := ruleRealDTMF(true, "5"); res.Status != diagnosis.StepStatusPass {
		t.Errorf("wrong pass")
	}
	if res := ruleRealDTMF(true, ""); res.Status != diagnosis.StepStatusWarn || res.Hint != hintDTMFNotReceived {
		t.Errorf("wrong warn")
	}
	if res := ruleRealDTMF(false, "5"); res.Status != diagnosis.StepStatusSkipped {
		t.Errorf("wrong skipped")
	}

	// the digit itself is not in the evidence
	res := ruleRealDTMF(true, "5")
	if b, _ := json.Marshal(res.Evidence); strings.Contains(string(b), "\"5\"") {
		t.Errorf("the digit must not be in the evidence: %s", b)
	}
}

func Test_ruleRealMedia(t *testing.T) {
	tests := []struct {
		name     string
		answered bool
		stats    *cmrtpstat.Stats
		status   diagnosis.StepStatus
		hint     string
	}{
		{"both flow", true, &cmrtpstat.Stats{Available: true, InboundPackets: 100, OutboundPackets: 90, Codec: "PCMU"}, diagnosis.StepStatusPass, ""},
		{"no inbound", true, &cmrtpstat.Stats{Available: true, InboundPackets: 0, OutboundPackets: 90}, diagnosis.StepStatusFail, hintNoInboundRTP},
		{"no inbound and no outbound is inbound", true, &cmrtpstat.Stats{Available: true}, diagnosis.StepStatusFail, hintNoInboundRTP},
		{"no outbound", true, &cmrtpstat.Stats{Available: true, InboundPackets: 100}, diagnosis.StepStatusFail, hintNoOutboundRTP},
		{"not available", true, &cmrtpstat.Stats{Available: false, InboundPackets: 100, OutboundPackets: 100}, diagnosis.StepStatusSkipped, hintMediaStatsUnavailable},
		{"nil stats", true, nil, diagnosis.StepStatusSkipped, hintMediaStatsUnavailable},
		{"not answered", false, &cmrtpstat.Stats{Available: true, InboundPackets: 1, OutboundPackets: 1}, diagnosis.StepStatusSkipped, hintCallNotAnswered},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ruleRealMedia(tt.answered, tt.stats, nil, "")
			if res.Status != tt.status || res.Hint != tt.hint {
				t.Errorf("Wrong match. expect: %s %q, got: %s %q", tt.status, tt.hint, res.Status, res.Hint)
			}
		})
	}

	// the codec is shown only when the statistics have it
	res := ruleRealMedia(true, &cmrtpstat.Stats{Available: true, InboundPackets: 1, OutboundPackets: 1}, nil, "")
	if _, ok := res.Evidence[diagnosis.EvNegotiatedCodec]; ok {
		t.Errorf("no codec expected")
	}
	res = ruleRealMedia(true, &cmrtpstat.Stats{Available: true, InboundPackets: 1, OutboundPackets: 1, Codec: "PCMA"}, &tmsipmessage.RTCPStats{MOS: 4.1, Jitter: 7, PacketLossPct: 0.5}, "")
	if res.Evidence[diagnosis.EvNegotiatedCodec] != "PCMA" || res.Evidence[diagnosis.EvMOS] != 4.1 || res.Evidence[diagnosis.EvJitter] != 7 || res.Evidence[diagnosis.EvPacketLossPct] != 0.5 {
		t.Errorf("wrong quality evidence: %v", res.Evidence)
	}
}

func Test_rules_determinism(t *testing.T) {
	a := ruleOptions(att("200", "403", "no-response"), "203.0.113.5:5060")
	b := ruleOptions(att("200", "403", "no-response"), "203.0.113.5:5060")
	if !reflect.DeepEqual(a, b) {
		t.Errorf("the same input must give the same result")
	}
}

func Test_scenarioResult(t *testing.T) {
	steps := []diagnosis.Step{
		{ID: "a", Scenario: diagnosis.ScenarioStatic, Status: diagnosis.StepStatusPass},
		{ID: "b", Scenario: diagnosis.ScenarioStatic, Status: diagnosis.StepStatusWarn},
		{ID: "c", Scenario: diagnosis.ScenarioSignal, Status: diagnosis.StepStatusSkipped},
		{ID: "d", Scenario: diagnosis.ScenarioSignal, Status: diagnosis.StepStatusPass},
		{ID: "e", Scenario: diagnosis.ScenarioInbound, Status: diagnosis.StepStatusFail},
	}
	tests := map[diagnosis.Scenario]string{
		diagnosis.ScenarioStatic:      "warn",
		diagnosis.ScenarioSignal:      "skipped",
		diagnosis.ScenarioInbound:     "fail",
		diagnosis.ScenarioRealCall:    "none",
		diagnosis.ScenarioInviteProbe: "none",
	}
	for sc, expect := range tests {
		if got := scenarioResult(steps, sc); got != expect {
			t.Errorf("%s: expect %s, got %s", sc, expect, got)
		}
	}
}

func Test_skippedBy_texts(t *testing.T) {
	for _, hint := range []string{hintProbeUnavailable, hintProbeBusy, hintProbeInputRefused, hintBudgetExceeded, hintAllowListUnreadable, hintCallNotAnswered, hintMediaStatsUnavailable, hintRunnerStopped, hintDNSFailure, hintCheckUnavailable, "unknown"} {
		res := skippedBy(hint, "detail")
		if res.Status != diagnosis.StepStatusSkipped || res.Summary == "" {
			t.Errorf("%s: wrong skipped result", hint)
		}
		if hint == "unknown" && res.Hint != hintCheckUnavailable {
			t.Errorf("an unknown hint falls back to check_unavailable")
		}
	}
}

// Test_helperSteps_carryNoInput builds a full report from the steps of the rules with the numbers, the headers
// and the addresses the operator and the carrier gave, and checks that none of them is in what goes to the helper
// (the summaries and the allowlisted evidence).
func Test_helperSteps_carryNoInput(t *testing.T) {
	secrets := []string{"+821055550100", "821055550100", "+821055550199", "821055550199", "secret-account-77", "198.51.100.9", "192.0.2.77", "sip.secret-carrier.example", "203.0.113.5"}

	spec := &cmdialspec.DialSpec{
		RequestURI:  "sip:00821055550100@sip.secret-carrier.example;transport=udp",
		Headers:     []cmdialspec.Header{{Name: "X-Account", Value: "secret-account-77"}},
		CodecHeader: &cmdialspec.Header{Name: "VBOUT-CODECS", Value: "pcmu"},
	}

	steps := []diagnosis.Step{}
	add := func(id string, sc diagnosis.Scenario, res stepResult) {
		steps = append(steps, diagnosis.Step{ID: id, Scenario: sc, Status: res.Status, Summary: res.Summary, HintCode: res.Hint, Evidence: res.Evidence})
	}

	add(diagnosis.StepStaticFields, diagnosis.ScenarioStatic, ruleStaticFields("sip.secret-carrier.example:5060", "pcmu"))
	add(diagnosis.StepStaticPreview, diagnosis.ScenarioStatic, ruleStaticPreview(spec, routeOrder{Known: true, Total: 2, Position: 1}))
	dns, opt := ruleSignal(&requesthandler.KamailioOptionsDiagnoseResult{
		Outcome:  "completed",
		DNS:      requesthandler.KamailioDNSResult{ResultCode: "ok", IPs: []string{"198.51.100.9"}},
		Attempts: att("403", "403", "403"),
	}, nil, "203.0.113.5:5060")
	add(diagnosis.StepSignalDNS, diagnosis.ScenarioSignal, dns)
	add(diagnosis.StepSignalOptions, diagnosis.ScenarioSignal, opt)
	add(diagnosis.StepInboundAllowlist, diagnosis.ScenarioInbound, ruleAllowlist(allowlistInput{IPs: []string{"198.51.100.9"}, NotAllowed: []string{"198.51.100.9"}}))
	add(diagnosis.StepInboundNumber, diagnosis.ScenarioInbound, ruleInboundNumber(true))
	add(diagnosis.StepInboundObserve, diagnosis.ScenarioInbound, ruleObserve(observeInput{Arrived: true, CallID: "call-secret-id", FlowStarted: true, SourceIP: "192.0.2.77"}))
	add(diagnosis.StepInviteProbeResult, diagnosis.ScenarioInviteProbe, ruleInviteProbe(&requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 404, FinalReason: "Not Found sip.secret-carrier.example", RemoteIP: "198.51.100.9"}, []string{"X-Extra"}))
	add(diagnosis.StepRealCallConnect, diagnosis.ScenarioRealCall, ruleRealConnect(true, "normal", 800, false))
	add(diagnosis.StepRealCallDTMF, diagnosis.ScenarioRealCall, ruleRealDTMF(true, "7"))
	add(diagnosis.StepRealCallMedia, diagnosis.ScenarioRealCall, ruleRealMedia(true, &cmrtpstat.Stats{Available: true, InboundPackets: 5, OutboundPackets: 5, Codec: "PCMU"}, &tmsipmessage.RTCPStats{MOS: 4}, ""))

	now := time.Now()
	d := &diagnosis.Diagnosis{
		ID:          testProviderID,
		ProviderID:  testProviderID,
		CustomerID:  testCustomerID,
		Status:      diagnosis.StatusCompleted,
		Destination: "+821055550100",
		Source:      "+821055550199",
		Steps:       steps,
		TMCreate:    &now,
	}

	b, err := json.Marshal(d.HelperSteps())
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	for _, s := range secrets {
		if strings.Contains(out, s) {
			t.Errorf("the helper view holds %q: %s", s, out)
		}
	}
	if strings.Contains(out, "call-secret-id") {
		t.Errorf("the helper view holds a call id")
	}

	// the admin report does hold the input
	full, _ := json.Marshal(d)
	for _, s := range []string{"+821055550100", "secret-account-77", "198.51.100.9"} {
		if !strings.Contains(string(full), s) {
			t.Errorf("the admin report must hold %q", s)
		}
	}
}

func Test_summaries_haveNoDigitsOrAddresses(t *testing.T) {
	// every fixed sentence may carry a digit only as part of fixed words: none of them has a number or an address.
	results := []stepResult{
		ruleStaticFields("", ""), ruleStaticFields("a:5060", ""), ruleStaticFields("a_b", ""), ruleStaticFields("a", "x y"),
		ruleStaticPreview(&cmdialspec.DialSpec{SkippedHeaders: []string{"Via"}}, routeOrder{}),
		ruleStaticPreview(&cmdialspec.DialSpec{}, routeOrder{Known: true, Total: 1}),
		ruleOptions(att("no-response"), ""), ruleOptions(att("403"), "203.0.113.5"), ruleOptions(att("503"), ""), ruleOptions(att("200", "no-response"), ""),
		ruleAllowlist(allowlistInput{IPs: []string{"192.0.2.1"}, NotAllowed: []string{"192.0.2.1"}}),
		ruleInviteProbe(&requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 403}, nil),
		ruleInviteProbe(&requesthandler.KamailioInviteProbeResult{Outcome: "answered"}, nil),
		ruleRealConnect(false, "busy", 0, false), ruleRealDTMF(true, ""),
		ruleRealMedia(true, &cmrtpstat.Stats{Available: true, InboundPackets: 5}, nil, ""),
	}
	for _, r := range results {
		for _, c := range r.Summary {
			if c >= '0' && c <= '9' {
				t.Errorf("a summary has a digit: %q", r.Summary)
				break
			}
		}
	}
}

func Test_optionsClass_unknownIsNotAnAnswer(t *testing.T) {
	tests := []struct {
		code   string
		expect string
	}{
		{"200", "ok"},
		{"603", "ok"},
		{"503", "5xx"},
		{"garbage", ""},
		{"12", ""},
		{"check-failed", ""},
	}
	for _, tt := range tests {
		if got := optionsClass(tt.code); got != tt.expect {
			t.Errorf("Wrong match. code: %q, expect: %q, got: %q", tt.code, tt.expect, got)
		}
	}
}

const (
	testProbeID1 = "vprobe-0123456789abcdef0123456789abcdef"
	testProbeID2 = "vprobe-fedcba9876543210fedcba9876543210"
)

func Test_ruleSignal_sipCallIDs(t *testing.T) {
	okDNS := requesthandler.KamailioDNSResult{ResultCode: "ok", IPs: []string{"192.0.2.1"}}

	tests := []struct {
		name     string
		attempts []requesthandler.KamailioOptionsAttempt
		status   diagnosis.StepStatus
		expect   []string // nil: the key is absent
	}{
		{
			"pass keeps the order of the attempts",
			[]requesthandler.KamailioOptionsAttempt{
				{ResultCode: "200", RTTMs: 10, ProbeID: testProbeID1},
				{ResultCode: "200", RTTMs: 11, ProbeID: testProbeID2},
			},
			diagnosis.StepStatusPass,
			[]string{testProbeID1, testProbeID2},
		},
		{
			"fail",
			[]requesthandler.KamailioOptionsAttempt{{ResultCode: "403", ProbeID: testProbeID1}},
			diagnosis.StepStatusFail,
			[]string{testProbeID1},
		},
		{
			"an attempt without an id is left out",
			[]requesthandler.KamailioOptionsAttempt{
				{ResultCode: "200", ProbeID: testProbeID1},
				{ResultCode: "check-failed", Detail: "send_failed"},
			},
			diagnosis.StepStatusPass,
			[]string{testProbeID1},
		},
		{
			"skipped for check-failed attempts still has the ids",
			[]requesthandler.KamailioOptionsAttempt{{ResultCode: "check-failed", Detail: "deadline", ProbeID: testProbeID1}},
			diagnosis.StepStatusSkipped,
			[]string{testProbeID1},
		},
		{
			"no id at all",
			[]requesthandler.KamailioOptionsAttempt{{ResultCode: "200"}},
			diagnosis.StepStatusPass,
			nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, opt := ruleSignal(&requesthandler.KamailioOptionsDiagnoseResult{Outcome: "completed", DNS: okDNS, Attempts: tt.attempts}, nil, "")
			if opt.Status != tt.status {
				t.Fatalf("Wrong status. expect: %s, got: %s", tt.status, opt.Status)
			}

			got, ok := opt.Evidence[diagnosis.EvSIPCallIDs]
			if tt.expect == nil {
				if ok {
					t.Errorf("Wrong match. the key must be absent, got: %v", got)
				}
				return
			}
			if !reflect.DeepEqual(got, tt.expect) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
			// the verdict evidence is still there
			if tt.status == diagnosis.StepStatusPass {
				if _, ok := opt.Evidence[diagnosis.EvAttemptCodes]; !ok {
					t.Errorf("the verdict evidence was lost: %v", opt.Evidence)
				}
			}
		})
	}
}

func Test_ruleInviteProbe_sipCallIDs(t *testing.T) {
	tests := []struct {
		name   string
		res    requesthandler.KamailioInviteProbeResult
		status diagnosis.StepStatus
	}{
		{"ringing", requesthandler.KamailioInviteProbeResult{Outcome: "ringing", FinalCode: 487, ProbeID: testProbeID1}, diagnosis.StepStatusPass},
		{"rejected 403", requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 403, ProbeID: testProbeID1}, diagnosis.StepStatusFail},
		{"check-failed after the start", requesthandler.KamailioInviteProbeResult{Outcome: "check-failed", Detail: "deadline", ProbeID: testProbeID1}, diagnosis.StepStatusSkipped},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ruleInviteProbe(&tt.res, nil)
			if res.Status != tt.status {
				t.Fatalf("Wrong status. expect: %s, got: %s", tt.status, res.Status)
			}
			if got := res.Evidence[diagnosis.EvSIPCallIDs]; !reflect.DeepEqual(got, []string{testProbeID1}) {
				t.Errorf("Wrong match. got: %v", got)
			}
			if res.Evidence[diagnosis.EvOutcome] != tt.res.Outcome {
				t.Errorf("the outcome evidence was lost: %v", res.Evidence)
			}
		})
	}

	res := ruleInviteProbe(&requesthandler.KamailioInviteProbeResult{Outcome: "dns-failure"}, nil)
	if _, ok := res.Evidence[diagnosis.EvSIPCallIDs]; ok {
		t.Errorf("a probe without an id must not have the key")
	}
}
