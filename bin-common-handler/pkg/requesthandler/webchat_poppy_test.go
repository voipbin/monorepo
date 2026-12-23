package requesthandler

import (
	"context"
	"testing"

	wcpoppy "monorepo/bin-webchat-manager/models/poppy"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
)

func Test_WebchatV1PoppyWrappers(t *testing.T) {
	poppyID := uuid.FromStringOrNil("3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18")
	customerID := uuid.FromStringOrNil("7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30")
	sessionFlowID := uuid.FromStringOrNil("b1d3f5a7-9c6e-4f08-9a4a-6c8e0a2c4e52")

	poppyWant := &wcpoppy.Poppy{
		Identity: identity.Identity{ID: poppyID, CustomerID: customerID},
		Slug:     "acme-support",
		Status:   wcpoppy.StatusActive,
	}
	const poppyResponse = `{"id":"3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18","customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","slug":"acme-support","status":"active"}`

	inactive := wcpoppy.StatusInactive
	blocked := []string{"client-a"}
	empty := []string{}

	cases := []rpcCase{
		{
			name:           "create",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","name":"Acme","slug":"acme-support","organization_name":"Acme Inc","agent_description":"Support agent","domains":["example.com"],"session_flow_id":"b1d3f5a7-9c6e-4f08-9a4a-6c8e0a2c4e52","message_flow_id":"00000000-0000-0000-0000-000000000000"}`,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyCreate(context.Background(), customerID, "Acme", "acme-support", "Acme Inc", "Support agent", []string{"example.com"}, sessionFlowID, uuid.Nil)
			},
			expectRes: poppyWant,
		},
		{
			name:           "get_sends_customer_in_body",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30"}`,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyGet(context.Background(), customerID, poppyID)
			},
			expectRes: poppyWant,
		},
		{
			name:           "get_by_slug_has_no_body",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/slug/acme-support",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeNone,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyGetBySlug(context.Background(), "acme-support")
			},
			expectRes: poppyWant,
		},
		{
			name:           "list",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies?page_token=token-1&page_size=10",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30"}`,
			responseData:   `[` + poppyResponse + `]`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyList(context.Background(), "token-1", 10, map[wcpoppy.Field]any{wcpoppy.FieldCustomerID: customerID})
			},
			expectRes: []*wcpoppy.Poppy{poppyWant},
		},
		{
			name:           "update_with_status_and_blocked",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodPut,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","name":"renamed","session_flow_id":"00000000-0000-0000-0000-000000000000","message_flow_id":"00000000-0000-0000-0000-000000000000","status":"inactive","blocked_client_ids":["client-a"]}`,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyUpdate(context.Background(), customerID, poppyID, "renamed", "", "", nil, uuid.Nil, uuid.Nil, &inactive, &blocked, wcpoppy.SignInChange{})
			},
			expectRes: poppyWant,
		},
		{
			name:           "update_nil_status_and_blocked_omit_keys",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodPut,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","name":"renamed","session_flow_id":"00000000-0000-0000-0000-000000000000","message_flow_id":"00000000-0000-0000-0000-000000000000"}`,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyUpdate(context.Background(), customerID, poppyID, "renamed", "", "", nil, uuid.Nil, uuid.Nil, nil, nil, wcpoppy.SignInChange{})
			},
			expectRes: poppyWant,
		},
		{
			name:           "update_empty_blocked_list_clears",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodPut,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","name":"renamed","session_flow_id":"00000000-0000-0000-0000-000000000000","message_flow_id":"00000000-0000-0000-0000-000000000000","blocked_client_ids":[]}`,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyUpdate(context.Background(), customerID, poppyID, "renamed", "", "", nil, uuid.Nil, uuid.Nil, nil, &empty, wcpoppy.SignInChange{})
			},
			expectRes: poppyWant,
		},
		{
			name:           "delete_sends_customer_in_body",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodDelete,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30"}`,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyDelete(context.Background(), customerID, poppyID)
			},
			expectRes: poppyWant,
		},
		{
			name:           "documents_generate_sends_customer_and_domain",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/documents",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","domain":"example.com"}`,
			responseData:   `{"domain":"example.com","poppy_json":"{}\n","oauth_protected_resource":"{}\n"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyDocumentsGenerate(context.Background(), customerID, poppyID, "example.com")
			},
			expectRes: &wcpoppy.Documents{Domain: "example.com", PoppyJSON: "{}\n", OAuthProtectedResource: "{}\n"},
		},
		{
			name:           "public_documents_sends_only_the_domain",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/public-documents",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeJSON,
			expectData:     `{"domain":"example.com"}`,
			responseData:   `{"domain":"example.com","poppy_json":"{}\n","oauth_protected_resource":"{}\n"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyPublicDocuments(context.Background(), poppyID, "example.com")
			},
			expectRes: &wcpoppy.Documents{Domain: "example.com", PoppyJSON: "{}\n", OAuthProtectedResource: "{}\n"},
		},
		{
			name:           "domain_check_sends_customer",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/domain-check",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30"}`,
			responseData:   `{"poppy":` + poppyResponse + `,"domains":[{"domain":"example.com","verified":true,"poppy_json_check":{"verified":true,"reason":"ok"},"oauth_protected_resource_check":{"verified":true,"reason":"ok"}}]}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyDomainCheck(context.Background(), customerID, poppyID)
			},
			expectRes: &wcpoppy.DomainCheckResult{
				Poppy: poppyWant,
				Domains: []wcpoppy.DomainCheck{{
					Domain:                      "example.com",
					Verified:                    true,
					PoppyJSONCheck:              wcpoppy.DocumentCheck{Verified: true, Reason: wcpoppy.CheckReasonOK},
					OAuthProtectedResourceCheck: wcpoppy.DocumentCheck{Verified: true, Reason: wcpoppy.CheckReasonOK},
				}},
			},
		},
		{
			name:           "public_state_has_no_body",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/slug/acme-support/public-state",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeNone,
			responseData:   `{"serving":true,"reason":"","poppy":` + poppyResponse + `,"issuer":"https://api.example.net/poppies/acme-support","conversation_endpoint":"https://api.example.net/poppies/acme-support/conversations"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyPublicState(context.Background(), "acme-support")
			},
			expectRes: &wcpoppy.PublicState{
				Serving:              true,
				Poppy:                poppyWant,
				Issuer:               "https://api.example.net/poppies/acme-support",
				ConversationEndpoint: "https://api.example.net/poppies/acme-support/conversations",
			},
		},
	}

	runRPCCases(t, cases)
}
