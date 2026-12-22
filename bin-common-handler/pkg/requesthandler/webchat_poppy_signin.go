package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"

	"monorepo/bin-common-handler/models/sock"

	wcsignin "monorepo/bin-webchat-manager/models/signin"
	wcrequest "monorepo/bin-webchat-manager/pkg/listenhandler/models/request"

	"github.com/gofrs/uuid"
)

// The Poppy sign-in requests. The errors of webchat-manager carry the reason of the refusal. Codes and
// tokens travel in the request bodies, never in the URI.

// WebchatV1PoppyKeyList sends a request to webchat-manager to get the public signing keys.
func (r *requestHandler) WebchatV1PoppyKeyList(ctx context.Context, poppyID uuid.UUID) ([]*wcsignin.PublicKey, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/keys", poppyID)

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodGet, "webchat/poppies/<poppy-id>/keys", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res []*wcsignin.PublicKey
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return res, nil
}

// WebchatV1PoppyTokenSign sends a request to webchat-manager to sign access token claims.
func (r *requestHandler) WebchatV1PoppyTokenSign(ctx context.Context, poppyID uuid.UUID, claims map[string]any) (*wcsignin.SignedToken, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/tokens", poppyID)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDTokensPost{Claims: claims})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/tokens", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcsignin.SignedToken
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyAuthorizationCodeCreate sends a request to webchat-manager to create a grant with its authorization code.
func (r *requestHandler) WebchatV1PoppyAuthorizationCodeCreate(ctx context.Context, poppyID uuid.UUID, clientID string, phoneNumber string, scopes []string, redirectURI string, codeChallenge string) (*wcsignin.IssuedCode, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/authorization-codes", poppyID)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDAuthorizationCodesPost{ClientID: clientID, PhoneNumber: phoneNumber, Scopes: scopes, RedirectURI: redirectURI, CodeChallenge: codeChallenge})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/authorization-codes", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcsignin.IssuedCode
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyAuthorizationCodeRedeem sends a request to webchat-manager to redeem an authorization code.
func (r *requestHandler) WebchatV1PoppyAuthorizationCodeRedeem(ctx context.Context, poppyID uuid.UUID, code string, clientID string, redirectURI string, codeVerifier string) (*wcsignin.TokenGrant, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/authorization-codes/redeem", poppyID)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDAuthorizationCodesRedeemPost{Code: code, ClientID: clientID, RedirectURI: redirectURI, CodeVerifier: codeVerifier})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/authorization-codes/redeem", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcsignin.TokenGrant
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyDeviceCodeCreate sends a request to webchat-manager to start a device authorization.
func (r *requestHandler) WebchatV1PoppyDeviceCodeCreate(ctx context.Context, poppyID uuid.UUID, clientID string, scopes []string) (*wcsignin.DeviceAuthorization, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/device-codes", poppyID)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDDeviceCodesPost{ClientID: clientID, Scopes: scopes})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/device-codes", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcsignin.DeviceAuthorization
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyDeviceCodeLookup sends a request to webchat-manager to get the request of a user code.
func (r *requestHandler) WebchatV1PoppyDeviceCodeLookup(ctx context.Context, poppyID uuid.UUID, userCode string) (*wcsignin.DeviceRequest, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/device-codes/lookup", poppyID)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDDeviceCodesUserCodePost{UserCode: userCode})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/device-codes/lookup", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcsignin.DeviceRequest
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyDeviceCodeApprove sends a request to webchat-manager to approve the request of a user code.
func (r *requestHandler) WebchatV1PoppyDeviceCodeApprove(ctx context.Context, poppyID uuid.UUID, userCode string, phoneNumber string, scopes []string) (*wcsignin.DeviceRequest, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/device-codes/approve", poppyID)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDDeviceCodesUserCodePost{UserCode: userCode, PhoneNumber: phoneNumber, Scopes: scopes})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/device-codes/approve", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcsignin.DeviceRequest
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyDeviceCodeDeny sends a request to webchat-manager to deny the request of a user code.
func (r *requestHandler) WebchatV1PoppyDeviceCodeDeny(ctx context.Context, poppyID uuid.UUID, userCode string) (*wcsignin.DeviceRequest, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/device-codes/deny", poppyID)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDDeviceCodesUserCodePost{UserCode: userCode})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/device-codes/deny", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcsignin.DeviceRequest
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyDeviceCodePoll sends a request to webchat-manager to poll a device code.
func (r *requestHandler) WebchatV1PoppyDeviceCodePoll(ctx context.Context, poppyID uuid.UUID, deviceCode string, clientID string) (*wcsignin.TokenGrant, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/device-codes/poll", poppyID)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDDeviceCodesPollPost{DeviceCode: deviceCode, ClientID: clientID})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/device-codes/poll", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcsignin.TokenGrant
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyRefreshTokenRotate sends a request to webchat-manager to rotate a refresh token.
func (r *requestHandler) WebchatV1PoppyRefreshTokenRotate(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string, scopes []string) (*wcsignin.TokenGrant, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/refresh-tokens/rotate", poppyID)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDRefreshTokensPost{RefreshToken: refreshToken, ClientID: clientID, Scopes: scopes})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/refresh-tokens/rotate", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcsignin.TokenGrant
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyRefreshTokenRevoke sends a request to webchat-manager to revoke the grant of a refresh token.
func (r *requestHandler) WebchatV1PoppyRefreshTokenRevoke(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string) error {
	uri := fmt.Sprintf("/v1/poppies/%s/refresh-tokens/revoke", poppyID)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDRefreshTokensPost{RefreshToken: refreshToken, ClientID: clientID})
	if err != nil {
		return err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/refresh-tokens/revoke", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return err
	}

	return parseResponse(tmp, nil)
}

// WebchatV1PoppyGrantGet sends a request to webchat-manager to get a live grant.
func (r *requestHandler) WebchatV1PoppyGrantGet(ctx context.Context, poppyID uuid.UUID, grantID uuid.UUID) (*wcsignin.Grant, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/grants/%s", poppyID, grantID)

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodGet, "webchat/poppies/<poppy-id>/grants/<grant-id>", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res wcsignin.Grant
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppySigningKeyRotate sends a request to webchat-manager to store a new signing key.
func (r *requestHandler) WebchatV1PoppySigningKeyRotate(ctx context.Context, customerID uuid.UUID, poppyID uuid.UUID, revokePrevious bool) (*wcsignin.KeyRotation, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/signing-keys/rotate", poppyID)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDSigningKeysRotatePost{CustomerID: customerID, RevokePrevious: revokePrevious})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/signing-keys/rotate", requestTimeoutLong, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcsignin.KeyRotation
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// WebchatV1PoppyGrantsRevoke sends a request to webchat-manager to end every sign-in of the
// configuration.
func (r *requestHandler) WebchatV1PoppyGrantsRevoke(ctx context.Context, customerID uuid.UUID, poppyID uuid.UUID) (*wcsignin.GrantsRevocation, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/grants/revoke", poppyID)

	m, err := json.Marshal(&wcrequest.V1DataPoppiesIDGrantsRevokePost{CustomerID: customerID})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestWebchat(ctx, uri, sock.RequestMethodPost, "webchat/poppies/<poppy-id>/grants/revoke", requestTimeoutLong, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res wcsignin.GrantsRevocation
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}
