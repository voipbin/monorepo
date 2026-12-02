package requesthandler

import (
	"context"
	"encoding/json"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	amproviderhelper "monorepo/bin-ai-manager/models/providerhelper"
	amrequest "monorepo/bin-ai-manager/pkg/listenhandler/models/request"
	"monorepo/bin-common-handler/models/sock"
)

// Timeouts of the provider helper RPCs, in milliseconds. Interpret waits 55 seconds like the Assistant Builder
// (the model deadline of ai-manager is below it); Status is a plain read.
const (
	providerHelperInterpretTimeout = 55000
	providerHelperStatusTimeout    = 3000
)

// AIV1ProviderHelperInterpret sends the sanitized diagnosis report to ai-manager and returns its explanation and suggestions.
// customerID is the customer of the caller: ai-manager counts its daily limit on it.
func (r *requestHandler) AIV1ProviderHelperInterpret(ctx context.Context, customerID uuid.UUID, req *amproviderhelper.InterpretRequest) (*amproviderhelper.InterpretResponse, error) {
	m, err := json.Marshal(&amrequest.V1DataProviderHelperInterpretPost{
		CustomerID: customerID,
		Provider:   req.Provider,
		Steps:      req.Steps,
	})
	if err != nil {
		return nil, errors.New("could not marshal the provider helper request")
	}

	tmp, err := r.sendRequestAI(ctx, amproviderhelper.URIInterpret, sock.RequestMethodPost, "ai/provider_helper/interpret", providerHelperInterpretTimeout, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res amproviderhelper.InterpretResponse
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// AIV1ProviderHelperStatus asks ai-manager whether the provider helper can be used.
func (r *requestHandler) AIV1ProviderHelperStatus(ctx context.Context) (*amproviderhelper.StatusResponse, error) {
	tmp, err := r.sendRequestAI(ctx, amproviderhelper.URIStatus, sock.RequestMethodGet, "ai/provider_helper/status", providerHelperStatusTimeout, 0, "", nil)
	if err != nil {
		return nil, err
	}

	var res amproviderhelper.StatusResponse
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}
