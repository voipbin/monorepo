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
	phone := "+15550100123"

	with := func(extra map[string]any) map[string]any {
		out := map[string]any{"phone_number": phone}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}

	tests := []struct {
		name   string
		option map[string]any
		expect bool // true is an error
	}{
		{"phone only", with(nil), false},
		{"phone template", map[string]any{"phone_number": "${voipbin.collect.phone_number}"}, false},
		{"phone with spaces and hyphens", map[string]any{"phone_number": "+82 10-1234-5678"}, false},
		{"full", with(map[string]any{"source": map[string]any{"type": "tel"}, "message": "x ${verify.code}", "code_length": float64(6), "max_attempts": float64(3), "max_retries": float64(4), "code_timeout": float64(600), "prompts": map[string]any{"code_sent": "a", "verified": ""}, "failure_target_id": other}), false},
		{"nulls", with(map[string]any{"code_length": nil, "max_attempts": nil, "max_retries": nil, "code_timeout": nil, "prompts": nil, "failure_target_id": nil, "message": nil, "source": nil}), false},

		{"phone missing", map[string]any{}, true},
		{"phone nil", map[string]any{"phone_number": nil}, true},
		{"phone blank", map[string]any{"phone_number": "  "}, true},
		{"phone number type", map[string]any{"phone_number": float64(155)}, true},
		{"phone without plus", map[string]any{"phone_number": "0101234567"}, true},
		{"phone with letters", map[string]any{"phone_number": "+1555abc0123"}, true},
		{"phone too long", map[string]any{"phone_number": "+" + strings.Repeat("1", 256)}, true},
		{"phone template of 256", map[string]any{"phone_number": "${" + strings.Repeat("a", 253) + "}"}, false},
		{"phone template of 257", map[string]any{"phone_number": "${" + strings.Repeat("a", 254) + "}"}, true},

		{"code_length 3", with(map[string]any{"code_length": float64(3)}), true},
		{"code_length 9", with(map[string]any{"code_length": float64(9)}), true},

		{"max_attempts 0 is the default", with(map[string]any{"max_attempts": float64(0)}), false},
		{"max_attempts 1", with(map[string]any{"max_attempts": float64(1)}), false},
		{"max_attempts 4", with(map[string]any{"max_attempts": float64(4)}), true},
		{"max_attempts -1", with(map[string]any{"max_attempts": float64(-1)}), true},
		{"max_attempts 1.5", with(map[string]any{"max_attempts": 1.5}), true},
		{"max_attempts string", with(map[string]any{"max_attempts": "2"}), true},
		{"max_attempts template", with(map[string]any{"max_attempts": "${x}"}), true},

		{"max_retries 0 is no send again", with(map[string]any{"max_retries": float64(0)}), false},
		{"max_retries 4", with(map[string]any{"max_retries": float64(4)}), false},
		{"max_retries 5", with(map[string]any{"max_retries": float64(5)}), true},
		{"max_retries -1", with(map[string]any{"max_retries": float64(-1)}), true},
		{"max_retries 1.5", with(map[string]any{"max_retries": 1.5}), true},
		{"max_retries string", with(map[string]any{"max_retries": "2"}), true},
		{"max_retries huge", with(map[string]any{"max_retries": float64(1e18)}), true},

		{"code_timeout 0 is the default", with(map[string]any{"code_timeout": float64(0)}), false},
		{"code_timeout 10", with(map[string]any{"code_timeout": float64(10)}), false},
		{"code_timeout 9", with(map[string]any{"code_timeout": float64(9)}), true},
		{"code_timeout 600", with(map[string]any{"code_timeout": float64(600)}), false},
		{"code_timeout 601", with(map[string]any{"code_timeout": float64(601)}), true},
		{"code_timeout -1", with(map[string]any{"code_timeout": float64(-1)}), true},
		{"code_timeout 1.5", with(map[string]any{"code_timeout": 1.5}), true},
		{"code_timeout string", with(map[string]any{"code_timeout": "300"}), true},

		{"message number", with(map[string]any{"message": float64(1)}), true},
		{"source string", with(map[string]any{"source": "+15550100000"}), true},

		{"prompts string", with(map[string]any{"prompts": "x"}), true},
		{"prompts unknown key", with(map[string]any{"prompts": map[string]any{"hello": "x"}}), true},
		{"prompts key of another action", with(map[string]any{"prompts": map[string]any{"ask_phone": "x"}}), true},
		{"prompts number", with(map[string]any{"prompts": map[string]any{"failed": float64(1)}}), true},
		{"prompts null value", with(map[string]any{"prompts": map[string]any{"failed": nil}}), false},
		{"prompts 300", with(map[string]any{"prompts": map[string]any{"failed": strings.Repeat("a", 300)}}), false},
		{"prompts 301", with(map[string]any{"prompts": map[string]any{"failed": strings.Repeat("a", 301)}}), true},
		{"prompts 151 emoji is 302 units", with(map[string]any{"prompts": map[string]any{"failed": strings.Repeat("\U0001F600", 151)}}), true},

		{"target empty string is left out", with(map[string]any{"failure_target_id": ""}), false},
		{"target bad uuid", with(map[string]any{"failure_target_id": "abc"}), true},
		{"target template", with(map[string]any{"failure_target_id": "${x}"}), true},
		{"target nil uuid", with(map[string]any{"failure_target_id": uuid.Nil.String()}), true},
		{"target itself", with(map[string]any{"failure_target_id": own.String()}), true},
		{"target number", with(map[string]any{"failure_target_id": float64(1)}), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateSMSVerification(tt.option, own, true)
			if (err != nil) != tt.expect {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expect, err)
			}
		})
	}

	// a stored action that runs again has no phone number in a run that checks a code: it is not required then, and
	// the other checks stay.
	if err := ValidateSMSVerification(map[string]any{}, own, false); err != nil {
		t.Errorf("Wrong match. expect: ok without the phone number, got: %v", err)
	}
	if err := ValidateSMSVerification(map[string]any{"phone_number": ""}, own, false); err != nil {
		t.Errorf("Wrong match. expect: ok without the phone number, got: %v", err)
	}
	if err := ValidateSMSVerification(map[string]any{"max_retries": float64(5)}, own, false); err == nil {
		t.Errorf("Wrong match. expect: the range is checked")
	}

	// an action that has no id yet can not be its own target
	if err := ValidateSMSVerification(with(map[string]any{"failure_target_id": own.String()}), uuid.Nil, true); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_ValidatePhoneNumberCollect(t *testing.T) {
	tests := []struct {
		name   string
		option map[string]any
		expect bool
	}{
		{"empty", map[string]any{}, false},
		{"nil", nil, false},
		{"prompts null", map[string]any{"prompts": nil}, false},
		{"prompts", map[string]any{"prompts": map[string]any{"ask_phone": "a", "invalid_number": ""}}, false},
		{"prompts with the code_sent key", map[string]any{"prompts": map[string]any{"code_sent": "a"}}, true},
		{"prompts string", map[string]any{"prompts": "x"}, true},
		{"prompts 301", map[string]any{"prompts": map[string]any{"ask_phone": strings.Repeat("a", 301)}}, true},
		{"prompts number", map[string]any{"prompts": map[string]any{"ask_phone": float64(1)}}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidatePhoneNumberCollect(tt.option); (err != nil) != tt.expect {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expect, err)
			}
		})
	}
}

func Test_ValidateVerificationCheck(t *testing.T) {
	own := uuid.FromStringOrNil("aaaaaaaa-0000-11f0-8000-000000000001")
	a := "aaaaaaaa-0000-11f0-8000-000000000002"
	b := "aaaaaaaa-0000-11f0-8000-000000000003"

	tests := []struct {
		name   string
		option map[string]any
		expect bool
	}{
		{"both", map[string]any{"pending_target_id": a, "none_target_id": b}, false},
		{"same target twice", map[string]any{"pending_target_id": a, "none_target_id": a}, false},
		{"empty", map[string]any{}, true},
		{"nil", nil, true},
		{"pending missing", map[string]any{"none_target_id": b}, true},
		{"none missing", map[string]any{"pending_target_id": a}, true},
		{"empty string", map[string]any{"pending_target_id": "", "none_target_id": b}, true},
		{"bad uuid", map[string]any{"pending_target_id": "abc", "none_target_id": b}, true},
		{"template", map[string]any{"pending_target_id": "${x}", "none_target_id": b}, true},
		{"nil uuid", map[string]any{"pending_target_id": uuid.Nil.String(), "none_target_id": b}, true},
		{"itself", map[string]any{"pending_target_id": own.String(), "none_target_id": b}, true},
		{"number", map[string]any{"pending_target_id": float64(1), "none_target_id": b}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateVerificationCheck(tt.option, own); (err != nil) != tt.expect {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expect, err)
			}
		})
	}
}

// the prompt keys, the struct tags and the default texts are one list.
func Test_verificationPromptKeys(t *testing.T) {
	tests := []struct {
		name string
		typ  reflect.Type
		keys []string
	}{
		{"phone_number_collect", reflect.TypeOf(OptionPhoneNumberCollectPrompts{}), verification.PhoneNumberCollectPromptKeys},
		{"sms_verification", reflect.TypeOf(OptionSMSVerificationPrompts{}), verification.SMSVerificationPromptKeys},
	}

	all := map[string]bool{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tags := map[string]bool{}
			for i := 0; i < tt.typ.NumField(); i++ {
				tags[strings.Split(tt.typ.Field(i).Tag.Get("json"), ",")[0]] = true
			}

			if len(tags) != len(tt.keys) {
				t.Fatalf("Wrong match. expect: %d keys, got tags: %d", len(tt.keys), len(tags))
			}
			for _, key := range tt.keys {
				all[key] = true
				if !tags[key] {
					t.Errorf("Wrong match. the struct has no key: %s", key)
				}
				def, ok := verification.DefaultPrompts[key]
				if !ok || def == "" || utf16Length(def) > verification.PromptMaxLength {
					t.Errorf("Wrong match. the default text is missing or too long. key: %s", key)
				}
			}
		})
	}

	if len(verification.DefaultPrompts) != len(all) {
		t.Errorf("Wrong match. expect: %d default texts, got: %d", len(all), len(verification.DefaultPrompts))
	}
}

// the limits of the option are consistent with the limits of the store.
func Test_verificationLimits(t *testing.T) {
	if verification.MaxRetriesMax+1 != verification.ConversationMax {
		t.Errorf("Wrong match. the first send and the retries are the issues of a conversation: %d, %d", verification.MaxRetriesMax, verification.ConversationMax)
	}
	if verification.CodeTimeoutDefault < verification.CodeTimeoutMin || verification.CodeTimeoutDefault > verification.CodeTimeoutMax {
		t.Errorf("Wrong match. the default code timeout is out of its range")
	}
	if verification.MaxAttemptsMin > verification.MaxAttempts {
		t.Errorf("Wrong match. max_attempts range is empty")
	}
}
