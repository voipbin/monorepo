package poppyintegration

import (
	"crypto/sha256"
	"encoding/base64"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// screens of the sign-in pages, told apart by the form or the heading they carry
const (
	screenPhone    = "phone"
	screenCode     = "code"
	screenApprove  = "approve"
	screenReview   = "review"
	screenUserCode = "user_code"
	screenDone     = "done"
	screenDeclined = "declined"
)

var screenMarkers = map[string]string{
	screenPhone:    `name="action" value="send"`,
	screenCode:     `name="action" value="verify"`,
	screenApprove:  `name="action" value="approve"`,
	screenReview:   `name="action" value="continue"`,
	screenUserCode: `name="action" value="lookup"`,
	screenDone:     `<h1>Approved`,
	screenDeclined: `<h1>You declined`,
}

var (
	regFlow   = regexp.MustCompile(`name="flow" value="([^"]*)"`)
	regCSRF   = regexp.MustCompile(`name="csrf" value="([^"]*)"`)
	regReturn = regexp.MustCompile(`<a class="btn [a-z]+" href="([^"]*)"`)
)

// browser is the browser of the user on the sign-in pages of one flow.
type browser struct {
	f      *fixture
	path   string // "/authorize" or "/device"
	cookie *http.Cookie
	body   string
}

func (f *fixture) browser(path string) *browser {
	return &browser{f: f, path: path}
}

func (b *browser) do(t *testing.T, req *http.Request) {
	t.Helper()

	if b.cookie != nil {
		req.AddCookie(b.cookie)
	}
	res := httptest.NewRecorder()
	b.f.router.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("wrong status of the page. got: %d, body: %s", res.Code, res.Body.String())
	}
	if cookies := res.Result().Cookies(); len(cookies) > 0 {
		b.cookie = cookies[0]
	}
	b.body = res.Body.String()
}

func (b *browser) open(t *testing.T, query url.Values) {
	t.Helper()

	b.do(t, httptest.NewRequest(http.MethodGet, "/poppies/"+poppyPathID+b.path+"?"+query.Encode(), nil))
}

// submit sends a form of the page on the screen, with the hidden values of the page.
func (b *browser) submit(t *testing.T, action string, values ...string) {
	t.Helper()

	form := url.Values{"action": {action}, "csrf": {b.find(t, regCSRF)}}
	if m := regFlow.FindStringSubmatch(b.body); m != nil {
		form.Set("flow", m[1])
	}
	for i := 0; i+1 < len(values); i += 2 {
		form.Set(values[i], values[i+1])
	}

	req := httptest.NewRequest(http.MethodPost, "/poppies/"+poppyPathID+b.path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	b.do(t, req)
}

func (b *browser) find(t *testing.T, re *regexp.Regexp) string {
	t.Helper()

	m := re.FindStringSubmatch(b.body)
	if m == nil {
		t.Fatalf("the page does not have %s. body: %s", re, b.body)
	}

	return html.UnescapeString(m[1])
}

func (b *browser) wantScreen(t *testing.T, screen string) {
	t.Helper()

	if !strings.Contains(b.body, screenMarkers[screen]) {
		t.Fatalf("wrong screen. expect: %s, body: %s", screen, b.body)
	}
}

// wantWrongCode checks that the page refused the text code and offers to try again.
func (b *browser) wantWrongCode(t *testing.T) {
	t.Helper()

	b.wantScreen(t, screenCode)
	if !strings.Contains(b.body, `id="code-error"`) {
		t.Fatalf("the wrong code was not refused. body: %s", b.body)
	}
}

// wrongCode returns a six digit code that differs from the sent one.
func wrongCode(code string) string {
	if code[0] == '9' {
		return "0" + code[1:]
	}

	return string(code[0]+1) + code[1:]
}

// authorize opens the authorization request of Direct Sign-In.
func (f *fixture) authorize(t *testing.T) *browser {
	t.Helper()

	return f.authorizeAt(t, screenMarkers[screenPhone])
}

// authorizeAt opens the authorization request and expects the marker on the first page.
func (f *fixture) authorizeAt(t *testing.T, marker string) *browser {
	t.Helper()

	sum := sha256.Sum256([]byte(codeVerifier))
	b := f.browser("/authorize")
	b.open(t, url.Values{
		"response_type":         {"code"},
		"client_id":             {f.agent.clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {scopeRead + " " + scopeCancel},
		"state":                 {"state-1"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	})
	if !strings.Contains(b.body, marker) {
		t.Fatalf("wrong first screen. expect: %s, body: %s", marker, b.body)
	}

	return b
}

// authorizationCode reads the authorization code of the way back to the agent.
func (b *browser) authorizationCode(t *testing.T) string {
	t.Helper()

	b.wantScreen(t, screenDone)
	u, err := url.Parse(b.find(t, regReturn))
	if err != nil || !strings.HasPrefix(u.String(), redirectURI+"?") {
		t.Fatalf("wrong return URL. got: %s, err: %v", u, err)
	}
	q := u.Query()
	if q.Get("state") != "state-1" || q.Get("iss") != issuer || q.Get("code") == "" {
		t.Fatalf("wrong answer to the agent. got: %s", u.RawQuery)
	}

	return q.Get("code")
}
