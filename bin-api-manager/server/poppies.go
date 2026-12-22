package server

import (
	"encoding/json"
	"strings"

	"monorepo/bin-api-manager/gens/openapi_server"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	wcpoppy "monorepo/bin-webchat-manager/models/poppy"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/sirupsen/logrus"
)

// decodePoppyBody reads the request body once and decodes it into dst.
// A body that is empty, is not a JSON object (an array, a string, a number or null),
// or does not fit the type of dst is INVALID_JSON_BODY. When rejectSlug is true a
// top-level "slug" key of any case and any value is SLUG_NOT_CHANGEABLE: the key is
// looked for in the raw object first, because the typed decoder would ignore it
// silently and the caller would believe that the slug was changed.
func decodePoppyBody(c *gin.Context, dst any, rejectSlug bool) *cerrors.VoipbinError {
	raw, err := c.GetRawData()
	if err != nil {
		return cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err)
	}

	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil || keys == nil {
		return cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err)
	}

	if rejectSlug {
		for k := range keys {
			if strings.EqualFold(k, "slug") {
				return cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "SLUG_NOT_CHANGEABLE", "The slug cannot be changed.")
			}
		}
	}

	if err := json.Unmarshal(raw, dst); err != nil {
		return cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err)
	}

	return nil
}

// parsePoppyFlowID parses an optional flow id. An omitted or null value is the nil
// uuid (no flow). A value that is not a UUID, the empty string included, is
// INVALID_FLOW_ID: turning it into the nil uuid would silently clear a stored flow.
func parsePoppyFlowID(v *string) (uuid.UUID, *cerrors.VoipbinError) {
	if v == nil {
		return uuid.Nil, nil
	}

	res, err := uuid.FromString(*v)
	if err != nil {
		return uuid.Nil, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_FLOW_ID", "The flow id is not a valid UUID.")
	}

	return res, nil
}

// poppySignInChange returns the sign-in settings of the request. A field that is omitted or null
// stays nil: the stored value is kept.
func poppySignInChange(req *openapi_server.PutPoppiesIdJSONBody) wcpoppy.SignInChange {
	res := wcpoppy.SignInChange{
		Enabled:        req.SignInEnabled,
		SourceNumber:   req.SignInSourceNumber,
		DailySendLimit: req.SignInDailySendLimit,
	}

	if req.SignInScopes != nil {
		scopes := make([]wcpoppy.Scope, 0, len(*req.SignInScopes))
		for _, s := range *req.SignInScopes {
			scopes = append(scopes, wcpoppy.Scope{
				Name:        s.Name,
				Description: s.Description,
				Risk:        wcpoppy.ScopeRisk(s.Risk),
				ScopeHints: wcpoppy.ScopeHints{
					Changes:      wcpoppy.ScopeChanges(s.ScopeHints.Changes),
					PersonalData: s.ScopeHints.PersonalData,
				},
			})
		}
		res.Scopes = &scopes
	}

	return res
}

func derefStrings(v *[]string) []string {
	if v == nil {
		return nil
	}

	return *v
}

func derefString(v *string) string {
	if v == nil {
		return ""
	}

	return *v
}

func (h *server) GetPoppies(c *gin.Context, params openapi_server.GetPoppiesParams) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetPoppies",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	pageSize := uint64(100)
	if params.PageSize != nil {
		pageSize = uint64(*params.PageSize)
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 100
		log.Debugf("Invalid requested page size. Set to default. page_size: %d", pageSize)
	}

	pageToken := ""
	if params.PageToken != nil {
		pageToken = *params.PageToken
	}

	tmps, err := h.serviceHandler.WebchatPoppyList(c.Request.Context(), a, pageSize, pageToken)
	if err != nil {
		log.Errorf("Could not get poppies info. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	nextToken := ""
	if len(tmps) > 0 {
		if tmps[len(tmps)-1].TMCreate != nil {
			nextToken = tmps[len(tmps)-1].TMCreate.UTC().Format("2006-01-02T15:04:05.000000Z")
		}
	}

	res := GenerateListResponse(tmps, nextToken)
	c.JSON(200, res)
}

func (h *server) PostPoppies(c *gin.Context) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostPoppies",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	var req openapi_server.PostPoppiesJSONBody
	if verr := decodePoppyBody(c, &req, false); verr != nil {
		log.Errorf("Could not parse the request. err: %v", verr)
		abortWithError(c, verr)
		return
	}

	sessionFlowID, verr := parsePoppyFlowID(req.SessionFlowId)
	if verr != nil {
		log.Infof("Invalid session_flow_id in request. err: %v", verr)
		abortWithError(c, verr)
		return
	}

	messageFlowID, verr := parsePoppyFlowID(req.MessageFlowId)
	if verr != nil {
		log.Infof("Invalid message_flow_id in request. err: %v", verr)
		abortWithError(c, verr)
		return
	}

	res, err := h.serviceHandler.WebchatPoppyCreate(
		c.Request.Context(),
		a,
		req.Name,
		req.Slug,
		derefString(req.OrganizationName),
		derefString(req.AgentDescription),
		derefStrings(req.Domains),
		sessionFlowID,
		messageFlowID,
	)
	if err != nil {
		log.Errorf("Could not create a poppy. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) GetPoppiesId(c *gin.Context, id openapi_types.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetPoppiesId",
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

	res, err := h.serviceHandler.WebchatPoppyGet(c.Request.Context(), a, target)
	if err != nil {
		log.Infof("Could not get the poppy info. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PutPoppiesId(c *gin.Context, id openapi_types.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PutPoppiesId",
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

	var req openapi_server.PutPoppiesIdJSONBody
	if verr := decodePoppyBody(c, &req, true); verr != nil {
		log.Errorf("Could not parse the request. err: %v", verr)
		abortWithError(c, verr)
		return
	}

	sessionFlowID, verr := parsePoppyFlowID(req.SessionFlowId)
	if verr != nil {
		log.Infof("Invalid session_flow_id in request. err: %v", verr)
		abortWithError(c, verr)
		return
	}

	messageFlowID, verr := parsePoppyFlowID(req.MessageFlowId)
	if verr != nil {
		log.Infof("Invalid message_flow_id in request. err: %v", verr)
		abortWithError(c, verr)
		return
	}

	// An omitted or null status and blocked_client_ids stay nil pointers: the stored value is kept.
	var status *wcpoppy.Status
	if req.Status != nil {
		tmp := wcpoppy.Status(*req.Status)
		status = &tmp
	}

	res, err := h.serviceHandler.WebchatPoppyUpdate(
		c.Request.Context(),
		a,
		target,
		req.Name,
		derefString(req.OrganizationName),
		derefString(req.AgentDescription),
		derefStrings(req.Domains),
		sessionFlowID,
		messageFlowID,
		status,
		req.BlockedClientIds,
		poppySignInChange(&req),
	)
	if err != nil {
		log.Errorf("Could not update the poppy. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) DeletePoppiesId(c *gin.Context, id openapi_types.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "DeletePoppiesId",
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

	res, err := h.serviceHandler.WebchatPoppyDelete(c.Request.Context(), a, target)
	if err != nil {
		log.Infof("Could not delete the poppy. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}
