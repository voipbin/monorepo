package action

import (
	"reflect"
	"strings"
	"testing"

	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/verification"
)

func Test_ValidateSMSVerification(t *testing.T) {
	own := uuid.FromStringOrNil("aaaaaaaa-0000-11f0-8000-000000000001")
	other := "aaaaaaaa-0000-11f0-8000-000000000002"

	tests := []struct {
		name   string
		option map[string]any
		expect bool // true is an error
	}{
		{"empty option", map[string]any{}, false},
		{"nil option", nil, false},
		{"full", map[string]any{"source": map[string]any{"type": "tel"}, "message": "x ${verify.code}", "code_length": float64(6), "max_attempts": float64(3), "max_retries": float64(4), "prompts": map[string]any{"ask_phone": "a", "verified": ""}, "failure_target_id": other}, false},
		{"nulls", map[string]any{"code_length": nil, "max_attempts": nil, "max_retries": nil, "prompts": nil, "failure_target_id": nil, "message": nil, "source": nil}, false},

		{"code_length 3", map[string]any{"code_length": float64(3)}, true},
		{"code_length 9", map[string]any{"code_length": float64(9)}, true},

		{"max_attempts 0 is the default", map[string]any{"max_attempts": float64(0)}, false},
		{"max_attempts 1", map[string]any{"max_attempts": float64(1)}, false},
		{"max_attempts 4", map[string]any{"max_attempts": float64(4)}, true},
		{"max_attempts -1", map[string]any{"max_attempts": float64(-1)}, true},
		{"max_attempts 1.5", map[string]any{"max_attempts": 1.5}, true},
		{"max_attempts string", map[string]any{"max_attempts": "2"}, true},
		{"max_attempts template", map[string]any{"max_attempts": "${x}"}, true},

		{"max_retries 0 is no send again", map[string]any{"max_retries": float64(0)}, false},
		{"max_retries 4", map[string]any{"max_retries": float64(4)}, false},
		{"max_retries 5", map[string]any{"max_retries": float64(5)}, true},
		{"max_retries -1", map[string]any{"max_retries": float64(-1)}, true},
		{"max_retries 1.5", map[string]any{"max_retries": 1.5}, true},
		{"max_retries string", map[string]any{"max_retries": "2"}, true},
		{"max_retries huge", map[string]any{"max_retries": float64(1e18)}, true},

		{"message number", map[string]any{"message": float64(1)}, true},
		{"source string", map[string]any{"source": "+15550100000"}, true},

		{"prompts string", map[string]any{"prompts": "x"}, true},
		{"prompts unknown key", map[string]any{"prompts": map[string]any{"hello": "x"}}, true},
		{"prompts number", map[string]any{"prompts": map[string]any{"failed": float64(1)}}, true},
		{"prompts null value", map[string]any{"prompts": map[string]any{"failed": nil}}, false},
		{"prompts 300", map[string]any{"prompts": map[string]any{"failed": strings.Repeat("a", 300)}}, false},
		{"prompts 301", map[string]any{"prompts": map[string]any{"failed": strings.Repeat("a", 301)}}, true},
		{"prompts 151 emoji is 302 units", map[string]any{"prompts": map[string]any{"failed": strings.Repeat("\U0001F600", 151)}}, true},

		{"target empty string is left out", map[string]any{"failure_target_id": ""}, false},
		{"target bad uuid", map[string]any{"failure_target_id": "abc"}, true},
		{"target template", map[string]any{"failure_target_id": "${x}"}, true},
		{"target nil uuid", map[string]any{"failure_target_id": uuid.Nil.String()}, true},
		{"target itself", map[string]any{"failure_target_id": own.String()}, true},
		{"target number", map[string]any{"failure_target_id": float64(1)}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateSMSVerification(tt.option, own)
			if (err != nil) != tt.expect {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expect, err)
			}
		})
	}

	// an action that has no id yet can not be its own target
	if err := ValidateSMSVerification(map[string]any{"failure_target_id": own.String()}, uuid.Nil); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

// the prompt keys, the struct tags and the default texts are one list.
func Test_smsVerificationPromptKeys(t *testing.T) {
	typ := reflect.TypeOf(OptionSMSVerificationPrompts{})
	tags := map[string]bool{}
	for i := 0; i < typ.NumField(); i++ {
		tags[strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]] = true
	}

	if len(tags) != len(verification.PromptKeys) || len(verification.DefaultPrompts) != len(verification.PromptKeys) {
		t.Fatalf("Wrong match. expect: %d keys, got tags: %d, defaults: %d", len(verification.PromptKeys), len(tags), len(verification.DefaultPrompts))
	}
	for _, key := range verification.PromptKeys {
		if !tags[key] {
			t.Errorf("Wrong match. the struct has no key: %s", key)
		}
		def, ok := verification.DefaultPrompts[key]
		if !ok || def == "" || utf16Length(def) > verification.PromptMaxLength {
			t.Errorf("Wrong match. the default text is missing or too long. key: %s", key)
		}
	}
}
