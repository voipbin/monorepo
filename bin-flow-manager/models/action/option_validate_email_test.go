package action

import (
	"strings"
	"testing"

	"github.com/gofrs/uuid"
)

func Test_ValidateEmailVerification(t *testing.T) {
	own := uuid.FromStringOrNil("11111111-0000-11f0-8000-000000000001")
	other := "11111111-0000-11f0-8000-000000000002"
	email := func(k string, v any) map[string]any { return map[string]any{"email": "a@example.com", k: v} }

	tests := []struct {
		name    string
		option  map[string]any
		require bool
		ok      bool
	}{
		{"literal", map[string]any{"email": "a@example.com"}, true, true},
		{"template", map[string]any{"email": "${voipbin.collect.email}"}, true, true},
		{"missing", map[string]any{}, true, false},
		{"blank", map[string]any{"email": " "}, true, false},
		{"not a string", map[string]any{"email": 1}, true, false},
		{"with a name", map[string]any{"email": "A <a@example.com>"}, true, false},
		{"too long", map[string]any{"email": "${" + strings.Repeat("a", 260) + "}"}, true, false},
		{"not required at run time", map[string]any{"email": ""}, false, true},
		{"run time, not a string", map[string]any{"email": 1}, false, false},
		{"code length", email("code_length", 3), true, false},
		{"attempts", email("max_attempts", 4), true, false},
		{"retries", email("max_retries", 5), true, false},
		{"timeout", email("code_timeout", 601), true, false},
		{"subject", email("subject", 1), true, false},
		{"message", email("message", 1), true, false},
		{"prompts", email("prompts", map[string]any{"x": "y"}), true, false},
		{"own target", email("failure_target_id", own.String()), true, false},
		{"other target", email("failure_target_id", other), true, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateEmailVerification(tt.option, own, tt.require); (err == nil) != tt.ok {
				t.Errorf("Wrong match. expect ok: %v, got: %v", tt.ok, err)
			}
		})
	}
}

func Test_ValidateEmailCollect_and_method(t *testing.T) {
	other := "11111111-0000-11f0-8000-000000000002"

	if err := ValidateEmailCollect(map[string]any{"prompts": map[string]any{"ask_email": "x"}}); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	if err := ValidateEmailCollect(map[string]any{"prompts": map[string]any{"ask_phone": "x"}}); err == nil {
		t.Errorf("Wrong match. expect: error")
	}

	for method, ok := range map[any]bool{nil: true, "": true, "sms": true, "email": true, "Email": false, 1: false} {
		option := map[string]any{"method": method, "pending_target_id": other, "none_target_id": other}
		if err := ValidateVerificationCheck(option, uuid.Nil); (err == nil) != ok {
			t.Errorf("Wrong match. method: %v, expect ok: %v, got: %v", method, ok, err)
		}
	}
}
