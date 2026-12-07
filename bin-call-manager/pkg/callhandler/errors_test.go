package callhandler

import (
	"fmt"
	"testing"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-call-manager/models/call"
)

func Test_asTypedOutgoingError(t *testing.T) {
	tests := []struct {
		name string

		err error

		expectReason string
	}{
		{
			name:         "call-manager error with an outgoing reason",
			err:          cerrors.PermissionDenied(commonoutline.ServiceNameCallManager, call.ReasonSourceNotOwned, "x"),
			expectReason: call.ReasonSourceNotOwned,
		},
		{
			name:         "wrapped call-manager error with an outgoing reason",
			err:          fmt.Errorf("could not: %w", cerrors.FailedPrecondition(commonoutline.ServiceNameCallManager, call.ReasonNoRouteAvailable, "x")),
			expectReason: call.ReasonNoRouteAvailable,
		},
		{
			name: "same reason from another service is not kept",
			err:  cerrors.FailedPrecondition(commonoutline.ServiceNameRouteManager, call.ReasonNoRouteAvailable, "x"),
		},
		{
			name: "call-manager error with another reason is not kept",
			err:  cerrors.FailedPrecondition(commonoutline.ServiceNameCallManager, "EXTENSION_NOT_REGISTERED", "x"),
		},
		{
			name: "plain error is not kept",
			err:  fmt.Errorf("plain"),
		},
		{
			name: "nil is not kept",
			err:  nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := asTypedOutgoingError(tt.err)
			if tt.expectReason == "" {
				if res != nil {
					t.Errorf("Wrong match. expect: nil, got: %v", res)
				}
				return
			}
			if res == nil || res.Reason != tt.expectReason {
				t.Errorf("Wrong match. expect reason: %s, got: %v", tt.expectReason, res)
			}
		})
	}
}
