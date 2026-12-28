package action

import (
	"strings"
	"testing"

	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/verification"
)

func Test_ValidateVisitorVerification(t *testing.T) {
	own := uuid.FromStringOrNil("6f1c7a3e-2b4d-4c8a-9e51-0a7d3b5c9f12")
	other := "7a2d8b4f-3c5e-4d9b-8f62-1b8e4c6d0a23"

	allPrompts := map[string]any{}
	for _, key := range verification.VisitorVerificationPromptKeys {
		allPrompts[key] = strings.Repeat("x", 300)
	}
	allPrompts[verification.PromptKeyVerified] = ""
	allPrompts[verification.PromptKeyFailed] = nil

	tests := []struct {
		name   string
		option map[string]any
		ok     bool
	}{
		{"sms only", map[string]any{"method": "sms"}, true},
		{"email only", map[string]any{"method": "email"}, true},
		{"no option", nil, false},
		{"no method", map[string]any{}, false},
		{"empty method", map[string]any{"method": ""}, false},
		{"unknown method", map[string]any{"method": "voice"}, false},
		{"method is not a string", map[string]any{"method": 1}, false},
		{"sms all", map[string]any{"method": "sms", "source": map[string]any{"type": "tel"}, "message": "m", "code_length": 4.0, "max_attempts": 1.0, "max_retries": 0.0, "code_timeout": 10.0, "prompts": allPrompts, "failure_target_id": other}, true},
		{"email all", map[string]any{"method": "email", "subject": "s", "message": "m", "code_length": 8.0, "max_attempts": 3.0, "max_retries": 4.0, "code_timeout": 600.0, "failure_target_id": ""}, true},
		{"zeros are omitted", map[string]any{"method": "sms", "code_length": 0.0, "max_attempts": 0.0, "code_timeout": 0.0}, true},
		{"sms ignores the subject", map[string]any{"method": "sms", "subject": 1}, true},
		{"email ignores the source", map[string]any{"method": "email", "source": "junk"}, true},
		{"sms source", map[string]any{"method": "sms", "source": "junk"}, false},
		{"email subject", map[string]any{"method": "email", "subject": 1}, false},
		{"message", map[string]any{"method": "sms", "message": 1}, false},
		{"code_length low", map[string]any{"method": "sms", "code_length": 3.0}, false},
		{"code_length high", map[string]any{"method": "sms", "code_length": 9.0}, false},
		{"max_attempts", map[string]any{"method": "sms", "max_attempts": 4.0}, false},
		{"max_retries low", map[string]any{"method": "sms", "max_retries": -1.0}, false},
		{"max_retries high", map[string]any{"method": "sms", "max_retries": 5.0}, false},
		{"code_timeout low", map[string]any{"method": "sms", "code_timeout": 9.0}, false},
		{"code_timeout high", map[string]any{"method": "sms", "code_timeout": 601.0}, false},
		{"unknown prompt", map[string]any{"method": "sms", "prompts": map[string]any{"ask_phone": "x"}}, false},
		{"long prompt", map[string]any{"method": "sms", "prompts": map[string]any{"waiting": strings.Repeat("x", 301)}}, false},
		{"itself as target", map[string]any{"method": "sms", "failure_target_id": own.String()}, false},
		{"bad target", map[string]any{"method": "sms", "failure_target_id": "x"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateVisitorVerification(tt.option, own); (err == nil) != tt.ok {
				t.Errorf("Wrong match. expect ok: %v, got: %v", tt.ok, err)
			}
		})
	}
}
