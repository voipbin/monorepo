package diagnosishandler

import (
	"math"
	"strings"
	"testing"
	"time"

	cmdialroutestat "monorepo/bin-call-manager/models/dialroutestat"
	cmrtpstat "monorepo/bin-call-manager/models/rtpstat"
	"monorepo/bin-common-handler/pkg/requesthandler"
	tmsipmessage "monorepo/bin-timeline-manager/models/sipmessage"

	"monorepo/bin-route-manager/models/diagnosis"
	"monorepo/bin-route-manager/models/provider"
)

func Test_ruleStaticTech(t *testing.T) {
	tests := []struct {
		name string
		p    provider.Provider

		status   diagnosis.StepStatus
		hint     string
		prefix   bool
		postfix  bool
		controls int
	}{
		{"no tech value", provider.Provider{}, diagnosis.StepStatusPass, "", false, false, 0},
		{"plain digits and a plus", provider.Provider{TechPrefix: "9011", TechPostfix: "#"}, diagnosis.StepStatusPass, "", false, false, 0},
		{"letters are inside the set", provider.Provider{TechPrefix: "tg.A-1_~%2B*"}, diagnosis.StepStatusPass, "", false, false, 0},
		{"a space in the prefix", provider.Provider{TechPrefix: "90 11"}, diagnosis.StepStatusWarn, hintTechDialChars, true, false, 0},
		{"a semicolon in the postfix", provider.Provider{TechPostfix: ";tgrp=a"}, diagnosis.StepStatusWarn, hintTechDialChars, false, true, 0},
		{"an at sign in the prefix", provider.Provider{TechPrefix: "a@b"}, diagnosis.StepStatusWarn, hintTechDialChars, true, false, 0},
		{"a header value with a tab is fine", provider.Provider{TechHeaders: map[string]string{"X-A": "a\tb"}}, diagnosis.StepStatusPass, "", false, false, 0},
		{"a header value with CR", provider.Provider{TechHeaders: map[string]string{"X-A": "a\rb"}}, diagnosis.StepStatusFail, hintTechHeaderControl, false, false, 1},
		{"a header value with LF", provider.Provider{TechHeaders: map[string]string{"X-A": "a\nb", "X-B": "ok"}}, diagnosis.StepStatusFail, hintTechHeaderControl, false, false, 1},
		{"a header value with DEL", provider.Provider{TechHeaders: map[string]string{"X-A": "a\x7fb"}}, diagnosis.StepStatusFail, hintTechHeaderControl, false, false, 1},
		{"a header name with LF", provider.Provider{TechHeaders: map[string]string{"X-A\nB": "v"}}, diagnosis.StepStatusFail, hintTechHeaderControl, false, false, 1},
		{"the fail wins over the warn", provider.Provider{TechPrefix: "a b", TechHeaders: map[string]string{"X-A": "\r"}}, diagnosis.StepStatusFail, hintTechHeaderControl, true, false, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ruleStaticTech(&tt.p)
			if res.Status != tt.status || res.Hint != tt.hint {
				t.Errorf("Wrong match. expect: %s %q, got: %s %q", tt.status, tt.hint, res.Status, res.Hint)
			}
			if res.Evidence[diagnosis.EvTechPrefixBadChars] != tt.prefix || res.Evidence[diagnosis.EvTechPostfixBadChars] != tt.postfix || res.Evidence[diagnosis.EvTechHeaderControlCnt] != tt.controls {
				t.Errorf("Wrong evidence: %v", res.Evidence)
			}
			if res.Evidence[diagnosis.EvTechHeaderCount] != len(tt.p.TechHeaders) {
				t.Errorf("Wrong header count: %v", res.Evidence)
			}
			// no tech value ever goes to the evidence
			for _, v := range res.Evidence {
				if s, ok := v.(string); ok && s != "" {
					t.Errorf("a string is in the evidence: %q", s)
				}
			}
		})
	}
}

func Test_ruleStaticHealth(t *testing.T) {
	now := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	future := now.Add(time.Hour)

	tests := []struct {
		name string
		p    provider.Provider

		staleAfter time.Duration
		status     diagnosis.StepStatus
		hint       string
		stale      any // nil: the key is absent
		code       any
	}{
		{"healthy and fresh", provider.Provider{HealthStatus: "healthy", ResultCode: "200", HealthCheckedAt: ago(time.Minute)}, 10 * time.Minute, diagnosis.StepStatusPass, "", false, "200"},
		{"healthy at the stale limit is fresh", provider.Provider{HealthStatus: "healthy", ResultCode: "200", HealthCheckedAt: ago(10 * time.Minute)}, 10 * time.Minute, diagnosis.StepStatusPass, "", false, "200"},
		{"healthy over the stale limit", provider.Provider{HealthStatus: "healthy", ResultCode: "200", HealthCheckedAt: ago(10*time.Minute + time.Second)}, 10 * time.Minute, diagnosis.StepStatusWarn, hintHealthCheckStale, true, "200"},
		{"healthy without a time", provider.Provider{HealthStatus: "healthy", ResultCode: "200"}, 10 * time.Minute, diagnosis.StepStatusWarn, hintHealthCheckStale, true, "200"},
		{"healthy with a time in the future is fresh", provider.Provider{HealthStatus: "healthy", ResultCode: "200", HealthCheckedAt: &future}, 10 * time.Minute, diagnosis.StepStatusPass, "", false, "200"},
		{"unhealthy and fresh", provider.Provider{HealthStatus: "unhealthy", ResultCode: "no-response", HealthCheckedAt: ago(time.Minute)}, 10 * time.Minute, diagnosis.StepStatusWarn, hintProviderUnhealthy, false, "no-response"},
		{"unhealthy and stale keeps unhealthy", provider.Provider{HealthStatus: "unhealthy", ResultCode: "503", HealthCheckedAt: ago(time.Hour)}, 10 * time.Minute, diagnosis.StepStatusWarn, hintProviderUnhealthy, true, "503"},
		{"unknown", provider.Provider{HealthStatus: "unknown", ResultCode: "check-failed", HealthCheckedAt: ago(time.Hour)}, 10 * time.Minute, diagnosis.StepStatusSkipped, hintHealthUnknown, nil, "check-failed"},
		{"empty status is unknown", provider.Provider{}, 10 * time.Minute, diagnosis.StepStatusSkipped, hintHealthUnknown, nil, nil},
		{"a status that is not known is unknown", provider.Provider{HealthStatus: "weird"}, 10 * time.Minute, diagnosis.StepStatusSkipped, hintHealthUnknown, nil, nil},
		{"a stored code that is not a code is shown as other", provider.Provider{HealthStatus: "healthy", ResultCode: "+155****0100", HealthCheckedAt: ago(time.Minute)}, 10 * time.Minute, diagnosis.StepStatusPass, "", false, "other"},
		{"a number as the code is shown as other", provider.Provider{HealthStatus: "healthy", ResultCode: "15550100", HealthCheckedAt: ago(time.Minute)}, 10 * time.Minute, diagnosis.StepStatusPass, "", false, "other"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ruleStaticHealth(&tt.p, now, tt.staleAfter)
			if res.Status != tt.status || res.Hint != tt.hint {
				t.Errorf("Wrong match. expect: %s %q, got: %s %q", tt.status, tt.hint, res.Status, res.Hint)
			}
			if got := res.Evidence[diagnosis.EvHealthStale]; got != tt.stale {
				t.Errorf("Wrong stale. expect: %v, got: %v", tt.stale, got)
			}
			if got := res.Evidence[diagnosis.EvHealthResultCode]; got != tt.code {
				t.Errorf("Wrong code. expect: %v, got: %v", tt.code, got)
			}
		})
	}

	t.Run("the age and the time are in the evidence", func(t *testing.T) {
		res := ruleStaticHealth(&provider.Provider{HealthStatus: "healthy", HealthCheckedAt: ago(90 * time.Second)}, now, time.Hour)
		if res.Evidence[diagnosis.EvHealthAgeSec] != 90 || res.Evidence[diagnosis.EvHealthCheckedAt] != "2026-12-08T02:58:30Z" {
			t.Errorf("Wrong evidence: %v", res.Evidence)
		}
	})
}

func Test_healthStaleAfter(t *testing.T) {
	tests := []struct {
		interval time.Duration
		expect   time.Duration
	}{
		{0, healthStaleMin},
		{30 * time.Second, healthStaleMin}, // 20 x 30 s = 10 min, equal to the minimum
		{time.Minute, 20 * time.Minute},    // a longer interval makes the limit longer
		{5 * time.Second, healthStaleMin},  // a short interval does not make it shorter
	}
	for _, tt := range tests {
		h := &diagnosisHandler{healthInterval: tt.interval}
		if got := h.healthStaleAfter(); got != tt.expect {
			t.Errorf("Wrong match. interval: %s, expect: %s, got: %s", tt.interval, tt.expect, got)
		}
	}
}

func attemptsOf(codes []string, rtts []int) []requesthandler.KamailioOptionsAttempt {
	res := make([]requesthandler.KamailioOptionsAttempt, 0, len(codes))
	for i, c := range codes {
		res = append(res, requesthandler.KamailioOptionsAttempt{ResultCode: c, RTTMs: rtts[i]})
	}
	return res
}

func Test_ruleOptions_highLatency(t *testing.T) {
	tests := []struct {
		name  string
		codes []string
		rtts  []int

		status diagnosis.StepStatus
		hint   string
	}{
		{"fast", []string{"200", "200", "200"}, []int{20, 30, 25}, diagnosis.StepStatusPass, ""},
		{"at the limit", []string{"200", "200", "200"}, []int{20, rttWarnMs, 25}, diagnosis.StepStatusPass, ""},
		{"one over the limit", []string{"200", "200", "200"}, []int{20, rttWarnMs + 1, 25}, diagnosis.StepStatusWarn, hintHighLatency},
		{"other SIP answers are ok too", []string{"200", "404", "200"}, []int{900, 10, 10}, diagnosis.StepStatusWarn, hintHighLatency},
		{"a refusal stays a fail whatever the delay", []string{"403", "403", "403"}, []int{900, 900, 900}, diagnosis.StepStatusFail, hintCarrierRejectsOurIP},
		{"no answer stays a fail", []string{"no-response", "no-response", "no-response"}, []int{0, 0, 0}, diagnosis.StepStatusFail, hintNetworkOrFirewall},
		{"a mixed result stays intermittent", []string{"200", "no-response", "200"}, []int{900, 0, 900}, diagnosis.StepStatusWarn, hintIntermittent},
		{"a server error stays a fail", []string{"503", "503", "503"}, []int{900, 900, 900}, diagnosis.StepStatusFail, hintCarrierFailure},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ruleOptions(attemptsOf(tt.codes, tt.rtts), "")
			if res.Status != tt.status || res.Hint != tt.hint {
				t.Errorf("Wrong match. expect: %s %q, got: %s %q", tt.status, tt.hint, res.Status, res.Hint)
			}
			_, has := res.Evidence[diagnosis.EvRTTMsThreshold]
			if has != (tt.hint == hintHighLatency) {
				t.Errorf("The threshold is in the evidence only for the new hint: %v", res.Evidence)
			}
		})
	}
}

func Test_ruleAllowlistIPv6Only(t *testing.T) {
	res := ruleAllowlistIPv6Only([]string{"2001:db8::2", "2001:db8::1", "2001:db8::3", "2001:db8::4", "2001:db8::5"})

	if res.Status != diagnosis.StepStatusWarn || res.Hint != hintIPv6Only {
		t.Fatalf("Wrong match. got: %s %q", res.Status, res.Hint)
	}
	if res.Evidence[diagnosis.EvIPCount] != 0 || res.Evidence[diagnosis.EvIPv6Count] != 5 {
		t.Errorf("Wrong counts: %v", res.Evidence)
	}
	ips, _ := res.Evidence[diagnosis.EvIPs].([]string)
	if len(ips) != maxIPsChecked || ips[0] != "2001:db8::1" {
		t.Errorf("Wrong addresses: %v", ips)
	}
}

func Test_ruleHistory(t *testing.T) {
	stats := func(total, answered, failed int) *cmdialroutestat.Stats {
		return &cmdialroutestat.Stats{Total: total, Answered: answered, HangupReasons: map[string]int{"failed": failed, "normal": total - failed}}
	}

	tests := []struct {
		name  string
		st    *cmdialroutestat.Stats
		route int

		status diagnosis.StepStatus
		hint   string
		failed any
	}{
		{"nil", nil, 2, diagnosis.StepStatusSkipped, hintCheckUnavailable, nil},
		{"no call", &cmdialroutestat.Stats{HangupReasons: map[string]int{}}, 0, diagnosis.StepStatusSkipped, hintHistoryNotEnough, 0},
		{"one call under the minimum", stats(historyMinCalls-1, 10, historyMinCalls-1), 1, diagnosis.StepStatusSkipped, hintHistoryNotEnough, historyMinCalls - 1},
		{"the minimum with no failure", stats(historyMinCalls, 15, 0), 1, diagnosis.StepStatusPass, "", 0},
		{"just under the failure limit", stats(100, 50, 19), 1, diagnosis.StepStatusPass, "", 19},
		{"at the failure limit", stats(100, 50, 20), 1, diagnosis.StepStatusWarn, hintHistoryHighFailure, 20},
		{"over the failure limit", stats(25, 5, 20), 1, diagnosis.StepStatusWarn, hintHistoryHighFailure, 20},
		{"a share that rounds up to the limit is under it", stats(10000, 5000, 1999), 1, diagnosis.StepStatusPass, "", 1999},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ruleHistory(tt.st, tt.route)
			if res.Status != tt.status || res.Hint != tt.hint {
				t.Errorf("Wrong match. expect: %s %q, got: %s %q", tt.status, tt.hint, res.Status, res.Hint)
			}
			if got := res.Evidence[diagnosis.EvCallsFailed]; tt.st != nil && got != tt.failed {
				t.Errorf("Wrong failed count. expect: %v, got: %v", tt.failed, got)
			}
		})
	}

	t.Run("the numbers", func(t *testing.T) {
		res := ruleHistory(stats(30, 21, 3), 4)
		if res.Evidence[diagnosis.EvCallsFailedPct] != 10.0 || res.Evidence[diagnosis.EvCallsAnsweredPct] != 70.0 ||
			res.Evidence[diagnosis.EvHistoryRoutes] != 4 || res.Evidence[diagnosis.EvHistoryWindowHours] != 24 {
			t.Errorf("Wrong evidence: %v", res.Evidence)
		}
		if _, ok := res.Evidence[diagnosis.EvHangupReasons]; !ok {
			t.Errorf("the distribution is missing: %v", res.Evidence)
		}
	})
}

func Test_normalizeCodec(t *testing.T) {
	tests := map[string]string{
		"PCMU": "PCMU", "pcmu": "PCMU", " pcma ": "PCMA", "PCMU/8000": "PCMU", "ulaw": "PCMU", "ALAW": "PCMA",
		"G.729": "G729", "g729": "G729", "": "", "opus/48000/2": "OPUS",
	}
	for in, expect := range tests {
		if got := normalizeCodec(in); got != expect {
			t.Errorf("Wrong match. in: %q, expect: %q, got: %q", in, expect, got)
		}
	}

	if got := providerCodecNames("pcmu, PCMA,,ulaw,g.729"); strings.Join(got, ",") != "PCMU,PCMA,G729" {
		t.Errorf("Wrong list: %v", got)
	}
	if got := providerCodecNames(""); len(got) != 0 || got == nil {
		t.Errorf("Wrong empty list: %v", got)
	}
}

func Test_ruleRealMedia_quality(t *testing.T) {
	flow := &cmrtpstat.Stats{Available: true, InboundPackets: 1000, OutboundPackets: 1000, Codec: "PCMU"}
	good := func() *tmsipmessage.RTCPStats {
		return &tmsipmessage.RTCPStats{MOS: 4.2, Jitter: 5, PacketLossPct: 0.1, RTPPackets: 1500}
	}

	tests := []struct {
		name   string
		rtcp   func() *tmsipmessage.RTCPStats
		codecs string

		status  diagnosis.StepStatus
		hint    string
		flags   map[string]any // evidence keys that must have these values
		skipped string         // expected quality_skipped, "" for absent
	}{
		{"all good", good, "PCMU", diagnosis.StepStatusPass, "", map[string]any{"mos_low": false, "loss_high": false, "jitter_high": false, "codec_not_offered": false}, ""},
		{"mos at the limit is fine", func() *tmsipmessage.RTCPStats { r := good(); r.MOS = mosWarn; return r }, "PCMU", diagnosis.StepStatusPass, "", map[string]any{"mos_low": false}, ""},
		{"mos under the limit", func() *tmsipmessage.RTCPStats { r := good(); r.MOS = 3.59; return r }, "PCMU", diagnosis.StepStatusWarn, hintMediaQualityPoor, map[string]any{"mos_low": true, "loss_high": false}, ""},
		{"loss at the limit is fine", func() *tmsipmessage.RTCPStats { r := good(); r.PacketLossPct = lossWarnPct; return r }, "PCMU", diagnosis.StepStatusPass, "", map[string]any{"loss_high": false}, ""},
		{"loss over the limit", func() *tmsipmessage.RTCPStats { r := good(); r.PacketLossPct = 1.01; return r }, "PCMU", diagnosis.StepStatusWarn, hintMediaQualityPoor, map[string]any{"loss_high": true}, ""},
		{"jitter at the limit is fine", func() *tmsipmessage.RTCPStats { r := good(); r.Jitter = jitterWarn; return r }, "PCMU", diagnosis.StepStatusPass, "", map[string]any{"jitter_high": false}, ""},
		{"jitter over the limit", func() *tmsipmessage.RTCPStats { r := good(); r.Jitter = jitterWarn + 1; return r }, "PCMU", diagnosis.StepStatusWarn, hintMediaQualityPoor, map[string]any{"jitter_high": true}, ""},
		{"no rtcp is left out", func() *tmsipmessage.RTCPStats { return nil }, "PCMU", diagnosis.StepStatusPass, "", nil, "no_rtcp"},
		{"a short sample is left out", func() *tmsipmessage.RTCPStats {
			r := good()
			r.RTPPackets = mediaMinPackets - 1
			r.MOS = 1.2
			return r
		}, "PCMU", diagnosis.StepStatusPass, "", nil, "short_sample"},
		{"no mos: loss and jitter are still judged", func() *tmsipmessage.RTCPStats { r := good(); r.MOS = 0; r.PacketLossPct = 5; return r }, "PCMU", diagnosis.StepStatusWarn, hintMediaQualityPoor, map[string]any{"loss_high": true}, "no_mos"},
		{"mos out of range", func() *tmsipmessage.RTCPStats { r := good(); r.MOS = 45; return r }, "PCMU", diagnosis.StepStatusPass, "", map[string]any{"loss_high": false}, "out_of_range"},
		{"NaN loss is out of range and never a warning", func() *tmsipmessage.RTCPStats { r := good(); r.PacketLossPct = math.NaN(); return r }, "PCMU", diagnosis.StepStatusPass, "", map[string]any{"mos_low": false}, "out_of_range"},
		{"Inf mos is out of range and never a warning", func() *tmsipmessage.RTCPStats { r := good(); r.MOS = math.Inf(1); return r }, "PCMU", diagnosis.StepStatusPass, "", map[string]any{"loss_high": false}, "out_of_range"},
		{"negative jitter is out of range", func() *tmsipmessage.RTCPStats { r := good(); r.Jitter = -3; return r }, "PCMU", diagnosis.StepStatusPass, "", nil, "out_of_range"},
		{"codec not in the list", good, "PCMA,G729", diagnosis.StepStatusWarn, hintCodecNotOffered, map[string]any{"codec_not_offered": true}, ""},
		{"quality wins over the codec, both are shown", func() *tmsipmessage.RTCPStats { r := good(); r.MOS = 2; return r }, "PCMA", diagnosis.StepStatusWarn, hintMediaQualityPoor, map[string]any{"mos_low": true, "codec_not_offered": true}, ""},
		{"codec alias and rate match", good, "ulaw, alaw", diagnosis.StepStatusPass, "", map[string]any{"codec_not_offered": false}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ruleRealMedia(true, flow, tt.rtcp(), tt.codecs)
			if res.Status != tt.status || res.Hint != tt.hint {
				t.Fatalf("Wrong match. expect: %s %q, got: %s %q (%v)", tt.status, tt.hint, res.Status, res.Hint, res.Evidence)
			}
			for k, v := range tt.flags {
				if res.Evidence[k] != v {
					t.Errorf("Wrong evidence %s. expect: %v, got: %v (%v)", k, v, res.Evidence[k], res.Evidence)
				}
			}
			got, _ := res.Evidence[diagnosis.EvQualitySkipped].(string)
			if got != tt.skipped {
				t.Errorf("Wrong quality_skipped. expect: %q, got: %q", tt.skipped, got)
			}
			if !strings.Contains(res.Summary, "Audio packets flow in both directions") {
				t.Errorf("Wrong summary: %s", res.Summary)
			}
			for _, v := range res.Evidence {
				if f, ok := v.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
					t.Errorf("a non finite number is in the evidence: %v", res.Evidence)
				}
			}
		})
	}
}

func Test_ruleRealMedia_codecSkipped(t *testing.T) {
	good := &tmsipmessage.RTCPStats{MOS: 4.2, PacketLossPct: 0.1, RTPPackets: 1500}

	t.Run("no codec list", func(t *testing.T) {
		res := ruleRealMedia(true, &cmrtpstat.Stats{Available: true, InboundPackets: 5, OutboundPackets: 5, Codec: "PCMU"}, good, "")
		if res.Status != diagnosis.StepStatusPass || res.Evidence[diagnosis.EvCodecSkipped] != "no_codec_list" {
			t.Errorf("Wrong match: %s %v", res.Status, res.Evidence)
		}
	})

	t.Run("no negotiated codec", func(t *testing.T) {
		res := ruleRealMedia(true, &cmrtpstat.Stats{Available: true, InboundPackets: 5, OutboundPackets: 5}, good, "PCMU")
		if res.Status != diagnosis.StepStatusPass || res.Evidence[diagnosis.EvCodecSkipped] != "no_negotiated_codec" {
			t.Errorf("Wrong match: %s %v", res.Status, res.Evidence)
		}
	})

	t.Run("the provider codec names are in the evidence in normalized form", func(t *testing.T) {
		res := ruleRealMedia(true, &cmrtpstat.Stats{Available: true, InboundPackets: 5, OutboundPackets: 5, Codec: "PCMU"}, good, "pcmu,ulaw,alaw")
		names, _ := res.Evidence[diagnosis.EvProviderCodecs].([]string)
		if strings.Join(names, ",") != "PCMU,PCMA" {
			t.Errorf("Wrong names: %v", names)
		}
	})

	t.Run("no audio is still a fail and adds no verdict", func(t *testing.T) {
		res := ruleRealMedia(true, &cmrtpstat.Stats{Available: true, InboundPackets: 0, OutboundPackets: 5, Codec: "PCMA"}, good, "PCMU")
		if res.Status != diagnosis.StepStatusFail || res.Hint != hintNoInboundRTP {
			t.Errorf("Wrong match: %s %q", res.Status, res.Hint)
		}
		if _, ok := res.Evidence[diagnosis.EvCodecNotOffered]; ok {
			t.Errorf("no codec verdict expected: %v", res.Evidence)
		}
	})
}

func Test_judgeQuality_sampleBoundary(t *testing.T) {
	bad := func(packets int) *tmsipmessage.RTCPStats {
		return &tmsipmessage.RTCPStats{MOS: 2, PacketLossPct: 10, Jitter: 100, RTPPackets: packets}
	}

	if q := judgeQuality(bad(mediaMinPackets - 1)); q.skipped != "short_sample" || q.mosLow || q.lossHigh || q.jitterHigh {
		t.Errorf("Wrong match. 249 packets must not be judged: %+v", q)
	}
	if q := judgeQuality(bad(mediaMinPackets)); q.skipped != "" || !q.mosLow || !q.lossHigh || !q.jitterHigh {
		t.Errorf("Wrong match. 250 packets must be judged: %+v", q)
	}
}

func Test_judgeQuality_rangeBoundaries(t *testing.T) {
	base := func() tmsipmessage.RTCPStats {
		return tmsipmessage.RTCPStats{MOS: 4.2, Jitter: 5, PacketLossPct: 0.1, RTPPackets: 1500}
	}

	tests := []struct {
		name   string
		mutate func(r *tmsipmessage.RTCPStats)

		skipped string
	}{
		{"mos 1 is in range", func(r *tmsipmessage.RTCPStats) { r.MOS = 1 }, ""},
		{"mos 5 is in range", func(r *tmsipmessage.RTCPStats) { r.MOS = 5 }, ""},
		{"mos under 1 is out of range", func(r *tmsipmessage.RTCPStats) { r.MOS = 0.99 }, "out_of_range"},
		{"mos 0.4 is out of range, not missing", func(r *tmsipmessage.RTCPStats) { r.MOS = 0.4 }, "out_of_range"},
		{"mos over 5 is out of range", func(r *tmsipmessage.RTCPStats) { r.MOS = 5.01 }, "out_of_range"},
		{"mos 0 is missing", func(r *tmsipmessage.RTCPStats) { r.MOS = 0 }, "no_mos"},
		{"loss 0 is in range", func(r *tmsipmessage.RTCPStats) { r.PacketLossPct = 0 }, ""},
		{"loss 100 is in range", func(r *tmsipmessage.RTCPStats) { r.PacketLossPct = 100 }, ""},
		{"loss under 0 is out of range", func(r *tmsipmessage.RTCPStats) { r.PacketLossPct = -0.01 }, "out_of_range"},
		{"loss over 100 is out of range", func(r *tmsipmessage.RTCPStats) { r.PacketLossPct = 100.01 }, "out_of_range"},
		{"jitter 0 is in range", func(r *tmsipmessage.RTCPStats) { r.Jitter = 0 }, ""},
		{"jitter 10000 is in range", func(r *tmsipmessage.RTCPStats) { r.Jitter = 10000 }, ""},
		{"jitter over 10000 is out of range", func(r *tmsipmessage.RTCPStats) { r.Jitter = 10001 }, "out_of_range"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := base()
			tt.mutate(&r)
			q := judgeQuality(&r)
			if q.skipped != tt.skipped {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.skipped, q.skipped)
			}
			// the value that is in range is judged: it is not left out because of its place on the border
			if tt.skipped == "" && (!q.mosJudged || !q.lossJudged || !q.jitterJudged) {
				t.Errorf("Wrong match. a value in range was not judged: %+v", q)
			}
		})
	}
}

func Test_ruleHistory_numbers(t *testing.T) {
	res := ruleHistory(&cmdialroutestat.Stats{Total: 30, Answered: 20, HangupReasons: map[string]int{"failed": 1, "normal": 29}}, 1)
	if res.Evidence[diagnosis.EvCallsFailedPct] != 3.3 || res.Evidence[diagnosis.EvCallsAnsweredPct] != 66.7 {
		t.Errorf("Wrong match. the share has one decimal: %v", res.Evidence)
	}

	empty := ruleHistory(&cmdialroutestat.Stats{HangupReasons: map[string]int{}}, 1)
	for _, k := range []string{diagnosis.EvCallsFailedPct, diagnosis.EvCallsAnsweredPct, diagnosis.EvHangupReasons} {
		if _, ok := empty.Evidence[k]; ok {
			t.Errorf("Wrong match. %s is in the evidence of an empty window: %v", k, empty.Evidence)
		}
	}
}

func Test_healthConstantsAndCodes(t *testing.T) {
	if healthStaleMin != 10*time.Minute || healthStaleCycles != 20 {
		t.Errorf("Wrong match. the stale limits changed: %s, %d", healthStaleMin, healthStaleCycles)
	}
	for in, expect := range map[string]string{"20": "other", "2000": "other", "200": "200", "509": "509", "599": "599", "no-response": "no-response", "": ""} {
		if got := healthResultCodeShown(in); got != expect {
			t.Errorf("Wrong match. in: %q, expect: %q, got: %q", in, expect, got)
		}
	}

	now := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)
	res := ruleStaticHealth(&provider.Provider{HealthStatus: "healthy", HealthCheckedAt: &future}, now, time.Minute)
	if res.Evidence[diagnosis.EvHealthAgeSec] != 0 {
		t.Errorf("Wrong match. a time in the future is age 0: %v", res.Evidence)
	}
}
