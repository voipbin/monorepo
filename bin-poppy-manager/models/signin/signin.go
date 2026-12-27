// Package signin holds the stored items of the Poppy sign-in (signing keys, grants, codes and
// refresh tokens) and the results of its operations.
//
// Codes and tokens are stored as SHA-256 hashes only.
package signin

import (
	"encoding/json"
	"time"

	"github.com/gofrs/uuid"

	commonidentity "monorepo/bin-common-handler/models/identity"
)

// lifetimes and intervals
const (
	AuthorizationCodeTTL = 60 * time.Second
	DeviceCodeTTL        = 10 * time.Minute
	RefreshTokenTTL      = 30 * 24 * time.Hour
	GrantTTL             = 90 * 24 * time.Hour

	// PollInterval is the advertised interval of the device code poll. The service allows one
	// second less, so that a client which waits exactly the interval is never slowed down.
	PollInterval      = 5 * time.Second
	PollIntervalSlack = time.Second

	// RefreshRepeatWindow is how long after a rotation a second use of the rotated refresh token
	// is a repeat of the same request (a client that did not get the answer) and not a re-use.
	RefreshRepeatWindow = 60 * time.Second

	// TokenMaxTTL is the longest time ahead an access token may expire.
	TokenMaxTTL = 24 * time.Hour

	// KeyRetention is how long a superseded signing key stays published: the longest access token
	// lifetime plus one hour for verifiers that cache the key set.
	KeyRetention = TokenMaxTTL + time.Hour

	// MaxKeys is the number of signing keys a configuration can hold without dropping old ones.
	MaxKeys = 10

	// CleanupInterval is how often expired items are removed, CleanupRetention how long after
	// its end an item is kept.
	CleanupInterval  = 10 * time.Minute
	CleanupRetention = 24 * time.Hour
)

// Key is a signing key of one configuration. The private key is stored encrypted and is never part
// of a response, an event or a log.
type Key struct {
	ID                   uuid.UUID  `db:"id,uuid"`
	PoppyID              uuid.UUID  `db:"poppy_id,uuid"`
	KID                  string     `db:"kid"`
	PublicJWK            string     `db:"public_jwk"`
	PrivateKeyCiphertext []byte     `db:"private_key_ciphertext"`
	EncryptionKeyVersion int        `db:"encryption_key_version"`
	TMCreate             *time.Time `db:"tm_create"`
}

// PublicKey is one public signing key.
type PublicKey struct {
	KID string          `json:"kid"`
	Alg string          `json:"alg"`
	JWK json.RawMessage `json:"jwk"`
}

// KeyRotation is the result of a signing key rotation.
type KeyRotation struct {
	KID string `json:"kid"`
}

// GrantsRevocation is the result of revoking the grants of a configuration.
type GrantsRevocation struct {
	Revoked int64 `json:"revoked"`
}

// Grant is one approval of a user.
type Grant struct {
	commonidentity.Identity

	PoppyID     uuid.UUID  `json:"poppy_id" db:"poppy_id,uuid"`
	ClientID    string     `json:"client_id" db:"client_id"`
	PhoneNumber string     `json:"phone_number" db:"phone_number"` // empty for an email sign-in
	Email       string     `json:"email" db:"email"`               // empty for a phone sign-in
	Scopes      []string   `json:"scopes" db:"scopes,json"`
	TMCreate    *time.Time `json:"tm_create,omitempty" db:"tm_create"`
	TMUpdate    *time.Time `json:"tm_update,omitempty" db:"tm_update"`
	TMExpire    *time.Time `json:"tm_expire,omitempty" db:"tm_expire"`
	TMRevoke    *time.Time `json:"tm_revoke,omitempty" db:"tm_revoke"`
}

// AuthorizationCode is a stored authorization code.
type AuthorizationCode struct {
	CodeHash      []byte     `db:"code_hash"`
	GrantID       uuid.UUID  `db:"grant_id,uuid"`
	RedirectURI   string     `db:"redirect_uri"`
	CodeChallenge string     `db:"code_challenge"`
	TMCreate      *time.Time `db:"tm_create"`
	TMExpire      *time.Time `db:"tm_expire"`
	TMUsed        *time.Time `db:"tm_used"`
}

// DeviceCodeStatus is the state of a device code.
type DeviceCodeStatus string

// list of device code states
const (
	DeviceCodeStatusPending  DeviceCodeStatus = "pending"
	DeviceCodeStatusApproved DeviceCodeStatus = "approved"
	DeviceCodeStatusDenied   DeviceCodeStatus = "denied"
	DeviceCodeStatusConsumed DeviceCodeStatus = "consumed"
)

// DeviceCode is a stored device code.
type DeviceCode struct {
	DeviceCodeHash []byte           `db:"device_code_hash"`
	PoppyID        uuid.UUID        `db:"poppy_id,uuid"`
	UserCodeHash   []byte           `db:"user_code_hash"`
	ClientID       string           `db:"client_id"`
	Scopes         []string         `db:"scopes,json"`
	Status         DeviceCodeStatus `db:"status"`
	GrantID        *uuid.UUID       `db:"grant_id,uuid"`
	TMLastPoll     *time.Time       `db:"tm_last_poll"`
	TMCreate       *time.Time       `db:"tm_create"`
	TMExpire       *time.Time       `db:"tm_expire"`
}

// RefreshToken is a stored refresh token.
type RefreshToken struct {
	TokenHash []byte     `db:"token_hash"`
	GrantID   uuid.UUID  `db:"grant_id,uuid"`
	TMCreate  *time.Time `db:"tm_create"`
	TMExpire  *time.Time `db:"tm_expire"`
	TMUsed    *time.Time `db:"tm_used"`
	// SuccessorSeed is set when the token is rotated: the next token is derived from the seed and
	// this token, so it can be given again without being stored.
	SuccessorSeed []byte `db:"successor_seed"`
}

// IssuedCode is the result of an authorization code creation.
type IssuedCode struct {
	Code      string    `json:"code"`
	ExpiresIn int       `json:"expires_in"`
	GrantID   uuid.UUID `json:"grant_id"`
}

// DeviceAuthorization is the result of a device code creation.
type DeviceAuthorization struct {
	DeviceCode string `json:"device_code"`
	UserCode   string `json:"user_code"`
	ExpiresIn  int    `json:"expires_in"`
	Interval   int    `json:"interval"`
}

// DeviceRequest is what a user sees and decides about a device code.
type DeviceRequest struct {
	ClientID string           `json:"client_id"`
	Scopes   []string         `json:"scopes"`
	Status   DeviceCodeStatus `json:"status"`
	TMExpire *time.Time       `json:"tm_expire,omitempty"`
}

// TokenGrant is the result of a redemption, a poll or a rotation. The scopes of the grant are the
// effective ones of the access token to sign.
type TokenGrant struct {
	Grant                 *Grant `json:"grant"`
	RefreshToken          string `json:"refresh_token"`
	RefreshTokenExpiresIn int    `json:"refresh_token_expires_in"`
}

// SignedToken is a signed access token.
type SignedToken struct {
	Token string `json:"token"`
	KID   string `json:"kid"`
}
