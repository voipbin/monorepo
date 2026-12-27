package requesthandler

import (
	"context"
	"testing"

	pmpoppy "monorepo/bin-poppy-manager/models/poppy"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
)

const poppyQueue = "bin-manager.poppy-manager.request"

func Test_PoppyV1PoppyWrappers(t *testing.T) {
	poppyID := uuid.FromStringOrNil("3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18")
	customerID := uuid.FromStringOrNil("7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30")
	sessionFlowID := uuid.FromStringOrNil("b1d3f5a7-9c6e-4f08-9a4a-6c8e0a2c4e52")

	poppyWant := &pmpoppy.Poppy{
		Identity: identity.Identity{ID: poppyID, CustomerID: customerID},
		Slug:     "acme-support",
		Status:   pmpoppy.StatusActive,
	}
	const poppyResponse = `{"id":"3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18","customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","slug":"acme-support","status":"active"}`

	inactive := pmpoppy.StatusInactive
	blocked := []string{"client-a"}
	empty := []string{}

	cases := []rpcCase{
		{
			name:           "create",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","name":"Acme","organization_name":"Acme Inc","agent_description":"Support agent","domains":["example.com"],"session_flow_id":"b1d3f5a7-9c6e-4f08-9a4a-6c8e0a2c4e52","message_flow_id":"00000000-0000-0000-0000-000000000000"}`,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyCreate(context.Background(), customerID, "Acme", "Acme Inc", "Support agent", []string{"example.com"}, sessionFlowID, uuid.Nil, pmpoppy.SignInChange{})
			},
			expectRes: poppyWant,
		},
		{
			name:           "get_sends_customer_in_body",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30"}`,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyGet(context.Background(), customerID, poppyID)
			},
			expectRes: poppyWant,
		},
		{
			name:           "list",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies?page_token=token-1&page_size=10",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30"}`,
			responseData:   `[` + poppyResponse + `]`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyList(context.Background(), "token-1", 10, map[pmpoppy.Field]any{pmpoppy.FieldCustomerID: customerID})
			},
			expectRes: []*pmpoppy.Poppy{poppyWant},
		},
		{
			name:           "update_with_status_and_blocked",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodPut,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","name":"renamed","session_flow_id":"00000000-0000-0000-0000-000000000000","message_flow_id":"00000000-0000-0000-0000-000000000000","status":"inactive","blocked_client_ids":["client-a"]}`,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyUpdate(context.Background(), customerID, poppyID, "renamed", "", "", nil, uuid.Nil, uuid.Nil, &inactive, &blocked, pmpoppy.SignInChange{})
			},
			expectRes: poppyWant,
		},
		{
			name:           "update_nil_status_and_blocked_omit_keys",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodPut,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","name":"renamed","session_flow_id":"00000000-0000-0000-0000-000000000000","message_flow_id":"00000000-0000-0000-0000-000000000000"}`,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyUpdate(context.Background(), customerID, poppyID, "renamed", "", "", nil, uuid.Nil, uuid.Nil, nil, nil, pmpoppy.SignInChange{})
			},
			expectRes: poppyWant,
		},
		{
			name:           "update_empty_blocked_list_clears",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodPut,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","name":"renamed","session_flow_id":"00000000-0000-0000-0000-000000000000","message_flow_id":"00000000-0000-0000-0000-000000000000","blocked_client_ids":[]}`,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyUpdate(context.Background(), customerID, poppyID, "renamed", "", "", nil, uuid.Nil, uuid.Nil, nil, &empty, pmpoppy.SignInChange{})
			},
			expectRes: poppyWant,
		},
		{
			name:           "delete_sends_customer_in_body",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodDelete,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30"}`,
			responseData:   poppyResponse,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyDelete(context.Background(), customerID, poppyID)
			},
			expectRes: poppyWant,
		},
		{
			name:           "documents_generate_sends_customer_and_domain",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/documents",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","domain":"example.com"}`,
			responseData:   `{"domain":"example.com","poppy_json":"{}\n","oauth_protected_resource":"{}\n"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyDocumentsGenerate(context.Background(), customerID, poppyID, "example.com")
			},
			expectRes: &pmpoppy.Documents{Domain: "example.com", PoppyJSON: "{}\n", OAuthProtectedResource: "{}\n"},
		},
		{
			name:           "public_documents_sends_only_the_domain",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/public-documents",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeJSON,
			expectData:     `{"domain":"example.com"}`,
			responseData:   `{"domain":"example.com","poppy_json":"{}\n","oauth_protected_resource":"{}\n"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyPublicDocuments(context.Background(), poppyID, "example.com")
			},
			expectRes: &pmpoppy.Documents{Domain: "example.com", PoppyJSON: "{}\n", OAuthProtectedResource: "{}\n"},
		},
		{
			name:           "domain_check_sends_customer",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/domain-check",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30"}`,
			responseData:   `{"poppy":` + poppyResponse + `,"domains":[{"domain":"example.com","verified":true,"poppy_json_check":{"verified":true,"reason":"ok"},"oauth_protected_resource_check":{"verified":true,"reason":"ok"}}]}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyDomainCheck(context.Background(), customerID, poppyID)
			},
			expectRes: &pmpoppy.DomainCheckResult{
				Poppy: poppyWant,
				Domains: []pmpoppy.DomainCheck{{
					Domain:                      "example.com",
					Verified:                    true,
					PoppyJSONCheck:              pmpoppy.DocumentCheck{Verified: true, Reason: pmpoppy.CheckReasonOK},
					OAuthProtectedResourceCheck: pmpoppy.DocumentCheck{Verified: true, Reason: pmpoppy.CheckReasonOK},
				}},
			},
		},
		{
			name:           "public_state_has_no_body",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/public-state",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeNone,
			responseData:   `{"serving":true,"reason":"","poppy":` + poppyResponse + `,"issuer":"https://api.example.net/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18","conversation_endpoint":"https://api.example.net/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/conversations"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyPublicState(context.Background(), poppyID)
			},
			expectRes: &pmpoppy.PublicState{
				Serving:              true,
				Poppy:                poppyWant,
				Issuer:               "https://api.example.net/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
				ConversationEndpoint: "https://api.example.net/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/conversations",
			},
		},
	}

	runRPCCases(t, cases)
}
