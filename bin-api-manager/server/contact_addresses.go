package server

import (
	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	openapi_types "github.com/oapi-codegen/runtime/types"

	openapi_server "monorepo/bin-api-manager/gens/openapi_server"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	cmcontact "monorepo/bin-contact-manager/models/contact"
)

func (h *server) GetContactAddresses(c *gin.Context, params openapi_server.GetContactAddressesParams) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetContactAddresses",
		"request_address": c.ClientIP(),
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}

	filters := map[string]any{}
	unresolved := params.Unresolved != nil && *params.Unresolved
	if unresolved {
		filters["unresolved"] = true
	}
	// unresolved wins over contact_id
	if !unresolved && params.ContactId != nil {
		cid := uuid.UUID(*params.ContactId)
		if cid != uuid.Nil {
			filters["contact_id"] = cid
		}
	}
	if params.Target != nil && *params.Target != "" {
		filters["target"] = *params.Target
	}
	if params.Type != nil {
		filters["type"] = string(*params.Type)
	}

	pageToken := ""
	if params.PageToken != nil {
		pageToken = *params.PageToken
	}
	pageSize := uint64(20)
	if params.PageSize != nil {
		pageSize = uint64(*params.PageSize)
	}

	tmps, err := h.serviceHandler.ContactAddressList(c.Request.Context(), a, filters, pageToken, pageSize)
	if err != nil {
		log.Errorf("Could not list contact addresses. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	items := make([]*cmcontact.Address, len(tmps))
	for i := range tmps {
		items[i] = &tmps[i]
	}

	nextToken := ""
	if len(items) > 0 {
		if items[len(items)-1].TMCreate != nil {
			nextToken = items[len(items)-1].TMCreate.UTC().Format("2006-01-02T15:04:05.000000Z")
		}
	}

	res := GenerateListResponse(items, nextToken)
	c.JSON(200, res)
}

func (h *server) PostContactAddresses(c *gin.Context) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostContactAddresses",
		"request_address": c.ClientIP(),
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}

	var req openapi_server.PostContactAddressesJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err))
		return
	}

	contactID := uuid.Nil
	if req.ContactId != nil {
		contactID = uuid.UUID(*req.ContactId)
	}

	isPrimary := false
	if req.IsPrimary != nil {
		isPrimary = *req.IsPrimary
	}

	if contactID == uuid.Nil && isPrimary {
		log.Error("An unresolved address (no contact_id) cannot be primary.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_IS_PRIMARY", "An unresolved address (no contact_id) cannot be primary."))
		return
	}

	name := ""
	if req.Name != nil {
		name = *req.Name
	}
	detail := ""
	if req.Detail != nil {
		detail = *req.Detail
	}

	res, err := h.serviceHandler.ContactAddressCreateIndependent(c.Request.Context(), a, contactID, string(req.Type), req.Target, isPrimary, name, detail)
	if err != nil {
		log.Errorf("Could not create contact address. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(201, res)
}

func (h *server) GetContactAddressesId(c *gin.Context, id openapi_types.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetContactAddressesId",
		"request_address": c.ClientIP(),
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}

	addressID := uuid.UUID(id)
	if addressID == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.ContactAddressGet(c.Request.Context(), a, addressID)
	if err != nil {
		log.Errorf("Could not get contact address. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PutContactAddressesId(c *gin.Context, id openapi_types.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PutContactAddressesId",
		"request_address": c.ClientIP(),
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}

	addressID := uuid.UUID(id)
	if addressID == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	var req openapi_server.PutContactAddressesIdJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err))
		return
	}

	fields := map[string]any{}
	if req.Target != nil {
		fields["target"] = *req.Target
	}
	if req.IsPrimary != nil {
		fields["is_primary"] = *req.IsPrimary
	}
	if req.Name != nil {
		fields["name"] = *req.Name
	}
	if req.Detail != nil {
		fields["detail"] = *req.Detail
	}

	res, err := h.serviceHandler.ContactAddressUpdateIndependent(c.Request.Context(), a, addressID, fields)
	if err != nil {
		log.Errorf("Could not update contact address. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) DeleteContactAddressesId(c *gin.Context, id openapi_types.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "DeleteContactAddressesId",
		"request_address": c.ClientIP(),
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}

	addressID := uuid.UUID(id)
	if addressID == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.ContactAddressDeleteIndependent(c.Request.Context(), a, addressID)
	if err != nil {
		log.Errorf("Could not delete contact address. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PostContactAddressesIdClaim(c *gin.Context, id openapi_types.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostContactAddressesIdClaim",
		"request_address": c.ClientIP(),
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}

	addressID := uuid.UUID(id)
	if addressID == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	var req openapi_server.PostContactAddressesIdClaimJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err))
		return
	}

	contactID := uuid.UUID(req.ContactId)
	if contactID == uuid.Nil {
		log.Error("Could not parse the contact_id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_CONTACT_ID", "The provided contact_id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.ContactAddressClaim(c.Request.Context(), a, addressID, contactID, req.Force != nil && *req.Force)
	if err != nil {
		log.Errorf("Could not claim contact address. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}
