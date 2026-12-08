package server

import (
	"monorepo/bin-api-manager/gens/openapi_server"
	"monorepo/bin-api-manager/models/auth"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-interpret-manager/models/interpret"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

func (h *server) PostInterprets(c *gin.Context) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostInterprets",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"agent": a,
	})

	var req openapi_server.PostInterpretsJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON.").Wrap(err))
		return
	}

	callID := uuid.FromStringOrNil(req.CallId)
	if callID == uuid.Nil {
		log.Error("Could not parse the call id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_CALL_ID", "The call_id is not a valid UUID."))
		return
	}

	opts := interpret.Options{
		Language:     req.Language,
		PeerLanguage: req.PeerLanguage,
	}
	if req.KeepOriginalAudio != nil {
		opts.KeepOriginalAudio = *req.KeepOriginalAudio
	}
	if req.OriginalAttenuationDb != nil {
		opts.OriginalAttenuationDB = *req.OriginalAttenuationDb
	}
	if req.Provider != nil {
		opts.Provider = string(*req.Provider)
	}
	if req.SttProvider != nil {
		opts.STTProvider = string(*req.SttProvider)
	}
	if req.PeerVoiceId != nil {
		opts.PeerVoiceID = *req.PeerVoiceId
	}
	if req.VoiceId != nil {
		opts.VoiceID = *req.VoiceId
	}
	if req.Direction != nil {
		opts.Direction = interpret.Direction(*req.Direction)
	}

	res, err := h.serviceHandler.InterpretCreate(c.Request.Context(), a, callID, opts)
	if err != nil {
		log.Errorf("Could not start an interpretation. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) GetInterprets(c *gin.Context, params openapi_server.GetInterpretsParams) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetInterprets",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithFields(logrus.Fields{
		"agent": a,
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

	tmps, err := h.serviceHandler.InterpretList(c.Request.Context(), a, pageSize, pageToken)
	if err != nil {
		log.Errorf("Could not get interprets info. err: %v", err)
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

func (h *server) GetInterpretsId(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetInterpretsId",
		"request_address": c.ClientIP,
		"interpret_id":    id,
	})

	a, target, ok := interpretIdentityAndID(c, log, id)
	if !ok {
		return
	}

	res, err := h.serviceHandler.InterpretGet(c.Request.Context(), a, target)
	if err != nil {
		log.Errorf("Could not get an interpret. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) DeleteInterpretsId(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "DeleteInterpretsId",
		"request_address": c.ClientIP,
		"interpret_id":    id,
	})

	a, target, ok := interpretIdentityAndID(c, log, id)
	if !ok {
		return
	}

	res, err := h.serviceHandler.InterpretDelete(c.Request.Context(), a, target)
	if err != nil {
		log.Errorf("Could not delete the interpret. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PostInterpretsIdStop(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostInterpretsIdStop",
		"request_address": c.ClientIP,
		"interpret_id":    id,
	})

	a, target, ok := interpretIdentityAndID(c, log, id)
	if !ok {
		return
	}

	res, err := h.serviceHandler.InterpretStop(c.Request.Context(), a, target)
	if err != nil {
		log.Errorf("Could not stop the interpret. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) GetInterpretsIdUtterances(c *gin.Context, id string, params openapi_server.GetInterpretsIdUtterancesParams) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetInterpretsIdUtterances",
		"request_address": c.ClientIP,
		"interpret_id":    id,
	})

	a, target, ok := interpretIdentityAndID(c, log, id)
	if !ok {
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

	tmps, err := h.serviceHandler.InterpretUtteranceList(c.Request.Context(), a, target, pageSize, pageToken)
	if err != nil {
		log.Errorf("Could not get the utterances. err: %v", err)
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

// interpretIdentityAndID returns the auth identity and the interpret id of the request.
// It aborts the request and returns false if either is invalid.
func interpretIdentityAndID(c *gin.Context, log *logrus.Entry, id string) (*auth.AuthIdentity, uuid.UUID, bool) {
	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return nil, uuid.Nil, false
	}

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return nil, uuid.Nil, false
	}

	return a, target, true
}
