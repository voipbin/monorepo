package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppymetrics/metricstest"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"

	"github.com/gin-gonic/gin"
	"go.uber.org/mock/gomock"
)

// expectGrowth checks how much each metric grew while do ran.
func expectGrowth(t *testing.T, name string, want map[string]float64, labels func(key string) map[string]string, do func()) {
	t.Helper()
	deltas := map[string]func() float64{}
	for key := range want {
		deltas[key] = metricstest.Delta(t, name, labels(key))
	}
	do()
	for key, delta := range deltas {
		if got := delta(); got != want[key] {
			t.Errorf("Wrong match. %s %s: expect: %v, got: %v", name, key, want[key], got)
		}
	}
}

func Test_PoppyMetrics_pages(t *testing.T) {
	const name = "api_manager_poppy_sign_in_page_total"
	labels := func(key string) map[string]string {
		v := strings.Split(key, "/")
		return map[string]string{"mode": v[0], "screen": v[1], "error": v[2], "note": v[3]}
	}
	get := func(path string) func(app http.Handler) {
		return func(app http.Handler) {
			app.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
		}
	}

	t.Run("a page with an error and a note", func(t *testing.T) {
		app, mock := newPoppyPageRouter(t)
		page := samplePoppyPage(poppy.ScreenCode)
		page.Error, page.Note = poppy.PageErrorWrongCode, poppy.PageNoteTryAgain
		mock.EXPECT().PoppyAuthorizeStart(gomock.Any(), "shop", gomock.Any(), gomock.Any()).Return(page, nil)
		expectGrowth(t, name, map[string]float64{"direct/code/wrong_code/try_again": 1}, labels, func() { get("/poppies/shop/authorize")(app) })
	})

	t.Run("a device page", func(t *testing.T) {
		app, mock := newPoppyPageRouter(t)
		mock.EXPECT().PoppyDeviceStart(gomock.Any(), "shop", gomock.Any(), "").Return(samplePoppyPage(poppy.ScreenUserCode), nil)
		expectGrowth(t, name, map[string]float64{"device/user_code/none/none": 1}, labels, func() { get("/poppies/shop/device")(app) })
	})

	t.Run("a failure before the page", func(t *testing.T) {
		app, mock := newPoppyPageRouter(t)
		mock.EXPECT().PoppyDeviceStart(gomock.Any(), "shop", gomock.Any(), "").Return(nil, errors.New("down"))
		expectGrowth(t, name, map[string]float64{"device/error/none/none": 1}, labels, func() { get("/poppies/shop/device")(app) })
	})

	t.Run("an unknown poppy is not counted", func(t *testing.T) {
		app, mock := newPoppyPageRouter(t)
		mock.EXPECT().PoppyDeviceStart(gomock.Any(), "shop", gomock.Any(), "").Return(nil, serviceerrors.ErrNotFound)
		expectGrowth(t, name, map[string]float64{"device/error/none/none": 0}, labels, func() { get("/poppies/shop/device")(app) })
	})
}

func Test_PoppyMetrics_token(t *testing.T) {
	const name = "api_manager_poppy_token_total"
	labels := func(key string) map[string]string {
		v := strings.Split(key, "/")
		return map[string]string{"grant_type": v[0], "result": v[1]}
	}
	refresh := "grant_type=refresh_token&refresh_token=r"
	ok := &poppy.TokenResponse{AccessToken: "at"}

	tests := []struct {
		name      string
		body      string
		signIn    *poppy.SignIn
		signInErr error
		res       *poppy.TokenResponse
		err       error
		expect    string
		count     float64
	}{
		{"issued refresh", refresh, activeSignIn(), nil, ok, nil, "refresh_token/issued", 1},
		{"issued code", "grant_type=authorization_code", activeSignIn(), nil, ok, nil, "authorization_code/issued", 1},
		{"the device code urn", "grant_type=" + poppy.GrantTypeDeviceCode, activeSignIn(), nil, nil, poppy.NewOAuthError(poppy.OAuthAuthorizationPending), "device_code/authorization_pending", 1},
		{"an unknown grant type", "grant_type=anything", activeSignIn(), nil, nil, poppy.NewOAuthError(poppy.OAuthUnsupportedGrantType), "other/unsupported_grant_type", 1},
		{"sign-in never on", "grant_type=refresh_token", &poppy.SignIn{}, nil, nil, nil, "refresh_token/invalid_grant", 1},
		{"a malformed form", "grant_type=a&grant_type=b", activeSignIn(), nil, nil, nil, "other/invalid_request", 1},
		{"another error", refresh, activeSignIn(), nil, nil, errors.New("down"), "refresh_token/error", 1},
		{"the storage can not be read", refresh, nil, poppy.NewOAuthError(poppy.OAuthTemporarilyUnavailable), nil, nil, "other/temporarily_unavailable", 1},
		{"an unknown poppy is not counted", refresh, nil, serviceerrors.ErrNotFound, nil, nil, "other/error", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockSvc := servicehandler.NewMockServiceHandler(mc)
			r := poppyPublicEngine(mockSvc, passThrough)

			mockSvc.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicID).Return(tt.signIn, tt.signInErr)
			if tt.res != nil || tt.err != nil {
				mockSvc.EXPECT().PoppyPublicToken(gomock.Any(), tt.signIn, gomock.Any()).Return(tt.res, tt.err)
			}
			expectGrowth(t, name, map[string]float64{tt.expect: tt.count}, labels, func() {
				poppyPublicDo(r, "POST", poppyPublicToken, poppyFormType, tt.body)
			})
		})
	}
}

func Test_PoppyMetrics_deviceAuthorization(t *testing.T) {
	const name = "api_manager_poppy_device_authorization_total"
	labels := func(key string) map[string]string { return map[string]string{"result": key} }

	for _, tt := range []struct {
		name        string
		contentType string
		res         *poppy.DeviceAuthorizationResponse
		err         error
		call        bool
		expect      string
	}{
		{"issued", poppyFormType, &poppy.DeviceAuthorizationResponse{}, nil, true, "issued"},
		{"the client is refused", poppyFormType, nil, poppy.NewOAuthError(poppy.OAuthInvalidClient), true, "invalid_client"},
		{"a limit", poppyFormType, nil, poppy.NewOAuthRateLimited(0), true, "rate_limited"},
		{"a malformed form", "text/plain", nil, nil, false, "invalid_request"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, mock := newPoppyPageRouter(t)
			if tt.call {
				mock.EXPECT().PoppyDeviceAuthorization(gomock.Any(), "shop", gomock.Any()).Return(tt.res, tt.err)
			}
			expectGrowth(t, name, map[string]float64{tt.expect: 1}, labels, func() {
				req := httptest.NewRequest(http.MethodPost, "/poppies/shop/device_authorization", strings.NewReader("client_id=c"))
				req.Header.Set("Content-Type", tt.contentType)
				app.ServeHTTP(httptest.NewRecorder(), req)
			})
		})
	}
}

func Test_PoppyMetrics_requestAuth(t *testing.T) {
	const name = "api_manager_poppy_request_auth_total"
	labels := func(key string) map[string]string { return map[string]string{"result": key} }

	for _, tt := range []struct {
		name   string
		err    error
		expect string
		count  float64
	}{
		{"ok", nil, "ok", 1},
		{"invalid session", poppy.NewError(poppy.CodeInvalidSession), "invalid_session", 1},
		{"invalid token", poppy.NewError(poppy.CodeInvalidToken), "invalid_token", 1},
		{"busy", poppy.ErrBusy, "busy", 1},
		{"another error", errors.New("down"), "error", 1},
		{"an unknown poppy is not counted", serviceerrors.ErrNotFound, "error", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockSvc := servicehandler.NewMockServiceHandler(mc)
			h := NewPoppyPublicServer(mockSvc)

			var access *poppy.Access
			if tt.err == nil {
				access = &poppy.Access{}
			}
			mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), "shop", gomock.Any()).Return(access, tt.err)
			expectGrowth(t, name, map[string]float64{tt.expect: tt.count}, labels, func() {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
				_, err := h.poppyAccess(c, "shop", &poppy.SessionInput{})
				if !errors.Is(err, tt.err) {
					t.Errorf("Wrong match. err: %v", err)
				}
			})
		})
	}
}

// the two call sites of the check go through the counting helper
func Test_PoppyMetrics_requestAuthRoutes(t *testing.T) {
	const name = "api_manager_poppy_request_auth_total"
	labels := func(key string) map[string]string { return map[string]string{"result": key} }

	for _, tt := range []struct{ method, path string }{
		{http.MethodGet, "/poppies/shop/conversations/x/events"},
		{http.MethodPost, "/poppies/shop/conversations"},
	} {
		mc := gomock.NewController(t)
		mockSvc := servicehandler.NewMockServiceHandler(mc)
		r := convEngine(mockSvc, passThrough)
		mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), "shop", gomock.Any()).
			DoAndReturn(func(context.Context, string, *poppy.SessionInput) (*poppy.Access, error) {
				return nil, poppy.NewError(poppy.CodeInvalidSession)
			})
		expectGrowth(t, name, map[string]float64{"invalid_session": 1}, labels, func() {
			convDo(r, tt.method, tt.path, "", nil)
		})
	}
}
