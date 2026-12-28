package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppymetrics"
	"monorepo/bin-api-manager/pkg/serviceerrors"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

// The pages of the Poppy sign-in. No script, forms only, one style block.

//go:embed poppypages
var poppyPageFiles embed.FS

const (
	// poppyBrowserCookie binds the flows of the sign-in pages to one browser.
	poppyBrowserCookie = "__Host-poppy_browser"
)

var (
	poppyPageTemplate = template.Must(template.ParseFS(poppyPageFiles, "poppypages/page.html"))

	poppyStyleElement, poppyPagePolicy = poppyStyle()

	regPoppyBrowserID = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

// poppyStyle returns the style element of the pages and the content security policy that allows
// exactly it.
func poppyStyle() (template.HTML, string) {
	css, err := poppyPageFiles.ReadFile("poppypages/style.css")
	if err != nil {
		panic(err)
	}
	content := "\n" + string(css)
	sum := sha256.Sum256([]byte(content))
	policy := "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) +
		"'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

	return template.HTML("<style>" + content + "</style>"), policy // #nosec G203 -- a file of the binary
}

// poppyPageData is a page with the values only the rendering needs.
type poppyPageData struct {
	*poppy.Page
	Style    template.HTML
	WaitText string
}

// poppyWaitText writes a waiting time, rounded up.
func poppyWaitText(d time.Duration) string {
	unit, name := time.Second, "second"
	switch {
	case d > time.Hour:
		unit, name = time.Hour, "hour"
	case d > time.Minute:
		unit, name = time.Minute, "minute"
	}

	n := int64((d + unit - 1) / unit)
	if n <= 1 {
		return "1 " + name
	}

	return fmt.Sprintf("%d %ss", n, name)
}

func renderPoppyPage(page *poppy.Page) ([]byte, error) {
	var buf bytes.Buffer
	if err := poppyPageTemplate.ExecuteTemplate(&buf, "page", &poppyPageData{
		Page:     page,
		Style:    poppyStyleElement,
		WaitText: poppyWaitText(page.Wait),
	}); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// RegisterSignInRoutes registers the pages of the sign-in and the device authorization endpoint.
func (h *PoppyPublicServer) RegisterSignInRoutes(app gin.IRouter, limit gin.HandlerFunc) {
	poppies := app.Group("/poppies")
	poppies.Use(limit)
	poppies.GET("/:poppy_id/authorize", h.GetAuthorize)
	poppies.POST("/:poppy_id/authorize", h.PostAuthorize)
	poppies.POST("/:poppy_id/device_authorization", h.PostDeviceAuthorization)
	poppies.GET("/:poppy_id/device", h.GetDevice)
	poppies.POST("/:poppy_id/device", h.PostDevice)
}

// GetAuthorize is the authorization endpoint of Direct Sign-In.
func (h *PoppyPublicServer) GetAuthorize(c *gin.Context) {
	setPoppyPageHeaders(c)
	caller, err := poppyCaller(c, true)
	if err != nil {
		abortWithServiceError(c, err)
		return
	}

	query := c.Request.URL.Query()
	req := &poppy.AuthorizeRequest{
		ResponseType:        query.Get("response_type"),
		ClientID:            query.Get("client_id"),
		RedirectURI:         query.Get("redirect_uri"),
		Scope:               query.Get("scope"),
		State:               query.Get("state"),
		CodeChallenge:       query.Get("code_challenge"),
		CodeChallengeMethod: query.Get("code_challenge_method"),
		Resources:           query["resource"],
	}
	for name, values := range query {
		if name != "resource" && len(values) > 1 {
			req.Repeated = true
		}
	}

	h.answerPoppyPage(c, false, func(ctx context.Context) (*poppy.Page, error) {
		return h.serviceHandler.PoppyAuthorizeStart(ctx, c.Param("poppy_id"), caller, req)
	})
}

// PostAuthorize takes every form of Direct Sign-In.
func (h *PoppyPublicServer) PostAuthorize(c *gin.Context) {
	setPoppyPageHeaders(c)
	caller, err := poppyCaller(c, false)
	if err != nil {
		abortWithServiceError(c, err)
		return
	}
	in := poppyPageInput(c)

	h.answerPoppyPage(c, false, func(ctx context.Context) (*poppy.Page, error) {
		return h.serviceHandler.PoppyAuthorizeStep(ctx, c.Param("poppy_id"), caller, in)
	})
}

// GetDevice is the verification page of Device Sign-In. Opening it approves nothing.
func (h *PoppyPublicServer) GetDevice(c *gin.Context) {
	setPoppyPageHeaders(c)
	caller, err := poppyCaller(c, true)
	if err != nil {
		abortWithServiceError(c, err)
		return
	}
	userCode := c.Query("user_code")

	h.answerPoppyPage(c, true, func(ctx context.Context) (*poppy.Page, error) {
		return h.serviceHandler.PoppyDeviceStart(ctx, c.Param("poppy_id"), caller, userCode)
	})
}

// PostDevice takes every form of Device Sign-In.
func (h *PoppyPublicServer) PostDevice(c *gin.Context) {
	setPoppyPageHeaders(c)
	caller, err := poppyCaller(c, false)
	if err != nil {
		abortWithServiceError(c, err)
		return
	}
	in := poppyPageInput(c)

	h.answerPoppyPage(c, true, func(ctx context.Context) (*poppy.Page, error) {
		return h.serviceHandler.PoppyDeviceStep(ctx, c.Param("poppy_id"), caller, in)
	})
}

// PostDeviceAuthorization is the device authorization endpoint (RFC 8628 3.1).
func (h *PoppyPublicServer) PostDeviceAuthorization(c *gin.Context) {
	c.Header("Cache-Control", "no-store")

	form, err := poppyForm(c, "client_id", "client_assertion_type", "client_assertion", "scope")
	if err != nil {
		countPoppyDeviceAuthorization(err)
		abortPoppyOAuth(c, err)
		return
	}
	res, err := h.serviceHandler.PoppyDeviceAuthorization(c.Request.Context(), c.Param("poppy_id"), &poppy.DeviceAuthorizationRequest{
		ClientID:            form.Get("client_id"),
		ClientAssertionType: form.Get("client_assertion_type"),
		ClientAssertion:     form.Get("client_assertion"),
		Scope:               form.Get("scope"),
		Resources:           form["resource"],
	})
	countPoppyDeviceAuthorization(err)
	if err != nil {
		abortPoppyOAuth(c, err)
		return
	}

	c.JSON(http.StatusOK, res)
}

// answerPoppyPage renders the page and counts it. A poppy that is not served answers like the other
// public routes and is not counted.
func (h *PoppyPublicServer) answerPoppyPage(c *gin.Context, device bool, get func(ctx context.Context) (*poppy.Page, error)) {
	page, err := get(c.Request.Context())
	if err != nil {
		if !errors.Is(err, serviceerrors.ErrNotFound) {
			poppymetrics.SignInPage(device, poppymetrics.ScreenError, "", "")
		}
		abortWithServiceError(c, err)
		return
	}

	body, err := renderPoppyPage(page)
	if err != nil {
		poppymetrics.SignInPage(device, poppymetrics.ScreenError, "", "")
		logrus.WithFields(logrus.Fields{"func": "answerPoppyPage", "screen": page.Screen}).Errorf("Could not render the page. err: %v", err)
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}

	poppymetrics.SignInPage(device, string(page.Screen), string(page.Error), string(page.Note))
	c.Data(http.StatusOK, "text/html; charset=utf-8", body)
}

func setPoppyPageHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Content-Security-Policy", poppyPagePolicy)
}

// poppyCaller returns the browser of the request. A page that is opened gives a browser without the
// cookie a new one; an existing one is kept, so that several tabs work side by side.
func poppyCaller(c *gin.Context, issue bool) (*poppy.SignInCaller, error) {
	res := &poppy.SignInCaller{
		Address: poppyClientAddress(c.Request),
	}

	if cookie, err := c.Request.Cookie(poppyBrowserCookie); err == nil && regPoppyBrowserID.MatchString(cookie.Value) {
		res.BrowserID = cookie.Value
		return res, nil
	}
	if !issue {
		return res, nil
	}

	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, errors.New("could not create a browser id")
	}
	res.BrowserID = base64.RawURLEncoding.EncodeToString(b)
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     poppyBrowserCookie,
		Value:    res.BrowserID,
		Path:     "/",
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})

	return res, nil
}

// poppyClientAddress is the address the sign-in limits count: the peer of the connection, or, when
// the peer is a private or loopback address, the last value of X-Forwarded-For. An IPv6 address
// counts by its /64 prefix.
func poppyClientAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	addr = addr.Unmap()

	if lines := r.Header.Values("X-Forwarded-For"); len(lines) > 0 && (addr.IsPrivate() || addr.IsLoopback()) {
		values := strings.Split(lines[len(lines)-1], ",")
		if forwarded, errParse := netip.ParseAddr(strings.TrimSpace(values[len(values)-1])); errParse == nil {
			addr = forwarded.Unmap()
		}
	}

	if addr.Is6() {
		if prefix, errPrefix := addr.WithZone("").Prefix(64); errPrefix == nil {
			return prefix.String()
		}
	}

	return addr.String()
}

// poppyPageInput reads a submitted form. A form that can not be read is empty, which no page accepts.
func poppyPageInput(c *gin.Context) *poppy.PageInput {
	form, err := poppyForm(c, "action", "flow", "csrf", "phone", "email", "code", "user_code")
	if err != nil {
		return &poppy.PageInput{}
	}

	return &poppy.PageInput{
		Action:   form.Get("action"),
		FlowID:   form.Get("flow"),
		CSRF:     form.Get("csrf"),
		Phone:    form.Get("phone"),
		Email:    form.Get("email"),
		Code:     form.Get("code"),
		UserCode: form.Get("user_code"),
	}
}
