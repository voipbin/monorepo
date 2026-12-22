package requesthandler

import (
	"context"
	"testing"

	wcpoppy "monorepo/bin-webchat-manager/models/poppy"
	wcsignin "monorepo/bin-webchat-manager/models/signin"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/models/sock"
)

func Test_WebchatV1PoppySigninWrappers(t *testing.T) {
	poppyID := uuid.FromStringOrNil("3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18")
	customerID := uuid.FromStringOrNil("7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30")
	enabled := true
	number := "+15550100100"

	cases := []rpcCase{
		{
			name:           "signing_key_rotate",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/signing-keys/rotate",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","revoke_previous":true}`,
			responseData:   `{"kid":"k2"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppySigningKeyRotate(context.Background(), customerID, poppyID, true)
			},
			expectRes: &wcsignin.KeyRotation{KID: "k2"},
		},
		{
			name:           "grants_revoke",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/grants/revoke",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30"}`,
			responseData:   `{"revoked":4}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyGrantsRevoke(context.Background(), customerID, poppyID)
			},
			expectRes: &wcsignin.GrantsRevocation{Revoked: 4},
		},
		{
			name:           "keys",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/keys",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeNone,
			responseData:   `[{"kid":"k1","alg":"RS256"}]`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyKeyList(context.Background(), poppyID)
			},
			expectRes: []*wcsignin.PublicKey{{KID: "k1", Alg: "RS256"}},
		},
		{
			name:           "sign",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/tokens",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"claims":{"sub":"s"}}`,
			responseData:   `{"token":"t","kid":"k1"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyTokenSign(context.Background(), poppyID, map[string]any{"sub": "s"})
			},
			expectRes: &wcsignin.SignedToken{Token: "t", KID: "k1"},
		},
		{
			name:           "code_create",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/authorization-codes",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"client_id":"c","phone_number":"p","scopes":["s"],"redirect_uri":"r","code_challenge":"h"}`,
			responseData:   `{"code":"x","expires_in":60}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyAuthorizationCodeCreate(context.Background(), poppyID, "c", "p", []string{"s"}, "r", "h")
			},
			expectRes: &wcsignin.IssuedCode{Code: "x", ExpiresIn: 60},
		},
		{
			name:           "code_redeem",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/authorization-codes/redeem",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"code":"x","client_id":"c","redirect_uri":"r","code_verifier":"v"}`,
			responseData:   `{"refresh_token":"rt"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyAuthorizationCodeRedeem(context.Background(), poppyID, "x", "c", "r", "v")
			},
			expectRes: &wcsignin.TokenGrant{RefreshToken: "rt"},
		},
		{
			name:           "device_create",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/device-codes",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"client_id":"c","scopes":["s"]}`,
			responseData:   `{"device_code":"d"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyDeviceCodeCreate(context.Background(), poppyID, "c", []string{"s"})
			},
			expectRes: &wcsignin.DeviceAuthorization{DeviceCode: "d"},
		},
		{
			name:           "device_lookup",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/device-codes/lookup",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"user_code":"u"}`,
			responseData:   `{"client_id":"c"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyDeviceCodeLookup(context.Background(), poppyID, "u")
			},
			expectRes: &wcsignin.DeviceRequest{ClientID: "c"},
		},
		{
			name:           "device_approve",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/device-codes/approve",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"user_code":"u","phone_number":"p","scopes":["s"]}`,
			responseData:   `{"client_id":"c"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyDeviceCodeApprove(context.Background(), poppyID, "u", "p", []string{"s"})
			},
			expectRes: &wcsignin.DeviceRequest{ClientID: "c"},
		},
		{
			name:           "device_deny",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/device-codes/deny",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"user_code":"u"}`,
			responseData:   `{"client_id":"c"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyDeviceCodeDeny(context.Background(), poppyID, "u")
			},
			expectRes: &wcsignin.DeviceRequest{ClientID: "c"},
		},
		{
			name:           "device_poll",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/device-codes/poll",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"device_code":"d","client_id":"c"}`,
			responseData:   `{"refresh_token":"rt"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyDeviceCodePoll(context.Background(), poppyID, "d", "c")
			},
			expectRes: &wcsignin.TokenGrant{RefreshToken: "rt"},
		},
		{
			name:           "rotate",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/refresh-tokens/rotate",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"refresh_token":"rt0","client_id":"c","scopes":["s"]}`,
			responseData:   `{"refresh_token":"rt"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyRefreshTokenRotate(context.Background(), poppyID, "rt0", "c", []string{"s"})
			},
			expectRes: &wcsignin.TokenGrant{RefreshToken: "rt"},
		},
		{
			name:           "revoke",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/refresh-tokens/revoke",
			expectMethod:   sock.RequestMethodPost,
			expectDataType: ContentTypeJSON,
			expectData:     `{"refresh_token":"rt0","client_id":"c"}`,
			responseData:   `{}`,
			call: func(h *requestHandler) (any, error) {
				return nil, h.WebchatV1PoppyRefreshTokenRevoke(context.Background(), poppyID, "rt0", "c")
			},
			expectRes: nil,
		},
		{
			name:           "grant",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/grants/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeNone,
			responseData:   `{"client_id":"c"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyGrantGet(context.Background(), poppyID, poppyID)
			},
			expectRes: &wcsignin.Grant{ClientID: "c"},
		},
		{
			name:           "get_fresh",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodGet,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","fresh":true}`,
			responseData:   `{"slug":"s"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyGetFresh(context.Background(), customerID, poppyID)
			},
			expectRes: &wcpoppy.Poppy{Slug: "s"},
		},
		{
			name:           "update_without_sign_in_is_the_earlier_request",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodPut,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","name":"a","session_flow_id":"00000000-0000-0000-0000-000000000000","message_flow_id":"00000000-0000-0000-0000-000000000000"}`,
			// a response of an earlier webchat-manager has no sign-in field
			responseData: `{"slug":"s"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyUpdate(context.Background(), customerID, poppyID, "a", "", "", nil, uuid.Nil, uuid.Nil, nil, nil, wcpoppy.SignInChange{})
			},
			expectRes: &wcpoppy.Poppy{Slug: "s"},
		},
		{
			name:           "update_sign_in",
			queue:          webchatQueue,
			expectURI:      "/v1/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18",
			expectMethod:   sock.RequestMethodPut,
			expectDataType: ContentTypeJSON,
			expectData:     `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","name":"a","session_flow_id":"00000000-0000-0000-0000-000000000000","message_flow_id":"00000000-0000-0000-0000-000000000000","sign_in_enabled":true,"sign_in_source_number":"+15550100100"}`,
			responseData:   `{"slug":"s"}`,
			call: func(h *requestHandler) (any, error) {
				return h.WebchatV1PoppyUpdate(context.Background(), customerID, poppyID, "a", "", "", nil, uuid.Nil, uuid.Nil, nil, nil, wcpoppy.SignInChange{Enabled: &enabled, SourceNumber: &number})
			},
			expectRes: &wcpoppy.Poppy{Slug: "s"},
		},
	}

	runRPCCases(t, cases)
}
