package actionhandler

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"monorepo/bin-flow-manager/models/action"
)

// Test_exampleFlow_smsCodeVerification keeps the example flow of the webchat SMS verification
// (docs/examples) valid: known action types, options that parse into their option structs, unique ids,
// jump targets that exist, and no branch that runs off the end of a reply into the next one.
func Test_exampleFlow_smsCodeVerification(t *testing.T) {
	data, err := os.ReadFile("../../docs/examples/sms-code-verification-flow.json")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// condition_variable compares the variable text after the substitution, so a bare name is a
	// literal and never matches. Every variable of the example has to be a ${...} reference.
	var raw struct {
		Actions []struct {
			Type   action.Type    `json:"type"`
			Option map[string]any `json:"option"`
		} `json:"actions"`
	}
	if errRaw := json.Unmarshal(data, &raw); errRaw != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errRaw)
	}
	for i, a := range raw.Actions {
		if a.Type != action.TypeConditionVariable {
			continue
		}
		v, _ := a.Option["variable"].(string)
		if !regexp.MustCompile(`^\$\{verify\.[a-z_]+\}$`).MatchString(v) {
			t.Errorf("Wrong match. action %d: expect: a ${verify.*} reference, got: %q", i, v)
		}
	}

	// the variables are substituted before an action runs, so substitute them here too
	data = []byte(strings.ReplaceAll(string(data), "${voipbin.conversation.id}", "11111111-0000-11f0-8000-000000000001"))
	data = regexp.MustCompile(`\$\{[^}]*\}`).ReplaceAll(data, []byte("x"))

	var flow struct {
		Actions []action.Action `json:"actions"`
	}
	if errUnmarshal := json.Unmarshal(data, &flow); errUnmarshal != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errUnmarshal)
	}
	if len(flow.Actions) == 0 {
		t.Fatalf("Wrong match. expect: actions")
	}

	h := &actionHandler{}
	if errValidate := h.ValidateActions(flow.Actions); errValidate != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", errValidate)
	}

	ids := map[string]bool{}
	for _, a := range flow.Actions {
		if a.ID.String() == "" || ids[a.ID.String()] {
			t.Errorf("Wrong match. expect: a unique id, got: %s", a.ID)
		}
		ids[a.ID.String()] = true
	}

	used := map[action.Type]bool{}
	for i, a := range flow.Actions {
		used[a.Type] = true

		// the option parses into the registered struct without an unknown field
		if st, ok := action.OptionStructByType[a.Type]; ok && a.Option != nil {
			ptr := reflect.New(reflect.TypeOf(st))
			raw, _ := json.Marshal(a.Option)
			if errParse := json.Unmarshal(raw, ptr.Interface()); errParse != nil {
				t.Errorf("Wrong match. action %d (%s) option does not parse: %v", i, a.Type, errParse)
			}
		}

		// jump targets exist
		switch a.Type {
		case action.TypeConditionVariable:
			var opt action.OptionConditionVariable
			if errParse := action.ParseOption(a.Option, &opt); errParse != nil || !ids[opt.FalseTargetID.String()] {
				t.Errorf("Wrong match. action %d: the false target does not exist: %v", i, errParse)
			}
		case action.TypeGoto:
			var opt action.OptionGoto
			if errParse := action.ParseOption(a.Option, &opt); errParse != nil || !ids[opt.TargetID.String()] || opt.LoopCount < 1 {
				t.Errorf("Wrong match. action %d: the goto target does not exist or has no loop count: %v", i, errParse)
			}
		case action.TypeConversationSend:
			// every reply ends the activeflow, so one branch can not fall into the next one
			if i+1 >= len(flow.Actions) || flow.Actions[i+1].Type != action.TypeStop {
				t.Errorf("Wrong match. action %d: expect: stop after a reply", i)
			}
		}
	}

	for _, typ := range []action.Type{action.TypeSMSCodeIssue, action.TypeSMSCodeVerify, action.TypeConditionVariable} {
		if !used[typ] {
			t.Errorf("Wrong match. expect: the example uses %s", typ)
		}
	}
}

// Test_exampleFlow_smsVerification keeps the example of the three actions (docs/examples) valid and in the standard
// layout: verification_check, phone_number_collect and sms_verification are the first three actions; the verified
// visitors go to the main flow (the next action of the check and of sms_verification), the stop action after the main
// flow keeps them out of the failure flow, and the failure target is the first action of the failure flow.
func Test_exampleFlow_smsVerification(t *testing.T) {
	data, err := os.ReadFile("../../docs/examples/sms-verification-flow.json")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	data = []byte(strings.ReplaceAll(string(data), "${voipbin.conversation.id}", "11111111-0000-11f0-8000-000000000001"))
	data = regexp.MustCompile(`\$\{(verify\.phone_number)\}`).ReplaceAll(data, []byte("x"))

	var flow struct {
		Actions []action.Action `json:"actions"`
	}
	if errUnmarshal := json.Unmarshal(data, &flow); errUnmarshal != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errUnmarshal)
	}

	h := &actionHandler{}
	if errValidate := h.ValidateActions(flow.Actions); errValidate != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", errValidate)
	}

	if len(flow.Actions) < 7 ||
		flow.Actions[0].Type != action.TypeVerificationCheck ||
		flow.Actions[1].Type != action.TypePhoneNumberCollect ||
		flow.Actions[2].Type != action.TypeSMSVerification {
		t.Fatalf("Wrong match. expect: verification_check, phone_number_collect and sms_verification are the first actions")
	}

	decode := func(a action.Action, out any) {
		t.Helper()

		raw, _ := json.Marshal(a.Option)
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if errDecode := dec.Decode(out); errDecode != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", errDecode)
		}
	}
	var check action.OptionVerificationCheck
	var collect action.OptionPhoneNumberCollect
	var sms action.OptionSMSVerification
	decode(flow.Actions[0], &check)
	decode(flow.Actions[1], &collect)
	decode(flow.Actions[2], &sms)

	// the standard layout: check -> collect (none) or sms_verification (pending); both go on to the main flow
	if check.NoneTargetID != flow.Actions[1].ID || check.PendingTargetID != flow.Actions[2].ID {
		t.Errorf("Wrong match. the check goes to the collect (none) and to sms_verification (pending)")
	}
	main := flow.Actions[3]
	if flow.Actions[0].NextID != main.ID || flow.Actions[2].NextID != main.ID {
		t.Errorf("Wrong match. the check and sms_verification go on to the first action of the main flow")
	}
	if flow.Actions[4].Type != action.TypeStop {
		t.Errorf("Wrong match. expect: stop after the main flow, so that a verified visitor never falls into the failure flow")
	}
	if sms.FailureTargetID != flow.Actions[5].ID {
		t.Errorf("Wrong match. expect: the failure target is the first action of the failure flow")
	}
	if sms.PhoneNumber != "${voipbin.collect.phone_number}" {
		t.Errorf("Wrong match. sms_verification reads the collected number, got: %q", sms.PhoneNumber)
	}
}
