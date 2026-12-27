package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"

	"monorepo/bin-common-handler/models/sock"

	pmpoppy "monorepo/bin-poppy-manager/models/poppy"
	pmrequest "monorepo/bin-poppy-manager/pkg/listenhandler/models/request"

	"github.com/gofrs/uuid"
)

// PoppyV1PoppyCreate sends a request to poppy-manager to create a poppy. Of signIn only the switches and
// the source number are sent.
func (r *requestHandler) PoppyV1PoppyCreate(
	ctx context.Context,
	customerID uuid.UUID,
	name string,
	organizationName string,
	agentDescription string,
	domains []string,
	sessionFlowID uuid.UUID,
	messageFlowID uuid.UUID,
	signIn pmpoppy.SignInChange,
) (*pmpoppy.Poppy, error) {
	uri := "/v1/poppies"

	data := &pmrequest.V1DataPoppiesPost{
		CustomerID:       customerID,
		Name:             name,
		OrganizationName: organizationName,
		AgentDescription: agentDescription,
		Domains:          domains,
		SessionFlowID:    sessionFlowID,
		MessageFlowID:    messageFlowID,

		SignInEnabled:      signIn.Enabled,
		SignInPhoneEnabled: signIn.PhoneEnabled,
		SignInEmailEnabled: signIn.EmailEnabled,
		SignInSourceNumber: signIn.SourceNumber,
	}

	m, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmpoppy.Poppy
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyGet sends a request to poppy-manager to get the poppy of the customer.
func (r *requestHandler) PoppyV1PoppyGet(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*pmpoppy.Poppy, error) {
	return r.poppyPoppyGet(ctx, id, &pmrequest.V1DataPoppiesIDGet{CustomerID: customerID})
}

// PoppyV1PoppyGetFresh is PoppyV1PoppyGet on the stored row instead of a cached one.
func (r *requestHandler) PoppyV1PoppyGetFresh(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*pmpoppy.Poppy, error) {
	return r.poppyPoppyGet(ctx, id, &pmrequest.V1DataPoppiesIDGet{CustomerID: customerID, Fresh: true})
}

func (r *requestHandler) poppyPoppyGet(ctx context.Context, id uuid.UUID, data *pmrequest.V1DataPoppiesIDGet) (*pmpoppy.Poppy, error) {
	uri := fmt.Sprintf("/v1/poppies/%s", id)

	m, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodGet, "poppy/poppies/<poppy-id>", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmpoppy.Poppy
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyList sends a request to poppy-manager to get a list of poppies.
// The filters must carry the customer_id.
func (r *requestHandler) PoppyV1PoppyList(ctx context.Context, pageToken string, pageSize uint64, filters map[pmpoppy.Field]any) ([]*pmpoppy.Poppy, error) {
	uri := fmt.Sprintf("/v1/poppies?page_token=%s&page_size=%d", pageToken, pageSize)

	m, err := json.Marshal(filters)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodGet, "poppy/poppies", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res []*pmpoppy.Poppy
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return res, nil
}

// PoppyV1PoppyUpdate sends a request to poppy-manager to update the poppy.
// A nil status or blockedClientIDs keeps the stored value, and so does a
// nil field of signIn.
func (r *requestHandler) PoppyV1PoppyUpdate(
	ctx context.Context,
	customerID uuid.UUID,
	id uuid.UUID,
	name string,
	organizationName string,
	agentDescription string,
	domains []string,
	sessionFlowID uuid.UUID,
	messageFlowID uuid.UUID,
	status *pmpoppy.Status,
	blockedClientIDs *[]string,
	signIn pmpoppy.SignInChange,
) (*pmpoppy.Poppy, error) {
	uri := fmt.Sprintf("/v1/poppies/%s", id)

	data := &pmrequest.V1DataPoppiesIDPut{
		CustomerID:       customerID,
		Name:             name,
		OrganizationName: organizationName,
		AgentDescription: agentDescription,
		Domains:          domains,
		SessionFlowID:    sessionFlowID,
		MessageFlowID:    messageFlowID,
		Status:           status,
		BlockedClientIDs: blockedClientIDs,

		SignInEnabled:        signIn.Enabled,
		SignInPhoneEnabled:   signIn.PhoneEnabled,
		SignInEmailEnabled:   signIn.EmailEnabled,
		SignInSourceNumber:   signIn.SourceNumber,
		SignInScopes:         signIn.Scopes,
		SignInDailySendLimit: signIn.DailySendLimit,
	}

	m, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPut, "poppy/poppies/<poppy-id>", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmpoppy.Poppy
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyDelete sends a request to poppy-manager to delete the poppy of the customer.
func (r *requestHandler) PoppyV1PoppyDelete(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*pmpoppy.Poppy, error) {
	uri := fmt.Sprintf("/v1/poppies/%s", id)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDDelete{CustomerID: customerID})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodDelete, "poppy/poppies/<poppy-id>", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmpoppy.Poppy
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyDocumentsGenerate sends a request to poppy-manager to get the documents
// (poppy.json and oauth-protected-resource) the customer publishes on one domain of the poppy.
func (r *requestHandler) PoppyV1PoppyDocumentsGenerate(ctx context.Context, customerID uuid.UUID, id uuid.UUID, domain string) (*pmpoppy.Documents, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/documents", id)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDDocumentsGet{CustomerID: customerID, Domain: domain})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodGet, "poppy/poppies/<poppy-id>/documents", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmpoppy.Documents
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyPublicDocuments sends a request to poppy-manager to get the documents of one domain
// of the active poppy of the id. It is used by the public route and has no customer.
func (r *requestHandler) PoppyV1PoppyPublicDocuments(ctx context.Context, id uuid.UUID, domain string) (*pmpoppy.Documents, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/public-documents", id)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDPublicDocumentsGet{Domain: domain})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodGet, "poppy/poppies/<poppy-id>/public-documents", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmpoppy.Documents
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyDomainCheck sends a request to poppy-manager to check the domains of the poppy now.
// The check calls the customer domains, so it can take up to 25 seconds.
func (r *requestHandler) PoppyV1PoppyDomainCheck(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*pmpoppy.DomainCheckResult, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/domain-check", id)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDDomainCheckPost{CustomerID: customerID})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/domain-check", requestTimeoutLong, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmpoppy.DomainCheckResult
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyPublicState sends a request to poppy-manager to get whether the active poppy of the id
// may be served. It is used by the public routes and has no customer.
func (r *requestHandler) PoppyV1PoppyPublicState(ctx context.Context, id uuid.UUID) (*pmpoppy.PublicState, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/public-state", id)

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodGet, "poppy/poppies/<poppy-id>/public-state", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res pmpoppy.PublicState
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}
