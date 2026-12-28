package poppyintegration

import (
	"context"
	"testing"

	"monorepo/bin-api-manager/models/poppy"
	pmpoppy "monorepo/bin-poppy-manager/models/poppy"

	"github.com/gofrs/uuid"
)

func (f *fixture) setMethods(t *testing.T, phone bool, email bool) {
	t.Helper()

	change := pmpoppy.SignInChange{PhoneEnabled: &phone, EmailEnabled: &email}
	if _, err := newRPCClient().PoppyV1PoppyUpdate(context.Background(), f.customerID, f.poppyID, "Acme", "", "", []string{domain}, uuid.Nil, uuid.Nil, nil, nil, change); err != nil {
		t.Fatalf("could not set the sign-in methods. err: %v", err)
	}
}

// The email sign-in from the request of the agent to its tokens, against the real storage service. The
// method is turned off afterwards: the access token is refused and the refresh token still works.
func Test_PoppySignIn_email(t *testing.T) {
	const address = "jamie.rivera@example.com"

	f := newFixture(t)
	f.setMethods(t, false, true)

	b := f.authorizeAt(t, `name="email"`)
	b.submit(t, poppy.ActionSend, "email", "Jamie.Rivera@Example.com")
	b.wantScreen(t, screenCode)
	code := regSMSCode.FindString(f.bus.texts[address].text)
	b.submit(t, poppy.ActionVerify, "code", code)
	b.wantScreen(t, screenApprove)
	b.submit(t, poppy.ActionApprove)
	res := f.issued(t, f.token(t, f.agent, codeForm(b.authorizationCode(t), redirectURI, codeVerifier)))

	access, err := f.access(t, f.agent, res.AccessToken)
	if err != nil || access.SignIn == nil {
		t.Fatalf("the access token was refused. res: %+v, err: %v", access, err)
	}
	if access.SignIn.Email != address || access.SignIn.PhoneNumber != "" {
		t.Errorf("wrong sign-in. got: %+v", access.SignIn)
	}

	f.setMethods(t, true, false)
	f.wantRefused(t, f.agent, res.AccessToken)
	f.issued(t, f.refresh(t, res.RefreshToken))
}

// A configuration created with email sign-in on serves it without a source number.
func Test_PoppyCreate_email(t *testing.T) {
	f := newFixture(t)
	on := true

	p, err := newRPCClient().PoppyV1PoppyCreate(context.Background(), f.customerID, "Mail", "", "", []string{domain}, uuid.Nil, uuid.Nil, pmpoppy.SignInChange{EmailEnabled: &on})
	if err != nil {
		t.Fatalf("could not create the poppy. err: %v", err)
	}
	if !p.SignInEmailEnabled || p.SignInEnabled || p.SignInSourceNumber != "" || p.SignInDailySendLimit <= 0 {
		t.Errorf("wrong sign-in settings. got: %+v", p)
	}
	if w := p.ConvertWebhookMessage(); !w.SignInEnabled || w.SignInPhoneEnabled || !w.SignInEmailEnabled {
		t.Errorf("wrong external settings. got: %+v", w)
	}
}
