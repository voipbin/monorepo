package server

import (
	"errors"
	"fmt"
	"io"

	"monorepo/bin-api-manager/gens/openapi_server"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	rmdiagnosis "monorepo/bin-route-manager/models/diagnosis"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

func (h *server) PostProvidersIdDiagnoses(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostProvidersIdDiagnoses",
		"request_address": c.ClientIP(),
		"provider_id":     id,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	providerID := uuid.FromStringOrNil(id)
	if providerID == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	// the body is optional: an empty body runs the default scenarios.
	var req openapi_server.PostProvidersIdDiagnosesJSONRequestBody
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		log.Errorf("Could not parse the request. err: %v", err)
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_JSON_BODY", "The request body is not valid JSON."))
		return
	}

	scenarios := []rmdiagnosis.Scenario{}
	if req.Scenarios != nil {
		for _, s := range *req.Scenarios {
			scenarios = append(scenarios, rmdiagnosis.Scenario(s))
		}
	}

	destination := ""
	if req.Destination != nil {
		destination = *req.Destination
	}
	source := ""
	if req.Source != nil {
		source = *req.Source
	}

	inboundNumberID := uuid.Nil
	if req.InboundNumberId != nil && *req.InboundNumberId != "" {
		inboundNumberID = uuid.FromStringOrNil(*req.InboundNumberId)
		if inboundNumberID == uuid.Nil {
			log.Error("Could not parse the inbound number id.")
			abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The inbound_number_id is not a valid UUID."))
			return
		}
	}

	observe := false
	if req.ObserveInbound != nil {
		observe = *req.ObserveInbound
	}

	res, err := h.serviceHandler.ProviderDiagnosisCreate(c.Request.Context(), a, providerID, scenarios, destination, source, inboundNumberID, observe)
	if err != nil {
		log.Infof("Could not start the diagnosis. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(202, res)
}

func (h *server) GetProvidersIdDiagnosesLatest(c *gin.Context, id string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetProvidersIdDiagnosesLatest",
		"request_address": c.ClientIP(),
		"provider_id":     id,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	providerID := uuid.FromStringOrNil(id)
	if providerID == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.ProviderDiagnosisGetLatest(c.Request.Context(), a, providerID)
	if err != nil {
		log.Infof("Could not get the latest diagnosis. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) GetProvidersIdDiagnosesDiagnosisId(c *gin.Context, id string, diagnosisIDStr string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetProvidersIdDiagnosesDiagnosisId",
		"request_address": c.ClientIP(),
		"provider_id":     id,
		"diagnosis_id":    diagnosisIDStr,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	providerID := uuid.FromStringOrNil(id)
	diagnosisID := uuid.FromStringOrNil(diagnosisIDStr)
	if providerID == uuid.Nil || diagnosisID == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.ProviderDiagnosisGet(c.Request.Context(), a, providerID, diagnosisID)
	if err != nil {
		log.Infof("Could not get the diagnosis. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) PostProvidersIdDiagnosesDiagnosisIdInterpret(c *gin.Context, id string, diagnosisIDStr string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "PostProvidersIdDiagnosesDiagnosisIdInterpret",
		"request_address": c.ClientIP(),
		"provider_id":     id,
		"diagnosis_id":    diagnosisIDStr,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	providerID := uuid.FromStringOrNil(id)
	diagnosisID := uuid.FromStringOrNil(diagnosisIDStr)
	if providerID == uuid.Nil || diagnosisID == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.ProviderDiagnosisInterpret(c.Request.Context(), a, providerID, diagnosisID)
	if err != nil {
		log.Infof("Could not interpret the diagnosis. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) GetProviderHelperStatus(c *gin.Context) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetProviderHelperStatus",
		"request_address": c.ClientIP(),
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}

	res, err := h.serviceHandler.ProviderHelperStatus(c.Request.Context(), a)
	if err != nil {
		log.Infof("Could not get the provider helper status. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	c.JSON(200, res)
}

func (h *server) GetProvidersIdDiagnosesDiagnosisIdStepsStepIdPcap(c *gin.Context, id string, diagnosisIDStr string, stepID string) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "GetProvidersIdDiagnosesDiagnosisIdStepsStepIdPcap",
		"request_address": c.ClientIP(),
		"provider_id":     id,
		"diagnosis_id":    diagnosisIDStr,
		"step_id":         stepID,
	})

	a, ok := getAuthIdentity(c)
	if !ok {
		log.Errorf("Could not find auth identity.")
		abortWithError(c, cerrors.Unauthenticated(commonoutline.ServiceNameAPIManager, "AUTHENTICATION_REQUIRED", "Authentication is required."))
		return
	}
	log = log.WithField("agent", a)

	providerID := uuid.FromStringOrNil(id)
	diagnosisID := uuid.FromStringOrNil(diagnosisIDStr)
	if providerID == uuid.Nil || diagnosisID == uuid.Nil {
		log.Error("Could not parse the id.")
		abortWithError(c, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_ID", "The provided id is not a valid UUID."))
		return
	}

	res, err := h.serviceHandler.ProviderDiagnosisStepPcapGet(c.Request.Context(), a, providerID, diagnosisID, stepID)
	if err != nil {
		log.Infof("Could not get the pcap of the step. err: %v", err)
		abortWithServiceError(c, err)
		return
	}

	// the step id is in the stored report (the service found it there), so it is a fixed id such as signal.options
	filename := fmt.Sprintf("diagnosis-%s-%s.pcap", diagnosisID.String()[:8], stepID)
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	c.Data(200, "application/vnd.tcpdump.pcap", res)
}
