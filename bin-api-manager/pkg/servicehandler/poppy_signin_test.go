package servicehandler

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/cachehandler"
	"monorepo/bin-api-manager/pkg/poppysession"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	mmmessage "monorepo/bin-message-manager/models/message"
	pmpoppy "monorepo/bin-poppy-manager/models/poppy"
	pmsignin "monorepo/bin-poppy-manager/models/signin"
)

const (
	siPoppyPathID = "7a000000-0000-4000-8000-000000000001"
	siIssuer      = "https://api.example.net/poppies/7a000000-0000-4000-8000-000000000001"
	siClient      = "https://agent.example/agent.json"
	siRedirect    = "https://agent.example/cb?x=1"
	siChallenge   = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	siPhone       = "+12025550123"
	siUserCode    = "KTRM-WBHZ"
	siBrowserAddr = "198.51.100.7"
)

var regSICode = regexp.MustCompile(`^([0-9]{6}) is your sign-in code\.`)

// siFixture is a served configuration with sign-in on, a real cache on an in-memory Redis and
// mocked other services. No message is ever sent.
type siFixture struct {
	t       *testing.T
	h       *serviceHandler
	req     *requesthandler.MockRequestHandler
	session *poppysession.MockVerifier
	redis   *miniredis.Miniredis
	poppy   *pmpoppy.Poppy
	caller  *poppy.SignInCaller

	mu      sync.Mutex
	now     time.Time
	codes   []string
	phones  []string
	sendErr error
}

func newSIFixture(t *testing.T) *siFixture {
	t.Helper()

	mc := gomock.NewController(t)
	mr := miniredis.RunT(t)
	cache := cachehandler.NewHandler(mr.Addr(), "", 0)
	req := requesthandler.NewMockRequestHandler(mc)
	session := poppysession.NewMockVerifier(mc)
	util := utilhandler.NewMockUtilHandler(mc)

	personal := true
	f := &siFixture{
		t:       t,
		req:     req,
		session: session,
		redis:   mr,
		now:     time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC),
		caller:  &poppy.SignInCaller{BrowserID: strings.Repeat("b", 43), Address: siBrowserAddr},
		poppy: &pmpoppy.Poppy{
			Identity: commonidentity.Identity{
				ID:         uuid.FromStringOrNil("7a000000-0000-4000-8000-000000000001"),
				CustomerID: uuid.FromStringOrNil("7a000000-0000-4000-8000-000000000002"),
			},
			Name:               "Harbor Outfitters",
			Domains:            []string{"harbor.example"},
			BlockedClientIDs:   []string{},
			SignInEnabled:      true,
			SignInSourceNumber: "+12025550100",
			SignInScopes: []pmpoppy.Scope{
				{Name: "orders:read", Description: "See your orders", ScopeHints: pmpoppy.ScopeHints{Changes: pmpoppy.ScopeChangesNone, PersonalData: &personal}},
				{Name: "orders:cancel", Description: "Cancel an order", ScopeHints: pmpoppy.ScopeHints{Changes: pmpoppy.ScopeChangesIrreversible, PersonalData: &personal}},
			},
			SignInDailySendLimit: 100,
		},
	}
	f.h = &serviceHandler{reqHandler: req, cacheHandler: cache, poppySession: session, utilHandler: util}

	util.EXPECT().TimeNow().DoAndReturn(func() *time.Time {
		f.mu.Lock()
		defer f.mu.Unlock()
		now := f.now
		return &now
	}).AnyTimes()
	util.EXPECT().UUIDCreate().DoAndReturn(func() uuid.UUID { return uuid.Must(uuid.NewV4()) }).AnyTimes()

	req.EXPECT().PoppyV1PoppyPublicState(gomock.Any(), uuid.FromStringOrNil(siPoppyPathID)).DoAndReturn(func(context.Context, uuid.UUID) (*pmpoppy.PublicState, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		p := *f.poppy
		return &pmpoppy.PublicState{Serving: true, Poppy: &p, Issuer: siIssuer}, nil
	}).AnyTimes()

	req.EXPECT().MessageV1MessageSendRedacted(gomock.Any(), gomock.Any(), f.poppy.CustomerID, gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(f.send).AnyTimes()

	session.EXPECT().ClientDocument(gomock.Any(), siClient).Return(&poppy.ClientDocument{
		Name:         "Juniper Assistant",
		RedirectURIs: []string{siRedirect, "http://127.0.0.1/cb"},
	}, nil).AnyTimes()

	return f
}

func (f *siFixture) send(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ *commonaddress.Address, destinations []commonaddress.Address, text string) (*mmmessage.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.sendErr != nil {
		return nil, f.sendErr
	}
	m := regSICode.FindStringSubmatch(text)
	if m == nil || len(text) > 160 {
		f.t.Errorf("Wrong match. message: %q", text)
		return &mmmessage.Message{}, nil
	}
	f.codes = append(f.codes, m[1])
	raw, _ := json.Marshal(destinations)
	f.phones = append(f.phones, string(raw))

	return &mmmessage.Message{}, nil
}

func (f *siFixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
	f.redis.FastForward(d)
}

func (f *siFixture) sent() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.codes)
}

func (f *siFixture) lastCode() string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.codes[len(f.codes)-1]
}

// wrongCode is a code that is not the last one.
func (f *siFixture) wrongCode() string {
	if f.lastCode() == "000000" {
		return "000001"
	}

	return "000000"
}

func siRequest() *poppy.AuthorizeRequest {
	return &poppy.AuthorizeRequest{
		ResponseType:        "code",
		ClientID:            siClient,
		RedirectURI:         siRedirect,
		Scope:               "orders:read orders:cancel",
		State:               "st-1",
		CodeChallenge:       siChallenge,
		CodeChallengeMethod: "S256",
	}
}

func (f *siFixture) start() *poppy.Page {
	f.t.Helper()
	res, err := f.h.PoppyAuthorizeStart(context.Background(), siPoppyPathID, f.caller, siRequest())
	if err != nil {
		f.t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	return res
}

func (f *siFixture) input(page *poppy.Page, action string, value string) *poppy.PageInput {
	return &poppy.PageInput{Action: action, FlowID: page.FlowID, CSRF: page.CSRF, Phone: value, Email: value, Code: value, UserCode: value}
}

func (f *siFixture) step(page *poppy.Page, action string, value string) *poppy.Page {
	f.t.Helper()
	get := f.h.PoppyAuthorizeStep
	if page.Device {
		get = f.h.PoppyDeviceStep
	}
	res, err := get(context.Background(), siPoppyPathID, f.caller, f.input(page, action, value))
	if err != nil {
		f.t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	return res
}

func (f *siFixture) screen(page *poppy.Page, screen poppy.Screen) {
	f.t.Helper()
	if page.Screen != screen {
		f.t.Fatalf("Wrong match. expect screen: %s, got: %s (error %q, note %q)", screen, page.Screen, page.Error, page.Note)
	}
}

// toCode starts a Direct flow and sends a code.
func (f *siFixture) toCode() *poppy.Page {
	f.t.Helper()
	res := f.step(f.start(), poppy.ActionSend, "+1 (202) 555-0123")
	f.screen(res, poppy.ScreenCode)

	return res
}

func returnValues(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "agent.example" {
		t.Fatalf("Wrong match. return URL: %s", raw)
	}

	return u.Query()
}

func Test_PoppySignIn_direct(t *testing.T) {
	f := newSIFixture(t)

	page := f.start()
	f.screen(page, poppy.ScreenPhone)
	if page.AgentName != "Juniper Assistant" || page.AgentDomain != "agent.example" || page.OrganizationDomain != "harbor.example" {
		t.Errorf("Wrong match. got: %+v", page)
	}

	page = f.step(page, poppy.ActionSend, "+1 (202) 555-0123")
	f.screen(page, poppy.ScreenCode)
	if page.Phone != siPhone || !strings.Contains(f.phones[0], siPhone) {
		t.Errorf("Wrong match. phone: %s, %s", page.Phone, f.phones[0])
	}

	page = f.step(page, poppy.ActionVerify, f.lastCode())
	f.screen(page, poppy.ScreenApprove)
	if len(page.Scopes) != 2 || !page.Scopes[1].Irreversible {
		t.Errorf("Wrong match. scopes: %+v", page.Scopes)
	}

	f.req.EXPECT().PoppyV1PoppyAuthorizationCodeCreate(gomock.Any(), f.poppy.ID, siClient, siPhone, "",
		[]string{"orders:read", "orders:cancel"}, siRedirect, siChallenge).
		Return(&pmsignin.IssuedCode{Code: "auth-code"}, nil).Times(1)

	done := f.step(page, poppy.ActionApprove, "")
	f.screen(done, poppy.ScreenDone)
	v := returnValues(t, done.ReturnURL)
	if !done.AutoReturn || v.Get("code") != "auth-code" || v.Get("state") != "st-1" || v.Get("iss") != siIssuer || v.Get("x") != "1" {
		t.Errorf("Wrong match. return: %s", done.ReturnURL)
	}

	// a second click and the back button show the same result
	for _, action := range []string{poppy.ActionApprove, poppy.ActionDecline, poppy.ActionSend} {
		again := f.step(page, action, siPhone)
		f.screen(again, poppy.ScreenDone)
		if again.ReturnURL != done.ReturnURL {
			t.Errorf("Wrong match. action: %s, return: %s", action, again.ReturnURL)
		}
	}
}

func Test_PoppySignIn_historyScope(t *testing.T) {
	f := newSIFixture(t)
	req := siRequest()
	req.Scope = "voipbin:history"

	page, err := f.h.PoppyAuthorizeStart(context.Background(), siPoppyPathID, f.caller, req)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	f.screen(page, poppy.ScreenPhone)
	page = f.step(page, poppy.ActionSend, siPhone)
	page = f.step(page, poppy.ActionVerify, f.lastCode())
	f.screen(page, poppy.ScreenApprove)
	expect := []poppy.PageScope{{Description: "Read your previous conversations with this company.", PersonalData: true}}
	if !reflect.DeepEqual(page.Scopes, expect) {
		t.Errorf("Wrong match. expect: %+v, got: %+v", expect, page.Scopes)
	}

	f.req.EXPECT().PoppyV1PoppyAuthorizationCodeCreate(gomock.Any(), f.poppy.ID, siClient, siPhone, "",
		[]string{"voipbin:history"}, siRedirect, siChallenge).
		Return(&pmsignin.IssuedCode{Code: "auth-code"}, nil).Times(1)
	f.screen(f.step(page, poppy.ActionApprove, ""), poppy.ScreenDone)
}

func Test_PoppySignIn_authorizeRefused(t *testing.T) {
	tests := []struct {
		name   string
		change func(*siFixture, *poppy.AuthorizeRequest)
		screen poppy.Screen
		error  string
	}{
		{"response type", func(_ *siFixture, r *poppy.AuthorizeRequest) { r.ResponseType = "token" }, poppy.ScreenInvalidRequest, "unsupported_response_type"},
		{"plain challenge", func(_ *siFixture, r *poppy.AuthorizeRequest) { r.CodeChallengeMethod = "" }, poppy.ScreenInvalidRequest, "invalid_request"},
		{"short challenge", func(_ *siFixture, r *poppy.AuthorizeRequest) { r.CodeChallenge = "abc" }, poppy.ScreenInvalidRequest, "invalid_request"},
		{"no scope", func(_ *siFixture, r *poppy.AuthorizeRequest) { r.Scope = "" }, poppy.ScreenInvalidRequest, "invalid_scope"},
		{"unknown scope", func(_ *siFixture, r *poppy.AuthorizeRequest) { r.Scope = "orders:read admin" }, poppy.ScreenInvalidRequest, "invalid_scope"},
		{"other resource", func(_ *siFixture, r *poppy.AuthorizeRequest) { r.Resources = []string{"https://evil.example"} }, poppy.ScreenInvalidRequest, "invalid_target"},
		{"long state", func(_ *siFixture, r *poppy.AuthorizeRequest) { r.State = strings.Repeat("s", 1025) }, poppy.ScreenInvalidRequest, "invalid_request"},
		{"blocked", func(f *siFixture, _ *poppy.AuthorizeRequest) { f.poppy.BlockedClientIDs = []string{siClient} }, poppy.ScreenAgentBlocked, "unauthorized_client"},
		{"sign-in off", func(f *siFixture, _ *poppy.AuthorizeRequest) { f.poppy.SignInEnabled = false }, poppy.ScreenSignInOff, "unauthorized_client"},
		{"no source number", func(f *siFixture, _ *poppy.AuthorizeRequest) { f.poppy.SignInSourceNumber = "" }, poppy.ScreenSignInOff, "unauthorized_client"},
		{"repeated", func(_ *siFixture, r *poppy.AuthorizeRequest) { r.Repeated = true }, poppy.ScreenBadLink, ""},
		{"long client id", func(_ *siFixture, r *poppy.AuthorizeRequest) {
			r.ClientID = "https://agent.example/" + strings.Repeat("a", 500)
		}, poppy.ScreenBadLink, ""},
		{"unregistered redirect", func(_ *siFixture, r *poppy.AuthorizeRequest) { r.RedirectURI = "https://agent.example/cb?x=2" }, poppy.ScreenBadLink, ""},
		{"foreign redirect", func(_ *siFixture, r *poppy.AuthorizeRequest) { r.RedirectURI = "https://evil.example/cb" }, poppy.ScreenBadLink, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSIFixture(t)
			req := siRequest()
			tt.change(f, req)
			page, err := f.h.PoppyAuthorizeStart(context.Background(), siPoppyPathID, f.caller, req)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			f.screen(page, tt.screen)
			if page.FlowID != "" || page.AutoReturn {
				t.Errorf("Wrong match. no flow and no automatic return: %+v", page)
			}
			if tt.error == "" {
				if page.ReturnURL != "" {
					t.Errorf("Wrong match. return: %s", page.ReturnURL)
				}
				return
			}
			if got := returnValues(t, page.ReturnURL).Get("error"); got != tt.error {
				t.Errorf("Wrong match. error: %s", got)
			}
		})
	}
}

func Test_PoppySignIn_clientDocumentFailure(t *testing.T) {
	for _, tt := range []struct {
		err    error
		screen poppy.Screen
	}{
		{poppysession.ErrClientDocument, poppy.ScreenBadLink},
		{errors.New("busy"), poppy.ScreenTryAgain},
	} {
		f := newSIFixture(t)
		const other = "https://other.example/agent.json"
		f.session.EXPECT().ClientDocument(gomock.Any(), other).Return(nil, tt.err)
		req := siRequest()
		req.ClientID = other
		page, err := f.h.PoppyAuthorizeStart(context.Background(), siPoppyPathID, f.caller, req)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		f.screen(page, tt.screen)
	}
}

func Test_poppyRedirectAllowed(t *testing.T) {
	registered := []string{"https://agent.example/cb", "http://127.0.0.1/cb", "http://[::1]:80/cb", "https://other.example/cb", "http://agent.example/cb", "https://agent.example/f#a"}
	tests := []struct {
		uri    string
		expect bool
	}{
		{"https://agent.example/cb", true},
		{"https://agent.example/cb/", false},
		{"https://agent.example/cb?a=1", false},
		{"https://other.example/cb", false},
		{"http://agent.example/cb", false},
		{"https://agent.example/f#a", false},
		{"https://user@agent.example/cb", false},
		{"http://127.0.0.1:51234/cb", true},
		{"http://[::1]:51234/cb", true},
		{"http://127.0.0.1:51234/other", false},
		{"http://localhost:51234/cb", false},
		{"https://127.0.0.1:51234/cb", false},
	}
	for _, tt := range tests {
		if res := poppyRedirectAllowed(siClient, tt.uri, registered); res != tt.expect {
			t.Errorf("Wrong match. uri: %s, expect: %t, got: %t", tt.uri, tt.expect, res)
		}
	}
}

func Test_poppyAgentDisplay(t *testing.T) {
	name, domain := poppyAgentDisplay("https://Bücher.example/a", "  Ju\u202enip\u0000er\n ")
	if name != "Juniper" || domain != "xn--bcher-kva.example" {
		t.Errorf("Wrong match. name: %q, domain: %q", name, domain)
	}
	if name, _ = poppyAgentDisplay(siClient, "\u202e"); name != "agent.example" {
		t.Errorf("Wrong match. name: %q", name)
	}
	if name, _ = poppyAgentDisplay(siClient, strings.Repeat("a", 200)); len([]rune(name)) != 60 {
		t.Errorf("Wrong match. length: %d", len([]rune(name)))
	}
}

func Test_PoppySignIn_browserBinding(t *testing.T) {
	f := newSIFixture(t)
	page := f.start()

	for name, change := range map[string]func(*poppy.PageInput, *poppy.SignInCaller){
		"wrong csrf":   func(in *poppy.PageInput, _ *poppy.SignInCaller) { in.CSRF = "x" },
		"no cookie":    func(_ *poppy.PageInput, c *poppy.SignInCaller) { c.BrowserID = "" },
		"unknown flow": func(in *poppy.PageInput, _ *poppy.SignInCaller) { in.FlowID = "nope" },
		"another browser": func(in *poppy.PageInput, c *poppy.SignInCaller) {
			c.BrowserID = strings.Repeat("c", 43)
			in.CSRF = poppyCSRF(c.BrowserID)
		},
	} {
		in := f.input(page, poppy.ActionSend, siPhone)
		caller := *f.caller
		change(in, &caller)
		res, err := f.h.PoppyAuthorizeStep(context.Background(), siPoppyPathID, &caller, in)
		if err != nil || res.Screen != poppy.ScreenRequestExpired {
			t.Errorf("Wrong match. %s: %+v, %v", name, res, err)
		}
	}

	// a flow of Direct Sign-In is not one of the Device pages
	res, err := f.h.PoppyDeviceStep(context.Background(), siPoppyPathID, f.caller, f.input(page, poppy.ActionSend, siPhone))
	if err != nil || res.Screen != poppy.ScreenRequestExpired {
		t.Errorf("Wrong match. device step: %+v, %v", res, err)
	}
	// a flow of one configuration is not one of another
	other := *f.poppy
	other.ID = uuid.FromStringOrNil("0d6f1c4e-9a3b-4f0e-8a55-6a2f3f1b9c11")
	f.req.EXPECT().PoppyV1PoppyPublicState(gomock.Any(), other.ID).Return(&pmpoppy.PublicState{
		Serving: true, Poppy: &other, Issuer: strings.Replace(siIssuer, siPoppyPathID, other.ID.String(), 1),
	}, nil)
	res, err = f.h.PoppyAuthorizeStep(context.Background(), other.ID.String(), f.caller, f.input(page, poppy.ActionSend, siPhone))
	if err != nil || res.Screen != poppy.ScreenRequestExpired {
		t.Errorf("Wrong match. another configuration: %+v, %v", res, err)
	}
	if f.sent() != 0 {
		t.Errorf("Wrong match. nothing is sent: %d", f.sent())
	}
}

func Test_PoppySignIn_codeTries(t *testing.T) {
	f := newSIFixture(t)
	page := f.toCode()

	for _, left := range []int{2, 1} {
		page = f.step(page, poppy.ActionVerify, f.wrongCode())
		f.screen(page, poppy.ScreenCode)
		if page.Error != poppy.PageErrorWrongCode || page.TriesLeft != left {
			t.Errorf("Wrong match. left: %d, got: %+v", left, page)
		}
	}
	page = f.step(page, poppy.ActionVerify, f.wrongCode())
	f.screen(page, poppy.ScreenTooManyTries)

	// the right code does not work anymore
	f.screen(f.step(page, poppy.ActionVerify, f.lastCode()), poppy.ScreenTooManyTries)

	// three codes per flow, at most nine guesses
	for range 2 {
		f.advance(31 * time.Second)
		page = f.step(page, poppy.ActionResend, "")
		f.screen(page, poppy.ScreenCode)
		for range 3 {
			page = f.step(page, poppy.ActionVerify, f.wrongCode())
		}
	}
	f.screen(page, poppy.ScreenRequestExpired)
	f.advance(31 * time.Second)
	f.screen(f.step(page, poppy.ActionResend, ""), poppy.ScreenRequestExpired)
	if f.sent() != 3 {
		t.Errorf("Wrong match. sent: %d", f.sent())
	}
}

func Test_PoppySignIn_parallelGuesses(t *testing.T) {
	f := newSIFixture(t)
	page := f.toCode()
	wrong := f.wrongCode()

	var wg sync.WaitGroup
	var mu sync.Mutex
	counted := 0
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := f.step(page, poppy.ActionVerify, wrong)
			if res.Screen == poppy.ScreenCode && res.Error == poppy.PageErrorWrongCode {
				mu.Lock()
				counted++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if counted > 2 {
		t.Errorf("Wrong match. guesses that left a try: %d", counted)
	}
	f.screen(f.step(page, poppy.ActionVerify, f.lastCode()), poppy.ScreenTooManyTries)
}

func Test_PoppySignIn_codeExpiryAndResend(t *testing.T) {
	f := newSIFixture(t)
	page := f.toCode()
	first := f.lastCode()

	// within the interval nothing is sent
	res := f.step(page, poppy.ActionResend, "")
	f.screen(res, poppy.ScreenCode)
	if res.Note != poppy.PageNoteResendWait || res.Wait <= 0 || res.Wait > 30*time.Second || f.sent() != 1 {
		t.Errorf("Wrong match. got: %+v, sent: %d", res, f.sent())
	}

	f.advance(5 * time.Minute)
	page = f.step(page, poppy.ActionVerify, first)
	f.screen(page, poppy.ScreenCodeExpired)

	page = f.step(page, poppy.ActionResend, "")
	f.screen(page, poppy.ScreenCode)
	if page.Note != poppy.PageNoteResent || f.sent() != 2 {
		t.Errorf("Wrong match. got: %+v, sent: %d", page, f.sent())
	}

	f.advance(31 * time.Second)
	page = f.step(page, poppy.ActionResend, "")
	f.advance(31 * time.Second)
	res = f.step(page, poppy.ActionResend, "")
	f.screen(res, poppy.ScreenCode)
	if res.Note != poppy.PageNoteNoMoreCodes || f.sent() != 3 {
		t.Errorf("Wrong match. got: %+v, sent: %d", res, f.sent())
	}
	f.screen(f.step(res, poppy.ActionVerify, f.lastCode()), poppy.ScreenApprove)
}

func Test_PoppySignIn_doubleSend(t *testing.T) {
	f := newSIFixture(t)
	page := f.start()

	var wg sync.WaitGroup
	results := make([]*poppy.Page, 5)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = f.step(page, poppy.ActionSend, siPhone)
		}()
	}
	wg.Wait()

	if f.sent() != 1 {
		t.Errorf("Wrong match. sent: %d", f.sent())
	}
	for _, res := range results {
		if res.Screen != poppy.ScreenCode {
			t.Errorf("Wrong match. got: %s %s", res.Screen, res.Error)
		}
	}
}

// whileWaiting submits the form of a Direct flow while another request works on that flow. It
// returns when the second request has read the flow a second time, which is its poll while it waits.
// The callers check the answer, so a second read for another reason does not pass.
func (f *siFixture) whileWaiting(c *faultyCache, page *poppy.Page, action string) <-chan *poppy.Page {
	f.t.Helper()

	var reads atomic.Int32
	waiting := make(chan struct{})
	// the first read loads the flow of the form, the second one is the poll
	c.flowRead = func() {
		if reads.Add(1) == 2 {
			close(waiting)
		}
	}

	res := make(chan *poppy.Page, 1)
	go func() {
		got, err := f.h.PoppyAuthorizeStep(context.Background(), siPoppyPathID, f.caller, f.input(page, action, ""))
		if err != nil {
			f.t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
		res <- got
	}()

	select {
	case <-waiting:
	case <-time.After(5 * time.Second):
		f.t.Fatalf("Wrong match. the second request does not wait")
	}

	return res
}

func (f *siFixture) result(res <-chan *poppy.Page) *poppy.Page {
	f.t.Helper()

	select {
	case page := <-res:
		if page == nil {
			f.t.Fatalf("Wrong match. the second request has no page")
		}
		return page
	case <-time.After(5 * time.Second):
		f.t.Fatalf("Wrong match. the second request did not answer")
		return nil
	}
}

func Test_PoppySignIn_sendOvertaken(t *testing.T) {
	f := newSIFixture(t)
	page := f.start()
	c := f.faulty()
	refused := limitDelta(t, "resend")

	// the second request runs to its end before the first one takes the send lease
	var second *poppy.Page
	c.swapErr = func() error {
		c.swapErr = nil
		second = f.step(page, poppy.ActionSend, siPhone)
		return nil
	}
	first := f.step(page, poppy.ActionSend, siPhone)

	if second == nil {
		t.Fatalf("Wrong match. the second request did not run")
	}
	f.screen(second, poppy.ScreenCode)
	f.screen(first, poppy.ScreenCode)
	if f.sent() != 1 {
		t.Errorf("Wrong match. sent: %d", f.sent())
	}
	// the request that lost the lease does not go on to the send limits
	expect(t, "resend", refused, 0)
}

func Test_PoppySignIn_resendWhileSending(t *testing.T) {
	f := newSIFixture(t)
	page := f.toCode()
	f.advance(31 * time.Second)
	c := f.faulty()

	// the second request arrives when the message of the first one is sent and the lease is held
	var second <-chan *poppy.Page
	c.swapErr = func() error {
		if f.sent() == 2 {
			c.swapErr = nil
			second = f.whileWaiting(c, page, poppy.ActionResend)
		}
		return nil
	}
	first := f.step(page, poppy.ActionResend, "")
	f.screen(first, poppy.ScreenCode)

	if second == nil {
		t.Fatalf("Wrong match. the second request did not run")
	}
	res := f.result(second)
	f.screen(res, poppy.ScreenCode)
	if res.Note != poppy.PageNoteResent || f.sent() != 2 {
		t.Errorf("Wrong match. note: %q, sent: %d", res.Note, f.sent())
	}
}

func Test_PoppySignIn_numberAndCodeStayTogether(t *testing.T) {
	f := newSIFixture(t)
	page := f.toCode()
	first := f.lastCode()

	// changing the number drops the code of the old one
	page = f.step(page, poppy.ActionChange, "")
	f.screen(page, poppy.ScreenPhone)
	f.sendErr = errors.New("provider down")
	f.screen(f.step(page, poppy.ActionSend, "+12025550199"), poppy.ScreenCantSend)
	f.sendErr = nil

	res := f.step(page, poppy.ActionVerify, first)
	f.screen(res, poppy.ScreenPhone)
}

func Test_PoppySignIn_failedResendKeepsTheCode(t *testing.T) {
	f := newSIFixture(t)
	page := f.toCode()
	first := f.lastCode()
	f.advance(31 * time.Second)

	f.sendErr = errors.New("provider down")
	res := f.step(page, poppy.ActionResend, "")
	f.screen(res, poppy.ScreenCode)
	if res.Note != poppy.PageNoteTryAgain {
		t.Errorf("Wrong match. note: %s", res.Note)
	}
	f.sendErr = nil
	f.screen(f.step(page, poppy.ActionVerify, first), poppy.ScreenApprove)
}

func Test_PoppySignIn_refusedDestination(t *testing.T) {
	for _, reason := range poppyDestinationReasons {
		f := newSIFixture(t)
		f.poppy.SignInDailySendLimit = 1
		page := f.start()
		f.sendErr = cerrors.PermissionDenied("message-manager", reason, "no")
		res := f.step(page, poppy.ActionSend, siPhone)
		f.screen(res, poppy.ScreenPhone)
		if res.Error != poppy.PageErrorNumberNotSupported {
			t.Errorf("Wrong match. error: %s", res.Error)
		}
		// the number and the daily count were given back
		f.sendErr = nil
		f.screen(f.step(page, poppy.ActionSend, siPhone), poppy.ScreenCode)
	}

	// any other failure keeps the reservation
	f := newSIFixture(t)
	f.poppy.SignInDailySendLimit = 1
	page := f.start()
	f.sendErr = cerrors.PermissionDenied("message-manager", "SOURCE_NOT_OWNED", "no")
	f.screen(f.step(page, poppy.ActionSend, siPhone), poppy.ScreenCantSend)
	f.sendErr = nil
	f.screen(f.step(f.start(), poppy.ActionSend, "+12025550199"), poppy.ScreenDailyLimit)
}

func Test_PoppySignIn_invalidPhone(t *testing.T) {
	f := newSIFixture(t)
	page := f.step(f.start(), poppy.ActionSend, "202-555-0123")
	f.screen(page, poppy.ScreenPhone)
	if page.Error != poppy.PageErrorInvalidPhone || page.PhoneValue != "202-555-0123" || f.sent() != 0 {
		t.Errorf("Wrong match. got: %+v", page)
	}
}

func Test_PoppySignIn_limits(t *testing.T) {
	// send sends from a new flow, each time after the resend interval
	send := func(f *siFixture, address string, phone string) *poppy.Page {
		f.caller.Address = address
		page := f.start()
		f.advance(31 * time.Second)
		return f.step(page, poppy.ActionSend, phone)
	}
	addr := func(i int) string { return "203.0.113." + string(rune('a'+i)) }
	phone := func(i int) string { return "+1202555" + string([]byte{'1', '0' + byte(i/10), '0' + byte(i%10)}) }

	t.Run("phone per hour and day", func(t *testing.T) {
		f := newSIFixture(t)
		for i := range 5 {
			f.screen(send(f, addr(i), siPhone), poppy.ScreenCode)
		}
		res := send(f, addr(9), siPhone)
		f.screen(res, poppy.ScreenPhone)
		if res.Error != poppy.PageErrorTooManyRequests || res.Wait <= 0 || f.sent() != 5 {
			t.Errorf("Wrong match. got: %+v", res)
		}
		f.advance(time.Hour)
		for i := range 5 {
			f.screen(send(f, addr(10+i), siPhone), poppy.ScreenCode)
		}
		f.advance(time.Hour)
		f.screen(send(f, addr(20), siPhone), poppy.ScreenPhone)
		if f.sent() != 10 {
			t.Errorf("Wrong match. sent: %d", f.sent())
		}
	})

	t.Run("address per hour and day", func(t *testing.T) {
		f := newSIFixture(t)
		n := 0
		for hour := range 3 {
			for range 10 {
				f.screen(send(f, siBrowserAddr, phone(n)), poppy.ScreenCode)
				n++
			}
			if hour == 0 {
				f.screen(send(f, siBrowserAddr, phone(99)), poppy.ScreenPhone)
			}
			f.advance(time.Hour)
		}
		f.screen(send(f, siBrowserAddr, phone(98)), poppy.ScreenPhone)
		if f.sent() != 30 {
			t.Errorf("Wrong match. sent: %d", f.sent())
		}
	})

	t.Run("configuration per day", func(t *testing.T) {
		f := newSIFixture(t)
		f.poppy.SignInDailySendLimit = 2
		f.screen(send(f, addr(1), phone(1)), poppy.ScreenCode)
		page := send(f, addr(2), phone(2))
		f.screen(page, poppy.ScreenCode)
		res := send(f, addr(3), phone(3))
		f.screen(res, poppy.ScreenDailyLimit)
		if got := returnValues(t, res.ReturnURL).Get("error"); got != "temporarily_unavailable" {
			t.Errorf("Wrong match. error: %s", got)
		}
		// a user who has a code keeps the code page
		res = f.step(page, poppy.ActionResend, "")
		f.screen(res, poppy.ScreenCode)
		if res.Note != poppy.PageNoteDailyLimit {
			t.Errorf("Wrong match. note: %s", res.Note)
		}
		// the next day
		f.advance(24 * time.Hour)
		f.screen(send(f, addr(4), phone(4)), poppy.ScreenCode)
	})

	t.Run("flow starts", func(t *testing.T) {
		f := newSIFixture(t)
		for range 60 {
			f.screen(f.start(), poppy.ScreenPhone)
		}
		f.screen(f.start(), poppy.ScreenWait)
	})

	t.Run("parallel sends share the daily limit", func(t *testing.T) {
		f := newSIFixture(t)
		f.poppy.SignInDailySendLimit = 3
		// a second gateway instance on the same Redis
		other := &serviceHandler{
			reqHandler:   f.h.reqHandler,
			cacheHandler: cachehandler.NewHandler(f.redis.Addr(), "", 0),
			poppySession: f.h.poppySession,
			utilHandler:  f.h.utilHandler,
		}

		var pages []*poppy.Page
		var callers []poppy.SignInCaller
		for i := range 10 {
			f.caller.Address = addr(i)
			pages = append(pages, f.start())
			callers = append(callers, *f.caller)
		}
		var wg sync.WaitGroup
		for i := range pages {
			wg.Add(1)
			go func() {
				defer wg.Done()
				h := f.h
				if i%2 == 1 {
					h = other
				}
				if _, err := h.PoppyAuthorizeStep(context.Background(), siPoppyPathID, &callers[i], f.input(pages[i], poppy.ActionSend, phone(i))); err != nil {
					t.Errorf("Wrong match. err: %v", err)
				}
			}()
		}
		wg.Wait()
		if f.sent() != 3 {
			t.Errorf("Wrong match. sent: %d", f.sent())
		}
	})

	t.Run("redis down sends nothing", func(t *testing.T) {
		f := newSIFixture(t)
		page := f.start()
		f.redis.SetError("down")
		res, err := f.h.PoppyAuthorizeStep(context.Background(), siPoppyPathID, f.caller, f.input(page, poppy.ActionSend, siPhone))
		if err != nil || res.Screen != poppy.ScreenTryAgain || f.sent() != 0 {
			t.Errorf("Wrong match. got: %+v, %v", res, err)
		}
		f.screen(f.start(), poppy.ScreenTryAgain)
	})
}

func Test_PoppySignIn_settingsChange(t *testing.T) {
	tests := []struct {
		name   string
		change func(*pmpoppy.Poppy)
		screen poppy.Screen
		error  string
	}{
		{"turned off", func(p *pmpoppy.Poppy) { p.SignInEnabled = false }, poppy.ScreenSignInOff, "unauthorized_client"},
		{"blocked", func(p *pmpoppy.Poppy) { p.BlockedClientIDs = []string{siClient} }, poppy.ScreenAgentBlocked, "unauthorized_client"},
		{"permission removed", func(p *pmpoppy.Poppy) { p.SignInScopes = p.SignInScopes[:1] }, poppy.ScreenRequestChanged, "invalid_scope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSIFixture(t)
			page := f.toCode()
			f.mu.Lock()
			tt.change(f.poppy)
			f.mu.Unlock()

			res := f.step(page, poppy.ActionVerify, f.lastCode())
			f.screen(res, tt.screen)
			if got := returnValues(t, res.ReturnURL).Get("error"); got != tt.error {
				t.Errorf("Wrong match. error: %s", got)
			}
			f.screen(f.step(page, poppy.ActionVerify, f.lastCode()), tt.screen)
		})
	}
}

func Test_PoppySignIn_decline(t *testing.T) {
	f := newSIFixture(t)
	page := f.start()
	res := f.step(page, poppy.ActionDecline, "")
	f.screen(res, poppy.ScreenDeclined)
	v := returnValues(t, res.ReturnURL)
	if !res.AutoReturn || v.Get("error") != "access_denied" || v.Get("iss") != siIssuer || v.Get("state") != "st-1" {
		t.Errorf("Wrong match. return: %s", res.ReturnURL)
	}
	f.screen(f.step(page, poppy.ActionSend, siPhone), poppy.ScreenDeclined)
	if f.sent() != 0 {
		t.Errorf("Wrong match. sent: %d", f.sent())
	}
}

func Test_PoppySignIn_approvalFailure(t *testing.T) {
	f := newSIFixture(t)
	page := f.toCode()
	page = f.step(page, poppy.ActionVerify, f.lastCode())

	gomock.InOrder(
		f.req.EXPECT().PoppyV1PoppyAuthorizationCodeCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
			Return(nil, errors.New("timeout")),
		f.req.EXPECT().PoppyV1PoppyAuthorizationCodeCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
			Return(&pmsignin.IssuedCode{Code: "c"}, nil),
	)
	res := f.step(page, poppy.ActionApprove, "")
	f.screen(res, poppy.ScreenApprove)
	if res.Note != poppy.PageNoteTryAgain {
		t.Errorf("Wrong match. note: %s", res.Note)
	}
	f.screen(f.step(res, poppy.ActionApprove, ""), poppy.ScreenDone)
}

func Test_PoppySignIn_parallelApprove(t *testing.T) {
	f := newSIFixture(t)
	page := f.toCode()
	page = f.step(page, poppy.ActionVerify, f.lastCode())

	f.req.EXPECT().PoppyV1PoppyAuthorizationCodeCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, uuid.UUID, string, string, string, []string, string, string) (*pmsignin.IssuedCode, error) {
			time.Sleep(200 * time.Millisecond)
			return &pmsignin.IssuedCode{Code: "c"}, nil
		}).Times(1)

	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			action := poppy.ActionApprove
			if i == 3 {
				time.Sleep(50 * time.Millisecond)
				action = poppy.ActionDecline
			}
			if res := f.step(page, action, ""); res.Screen != poppy.ScreenDone {
				t.Errorf("Wrong match. got: %s", res.Screen)
			}
		}()
	}
	wg.Wait()
}

func Test_PoppySignIn_approveOvertaken(t *testing.T) {
	f := newSIFixture(t)
	page := f.toCode()
	page = f.step(page, poppy.ActionVerify, f.lastCode())

	f.req.EXPECT().PoppyV1PoppyAuthorizationCodeCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&pmsignin.IssuedCode{Code: "c"}, nil).Times(1)

	// the second request runs to its end before the first one starts its approval
	c := f.faulty()
	var second *poppy.Page
	c.swapErr = func() error {
		c.swapErr = nil
		second = f.step(page, poppy.ActionApprove, "")
		return nil
	}
	first := f.step(page, poppy.ActionApprove, "")

	if second == nil {
		t.Fatalf("Wrong match. the second request did not run")
	}
	f.screen(second, poppy.ScreenDone)
	f.screen(first, poppy.ScreenDone)
	if first.ReturnURL != second.ReturnURL {
		t.Errorf("Wrong match. return: %s, %s", first.ReturnURL, second.ReturnURL)
	}
}

func Test_PoppySignIn_approveWhileApproving(t *testing.T) {
	f := newSIFixture(t)
	page := f.toCode()
	page = f.step(page, poppy.ActionVerify, f.lastCode())
	c := f.faulty()

	// the second request arrives while the first one creates the code
	var second <-chan *poppy.Page
	f.req.EXPECT().PoppyV1PoppyAuthorizationCodeCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, uuid.UUID, string, string, string, []string, string, string) (*pmsignin.IssuedCode, error) {
			second = f.whileWaiting(c, page, poppy.ActionApprove)
			return &pmsignin.IssuedCode{Code: "c"}, nil
		}).Times(1)
	first := f.step(page, poppy.ActionApprove, "")
	f.screen(first, poppy.ScreenDone)

	if second == nil {
		t.Fatalf("Wrong match. the second request did not run")
	}
	res := f.result(second)
	f.screen(res, poppy.ScreenDone)
	if first.ReturnURL != res.ReturnURL {
		t.Errorf("Wrong match. return: %s, %s", first.ReturnURL, res.ReturnURL)
	}
}

func Test_PoppySignIn_doubleVerifyOnTheLastTry(t *testing.T) {
	f := newSIFixture(t)
	page := f.toCode()
	for range 2 {
		f.step(page, poppy.ActionVerify, f.wrongCode())
	}
	code := f.lastCode()

	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if res := f.step(page, poppy.ActionVerify, code); res.Screen != poppy.ScreenApprove {
				t.Errorf("Wrong match. got: %s", res.Screen)
			}
		}()
	}
	wg.Wait()
}

func Test_PoppySignIn_declineAfterSettingsChange(t *testing.T) {
	f := newSIFixture(t)
	page := f.toCode()
	f.mu.Lock()
	f.poppy.SignInEnabled = false
	f.mu.Unlock()

	res := f.step(page, poppy.ActionDecline, "")
	f.screen(res, poppy.ScreenDeclined)
	if got := returnValues(t, res.ReturnURL).Get("error"); got != "access_denied" {
		t.Errorf("Wrong match. error: %s", got)
	}
}
