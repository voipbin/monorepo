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

// Test_exampleFlow_smsVerification keeps the one action example (docs/examples) valid: the action is the first one,
// its option parses and passes the validation of the flow, and its failure target is an action of the flow.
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

	if len(flow.Actions) == 0 || flow.Actions[0].Type != action.TypeSMSVerification {
		t.Fatalf("Wrong match. expect: sms_verification is the first action")
	}

	var opt action.OptionSMSVerification
	raw, _ := json.Marshal(flow.Actions[0].Option)
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if errDecode := dec.Decode(&opt); errDecode != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errDecode)
	}

	found := false
	for _, a := range flow.Actions[1:] {
		if a.ID == opt.FailureTargetID {
			found = true
		}
	}
	if !found {
		t.Errorf("Wrong match. expect: the failure target is an action of the flow")
	}
}
