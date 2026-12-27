package signinhandler

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/gofrs/uuid"

	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-poppy-manager/models/poppy"
	"monorepo/bin-poppy-manager/pkg/dbhandler"
	"monorepo/bin-poppy-manager/pkg/keyhandler"
)

// config returns the active configuration, read from the database.
func (h *signinHandler) config(ctx context.Context, poppyID uuid.UUID) (*poppy.Poppy, error) {
	p, err := h.db.PoppyGetFresh(ctx, poppyID)
	if errors.Is(err, dbhandler.ErrNotFound) {
		return nil, errNotFound()
	} else if err != nil {
		return nil, fmt.Errorf("could not get the poppy. err: %w", err)
	}
	if p.TMDelete != nil || p.Status != poppy.StatusActive {
		return nil, errNotFound()
	}

	return p, nil
}

// checkClient refuses a blocked client. It is the rule of refresh and grant lookup.
func checkClient(p *poppy.Poppy, clientID string) error {
	if slices.Contains(p.BlockedClientIDs, clientID) {
		return cerrors.PermissionDenied(domain, reasonUnauthorizedClient, "The client is not allowed.")
	}

	return nil
}

// checkNewSignIn is the rule of a new sign-in: the client is allowed and a sign-in method is on.
func checkNewSignIn(p *poppy.Poppy, clientID string) error {
	if err := checkClient(p, clientID); err != nil {
		return err
	}
	if !p.SignInOn() {
		return errPrecondition(reasonSignInDisabled, "Sign-in is off.")
	}

	return nil
}

// checkAccountMethod refuses an account whose method is off. An account that is not exactly one of a
// phone number and an email address has no method and is refused too.
func checkAccountMethod(p *poppy.Poppy, phoneNumber string, email string) error {
	method, ok := poppy.MethodOfAccount(phoneNumber, email)
	if !ok || !p.MethodEnabled(method) {
		return errPrecondition(reasonSignInDisabled, "Sign-in is off.")
	}

	return nil
}

// isAccount tells whether the values are one proven account: a phone number or an email address in its
// canonical form, and not both.
func isAccount(phoneNumber string, email string) bool {
	method, ok := poppy.MethodOfAccount(phoneNumber, email)
	switch {
	case !ok:
		return false
	case method == poppy.SignInMethodEmail:
		return poppy.IsSignInEmail(email)
	default:
		return poppy.IsPhoneNumber(phoneNumber)
	}
}

// signer returns the signer of the configuration. It is checked before anything is consumed, so a
// platform that can not sign never costs a user a code or a token.
func (h *signinHandler) signer(ctx context.Context, p *poppy.Poppy) (*keyhandler.Signer, error) {
	if h.issuerBase == "" {
		return nil, errNotConfigured()
	}

	res, err := h.keys.Signer(ctx, p.ID)
	if errors.Is(err, keyhandler.ErrNotUsable) {
		return nil, errNotConfigured()
	} else if err != nil {
		return nil, fmt.Errorf("could not get the signing key. err: %w", err)
	}

	return res, nil
}

// effectiveScopes returns the granted scopes the configuration still has.
func effectiveScopes(p *poppy.Poppy, granted []string) []string {
	configured := p.ScopeNames()
	res := []string{}
	for _, s := range granted {
		if slices.Contains(configured, s) {
			res = append(res, s)
		}
	}

	return res
}

// subset returns the asked scopes without duplicates. It is false when the list is empty or holds a
// scope that is not allowed.
func subset(asked []string, allowed []string) ([]string, bool) {
	res := []string{}
	for _, s := range asked {
		if !slices.Contains(allowed, s) {
			return nil, false
		}
		if !slices.Contains(res, s) {
			res = append(res, s)
		}
	}

	return res, len(res) > 0
}
