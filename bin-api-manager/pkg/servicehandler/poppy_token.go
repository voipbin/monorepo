package servicehandler

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"slices"
	"strings"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppysession"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cerrors "monorepo/bin-common-handler/models/errors"
	wcsignin "monorepo/bin-webchat-manager/models/signin"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// reasons of the typed errors of the sign-in storage (bin-webchat-manager)
var poppySignInReasons = map[string]string{
	"POPPY_INVALID_REQUEST":       poppy.OAuthInvalidRequest,
	"POPPY_INVALID_SCOPE":         poppy.OAuthInvalidScope,
	"POPPY_INVALID_GRANT":         poppy.OAuthInvalidGrant,
	"POPPY_AUTHORIZATION_PENDING": poppy.OAuthAuthorizationPending,
	"POPPY_SLOW_DOWN":             poppy.OAuthSlowDown,
	"POPPY_ACCESS_DENIED":         poppy.OAuthAccessDenied,
	"POPPY_EXPIRED_TOKEN":         poppy.OAuthExpiredToken,
	"POPPY_SIGN_IN_DISABLED":      poppy.OAuthUnauthorizedClient,
	"POPPY_UNAUTHORIZED_CLIENT":   poppy.OAuthInvalidClient,
}

const poppyReasonNotFound = "POPPY_NOT_FOUND"

// poppyStorageError turns an error of the sign-in storage into the answer of the endpoint. Only a
// typed refusal of the storage says something about the request: everything else (a time-out, a
// transport failure, no usable signing key) is temporary, so that an agent keeps its token.
func poppyStorageError(log *logrus.Entry, err error) error {
	var ve *cerrors.VoipbinError
	if stderrors.As(err, &ve) {
		if ve.Reason == poppyReasonNotFound {
			return serviceerrors.ErrNotFound
		}
		if code, ok := poppySignInReasons[ve.Reason]; ok {
			return poppy.NewOAuthError(code)
		}
		log.Errorf("The sign-in storage can not answer. reason: %s", ve.Reason)
	} else {
		log.Errorf("Could not reach the sign-in storage. err: %v", err)
	}

	return poppy.NewOAuthError(poppy.OAuthTemporarilyUnavailable)
}

// PoppyPublicSignIn returns what the token, revocation and key set routes need of the poppy. A poppy
// that is not served is serviceerrors.ErrNotFound, like every public route.
func (h *serviceHandler) PoppyPublicSignIn(ctx context.Context, poppyID string) (*poppy.SignIn, error) {
	state, err := h.poppyPublicState(ctx, poppyID)
	if err != nil {
		return nil, err
	}

	res := &poppy.SignIn{
		PoppyID:          state.Poppy.ID,
		Issuer:           state.Issuer,
		BlockedClientIDs: state.Poppy.BlockedClientIDs,
		Active:           state.Poppy.SignInEnabled,
	}
	for _, domain := range state.Poppy.Domains {
		res.Resources = append(res.Resources, "https://"+domain)
	}
	if res.Active {
		return res, nil
	}

	// a configuration with sign-in off had it on if it has a signing key
	keys, err := h.reqHandler.WebchatV1PoppyKeyList(ctx, state.Poppy.ID)
	if err != nil {
		log := logrus.WithFields(logrus.Fields{"func": "PoppyPublicSignIn", "poppy_id": poppyID})
		if errStorage := poppyStorageError(log, err); stderrors.Is(errStorage, serviceerrors.ErrNotFound) {
			return nil, errStorage
		}
		return nil, poppy.NewOAuthError(poppy.OAuthTemporarilyUnavailable)
	}
	res.Active = len(keys) > 0

	return res, nil
}

// PoppyPublicJWKS returns the public signing keys of the issuer of the poppy.
func (h *serviceHandler) PoppyPublicJWKS(ctx context.Context, poppyID string) (*poppy.JWKS, error) {
	state, err := h.poppyPublicState(ctx, poppyID)
	if err != nil {
		return nil, err
	}

	keys, err := h.reqHandler.WebchatV1PoppyKeyList(ctx, state.Poppy.ID)
	if err != nil {
		log := logrus.WithFields(logrus.Fields{"func": "PoppyPublicJWKS", "poppy_id": poppyID})
		return nil, poppyStorageError(log, err)
	}

	return &poppy.JWKS{Keys: poppyPublicKeys(keys)}, nil
}

// poppyPublicKeys copies the public members of the stored keys, and nothing else.
func poppyPublicKeys(keys []*wcsignin.PublicKey) []poppy.JWK {
	res := []poppy.JWK{}
	for _, k := range keys {
		if k == nil {
			continue
		}
		var jwk poppy.JWK
		if err := json.Unmarshal(k.JWK, &jwk); err != nil || jwk.Kty != "RSA" || jwk.N == "" || jwk.E == "" || k.KID == "" {
			logrus.WithFields(logrus.Fields{"func": "poppyPublicKeys", "kid": k.KID}).Errorf("A stored public key is not valid.")
			continue
		}
		res = append(res, poppy.JWK{Kty: jwk.Kty, Use: "sig", Alg: poppy.AccessTokenAlg, KID: k.KID, N: jwk.N, E: jwk.E})
	}

	return res
}

// poppyClient authenticates the personal agent of a request by its client assertion.
func (h *serviceHandler) poppyClient(ctx context.Context, signIn *poppy.SignIn, assertionType, assertion, clientID string, blocked []string) (string, error) {
	if assertionType != poppy.ClientAssertionType || assertion == "" {
		return "", poppy.NewOAuthError(poppy.OAuthInvalidClient)
	}

	res, err := h.poppySession.VerifyAssertion(ctx, &poppysession.AssertionInput{
		Assertion: assertion,
		Issuer:    signIn.Issuer,
		ClientID:  clientID,
		Blocked:   blocked,
	})
	if err != nil {
		var oe *poppy.OAuthError
		if stderrors.As(err, &oe) {
			return "", oe
		}
		logrus.WithFields(logrus.Fields{"func": "poppyClient", "poppy_id": signIn.PoppyID}).Warnf("Could not authenticate the client now. err: %v", err)
		return "", poppy.NewOAuthError(poppy.OAuthTemporarilyUnavailable)
	}

	return res, nil
}

// poppyCheckGrant checks the grant type, its parameters and the resources, before anything is used.
func poppyCheckGrant(signIn *poppy.SignIn, req *poppy.TokenRequest) error {
	var required []string
	switch req.GrantType {
	case poppy.GrantTypeAuthorizationCode:
		required = []string{req.Code, req.RedirectURI, req.CodeVerifier}
	case poppy.GrantTypeDeviceCode:
		required = []string{req.DeviceCode}
	case poppy.GrantTypeRefreshToken:
		required = []string{req.RefreshToken}
	case "":
		return poppy.NewOAuthError(poppy.OAuthInvalidRequest)
	default:
		return poppy.NewOAuthError(poppy.OAuthUnsupportedGrantType)
	}
	if slices.Contains(required, "") {
		return poppy.NewOAuthError(poppy.OAuthInvalidRequest)
	}
	for _, resource := range req.Resources {
		if !slices.Contains(signIn.Resources, resource) {
			return poppy.NewOAuthError(poppy.OAuthInvalidTarget)
		}
	}

	return nil
}

// PoppyPublicToken answers a token request of an active configuration.
func (h *serviceHandler) PoppyPublicToken(ctx context.Context, signIn *poppy.SignIn, req *poppy.TokenRequest) (*poppy.TokenResponse, error) {
	if err := poppyCheckGrant(signIn, req); err != nil {
		return nil, err
	}
	clientID, err := h.poppyClient(ctx, signIn, req.ClientAssertionType, req.ClientAssertion, req.ClientID, signIn.BlockedClientIDs)
	if err != nil {
		return nil, err
	}
	log := logrus.WithFields(logrus.Fields{
		"func":       "PoppyPublicToken",
		"poppy_id":   signIn.PoppyID,
		"grant_type": req.GrantType,
	})

	// the result carries the phone number of the user and the refresh token: it is never logged
	var tg *wcsignin.TokenGrant
	switch req.GrantType {
	case poppy.GrantTypeAuthorizationCode:
		tg, err = h.reqHandler.WebchatV1PoppyAuthorizationCodeRedeem(ctx, signIn.PoppyID, req.Code, clientID, req.RedirectURI, req.CodeVerifier)
	case poppy.GrantTypeDeviceCode:
		tg, err = h.reqHandler.WebchatV1PoppyDeviceCodePoll(ctx, signIn.PoppyID, req.DeviceCode, clientID)
	default:
		tg, err = h.reqHandler.WebchatV1PoppyRefreshTokenRotate(ctx, signIn.PoppyID, req.RefreshToken, clientID, strings.Fields(req.Scope))
	}
	if err != nil {
		return nil, poppyStorageError(log, err)
	}
	if tg == nil || tg.Grant == nil || tg.RefreshToken == "" || len(tg.Grant.Scopes) == 0 || tg.Grant.TMExpire == nil {
		log.Errorf("The answer of the sign-in storage is incomplete.")
		return nil, poppy.NewOAuthError(poppy.OAuthTemporarilyUnavailable)
	}

	now := h.utilHandler.TimeNow()
	expire := now.Add(poppy.AccessTokenLifetime)
	if tg.Grant.TMExpire.Before(expire) {
		expire = *tg.Grant.TMExpire
	}
	expiresIn := expire.Unix() - now.Unix()
	if expiresIn < 1 {
		return nil, poppy.NewOAuthError(poppy.OAuthInvalidGrant)
	}
	jti, err := uuid.NewV4()
	if err != nil {
		return nil, fmt.Errorf("could not generate a jti: %w", err)
	}
	scope := strings.Join(tg.Grant.Scopes, " ")

	token, err := h.poppySign(ctx, signIn.PoppyID, map[string]any{
		"aud":       signIn.Issuer,
		"sub":       tg.Grant.ID.String(),
		"client_id": clientID,
		"scope":     scope,
		"iat":       now.Unix(),
		"exp":       expire.Unix(),
		"jti":       jti.String(),
	})
	if err != nil {
		return nil, poppyStorageError(log.WithField("grant_id", tg.Grant.ID), err)
	}
	log.WithField("grant_id", tg.Grant.ID).Infof("Issued tokens.")

	return &poppy.TokenResponse{
		AccessToken:  token,
		TokenType:    poppy.TokenTypeBearer,
		ExpiresIn:    int(expiresIn),
		RefreshToken: tg.RefreshToken,
		Scope:        scope,
	}, nil
}

// poppySign signs the claims, a second time when the first request failed without an answer of the storage.
func (h *serviceHandler) poppySign(ctx context.Context, poppyID uuid.UUID, claims map[string]any) (string, error) {
	res, err := h.reqHandler.WebchatV1PoppyTokenSign(ctx, poppyID, claims)
	if err != nil {
		var ve *cerrors.VoipbinError
		if stderrors.As(err, &ve) && ve.Status != cerrors.StatusInternal && ve.Status != cerrors.StatusUnavailable {
			return "", err
		}
		res, err = h.reqHandler.WebchatV1PoppyTokenSign(ctx, poppyID, claims)
	}
	if err != nil {
		return "", err
	}
	if res == nil || res.Token == "" {
		return "", fmt.Errorf("the storage answered no token")
	}

	return res.Token, nil
}

// PoppyPublicRevoke revokes the grant of a refresh token of an active configuration. A blocked
// client can revoke too. A token that is not known is a success (RFC 7009).
func (h *serviceHandler) PoppyPublicRevoke(ctx context.Context, signIn *poppy.SignIn, req *poppy.RevokeRequest) error {
	if req.Token == "" {
		return poppy.NewOAuthError(poppy.OAuthInvalidRequest)
	}
	clientID, err := h.poppyClient(ctx, signIn, req.ClientAssertionType, req.ClientAssertion, req.ClientID, nil)
	if err != nil {
		return err
	}
	if err := h.reqHandler.WebchatV1PoppyRefreshTokenRevoke(ctx, signIn.PoppyID, req.Token, clientID); err != nil {
		return poppyStorageError(logrus.WithFields(logrus.Fields{"func": "PoppyPublicRevoke", "poppy_id": signIn.PoppyID}), err)
	}

	return nil
}
