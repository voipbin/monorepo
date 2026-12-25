package server

import (
	"fmt"
	"monorepo/bin-api-manager/gens/openapi_server"
	cmcampaign "monorepo/bin-campaign-manager/models/campaign"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	fmaction "monorepo/bin-flow-manager/models/action"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

func (h *server) PostCampaigns(c *gin.Context) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostCampaigns",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	var req openapi_server.PostCampaignsJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err))
		return
	}

	actions := []fmaction.Action{}
	for _, v := range req.Actions {
		tmp := ConvertFlowManagerAction(v)
		actions = append(actions, tmp)
	}

	outplanID, outdialID, queueID, nextCampaignID, err := parseCampaignResourceIDs(req.OutplanId, req.OutdialId, req.QueueId, req.NextCampaignId)
	if err != nil {
		log.Errorf("Could not parse the resource ids. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ARGUMENT", err.Error()))
		return
	}

	res, err := h.serviceHandler.CampaignCreate(c.Request.Context(), a, req.Name, req.Detail, cmcampaign.Type(req.Type), req.ServiceLevel, cmcampaign.EndHandle(req.EndHandle), actions, outplanID, outdialID, queueID, nextCampaignID)
	if err != nil {
		log.Errorf("Could not create a campaign. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) GetCampaigns(c *gin.Context, params openapi_server.GetCampaignsParams) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetCampaigns",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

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

	tmps, err := h.serviceHandler.CampaignGetsByCustomerID(c.Request.Context(), a, pageSize, pageToken)
	if err != nil {
		log.Errorf("Could not get a campaign list. err: %v", err)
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

func (h *server) GetCampaignsId(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetCampaignsId",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.CampaignGet(c.Request.Context(), a, target)
	if err != nil {
		log.Errorf("Could not get a campaign. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) DeleteCampaignsId(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "campaignsIDDELETE",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.CampaignDelete(c.Request.Context(), a, target)
	if err != nil {
		log.Errorf("Could not delete the campaign. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PutCampaignsId(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "campaignsIDPUT",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	var req openapi_server.PutCampaignsIdJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err))
		return
	}

	var campaignType *cmcampaign.Type
	if req.Type != nil {
		v := cmcampaign.Type(*req.Type)
		campaignType = &v
	}

	var endHandle *cmcampaign.EndHandle
	if req.EndHandle != nil {
		v := cmcampaign.EndHandle(*req.EndHandle)
		endHandle = &v
	}

	res, err := h.serviceHandler.CampaignUpdateBasicInfo(c.Request.Context(), a, target, req.Name, req.Detail, campaignType, req.ServiceLevel, endHandle)
	if err != nil {
		log.Errorf("Could not update the campaign. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PutCampaignsIdStatus(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PutCampaignsIdStatus",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	var req openapi_server.PutCampaignsIdStatusJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err))
		return
	}

	res, err := h.serviceHandler.CampaignUpdateStatus(c.Request.Context(), a, target, cmcampaign.Status(req.Status))
	if err != nil {
		log.Errorf("Could not update the campaign. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PutCampaignsIdServiceLevel(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "campaignsIDServiceLevelPUT",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	var req openapi_server.PutCampaignsIdServiceLevelJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err))
		return
	}

	res, err := h.serviceHandler.CampaignUpdateServiceLevel(c.Request.Context(), a, target, req.ServiceLevel)
	if err != nil {
		log.Errorf("Could not update the campaign. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PutCampaignsIdActions(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "campaignsIDActionsPUT",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	var req openapi_server.PutCampaignsIdActionsJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err))
		return
	}

	actions := []fmaction.Action{}
	for _, v := range req.Actions {
		tmp := ConvertFlowManagerAction(v)
		actions = append(actions, tmp)
	}

	res, err := h.serviceHandler.CampaignUpdateActions(c.Request.Context(), a, target, actions)
	if err != nil {
		log.Errorf("Could not update the campaign. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PutCampaignsIdResourceInfo(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PutCampaignsIdResourceInfo",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	var req openapi_server.PutCampaignsIdResourceInfoJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err))
		return
	}

	outplanID, outdialID, queueID, nextCampaignID, err := parseCampaignResourceIDs(req.OutplanId, req.OutdialId, req.QueueId, req.NextCampaignId)
	if err != nil {
		log.Errorf("Could not parse the resource ids. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ARGUMENT", err.Error()))
		return
	}

	res, err := h.serviceHandler.CampaignUpdateResourceInfo(c.Request.Context(), a, target, outplanID, outdialID, queueID, nextCampaignID)
	if err != nil {
		log.Errorf("Could not update the campaign. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PutCampaignsIdNextCampaignId(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PutCampaignsIdNextCampaignId",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	var req openapi_server.PutCampaignsIdNextCampaignIdJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err))
		return
	}

	// next_campaign_id's zero value (uuid.Nil) is a valid, meaningful
	// domain value here -- it means "unchain this campaign from any next
	// campaign" (see bin-campaign-manager's isValidNextCampaignID, which
	// explicitly treats uuid.Nil as valid), and this endpoint is the only
	// way to set it. So an empty/omitted next_campaign_id must NOT be
	// rejected -- only a syntactically invalid, non-empty value should be,
	// since that's a genuine client error rather than an intentional
	// unchain request.
	nextCampaignID := uuid.Nil
	if req.NextCampaignId != "" {
		var errParse error
		nextCampaignID, errParse = uuid.FromString(req.NextCampaignId)
		if errParse != nil {
			log.Errorf("Could not parse next_campaign_id. err: %v", errParse)
			abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ARGUMENT", "next_campaign_id is not a valid UUID."))
			return
		}
	}

	res, err := h.serviceHandler.CampaignUpdateNextCampaignID(c.Request.Context(), a, target, nextCampaignID)
	if err != nil {
		log.Errorf("Could not update the campaign. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) GetCampaignsIdCampaigncalls(c *gin.Context, id string, params openapi_server.GetCampaignsIdCampaigncallsParams) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetCampaignsIdCampaigncalls",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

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

	tmps, err := h.serviceHandler.CampaigncallGetsByCampaignID(c.Request.Context(), a, target, pageSize, pageToken)
	if err != nil {
		log.Errorf("Could not get a campaign list. err: %v", err)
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

// parseCampaignResourceIDs parses the four resource ids of a campaign. An empty
// string and the all-zero UUID mean "none"; anything else must be a UUID.
func parseCampaignResourceIDs(outplanID, outdialID, queueID, nextCampaignID string) (uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, error) {
	names := []string{"outplan_id", "outdial_id", "queue_id", "next_campaign_id"}
	res := [4]uuid.UUID{}
	for i, v := range []string{outplanID, outdialID, queueID, nextCampaignID} {
		if v == "" {
			continue
		}

		id, err := uuid.FromString(v)
		if err != nil {
			return uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil, fmt.Errorf("%s is not a valid UUID", names[i])
		}
		res[i] = id
	}

	return res[0], res[1], res[2], res[3], nil
}
