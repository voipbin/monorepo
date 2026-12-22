package server

import (
	"bytes"
	"io"

	commonoutline "monorepo/bin-common-handler/models/outline"

	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-api-manager/gens/openapi_server"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/sirupsen/logrus"
)

func (h *server) PostPoppiesIdSigningKeyRotate(c *gin.Context, id openapi_types.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostPoppiesIdSigningKeyRotate",
		"request_address": c.ClientIP,
		"poppy_id":        id,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	target := uuid.FromStringOrNil(id.String())
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	// the body is optional
	var req openapi_server.PostPoppiesIdSigningKeyRotateJSONBody
	raw, err := c.GetRawData()
	if err != nil {
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err))
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		c.Request.Body = io.NopCloser(bytes.NewReader(raw))
		if verr := decodePoppyBody(c, &req, false); verr != nil {
			log.Infof("Could not parse the request. err: %v", verr)
			abortWithError(c, verr)
			return
		}
	}
	revokePrevious := req.RevokePrevious != nil && *req.RevokePrevious

	res, err := h.serviceHandler.WebchatPoppySigningKeyRotate(c.Request.Context(), a, target, revokePrevious)
	if err != nil {
		log.Infof("Could not rotate the signing key. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PostPoppiesIdGrantsRevoke(c *gin.Context, id openapi_types.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostPoppiesIdGrantsRevoke",
		"request_address": c.ClientIP,
		"poppy_id":        id,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	target := uuid.FromStringOrNil(id.String())
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.WebchatPoppyGrantsRevoke(c.Request.Context(), a, target)
	if err != nil {
		log.Infof("Could not revoke the grants. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}
