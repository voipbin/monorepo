package signinhandler

import (
	"context"
	"testing"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/models/signin"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

// A code or token of one configuration or client is worth nothing for another one, and the
// attempt changes nothing.
func Test_isolation(t *testing.T) {
	a, b := newFixture(t), newFixture(t)
	ctx := context.Background()
	const otherClient = "https://other.example.org/client.json"

	code := a.code(t)
	_, err := b.redeem(code.Code)
	checkReason(t, err, "POPPY_INVALID_GRANT")

	token, err := a.redeem(code.Code)
	if err != nil {
		t.Fatalf("could not redeem. err: %v", err)
	}
	_, err = b.redeem(code.Code)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	_, err = b.rotate(token.RefreshToken)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	_, err = a.signin.RefreshTokenRotate(ctx, a.poppy.ID, token.RefreshToken, otherClient, nil)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	checkReason(t, b.signin.RefreshTokenRevoke(ctx, b.poppy.ID, token.RefreshToken, testClient), "POPPY_INVALID_GRANT")
	_, err = b.signin.GrantGet(ctx, b.poppy.ID, token.Grant.ID)
	checkReason(t, err, "POPPY_GRANT_NOT_FOUND")
	if _, err := a.rotate(token.RefreshToken); err != nil {
		t.Errorf("The refused attempts changed the grant. err: %v", err)
	}

	d, err := a.signin.DeviceCodeCreate(ctx, a.poppy.ID, testClient, []string{"orders.read"})
	if err != nil {
		t.Fatalf("could not create. err: %v", err)
	}
	_, err = b.signin.DeviceCodeLookup(ctx, b.poppy.ID, d.UserCode)
	checkReason(t, err, "POPPY_USER_CODE_NOT_FOUND")
	_, err = b.signin.DeviceCodeApprove(ctx, b.poppy.ID, d.UserCode, testPhone, []string{"orders.read"})
	checkReason(t, err, "POPPY_USER_CODE_NOT_FOUND")
	if _, err := a.signin.DeviceCodeApprove(ctx, a.poppy.ID, d.UserCode, testPhone, []string{"orders.read"}); err != nil {
		t.Fatalf("could not approve. err: %v", err)
	}
	_, err = b.signin.DeviceCodePoll(ctx, b.poppy.ID, d.DeviceCode, testClient)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	_, err = a.signin.DeviceCodePoll(ctx, a.poppy.ID, d.DeviceCode, otherClient)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	if _, err := a.signin.DeviceCodePoll(ctx, a.poppy.ID, d.DeviceCode, testClient); err != nil {
		t.Errorf("The refused attempts consumed the code. err: %v", err)
	}
}

// An approval is a new sign-in: it is refused when sign-in is off or the client is blocked.
func Test_approveRefused(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d, err := f.signin.DeviceCodeCreate(ctx, f.poppy.ID, testClient, []string{"orders.read"})
	if err != nil {
		t.Fatalf("could not create. err: %v", err)
	}
	approve := func() error {
		_, err := f.signin.DeviceCodeApprove(ctx, f.poppy.ID, d.UserCode, testPhone, []string{"orders.read"})
		return err
	}

	off, on := false, true
	f.update(t, poppy.SignInChange{Enabled: &off})
	checkReason(t, approve(), "POPPY_SIGN_IN_DISABLED")
	f.update(t, poppy.SignInChange{Enabled: &on})

	blocked := []string{testClient}
	if _, err := f.poppies.Update(ctx, f.poppy.CustomerID, f.poppy.ID, "Acme", "", "", nil, f.poppy.SessionFlowID, f.poppy.MessageFlowID, nil, &blocked, poppy.SignInChange{}); err != nil {
		t.Fatalf("could not block. err: %v", err)
	}
	checkReason(t, approve(), "POPPY_UNAUTHORIZED_CLIENT")
}

// The writes hold the single use rules by themselves, also when a concurrent request got past the
// reads before them.
func Test_writeGuards(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	token := f.token(t)
	rt, err := f.db.SigninRefreshTokenGet(ctx, hash(token.RefreshToken))
	if err != nil {
		t.Fatalf("could not get. err: %v", err)
	}
	exchange := func(secret string) dbhandler.SigninExchangeResult {
		t.Helper()
		expire := token.Grant.TMExpire
		res, err := f.db.SigninExchange(ctx, &dbhandler.SigninExchange{
			GrantID:          rt.GrantID,
			RefreshTokenHash: rt.TokenHash,
			Token:            &signin.RefreshToken{TokenHash: hash(secret), GrantID: rt.GrantID, TMExpire: expire},
		})
		if err != nil {
			t.Fatalf("could not exchange. err: %v", err)
		}
		return res
	}
	if res := exchange("first"); res != dbhandler.SigninExchangeDone {
		t.Errorf("Wrong result. got: %v", res)
	}
	if res := exchange("second"); res != dbhandler.SigninExchangeReused {
		t.Errorf("A used token was exchanged again. got: %v", res)
	}
	if g, _ := f.db.SigninGrantGet(ctx, rt.GrantID); g == nil || g.TMRevoke == nil {
		t.Errorf("The re-use did not revoke the grant. got: %+v", g)
	}
	if res := exchange("third"); res != dbhandler.SigninExchangeUnavailable {
		t.Errorf("A revoked grant was exchanged. got: %v", res)
	}
	for _, secret := range []string{"second", "third"} {
		if _, err := f.db.SigninRefreshTokenGet(ctx, hash(secret)); err == nil {
			t.Errorf("A refused exchange stored a token: %s", secret)
		}
	}

	// an authorization code and an approved device code are used once too
	issued := f.code(t)
	code, _ := f.db.SigninAuthorizationCodeGet(ctx, hash(issued.Code))
	if _, err := f.redeem(issued.Code); err != nil {
		t.Fatalf("could not redeem. err: %v", err)
	}
	res, err := f.db.SigninExchange(ctx, &dbhandler.SigninExchange{
		GrantID:               code.GrantID,
		AuthorizationCodeHash: code.CodeHash,
		Token:                 &signin.RefreshToken{TokenHash: hash("fourth"), GrantID: code.GrantID, TMExpire: token.Grant.TMExpire},
	})
	if err != nil || res != dbhandler.SigninExchangeReused {
		t.Errorf("A used code was exchanged again. got: %v, err: %v", res, err)
	}

	// an approval after the expiry stores nothing
	d, _ := f.signin.DeviceCodeCreate(ctx, f.poppy.ID, testClient, []string{"orders.read"})
	expire(t, "webchat_poppy_device_codes", "device_code_hash", hash(d.DeviceCode))
	g := &signin.Grant{PhoneNumber: testPhone, Scopes: []string{"orders.read"}, TMExpire: token.Grant.TMExpire}
	g.ID = f.poppy.ID
	approved, err := f.db.SigninDeviceCodeApprove(ctx, hash(d.DeviceCode), g)
	if err != nil || approved {
		t.Errorf("An expired code was approved. got: %v, err: %v", approved, err)
	}
	if _, err := f.db.SigninGrantGet(ctx, g.ID); err == nil {
		t.Errorf("A grant was stored.")
	}
}

// A conditional settings write applies only to the row it read.
func Test_conditionalWrite(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	base := f.poppy.TMUpdate
	limit := 7
	f.update(t, poppy.SignInChange{DailySendLimit: &limit})

	written, err := f.db.PoppyUpdateIfUnchanged(ctx, f.poppy.ID, base, map[poppy.Field]any{poppy.FieldSignInSourceNumber: ""})
	if err != nil || written {
		t.Errorf("A stale write was applied. got: %v, err: %v", written, err)
	}
	if p, _ := f.db.PoppyGetFresh(ctx, f.poppy.ID); p.SignInSourceNumber != testNumber {
		t.Errorf("Wrong number. got: %q", p.SignInSourceNumber)
	}
}
