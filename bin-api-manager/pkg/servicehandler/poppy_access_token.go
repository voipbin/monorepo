package servicehandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppysession"
	cerrors "monorepo/bin-common-handler/models/errors"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"
	pmpoppy "monorepo/bin-poppy-manager/models/poppy"
	pmsignin "monorepo/bin-poppy-manager/models/signin"

	"github.com/sirupsen/logrus"
)

// reasons of the sign-in storage that say the grant of a token no longer allows it
var poppyGrantRefusedReasons = []string{
	"POPPY_GRANT_NOT_FOUND",
	"POPPY_UNAUTHORIZED_CLIENT",
	"POPPY_INVALID_SCOPE",
	poppyReasonNotFound,
}

// poppyInvalidToken returns the answer of an access token that does not sign the request in.
func poppyInvalidToken(issuer string) error {
	res := poppy.NewErrorf(poppy.CodeInvalidToken, "the access token is not valid")
	res.Challenge = poppy.Challenge(issuer, poppy.CodeInvalidToken, "")
	return res
}

// poppyVerifySignIn verifies the access token of a request (specification 5.3) and returns the sign-in of
// the request. The grant is read from the storage on every request, so a revoked grant is refused at once.
// A check that fails is never taken as a signed out request: a storage that can not answer is
// poppy.ErrBusy.
func (h *serviceHandler) poppyVerifySignIn(
	ctx context.Context,
	config *pmpoppy.Poppy,
	issuer string,
	token string,
	sessionClientID string,
) (*cvpoppy.SignIn, *poppy.AccessTokenClaims, error) {
	log := logrus.WithFields(logrus.Fields{"func": "poppyVerifySignIn", "poppy_id": config.ID})

	if !config.SignInOn() {
		return nil, nil, poppyInvalidToken(issuer)
	}

	keys, err := h.reqHandler.PoppyV1PoppyKeyList(ctx, config.ID)
	if err != nil {
		log.Errorf("Could not get the signing keys. err: %v", err)
		return nil, nil, fmt.Errorf("could not get the signing keys: %w", poppy.ErrBusy)
	}

	claims, err := poppysession.VerifyAccessToken(token, poppyPublicKeys(keys), issuer, time.Now())
	if err != nil {
		log.Debugf("The access token is not valid. err: %v", err)
		return nil, nil, poppyInvalidToken(issuer)
	}
	if claims.ClientID != sessionClientID {
		return nil, nil, poppy.NewErrorf(poppy.CodeInvalidSession, "the access token is of another client than the Session")
	}

	grant, err := h.poppyGrant(ctx, config, claims)
	if err != nil {
		var ve *cerrors.VoipbinError
		if stderrors.As(err, &ve) && slices.Contains(poppyGrantRefusedReasons, ve.Reason) {
			return nil, nil, poppyInvalidToken(issuer)
		}
		log.Errorf("Could not get the grant. err: %v", err)
		return nil, nil, fmt.Errorf("could not get the grant: %w", poppy.ErrBusy)
	}

	// the token may hold fewer scopes than the grant (a refresh with a narrower scope), and the grant
	// holds only the scopes the configuration still offers.
	scopes := []string{}
	for _, s := range claims.Scopes {
		if slices.Contains(grant.Scopes, s) && !slices.Contains(scopes, s) {
			scopes = append(scopes, s)
		}
	}
	// the grant holds exactly one account, and its method must still be on
	method, ok := pmpoppy.MethodOfAccount(grant.PhoneNumber, grant.Email)
	if grant.ClientID != claims.ClientID || !ok || !config.MethodEnabled(method) || len(scopes) == 0 {
		return nil, nil, poppyInvalidToken(issuer)
	}
	slices.Sort(scopes)

	return &cvpoppy.SignIn{PhoneNumber: grant.PhoneNumber, Email: grant.Email, Scopes: scopes}, claims, nil
}

func (h *serviceHandler) poppyGrant(ctx context.Context, config *pmpoppy.Poppy, claims *poppy.AccessTokenClaims) (*pmsignin.Grant, error) {
	return h.reqHandler.PoppyV1PoppyGrantGet(ctx, config.ID, claims.GrantID)
}

// poppyStillSignedIn tells whether the sign-in of an open event stream still holds: its method is on and the
// grant still allows every scope of the request. A read that fails ends the sign-in.
func (h *serviceHandler) poppyStillSignedIn(ctx context.Context, a *poppy.Access) bool {
	state, err := h.poppyPublicState(ctx, a.PoppyID.String())
	if err != nil || a.SignIn == nil {
		return false
	}
	if method, ok := pmpoppy.MethodOfAccount(a.SignIn.PhoneNumber, a.SignIn.Email); !ok || !state.Poppy.MethodEnabled(method) {
		return false
	}

	grant, err := h.reqHandler.PoppyV1PoppyGrantGet(ctx, a.PoppyID, a.GrantID)
	if err != nil || grant.ClientID != a.ClientID {
		return false
	}

	return !slices.ContainsFunc(a.SignIn.Scopes, func(s string) bool { return !slices.Contains(grant.Scopes, s) })
}

// poppyConversationError turns the refusal of a signed out request on a conversation that uses an account
// into the sign-in challenge (specification 7). Any other error is returned as it is.
func poppyConversationError(a *poppy.Access, err error) error {
	var ve *cerrors.VoipbinError
	if !stderrors.As(err, &ve) || ve.Reason != cvpoppy.ReasonSignInRequired {
		return err
	}

	scopes := []string{}
	if len(ve.Details) > 0 {
		bound, _ := ve.Details[0]["scope"].(string)
		for _, s := range strings.Fields(bound) {
			if slices.Contains(a.ScopeNames, s) {
				scopes = append(scopes, s)
			}
		}
	}

	// the challenge of a request without a token has no error code.
	return &poppy.Error{
		Status:    401,
		Challenge: poppy.Challenge(a.Issuer, "", strings.Join(scopes, " ")),
	}
}
