package activeflowhandler

import (
	"context"
	"testing"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

func Test_substituteEmailVerificationOption(t *testing.T) {
	mc := gomock.NewController(t)
	h := &activeflowHandler{variableHandler: variablehandler.NewVariableHandler(dbhandler.NewMockDBHandler(mc), requesthandler.NewMockRequestHandler(mc))}

	vars := &variable.Variable{Variables: map[string]string{
		"voipbin.collect.email":             "typed@example.com",
		"voipbin.conversation_message.text": "visitor text",
		"crm":                               "crm@example.com",
		"name":                              "Shop",
		"verify.code":                       "000000",
	}}

	tests := []struct {
		name        string
		option      map[string]any
		email       string
		fromCollect bool
	}{
		{"collected", map[string]any{"email": "${voipbin.collect.email}", "email_from_collect": false}, "typed@example.com", true},
		{"literal", map[string]any{"email": "a@example.com", "email_from_collect": true}, "a@example.com", false},
		{"collected inside another text", map[string]any{"email": "x.${voipbin.collect.email}"}, "x.typed@example.com", false},
		{"collected with a space", map[string]any{"email": "${voipbin.collect.email} "}, "typed@example.com ", false},
		{"other variable", map[string]any{"email": "${crm}", "email_from_collect": true}, "crm@example.com", false},
		{"visitor text", map[string]any{"email": "${voipbin.conversation_message.text}"}, "", false},
		{"nothing", map[string]any{"email_from_collect": true}, "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.option["subject"] = "${name} ${verify.code}"
			tt.option["message"] = "${name} ${verify.code} ${voipbin.conversation_message.text}"
			act := &action.Action{Type: action.TypeEmailVerification, Option: tt.option}
			h.substituteActionOption(context.Background(), act, vars)

			if got, _ := act.Option["email"].(string); got != tt.email {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.email, got)
			}
			if got := act.Option["email_from_collect"]; got != tt.fromCollect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.fromCollect, got)
			}
			if act.Option["subject"] != "Shop ${verify.code}" || act.Option["message"] != "Shop ${verify.code} " {
				t.Errorf("Wrong match. got: %q, %q", act.Option["subject"], act.Option["message"])
			}
		})
	}

	// an action without an option stays without one.
	act := &action.Action{Type: action.TypeEmailVerification}
	h.substituteActionOption(context.Background(), act, vars)
	if act.Option != nil {
		t.Errorf("Wrong match. got: %v", act.Option)
	}
}
