package dbhandler

import (
	"fmt"
	"testing"
)

// Test_IsErrDuplicate: the device sign-in retries a taken user code, so the helper has to recognize the
// duplicate key error of both drivers.
func Test_IsErrDuplicate(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		expectRes bool
	}{
		{
			name:      "nil error",
			err:       nil,
			expectRes: false,
		},
		{
			name: "mysql duplicate entry",
			// The production driver's wording.
			err:       fmt.Errorf("could not execute query. SigninDeviceCodeCreate. err: Error 1062 (23000): Duplicate entry 'x' for key 'PRIMARY'"),
			expectRes: true,
		},
		{
			name: "sqlite unique constraint",
			// The test suite's driver reports it differently.
			err:       fmt.Errorf("could not execute query. SigninDeviceCodeCreate. err: UNIQUE constraint failed: webchat_poppy_device_codes.user_code"),
			expectRes: true,
		},
		{
			name:      "unrelated failure",
			err:       fmt.Errorf("could not execute query. SigninDeviceCodeCreate. err: connection refused"),
			expectRes: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if res := IsErrDuplicate(tt.err); res != tt.expectRes {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}
