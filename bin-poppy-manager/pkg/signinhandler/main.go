// Package signinhandler holds the operations of the Poppy sign-in: signing keys, grants,
// authorization codes, device codes and refresh tokens.
//
// Codes, tokens and phone numbers are never written to a log.
package signinhandler

//go:generate mockgen -package signinhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-poppy-manager/models/poppy"
	"monorepo/bin-poppy-manager/models/signin"
	"monorepo/bin-poppy-manager/pkg/dbhandler"
	"monorepo/bin-poppy-manager/pkg/keyhandler"
)

// SigninHandler interface
type SigninHandler interface {
	// PublicKeys returns the public signing keys of the configuration.
	PublicKeys(ctx context.Context, poppyID uuid.UUID) ([]*signin.PublicKey, error)
	// Sign signs access token claims with the newest key; the issuer is set by this service.
	Sign(ctx context.Context, poppyID uuid.UUID, claims map[string]any) (*signin.SignedToken, error)

	AuthorizationCodeCreate(ctx context.Context, poppyID uuid.UUID, clientID string, phoneNumber string, email string, scopes []string, redirectURI string, codeChallenge string) (*signin.IssuedCode, error)
	AuthorizationCodeRedeem(ctx context.Context, poppyID uuid.UUID, code string, clientID string, redirectURI string, codeVerifier string) (*signin.TokenGrant, error)

	DeviceCodeCreate(ctx context.Context, poppyID uuid.UUID, clientID string, scopes []string) (*signin.DeviceAuthorization, error)
	DeviceCodeLookup(ctx context.Context, poppyID uuid.UUID, userCode string) (*signin.DeviceRequest, error)
	DeviceCodeApprove(ctx context.Context, poppyID uuid.UUID, userCode string, phoneNumber string, email string, scopes []string) (*signin.DeviceRequest, error)
	DeviceCodeDeny(ctx context.Context, poppyID uuid.UUID, userCode string) (*signin.DeviceRequest, error)
	DeviceCodePoll(ctx context.Context, poppyID uuid.UUID, deviceCode string, clientID string) (*signin.TokenGrant, error)

	// RefreshTokenRotate replaces the refresh token. A non empty scopes narrows the scopes of this
	// access token only.
	RefreshTokenRotate(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string, scopes []string) (*signin.TokenGrant, error)
	RefreshTokenRevoke(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string) error

	// GrantGet returns a grant that is not revoked or expired, with its effective scopes.
	GrantGet(ctx context.Context, poppyID uuid.UUID, grantID uuid.UUID) (*signin.Grant, error)

	// CleanupRun removes ended items. The periodic job calls it.
	CleanupRun(ctx context.Context)
}

type signinHandler struct {
	utilHandler utilhandler.UtilHandler
	db          dbhandler.DBHandler
	keys        keyhandler.KeyHandler
	issuerBase  string // empty when the configured public API address can not carry issuers
}

// NewSigninHandler returns a SigninHandler.
func NewSigninHandler(db dbhandler.DBHandler, keys keyhandler.KeyHandler, publicBaseURL string) SigninHandler {
	return &signinHandler{
		utilHandler: utilhandler.NewUtilHandler(),
		db:          db,
		keys:        keys,
		issuerBase:  poppy.ParseIssuerBase(publicBaseURL),
	}
}
