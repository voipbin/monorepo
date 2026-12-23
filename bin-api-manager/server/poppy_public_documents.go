package server

import (
	"net/http"

	"monorepo/bin-api-manager/gens/openapi_server"
	"monorepo/bin-api-manager/pkg/serviceerrors"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
)

// RegisterDocumentRoutes registers the public route of the two documents of a domain, which the
// proxy of the domain fetches. It has its own limit middleware.
//
// The path parameter named slug holds the poppy id: gin allows one parameter name per position, and
// the other routes below /poppies use that name.
func (h *PoppyPublicServer) RegisterDocumentRoutes(app gin.IRouter, limit gin.HandlerFunc) {
	poppies := app.Group("/poppies")
	poppies.Use(limit)
	poppies.GET("/:slug/domains/:domain/documents/:name", h.GetDocument)
}

// GetDocument answers one document with the same bytes and content type as the management route.
// Every request that can not be answered gets one and the same 404.
func (h *PoppyPublicServer) GetDocument(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")

	// only the lowercase canonical form of an id is taken, so that a slug is never looked up
	rawID := c.Param("slug")
	id := uuid.FromStringOrNil(rawID)
	name := openapi_server.GetPoppiesIdDomainsDomainDocumentsNameParamsName(c.Param("name"))
	domain := c.Param("domain")
	if id == uuid.Nil || id.String() != rawID || !name.Valid() || domain == "" || len(domain) > poppyDomainMaxLength {
		abortWithServiceError(c, serviceerrors.ErrNotFound)
		return
	}

	res, err := h.serviceHandler.PoppyPublicDocuments(c.Request.Context(), id, domain)
	if err != nil {
		abortWithServiceError(c, err)
		return
	}

	content := res.PoppyJSON
	if name == openapi_server.OauthProtectedResource {
		content = res.OAuthProtectedResource
	}

	c.Data(http.StatusOK, "application/json; charset=utf-8", []byte(content))
}
