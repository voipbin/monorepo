package actionhandler

import (
	"errors"
	"strings"
	"testing"

	"github.com/gofrs/uuid"

	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-flow-manager/models/action"
)

func Test_ValidateActions(t *testing.T) {
	tests := []struct {
		name    string
		actions []action.Action

		expectedReason string // empty means no error
		expectedInMsg  string
	}{
		{
			name:    "empty list is valid",
			actions: nil,
		},
		{
			name: "supported types without options",
			actions: []action.Action{
				{Type: action.TypeAnswer},
				{Type: action.TypeHangup},
			},
		},
		{
			name: "unsupported type is rejected",
			actions: []action.Action{
				{Type: action.TypeAnswer},
				{Type: action.Type("no_such_type")},
			},
			expectedReason: "INVALID_ACTION_TYPE",
			expectedInMsg:  "no_such_type",
		},
		{
			name:    "empty type is rejected",
			actions: []action.Action{{}},

			expectedReason: "INVALID_ACTION_TYPE",
		},
		{
			name:    "call with a supported anonymous value",
			actions: []action.Action{{Type: action.TypeCall, Option: map[string]any{"anonymous": "yes"}}},
		},
		{
			name:    "call with auto anonymous value",
			actions: []action.Action{{Type: action.TypeCall, Option: map[string]any{"anonymous": "auto"}}},
		},
		{
			name:    "call without anonymous value",
			actions: []action.Action{{Type: action.TypeCall, Option: map[string]any{}}},
		},
		{
			name:    "call with an invalid anonymous value",
			actions: []action.Action{{Type: action.TypeCall, Option: map[string]any{"anonymous": "maybe"}}},

			expectedReason: "INVALID_ANONYMOUS_VALUE",
			expectedInMsg:  "call action: maybe",
		},
		{
			name:    "connect with a supported anonymous value",
			actions: []action.Action{{Type: action.TypeConnect, Option: map[string]any{"anonymous": "no"}}},
		},
		{
			name:    "connect with an invalid anonymous value",
			actions: []action.Action{{Type: action.TypeConnect, Option: map[string]any{"anonymous": "YES"}}},

			expectedReason: "INVALID_ANONYMOUS_VALUE",
			expectedInMsg:  "connect action: YES",
		},
		{
			name:    "invalid anonymous value in a later action is found",
			actions: []action.Action{{Type: action.TypeAnswer}, {Type: action.TypeConnect, Option: map[string]any{"anonymous": "x"}}},

			expectedReason: "INVALID_ANONYMOUS_VALUE",
		},
		{
			name:    "call option that cannot be parsed is not an error",
			actions: []action.Action{{Type: action.TypeCall, Option: map[string]any{"anonymous": 5}}},
		},
		{
			name: "connect option that cannot be parsed does not stop the validation of the next action",
			actions: []action.Action{
				{Type: action.TypeConnect, Option: map[string]any{"anonymous": 5}},
				{Type: action.Type("no_such_type")},
			},

			expectedReason: "INVALID_ACTION_TYPE",
		},
		{
			name:    "sms_code_issue without code_length",
			actions: []action.Action{{Type: action.TypeSMSCodeIssue, Option: map[string]any{"phone_number": "+15550100001"}}},
		},
		{
			name:    "sms_code_issue with code_length 4",
			actions: []action.Action{{Type: action.TypeSMSCodeIssue, Option: map[string]any{"code_length": float64(4)}}},
		},
		{
			name:    "sms_code_issue with code_length 8 and 0",
			actions: []action.Action{{Type: action.TypeSMSCodeIssue, Option: map[string]any{"code_length": float64(8)}}, {Type: action.TypeSMSCodeIssue, Option: map[string]any{"code_length": float64(0)}}},
		},
		{
			name:           "sms_code_issue with code_length 3 is rejected",
			actions:        []action.Action{{Type: action.TypeSMSCodeIssue, Option: map[string]any{"code_length": float64(3)}}},
			expectedReason: "INVALID_SMS_CODE_LENGTH",
			expectedInMsg:  "code_length",
		},
		{
			name:           "sms_code_issue with code_length 9 is rejected",
			actions:        []action.Action{{Type: action.TypeSMSCodeIssue, Option: map[string]any{"code_length": float64(9)}}},
			expectedReason: "INVALID_SMS_CODE_LENGTH",
			expectedInMsg:  "code_length",
		},
		{
			name:           "sms_code_issue with a string, a fraction or a template code_length is rejected",
			actions:        []action.Action{{Type: action.TypeSMSCodeIssue, Option: map[string]any{"code_length": "${n}"}}},
			expectedReason: "INVALID_SMS_CODE_LENGTH",
			expectedInMsg:  "code_length",
		},
		{
			name:           "a bad code_length after good actions is rejected",
			actions:        []action.Action{{Type: action.TypeAnswer}, {Type: action.TypeSMSCodeIssue, Option: map[string]any{"code_length": 4.5}}},
			expectedReason: "INVALID_SMS_CODE_LENGTH",
			expectedInMsg:  "code_length",
		},
		{
			name:    "sms_verification with a full option",
			actions: []action.Action{{Type: action.TypeSMSVerification, Option: map[string]any{"code_length": float64(6), "max_attempts": float64(3), "max_retries": float64(0), "prompts": map[string]any{"failed": "x", "verified": ""}}}},
		},
		{
			name:    "sms_verification without an option",
			actions: []action.Action{{Type: action.TypeSMSVerification}},
		},
		{
			name:           "sms_verification with max_retries 5 is rejected",
			actions:        []action.Action{{Type: action.TypeSMSVerification, Option: map[string]any{"max_retries": float64(5)}}},
			expectedReason: "INVALID_SMS_VERIFICATION_OPTION",
			expectedInMsg:  "max_retries",
		},
		{
			name:           "sms_verification with an unknown prompt key is rejected",
			actions:        []action.Action{{Type: action.TypeAnswer}, {Type: action.TypeSMSVerification, Option: map[string]any{"prompts": map[string]any{"hello": "x"}}}},
			expectedReason: "INVALID_SMS_VERIFICATION_OPTION",
			expectedInMsg:  "prompts",
		},
		{
			name:           "sms_verification that is its own failure target is rejected",
			actions:        []action.Action{{ID: uuid.FromStringOrNil("aaaaaaaa-0000-11f0-8000-000000000021"), Type: action.TypeSMSVerification, Option: map[string]any{"failure_target_id": "aaaaaaaa-0000-11f0-8000-000000000021"}}},
			expectedReason: "INVALID_SMS_VERIFICATION_OPTION",
			expectedInMsg:  "failure_target_id",
		},
		{
			name:    "sms_code_verify has no code_length to check",
			actions: []action.Action{{Type: action.TypeSMSCodeVerify, Option: map[string]any{"code": "1234", "code_length": 99}}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &actionHandler{}

			err := h.ValidateActions(tt.actions)
			if tt.expectedReason == "" {
				if err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
				return
			}

			var ve *cerrors.VoipbinError
			if !errors.As(err, &ve) {
				t.Fatalf("Wrong error type. expect: VoipbinError, got: %v", err)
			}
			if ve.Status != cerrors.StatusInvalidArgument {
				t.Errorf("Wrong status. expect: %v, got: %v", cerrors.StatusInvalidArgument, ve.Status)
			}
			if ve.Reason != tt.expectedReason {
				t.Errorf("Wrong reason. expect: %s, got: %s", tt.expectedReason, ve.Reason)
			}
			if !strings.Contains(ve.Message, tt.expectedInMsg) {
				t.Errorf("Wrong message. expect to contain: %q, got: %q", tt.expectedInMsg, ve.Message)
			}
		})
	}
}

func Test_NewActionHandler(t *testing.T) {
	res := NewActionHandler()
	h, ok := res.(*actionHandler)
	if !ok {
		t.Fatalf("Wrong type. got: %T", res)
	}
	if h.utilHandler == nil {
		t.Errorf("utilHandler is not set")
	}
}
