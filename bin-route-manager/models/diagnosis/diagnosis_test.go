package diagnosis

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
)

func Test_Scenario_IsValid(t *testing.T) {
	for _, s := range []Scenario{ScenarioStatic, ScenarioSignal, ScenarioInbound, ScenarioInviteProbe, ScenarioRealCall} {
		if !s.IsValid() {
			t.Errorf("%s must be valid", s)
		}
	}
	for _, s := range []Scenario{"", "bogus", "STATIC"} {
		if s.IsValid() {
			t.Errorf("%q must not be valid", s)
		}
	}
}

func Test_ConvertWebhookMessage_noCustomerID(t *testing.T) {
	d := &Diagnosis{ID: uuid.Must(uuid.NewV4()), ProviderID: uuid.Must(uuid.NewV4()), CustomerID: uuid.Must(uuid.NewV4()), Status: StatusCompleted, Destination: "+821055550100"}

	b, err := json.Marshal(d.ConvertWebhookMessage())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), d.CustomerID.String()) || strings.Contains(string(b), "customer_id") {
		t.Errorf("the customer id must not be exposed: %s", b)
	}
	if !strings.Contains(string(b), d.ID.String()) {
		t.Errorf("the id must be exposed")
	}
}

func Test_Truncate(t *testing.T) {
	if got := Truncate("short"); got != "short" {
		t.Errorf("wrong: %q", got)
	}
	if got := Truncate(strings.Repeat("é", 250)); len([]rune(got)) != maxEvidenceStringChars {
		t.Errorf("wrong length: %d", len([]rune(got)))
	}
}

func Test_HelperSteps_allowlist(t *testing.T) {
	d := &Diagnosis{Steps: []Step{{
		ID:       StepSignalOptions,
		Scenario: ScenarioSignal,
		Status:   StepStatusFail,
		Summary:  "s",
		HintCode: "h",
		Evidence: map[string]any{
			EvAttemptCodes:     []string{"403"},
			EvRTTMsMax:         10,
			EvSignalingAddress: "203.0.113.5:5060", // admin only
			EvIPs:              []string{"192.0.2.1"},
		},
	}, {
		ID:       "unknown.step",
		Evidence: map[string]any{EvRequestURI: "sip:x@y"},
	}}}

	got := d.HelperSteps()
	if len(got) != 2 {
		t.Fatalf("wrong count")
	}
	if _, ok := got[0].Evidence[EvSignalingAddress]; ok {
		t.Errorf("admin only key leaked")
	}
	if _, ok := got[0].Evidence[EvIPs]; ok {
		t.Errorf("admin only key leaked")
	}
	if got[0].Evidence[EvRTTMsMax] != 10 || got[0].HintCode != "h" {
		t.Errorf("allowed values must stay")
	}
	if len(got[1].Evidence) != 0 {
		t.Errorf("a step without an allowlist has no evidence")
	}
}

func Test_HelperSteps_onlySafeValues(t *testing.T) {
	d := &Diagnosis{Steps: []Step{
		{
			ID: StepInviteProbeResult, Status: StepStatusFail, HintCode: "auth_or_ip",
			Evidence: map[string]any{
				EvOutcome:         "rejected",
				EvFinalCode:       403,
				EvProvisional:     []int{100, 180},
				EvCheckDetail:     "Forbidden by carrier: call +15550100 from 203.0.113.9",
				EvRequestURI:      "sip:+15550100@sip.example.com",
				EvHeadersOmitted:  []string{"X-Account", "a header with spaces"},
				EvFirstResponseMs: float64(120),
				EvHangupReason:    "15550100",
			},
		},
		{ID: StepSignalOptions, Status: StepStatusFail, HintCode: "text with spaces", Evidence: map[string]any{EvAttemptCodes: []any{"200", "no-response", "free text 1"}}},
		{ID: "unknown.step", Status: StepStatusPass, Evidence: map[string]any{EvOutcome: "x"}},
	}}

	got := d.HelperSteps()
	b, _ := json.Marshal(got)
	for _, leak := range []string{"+15550100", "203.0.113.9", "Forbidden", "sip:+", "15550100", "spaces", "free text"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Wrong match. helper steps hold %q: %s", leak, b)
		}
	}

	if got[0].Evidence[EvOutcome] != "rejected" || got[0].Evidence[EvFinalCode] != 403 {
		t.Errorf("Wrong match. safe values were dropped: %+v", got[0].Evidence)
	}
	if got[1].HintCode != "" {
		t.Errorf("Wrong match. hint code with spaces was kept: %q", got[1].HintCode)
	}
	if len(got[2].Evidence) != 0 {
		t.Errorf("Wrong match. a step without an allowlist kept evidence: %+v", got[2].Evidence)
	}
}

func Test_isSafeToken(t *testing.T) {
	tests := []struct {
		in     string
		expect bool
	}{
		{"rejected", true},
		{"sip:<prefix><number><postfix>@<host>", true},
		{"X-Account", true},
		{"15550100", false},
		{"+15550100", false},
		{"203.0.113.9", false},
		{"2001:db8::1", false},
		{"::1", false},
		{"sip:2001:db8::1", false},
		{"fe80::1ff:fe23:4567:890a", false},
		{"user@203.0.113.9", false},
		{"sip:203.0.113.9", false},
		{"sip:alice@203.0.113.9", false},
		{"sip:15550100@sip.example.com", false},
		{"15550100@host", false},
		{"sip:15550100", false},
		{"tel:15550100", false},
		{"sip:<number>@203.0.113.9:5060", false},
		{"sip.example.com", true},
		{"sip:<prefix><number><postfix>@<host>", true},
		{"two words", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := isSafeToken(tt.in); got != tt.expect {
			t.Errorf("Wrong match. in: %q, expect: %v, got: %v", tt.in, tt.expect, got)
		}
	}
}

// The SIP Call-IDs and the call id are admin only (AC4): a Call-ID is a safe token by its form, so the allowlist is
// what keeps it away from the helper.
func Test_HelperSteps_dropsCallIDs(t *testing.T) {
	const probeID = "vprobe-0123456789abcdef0123456789abcdef"
	const callID = "11111111-2222-4333-8444-555555555555"

	d := &Diagnosis{Steps: []Step{
		{ID: StepSignalOptions, Status: StepStatusPass, Evidence: map[string]any{EvAttemptCodes: []any{"200"}, EvSIPCallIDs: []any{probeID}}},
		{ID: StepInviteProbeResult, Status: StepStatusPass, Evidence: map[string]any{EvOutcome: "ringing", EvSIPCallIDs: []string{probeID}}},
		{ID: StepInboundObserve, Status: StepStatusPass, Evidence: map[string]any{EvArrived: true, EvCallID: callID}},
		{ID: StepRealCallConnect, Status: StepStatusPass, Evidence: map[string]any{EvAnswered: true, EvCallID: callID}},
	}}

	got := d.HelperSteps()
	b, _ := json.Marshal(got)
	for _, leak := range []string{probeID, callID, EvSIPCallIDs, EvCallID} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Wrong match. helper steps hold %q: %s", leak, b)
		}
	}
	if got[0].Evidence[EvAttemptCodes] == nil || got[1].Evidence[EvOutcome] != "ringing" || got[3].Evidence[EvAnswered] != true {
		t.Errorf("Wrong match. the allowlisted evidence was dropped: %+v", got)
	}
}

func Test_helperEvidenceKeys_noAdminOnlyKey(t *testing.T) {
	adminOnly := []string{EvRequestURI, EvHeaders, EvIPs, EvSignalingAddress, EvNotAllowedIPs, EvSourceIP, EvCallID, EvSIPCallIDs, EvHealthCheckedAt, EvHangupReasons}
	for step, keys := range helperEvidenceKeys {
		for _, k := range keys {
			for _, a := range adminOnly {
				if k == a {
					t.Errorf("Wrong match. step %s allows the admin only key %s", step, k)
				}
			}
		}
	}
}
