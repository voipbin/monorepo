package servicehandler

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/golang-jwt/jwt/v5"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppysession"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/sockhandler"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"
	wcsignin "monorepo/bin-webchat-manager/models/signin"
)

var testGrantID = uuid.FromStringOrNil("5cd6a3b4-9e0a-4f55-9a57-6d0b5a1f3a10")

type testIssuerKey struct {
	private *rsa.PrivateKey
	public  []*wcsignin.PublicKey
}

func newTestIssuerKey(t *testing.T) *testIssuerKey {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("could not generate the key: %v", err)
	}
	jwk, err := json.Marshal(map[string]string{
		"kty": "RSA",
		"n":   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
	})
	if err != nil {
		t.Fatalf("could not marshal the key: %v", err)
	}

	return &testIssuerKey{private: key, public: []*wcsignin.PublicKey{{KID: "kid-1", JWK: jwk}}}
}

func (k *testIssuerKey) token(t *testing.T, issuer string, expires time.Time, scope string) string {
	t.Helper()

	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": issuer, "aud": issuer, "sub": testGrantID.String(), "client_id": testPoppyClientID,
		"scope": scope, "iat": time.Now().Unix(), "exp": expires.Unix(),
	})
	tok.Header["typ"] = poppy.AccessTokenType
	tok.Header["kid"] = "kid-1"
	res, err := tok.SignedString(k.private)
	if err != nil {
		t.Fatalf("could not sign: %v", err)
	}

	return res
}

func newSignInState() *wcpoppy.PublicState {
	state := newServingState(testPoppySlug, []string{"example.com"})
	state.Poppy.SignInEnabled = true
	state.Poppy.SignInScopes = []wcpoppy.Scope{{Name: "orders:read"}, {Name: "orders:write"}}
	return state
}

func accessGrant(scopes ...string) *wcsignin.Grant {
	return &wcsignin.Grant{ClientID: testPoppyClientID, PhoneNumber: "+15550000001", Scopes: scopes}
}

func Test_PoppyConversationAccess_accessToken(t *testing.T) {
	key := newTestIssuerKey(t)
	other := newTestIssuerKey(t)
	state := newSignInState()
	expires := time.Now().Add(time.Hour).Truncate(time.Second)
	good := key.token(t, state.Issuer, expires, "orders:write orders:read voipbin:history")

	refused := func(reason string) error {
		return cerrors.NotFound(commonoutline.ServiceNameWebchatManager, reason, "refused")
	}

	tests := []struct {
		name      string
		header    string
		clientID  string
		keyErr    error
		grant     *wcsignin.Grant
		grantErr  error
		noKeyRead bool
		noGrant   bool

		code   string
		busy   bool
		scopes []string
	}{
		{name: "signs in with the scopes of the token and the grant", header: "Bearer " + good, grant: accessGrant("orders:read", "orders:write"), scopes: []string{"orders:read", "orders:write"}},
		{name: "a DPoP credential", header: "DPoP " + good, noKeyRead: true, noGrant: true, code: poppy.CodeInvalidToken},
		{name: "another issuer key", header: "Bearer " + other.token(t, state.Issuer, expires, "orders:read"), noGrant: true, code: poppy.CodeInvalidToken},
		{name: "expired", header: "Bearer " + key.token(t, state.Issuer, time.Now().Add(-time.Minute), "orders:read"), noGrant: true, code: poppy.CodeInvalidToken},
		{name: "another audience", header: "Bearer " + key.token(t, state.Issuer+"x", expires, "orders:read"), noGrant: true, code: poppy.CodeInvalidToken},
		{name: "another client than the Session", header: "Bearer " + good, clientID: "https://other.example.org/agent.json", noGrant: true, code: poppy.CodeInvalidSession},
		{name: "revoked grant", header: "Bearer " + good, grantErr: refused("POPPY_GRANT_NOT_FOUND"), code: poppy.CodeInvalidToken},
		{name: "blocked client of the grant", header: "Bearer " + good, grantErr: refused("POPPY_UNAUTHORIZED_CLIENT"), code: poppy.CodeInvalidToken},
		{name: "no scope left", header: "Bearer " + good, grantErr: refused("POPPY_INVALID_SCOPE"), code: poppy.CodeInvalidToken},
		{name: "no scope of the token is left", header: "Bearer " + good, grant: accessGrant("profile:read"), code: poppy.CodeInvalidToken},
		{name: "the grant can not be read", header: "Bearer " + good, grantErr: errors.New("rpc timeout"), busy: true},
		{name: "the keys can not be read", header: "Bearer " + good, keyErr: errors.New("rpc timeout"), noGrant: true, busy: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockSession := poppysession.NewMockVerifier(mc)
			h := &serviceHandler{reqHandler: mockReq, poppySession: mockSession}

			// a client that went away does not cancel the calls to the other services.
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			live := func(c context.Context) {
				if c.Err() != nil {
					t.Errorf("Wrong match. the call uses the request context")
				}
			}

			clientID := testPoppyClientID
			if tt.clientID != "" {
				clientID = tt.clientID
			}
			mockReq.EXPECT().WebchatV1PoppyPublicState(gomock.Any(), testPoppySlug).DoAndReturn(func(c context.Context, _ string) (*wcpoppy.PublicState, error) {
				live(c)
				return state, nil
			})
			mockSession.EXPECT().Verify(gomock.Any(), gomock.Any()).Return(&poppysession.Claims{ClientID: clientID, UserID: "user-1", SessionID: "sid-1"}, nil)
			if !tt.noKeyRead {
				mockReq.EXPECT().WebchatV1PoppyKeyList(gomock.Any(), testPoppyID).DoAndReturn(func(c context.Context, _ uuid.UUID) ([]*wcsignin.PublicKey, error) {
					live(c)
					return key.public, tt.keyErr
				})
			}
			if !tt.noGrant {
				mockReq.EXPECT().WebchatV1PoppyGrantGet(gomock.Any(), testPoppyID, testGrantID).DoAndReturn(func(c context.Context, _ uuid.UUID, _ uuid.UUID) (*wcsignin.Grant, error) {
					live(c)
					return tt.grant, tt.grantErr
				})
			}

			in := newTestSessionInput()
			in.AuthorizationCount, in.Authorization = 1, tt.header
			res, err := h.PoppyConversationAccess(ctx, testPoppySlug, in)

			switch {
			case tt.busy:
				if res != nil || !errors.Is(err, poppy.ErrBusy) {
					t.Errorf("Wrong match. expect: busy, got: %v, %v", res, err)
				}
			case tt.code != "":
				if res != nil {
					t.Errorf("Wrong match. expect: no access, got: %+v", res)
				}
				assertPoppyError(t, err, tt.code)
			default:
				if err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
				expect := &cvpoppy.SignIn{PhoneNumber: "+15550000001", Scopes: tt.scopes}
				if !reflect.DeepEqual(res.SignIn, expect) || res.GrantID != testGrantID || !res.TokenExpiry.Equal(expires) {
					t.Errorf("Wrong match. got: %+v, %v, %v", res.SignIn, res.GrantID, res.TokenExpiry)
				}
				if poppyOwner(res).SignIn != res.SignIn {
					t.Errorf("Wrong match. the owner carries no sign-in")
				}
			}
		})
	}
}

func Test_poppyConversation_signInChallenge(t *testing.T) {
	a := newTestAccess()
	a.ScopeNames = []string{"orders:read", "voipbin:history"}
	required := cvpoppy.ErrSignInRequired("orders:read removed:scope")

	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq}

	mockReq.EXPECT().ConversationV1PoppyConversationMessageCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, required)
	mockReq.EXPECT().ConversationV1PoppyConversationHandoff(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, required)
	mockReq.EXPECT().ConversationV1PoppyConversationHandoffCancel(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, required)
	mockReq.EXPECT().ConversationV1PoppyConversationClose(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, required)
	mockReq.EXPECT().ConversationV1PoppyConversationCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, required)
	mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, required).Times(3)

	ctx := context.Background()
	errs := []error{}
	_, err := h.PoppyConversationMessageCreate(ctx, a, testConversationID, "r", "h", &cvpoppy.Message{Text: "x"})
	errs = append(errs, err)
	_, err = h.PoppyConversationHandoff(ctx, a, testConversationID, "r", "h")
	errs = append(errs, err)
	_, err = h.PoppyConversationHandoffCancel(ctx, a, testConversationID, "r", "h")
	errs = append(errs, err)
	_, err = h.PoppyConversationClose(ctx, a, testConversationID, "r", "h")
	errs = append(errs, err)
	_, err = h.PoppyConversationCreate(ctx, a, "r", "h", testConversationID, "", &cvpoppy.Message{Text: "x"})
	errs = append(errs, err)
	_, err = h.PoppyConversationCreate(ctx, a, "r", "h", testConversationID, "evt_1", nil)
	errs = append(errs, err)
	_, err = h.PoppyConversationEventList(ctx, a, testConversationID, "", 0)
	errs = append(errs, err)
	errs = append(errs, h.PoppyConversationEventStream(ctx, a, testConversationID, "", &recordSink{}))

	expect := `Bearer realm="` + a.Issuer + `", scope="orders:read"`
	for i, got := range errs {
		var pe *poppy.Error
		if !errors.As(got, &pe) || pe.Status != 401 || pe.Code != "" || pe.Challenge != expect {
			t.Errorf("Wrong match. operation %d, got: %+v", i, got)
		}
	}
}

func Test_PoppyConversationEventStream_signInEnds(t *testing.T) {
	signedInAccess := func() *poppy.Access {
		a := newTestAccess()
		a.Slug = testPoppySlug
		a.GrantID = testGrantID
		a.SignIn = &cvpoppy.SignIn{PhoneNumber: "+15550000001", Scopes: []string{"orders:read"}}
		a.TokenExpiry = time.Now().Add(time.Hour)
		return a
	}
	signInOff := newSignInState()
	signInOff.Poppy.SignInEnabled = false

	tests := []struct {
		name     string
		state    *wcpoppy.PublicState
		grant    *wcsignin.Grant
		grantErr error
	}{
		{name: "revoked grant", state: newSignInState(), grantErr: errors.New("not found")},
		{name: "a scope is gone", state: newSignInState(), grant: accessGrant("orders:write")},
		{name: "sign-in turned off", state: signInOff},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockReq := newStreamHandler(mc)
			h.poppyStreamSettings.recheck = time.Nanosecond
			h.poppyStreamSettings.lifetime = 5 * time.Second

			mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), gomock.Any(), testConversationID, "", cvpoppy.EventListSizeMax).
				Return(streamList("", false, false, false), nil).Times(1)
			mockReq.EXPECT().WebchatV1PoppyPublicState(gomock.Any(), testPoppySlug).Return(tt.state, nil)
			mockReq.EXPECT().WebchatV1PoppyGrantGet(gomock.Any(), testPoppyID, testGrantID).Return(tt.grant, tt.grantErr).MaxTimes(1)

			started := time.Now()
			if err := h.PoppyConversationEventStream(context.Background(), signedInAccess(), testConversationID, "", &recordSink{}); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if time.Since(started) > 2*time.Second {
				t.Errorf("Wrong match. the stream did not end at the recheck")
			}
		})
	}

	t.Run("the token expires", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockReq := newStreamHandler(mc)
		h.poppyStreamSettings.lifetime = 5 * time.Second
		a := signedInAccess()
		a.TokenExpiry = time.Now().Add(50 * time.Millisecond)

		mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), gomock.Any(), testConversationID, "", cvpoppy.EventListSizeMax).
			Return(streamList("", false, false, false), nil).AnyTimes()

		started := time.Now()
		if err := h.PoppyConversationEventStream(context.Background(), a, testConversationID, "", &recordSink{}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if time.Since(started) > 2*time.Second {
			t.Errorf("Wrong match. the stream did not end with the token")
		}
	})
}

// poppyBreakerSock answers like the broker client: a canceled context fails the publish.
type poppyBreakerSock struct {
	sockhandler.SockHandler
}

func (poppyBreakerSock) RequestPublish(ctx context.Context, _ string, _ *sock.Request) (*sock.Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &sock.Response{StatusCode: 200, DataType: requesthandler.ContentTypeJSON, Data: []byte(`{}`)}, nil
}

var (
	poppyBreakerOnce sync.Once
	poppyBreakerReq  requesthandler.RequestHandler
)

// requests of clients that went away must not open the circuit breaker of conversation-manager, which
// would refuse every later call of this process.
func Test_PoppyConversation_canceledRequestsKeepTheBreakerClosed(t *testing.T) {
	poppyBreakerOnce.Do(func() {
		poppyBreakerReq = requesthandler.NewRequestHandler(poppyBreakerSock{}, commonoutline.ServiceName("api-manager-poppy-breaker"))
	})
	h := &serviceHandler{reqHandler: poppyBreakerReq}
	a := newTestAccess()

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for range 10 {
		_, _ = h.PoppyConversationEventList(canceled, a, testConversationID, "", 0)
		_, _ = h.PoppyConversationHandoff(canceled, a, testConversationID, "r", "h")
		_, _ = h.PoppyConversationMessageCreate(canceled, a, testConversationID, "r", "h", &cvpoppy.Message{Text: "x"})
	}

	if _, err := h.PoppyConversationEventList(context.Background(), a, testConversationID, "", 0); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}
