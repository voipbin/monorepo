package server

import (
	"mime"
	"net/http"
	"time"

	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

const (
	// poppyTokenBodyLimit is the largest request body of the token endpoint, in bytes.
	poppyTokenBodyLimit = 8 << 10

	poppyTokenContentType = "application/json;charset=UTF-8"

	poppyTokenErrInvalidRequest       = "invalid_request"
	poppyTokenErrInvalidGrant         = "invalid_grant"
	poppyTokenErrUnsupportedGrantType = "unsupported_grant_type"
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
	wellKnown.GET("/oauth-authorization-server/poppies/:slug", h.GetDiscovery)
	wellKnown.GET("/oauth-protected-resource/poppies/:slug/conversations", h.GetProtectedResource)

	poppies := app.Group("/poppies")
	poppies.Use(limit)
	poppies.POST("/:slug/token", h.PostToken)
	poppies.POST("/:slug/revoke", h.PostRevoke)
}

// GetDiscovery answers the RFC 8414 metadata of the issuer of the slug.
func (h *PoppyPublicServer) GetDiscovery(c *gin.Context) {
	c.Header("Cache-Control", "no-store")

	res, err := h.serviceHandler.PoppyPublicMetadataGet(c.Request.Context(), c.Param("slug"))
	if err != nil {
		abortWithServiceError(c, err)
		return
	}

	c.JSON(http.StatusOK, res)
}

// GetProtectedResource answers the RFC 9728 lookup of the conversation endpoint: there is no such
// document, and the answer does not depend on the slug.
func (h *PoppyPublicServer) GetProtectedResource(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	abortWithServiceError(c, serviceerrors.ErrNotFound)
}

// PostRevoke answers every revocation request of a served slug with an empty 200. The body is not read.
func (h *PoppyPublicServer) PostRevoke(c *gin.Context) {
	c.Header("Cache-Control", "no-store")

	if err := h.serviceHandler.PoppyPublicServe(c.Request.Context(), c.Param("slug")); err != nil {
		abortWithServiceError(c, err)
		return
	}

	c.Status(http.StatusOK)
}

// PostToken is the token endpoint. No refresh token is ever issued, so a refresh_token grant is
// invalid_grant and any other grant is unsupported_grant_type.
func (h *PoppyPublicServer) PostToken(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")

	log := logrus.WithFields(logrus.Fields{
		"func":            "PostToken",
		"request_address": c.ClientIP(),
	})

	if err := h.serviceHandler.PoppyPublicServe(c.Request.Context(), c.Param("slug")); err != nil {
		abortWithServiceError(c, err)
		return
	}

	code := poppyTokenError(c)
	log.Infof("Answered the token request. error: %s", code)
	c.Data(http.StatusBadRequest, poppyTokenContentType, []byte(`{"error":"`+code+`"}`))
}

// poppyTokenError reads the token request and returns the error code to answer.
// Only the request body is read; a value in the URL query is ignored.
func poppyTokenError(c *gin.Context) string {
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		return poppyTokenErrInvalidRequest
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, poppyTokenBodyLimit)
	if err := c.Request.ParseForm(); err != nil {
		return poppyTokenErrInvalidRequest
	}

	grantTypes := c.Request.PostForm["grant_type"]
	if len(grantTypes) != 1 || grantTypes[0] == "" {
		return poppyTokenErrInvalidRequest
	}

	if grantTypes[0] == "refresh_token" {
		return poppyTokenErrInvalidGrant
	}

	return poppyTokenErrUnsupportedGrantType
}
