package outdial

import (
	"encoding/json"
	"strings"
	"testing"
)

// The counts belong to the public get and list responses only: they are absent everywhere else,
// never zero.
func Test_TargetCounts_absentUnlessSet(t *testing.T) {
	od := &Outdial{}

	event, err := od.CreateWebhookEvent()
	if err != nil {
		t.Fatalf("could not create the event. err: %v", err)
	}
	model, err := json.Marshal(od)
	if err != nil {
		t.Fatalf("could not marshal. err: %v", err)
	}
	for name, m := range map[string][]byte{"event": event, "model": model} {
		if strings.Contains(string(m), "target_counts") {
			t.Errorf("%s has target_counts: %s", name, m)
		}
	}

	msg := od.ConvertWebhookMessage()
	msg.TargetCounts = &TargetCounts{}
	res, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("could not marshal. err: %v", err)
	}
	expect := `"target_counts":{"total":0,"idle":0,"progressing":0,"done":0}`
	if !strings.Contains(string(res), expect) {
		t.Errorf("wrong message. expect: %s, got: %s", expect, res)
	}
}
