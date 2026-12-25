package server

import (
	"net/http"

	"monorepo/bin-api-manager/gens/openapi_server"
	cmcall "monorepo/bin-call-manager/models/call"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"
	cmrecording "monorepo/bin-call-manager/models/recording"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	fmaction "monorepo/bin-flow-manager/models/action"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

func (h *server) PostCalls(c *gin.Context) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostCalls",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	var req openapi_server.PostCallsJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_JSON_BODY",
			"The request body is not valid JSON.",
		))
		return
	}

	flowID := uuid.Nil
	if req.FlowId != nil {
		flowID = uuid.FromStringOrNil(*req.FlowId)
	}

	actions := []fmaction.Action{}
	if req.Actions != nil {
		for _, v := range *req.Actions {
			actions = append(actions, ConvertFlowManagerAction(v))
		}
	}

	source := commonaddress.Address{}
	if req.Source != nil {
		source = ConvertCommonAddress(*req.Source)
	}

	destinations := []commonaddress.Address{}
	if req.Destinations != nil {

		for _, v := range *req.Destinations {
			destinations = append(destinations, ConvertCommonAddress(v))
		}
	}

	anonymous := ""
	if req.Anonymous != nil {
		anonymous = string(*req.Anonymous)
	}

	variables := convertVariables(req.Variables)
	if err := validateVariables(variables); err != nil {
		log.Errorf("Invalid variables. err: %v", err)
		abortWithError(c, err)
		return
	}

	dialTimeout := 0
	if req.DialTimeout != nil {
		dialTimeout = *req.DialTimeout
	}

	tmpCalls, tmpGroupcalls, err := h.serviceHandler.CallCreate(c.Request.Context(), a, flowID, actions, &source, destinations, anonymous, variables, dialTimeout)
	if err != nil {
		log.Errorf("Could not create a call for outgoing. err; %v", err)
		abortWithServiceError(c, err)
		return
	}

	res := struct {
		Calls      []*cmcall.WebhookMessage      `json:"calls"`
		Groupcalls []*cmgroupcall.WebhookMessage `json:"groupcalls"`
	}{
		Calls:      tmpCalls,
		Groupcalls: tmpGroupcalls,
	}

	c.JSON(200, res)
}

func (h *server) DeleteCallsId(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "DeleteCallsId",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	res, err := h.serviceHandler.CallDelete(c.Request.Context(), a, target)
	if err != nil {
		log.Errorf("Could not delete the call. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) GetCalls(c *gin.Context, params openapi_server.GetCallsParams) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetCalls",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	pageSize := uint64(100)
	if params.PageSize != nil {
		pageSize = uint64(*params.PageSize)
	}

	pageToken := ""
	if params.PageToken != nil {
		pageToken = *params.PageToken
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 100
		log.Debugf("Invalid requested page size. Set to default. page_size: %d", pageSize)
	}

	tmps, err := h.serviceHandler.CallList(c.Request.Context(), a, pageSize, pageToken)
	if err != nil {
		logrus.Errorf("Could not get calls info. err: %v", err)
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

func (h *server) GetCallsId(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetCallsId",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	res, err := h.serviceHandler.CallGet(c.Request.Context(), a, target)
	if err != nil {
		log.Errorf("Could not get a call. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PostCallsIdHangup(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostCallsIdHangup",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	res, err := h.serviceHandler.CallHangup(c.Request.Context(), a, target)
	if err != nil {
		log.Errorf("Could not get a call. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PostCallsIdTalk(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostCallsIdTalk",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	var req openapi_server.PostCallsIdTalkJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_JSON_BODY",
			"The request body is not valid JSON.",
		))
		return
	}

	text := ""
	if req.Text != nil {
		text = *req.Text
	}

	language := ""
	if req.Language != nil {
		language = *req.Language
	}

	provider := ""
	if req.Provider != nil {
		provider = *req.Provider
	}

	voiceID := ""
	if req.VoiceId != nil {
		voiceID = *req.VoiceId
	}

	if errTalk := h.serviceHandler.CallTalk(c.Request.Context(), a, target, text, language, provider, voiceID); errTalk != nil {
		log.Errorf("Could not talk to the call. err: %v", errTalk)
		abortWithServiceError(c, errTalk)
		return
	}

	c.Status(http.StatusOK)
}

func (h *server) PostCallsIdHold(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostCallsIdHold",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	if err := h.serviceHandler.CallHoldOn(c.Request.Context(), a, target); err != nil {
		log.Errorf("Could not hold the call. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.Status(http.StatusOK)
}

func (h *server) DeleteCallsIdHold(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "DeleteCallsIdHold",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	if errHold := h.serviceHandler.CallHoldOff(c.Request.Context(), a, target); errHold != nil {
		log.Errorf("Could not unhold the call. err: %v", errHold)
		abortWithServiceError(c, errHold)
		return
	}

	c.Status(http.StatusOK)
}

func (h *server) PostCallsIdMute(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostCallsIdMute",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	var req openapi_server.PostCallsIdMuteJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request parameter. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_JSON_BODY",
			"The request body is not valid JSON.",
		))
		return
	}

	direction := cmcall.MuteDirectionNone
	if req.Direction != nil {
		direction = cmcall.MuteDirection(*req.Direction)
	}

	if errMute := h.serviceHandler.CallMuteOn(c.Request.Context(), a, target, direction); errMute != nil {
		log.Errorf("Could not mute the call. err: %v", errMute)
		abortWithServiceError(c, errMute)
		return
	}

	c.Status(http.StatusOK)
}

func (h *server) DeleteCallsIdMute(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "DeleteCallsIdMute",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	var req openapi_server.DeleteCallsIdMuteJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request parameter. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_JSON_BODY",
			"The request body is not valid JSON.",
		))
		return
	}

	direction := cmcall.MuteDirectionNone
	if req.Direction != nil {
		direction = cmcall.MuteDirection(*req.Direction)
	}

	if errMute := h.serviceHandler.CallMuteOff(c.Request.Context(), a, target, direction); errMute != nil {
		log.Errorf("Could not unmute the call. err: %v", errMute)
		abortWithServiceError(c, errMute)
		return
	}

	c.Status(http.StatusOK)
}

func (h *server) PostCallsIdMoh(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "callsIDMOHPOST",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	if errMoh := h.serviceHandler.CallMOHOn(c.Request.Context(), a, target); errMoh != nil {
		log.Errorf("Could not moh on the call. err: %v", errMoh)
		abortWithServiceError(c, errMoh)
		return
	}

	c.Status(http.StatusOK)
}

func (h *server) DeleteCallsIdMoh(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "DeleteCallsIdMoh",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	if errMoh := h.serviceHandler.CallMOHOff(c.Request.Context(), a, target); errMoh != nil {
		log.Errorf("Could not moh off the call. err: %v", errMoh)
		abortWithServiceError(c, errMoh)
		return
	}

	c.Status(http.StatusOK)
}

func (h *server) PostCallsIdSilence(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostCallsIdSilence",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	if errSilence := h.serviceHandler.CallSilenceOn(c.Request.Context(), a, target); errSilence != nil {
		log.Errorf("Could not silence on the call. err: %v", errSilence)
		abortWithServiceError(c, errSilence)
		return
	}

	c.Status(http.StatusOK)
}

func (h *server) DeleteCallsIdSilence(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "DeleteCallsIdSilence",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	if errSilence := h.serviceHandler.CallSilenceOff(c.Request.Context(), a, target); errSilence != nil {
		log.Errorf("Could not silence off the call. err: %v", errSilence)
		abortWithServiceError(c, errSilence)
		return
	}

	c.Status(http.StatusOK)
}

func (h *server) GetCallsIdMediaStream(c *gin.Context, id string, params openapi_server.GetCallsIdMediaStreamParams) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetCallsIdMediaStream",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	mediaMode := ""
	if params.MediaMode != nil {
		mediaMode = string(*params.MediaMode)
	}
	directionListen := ""
	if params.DirectionListen != nil {
		directionListen = string(*params.DirectionListen)
	}
	directionSpeak := ""
	if params.DirectionSpeak != nil {
		directionSpeak = string(*params.DirectionSpeak)
	}

	if err := h.serviceHandler.CallMediaStreamStart(c.Request.Context(), a, target, mediaMode, directionListen, directionSpeak, c.Writer, c.Request); err != nil {
		log.Errorf("Could not start the call media streaming. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.Status(http.StatusOK)
}

func (h *server) PostCallsIdRecordingStart(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostCallsIdSilence",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	var req openapi_server.PostCallsIdRecordingStartJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request parameter. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_JSON_BODY",
			"The request body is not valid JSON.",
		))
		return
	}
	onEndFlowID := uuid.FromStringOrNil(req.OnEndFlowId)

	res, err := h.serviceHandler.CallRecordingStart(
		c.Request.Context(),
		a,
		target,
		cmrecording.Format(req.Format),
		req.EndOfSilence,
		req.EndOfKey,
		req.Duration,
		onEndFlowID,
	)
	if err != nil {
		log.Errorf("Could not start the recording on the call. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PostCallsIdRecordingStop(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostCallsIdRecordingStop",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(
			commonoutline.ServiceNameAPIManager,
			"AUTHENTICATION_REQUIRED",
			"Authentication is required.",
		))
		return
	}
	log = log.WithFields(logrus.Fields{
		"auth": a,
	})

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(
			commonoutline.ServiceNameAPIManager,
			"INVALID_ID",
			"The provided id is not a valid UUID.",
		))
		return
	}

	res, err := h.serviceHandler.CallRecordingStop(c.Request.Context(), a, target)
	if err != nil {
		log.Errorf("Could not stop the recording the call. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}
