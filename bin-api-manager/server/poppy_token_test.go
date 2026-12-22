package server

import (
	"net/http"
	"reflect"
	"testing"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/logtest"

	"go.uber.org/mock/gomock"
)

const poppyPublicJWKSPath = "/poppies/" + poppyPublicSlug + "/jwks.json"

func activeSignIn() *poppy.SignIn { return &poppy.SignIn{Active: true} }

func Test_PoppyPublic_GetJWKS(t *testing.T) {
	mc := gomock.NewController(t)
	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := poppyPublicEngine(mockSvc, passThrough)

	mockSvc.EXPECT().PoppyPublicJWKS(gomock.Any(), poppyPublicSlug).Return(&poppy.JWKS{Keys: []poppy.JWK{}}, nil)
	w := poppyPublicDo(r, "GET", poppyPublicJWKSPath, "", "")
	if w.Code != http.StatusOK || w.Body.String() != `{"keys":[]}` || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Wrong answer. got: %d %s", w.Code, w.Body.String())
	}

	mockSvc.EXPECT().PoppyPublicJWKS(gomock.Any(), poppyPublicSlug).Return(nil, serviceerrors.ErrNotFound)
	assertErrorResponse(t, poppyPublicDo(r, "GET", poppyPublicJWKSPath, "", ""), cerrors.StatusNotFound, "RESOURCE_NOT_FOUND")

	mockSvc.EXPECT().PoppyPublicJWKS(gomock.Any(), poppyPublicSlug).Return(nil, poppy.NewOAuthError(poppy.OAuthTemporarilyUnavailable))
	w = poppyPublicDo(r, "GET", poppyPublicJWKSPath, "", "")
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "2" || w.Body.String() != `{"error":"temporarily_unavailable"}` {
		t.Errorf("Wrong answer. got: %d %s %v", w.Code, w.Body.String(), w.Header())
	}
}

func Test_PoppyPublic_PostToken_active(t *testing.T) {
	capture := logtest.New(t)
	mc := gomock.NewController(t)
	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := poppyPublicEngine(mockSvc, passThrough)

	signIn := activeSignIn()
	mockSvc.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicSlug).Return(signIn, nil).AnyTimes()

	body := "grant_type=refresh_token&client_id=c&client_assertion_type=t&client_assertion=secret-assertion&code=secret-code" +
		"&redirect_uri=u&code_verifier=secret-verifier&device_code=secret-device&refresh_token=secret-refresh&scope=a+b" +
		"&resource=https%3A%2F%2Fa.example.com&resource=https%3A%2F%2Fb.example.com"
	var got *poppy.TokenRequest
	mockSvc.EXPECT().PoppyPublicToken(gomock.Any(), signIn, gomock.Any()).DoAndReturn(
		func(_ any, _ *poppy.SignIn, req *poppy.TokenRequest) (*poppy.TokenResponse, error) {
			got = req
			return &poppy.TokenResponse{AccessToken: "at", TokenType: "Bearer", ExpiresIn: 3600, RefreshToken: "rt", Scope: "a"}, nil
		})
	w := poppyPublicDo(r, "POST", poppyPublicToken, poppyFormType, body)

	expectBody := `{"access_token":"at","token_type":"Bearer","expires_in":3600,"refresh_token":"rt","scope":"a"}`
	if w.Code != http.StatusOK || w.Body.String() != expectBody || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Pragma") != "no-cache" {
		t.Errorf("Wrong answer. got: %d %s %v", w.Code, w.Body.String(), w.Header())
	}
	expect := &poppy.TokenRequest{
		GrantType: "refresh_token", ClientID: "c", ClientAssertionType: "t", ClientAssertion: "secret-assertion",
		Code: "secret-code", RedirectURI: "u", CodeVerifier: "secret-verifier", DeviceCode: "secret-device",
		RefreshToken: "secret-refresh", Scope: "a b", Resources: []string{"https://a.example.com", "https://b.example.com"},
	}
	if !reflect.DeepEqual(got, expect) {
		t.Errorf("Wrong request. got: %+v", got)
	}

	tests := []struct {
		err    error
		status int
		body   string
		retry  string
	}{
		{poppy.NewOAuthError(poppy.OAuthInvalidGrant), 400, `{"error":"invalid_grant"}`, ""},
		{poppy.NewOAuthError(poppy.OAuthInvalidClient), 400, `{"error":"invalid_client"}`, ""},
		{poppy.NewOAuthError(poppy.OAuthTemporarilyUnavailable), 503, `{"error":"temporarily_unavailable"}`, "2"},
	}
	for _, tt := range tests {
		mockSvc.EXPECT().PoppyPublicToken(gomock.Any(), signIn, gomock.Any()).Return(nil, tt.err)
		w := poppyPublicDo(r, "POST", poppyPublicToken, poppyFormType, body)
		if w.Code != tt.status || w.Body.String() != tt.body || w.Header().Get("Retry-After") != tt.retry ||
			w.Header().Get("Content-Type") != "application/json;charset=UTF-8" || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("Wrong answer. got: %d %s %v", w.Code, w.Body.String(), w.Header())
		}
	}

	mockSvc.EXPECT().PoppyPublicToken(gomock.Any(), signIn, gomock.Any()).Return(nil, serviceerrors.ErrNotFound)
	assertErrorResponse(t, poppyPublicDo(r, "POST", poppyPublicToken, poppyFormType, body), cerrors.StatusNotFound, "RESOURCE_NOT_FOUND")

	// a repeated parameter and a body that is not a form reach nothing
	for _, tt := range [][2]string{
		{poppyFormType, "grant_type=refresh_token&refresh_token=a&refresh_token=b"},
		{poppyFormType, "grant_type=refresh_token&client_assertion=a&client_assertion=b"},
		{"application/json", "{}"},
	} {
		w := poppyPublicDo(r, "POST", poppyPublicToken, tt[0], tt[1])
		if w.Code != http.StatusBadRequest || w.Body.String() != `{"error":"invalid_request"}` {
			t.Errorf("Wrong answer. got: %d %s", w.Code, w.Body.String())
		}
	}
	capture.AssertAbsent(t, "secret-assertion", "secret-code", "secret-verifier", "secret-device", "secret-refresh")
}

func Test_PoppyPublic_PostRevoke_active(t *testing.T) {
	capture := logtest.New(t)
	mc := gomock.NewController(t)
	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := poppyPublicEngine(mockSvc, passThrough)

	signIn := activeSignIn()
	mockSvc.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicSlug).Return(signIn, nil).AnyTimes()
	body := "token=secret-refresh&token_type_hint=refresh_token&client_id=c&client_assertion_type=t&client_assertion=secret-assertion"
	req := &poppy.RevokeRequest{Token: "secret-refresh", ClientID: "c", ClientAssertionType: "t", ClientAssertion: "secret-assertion"}

	mockSvc.EXPECT().PoppyPublicRevoke(gomock.Any(), signIn, req).Return(nil)
	w := poppyPublicDo(r, "POST", poppyPublicRevoke, poppyFormType, body)
	if w.Code != http.StatusOK || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Wrong answer. got: %d %s", w.Code, w.Body.String())
	}

	mockSvc.EXPECT().PoppyPublicRevoke(gomock.Any(), signIn, req).Return(poppy.NewOAuthError(poppy.OAuthTemporarilyUnavailable))
	w = poppyPublicDo(r, "POST", poppyPublicRevoke, poppyFormType, body)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "2" {
		t.Errorf("Wrong answer. got: %d %v", w.Code, w.Header())
	}

	for _, tt := range [][2]string{{"", ""}, {poppyFormType, "token=a&token=b"}} {
		w = poppyPublicDo(r, "POST", poppyPublicRevoke, tt[0], tt[1])
		if w.Code != http.StatusBadRequest || w.Body.String() != `{"error":"invalid_request"}` {
			t.Errorf("Wrong answer. got: %d %s", w.Code, w.Body.String())
		}
	}
	capture.AssertAbsent(t, "secret-assertion", "secret-refresh")
}

// A configuration that never had sign-in looks only at the grant type, as before.
func Test_PoppyPublic_PostToken_inactiveIgnoresOtherParameters(t *testing.T) {
	mc := gomock.NewController(t)
	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := poppyPublicEngine(mockSvc, passThrough)

	mockSvc.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicSlug).Return(&poppy.SignIn{}, nil)
	w := poppyPublicDo(r, "POST", poppyPublicToken, poppyFormType, "grant_type=refresh_token&scope=a&scope=b")
	if w.Code != http.StatusBadRequest || w.Body.String() != `{"error":"invalid_grant"}` {
		t.Errorf("Wrong answer. got: %d %s", w.Code, w.Body.String())
	}
}

// Each parameter of the token and revocation requests is given at most once (RFC 6749 3.2).
func Test_PoppyPublic_repeatedParameter(t *testing.T) {
	mc := gomock.NewController(t)
	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := poppyPublicEngine(mockSvc, passThrough)
	mockSvc.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicSlug).Return(activeSignIn(), nil).AnyTimes()

	tests := map[string][]string{
		poppyPublicToken: {
			"grant_type", "client_id", "client_assertion_type", "client_assertion", "code", "redirect_uri",
			"code_verifier", "device_code", "refresh_token", "scope",
		},
		poppyPublicRevoke: {"token", "client_id", "client_assertion_type", "client_assertion"},
	}
	for path, names := range tests {
		for _, name := range names {
			w := poppyPublicDo(r, "POST", path, poppyFormType, name+"=a&"+name+"=b")
			if w.Code != http.StatusBadRequest || w.Body.String() != `{"error":"invalid_request"}` {
				t.Errorf("Wrong answer of a repeated %s at %s. got: %d %s", name, path, w.Code, w.Body.String())
			}
		}
	}
}
