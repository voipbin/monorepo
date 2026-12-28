package signinhandler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"monorepo/bin-poppy-manager/models/poppy"
	"monorepo/bin-poppy-manager/models/signin"
	"monorepo/bin-poppy-manager/pkg/dbhandler"
)

// PublicKeys returns the public signing keys of the configuration.
func (h *signinHandler) PublicKeys(ctx context.Context, poppyID uuid.UUID) ([]*signin.PublicKey, error) {
	p, err := h.config(ctx, poppyID)
	if err != nil {
		return nil, err
	}

	return h.keys.PublicKeys(ctx, p.ID)
}

// Sign signs the access token claims.
func (h *signinHandler) Sign(ctx context.Context, poppyID uuid.UUID, claims map[string]any) (*signin.SignedToken, error) {
	p, err := h.config(ctx, poppyID)
	if err != nil {
		return nil, err
	}

	exp, ok := claims["exp"].(float64)
	now := h.utilHandler.TimeNow().Unix()
	if !ok || int64(exp) <= now || int64(exp) > now+int64(signin.TokenMaxTTL/time.Second) {
		return nil, errInvalidRequest("The claims need an expiry within 24 hours.")
	}

	signer, err := h.signer(ctx, p)
	if err != nil {
		return nil, err
	}

	res := make(map[string]any, len(claims)+1)
	for k, v := range claims {
		res[k] = v
	}
	res["iss"] = poppy.Issuer(h.issuerBase, p.ID)

	token, err := signer.Sign(res)
	if err != nil {
		return nil, fmt.Errorf("could not sign the token. err: %w", err)
	}

	return &signin.SignedToken{Token: token, KID: signer.KID}, nil
}

// errItemUsed is the result of an exchange with KeepGrantOnReuse that stored nothing: the item was
// used already, or the grant did not take the write. The caller reads both again.
var errItemUsed = errors.New("nothing was exchanged")

// exchange stores the new refresh token secret for a single use item and builds the result.
// e.GrantID and the item of e are set by the caller.
func (h *signinHandler) exchange(ctx context.Context, e *dbhandler.SigninExchange, g *signin.Grant, scopes []string, secret string) (*signin.TokenGrant, error) {
	now := h.utilHandler.TimeNow()
	grantExpire := g.TMExpire
	if e.GrantExpire != nil {
		grantExpire = e.GrantExpire
	}
	expire := now.Add(signin.RefreshTokenTTL)
	if grantExpire != nil && grantExpire.Before(expire) {
		expire = *grantExpire
	}
	e.Token = &signin.RefreshToken{
		TokenHash: hash(secret),
		GrantID:   g.ID,
		TMExpire:  &expire,
	}

	res, err := h.db.SigninExchange(ctx, e)
	if err != nil {
		return nil, fmt.Errorf("could not exchange. err: %w", err)
	}
	switch res {
	case dbhandler.SigninExchangeDone:
	case dbhandler.SigninExchangeReused:
		if e.KeepGrantOnReuse {
			return nil, errItemUsed
		}
		item := reuseDeviceCode
		if len(e.AuthorizationCodeHash) > 0 {
			item = reuseAuthorizationCode
		}
		promTokenReuseTotal.WithLabelValues(item).Inc()
		logrus.WithFields(logrus.Fields{"func": "exchange", "grant_id": g.ID}).Info("A single use item was used again. Revoked the grant.")
		return nil, errInvalidGrant()
	default:
		// A rotation reads the token again in this case too: two exchanges of one grant within one
		// microsecond leave the grant row unchanged, which reads as an unavailable grant.
		if e.KeepGrantOnReuse {
			return nil, errItemUsed
		}
		return nil, errInvalidGrant()
	}

	g.TMExpire = grantExpire
	g.Scopes = scopes

	return &signin.TokenGrant{
		Grant:                 g,
		RefreshToken:          secret,
		RefreshTokenExpiresIn: int(expire.Sub(*now).Round(time.Second) / time.Second),
	}, nil
}

// revokeReused revokes the grant of an item that was used before and returns the refusal.
func (h *signinHandler) revokeReused(ctx context.Context, grantID uuid.UUID, item string) error {
	promTokenReuseTotal.WithLabelValues(item).Inc()
	logrus.WithFields(logrus.Fields{"func": "revokeReused", "grant_id": grantID}).Info("A single use item was used again. Revoking the grant.")
	if err := h.db.SigninGrantRevoke(ctx, grantID); err != nil {
		return fmt.Errorf("could not revoke the grant. err: %w", err)
	}

	return errInvalidGrant()
}

// grant returns the grant of the configuration and client, or the invalid grant refusal.
func (h *signinHandler) grant(ctx context.Context, grantID uuid.UUID, poppyID uuid.UUID, clientID string) (*signin.Grant, error) {
	g, err := h.db.SigninGrantGet(ctx, grantID)
	if errors.Is(err, dbhandler.ErrNotFound) {
		return nil, errInvalidGrant()
	} else if err != nil {
		return nil, fmt.Errorf("could not get the grant. err: %w", err)
	}
	if g.PoppyID != poppyID || g.ClientID != clientID {
		return nil, errInvalidGrant()
	}

	return g, nil
}

// isLive tells whether the grant is neither revoked nor expired.
func (h *signinHandler) isLive(g *signin.Grant) bool {
	return g.TMRevoke == nil && !h.isPast(g.TMExpire)
}

func (h *signinHandler) isPast(t *time.Time) bool {
	return t == nil || !t.After(*h.utilHandler.TimeNow())
}

// AuthorizationCodeCreate creates a grant and its authorization code.
func (h *signinHandler) AuthorizationCodeCreate(ctx context.Context, poppyID uuid.UUID, clientID string, phoneNumber string, email string, scopes []string, redirectURI string, codeChallenge string) (*signin.IssuedCode, error) {
	if !isClientID(clientID) || !isRedirectURI(redirectURI) || !regCodeChallenge.MatchString(codeChallenge) || !isAccount(phoneNumber, email) {
		return nil, errInvalidRequest("The client id, redirect uri, code challenge or account is invalid.")
	}

	p, err := h.config(ctx, poppyID)
	if err != nil {
		return nil, err
	}
	if err := checkNewSignIn(p, clientID); err != nil {
		return nil, err
	}
	if err := checkAccountMethod(p, phoneNumber, email); err != nil {
		return nil, err
	}
	granted, ok := subset(scopes, p.ScopeNames())
	if !ok {
		return nil, errInvalidScope()
	}

	code, err := newSecret()
	if err != nil {
		return nil, fmt.Errorf("could not generate a code. err: %w", err)
	}
	expire := h.utilHandler.TimeNow().Add(signin.AuthorizationCodeTTL)
	g := &signin.Grant{
		Identity: commonidentity.Identity{
			ID:         h.utilHandler.UUIDCreate(),
			CustomerID: p.CustomerID,
		},
		PoppyID:     p.ID,
		ClientID:    clientID,
		PhoneNumber: phoneNumber,
		Email:       email,
		Scopes:      granted,
		TMExpire:    &expire,
	}
	if err := h.db.SigninAuthorizationCodeCreate(ctx, g, &signin.AuthorizationCode{
		CodeHash:      hash(code),
		GrantID:       g.ID,
		RedirectURI:   redirectURI,
		CodeChallenge: codeChallenge,
		TMExpire:      &expire,
	}); err != nil {
		return nil, fmt.Errorf("could not store the authorization code. err: %w", err)
	}

	return &signin.IssuedCode{Code: code, ExpiresIn: int(signin.AuthorizationCodeTTL / time.Second), GrantID: g.ID}, nil
}

// AuthorizationCodeRedeem exchanges an authorization code for a refresh token.
func (h *signinHandler) AuthorizationCodeRedeem(ctx context.Context, poppyID uuid.UUID, code string, clientID string, redirectURI string, codeVerifier string) (*signin.TokenGrant, error) {
	c, err := h.db.SigninAuthorizationCodeGet(ctx, hash(code))
	if errors.Is(err, dbhandler.ErrNotFound) {
		return nil, errInvalidGrant()
	} else if err != nil {
		return nil, fmt.Errorf("could not get the code. err: %w", err)
	}
	g, err := h.grant(ctx, c.GrantID, poppyID, clientID)
	if err != nil {
		return nil, err
	}
	// a request that does not prove it is the client of the code changes nothing
	if c.RedirectURI != redirectURI || !verifyPKCE(codeVerifier, c.CodeChallenge) {
		return nil, errInvalidGrant()
	}
	if c.TMUsed != nil {
		return nil, h.revokeReused(ctx, g.ID, reuseAuthorizationCode)
	}
	if h.isPast(c.TMExpire) || !h.isLive(g) {
		return nil, errInvalidGrant()
	}

	p, err := h.config(ctx, poppyID)
	if err != nil {
		return nil, err
	}
	if err := checkNewSignIn(p, clientID); err != nil {
		return nil, err
	}
	if err := checkAccountMethod(p, g.PhoneNumber, g.Email); err != nil {
		return nil, err
	}
	scopes := effectiveScopes(p, g.Scopes)
	if len(scopes) == 0 {
		return nil, errInvalidScope()
	}
	if _, err := h.signer(ctx, p); err != nil {
		return nil, err
	}

	secret, err := newSecret()
	if err != nil {
		return nil, fmt.Errorf("could not generate a refresh token. err: %w", err)
	}
	grantExpire := h.utilHandler.TimeNow().Add(signin.GrantTTL)

	return h.exchange(ctx, &dbhandler.SigninExchange{
		GrantID:               g.ID,
		AuthorizationCodeHash: c.CodeHash,
		GrantExpire:           &grantExpire,
	}, g, scopes, secret)
}

// RefreshTokenRotate replaces the refresh token. A second use of a rotated token revokes the grant,
// unless it is a repeat of the rotation (see repeatRotation).
func (h *signinHandler) RefreshTokenRotate(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string, scopes []string) (*signin.TokenGrant, error) {
	rt, g, err := h.refreshToken(ctx, poppyID, refreshToken, clientID)
	if err != nil {
		return nil, err
	}
	if rt.TMUsed != nil {
		return h.repeatRotation(ctx, poppyID, refreshToken, clientID, scopes, rt, g)
	}
	if h.isPast(rt.TMExpire) || !h.isLive(g) {
		return nil, errInvalidGrant()
	}
	effective, err := h.refreshChecks(ctx, poppyID, clientID, g, scopes)
	if err != nil {
		return nil, err
	}

	seed, err := newSeed()
	if err != nil {
		return nil, fmt.Errorf("could not generate a seed. err: %w", err)
	}
	res, err := h.exchange(ctx, &dbhandler.SigninExchange{
		GrantID:          g.ID,
		RefreshTokenHash: rt.TokenHash,
		SuccessorSeed:    seed,
		KeepGrantOnReuse: true,
	}, g, effective, successorToken(seed, refreshToken))
	if !errors.Is(err, errItemUsed) {
		return res, err
	}

	// another request rotated the token since it was read
	rt, g, err = h.refreshToken(ctx, poppyID, refreshToken, clientID)
	if err != nil {
		return nil, err
	}
	if rt.TMUsed == nil {
		return nil, errInvalidGrant()
	}

	return h.repeatRotation(ctx, poppyID, refreshToken, clientID, scopes, rt, g)
}

// refreshToken returns the stored refresh token and its grant of the configuration and client.
func (h *signinHandler) refreshToken(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string) (*signin.RefreshToken, *signin.Grant, error) {
	rt, err := h.db.SigninRefreshTokenGet(ctx, hash(refreshToken))
	if errors.Is(err, dbhandler.ErrNotFound) {
		return nil, nil, errInvalidGrant()
	} else if err != nil {
		return nil, nil, fmt.Errorf("could not get the refresh token. err: %w", err)
	}
	g, err := h.grant(ctx, rt.GrantID, poppyID, clientID)
	if err != nil {
		return nil, nil, err
	}

	return rt, g, nil
}

// refreshChecks tells whether a live grant may get tokens now, and returns the scopes of the access token.
func (h *signinHandler) refreshChecks(ctx context.Context, poppyID uuid.UUID, clientID string, g *signin.Grant, scopes []string) ([]string, error) {
	p, err := h.config(ctx, poppyID)
	if err != nil {
		return nil, err
	}
	if err := checkClient(p, clientID); err != nil {
		return nil, err
	}
	effective := effectiveScopes(p, g.Scopes)
	if len(effective) == 0 {
		return nil, errInvalidScope()
	}
	if len(scopes) > 0 {
		asked, ok := subset(scopes, effective)
		if !ok {
			return nil, errInvalidScope()
		}
		effective = asked
	}
	if _, err := h.signer(ctx, p); err != nil {
		return nil, err
	}

	return effective, nil
}

// repeatRotation answers a second use of a rotated refresh token. It is a repeat of the rotation,
// by a client that did not get the answer, when it comes within RefreshRepeatWindow and the
// successor of the token is stored and not used: then the same successor is returned and nothing is
// written. Any other second use revokes the grant.
func (h *signinHandler) repeatRotation(
	ctx context.Context,
	poppyID uuid.UUID,
	refreshToken string,
	clientID string,
	scopes []string,
	rt *signin.RefreshToken,
	g *signin.Grant,
) (*signin.TokenGrant, error) {
	now := h.utilHandler.TimeNow()
	if len(rt.SuccessorSeed) == 0 || now.Sub(*rt.TMUsed) > signin.RefreshRepeatWindow {
		return nil, h.revokeReused(ctx, g.ID, reuseRefreshToken)
	}

	successor := successorToken(rt.SuccessorSeed, refreshToken)
	next, err := h.db.SigninRefreshTokenGet(ctx, hash(successor))
	if errors.Is(err, dbhandler.ErrNotFound) {
		return nil, h.revokeReused(ctx, g.ID, reuseRefreshToken)
	} else if err != nil {
		return nil, fmt.Errorf("could not get the successor of the refresh token. err: %w", err)
	}
	if next.GrantID != g.ID || next.TMUsed != nil {
		return nil, h.revokeReused(ctx, g.ID, reuseRefreshToken)
	}
	// the expiry of the successor counts: the used token may have expired since its rotation
	if h.isPast(next.TMExpire) || !h.isLive(g) {
		return nil, errInvalidGrant()
	}
	effective, err := h.refreshChecks(ctx, poppyID, clientID, g, scopes)
	if err != nil {
		return nil, err
	}
	logrus.WithFields(logrus.Fields{"func": "repeatRotation", "grant_id": g.ID}).Info("A rotation was repeated.")

	g.Scopes = effective

	return &signin.TokenGrant{
		Grant:                 g,
		RefreshToken:          successor,
		RefreshTokenExpiresIn: int(next.TMExpire.Sub(*now).Round(time.Second) / time.Second),
	}, nil
}

// RefreshTokenRevoke revokes the grant of the refresh token. It works whatever the state of the
// configuration is. An unknown token is a success (RFC 7009).
func (h *signinHandler) RefreshTokenRevoke(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string) error {
	rt, err := h.db.SigninRefreshTokenGet(ctx, hash(refreshToken))
	if errors.Is(err, dbhandler.ErrNotFound) {
		return nil
	} else if err != nil {
		return fmt.Errorf("could not get the refresh token. err: %w", err)
	}
	g, err := h.db.SigninGrantGet(ctx, rt.GrantID)
	if errors.Is(err, dbhandler.ErrNotFound) {
		return nil
	} else if err != nil {
		return fmt.Errorf("could not get the grant. err: %w", err)
	}
	if g.PoppyID != poppyID || g.ClientID != clientID {
		return errInvalidGrant()
	}

	if err := h.db.SigninGrantRevoke(ctx, g.ID); err != nil {
		return fmt.Errorf("could not revoke the grant. err: %w", err)
	}

	return nil
}

// GrantGet returns a live grant of the configuration with its effective scopes.
func (h *signinHandler) GrantGet(ctx context.Context, poppyID uuid.UUID, grantID uuid.UUID) (*signin.Grant, error) {
	g, err := h.db.SigninGrantGet(ctx, grantID)
	if errors.Is(err, dbhandler.ErrNotFound) {
		return nil, errGrantNotFound()
	} else if err != nil {
		return nil, fmt.Errorf("could not get the grant. err: %w", err)
	}
	if g.PoppyID != poppyID || !h.isLive(g) {
		return nil, errGrantNotFound()
	}

	p, err := h.config(ctx, poppyID)
	if err != nil {
		return nil, err
	}
	if err := checkClient(p, g.ClientID); err != nil {
		return nil, err
	}
	g.Scopes = effectiveScopes(p, g.Scopes)
	if len(g.Scopes) == 0 {
		return nil, errInvalidScope()
	}

	return g, nil
}

// CleanupRun removes ended items.
func (h *signinHandler) CleanupRun(ctx context.Context) {
	now := *h.utilHandler.TimeNow()

	if err := h.db.SigninCleanup(ctx, now.Add(-signin.CleanupRetention)); err != nil {
		logrus.WithField("func", "CleanupRun").Errorf("Could not clean up the sign-in items. err: %v", err)
	}
	if err := h.db.PoppyKeyCleanup(ctx, now.Add(-signin.KeyRetention), now.Add(-signin.CleanupRetention)); err != nil {
		logrus.WithField("func", "CleanupRun").Errorf("Could not clean up the signing keys. err: %v", err)
	}
}
