package poppy

import "testing"

func Test_Account_accessors(t *testing.T) {
	signedOut := &Owner{}
	if signedOut.PhoneNumber() != "" || signedOut.Email() != "" || !signedOut.Account().IsNone() {
		t.Errorf("Wrong match. a signed out request has no account")
	}

	email := &Owner{SignIn: &SignIn{Email: "a@example.com"}}
	if email.Email() != "a@example.com" || email.PhoneNumber() != "" || email.Account().IsNone() {
		t.Errorf("Wrong match. got: %+v", email.Account())
	}

	state := &State{AccountPhoneNumber: AccountEmailMarker, AccountEmail: "a@example.com"}
	if state.Account() != email.Account() {
		t.Errorf("Wrong match. got: %+v", state.Account())
	}
}
