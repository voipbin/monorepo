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
