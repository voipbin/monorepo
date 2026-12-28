package listenhandler

import (
	"context"
	"encoding/json"
	"strings"

	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-poppy-manager/pkg/listenhandler/models/request"
)

// The sign-in requests carry codes, tokens and phone numbers: nothing of a request or response body
// is logged here.

// signinRequest parses the poppy id and the body of a sign-in request. It returns a response when
// the request is not usable.
func signinRequest(m *sock.Request, req any) (*logrus.Entry, uuid.UUID, *sock.Response) {
	log := logrus.WithFields(logrus.Fields{
		"func":   "signinRequest",
		"method": m.Method,
		"uri":    m.URI,
	})

	id := poppyID(m)
	if id == uuid.Nil {
		log.Errorf("Invalid poppy ID.")
		return log, uuid.Nil, simpleResponse(400)
	}
	if req != nil {
		if err := json.Unmarshal([]byte(m.Data), req); err != nil {
			log.Debug("Could not unmarshal the data.")
			return log, uuid.Nil, simpleResponse(400)
		}
	}

	return log, id, nil
}

// signinResponse answers with the result of a sign-in operation.
func signinResponse(log *logrus.Entry, v any, err error) (*sock.Response, error) {
	if err != nil {
		log.Infof("Could not handle the sign-in request. err: %v", err)
		return errorResponse(err), nil
	}

	return poppyResponse(log, v)
}

// processV1PoppiesIDKeysGet handles GET /v1/poppies/<poppy-id>/keys
func (h *listenHandler) processV1PoppiesIDKeysGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log, id, res := signinRequest(m, nil)
	if res != nil {
		return res, nil
	}

	tmp, err := h.signinHandler.PublicKeys(ctx, id)
	return signinResponse(log, tmp, err)
}

// processV1PoppiesIDTokensPost handles POST /v1/poppies/<poppy-id>/tokens
func (h *listenHandler) processV1PoppiesIDTokensPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataPoppiesIDTokensPost
	log, id, res := signinRequest(m, &req)
	if res != nil {
		return res, nil
	}

	tmp, err := h.signinHandler.Sign(ctx, id, req.Claims)
	return signinResponse(log, tmp, err)
}

// processV1PoppiesIDAuthorizationCodesPost handles POST /v1/poppies/<poppy-id>/authorization-codes
func (h *listenHandler) processV1PoppiesIDAuthorizationCodesPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataPoppiesIDAuthorizationCodesPost
	log, id, res := signinRequest(m, &req)
	if res != nil {
		return res, nil
	}

	tmp, err := h.signinHandler.AuthorizationCodeCreate(ctx, id, req.ClientID, req.PhoneNumber, req.Email, req.Scopes, req.RedirectURI, req.CodeChallenge)
	return signinResponse(log, tmp, err)
}

// processV1PoppiesIDAuthorizationCodesRedeemPost handles POST .../authorization-codes/redeem
func (h *listenHandler) processV1PoppiesIDAuthorizationCodesRedeemPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataPoppiesIDAuthorizationCodesRedeemPost
	log, id, res := signinRequest(m, &req)
	if res != nil {
		return res, nil
	}

	tmp, err := h.signinHandler.AuthorizationCodeRedeem(ctx, id, req.Code, req.ClientID, req.RedirectURI, req.CodeVerifier)
	return signinResponse(log, tmp, err)
}

// processV1PoppiesIDDeviceCodesPost handles POST /v1/poppies/<poppy-id>/device-codes
func (h *listenHandler) processV1PoppiesIDDeviceCodesPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataPoppiesIDDeviceCodesPost
	log, id, res := signinRequest(m, &req)
	if res != nil {
		return res, nil
	}

	tmp, err := h.signinHandler.DeviceCodeCreate(ctx, id, req.ClientID, req.Scopes)
	return signinResponse(log, tmp, err)
}

// processV1PoppiesIDDeviceCodesUserCodePost handles POST .../device-codes/lookup, approve and deny
func (h *listenHandler) processV1PoppiesIDDeviceCodesUserCodePost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataPoppiesIDDeviceCodesUserCodePost
	log, id, res := signinRequest(m, &req)
	if res != nil {
		return res, nil
	}

	switch {
	case strings.HasSuffix(m.URI, "/approve"):
		tmp, err := h.signinHandler.DeviceCodeApprove(ctx, id, req.UserCode, req.PhoneNumber, req.Email, req.Scopes)
		return signinResponse(log, tmp, err)
	case strings.HasSuffix(m.URI, "/deny"):
		tmp, err := h.signinHandler.DeviceCodeDeny(ctx, id, req.UserCode)
		return signinResponse(log, tmp, err)
	default:
		tmp, err := h.signinHandler.DeviceCodeLookup(ctx, id, req.UserCode)
		return signinResponse(log, tmp, err)
	}
}

// processV1PoppiesIDDeviceCodesPollPost handles POST .../device-codes/poll
func (h *listenHandler) processV1PoppiesIDDeviceCodesPollPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataPoppiesIDDeviceCodesPollPost
	log, id, res := signinRequest(m, &req)
	if res != nil {
		return res, nil
	}

	tmp, err := h.signinHandler.DeviceCodePoll(ctx, id, req.DeviceCode, req.ClientID)
	return signinResponse(log, tmp, err)
}

// processV1PoppiesIDRefreshTokensRotatePost handles POST .../refresh-tokens/rotate
func (h *listenHandler) processV1PoppiesIDRefreshTokensRotatePost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataPoppiesIDRefreshTokensPost
	log, id, res := signinRequest(m, &req)
	if res != nil {
		return res, nil
	}

	tmp, err := h.signinHandler.RefreshTokenRotate(ctx, id, req.RefreshToken, req.ClientID, req.Scopes)
	return signinResponse(log, tmp, err)
}

// processV1PoppiesIDRefreshTokensRevokePost handles POST .../refresh-tokens/revoke
func (h *listenHandler) processV1PoppiesIDRefreshTokensRevokePost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataPoppiesIDRefreshTokensPost
	log, id, res := signinRequest(m, &req)
	if res != nil {
		return res, nil
	}

	err := h.signinHandler.RefreshTokenRevoke(ctx, id, req.RefreshToken, req.ClientID)
	return signinResponse(log, struct{}{}, err)
}

// processV1PoppiesIDGrantsIDGet handles GET /v1/poppies/<poppy-id>/grants/<grant-id>
func (h *listenHandler) processV1PoppiesIDGrantsIDGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log, id, res := signinRequest(m, nil)
	if res != nil {
		return res, nil
	}

	uriItems := strings.Split(m.URI, "/")
	tmp, err := h.signinHandler.GrantGet(ctx, id, uuid.FromStringOrNil(uriItems[len(uriItems)-1]))
	return signinResponse(log, tmp, err)
}

// processV1PoppiesIDSigningKeysRotatePost handles POST /v1/poppies/<poppy-id>/signing-keys/rotate
func (h *listenHandler) processV1PoppiesIDSigningKeysRotatePost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataPoppiesIDSigningKeysRotatePost
	log, id, res := signinRequest(m, &req)
	if res != nil {
		return res, nil
	}
	if req.CustomerID == uuid.Nil {
		return simpleResponse(400), nil
	}

	tmp, err := h.poppyHandler.SigningKeyRotate(ctx, req.CustomerID, id, req.RevokePrevious)
	return signinResponse(log, tmp, err)
}

// processV1PoppiesIDGrantsRevokePost handles POST /v1/poppies/<poppy-id>/grants/revoke
func (h *listenHandler) processV1PoppiesIDGrantsRevokePost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataPoppiesIDGrantsRevokePost
	log, id, res := signinRequest(m, &req)
	if res != nil {
		return res, nil
	}
	if req.CustomerID == uuid.Nil {
		return simpleResponse(400), nil
	}

	tmp, err := h.poppyHandler.GrantsRevoke(ctx, req.CustomerID, id)
	return signinResponse(log, tmp, err)
}
