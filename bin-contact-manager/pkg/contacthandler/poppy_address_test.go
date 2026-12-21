package contacthandler

import (
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
)

// Test_isValidContactAddressType_poppy pins that the pseudonymous poppy peer is never written as a
// contact address: the allow-list admits only the reachable types and the web session token.
func Test_isValidContactAddressType_poppy(t *testing.T) {
	tests := []struct {
		name   string
		t      commonaddress.Type
		expect bool
	}{
		{"tel", commonaddress.TypeTel, true},
		{"email", commonaddress.TypeEmail, true},
		{"web_session", commonaddress.TypeWebSession, true},
		{"poppy", commonaddress.TypePoppy, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isValidContactAddressType(tt.t); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}
