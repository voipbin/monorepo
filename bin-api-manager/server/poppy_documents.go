package server

import (
	"net/http"

	"monorepo/bin-api-manager/gens/openapi_server"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/sirupsen/logrus"
)

// poppyDomainMaxLength is the longest domain name (RFC 1035).
const poppyDomainMaxLength = 253

// poppyDocumentsLoad runs the checks both document routes share and fetches the documents.
// It returns false after it has answered the error.
func (h *server) poppyDocumentsLoad(c *gin.Context, log *logrus.Entry, id openapi_types.UUID, domain string) (*wcpoppy.Documents, bool) {
	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return nil, false
	}

	target := uuid.FromStringOrNil(id.String())
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return nil, false
	}

	if domain == "" || len(domain) > poppyDomainMaxLength {
		log.Error("The domain is out of range.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_REQUEST_PARAMETER", "Invalid format for parameter domain."))
		return nil, false
	}

	res, err := h.serviceHandler.PoppyDocumentsGet(c.Request.Context(), a, target, domain)
	if err != nil {
		log.Infof("Could not get the poppy documents. err: %v", err)
		abortWithServiceError(c, err)
		return nil, false
	}

	if res == nil {
		log.Error("The documents are empty.")
		abortWithError(c, cerrors.NotFound(commonoutline.ServiceNameAPIManager, "RESOURCE_NOT_FOUND", "The requested resource was not found."))
		return nil, false
	}

	return res, true
}

// GetPoppiesIdDomainsDomainDocuments answers both documents of one domain as JSON.
func (h *server) GetPoppiesIdDomainsDomainDocuments(c *gin.Context, id openapi_types.UUID, domain string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetPoppiesIdDomainsDomainDocuments",
		"request_address": c.ClientIP(),
		"poppy_id":        id,
	})

	res, ok := h.poppyDocumentsLoad(c, log, id, domain)
	if !ok {
		return
	}

	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, res)
}

// GetPoppiesIdDomainsDomainDocumentsName answers one document as a file with the exact bytes to publish.
func (h *server) GetPoppiesIdDomainsDomainDocumentsName(c *gin.Context, id openapi_types.UUID, domain string, name openapi_server.GetPoppiesIdDomainsDomainDocumentsNameParamsName) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetPoppiesIdDomainsDomainDocumentsName",
		"request_address": c.ClientIP(),
		"poppy_id":        id,
		"name":            name,
	})

	if !name.Valid() {
		log.Error("The document name is not known.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_REQUEST_PARAMETER", "Invalid format for parameter name."))
		return
	}

	res, ok := h.poppyDocumentsLoad(c, log, id, domain)
	if !ok {
		return
	}

	content := res.PoppyJSON
	if name == openapi_server.OauthProtectedResource {
		content = res.OAuthProtectedResource
	}

	c.Header("Content-Disposition", `attachment; filename="`+string(name)+`"`)
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "application/json; charset=utf-8", []byte(content))
}
