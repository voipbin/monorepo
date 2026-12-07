package call

import "testing"

func Test_IsTypedOutgoingReason(t *testing.T) {
	tests := []struct {
		name string

		reason string

		expectRes bool
	}{
		{"destination not whitelisted", ReasonDestinationNotWhitelisted, true},
		{"identity verification required", ReasonIdentityVerificationRequired, true},
		{"customer not active", ReasonCustomerNotActive, true},
		{"insufficient balance", ReasonInsufficientBalance, true},
		{"billing unavailable", ReasonBillingUnavailable, true},
		{"outbound config unavailable", ReasonOutboundConfigUnavailable, true},
		{"no route available", ReasonNoRouteAvailable, true},
		{"source not owned", ReasonSourceNotOwned, true},
		{"source required", ReasonSourceRequired, true},
		{"default source invalid", ReasonDefaultSourceInvalid, true},
		{"source lookup failed", ReasonSourceLookupFailed, true},
		{"extension not registered is not an outgoing call reason", "EXTENSION_NOT_REGISTERED", false},
		{"unknown reason", "SOME_REASON", false},
		{"empty reason", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsTypedOutgoingReason(tt.reason); got != tt.expectRes {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRes, got)
			}
		})
	}
}
