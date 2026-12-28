package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"

	"monorepo/bin-common-handler/models/sock"

	pmsignin "monorepo/bin-poppy-manager/models/signin"
	pmrequest "monorepo/bin-poppy-manager/pkg/listenhandler/models/request"

	"github.com/gofrs/uuid"
)

// The Poppy sign-in requests. The errors of poppy-manager carry the reason of the refusal. Codes and
// tokens travel in the request bodies, never in the URI.

// PoppyV1PoppyKeyList sends a request to poppy-manager to get the public signing keys.
func (r *requestHandler) PoppyV1PoppyKeyList(ctx context.Context, poppyID uuid.UUID) ([]*pmsignin.PublicKey, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/keys", poppyID)

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodGet, "poppy/poppies/<poppy-id>/keys", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res []*pmsignin.PublicKey
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return res, nil
}

// PoppyV1PoppyTokenSign sends a request to poppy-manager to sign access token claims.
func (r *requestHandler) PoppyV1PoppyTokenSign(ctx context.Context, poppyID uuid.UUID, claims map[string]any) (*pmsignin.SignedToken, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/tokens", poppyID)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDTokensPost{Claims: claims})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/tokens", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmsignin.SignedToken
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyAuthorizationCodeCreate sends a request to poppy-manager to create a grant with its authorization code.
func (r *requestHandler) PoppyV1PoppyAuthorizationCodeCreate(ctx context.Context, poppyID uuid.UUID, clientID string, phoneNumber string, email string, scopes []string, redirectURI string, codeChallenge string) (*pmsignin.IssuedCode, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/authorization-codes", poppyID)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDAuthorizationCodesPost{ClientID: clientID, PhoneNumber: phoneNumber, Email: email, Scopes: scopes, RedirectURI: redirectURI, CodeChallenge: codeChallenge})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/authorization-codes", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmsignin.IssuedCode
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyAuthorizationCodeRedeem sends a request to poppy-manager to redeem an authorization code.
func (r *requestHandler) PoppyV1PoppyAuthorizationCodeRedeem(ctx context.Context, poppyID uuid.UUID, code string, clientID string, redirectURI string, codeVerifier string) (*pmsignin.TokenGrant, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/authorization-codes/redeem", poppyID)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDAuthorizationCodesRedeemPost{Code: code, ClientID: clientID, RedirectURI: redirectURI, CodeVerifier: codeVerifier})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/authorization-codes/redeem", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmsignin.TokenGrant
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyDeviceCodeCreate sends a request to poppy-manager to start a device authorization.
func (r *requestHandler) PoppyV1PoppyDeviceCodeCreate(ctx context.Context, poppyID uuid.UUID, clientID string, scopes []string) (*pmsignin.DeviceAuthorization, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/device-codes", poppyID)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDDeviceCodesPost{ClientID: clientID, Scopes: scopes})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/device-codes", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmsignin.DeviceAuthorization
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyDeviceCodeLookup sends a request to poppy-manager to get the request of a user code.
func (r *requestHandler) PoppyV1PoppyDeviceCodeLookup(ctx context.Context, poppyID uuid.UUID, userCode string) (*pmsignin.DeviceRequest, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/device-codes/lookup", poppyID)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDDeviceCodesUserCodePost{UserCode: userCode})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/device-codes/lookup", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmsignin.DeviceRequest
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyDeviceCodeApprove sends a request to poppy-manager to approve the request of a user code.
func (r *requestHandler) PoppyV1PoppyDeviceCodeApprove(ctx context.Context, poppyID uuid.UUID, userCode string, phoneNumber string, email string, scopes []string) (*pmsignin.DeviceRequest, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/device-codes/approve", poppyID)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDDeviceCodesUserCodePost{UserCode: userCode, PhoneNumber: phoneNumber, Email: email, Scopes: scopes})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/device-codes/approve", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmsignin.DeviceRequest
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyDeviceCodeDeny sends a request to poppy-manager to deny the request of a user code.
func (r *requestHandler) PoppyV1PoppyDeviceCodeDeny(ctx context.Context, poppyID uuid.UUID, userCode string) (*pmsignin.DeviceRequest, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/device-codes/deny", poppyID)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDDeviceCodesUserCodePost{UserCode: userCode})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/device-codes/deny", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmsignin.DeviceRequest
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyDeviceCodePoll sends a request to poppy-manager to poll a device code.
func (r *requestHandler) PoppyV1PoppyDeviceCodePoll(ctx context.Context, poppyID uuid.UUID, deviceCode string, clientID string) (*pmsignin.TokenGrant, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/device-codes/poll", poppyID)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDDeviceCodesPollPost{DeviceCode: deviceCode, ClientID: clientID})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/device-codes/poll", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmsignin.TokenGrant
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyRefreshTokenRotate sends a request to poppy-manager to rotate a refresh token.
func (r *requestHandler) PoppyV1PoppyRefreshTokenRotate(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string, scopes []string) (*pmsignin.TokenGrant, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/refresh-tokens/rotate", poppyID)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDRefreshTokensPost{RefreshToken: refreshToken, ClientID: clientID, Scopes: scopes})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/refresh-tokens/rotate", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmsignin.TokenGrant
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyRefreshTokenRevoke sends a request to poppy-manager to revoke the grant of a refresh token.
func (r *requestHandler) PoppyV1PoppyRefreshTokenRevoke(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string) error {
	uri := fmt.Sprintf("/v1/poppies/%s/refresh-tokens/revoke", poppyID)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDRefreshTokensPost{RefreshToken: refreshToken, ClientID: clientID})
	if err != nil {
		return err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/refresh-tokens/revoke", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return err
	}

	return parseResponse(tmp, nil)
}

// PoppyV1PoppyGrantGet sends a request to poppy-manager to get a live grant.
func (r *requestHandler) PoppyV1PoppyGrantGet(ctx context.Context, poppyID uuid.UUID, grantID uuid.UUID) (*pmsignin.Grant, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/grants/%s", poppyID, grantID)

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodGet, "poppy/poppies/<poppy-id>/grants/<grant-id>", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res pmsignin.Grant
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppySigningKeyRotate sends a request to poppy-manager to store a new signing key.
func (r *requestHandler) PoppyV1PoppySigningKeyRotate(ctx context.Context, customerID uuid.UUID, poppyID uuid.UUID, revokePrevious bool) (*pmsignin.KeyRotation, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/signing-keys/rotate", poppyID)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDSigningKeysRotatePost{CustomerID: customerID, RevokePrevious: revokePrevious})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/signing-keys/rotate", requestTimeoutLong, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmsignin.KeyRotation
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// PoppyV1PoppyGrantsRevoke sends a request to poppy-manager to end every sign-in of the
// configuration.
func (r *requestHandler) PoppyV1PoppyGrantsRevoke(ctx context.Context, customerID uuid.UUID, poppyID uuid.UUID) (*pmsignin.GrantsRevocation, error) {
	uri := fmt.Sprintf("/v1/poppies/%s/grants/revoke", poppyID)

	m, err := json.Marshal(&pmrequest.V1DataPoppiesIDGrantsRevokePost{CustomerID: customerID})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestPoppy(ctx, uri, sock.RequestMethodPost, "poppy/poppies/<poppy-id>/grants/revoke", requestTimeoutLong, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res pmsignin.GrantsRevocation
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}
