package poppy

import (
	"errors"
	"testing"
)

func Test_ResolveSignIn(t *testing.T) {
	on, off := true, false

	tests := []struct {
		name string

		storedPhone bool
		storedEmail bool
		create      bool
		change      SignInChange

		expectPhone bool
		expectEmail bool
		expectErr   error
	}{
		{name: "create nothing", create: true},
		{name: "create master only", create: true, change: SignInChange{Enabled: &on}, expectPhone: true},
		{name: "create email only", create: true, change: SignInChange{EmailEnabled: &on}, expectEmail: true},
		{name: "create master and email", create: true, change: SignInChange{Enabled: &on, EmailEnabled: &on}, expectEmail: true},
		{name: "create both", create: true, change: SignInChange{PhoneEnabled: &on, EmailEnabled: &on}, expectPhone: true, expectEmail: true},
		{name: "create master off", create: true, change: SignInChange{Enabled: &off}},
		{name: "create master off with a method", create: true, change: SignInChange{Enabled: &off, EmailEnabled: &on}, expectErr: ErrSignInMethodConflict},
		{name: "create master on without a method", create: true, change: SignInChange{Enabled: &on, EmailEnabled: &off}, expectErr: ErrSignInMethodConflict},

		{name: "update nothing", storedPhone: true, storedEmail: true, expectPhone: true, expectEmail: true},
		{name: "update email only object sent back", storedEmail: true, change: SignInChange{Enabled: &on, PhoneEnabled: &off, EmailEnabled: &on}, expectEmail: true},
		{name: "update master only turns phone on", change: SignInChange{Enabled: &on}, expectPhone: true},
		{name: "update old object with the master flipped turns phone on", change: SignInChange{Enabled: &on, PhoneEnabled: &off, EmailEnabled: &off}, expectPhone: true},
		{name: "update master with email", change: SignInChange{Enabled: &on, EmailEnabled: &on}, expectEmail: true},
		{name: "update master equal to the stored state keeps the methods", storedEmail: true, change: SignInChange{Enabled: &on}, expectEmail: true},
		{name: "update master off turns both off", storedPhone: true, storedEmail: true, change: SignInChange{Enabled: &off}},
		{name: "update object with the master flipped off", storedPhone: true, change: SignInChange{Enabled: &off, PhoneEnabled: &on}},
		{name: "update master off with a new method", storedPhone: true, change: SignInChange{Enabled: &off, EmailEnabled: &on}, expectErr: ErrSignInMethodConflict},
		{name: "update one method keeps the other", storedPhone: true, change: SignInChange{EmailEnabled: &on}, expectPhone: true, expectEmail: true},
		{name: "update last method off", storedEmail: true, change: SignInChange{EmailEnabled: &off}},
		{name: "update swap", storedPhone: true, change: SignInChange{PhoneEnabled: &off, EmailEnabled: &on}, expectEmail: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			phone, email, err := ResolveSignIn(tt.storedPhone, tt.storedEmail, tt.change, tt.create)
			if !errors.Is(err, tt.expectErr) {
				t.Fatalf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
			if phone != tt.expectPhone || email != tt.expectEmail {
				t.Errorf("Wrong match. expect: %t %t, got: %t %t", tt.expectPhone, tt.expectEmail, phone, email)
			}
		})
	}
}

func Test_Poppy_signInMethods(t *testing.T) {
	tests := []struct {
		name string
		p    Poppy

		expectOffers bool
		expectOn     bool
		expectPhone  bool
		expectEmail  bool
	}{
		{name: "off", p: Poppy{SignInSourceNumber: "+15550000001"}},
		{name: "phone without a number", p: Poppy{SignInEnabled: true}, expectOn: true},
		{name: "phone", p: Poppy{SignInEnabled: true, SignInSourceNumber: "+15550000001"}, expectOffers: true, expectOn: true, expectPhone: true},
		{name: "email", p: Poppy{SignInEmailEnabled: true}, expectOffers: true, expectOn: true, expectEmail: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.p.OffersSignIn(); got != tt.expectOffers {
				t.Errorf("Wrong OffersSignIn. got: %t", got)
			}
			if got := tt.p.SignInOn(); got != tt.expectOn {
				t.Errorf("Wrong SignInOn. got: %t", got)
			}
			if got := tt.p.PhoneSignIn(); got != tt.expectPhone {
				t.Errorf("Wrong PhoneSignIn. got: %t", got)
			}
			if got := tt.p.EmailSignIn(); got != tt.expectEmail {
				t.Errorf("Wrong EmailSignIn. got: %t", got)
			}
			if tt.p.MethodEnabled("sms") {
				t.Errorf("An unknown method is on.")
			}
		})
	}
}

func Test_MethodOfAccount(t *testing.T) {
	tests := []struct {
		name  string
		phone string
		email string

		expect   SignInMethod
		expectOK bool
	}{
		{name: "none"},
		{name: "both", phone: "+15550000001", email: "a@example.com"},
		{name: "phone", phone: "+15550000001", expect: SignInMethodPhone, expectOK: true},
		{name: "email", email: "a@example.com", expect: SignInMethodEmail, expectOK: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, ok := MethodOfAccount(tt.phone, tt.email)
			if res != tt.expect || ok != tt.expectOK {
				t.Errorf("Wrong match. got: %s %t", res, ok)
			}
		})
	}
}

func Test_NormalizeSignInEmail(t *testing.T) {
	tests := []struct {
		name  string
		input string

		expect    string
		expectOK  bool
		canonical bool
	}{
		{name: "canonical", input: "jamie@example.com", expect: "jamie@example.com", expectOK: true, canonical: true},
		{name: "upper case and spaces", input: "  Jamie@Example.COM ", expect: "jamie@example.com", expectOK: true},
		{name: "a plus part is kept", input: "jamie+a@example.com", expect: "jamie+a@example.com", expectOK: true, canonical: true},
		{name: "display name", input: "Jamie <jamie@example.com>"},
		{name: "two addresses", input: "a@example.com,b@example.com"},
		{name: "no domain dot", input: "jamie@example"},
		{name: "empty", input: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, ok := NormalizeSignInEmail(tt.input)
			if res != tt.expect || ok != tt.expectOK {
				t.Errorf("Wrong match. expect: %q %t, got: %q %t", tt.expect, tt.expectOK, res, ok)
			}
			if got := IsSignInEmail(tt.input); got != tt.canonical {
				t.Errorf("Wrong IsSignInEmail. got: %t", got)
			}
		})
	}
}
