package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"

	"monorepo/bin-common-handler/models/sock"

	wcpoppy "monorepo/bin-webchat-manager/models/poppy"
	wcrequest "monorepo/bin-webchat-manager/pkg/listenhandler/models/request"

	"github.com/gofrs/uuid"
)

// WebchatV1PoppyCreate sends a request to webchat-manager to create a poppy.
func (r *requestHandler) WebchatV1PoppyCreate(
	ctx context.Context,
	customerID uuid.UUID,
	name string,
	slug string,
	organizationName string,
	agentDescription string,
	domains []string,
	sessionFlowID uuid.UUID,
	messageFlowID uuid.UUID,
) (*wcpoppy.Poppy, error) {
	uri := "/v1/poppies"

	data := &wcrequest.V1DataPoppiesPost{
		CustomerID:       customerID,
		Name:             name,
		Slug:             slug,
		OrganizationName: organizationName,
		AgentDescription: agentDescription,
		Domains:          domains,
		SessionFlowID:    sessionFlowID,
		MessageFlowID:    messageFlowID,
	}

	m, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcpoppy.Poppy
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyGet sends a request to webchat-manager to get the poppy of the customer.
func (r *requestHandler) WebchatV1PoppyGet(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*wcpoppy.Poppy, error) {
	return r.webchatPoppyGet(ctx, id, &wcrequest.V1DataPoppiesIDGet{CustomerID: customerID})
}

// WebchatV1PoppyGetFresh is WebchatV1PoppyGet on the stored row instead of a cached one. An earlier
// webchat-manager ignores the request and may answer from its cache.
func (r *requestHandler) WebchatV1PoppyGetFresh(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*wcpoppy.Poppy, error) {
	return r.webchatPoppyGet(ctx, id, &wcrequest.V1DataPoppiesIDGet{CustomerID: customerID, Fresh: true})
}

func (r *requestHandler) webchatPoppyGet(ctx context.Context, id uuid.UUID, data *wcrequest.V1DataPoppiesIDGet) (*wcpoppy.Poppy, error) {
	uri := fmt.Sprintf("/v1/poppies/%s", id)

	m, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodGet, "webchat/poppies/<poppy-id>", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcpoppy.Poppy
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyGetBySlug sends a request to webchat-manager to get the active poppy of the slug.
// It is used by the public routes and has no customer.
func (r *requestHandler) WebchatV1PoppyGetBySlug(ctx context.Context, slug string) (*wcpoppy.Poppy, error) {
	uri := fmt.Sprintf("/v1/poppies/slug/%s", slug)

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodGet, "webchat/poppies/slug/<slug>", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res wcpoppy.Poppy
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyList sends a request to webchat-manager to get a list of poppies.
// The filters must carry the customer_id.
func (r *requestHandler) WebchatV1PoppyList(ctx context.Context, pageToken string, pageSize uint64, filters map[wcpoppy.Field]any) ([]*wcpoppy.Poppy, error) {
	uri := fmt.Sprintf("/v1/poppies?page_token=%s&page_size=%d", pageToken, pageSize)

	m, err := json.Marshal(filters)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodGet, "webchat/poppies", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res []*wcpoppy.Poppy
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return res, nil
}

// WebchatV1PoppyUpdate sends a request to webchat-manager to update the poppy.
// The slug can not be changed. A nil status or blockedClientIDs keeps the stored value, and so does a
// nil field of signIn.
func (r *requestHandler) WebchatV1PoppyUpdate(
	ctx context.Context,
	customerID uuid.UUID,
	id uuid.UUID,
	name string,
	organizationName string,
	agentDescription string,
	domains []string,
	sessionFlowID uuid.UUID,
	messageFlowID uuid.UUID,
	status *wcpoppy.Status,
	blockedClientIDs *[]string,
	signIn wcpoppy.SignInChange,
) (*wcpoppy.Poppy, error) {
	uri := fmt.Sprintf("/v1/poppies/%s", id)

	data := &wcrequest.V1DataPoppiesIDPut{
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
		SignInSourceNumber:   signIn.SourceNumber,
		SignInScopes:         signIn.Scopes,
		SignInDailySendLimit: signIn.DailySendLimit,
	}

	m, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPut, "webchat/poppies/<poppy-id>", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcpoppy.Poppy
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyDelete sends a request to webchat-manager to delete the poppy of the customer.
func (r *requestHandler) WebchatV1PoppyDelete(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*wcpoppy.Poppy, error) {
	uri := fmt.Sprintf("/v1/poppies/%s", id)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDDelete{CustomerID: customerID})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodDelete, "webchat/poppies/<poppy-id>", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcpoppy.Poppy
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyDocumentsGenerate sends a request to webchat-manager to get the documents
// (poppy.json and oauth-protected-resource) the customer publishes on one domain of the poppy.
func (r *requestHandler) WebchatV1PoppyDocumentsGenerate(ctx context.Context, customerID uuid.UUID, id uuid.UUID, domain string) (*wcpoppy.Documents, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/documents", id)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDDocumentsGet{CustomerID: customerID, Domain: domain})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodGet, "webchat/poppies/<poppy-id>/documents", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcpoppy.Documents
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyPublicDocuments sends a request to webchat-manager to get the documents of one domain
// of the active poppy of the id. It is used by the public route and has no customer.
func (r *requestHandler) WebchatV1PoppyPublicDocuments(ctx context.Context, id uuid.UUID, domain string) (*wcpoppy.Documents, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/public-documents", id)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDPublicDocumentsGet{Domain: domain})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodGet, "webchat/poppies/<poppy-id>/public-documents", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcpoppy.Documents
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyDomainCheck sends a request to webchat-manager to check the domains of the poppy now.
// The check calls the customer domains, so it can take up to 25 seconds.
func (r *requestHandler) WebchatV1PoppyDomainCheck(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*wcpoppy.DomainCheckResult, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/domain-check", id)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDDomainCheckPost{CustomerID: customerID})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/domain-check", requestTimeoutLong, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcpoppy.DomainCheckResult
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyPublicState sends a request to webchat-manager to get whether the active poppy of the slug
// may be served. It is used by the public routes and has no customer.
func (r *requestHandler) WebchatV1PoppyPublicState(ctx context.Context, slug string) (*wcpoppy.PublicState, error) {
	uri := fmt.Sprintf("/v1/poppies/slug/%s/public-state", slug)

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodGet, "webchat/poppies/slug/<slug>/public-state", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res wcpoppy.PublicState
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}
