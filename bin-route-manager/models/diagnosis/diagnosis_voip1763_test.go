package diagnosis

import (
	"encoding/json"
	"strings"
	"testing"
)

// The steps added by VOIP-1763: the helper gets the counts, flags and fixed words, and none of the admin only keys.
func Test_HelperSteps_voip1763(t *testing.T) {
	d := &Diagnosis{Steps: []Step{
		{ID: StepStaticHealth, Status: StepStatusWarn, HintCode: "provider_unhealthy", Evidence: map[string]any{
			EvHealthStatus: "unhealthy", EvHealthResultCode: "503", EvHealthAgeSec: 60, EvHealthStale: false,
			EvHealthCheckedAt: "2026-12-08T02:58:30Z",
		}},
		{ID: StepHistoryCalls, Status: StepStatusWarn, HintCode: "history_high_failure", Evidence: map[string]any{
			EvHistoryWindowHours: 24, EvHistoryRoutes: 2, EvCallsTotal: 30, EvCallsAnswered: 21, EvCallsFailed: 9,
			EvCallsFailedPct: 30.0, EvCallsAnsweredPct: 70.0, EvHangupReasons: map[string]int{"failed": 9, "normal": 21},
		}},
		{ID: StepStaticTech, Status: StepStatusWarn, HintCode: "tech_dial_chars", Evidence: map[string]any{
			EvTechPrefixBadChars: true, EvTechPostfixBadChars: false, EvTechHeaderCount: 2, EvTechHeaderControlCnt: 0,
			"tech_prefix": "90 11", // never produced, and not in the allowlist either
		}},
		{ID: StepRealCallMedia, Status: StepStatusWarn, HintCode: "codec_not_offered", Evidence: map[string]any{
			EvMOSLow: false, EvLossHigh: true, EvJitterHigh: false, EvCodecNotOffered: true, EvProviderCodecs: []string{"PCMU", "G729"},
			EvQualitySkipped: "short_sample", EvCodecSkipped: "no_codec_list",
		}},
		{ID: StepInboundAllowlist, Status: StepStatusWarn, HintCode: "ipv6_only", Evidence: map[string]any{
			EvIPCount: 0, EvIPv6Count: 2, EvIPs: []string{"2001:db8::1"},
		}},
		{ID: StepSignalOptions, Status: StepStatusWarn, HintCode: "high_latency", Evidence: map[string]any{
			EvRTTMsMax: 900, EvRTTMsThreshold: 400,
		}},
	}}

	got := d.HelperSteps()
	b, _ := json.Marshal(got)
	for _, leak := range []string{"2026-12-08T02:58:30Z", "hangup_reasons", "health_checked_at", "2001:db8", "90 11", `"ips"`} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Wrong match. helper steps hold %q: %s", leak, b)
		}
	}

	if got[0].Evidence[EvHealthStatus] != "unhealthy" || got[0].Evidence[EvHealthResultCode] != "503" {
		t.Errorf("Wrong match. health: %+v", got[0].Evidence)
	}
	if got[1].Evidence[EvCallsFailed] != 9 || got[1].Evidence[EvCallsFailedPct] != 30.0 {
		t.Errorf("Wrong match. history: %+v", got[1].Evidence)
	}
	if got[2].Evidence[EvTechPrefixBadChars] != true {
		t.Errorf("Wrong match. tech: %+v", got[2].Evidence)
	}
	if got[3].Evidence[EvLossHigh] != true || got[3].Evidence[EvQualitySkipped] != "short_sample" {
		t.Errorf("Wrong match. media: %+v", got[3].Evidence)
	}
	if got[4].Evidence[EvIPv6Count] != 2 {
		t.Errorf("Wrong match. allowlist: %+v", got[4].Evidence)
	}
	if got[5].Evidence[EvRTTMsThreshold] != 400 {
		t.Errorf("Wrong match. options: %+v", got[5].Evidence)
	}
}

func Test_Scenario_history(t *testing.T) {
	if !ScenarioHistory.IsValid() {
		t.Errorf("history must be a valid scenario")
	}
	for _, s := range DefaultScenarios {
		if s == ScenarioHistory {
			t.Errorf("history must not be a default scenario")
		}
	}
}
