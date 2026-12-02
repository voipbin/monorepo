package listenhandler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-route-manager/models/diagnosis"
	"monorepo/bin-route-manager/pkg/listenhandler/models/request"
)

// diagnosisResponse marshals the diagnosis directly: the domain type is the wire shape.
// The request and the report are not logged, because they hold the numbers the operator typed.
func diagnosisResponse(statusCode int, d *diagnosis.Diagnosis) (*sock.Response, error) {
	data, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}

	return &sock.Response{
		StatusCode: statusCode,
		DataType:   "application/json",
		Data:       data,
	}, nil
}

// v1ProvidersIDDiagnosesPost handles POST /v1/providers/<provider-id>/diagnoses
func (h *listenHandler) v1ProvidersIDDiagnosesPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithField("func", "v1ProvidersIDDiagnosesPost")

	u, err := url.Parse(m.URI)
	if err != nil {
		return nil, err
	}

	// "/v1/providers/<provider-id>/diagnoses"
	tmpVals := strings.Split(u.Path, "/")
	providerID := uuid.FromStringOrNil(tmpVals[3])

	var req request.V1DataProvidersIDDiagnosesPost
	if errUnmarshal := json.Unmarshal(m.Data, &req); errUnmarshal != nil {
		log.Errorf("Could not parse the request body. err: %v", errUnmarshal)
		return simpleResponse(http.StatusBadRequest), nil
	}

	tmp, err := h.diagnosisHandler.Start(
		ctx,
		req.CustomerID,
		providerID,
		req.Scenarios,
		req.Destination,
		req.Source,
		req.InboundNumberID,
		req.ObserveInbound,
	)
	if err != nil {
		log.Errorf("Could not start the diagnosis. provider_id: %s, err: %v", providerID, err)
		return nil, err
	}

	return diagnosisResponse(http.StatusAccepted, tmp)
}

// v1ProvidersIDDiagnosesLatestGet handles GET /v1/providers/<provider-id>/diagnoses/latest
func (h *listenHandler) v1ProvidersIDDiagnosesLatestGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithField("func", "v1ProvidersIDDiagnosesLatestGet")

	u, err := url.Parse(m.URI)
	if err != nil {
		return nil, err
	}

	tmpVals := strings.Split(u.Path, "/")
	providerID := uuid.FromStringOrNil(tmpVals[3])

	tmp, err := h.diagnosisHandler.GetLatest(ctx, providerID)
	if err != nil {
		log.Errorf("Could not get the latest diagnosis. provider_id: %s, err: %v", providerID, err)
		return nil, err
	}

	return diagnosisResponse(http.StatusOK, tmp)
}

// v1ProvidersIDDiagnosesIDGet handles GET /v1/providers/<provider-id>/diagnoses/<diagnosis-id>
func (h *listenHandler) v1ProvidersIDDiagnosesIDGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithField("func", "v1ProvidersIDDiagnosesIDGet")

	u, err := url.Parse(m.URI)
	if err != nil {
		return nil, err
	}

	// "/v1/providers/<provider-id>/diagnoses/<diagnosis-id>"
	tmpVals := strings.Split(u.Path, "/")
	providerID := uuid.FromStringOrNil(tmpVals[3])
	diagnosisID := uuid.FromStringOrNil(tmpVals[5])

	tmp, err := h.diagnosisHandler.Get(ctx, providerID, diagnosisID)
	if err != nil {
		log.Errorf("Could not get the diagnosis. provider_id: %s, diagnosis_id: %s, err: %v", providerID, diagnosisID, err)
		return nil, err
	}

	return diagnosisResponse(http.StatusOK, tmp)
}
