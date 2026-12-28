package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"
)

func newPoppyPageRouter(t *testing.T) (*gin.Engine, *servicehandler.MockServiceHandler) {
	gin.SetMode(gin.TestMode)
	mc := gomock.NewController(t)
	mock := servicehandler.NewMockServiceHandler(mc)
	app := gin.New()
	NewPoppyPublicServer(mock).RegisterSignInRoutes(app, func(c *gin.Context) {})

	return app, mock
}

func samplePoppyPage(screen poppy.Screen) *poppy.Page {
	return &poppy.Page{
		Screen: screen, FlowID: "flow-1", CSRF: "csrf-1",
		OrganizationName: "Harbor <Outfitters>", OrganizationDomain: "harbor.example",
		AgentName: `<script>alert(1)</script>"`, AgentDomain: "agent.example",
		Phone: "+12025550123", UserCode: "KTRM-WBHZ",
		Scopes: []poppy.PageScope{{Description: "<b>orders</b>", Irreversible: true, PersonalData: true}},
	}
}

var regPoppyStyle = regexp.MustCompile(`(?s)<style>(.*?)</style>`)

// every screen renders, escapes what comes from the agent and the customer and has no script
func Test_renderPoppyPage(t *testing.T) {
	screens := []poppy.Screen{
		poppy.ScreenPhone, poppy.ScreenChoose, poppy.ScreenEmail, poppy.ScreenCode, poppy.ScreenCodeExpired, poppy.ScreenTooManyTries,
		poppy.ScreenApprove, poppy.ScreenDone, poppy.ScreenDeclined, poppy.ScreenUserCode,
		poppy.ScreenReview, poppy.ScreenRequestExpired, poppy.ScreenRequestChanged,
		poppy.ScreenInvalidRequest, poppy.ScreenBadLink, poppy.ScreenSignInOff,
		poppy.ScreenAgentBlocked, poppy.ScreenDailyLimit, poppy.ScreenCantSend,
		poppy.ScreenAlreadyUsed, poppy.ScreenTryAgain, poppy.ScreenWait,
	}
	bodies := map[string]poppy.Screen{}

	for _, screen := range screens {
		for _, device := range []bool{false, true} {
			page := samplePoppyPage(screen)
			page.Device = device
			body, err := renderPoppyPage(page)
			if err != nil {
				t.Fatalf("Wrong match. screen: %s, err: %v", screen, err)
			}
			res := string(body)

			for _, bad := range []string{"<script", "<b>orders", "<Outfitters>", " style=", "ZgotmplZ", "<no value>"} {
				if strings.Contains(res, bad) {
					t.Errorf("Wrong match. screen: %s, found: %q", screen, bad)
				}
			}
			if !strings.Contains(res, "Sign-in page hosted by VoIPBin for <bdi>Harbor &lt;Outfitters&gt;</bdi>") {
				t.Errorf("Wrong match. screen: %s has no footer", screen)
			}
			style := regPoppyStyle.FindStringSubmatch(res)
			if style == nil {
				t.Fatalf("Wrong match. screen: %s has no style", screen)
			}
			sum := sha256.Sum256([]byte(style[1]))
			if !strings.Contains(poppyPagePolicy, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") {
				t.Errorf("Wrong match. the policy does not allow the style of screen %s", screen)
			}
			if !device {
				bodies[res] = screen
			}
		}
	}
	if len(bodies) != len(screens) {
		t.Errorf("Wrong match. some screens render the same: %d of %d", len(bodies), len(screens))
	}
}

func Test_renderPoppyPage_values(t *testing.T) {
	render := func(page *poppy.Page) string {
		body, err := renderPoppyPage(page)
		if err != nil {
			t.Fatalf("Wrong match. err: %v", err)
		}
		return string(body)
	}

	done := samplePoppyPage(poppy.ScreenDone)
	done.ReturnURL = "https://agent.example/cb?code=a-b_c&iss=https%3A%2F%2Fapi.example.net%2Fpoppies%2Fshop&state=s%22t"
	done.AutoReturn = true
	res := render(done)
	for _, expect := range []string{
		`<meta http-equiv="refresh" content="1;url=https://agent.example/cb?code=a-b_c&amp;iss=https%3A%2F%2Fapi.example.net%2Fpoppies%2Fshop&amp;state=s%22t">`,
		`href="https://agent.example/cb?code=a-b_c&amp;iss=`,
	} {
		if !strings.Contains(res, expect) {
			t.Errorf("Wrong match. missing: %s\nin: %s", expect, res[:600])
		}
	}

	wrong := samplePoppyPage(poppy.ScreenCode)
	wrong.Error = poppy.PageErrorWrongCode
	wrong.TriesLeft = 1
	if res := render(wrong); !strings.Contains(res, "You have 1 try left.") || !strings.Contains(res, `action="authorize"`) {
		t.Errorf("Wrong match. wrong code page")
	}

	device := samplePoppyPage(poppy.ScreenCode)
	device.Device = true
	device.Note = poppy.PageNoteResendWait
	device.Wait = 23500 * time.Millisecond
	res = render(device)
	for _, expect := range []string{"You can get a new code in 24 seconds.", "Verify and approve", `action="device"`, `name="csrf" value="csrf-1"`, `name="flow" value="flow-1"`, "Can&#39;t be undone"} {
		if !strings.Contains(res, expect) && !strings.Contains(res, strings.ReplaceAll(expect, "&#39;", "'")) {
			t.Errorf("Wrong match. missing: %s", expect)
		}
	}
	if strings.Contains(res, "+12025550123\"") {
		t.Errorf("Wrong match. the number is not a form value")
	}
}

func Test_renderPoppyPage_refusedNewCode(t *testing.T) {
	for _, screen := range []poppy.Screen{poppy.ScreenCodeExpired, poppy.ScreenTooManyTries} {
		for note, expect := range map[poppy.PageNote]string{
			poppy.PageNoteResendWait: "You can get a new code in 30 seconds.</p>",
			poppy.PageNoteDailyLimit: "another code today.</p>",
			poppy.PageNoteTryAgain:   "went wrong on our side",
		} {
			page := samplePoppyPage(screen)
			page.Note = note
			page.Wait = 30 * time.Second
			body, err := renderPoppyPage(page)
			if err != nil || !strings.Contains(string(body), expect) {
				t.Errorf("Wrong match. screen: %s, note: %s, err: %v", screen, note, err)
			}
		}
	}
}

// every page a user approves on tells that the verified number is shared, with or without scopes
func Test_renderPoppyPage_sharedNumber(t *testing.T) {
	const line = "Your verified phone number will be shared with <bdi>Harbor &lt;Outfitters&gt;</bdi>."
	for _, tt := range []struct {
		screen poppy.Screen
		device bool
	}{{poppy.ScreenApprove, false}, {poppy.ScreenReview, true}, {poppy.ScreenCode, true}} {
		page := samplePoppyPage(tt.screen)
		page.Device = tt.device
		page.Scopes = nil
		body, err := renderPoppyPage(page)
		if err != nil || strings.Count(string(body), line) != 1 {
			t.Errorf("Wrong match. screen: %s, err: %v", tt.screen, err)
		}
	}
}

func Test_renderPoppyPage_unanswered(t *testing.T) {
	for _, unanswered := range []bool{false, true} {
		page := samplePoppyPage(poppy.ScreenPhone)
		page.Device = true
		page.Unanswered = unanswered
		body, err := renderPoppyPage(page)
		if err != nil || strings.Contains(string(body), "Nothing is approved yet.") == unanswered {
			t.Errorf("Wrong match. unanswered: %v, err: %v", unanswered, err)
		}
	}
}

func Test_poppyWaitText(t *testing.T) {
	for d, expect := range map[time.Duration]string{
		0: "1 second", 24 * time.Second: "24 seconds", 61 * time.Second: "2 minutes",
		time.Hour: "60 minutes", 5 * time.Hour: "5 hours",
	} {
		if res := poppyWaitText(d); res != expect {
			t.Errorf("Wrong match. %v: %s", d, res)
		}
	}
}

func Test_poppyClientAddress(t *testing.T) {
	tests := []struct {
		name      string
		remote    string
		forwarded []string
		expect    string
	}{
		{"public peer", "203.0.113.5:1", []string{"198.51.100.1"}, "203.0.113.5"},
		{"proxy", "10.0.0.2:1", []string{"192.0.2.9, 198.51.100.1"}, "198.51.100.1"},
		{"two lines", "127.0.0.1:1", []string{"192.0.2.9", "198.51.100.2"}, "198.51.100.2"},
		{"proxy without header", "10.0.0.2:1", nil, "10.0.0.2"},
		{"bad value", "10.0.0.2:1", []string{"nonsense"}, "10.0.0.2"},
		{"ipv6", "[2001:db8:1:2:3:4:5:6]:1", nil, "2001:db8:1:2::/64"},
		{"mapped", "[::ffff:203.0.113.5]:1", nil, "203.0.113.5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tt.remote
			r.Header.Set("CF-Connecting-IP", "192.0.2.200")
			for _, v := range tt.forwarded {
				r.Header.Add("X-Forwarded-For", v)
			}
			if res := poppyClientAddress(r); res != tt.expect {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expect, res)
			}
		})
	}
}

func Test_PoppyPages_http(t *testing.T) {
	checkHeaders := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		for name, expect := range map[string]string{
			"Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "X-Frame-Options": "DENY",
			"X-Content-Type-Options": "nosniff", "Content-Type": "text/html; charset=utf-8",
		} {
			if w.Header().Get(name) != expect {
				t.Errorf("Wrong match. %s: %q", name, w.Header().Get(name))
			}
		}
		policy := w.Header().Get("Content-Security-Policy")
		for _, expect := range []string{"default-src 'none'", "form-action 'self'", "frame-ancestors 'none'", "base-uri 'none'"} {
			if !strings.Contains(policy, expect) {
				t.Errorf("Wrong match. policy: %s", policy)
			}
		}
	}

	t.Run("authorize reads the query and issues the cookie", func(t *testing.T) {
		app, mock := newPoppyPageRouter(t)
		var caller *poppy.SignInCaller
		mock.EXPECT().PoppyAuthorizeStart(gomock.Any(), "shop", gomock.Any(), &poppy.AuthorizeRequest{
			ResponseType: "code", ClientID: "https://a.example/a", RedirectURI: "https://a.example/cb", Scope: "x y",
			State: "s", CodeChallenge: "c", CodeChallengeMethod: "S256", Resources: []string{"r1", "r2"},
		}).DoAndReturn(func(_ context.Context, _ string, c *poppy.SignInCaller, _ *poppy.AuthorizeRequest) (*poppy.Page, error) {
			caller = c
			return samplePoppyPage(poppy.ScreenPhone), nil
		})

		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/poppies/shop/authorize?response_type=code&client_id=https%3A%2F%2Fa.example%2Fa&redirect_uri=https%3A%2F%2Fa.example%2Fcb&scope=x+y&state=s&code_challenge=c&code_challenge_method=S256&resource=r1&resource=r2", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("Wrong match. code: %d", w.Code)
		}
		checkHeaders(t, w)
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != "__Host-poppy_browser" || cookies[0].Value != caller.BrowserID ||
			len(cookies[0].Value) != 43 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].Path != "/" ||
			cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Domain != "" {
			t.Errorf("Wrong match. cookies: %+v", cookies)
		}
	})

	t.Run("an existing cookie is kept and a repeated parameter is told", func(t *testing.T) {
		app, mock := newPoppyPageRouter(t)
		id := strings.Repeat("a", 43)
		mock.EXPECT().PoppyAuthorizeStart(gomock.Any(), "shop", &poppy.SignInCaller{BrowserID: id, Address: "192.0.2.1"}, &poppy.AuthorizeRequest{
			State: "1", Repeated: true,
		}).Return(samplePoppyPage(poppy.ScreenBadLink), nil)

		r := httptest.NewRequest(http.MethodGet, "/poppies/shop/authorize?state=1&state=2", nil)
		r.AddCookie(&http.Cookie{Name: "__Host-poppy_browser", Value: id})
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if len(w.Result().Cookies()) != 0 {
			t.Errorf("Wrong match. cookie issued again")
		}
	})

	form := func(path, body, contentType string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("Content-Type", contentType)
		return r
	}

	t.Run("a form is read from the body only", func(t *testing.T) {
		app, mock := newPoppyPageRouter(t)
		mock.EXPECT().PoppyDeviceStep(gomock.Any(), "shop", &poppy.SignInCaller{Address: "192.0.2.1"}, &poppy.PageInput{
			Action: "verify", FlowID: "f", CSRF: "c", Code: "123456",
		}).Return(samplePoppyPage(poppy.ScreenDone), nil)

		w := httptest.NewRecorder()
		app.ServeHTTP(w, form("/poppies/shop/device?phone=%2B1202&code=999999", "action=verify&flow=f&csrf=c&code=123456", "application/x-www-form-urlencoded"))
		checkHeaders(t, w)
		if len(w.Result().Cookies()) != 0 {
			t.Errorf("Wrong match. a post issues no cookie")
		}
	})

	for name, req := range map[string]*http.Request{
		"repeated field": form("/poppies/shop/authorize", "action=send&action=approve", "application/x-www-form-urlencoded"),
		"not a form":     form("/poppies/shop/authorize", `{"action":"send"}`, "application/json"),
		"too large":      form("/poppies/shop/authorize", "phone="+strings.Repeat("1", 9000), "application/x-www-form-urlencoded"),
	} {
		t.Run(name, func(t *testing.T) {
			app, mock := newPoppyPageRouter(t)
			mock.EXPECT().PoppyAuthorizeStep(gomock.Any(), "shop", gomock.Any(), &poppy.PageInput{}).Return(samplePoppyPage(poppy.ScreenRequestExpired), nil)
			app.ServeHTTP(httptest.NewRecorder(), req)
		})
	}

	t.Run("a slug that is not served", func(t *testing.T) {
		app, mock := newPoppyPageRouter(t)
		mock.EXPECT().PoppyDeviceStart(gomock.Any(), "nope", gomock.Any(), "AB").Return(nil, serviceerrors.ErrNotFound)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/poppies/nope/device?user_code=AB", nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("Wrong match. code: %d", w.Code)
		}
	})

	t.Run("device authorization", func(t *testing.T) {
		app, mock := newPoppyPageRouter(t)
		gomock.InOrder(
			mock.EXPECT().PoppyDeviceAuthorization(gomock.Any(), "shop", &poppy.DeviceAuthorizationRequest{
				ClientAssertionType: "t", ClientAssertion: "a", Scope: "x",
			}).Return(&poppy.DeviceAuthorizationResponse{DeviceCode: "dc", Interval: 5}, nil),
			mock.EXPECT().PoppyDeviceAuthorization(gomock.Any(), "shop", gomock.Any()).Return(nil, poppy.NewOAuthError("invalid_scope")),
		)
		req := func() *http.Request {
			return form("/poppies/shop/device_authorization", "client_assertion_type=t&client_assertion=a&scope=x", "application/x-www-form-urlencoded")
		}

		w := httptest.NewRecorder()
		app.ServeHTTP(w, req())
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"device_code":"dc"`) || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("Wrong match. code: %d, body: %s", w.Code, w.Body.String())
		}
		w = httptest.NewRecorder()
		app.ServeHTTP(w, req())
		if w.Code != http.StatusBadRequest || w.Body.String() != `{"error":"invalid_scope"}` {
			t.Errorf("Wrong match. code: %d, body: %s", w.Code, w.Body.String())
		}
		mock.EXPECT().PoppyDeviceAuthorization(gomock.Any(), "shop", gomock.Any()).Return(nil, poppy.NewOAuthRateLimited(90*time.Second))
		w = httptest.NewRecorder()
		app.ServeHTTP(w, req())
		if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "90" {
			t.Errorf("Wrong match. code: %d, retry: %s", w.Code, w.Header().Get("Retry-After"))
		}
	})
}

// the request of a Device flow does not claim that a phone number is shared when email can be used
func Test_renderPoppyPage_sharedAccount(t *testing.T) {
	for method, expect := range map[string]string{
		"email":                "Your verified email address will be shared",
		poppy.PageMethodEither: "Your verified phone number or email address will be shared",
		"phone":                "Your verified phone number will be shared",
	} {
		page := samplePoppyPage(poppy.ScreenReview)
		page.Device, page.Method = true, method
		body, err := renderPoppyPage(page)
		if err != nil || !strings.Contains(string(body), expect) {
			t.Errorf("Wrong match. method: %s, missing: %s, err: %v", method, expect, err)
		}
	}
}

// an email sign-in names the address and email, a phone only page offers no switch
func Test_renderPoppyPage_email(t *testing.T) {
	render := func(page *poppy.Page) string {
		body, err := renderPoppyPage(page)
		if err != nil {
			t.Fatalf("Wrong match. err: %v", err)
		}
		return string(body)
	}

	for screen, expect := range map[poppy.Screen]string{
		poppy.ScreenCode:       "Enter the code we emailed you",
		poppy.ScreenApprove:    "Your verified email address will be shared",
		poppy.ScreenDailyLimit: "email a code today",
		poppy.ScreenCantSend:   "email you a code",
	} {
		page := samplePoppyPage(screen)
		page.Phone, page.Email, page.Method = "", `jamie"<x>@example.com`, "email"
		res := render(page)
		if !strings.Contains(res, expect) {
			t.Errorf("Wrong match. screen: %s, missing: %s", screen, expect)
		}
		if strings.Contains(res, "<x>") || strings.Contains(res, "We texted") || strings.Contains(res, "text a code") {
			t.Errorf("Wrong match. screen: %s", screen)
		}
	}

	choose := render(samplePoppyPage(poppy.ScreenChoose))
	for _, expect := range []string{`value="use_phone"`, `value="use_email"`, "Continue with mobile number", "Continue with email"} {
		if !strings.Contains(choose, expect) {
			t.Errorf("Wrong match. missing: %s", expect)
		}
	}

	phone := samplePoppyPage(poppy.ScreenPhone)
	if res := render(phone); strings.Contains(res, "use_email") || strings.Contains(res, "Use email instead") {
		t.Errorf("Wrong match. a phone only page offers email")
	}
	phone.Switch = true
	if res := render(phone); !strings.Contains(res, "Use email instead") {
		t.Errorf("Wrong match. no switch to email")
	}
}
