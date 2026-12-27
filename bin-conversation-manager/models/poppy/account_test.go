package poppy

import (
	"strings"
	"testing"

	"github.com/gofrs/uuid"
)

func Test_Owner_Validate_account(t *testing.T) {
	tests := []struct {
		name   string
		signIn *SignIn

		expectErr bool
		expect    Account
	}{
		{name: "signed out"},
		{name: "phone", signIn: &SignIn{PhoneNumber: "+15550000001"}, expect: Account{PhoneNumber: "+15550000001"}},
		{name: "email", signIn: &SignIn{Email: "a@example.com"}, expect: Account{PhoneNumber: "email", Email: "a@example.com"}},
		{name: "none", signIn: &SignIn{}, expectErr: true},
		{name: "both", signIn: &SignIn{PhoneNumber: "+15550000001", Email: "a@example.com"}, expectErr: true},
		{name: "upper case address", signIn: &SignIn{Email: "A@example.com"}, expectErr: true},
		{name: "not an address", signIn: &SignIn{Email: "a"}, expectErr: true},
		{name: "address too long", signIn: &SignIn{Email: strings.Repeat("a", 260) + "@example.com"}, expectErr: true},
		{name: "number too long", signIn: &SignIn{PhoneNumber: "+1555000000100000"}, expectErr: true},
		{name: "the marker is not a number", signIn: &SignIn{PhoneNumber: AccountEmailMarker}, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := &Owner{CustomerID: uuid.Must(uuid.NewV4()), PoppyID: uuid.Must(uuid.NewV4()), ClientID: "c", UserID: "u", SignIn: tt.signIn}
			if err := o.Validate(); (err != nil) != tt.expectErr {
				t.Fatalf("Wrong match. expect error: %t, got: %v", tt.expectErr, err)
			}
			if !tt.expectErr && o.Account() != tt.expect {
				t.Errorf("Wrong account. expect: %+v, got: %+v", tt.expect, o.Account())
			}
		})
	}

	// the marker must never pass as a phone number of an older version
	if len(AccountEmailMarker) > PhoneNumberMaxBytes || strings.HasPrefix(AccountEmailMarker, "+") {
		t.Errorf("Wrong marker: %q", AccountEmailMarker)
	}
}
