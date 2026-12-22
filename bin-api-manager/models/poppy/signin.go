package poppy

import (
	"net/http"
	"time"

	"github.com/gofrs/uuid"
)

// Grant types of the token endpoint.
const (
	GrantTypeAuthorizationCode = "authorization_code"
	GrantTypeDeviceCode        = "urn:ietf:params:oauth:grant-type:device_code"
)

// Client authentication and access tokens.
const (
	// ClientAssertionType is the only client_assertion_type of the token and revocation endpoints (RFC 7523).
	ClientAssertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

	// AssertionMaxBytes is the largest client assertion.
	AssertionMaxBytes = 8 << 10

	// AssertionMaxLifetime is the longest time from iat to exp of a client assertion.
	AssertionMaxLifetime = 5 * time.Minute

	// ClockSkew is the accepted difference of the clocks.
	ClockSkew = 30 * time.Second

	// AccessTokenType is the typ header of an access token (RFC 9068).
	AccessTokenType = "at+jwt"
	// AccessTokenAlg is the signature algorithm of an access token.
	AccessTokenAlg = "RS256"
	// AccessTokenLifetime is the longest lifetime of an access token.
	AccessTokenLifetime = time.Hour

	// TokenTypeBearer is the token_type of a token response.
	TokenTypeBearer = "Bearer"
)

// Error codes of the token and revocation endpoints (RFC 6749, 7009, 8628 and 8707).
const (
	OAuthInvalidRequest         = "invalid_request"
	OAuthInvalidClient          = "invalid_client"
	OAuthInvalidGrant           = "invalid_grant"
	OAuthInvalidScope           = "invalid_scope"
	OAuthInvalidTarget          = "invalid_target"
	OAuthUnauthorizedClient     = "unauthorized_client"
	OAuthUnsupportedGrantType   = "unsupported_grant_type"
	OAuthAuthorizationPending   = "authorization_pending"
	OAuthSlowDown               = "slow_down"
	OAuthAccessDenied           = "access_denied"
	OAuthExpiredToken           = "expired_token"
	OAuthTemporarilyUnavailable = "temporarily_unavailable"
)

// OAuthError is an error answer of the token or revocation endpoint.
type OAuthError struct {
	Status int
	Code   string
	// RetryAfter is how long to wait after a request over a limit.
	RetryAfter time.Duration
}

// Error implements the error interface.
func (e *OAuthError) Error() string {
	return e.Code
}

// NewOAuthError returns the error of the code. A temporary failure is a 503, every other code a 400.
func NewOAuthError(code string) *OAuthError {
	status := http.StatusBadRequest
	if code == OAuthTemporarilyUnavailable {
		status = http.StatusServiceUnavailable
	}

	return &OAuthError{Status: status, Code: code}
}

// NewOAuthRateLimited is the answer of a request over a limit: 429 with the time to wait.
func NewOAuthRateLimited(wait time.Duration) *OAuthError {
	return &OAuthError{Status: http.StatusTooManyRequests, Code: OAuthTemporarilyUnavailable, RetryAfter: wait}
}

// SignIn is what the token, revocation and key set routes need of a served configuration.
type SignIn struct {
	PoppyID uuid.UUID
	Issuer  string
	// Resources are the resource values a token can be asked for: https://<domain> of each domain.
	Resources        []string
	BlockedClientIDs []string
	// Active is true when sign-in is on or was on once. A configuration that is not active never
	// issued a token.
	Active bool
}

// TokenRequest is a request of the token endpoint, as read from the form.
type TokenRequest struct {
	GrantType           string
	ClientID            string
	ClientAssertionType string
	ClientAssertion     string
	Code                string
	RedirectURI         string
	CodeVerifier        string
	DeviceCode          string
	RefreshToken        string
	Scope               string
	Resources           []string
}

// RevokeRequest is a request of the revocation endpoint.
type RevokeRequest struct {
	Token               string
	ClientID            string
	ClientAssertionType string
	ClientAssertion     string
}

// TokenResponse is the answer of the token endpoint (specification 4.7).
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// JWK is a public RSA key of the key set of an issuer.
type JWK struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	KID string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// JWKS is the key set of an issuer.
type JWKS struct {
	Keys []JWK `json:"keys"`
}

// AccessTokenClaims are the claims of a verified access token.
type AccessTokenClaims struct {
	Issuer    string
	GrantID   uuid.UUID
	ClientID  string
	Scopes    []string
	IssuedAt  time.Time
	ExpiresAt time.Time
}
