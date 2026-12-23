package poppyintegration

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/models/poppy"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonidentity "monorepo/bin-common-handler/models/identity"
)

// signInDirect runs Direct Sign-In of a new user and returns the tokens and the phone number.
func (f *fixture) signInDirect(t *testing.T) (*poppy.TokenResponse, string) {
	t.Helper()

	phone := f.phone()
	b := f.authorize(t)
	b.submit(t, poppy.ActionSend, "phone", phone)
	b.wantScreen(t, screenCode)
	b.submit(t, poppy.ActionVerify, "code", f.smsCode(t, phone))
	b.wantScreen(t, screenApprove)
	b.submit(t, poppy.ActionApprove)

	return f.issued(t, f.token(t, f.agent, codeForm(b.authorizationCode(t), redirectURI, codeVerifier))), phone
}

// admin is a customer administrator of the management API.
func (f *fixture) admin() *auth.AuthIdentity {
	return auth.NewAgentIdentity(&amagent.Agent{
		Identity:   commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: f.customerID},
		Permission: amagent.PermissionCustomerAdmin,
	})
}

func Test_PoppySignIn_direct(t *testing.T) {
	f := newFixture(t)
	phone := f.phone()

	b := f.authorize(t)
	b.submit(t, poppy.ActionSend, "phone", phone)
	b.wantScreen(t, screenCode)
	code := f.smsCode(t, phone)

	// a wrong text code gives nothing, also when the approval is sent after it
	b.submit(t, poppy.ActionVerify, "code", wrongCode(code))
	b.wantWrongCode(t)
	b.submit(t, poppy.ActionApprove)
	b.wantScreen(t, screenCode)

	b.submit(t, poppy.ActionVerify, "code", code)
	b.wantScreen(t, screenApprove)
	b.submit(t, poppy.ActionApprove)
	authCode := b.authorizationCode(t)

	// a refused exchange does not use up the code
	wantOAuthError(t, f.token(t, f.agent, codeForm(authCode, redirectURI, codeVerifier+"x")), poppy.OAuthInvalidGrant)
	wantOAuthError(t, f.token(t, f.agent, codeForm(authCode, redirectURI+"x", codeVerifier)), poppy.OAuthInvalidGrant)
	res := f.issued(t, f.token(t, f.agent, codeForm(authCode, redirectURI, codeVerifier)))

	if res.Scope != scopeCancel+" "+scopeRead && res.Scope != scopeRead+" "+scopeCancel {
		t.Errorf("wrong scope. got: %s", res.Scope)
	}
	f.wantAccepted(t, f.agent, res.AccessToken, phone, scopeCancel, scopeRead)
	if iss := tokenClaim(t, res.AccessToken, 1, "iss"); iss != issuer {
		t.Errorf("Wrong match. expect iss: %s, got: %s", issuer, iss)
	}
	if kid := tokenClaim(t, res.AccessToken, 0, "kid"); !slices.Contains(f.keyIDs(t), kid) {
		t.Errorf("the key of the access token is not published. kid: %s", kid)
	}

	// a second use of the authorization code is refused and ends the sign-in
	wantOAuthError(t, f.token(t, f.agent, codeForm(authCode, redirectURI, codeVerifier)), poppy.OAuthInvalidGrant)
	f.wantRefused(t, f.agent, res.AccessToken)
}

func Test_PoppySignIn_device(t *testing.T) {
	f := newFixture(t)
	phone := f.phone()

	device := f.deviceAuthorization(t)
	wantOAuthError(t, f.token(t, f.agent, deviceForm("unknown-device-code")), poppy.OAuthInvalidGrant)

	b := f.deviceReview(t, device)
	b.submit(t, poppy.ActionContinue)
	b.wantScreen(t, screenPhone)
	b.submit(t, poppy.ActionSend, "phone", phone)
	b.wantScreen(t, screenCode)
	code := f.smsCode(t, phone)

	// a wrong text code approves nothing
	b.submit(t, poppy.ActionVerify, "code", wrongCode(code))
	b.wantWrongCode(t)
	wantOAuthError(t, f.token(t, f.agent, deviceForm(device.DeviceCode)), poppy.OAuthAuthorizationPending)

	b.submit(t, poppy.ActionVerify, "code", code)
	b.wantScreen(t, screenDone)

	// the agent may poll again after the interval it was told
	time.Sleep(time.Duration(device.Interval) * time.Second)
	res := f.issued(t, f.token(t, f.agent, deviceForm(device.DeviceCode)))
	f.wantAccepted(t, f.agent, res.AccessToken, phone, scopeCancel, scopeRead)
	f.issued(t, f.refresh(t, res.RefreshToken))
}

func Test_PoppySignIn_deviceDeclined(t *testing.T) {
	f := newFixture(t)

	device := f.deviceAuthorization(t)
	b := f.deviceReview(t, device)
	b.submit(t, poppy.ActionDecline)
	b.wantScreen(t, screenDeclined)

	wantOAuthError(t, f.token(t, f.agent, deviceForm(device.DeviceCode)), poppy.OAuthAccessDenied)
}

func (f *fixture) deviceAuthorization(t *testing.T) *poppy.DeviceAuthorizationResponse {
	t.Helper()

	var res poppy.DeviceAuthorizationResponse
	decode(t, f.post("/device_authorization", f.agent.assertion(t, url.Values{"scope": {scopeRead + " " + scopeCancel}})), &res)
	if res.DeviceCode == "" || res.UserCode == "" || res.VerificationURI != issuer+poppy.VerificationURISuffix || res.Interval <= 0 {
		t.Fatalf("wrong device authorization. got: %+v", res)
	}

	return &res
}

// deviceReview opens the verification page and looks the user code up.
func (f *fixture) deviceReview(t *testing.T, device *poppy.DeviceAuthorizationResponse) *browser {
	t.Helper()

	b := f.browser("/device")
	b.open(t, url.Values{"user_code": {device.UserCode}})
	b.wantScreen(t, screenUserCode)
	b.submit(t, poppy.ActionLookup, "user_code", device.UserCode)
	b.wantScreen(t, screenReview)

	return b
}

func Test_PoppySignIn_refresh(t *testing.T) {
	f := newFixture(t)
	first, phone := f.signInDirect(t)
	r1 := first.RefreshToken

	// the token of another agent is refused and stays usable for its own
	wantOAuthError(t, f.token(t, f.otherAgent, refreshForm(r1)), poppy.OAuthInvalidGrant)

	second := f.issued(t, f.refresh(t, r1))
	r2 := second.RefreshToken
	if r2 == r1 || second.AccessToken == first.AccessToken {
		t.Errorf("the tokens were not replaced")
	}
	f.wantAccepted(t, f.agent, second.AccessToken, phone, scopeCancel, scopeRead)

	// the agent did not get the answer and asks again: the same successor
	if again := f.issued(t, f.refresh(t, r1)); again.RefreshToken != r2 {
		t.Errorf("a repeated rotation gave another token")
	}

	narrowForm := refreshForm(r2)
	narrowForm.Set("scope", scopeRead)
	third := f.issued(t, f.token(t, f.agent, narrowForm))
	if third.Scope != scopeRead {
		t.Errorf("wrong narrowed scope. got: %s", third.Scope)
	}
	f.wantAccepted(t, f.agent, third.AccessToken, phone, scopeRead)

	// the successor of r1 was used: a new use of r1 revokes the grant
	wantOAuthError(t, f.refresh(t, r1), poppy.OAuthInvalidGrant)
	wantOAuthError(t, f.refresh(t, third.RefreshToken), poppy.OAuthInvalidGrant)
	f.wantRefused(t, f.agent, third.AccessToken)
}

func Test_PoppySignIn_revoke(t *testing.T) {
	f := newFixture(t)
	a, phoneA := f.signInDirect(t)
	b, phoneB := f.signInDirect(t)
	f.wantAccepted(t, f.agent, a.AccessToken, phoneA, scopeCancel, scopeRead)

	res := f.post("/revoke", f.agent.assertion(t, url.Values{"token": {a.RefreshToken}}))
	if res.Code != http.StatusOK {
		t.Fatalf("could not revoke. got: %d %s", res.Code, res.Body.String())
	}

	wantOAuthError(t, f.refresh(t, a.RefreshToken), poppy.OAuthInvalidGrant)
	f.wantRefused(t, f.agent, a.AccessToken)

	// the other sign-in goes on
	f.wantAccepted(t, f.agent, b.AccessToken, phoneB, scopeCancel, scopeRead)
	f.issued(t, f.refresh(t, b.RefreshToken))
}

func Test_PoppySignIn_keyRotation(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	first, phone := f.signInDirect(t)
	oldKID := tokenClaim(t, first.AccessToken, 0, "kid")
	f.wantAccepted(t, f.agent, first.AccessToken, phone, scopeCancel, scopeRead)

	rotated, err := f.service.WebchatPoppySigningKeyRotate(ctx, f.admin(), f.poppyID, false)
	if err != nil {
		t.Fatalf("could not rotate the key. err: %v", err)
	}
	if ids := f.keyIDs(t); len(ids) != 2 || !slices.Contains(ids, oldKID) || !slices.Contains(ids, rotated.KID) {
		t.Errorf("wrong key set after the rotation. got: %v", ids)
	}
	f.wantAccepted(t, f.agent, first.AccessToken, phone, scopeCancel, scopeRead)

	second := f.issued(t, f.refresh(t, first.RefreshToken))
	if kid := tokenClaim(t, second.AccessToken, 0, "kid"); kid != rotated.KID {
		t.Errorf("the new token does not use the new key. kid: %s", kid)
	}
	f.wantAccepted(t, f.agent, second.AccessToken, phone, scopeCancel, scopeRead)

	newest, err := f.service.WebchatPoppySigningKeyRotate(ctx, f.admin(), f.poppyID, true)
	if err != nil {
		t.Fatalf("could not rotate the key. err: %v", err)
	}
	if ids := f.keyIDs(t); len(ids) != 1 || ids[0] != newest.KID {
		t.Errorf("wrong key set after revoke_previous. got: %v", ids)
	}
	f.wantRefused(t, f.agent, first.AccessToken)
	f.wantRefused(t, f.agent, second.AccessToken)

	// the sign-in itself goes on with the newest key
	third := f.issued(t, f.refresh(t, second.RefreshToken))
	f.wantAccepted(t, f.agent, third.AccessToken, phone, scopeCancel, scopeRead)
}

func Test_PoppySignIn_grantsRevoke(t *testing.T) {
	f := newFixture(t)
	a, phoneA := f.signInDirect(t)
	b, phoneB := f.signInDirect(t)
	f.wantAccepted(t, f.agent, a.AccessToken, phoneA, scopeCancel, scopeRead)
	f.wantAccepted(t, f.agent, b.AccessToken, phoneB, scopeCancel, scopeRead)

	res, err := f.service.WebchatPoppyGrantsRevoke(context.Background(), f.admin(), f.poppyID)
	if err != nil {
		t.Fatalf("could not revoke the grants. err: %v", err)
	}
	if res.Revoked != 2 {
		t.Errorf("wrong count of revoked grants. got: %d", res.Revoked)
	}

	for _, tokens := range []*poppy.TokenResponse{a, b} {
		wantOAuthError(t, f.refresh(t, tokens.RefreshToken), poppy.OAuthInvalidGrant)
		f.wantRefused(t, f.agent, tokens.AccessToken)
	}
}
