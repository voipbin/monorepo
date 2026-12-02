package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/models/sock"
	rmdiagnosis "monorepo/bin-route-manager/models/diagnosis"
	rmrequest "monorepo/bin-route-manager/pkg/listenhandler/models/request"
)

// RouteV1ProviderDiagnosisCreate starts a diagnosis of the provider. It returns at once with the running report.
// customerID is the customer of the requesting agent: it owns the real call and the inbound number check.
func (r *requestHandler) RouteV1ProviderDiagnosisCreate(
	ctx context.Context,
	providerID uuid.UUID,
	customerID uuid.UUID,
	scenarios []rmdiagnosis.Scenario,
	destination string,
	source string,
	inboundNumberID uuid.UUID,
	observeInbound bool,
) (*rmdiagnosis.Diagnosis, error) {
	uri := fmt.Sprintf("/v1/providers/%s/diagnoses", providerID)

	m, err := json.Marshal(rmrequest.V1DataProvidersIDDiagnosesPost{
		CustomerID:      customerID,
		Scenarios:       scenarios,
		Destination:     destination,
		Source:          source,
		InboundNumberID: inboundNumberID,
		ObserveInbound:  observeInbound,
	})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestRoute(ctx, uri, sock.RequestMethodPost, "route/providers/diagnoses", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res rmdiagnosis.Diagnosis
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// RouteV1ProviderDiagnosisGet returns one diagnosis report of the provider.
func (r *requestHandler) RouteV1ProviderDiagnosisGet(ctx context.Context, providerID uuid.UUID, diagnosisID uuid.UUID) (*rmdiagnosis.Diagnosis, error) {
	return r.routeV1ProviderDiagnosisGet(ctx, fmt.Sprintf("/v1/providers/%s/diagnoses/%s", providerID, diagnosisID))
}

// RouteV1ProviderDiagnosisGetLatest returns the latest diagnosis report of the provider.
func (r *requestHandler) RouteV1ProviderDiagnosisGetLatest(ctx context.Context, providerID uuid.UUID) (*rmdiagnosis.Diagnosis, error) {
	return r.routeV1ProviderDiagnosisGet(ctx, fmt.Sprintf("/v1/providers/%s/diagnoses/latest", providerID))
}

func (r *requestHandler) routeV1ProviderDiagnosisGet(ctx context.Context, uri string) (*rmdiagnosis.Diagnosis, error) {
	tmp, err := r.sendRequestRoute(ctx, uri, sock.RequestMethodGet, "route/providers/diagnoses", requestTimeoutDefault, 0, ContentTypeJSON, nil)
	if err != nil {
		return nil, err
	}

	var res rmdiagnosis.Diagnosis
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}
