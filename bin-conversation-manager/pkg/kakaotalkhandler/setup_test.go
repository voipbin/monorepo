package kakaotalkhandler

import (
	"context"
	"errors"
	"strings"
	"testing"

	cerrors "monorepo/bin-common-handler/models/errors"
)

func Test_secretValid(t *testing.T) {
	tests := []struct {
		name   string
		secret string
		expect bool
	}{
		{"valid", testSecret, true},
		{"valid with hyphen and underscore", "a-b_c-d_e-f_g-h_i", true},
		{"too short", "Abcdefghij_012", false},
		{"fifteen characters", "abcdefgh1234567", false},
		{"sixteen characters", "abcdefgh12345678", true},
		{"too long", strings.Repeat("ab12", 33), false},
		{"128 characters", strings.Repeat("abcdefgh", 16), true},
		{"bad character", "abcdefgh12345678!", false},
		{"space", "abcdefgh 2345678x", false},
		{"slash", "abcdefgh/2345678x", false},
		{"one repeated character", strings.Repeat("a", 32), false},
		{"seven distinct characters", strings.Repeat("abcdefg", 4), false},
		{"eight distinct characters", strings.Repeat("abcdefgh", 3), true},
		{"empty", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := secretValid(tt.secret); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

func Test_Setup(t *testing.T) {
	tests := []struct {
		name string

		modify func(h *testAccountMod)

		expectOK    bool
		expectField string
	}{
		{"valid", func(m *testAccountMod) {}, true, ""},
		{"empty token", func(m *testAccountMod) { m.token = "" }, false, "token"},
		{"empty sender key", func(m *testAccountMod) { m.providerData = `{"sender_key":""}` }, false, "provider_data.sender_key"},
		{"missing sender key", func(m *testAccountMod) { m.providerData = `{}` }, false, "provider_data.sender_key"},
		{"no provider data", func(m *testAccountMod) { m.providerData = "" }, false, "provider_data.sender_key"},
		{"provider data not json", func(m *testAccountMod) { m.providerData = `not json` }, false, "provider_data"},
		{"sender key over 64", func(m *testAccountMod) { m.providerData = `{"sender_key":"` + strings.Repeat("k", 65) + `"}` }, false, "provider_data.sender_key"},
		{"sender key of 64", func(m *testAccountMod) { m.providerData = `{"sender_key":"` + strings.Repeat("k", 64) + `"}` }, true, ""},
		{"short secret", func(m *testAccountMod) { m.secret = "short" }, false, "secret"},
		{"weak secret", func(m *testAccountMod) { m.secret = strings.Repeat("a", 32) }, false, "secret"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTestHandler(t, nil, nil, newFakeLocker())

			m := &testAccountMod{token: testToken, secret: testSecret, providerData: `{"sender_key":"` + testSenderKey + `"}`}
			tt.modify(m)
			ac := testAccount()
			ac.Token = m.token
			ac.Secret = m.secret
			ac.ProviderData = []byte(m.providerData)
			if m.providerData == "" {
				ac.ProviderData = nil
			}

			err := h.Setup(context.Background(), ac)
			if tt.expectOK {
				if err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
				return
			}

			var ve *cerrors.VoipbinError
			if !errors.As(err, &ve) {
				t.Fatalf("Expected a typed error, got: %v", err)
			}
			if ve.Status != cerrors.StatusInvalidArgument || ve.Reason != ReasonAccountFieldInvalid {
				t.Errorf("Wrong error. status: %s, reason: %s", ve.Status, ve.Reason)
			}
			if !strings.Contains(ve.Message, tt.expectField) {
				t.Errorf("The message must name the field. field: %s, message: %s", tt.expectField, ve.Message)
			}
			for _, secretValue := range []string{testToken, testSecret, testSenderKey} {
				if strings.Contains(ve.Message, secretValue) {
					t.Errorf("The message must not hold a value of the account.")
				}
			}
		})
	}
}

type testAccountMod struct {
	token        string
	secret       string
	providerData string
}
