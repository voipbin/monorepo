package servicehandler

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppysession"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"
	wcsignin "monorepo/bin-webchat-manager/models/signin"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"
)

const (
	tokenPoppyPathID = "11111111-1111-4111-8111-111111111111"
	tokenIssuer      = "https://api.example.net/poppies/11111111-1111-4111-8111-111111111111"
	tokenClient      = "https://agent.example.org/client.json"
)

var (
	tokenPoppyID = uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	tokenGrantID = uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	tokenNow     = time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
)

type tokenFixture struct {
	h       *serviceHandler
	req     *requesthandler.MockRequestHandler
	session *poppysession.MockVerifier
}

func newTokenFixture(t *testing.T) *tokenFixture {
	mc := gomock.NewController(t)
	req := requesthandler.NewMockRequestHandler(mc)
	session := poppysession.NewMockVerifier(mc)
	util := utilhandler.NewMockUtilHandler(mc)
	now := tokenNow
	util.EXPECT().TimeNow().Return(&now).AnyTimes()

	return &tokenFixture{h: &serviceHandler{reqHandler: req, poppySession: session, utilHandler: util}, req: req, session: session}
}

func (f *tokenFixture) authenticated(blocked []string) {
	f.session.EXPECT().VerifyAssertion(gomock.Any(), &poppysession.AssertionInput{
		Assertion: "assertion", Issuer: tokenIssuer, Blocked: blocked,
	}).Return(tokenClient, nil)
}

func testSignIn() *poppy.SignIn {
	return &poppy.SignIn{PoppyID: tokenPoppyID, Issuer: tokenIssuer, Resources: []string{"https://example.com"}, Active: true}
}

func refreshRequest() *poppy.TokenRequest {
	return &poppy.TokenRequest{
		GrantType: "refresh_token", RefreshToken: "old-token",
		ClientAssertionType: poppy.ClientAssertionType, ClientAssertion: "assertion",
	}
}

func testGrant(expire time.Duration) *wcsignin.TokenGrant {
	end := tokenNow.Add(expire)
	return &wcsignin.TokenGrant{
		Grant: &wcsignin.Grant{
			Identity:    commonidentity.Identity{ID: tokenGrantID},
			PhoneNumber: "+155****0200",
			Scopes:      []string{"orders.read", "orders.cancel"},
			TMExpire:    &end,
		},
		RefreshToken: "new-token",
	}
}

func checkOAuth(t *testing.T, err error, code string) {
	t.Helper()
	var oe *poppy.OAuthError
	if !errors.As(err, &oe) || oe.Code != code {
		t.Errorf("Wrong error. expect: %s, got: %v", code, err)
	}
}

func storageError(reason string) error {
	return cerrors.FailedPrecondition("webchat-manager", reason, "x")
}

func Test_PoppyPublicToken_grants(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		req    func() *poppy.TokenRequest
		expect func(f *tokenFixture)
	}{
		{"authorization code", func() *poppy.TokenRequest {
			r := refreshRequest()
			r.GrantType, r.Code, r.RedirectURI, r.CodeVerifier = poppy.GrantTypeAuthorizationCode, "code", "https://agent.example.org/cb", "verifier"
			r.Scope = "ignored"
			return r
		}, func(f *tokenFixture) {
			f.req.EXPECT().WebchatV1PoppyAuthorizationCodeRedeem(ctx, tokenPoppyID, "code", tokenClient, "https://agent.example.org/cb", "verifier").Return(testGrant(24*time.Hour), nil)
		}},
		{"device code", func() *poppy.TokenRequest {
			r := refreshRequest()
			r.GrantType, r.DeviceCode = poppy.GrantTypeDeviceCode, "device"
			return r
		}, func(f *tokenFixture) {
			f.req.EXPECT().WebchatV1PoppyDeviceCodePoll(ctx, tokenPoppyID, "device", tokenClient).Return(testGrant(24*time.Hour), nil)
		}},
		{"refresh with all scopes", refreshRequest, func(f *tokenFixture) {
			f.req.EXPECT().WebchatV1PoppyRefreshTokenRotate(ctx, tokenPoppyID, "old-token", tokenClient, []string{}).Return(testGrant(24*time.Hour), nil)
		}},
		{"refresh with asked scopes and a resource", func() *poppy.TokenRequest {
			r := refreshRequest()
			r.Scope, r.Resources = " orders.read  orders.cancel ", []string{"https://example.com", "https://example.com"}
			return r
		}, func(f *tokenFixture) {
			f.req.EXPECT().WebchatV1PoppyRefreshTokenRotate(ctx, tokenPoppyID, "old-token", tokenClient, []string{"orders.read", "orders.cancel"}).Return(testGrant(24*time.Hour), nil)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTokenFixture(t)
			f.authenticated(nil)
			tt.expect(f)
			var claims map[string]any
			f.req.EXPECT().WebchatV1PoppyTokenSign(ctx, tokenPoppyID, gomock.Any()).DoAndReturn(
				func(_ context.Context, _ uuid.UUID, c map[string]any) (*wcsignin.SignedToken, error) {
					claims = c
					return &wcsignin.SignedToken{Token: "signed"}, nil
				})

			res, err := f.h.PoppyPublicToken(ctx, testSignIn(), tt.req())
			if err != nil {
				t.Fatalf("Wrong error. err: %v", err)
			}
			expect := poppy.TokenResponse{AccessToken: "signed", TokenType: "Bearer", ExpiresIn: 3600, RefreshToken: "new-token", Scope: "orders.read orders.cancel"}
			if *res != expect {
				t.Errorf("Wrong response. got: %+v", res)
			}
			if claims["aud"] != tokenIssuer || claims["sub"] != tokenGrantID.String() || claims["client_id"] != tokenClient ||
				claims["scope"] != "orders.read orders.cancel" || claims["iat"] != tokenNow.Unix() || claims["exp"] != tokenNow.Add(time.Hour).Unix() || claims["jti"] == "" {
				t.Errorf("Wrong claims. got: %v", claims)
			}
			if len(claims) != 7 {
				t.Errorf("Wrong claim set. got: %v", claims)
			}
			for _, v := range claims {
				if v == "+155****0200" {
					t.Errorf("The phone number is in the token.")
				}
			}
		})
	}
}

// The access token never lives longer than the grant.
func Test_PoppyPublicToken_grantEnd(t *testing.T) {
	ctx := context.Background()
	f := newTokenFixture(t)
	f.authenticated(nil)
	f.req.EXPECT().WebchatV1PoppyRefreshTokenRotate(ctx, tokenPoppyID, "old-token", tokenClient, []string{}).Return(testGrant(time.Minute), nil)
	f.req.EXPECT().WebchatV1PoppyTokenSign(ctx, tokenPoppyID, gomock.Any()).Return(&wcsignin.SignedToken{Token: "signed"}, nil)
	res, err := f.h.PoppyPublicToken(ctx, testSignIn(), refreshRequest())
	if err != nil || res.ExpiresIn != 60 {
		t.Errorf("Wrong result. got: %+v, err: %v", res, err)
	}

	f = newTokenFixture(t)
	f.authenticated(nil)
	f.req.EXPECT().WebchatV1PoppyRefreshTokenRotate(ctx, tokenPoppyID, "old-token", tokenClient, []string{}).Return(testGrant(500*time.Millisecond), nil)
	_, err = f.h.PoppyPublicToken(ctx, testSignIn(), refreshRequest())
	checkOAuth(t, err, "invalid_grant")
}

// Nothing is used before the request and the client are checked.
func Test_PoppyPublicToken_refusedBeforeStorage(t *testing.T) {
	tests := []struct {
		name   string
		change func(r *poppy.TokenRequest)
		code   string
	}{
		{"no grant type", func(r *poppy.TokenRequest) { r.GrantType = "" }, "invalid_request"},
		{"other grant type", func(r *poppy.TokenRequest) { r.GrantType = "password" }, "unsupported_grant_type"},
		{"no refresh token", func(r *poppy.TokenRequest) { r.RefreshToken = "" }, "invalid_request"},
		{"code without verifier", func(r *poppy.TokenRequest) {
			r.GrantType, r.Code, r.RedirectURI = poppy.GrantTypeAuthorizationCode, "c", "u"
		}, "invalid_request"},
		{"no device code", func(r *poppy.TokenRequest) { r.GrantType = poppy.GrantTypeDeviceCode }, "invalid_request"},
		{"unknown resource", func(r *poppy.TokenRequest) {
			r.Resources = []string{"https://example.com", "https://other.example.com"}
		}, "invalid_target"},
		{"no assertion", func(r *poppy.TokenRequest) { r.ClientAssertion = "" }, "invalid_client"},
		{"other assertion type", func(r *poppy.TokenRequest) { r.ClientAssertionType = "x" }, "invalid_client"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTokenFixture(t)
			r := refreshRequest()
			tt.change(r)
			_, err := f.h.PoppyPublicToken(context.Background(), testSignIn(), r)
			checkOAuth(t, err, tt.code)
		})
	}
}

// The client authentication: a refusal of the verifier is passed on, every other failure is temporary.
func Test_PoppyPublicToken_clientErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		code string
	}{
		{"refused", poppy.NewOAuthError(poppy.OAuthInvalidClient), "invalid_client"},
		{"busy", poppy.ErrBusy, "temporarily_unavailable"},
		{"cache", errors.New("redis is away"), "temporarily_unavailable"},
		{"context", context.Canceled, "temporarily_unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTokenFixture(t)
			signIn := testSignIn()
			signIn.BlockedClientIDs = []string{"https://blocked.example.org/c.json"}
			f.session.EXPECT().VerifyAssertion(gomock.Any(), &poppysession.AssertionInput{
				Assertion: "assertion", Issuer: tokenIssuer, Blocked: signIn.BlockedClientIDs,
			}).Return("", tt.err)
			_, err := f.h.PoppyPublicToken(context.Background(), signIn, refreshRequest())
			checkOAuth(t, err, tt.code)

			// revocation authenticates a blocked client too
			f.session.EXPECT().VerifyAssertion(gomock.Any(), &poppysession.AssertionInput{
				Assertion: "assertion", Issuer: tokenIssuer,
			}).Return("", tt.err)
			err = f.h.PoppyPublicRevoke(context.Background(), signIn, &poppy.RevokeRequest{
				Token: "old-token", ClientAssertionType: poppy.ClientAssertionType, ClientAssertion: "assertion",
			})
			checkOAuth(t, err, tt.code)
		})
	}
}

// Only a typed refusal of the storage says something about the grant.
func Test_PoppyPublicToken_storageErrors(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		err  error
		code string
	}{
		{"invalid grant", storageError("POPPY_INVALID_GRANT"), "invalid_grant"},
		{"invalid scope", storageError("POPPY_INVALID_SCOPE"), "invalid_scope"},
		{"invalid request", storageError("POPPY_INVALID_REQUEST"), "invalid_request"},
		{"pending", storageError("POPPY_AUTHORIZATION_PENDING"), "authorization_pending"},
		{"slow down", storageError("POPPY_SLOW_DOWN"), "slow_down"},
		{"denied", storageError("POPPY_ACCESS_DENIED"), "access_denied"},
		{"expired", storageError("POPPY_EXPIRED_TOKEN"), "expired_token"},
		{"sign-in off", storageError("POPPY_SIGN_IN_DISABLED"), "unauthorized_client"},
		{"blocked", storageError("POPPY_UNAUTHORIZED_CLIENT"), "invalid_client"},
		{"no usable key", storageError("POPPY_SIGN_IN_NOT_CONFIGURED"), "temporarily_unavailable"},
		{"unknown reason", storageError("SOMETHING"), "temporarily_unavailable"},
		{"time-out", errors.New("context deadline exceeded"), "temporarily_unavailable"},
		{"not found status without reason", requesthandler.ErrNotFound, "temporarily_unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTokenFixture(t)
			f.authenticated(nil)
			f.req.EXPECT().WebchatV1PoppyRefreshTokenRotate(ctx, tokenPoppyID, "old-token", tokenClient, []string{}).Return(nil, tt.err)
			_, err := f.h.PoppyPublicToken(ctx, testSignIn(), refreshRequest())
			checkOAuth(t, err, tt.code)
		})
	}

	t.Run("no such configuration", func(t *testing.T) {
		f := newTokenFixture(t)
		f.authenticated(nil)
		f.req.EXPECT().WebchatV1PoppyRefreshTokenRotate(ctx, tokenPoppyID, "old-token", tokenClient, []string{}).Return(nil, cerrors.NotFound("webchat-manager", "POPPY_NOT_FOUND", "x"))
		if _, err := f.h.PoppyPublicToken(ctx, testSignIn(), refreshRequest()); !errors.Is(err, serviceerrors.ErrNotFound) {
			t.Errorf("Wrong error. got: %v", err)
		}
	})

	t.Run("incomplete answer", func(t *testing.T) {
		f := newTokenFixture(t)
		f.authenticated(nil)
		f.req.EXPECT().WebchatV1PoppyRefreshTokenRotate(ctx, tokenPoppyID, "old-token", tokenClient, []string{}).Return(&wcsignin.TokenGrant{}, nil)
		_, err := f.h.PoppyPublicToken(ctx, testSignIn(), refreshRequest())
		checkOAuth(t, err, "temporarily_unavailable")
	})
}

// A rotation whose signing or answer fails is answered as temporary, and the retry with the same
// token gets tokens (the storage repeats the rotation).
func Test_PoppyPublicToken_retryAfterRotation(t *testing.T) {
	ctx := context.Background()
	timeout := errors.New("context deadline exceeded")
	rotate := func(f *tokenFixture, res *wcsignin.TokenGrant, err error) {
		f.authenticated(nil)
		f.req.EXPECT().WebchatV1PoppyRefreshTokenRotate(ctx, tokenPoppyID, "old-token", tokenClient, []string{}).Return(res, err)
	}
	sign := func(f *tokenFixture, res *wcsignin.SignedToken, err error) *gomock.Call {
		return f.req.EXPECT().WebchatV1PoppyTokenSign(ctx, tokenPoppyID, gomock.Any()).Return(res, err)
	}
	ok := &wcsignin.SignedToken{Token: "signed"}

	tests := []struct {
		name  string
		first func(f *tokenFixture)
	}{
		{"the signing fails twice", func(f *tokenFixture) {
			rotate(f, testGrant(24*time.Hour), nil)
			sign(f, nil, timeout).Times(2)
		}},
		{"the signing is refused", func(f *tokenFixture) {
			rotate(f, testGrant(24*time.Hour), nil)
			sign(f, nil, storageError("POPPY_SIGN_IN_NOT_CONFIGURED"))
		}},
		{"the rotation times out", func(f *tokenFixture) { rotate(f, nil, timeout) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTokenFixture(t)
			tt.first(f)
			_, err := f.h.PoppyPublicToken(ctx, testSignIn(), refreshRequest())
			checkOAuth(t, err, "temporarily_unavailable")

			rotate(f, testGrant(24*time.Hour), nil)
			sign(f, ok, nil)
			res, err := f.h.PoppyPublicToken(ctx, testSignIn(), refreshRequest())
			if err != nil || res.RefreshToken != "new-token" {
				t.Errorf("The retry failed. err: %v", err)
			}
		})
	}

	t.Run("the signing succeeds the second time", func(t *testing.T) {
		f := newTokenFixture(t)
		rotate(f, testGrant(24*time.Hour), nil)
		gomock.InOrder(sign(f, nil, timeout), sign(f, ok, nil))
		if res, err := f.h.PoppyPublicToken(ctx, testSignIn(), refreshRequest()); err != nil || res.AccessToken != "signed" {
			t.Errorf("Wrong result. err: %v", err)
		}
	})
	for name, signErr := range map[string]error{
		"an unavailable storage is asked again": cerrors.Unavailable("webchat-manager", "SOMETHING", "x"),
		"an internal error is asked again":      cerrors.Internal("webchat-manager", "SOMETHING", "x"),
	} {
		t.Run(name, func(t *testing.T) {
			f := newTokenFixture(t)
			rotate(f, testGrant(24*time.Hour), nil)
			gomock.InOrder(sign(f, nil, signErr), sign(f, ok, nil))
			if res, err := f.h.PoppyPublicToken(ctx, testSignIn(), refreshRequest()); err != nil || res.AccessToken != "signed" {
				t.Errorf("Wrong result. err: %v", err)
			}
		})
	}
	t.Run("an empty answer of the signing", func(t *testing.T) {
		f := newTokenFixture(t)
		rotate(f, testGrant(24*time.Hour), nil)
		sign(f, &wcsignin.SignedToken{}, nil)
		_, err := f.h.PoppyPublicToken(ctx, testSignIn(), refreshRequest())
		checkOAuth(t, err, "temporarily_unavailable")
	})
}

func Test_PoppyPublicRevoke(t *testing.T) {
	ctx := context.Background()
	req := &poppy.RevokeRequest{Token: "old-token", ClientAssertionType: poppy.ClientAssertionType, ClientAssertion: "assertion"}
	tests := []struct {
		name string
		err  error
		code string
	}{
		{"revoked or unknown", nil, ""},
		{"of another client", storageError("POPPY_INVALID_GRANT"), "invalid_grant"},
		{"storage away", errors.New("timeout"), "temporarily_unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTokenFixture(t)
			signIn := testSignIn()
			signIn.BlockedClientIDs = []string{tokenClient}
			f.authenticated(nil)
			f.req.EXPECT().WebchatV1PoppyRefreshTokenRevoke(ctx, tokenPoppyID, "old-token", tokenClient).Return(tt.err)
			err := f.h.PoppyPublicRevoke(ctx, signIn, req)
			if tt.code == "" {
				if err != nil {
					t.Errorf("Wrong error. err: %v", err)
				}
				return
			}
			checkOAuth(t, err, tt.code)
		})
	}

	f := newTokenFixture(t)
	checkOAuth(t, f.h.PoppyPublicRevoke(ctx, testSignIn(), &poppy.RevokeRequest{}), "invalid_request")
}

func Test_PoppyPublicSignIn(t *testing.T) {
	ctx := context.Background()
	key := &wcsignin.PublicKey{KID: "k1"}
	tests := []struct {
		name    string
		enabled bool
		keys    []*wcsignin.PublicKey
		keysErr error
		active  bool
		code    string
		notOK   error
	}{
		{name: "on", enabled: true, active: true},
		{name: "never on", keys: []*wcsignin.PublicKey{}},
		{name: "was on", keys: []*wcsignin.PublicKey{key}, active: true},
		{name: "keys unknown", keysErr: errors.New("timeout"), code: "temporarily_unavailable"},
		{name: "gone", keysErr: cerrors.NotFound("webchat-manager", "POPPY_NOT_FOUND", "x"), notOK: serviceerrors.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTokenFixture(t)
			state := newServingState(tokenPoppyPathID, []string{"example.com", "shop.example.com"})
			state.Poppy.ID = tokenPoppyID
			state.Poppy.SignInEnabled = tt.enabled
			state.Poppy.BlockedClientIDs = []string{tokenClient}
			f.req.EXPECT().WebchatV1PoppyPublicState(ctx, tokenPoppyID).Return(state, nil)
			if !tt.enabled {
				f.req.EXPECT().WebchatV1PoppyKeyList(ctx, tokenPoppyID).Return(tt.keys, tt.keysErr)
			}

			res, err := f.h.PoppyPublicSignIn(ctx, tokenPoppyPathID)
			switch {
			case tt.code != "":
				checkOAuth(t, err, tt.code)
			case tt.notOK != nil:
				if !errors.Is(err, tt.notOK) {
					t.Errorf("Wrong error. got: %v", err)
				}
			default:
				if err != nil || res.Active != tt.active || res.Issuer != tokenIssuer || len(res.Resources) != 2 || res.Resources[0] != "https://example.com" || len(res.BlockedClientIDs) != 1 {
					t.Errorf("Wrong result. got: %+v, err: %v", res, err)
				}
			}
		})
	}
}

func Test_PoppyPublicJWKS(t *testing.T) {
	ctx := context.Background()
	// the stored key has a private member by mistake: it is not in the answer
	stored := []*wcsignin.PublicKey{
		{KID: "new", Alg: "RS256", JWK: json.RawMessage(`{"kty":"RSA","n":"nn","e":"AQAB","d":"private","p":"private"}`)},
		{KID: "broken", JWK: json.RawMessage(`{`)},
		{KID: "ec", JWK: json.RawMessage(`{"kty":"EC","n":"x","e":"y"}`)},
		nil,
		{KID: "old", Alg: "RS256", JWK: json.RawMessage(`{"kty":"RSA","n":"oo","e":"AQAB"}`)},
	}
	tests := []struct {
		name   string
		keys   []*wcsignin.PublicKey
		expect string
	}{
		{"none", nil, `{"keys":[]}`},
		{"newest first, public members only", stored,
			`{"keys":[{"kty":"RSA","use":"sig","alg":"RS256","kid":"new","n":"nn","e":"AQAB"},{"kty":"RSA","use":"sig","alg":"RS256","kid":"old","n":"oo","e":"AQAB"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTokenFixture(t)
			state := newServingState(tokenPoppyPathID, []string{"example.com"})
			f.req.EXPECT().WebchatV1PoppyPublicState(ctx, tokenPoppyID).Return(state, nil)
			f.req.EXPECT().WebchatV1PoppyKeyList(ctx, state.Poppy.ID).Return(tt.keys, nil)
			res, err := f.h.PoppyPublicJWKS(ctx, tokenPoppyPathID)
			if err != nil {
				t.Fatalf("Wrong error. err: %v", err)
			}
			if got, _ := json.Marshal(res); string(got) != tt.expect {
				t.Errorf("Wrong key set. got: %s", got)
			}
		})
	}

	f := newTokenFixture(t)
	state := newServingState(tokenPoppyPathID, []string{"example.com"})
	f.req.EXPECT().WebchatV1PoppyPublicState(ctx, tokenPoppyID).Return(state, nil)
	f.req.EXPECT().WebchatV1PoppyKeyList(ctx, state.Poppy.ID).Return(nil, errors.New("timeout"))
	_, err := f.h.PoppyPublicJWKS(ctx, tokenPoppyPathID)
	checkOAuth(t, err, "temporarily_unavailable")

	f = newTokenFixture(t)
	f.req.EXPECT().WebchatV1PoppyPublicState(ctx, tokenPoppyID).Return(&wcpoppy.PublicState{Serving: false}, nil)
	if _, err := f.h.PoppyPublicJWKS(ctx, tokenPoppyPathID); !errors.Is(err, serviceerrors.ErrNotFound) {
		t.Errorf("Wrong error. got: %v", err)
	}
}
