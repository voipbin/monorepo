package server

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

const (
	// poppyTokenBodyLimit is the largest request body of the token endpoint, in bytes.
	poppyTokenBodyLimit = 8 << 10

	poppyTokenContentType = "application/json;charset=UTF-8"

	// poppyRetryAfter is the Retry-After of a temporary failure, in seconds. It is well inside the time
	// in which a rotation of a refresh token can be repeated.
	poppyRetryAfter = "2"
)

// PoppyPublicServer serves the unauthenticated issuer routes of Poppy.
type PoppyPublicServer struct {
	serviceHandler servicehandler.ServiceHandler

	// deadline of a write of an event stream and the delay after which a blocked write closes its
	// connection. A zero value is the default.
	streamWriteTimeout time.Duration
	streamStallTimeout time.Duration
}

// NewPoppyPublicServer creates the server of the public Poppy issuer routes.
func NewPoppyPublicServer(serviceHandler servicehandler.ServiceHandler) *PoppyPublicServer {
	return &PoppyPublicServer{
		serviceHandler: serviceHandler,
	}
}

// RegisterRoutes registers the public routes. The same limit middleware value is applied to both
// groups, so a client address has one budget across all of them.
func (h *PoppyPublicServer) RegisterRoutes(app gin.IRouter, limit gin.HandlerFunc) {
	wellKnown := app.Group("/.well-known")
	wellKnown.Use(limit)
	wellKnown.GET("/oauth-authorization-server/poppies/:poppy_id", h.GetDiscovery)
	wellKnown.GET("/oauth-protected-resource/poppies/:poppy_id/conversations", h.GetProtectedResource)

	poppies := app.Group("/poppies")
	poppies.Use(limit)
	poppies.GET("/:poppy_id/jwks.json", h.GetJWKS)
	poppies.POST("/:poppy_id/token", h.PostToken)
	poppies.POST("/:poppy_id/revoke", h.PostRevoke)
}

// GetDiscovery answers the RFC 8414 metadata of the issuer of the poppy.
func (h *PoppyPublicServer) GetDiscovery(c *gin.Context) {
	c.Header("Cache-Control", "no-store")

	res, err := h.serviceHandler.PoppyPublicMetadataGet(c.Request.Context(), c.Param("poppy_id"))
	if err != nil {
		abortWithServiceError(c, err)
		return
	}

	c.JSON(http.StatusOK, res)
}

// GetProtectedResource answers the RFC 9728 lookup of the conversation endpoint: there is no such
// document, and the answer does not depend on the poppy.
func (h *PoppyPublicServer) GetProtectedResource(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	abortWithServiceError(c, serviceerrors.ErrNotFound)
}

// GetJWKS answers the public signing keys of the issuer of the poppy.
func (h *PoppyPublicServer) GetJWKS(c *gin.Context) {
	c.Header("Cache-Control", "no-store")

	res, err := h.serviceHandler.PoppyPublicJWKS(c.Request.Context(), c.Param("poppy_id"))
	if err != nil {
		abortPoppyOAuth(c, err)
		return
	}

	c.JSON(http.StatusOK, res)
}

// PostRevoke is the revocation endpoint (RFC 7009). A configuration that never had sign-in answers
// every request with an empty 200 and does not read the body.
func (h *PoppyPublicServer) PostRevoke(c *gin.Context) {
	c.Header("Cache-Control", "no-store")

	signIn, err := h.serviceHandler.PoppyPublicSignIn(c.Request.Context(), c.Param("poppy_id"))
	if err != nil {
		abortPoppyOAuth(c, err)
		return
	}
	if !signIn.Active {
		c.Status(http.StatusOK)
		return
	}

	form, err := poppyForm(c, "token", "client_id", "client_assertion_type", "client_assertion")
	if err != nil {
		abortPoppyOAuth(c, err)
		return
	}
	if err := h.serviceHandler.PoppyPublicRevoke(c.Request.Context(), signIn, &poppy.RevokeRequest{
		Token:               form.Get("token"),
		ClientID:            form.Get("client_id"),
		ClientAssertionType: form.Get("client_assertion_type"),
		ClientAssertion:     form.Get("client_assertion"),
	}); err != nil {
		abortPoppyOAuth(c, err)
		return
	}

	c.Status(http.StatusOK)
}

// PostToken is the token endpoint. A configuration that never had sign-in issued no refresh token: a
// refresh_token grant is invalid_grant and any other grant is unsupported_grant_type.
func (h *PoppyPublicServer) PostToken(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")

	signIn, err := h.serviceHandler.PoppyPublicSignIn(c.Request.Context(), c.Param("poppy_id"))
	if err != nil {
		countPoppyToken("", err)
		abortPoppyOAuth(c, err)
		return
	}

	res, grantType, err := h.poppyToken(c, signIn)
	countPoppyToken(grantType, err)
	if err != nil {
		abortPoppyOAuth(c, err)
		return
	}

	c.JSON(http.StatusOK, res)
}

// poppyToken reads the token request and answers it. The grant type is empty when the form could not be read.
func (h *PoppyPublicServer) poppyToken(c *gin.Context, signIn *poppy.SignIn) (*poppy.TokenResponse, string, error) {
	single := []string{"grant_type"}
	if signIn.Active {
		single = append(single, "client_id", "client_assertion_type", "client_assertion",
			"code", "redirect_uri", "code_verifier", "device_code", "refresh_token", "scope")
	}
	form, err := poppyForm(c, single...)
	if err != nil {
		return nil, "", err
	}
	grantType := form.Get("grant_type")

	if !signIn.Active {
		switch grantType {
		case "":
			return nil, grantType, poppy.NewOAuthError(poppy.OAuthInvalidRequest)
		case poppy.GrantTypeRefreshToken:
			return nil, grantType, poppy.NewOAuthError(poppy.OAuthInvalidGrant)
		default:
			return nil, grantType, poppy.NewOAuthError(poppy.OAuthUnsupportedGrantType)
		}
	}

	res, err := h.serviceHandler.PoppyPublicToken(c.Request.Context(), signIn, &poppy.TokenRequest{
		GrantType:           grantType,
		ClientID:            form.Get("client_id"),
		ClientAssertionType: form.Get("client_assertion_type"),
		ClientAssertion:     form.Get("client_assertion"),
		Code:                form.Get("code"),
		RedirectURI:         form.Get("redirect_uri"),
		CodeVerifier:        form.Get("code_verifier"),
		DeviceCode:          form.Get("device_code"),
		RefreshToken:        form.Get("refresh_token"),
		Scope:               form.Get("scope"),
		Resources:           form["resource"],
	})

	return res, grantType, err
}

// poppyForm reads the form of a token or revocation request. Only the request body is read; a value
// in the URL query is ignored. Each of the single parameters is given at most once (RFC 6749 3.2).
func poppyForm(c *gin.Context, single ...string) (url.Values, error) {
	invalid := poppy.NewOAuthError(poppy.OAuthInvalidRequest)

	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		return nil, invalid
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, poppyTokenBodyLimit)
	if err := c.Request.ParseForm(); err != nil {
		return nil, invalid
	}
	for _, name := range single {
		if len(c.Request.PostForm[name]) > 1 {
			return nil, invalid
		}
	}

	return c.Request.PostForm, nil
}

// abortPoppyOAuth answers an error of the token, revocation or key set route. An OAuth error has the
// form of RFC 6749 5.2; every other error, the 404 of an unserved poppy among them, the common one.
// Nothing of the request is logged but the address and the code.
func abortPoppyOAuth(c *gin.Context, err error) {
	var oe *poppy.OAuthError
	if !errors.As(err, &oe) {
		abortWithServiceError(c, err)
		return
	}

	logrus.WithFields(logrus.Fields{
		"func":            "abortPoppyOAuth",
		"request_address": c.ClientIP(),
		"path":            c.FullPath(),
		"poppy_id":        c.Param("poppy_id"),
	}).Infof("Refused the request. error: %s", oe.Code)

	switch oe.Status {
	case http.StatusServiceUnavailable:
		c.Header("Retry-After", poppyRetryAfter)
	case http.StatusTooManyRequests:
		c.Header("Retry-After", strconv.FormatInt(int64(max(oe.RetryAfter+time.Second-1, time.Second)/time.Second), 10))
	}
	c.Abort()
	c.Data(oe.Status, poppyTokenContentType, []byte(`{"error":"`+oe.Code+`"}`))
}
