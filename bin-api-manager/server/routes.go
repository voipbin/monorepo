package server

import (
	"monorepo/bin-api-manager/gens/openapi_server"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	rmroute "monorepo/bin-route-manager/models/route"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

func (h *server) GetRoutes(c *gin.Context, params openapi_server.GetRoutesParams) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetRoutes",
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

	var tmps []*rmroute.Route
	var err error

	if params.CustomerId != nil {
		customerID := uuid.FromStringOrNil(*params.CustomerId)
		tmps, err = h.serviceHandler.RouteGetsByCustomerID(c.Request.Context(), a, customerID, pageSize, pageToken)
	} else {
		tmps, err = h.serviceHandler.RouteList(c.Request.Context(), a, pageSize, pageToken)
	}
	if err != nil {
		logrus.Errorf("Could not get routes info. err: %v", err)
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

func (h *server) PostRoutes(c *gin.Context) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostRoutes",
		"request_address": c.ClientIP,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	var req openapi_server.PostRoutesJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON."))
		return
	}

	customerID := uuid.FromStringOrNil(req.CustomerId)
	if customerID == uuid.Nil {
		log.Errorf("Invalid customer_id. customer_id: %s", req.CustomerId)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ARGUMENT", "customer_id is not a valid UUID."))
		return
	}

	providerID := uuid.FromStringOrNil(req.ProviderId)
	if providerID == uuid.Nil {
		log.Errorf("Invalid provider_id. provider_id: %s", req.ProviderId)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ARGUMENT", "provider_id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.RouteCreate(
		c.Request.Context(),
		a,
		customerID,
		req.Name,
		req.Detail,
		providerID,
		req.Priority,
		req.Target,
	)
	if err != nil {
		log.Errorf("Could not create a route. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) DeleteRoutesId(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "DeleteRoutesId",
		"request_address": c.ClientIP,
		"route_id":        id,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.RouteDelete(c.Request.Context(), a, target)
	if err != nil {
		log.Infof("Could not get the delete the route info. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) GetRoutesId(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "routesIDGet",
		"request_address": c.ClientIP,
		"route_id":        id,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.RouteGet(c.Request.Context(), a, target)
	if err != nil {
		log.Infof("Could not get the route info. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PutRoutesId(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "routesIDPUT",
		"request_address": c.ClientIP,
		"route_id":        id,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	target := uuid.FromStringOrNil(id)
	if target == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	var req openapi_server.PutRoutesIdJSONBody
	if err := c.BindJSON(&req); err != nil {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON."))
		return
	}

	var providerIDPtr *uuid.UUID
	if req.ProviderId != nil {
		parsedProviderID := uuid.FromStringOrNil(*req.ProviderId)
		if parsedProviderID == uuid.Nil {
			log.Errorf("Invalid provider_id. provider_id: %s", *req.ProviderId)
			abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ARGUMENT", "provider_id is not a valid UUID."))
			return
		}
		providerIDPtr = &parsedProviderID
	}

	res, err := h.serviceHandler.RouteUpdate(
		c.Request.Context(),
		a,
		target,
		req.Name,
		req.Detail,
		providerIDPtr,
		req.Priority,
		req.Target,
	)
	if err != nil {
		log.Errorf("Could not update the route. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}
