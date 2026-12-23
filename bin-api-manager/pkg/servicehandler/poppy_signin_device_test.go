package servicehandler

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppysession"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cerrors "monorepo/bin-common-handler/models/errors"
	wcsignin "monorepo/bin-webchat-manager/models/signin"
)

func (f *siFixture) pending() *wcsignin.DeviceRequest {
	expire := f.now.Add(10 * time.Minute)

	return &wcsignin.DeviceRequest{
		ClientID: siClient,
		Scopes:   []string{"orders:read", "gone"},
		Status:   wcsignin.DeviceCodeStatusPending,
		TMExpire: &expire,
	}
}

func (f *siFixture) deviceStart() *poppy.Page {
	f.t.Helper()
	res, err := f.h.PoppyDeviceStart(context.Background(), siPoppyPathID, f.caller, "ktrm-wbhz")
	if err != nil {
		f.t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	return res
}

// toDeviceCode goes to the page with the code field of a Device flow.
func (f *siFixture) toDeviceCode() *poppy.Page {
	f.t.Helper()
	f.req.EXPECT().WebchatV1PoppyDeviceCodeLookup(gomock.Any(), f.poppy.ID, "ktrm-wbhz").Return(f.pending(), nil)

	page := f.step(f.deviceStart(), poppy.ActionLookup, "ktrm-wbhz")
	f.screen(page, poppy.ScreenReview)
	page = f.step(page, poppy.ActionContinue, "")
	f.screen(page, poppy.ScreenPhone)
	page = f.step(page, poppy.ActionSend, siPhone)
	f.screen(page, poppy.ScreenCode)

	return page
}

func (f *siFixture) expectApprove(res *wcsignin.DeviceRequest, err error) *gomock.Call {
	return f.req.EXPECT().WebchatV1PoppyDeviceCodeApprove(gomock.Any(), f.poppy.ID, siUserCode, siPhone, []string{"orders:read"}).Return(res, err)
}

func Test_PoppySignIn_device(t *testing.T) {
	f := newSIFixture(t)

	start := f.deviceStart()
	f.screen(start, poppy.ScreenUserCode)
	if !start.Device || start.UserCode != "ktrm-wbhz" || start.FlowID != "" || start.CSRF == "" {
		t.Errorf("Wrong match. got: %+v", start)
	}

	page := f.toDeviceCode()
	// only the requested permissions that are configured
	if page.UserCode != siUserCode || len(page.Scopes) != 1 || page.ReturnURL != "" {
		t.Errorf("Wrong match. got: %+v", page)
	}

	f.expectApprove(&wcsignin.DeviceRequest{}, nil).Times(1)
	done := f.step(page, poppy.ActionVerify, f.lastCode())
	f.screen(done, poppy.ScreenDone)
	if done.ReturnURL != "" || done.AutoReturn {
		t.Errorf("Wrong match. got: %+v", done)
	}
	f.screen(f.step(page, poppy.ActionVerify, f.lastCode()), poppy.ScreenDone)
}

func Test_PoppySignIn_deviceWrongCodeDoesNotApprove(t *testing.T) {
	f := newSIFixture(t)
	page := f.toDeviceCode()
	f.screen(f.step(page, poppy.ActionVerify, f.wrongCode()), poppy.ScreenCode)
	// there is no approve action on the Device pages
	f.screen(f.step(page, poppy.ActionApprove, ""), poppy.ScreenCode)
}

func Test_PoppySignIn_deviceLookup(t *testing.T) {
	tests := []struct {
		name   string
		status wcsignin.DeviceCodeStatus
		err    error
		screen poppy.Screen
		error  poppy.PageError
	}{
		{"unknown", "", cerrors.NotFound("webchat-manager", "POPPY_USER_CODE_NOT_FOUND", "no"), poppy.ScreenUserCode, poppy.PageErrorUnknownUserCode},
		{"used", wcsignin.DeviceCodeStatusConsumed, nil, poppy.ScreenAlreadyUsed, ""},
		{"blocked", "", cerrors.PermissionDenied("webchat-manager", "POPPY_UNAUTHORIZED_CLIENT", "no"), poppy.ScreenAgentBlocked, ""},
		{"off", "", cerrors.FailedPrecondition("webchat-manager", "POPPY_SIGN_IN_DISABLED", "no"), poppy.ScreenSignInOff, ""},
		{"timeout", "", errors.New("timeout"), poppy.ScreenTryAgain, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSIFixture(t)
			var res *wcsignin.DeviceRequest
			if tt.err == nil {
				res = f.pending()
				res.Status = tt.status
			}
			f.req.EXPECT().WebchatV1PoppyDeviceCodeLookup(gomock.Any(), gomock.Any(), siUserCode).Return(res, tt.err)

			page := f.step(f.deviceStart(), poppy.ActionLookup, siUserCode)
			f.screen(page, tt.screen)
			if page.Error != tt.error || page.FlowID != "" {
				t.Errorf("Wrong match. got: %+v", page)
			}
		})
	}
}

func Test_PoppySignIn_deviceUserCodeLimit(t *testing.T) {
	f := newSIFixture(t)
	f.req.EXPECT().WebchatV1PoppyDeviceCodeLookup(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil, cerrors.NotFound("webchat-manager", "POPPY_USER_CODE_NOT_FOUND", "no")).Times(30)
	start := f.deviceStart()
	for range 30 {
		f.screen(f.step(start, poppy.ActionLookup, siUserCode), poppy.ScreenUserCode)
	}
	res := f.step(start, poppy.ActionLookup, siUserCode)
	f.screen(res, poppy.ScreenUserCode)
	if res.Error != poppy.PageErrorTooManyRequests || res.Wait <= 0 {
		t.Errorf("Wrong match. got: %+v", res)
	}
}

func Test_PoppySignIn_deviceApproveAnswers(t *testing.T) {
	notFound := cerrors.NotFound("webchat-manager", "POPPY_USER_CODE_NOT_FOUND", "no")

	tests := []struct {
		name   string
		err    error
		screen poppy.Screen
	}{
		{"gone", notFound, poppy.ScreenRequestExpired},
		{"blocked", cerrors.PermissionDenied("webchat-manager", "POPPY_UNAUTHORIZED_CLIENT", "no"), poppy.ScreenAgentBlocked},
		{"off", cerrors.FailedPrecondition("webchat-manager", "POPPY_SIGN_IN_DISABLED", "no"), poppy.ScreenSignInOff},
		{"scope", cerrors.InvalidArgument("webchat-manager", "POPPY_INVALID_SCOPE", "no"), poppy.ScreenRequestChanged},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSIFixture(t)
			page := f.toDeviceCode()
			f.expectApprove(nil, tt.err)
			res := f.step(page, poppy.ActionVerify, f.lastCode())
			f.screen(res, tt.screen)
			if res.ReturnURL != "" {
				t.Errorf("Wrong match. the Device pages have no way back: %s", res.ReturnURL)
			}
		})
	}
}

func Test_PoppySignIn_deviceUnansweredApproval(t *testing.T) {
	notFound := cerrors.NotFound("webchat-manager", "POPPY_USER_CODE_NOT_FOUND", "no")

	tests := []struct {
		name   string
		action string
		status wcsignin.DeviceCodeStatus
		screen poppy.Screen
	}{
		{"approved", poppy.ActionVerify, wcsignin.DeviceCodeStatusApproved, poppy.ScreenDone},
		{"consumed", poppy.ActionVerify, wcsignin.DeviceCodeStatusConsumed, poppy.ScreenDone},
		{"denied elsewhere", poppy.ActionVerify, wcsignin.DeviceCodeStatusDenied, poppy.ScreenAlreadyUsed},
		{"decline after it", poppy.ActionDecline, wcsignin.DeviceCodeStatusApproved, poppy.ScreenDone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSIFixture(t)
			page := f.toDeviceCode()

			f.expectApprove(nil, errors.New("timeout"))
			res := f.step(page, poppy.ActionVerify, f.lastCode())
			f.screen(res, poppy.ScreenCode)
			if res.Note != poppy.PageNoteTryAgain {
				t.Errorf("Wrong match. note: %s", res.Note)
			}

			if tt.action == poppy.ActionVerify {
				f.expectApprove(nil, notFound)
			} else {
				f.req.EXPECT().WebchatV1PoppyDeviceCodeDeny(gomock.Any(), f.poppy.ID, siUserCode).Return(nil, notFound)
			}
			request := f.pending()
			request.Status = tt.status
			f.req.EXPECT().WebchatV1PoppyDeviceCodeLookup(gomock.Any(), f.poppy.ID, siUserCode).Return(request, nil)

			f.screen(f.step(page, tt.action, f.lastCode()), tt.screen)
		})
	}
}

func Test_PoppySignIn_deviceLeaseRanOut(t *testing.T) {
	f := newSIFixture(t)
	page := f.toDeviceCode()

	// an instance that stopped in the middle of an approval
	flow, err := f.h.cacheHandler.PoppyFlowGet(context.Background(), poppyHash(page.FlowID))
	if err != nil || flow == nil {
		t.Fatalf("Wrong match. flow: %v, %v", flow, err)
	}
	flow.Step = poppy.FlowStepApproving
	flow.ApprovingUntil = f.now.Add(10 * time.Second)
	if ok, errSwap := f.h.cacheHandler.PoppyFlowSwap(context.Background(), poppyHash(page.FlowID), flow); !ok {
		t.Fatalf("Wrong match. swap: %v", errSwap)
	}
	f.advance(11 * time.Second)

	f.expectApprove(&wcsignin.DeviceRequest{}, nil)
	f.screen(f.step(page, poppy.ActionVerify, f.lastCode()), poppy.ScreenDone)
}

func Test_PoppySignIn_deviceDecline(t *testing.T) {
	f := newSIFixture(t)
	page := f.toDeviceCode()

	f.req.EXPECT().WebchatV1PoppyDeviceCodeDeny(gomock.Any(), f.poppy.ID, siUserCode).Return(nil, errors.New("timeout"))
	res := f.step(page, poppy.ActionDecline, "")
	f.screen(res, poppy.ScreenCode)
	if res.Note != poppy.PageNoteTryAgain {
		t.Errorf("Wrong match. note: %s", res.Note)
	}

	f.req.EXPECT().WebchatV1PoppyDeviceCodeDeny(gomock.Any(), f.poppy.ID, siUserCode).Return(&wcsignin.DeviceRequest{}, nil)
	f.screen(f.step(page, poppy.ActionDecline, ""), poppy.ScreenDeclined)
	f.screen(f.step(page, poppy.ActionVerify, f.lastCode()), poppy.ScreenDeclined)
}

func Test_PoppyDeviceAuthorization(t *testing.T) {
	request := func() *poppy.DeviceAuthorizationRequest {
		return &poppy.DeviceAuthorizationRequest{
			ClientAssertionType: poppy.ClientAssertionType,
			ClientAssertion:     "assertion",
			Scope:               "orders:read",
		}
	}
	authenticated := func(f *siFixture) {
		f.session.EXPECT().VerifyAssertion(gomock.Any(), &poppysession.AssertionInput{
			Assertion: "assertion", Issuer: siIssuer, Blocked: []string{},
		}).Return(siClient, nil)
	}

	t.Run("ok", func(t *testing.T) {
		f := newSIFixture(t)
		authenticated(f)
		f.req.EXPECT().WebchatV1PoppyDeviceCodeCreate(gomock.Any(), f.poppy.ID, siClient, []string{"orders:read"}).
			Return(&wcsignin.DeviceAuthorization{DeviceCode: "dc", UserCode: siUserCode, ExpiresIn: 600, Interval: 5}, nil)

		res, err := f.h.PoppyDeviceAuthorization(context.Background(), siPoppyPathID, request())
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if res.DeviceCode != "dc" || res.VerificationURI != siIssuer+"/device" ||
			res.VerificationURIComplete != siIssuer+"/device?user_code="+siUserCode || res.ExpiresIn != 600 || res.Interval != 5 {
			t.Errorf("Wrong match. got: %+v", res)
		}
	})

	tests := []struct {
		name   string
		change func(*siFixture, *poppy.DeviceAuthorizationRequest)
		code   string
	}{
		{"sign-in off", func(f *siFixture, _ *poppy.DeviceAuthorizationRequest) { f.poppy.SignInEnabled = false }, "unauthorized_client"},
		{"no assertion", func(_ *siFixture, r *poppy.DeviceAuthorizationRequest) { r.ClientAssertion = "" }, "invalid_client"},
		{"bad scope", func(f *siFixture, r *poppy.DeviceAuthorizationRequest) { authenticated(f); r.Scope = "admin" }, "invalid_scope"},
		{"no scope", func(f *siFixture, r *poppy.DeviceAuthorizationRequest) { authenticated(f); r.Scope = "" }, "invalid_scope"},
		{"resource", func(f *siFixture, r *poppy.DeviceAuthorizationRequest) {
			authenticated(f)
			r.Resources = []string{"https://evil.example"}
		}, "invalid_target"},
		{"long client id", func(f *siFixture, _ *poppy.DeviceAuthorizationRequest) {
			f.session.EXPECT().VerifyAssertion(gomock.Any(), gomock.Any()).Return("https://agent.example/"+strings.Repeat("a", 600), nil)
		}, "invalid_client"},
		{"storage down", func(f *siFixture, _ *poppy.DeviceAuthorizationRequest) {
			authenticated(f)
			f.req.EXPECT().WebchatV1PoppyDeviceCodeCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("timeout"))
		}, "temporarily_unavailable"},
		{"redis down", func(f *siFixture, _ *poppy.DeviceAuthorizationRequest) { authenticated(f); f.redis.SetError("down") }, "temporarily_unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSIFixture(t)
			req := request()
			tt.change(f, req)
			_, err := f.h.PoppyDeviceAuthorization(context.Background(), siPoppyPathID, req)
			var oe *poppy.OAuthError
			if !errors.As(err, &oe) || oe.Code != tt.code {
				t.Errorf("Wrong match. expect: %s, got: %v", tt.code, err)
			}
		})
	}
}

func Test_PoppyPublicMetadataGet_signIn(t *testing.T) {
	tests := []struct {
		name    string
		enabled bool
		keys    []*wcsignin.PublicKey
		err     error
		grants  int
	}{
		{"on", true, []*wcsignin.PublicKey{{KID: "k"}}, nil, 3},
		{"no signing key", true, nil, nil, 1},
		{"off", false, nil, nil, 1},
		{"key list fails", true, nil, serviceerrors.ErrNotFound, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSIFixture(t)
			f.poppy.SignInEnabled = tt.enabled
			if tt.enabled {
				f.req.EXPECT().WebchatV1PoppyKeyList(gomock.Any(), f.poppy.ID).Return(tt.keys, tt.err)
			}

			res, err := f.h.PoppyPublicMetadataGet(context.Background(), siPoppyPathID)
			if tt.grants == 0 {
				if err == nil {
					t.Errorf("Wrong match. expect: error, got: %+v", res)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if len(res.GrantTypesSupported) != tt.grants {
				t.Errorf("Wrong match. grants: %v", res.GrantTypesSupported)
			}
			on := tt.grants == 3
			if (res.AuthorizationEndpoint == siIssuer+"/authorize") != on ||
				(res.DeviceAuthorizationEndpoint == siIssuer+"/device_authorization") != on ||
				res.AuthorizationResponseIssParameterSupported != on ||
				(len(res.ScopesSupported) == 3) != on {
				t.Errorf("Wrong match. got: %+v", res)
			}
		})
	}
}

func Test_PoppySignIn_deviceUnansweredApprovalThenNewCode(t *testing.T) {
	notFound := cerrors.NotFound("webchat-manager", "POPPY_USER_CODE_NOT_FOUND", "no")

	for name, move := range map[string]func(*siFixture, *poppy.Page) *poppy.Page{
		"resend": func(f *siFixture, page *poppy.Page) *poppy.Page {
			f.advance(31 * time.Second)
			return f.step(page, poppy.ActionResend, "")
		},
		"change the number": func(f *siFixture, page *poppy.Page) *poppy.Page {
			f.advance(31 * time.Second)
			page = f.step(page, poppy.ActionChange, "")
			return f.step(page, poppy.ActionSend, "+12025550199")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSIFixture(t)
			page := f.toDeviceCode()
			f.expectApprove(nil, errors.New("timeout"))
			page = f.step(page, poppy.ActionVerify, f.lastCode())

			page = move(f, page)
			f.screen(page, poppy.ScreenCode)

			f.req.EXPECT().WebchatV1PoppyDeviceCodeApprove(gomock.Any(), gomock.Any(), siUserCode, gomock.Any(), gomock.Any()).Return(nil, notFound)
			request := f.pending()
			request.Status = wcsignin.DeviceCodeStatusApproved
			f.req.EXPECT().WebchatV1PoppyDeviceCodeLookup(gomock.Any(), f.poppy.ID, siUserCode).Return(request, nil)
			f.screen(f.step(page, poppy.ActionVerify, f.lastCode()), poppy.ScreenDone)
		})
	}
}

func Test_PoppySignIn_deviceDeclineAfterSettingsChange(t *testing.T) {
	f := newSIFixture(t)
	page := f.toDeviceCode()
	f.mu.Lock()
	f.poppy.SignInScopes = f.poppy.SignInScopes[1:]
	f.mu.Unlock()

	f.req.EXPECT().WebchatV1PoppyDeviceCodeDeny(gomock.Any(), f.poppy.ID, siUserCode).Return(&wcsignin.DeviceRequest{}, nil)
	f.screen(f.step(page, poppy.ActionDecline, ""), poppy.ScreenDeclined)
}

// after an approval that did not answer, a lookup that is refused ends the flow and no page claims
// that nothing was approved
func Test_PoppySignIn_deviceUnansweredThenRefused(t *testing.T) {
	notFound := cerrors.NotFound("webchat-manager", "POPPY_USER_CODE_NOT_FOUND", "no")

	for _, tt := range []struct {
		lookup error
		screen poppy.Screen
	}{
		{cerrors.PermissionDenied("webchat-manager", "POPPY_UNAUTHORIZED_CLIENT", "no"), poppy.ScreenAgentBlocked},
		{cerrors.FailedPrecondition("webchat-manager", "POPPY_SIGN_IN_DISABLED", "no"), poppy.ScreenSignInOff},
		{notFound, poppy.ScreenTryAgain},
	} {
		f := newSIFixture(t)
		page := f.toDeviceCode()
		f.expectApprove(nil, errors.New("timeout"))
		f.step(page, poppy.ActionVerify, f.lastCode())

		f.req.EXPECT().WebchatV1PoppyDeviceCodeDeny(gomock.Any(), f.poppy.ID, siUserCode).Return(nil, notFound)
		f.req.EXPECT().WebchatV1PoppyDeviceCodeLookup(gomock.Any(), f.poppy.ID, siUserCode).Return(nil, tt.lookup)
		f.screen(f.step(page, poppy.ActionDecline, ""), tt.screen)
		f.screen(f.step(page, poppy.ActionDecline, ""), tt.screen)
	}
}

func Test_PoppySignIn_deviceUnansweredThenCodeExpired(t *testing.T) {
	f := newSIFixture(t)
	page := f.toDeviceCode()
	f.expectApprove(nil, errors.New("timeout"))
	f.step(page, poppy.ActionVerify, f.lastCode())
	for range 2 {
		f.advance(31 * time.Second)
		f.step(page, poppy.ActionResend, "")
	}
	f.advance(5 * time.Minute)
	f.screen(f.step(page, poppy.ActionVerify, f.lastCode()), poppy.ScreenTryAgain)
}

func Test_PoppyDeviceAuthorization_limit(t *testing.T) {
	f := newSIFixture(t)
	f.session.EXPECT().VerifyAssertion(gomock.Any(), gomock.Any()).Return(siClient, nil).Times(601)
	f.req.EXPECT().WebchatV1PoppyDeviceCodeCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&wcsignin.DeviceAuthorization{DeviceCode: "dc", UserCode: siUserCode}, nil).Times(600)
	req := &poppy.DeviceAuthorizationRequest{ClientAssertionType: poppy.ClientAssertionType, ClientAssertion: "a", Scope: "orders:read"}
	for range 600 {
		if _, err := f.h.PoppyDeviceAuthorization(context.Background(), siPoppyPathID, req); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}
	_, err := f.h.PoppyDeviceAuthorization(context.Background(), siPoppyPathID, req)
	var oe *poppy.OAuthError
	if !errors.As(err, &oe) || oe.Status != http.StatusTooManyRequests || oe.RetryAfter <= 0 || oe.RetryAfter > 10*time.Minute {
		t.Errorf("Wrong match. got: %+v", err)
	}
}

func Test_PoppySignIn_deviceUnansweredThenNoMoreCodesOrScopes(t *testing.T) {
	// all three codes used, then another number
	f := newSIFixture(t)
	page := f.toDeviceCode()
	f.expectApprove(nil, errors.New("timeout"))
	f.step(page, poppy.ActionVerify, f.lastCode())
	for range 2 {
		f.advance(31 * time.Second)
		f.step(page, poppy.ActionResend, "")
	}
	res := f.step(page, poppy.ActionChange, "")
	f.screen(res, poppy.ScreenPhone)
	if !res.Unanswered {
		t.Errorf("Wrong match. got: %+v", res)
	}
	f.screen(f.step(page, poppy.ActionSend, "+12025550199"), poppy.ScreenTryAgain)

	// a requested permission is removed
	f = newSIFixture(t)
	page = f.toDeviceCode()
	f.expectApprove(nil, errors.New("timeout"))
	f.step(page, poppy.ActionVerify, f.lastCode())
	f.mu.Lock()
	f.poppy.SignInScopes = f.poppy.SignInScopes[1:]
	f.mu.Unlock()
	f.screen(f.step(page, poppy.ActionVerify, f.lastCode()), poppy.ScreenTryAgain)
}
