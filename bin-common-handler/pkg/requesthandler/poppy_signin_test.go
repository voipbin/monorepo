package requesthandler

import (
	"context"
	"testing"

	pmpoppy "monorepo/bin-poppy-manager/models/poppy"
	pmsignin "monorepo/bin-poppy-manager/models/signin"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/models/sock"
)

func Test_PoppyV1PoppySigninWrappers(t *testing.T) {
	poppyID := uuid.FromStringOrNil("3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18")
	customerID := uuid.FromStringOrNil("7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30")
	enabled := true
	number := "+15550100100"

	cases := []rpcCase{
		{
			name:           "signing_key_rotate",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/signing-keys/rotate",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","revoke_previous":true}`,
			responseData:   `{"kid":"k2"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppySigningKeyRotate(context.Background(), customerID, poppyID, true)
			},
			expectRes: &pmsignin.KeyRotation{KID: "k2"},
		},
		{
			name:           "grants_revoke",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/grants/revoke",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30"}`,
			responseData:   `{"revoked":4}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyGrantsRevoke(context.Background(), customerID, poppyID)
			},
			expectRes: &pmsignin.GrantsRevocation{Revoked: 4},
		},
		{
			name:           "keys",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/keys",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeNone,
			responseData:   `[{"kid":"k1","alg":"RS256"}]`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyKeyList(context.Background(), poppyID)
			},
			expectRes: []*pmsignin.PublicKey{{KID: "k1", Alg: "RS256"}},
		},
		{
			name:           "sign",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/tokens",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"claims":{"sub":"s"}}`,
			responseData:   `{"token":"t","kid":"k1"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyTokenSign(context.Background(), poppyID, map[string]any{"sub": "s"})
			},
			expectRes: &pmsignin.SignedToken{Token: "t", KID: "k1"},
		},
		{
			name:           "code_create",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/authorization-codes",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"client_id":"c","phone_number":"p","scopes":["s"],"redirect_uri":"r","code_challenge":"h"}`,
			responseData:   `{"code":"x","expires_in":60}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyAuthorizationCodeCreate(context.Background(), poppyID, "c", "p", []string{"s"}, "r", "h")
			},
			expectRes: &pmsignin.IssuedCode{Code: "x", ExpiresIn: 60},
		},
		{
			name:           "code_redeem",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/authorization-codes/redeem",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"code":"x","client_id":"c","redirect_uri":"r","code_verifier":"v"}`,
			responseData:   `{"refresh_token":"rt"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyAuthorizationCodeRedeem(context.Background(), poppyID, "x", "c", "r", "v")
			},
			expectRes: &pmsignin.TokenGrant{RefreshToken: "rt"},
		},
		{
			name:           "device_create",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/device-codes",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"client_id":"c","scopes":["s"]}`,
			responseData:   `{"device_code":"d"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyDeviceCodeCreate(context.Background(), poppyID, "c", []string{"s"})
			},
			expectRes: &pmsignin.DeviceAuthorization{DeviceCode: "d"},
		},
		{
			name:           "device_lookup",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/device-codes/lookup",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"user_code":"u"}`,
			responseData:   `{"client_id":"c"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyDeviceCodeLookup(context.Background(), poppyID, "u")
			},
			expectRes: &pmsignin.DeviceRequest{ClientID: "c"},
		},
		{
			name:           "device_approve",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/device-codes/approve",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"user_code":"u","phone_number":"p","scopes":["s"]}`,
			responseData:   `{"client_id":"c"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyDeviceCodeApprove(context.Background(), poppyID, "u", "p", []string{"s"})
			},
			expectRes: &pmsignin.DeviceRequest{ClientID: "c"},
		},
		{
			name:           "device_deny",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/device-codes/deny",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"user_code":"u"}`,
			responseData:   `{"client_id":"c"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyDeviceCodeDeny(context.Background(), poppyID, "u")
			},
			expectRes: &pmsignin.DeviceRequest{ClientID: "c"},
		},
		{
			name:           "device_poll",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/device-codes/poll",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"device_code":"d","client_id":"c"}`,
			responseData:   `{"refresh_token":"rt"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyDeviceCodePoll(context.Background(), poppyID, "d", "c")
			},
			expectRes: &pmsignin.TokenGrant{RefreshToken: "rt"},
		},
		{
			name:           "rotate",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/refresh-tokens/rotate",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"refresh_token":"rt0","client_id":"c","scopes":["s"]}`,
			responseData:   `{"refresh_token":"rt"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyRefreshTokenRotate(context.Background(), poppyID, "rt0", "c", []string{"s"})
			},
			expectRes: &pmsignin.TokenGrant{RefreshToken: "rt"},
		},
		{
			name:           "revoke",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/refresh-tokens/revoke",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"refresh_token":"rt0","client_id":"c"}`,
			responseData:   `{}`,
			call: func(h *requestHandler) (any, error) {
				return nil, h.PoppyV1PoppyRefreshTokenRevoke(context.Background(), poppyID, "rt0", "c")
			},
			expectRes: nil,
		},
		{
			name:           "grant",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/grants/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeNone,
			responseData:   `{"client_id":"c"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyGrantGet(context.Background(), poppyID, poppyID)
			},
			expectRes: &pmsignin.Grant{ClientID: "c"},
		},
		{
			name:           "get_fresh",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","fresh":true}`,
			responseData:   `{"slug":"s"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyGetFresh(context.Background(), customerID, poppyID)
			},
			expectRes: &pmpoppy.Poppy{Slug: "s"},
		},
		{
			name:           "update_without_sign_in_is_the_earlier_request",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodPut,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","name":"a","session_flow_id":"00000000-0000-0000-0000-000000000000","message_flow_id":"00000000-0000-0000-0000-000000000000"}`,
			// a response of an earlier poppy-manager has no sign-in field
			responseData: `{"slug":"s"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyUpdate(context.Background(), customerID, poppyID, "a", "", "", nil, uuid.Nil, uuid.Nil, nil, nil, pmpoppy.SignInChange{})
			},
			expectRes: &pmpoppy.Poppy{Slug: "s"},
		},
		{
			name:           "update_sign_in",
			queue:          poppyQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodPut,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","name":"a","session_flow_id":"00000000-0000-0000-0000-000000000000","message_flow_id":"00000000-0000-0000-0000-000000000000","sign_in_enabled":true,"sign_in_source_number":"+15550100100"}`,
			responseData:   `{"slug":"s"}`,
			call: func(h *requestHandler) (any, error) {
				return h.PoppyV1PoppyUpdate(context.Background(), customerID, poppyID, "a", "", "", nil, uuid.Nil, uuid.Nil, nil, nil, pmpoppy.SignInChange{Enabled: &enabled, SourceNumber: &number})
			},
			expectRes: &pmpoppy.Poppy{Slug: "s"},
		},
	}

	runRPCCases(t, cases)
}
