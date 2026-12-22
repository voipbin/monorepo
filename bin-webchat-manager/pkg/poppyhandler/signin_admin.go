package poppyhandler

import (
	"context"
	"errors"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-webchat-manager/models/signin"
	"monorepo/bin-webchat-manager/pkg/keyhandler"
)

// SigningKeyRotate stores a new signing key of the issuer.
func (h *poppyHandler) SigningKeyRotate(ctx context.Context, customerID uuid.UUID, id uuid.UUID, revokePrevious bool) (*signin.KeyRotation, error) {
	if _, err := h.getOwnedFresh(ctx, customerID, id); err != nil {
		return nil, err
	}

	kid, err := h.keys.Rotate(ctx, id, revokePrevious)
	switch {
	case errors.Is(err, keyhandler.ErrNotUsable):
		return nil, failedPrecondition(reasonSignInNotConfigured, "Sign-in is not configured on this installation.")
	case errors.Is(err, keyhandler.ErrNoKey):
		return nil, failedPrecondition(reasonSigningKeyNotFound, "The configuration has no signing key. Turn sign-in on first.")
	case errors.Is(err, keyhandler.ErrKeyLimit):
		return nil, failedPrecondition(reasonSigningKeyLimit, "The configuration holds the maximum number of signing keys.")
	case err != nil:
		return nil, fmt.Errorf("could not rotate the signing key. err: %w", err)
	}
	logrus.WithField("func", "SigningKeyRotate").Infof("Rotated the signing key. poppy_id: %s, kid: %s, revoke_previous: %t", id, kid, revokePrevious)

	return &signin.KeyRotation{KID: kid}, nil
}

// GrantsRevoke ends every sign-in of the poppy.
func (h *poppyHandler) GrantsRevoke(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*signin.GrantsRevocation, error) {
	if _, err := h.getOwnedFresh(ctx, customerID, id); err != nil {
		return nil, err
	}

	// the revocation is finished also when the caller stops waiting
	n, err := h.db.SigninGrantRevokeByPoppy(context.WithoutCancel(ctx), id)
	if err != nil {
		return nil, fmt.Errorf("could not revoke the grants. revoked: %d, err: %w", n, err)
	}
	logrus.WithField("func", "GrantsRevoke").Infof("Revoked the grants. poppy_id: %s, count: %d", id, n)

	return &signin.GrantsRevocation{Revoked: n}, nil
}
