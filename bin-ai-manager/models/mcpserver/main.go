package mcpserver

import (
	"time"

	"monorepo/bin-common-handler/models/identity"
)

// AuthType defines how the outbound MCP call authenticates against the
// customer's server.
type AuthType string

const (
	AuthTypeNone   AuthType = ""        // no Authorization header sent
	AuthTypeBearer AuthType = "bearer"  // Authorization: Bearer ***
	AuthTypeAPIKey AuthType = "api_key" // <APIKeyHeader>: <secret>
	// AuthTypeOAuth is entered only by completing the OAuth flow (see
	// docs/plans/2026-09-12-mcp-server-oauth-support-design.md §4), never by
	// a customer sending it on a server that is not already connected.
	// Re-sending it on a connected server is accepted rather than refused: the
	// row is still written and mcp_server_updated still published, so this is
	// not a silent no-op that can be optimised away. Moving away from it
	// erases the stored tokens.
	AuthTypeOAuth AuthType = "oauth"
)

var validAuthTypes = map[AuthType]bool{
	AuthTypeNone: true, AuthTypeBearer: true, AuthTypeAPIKey: true, AuthTypeOAuth: true,
}

// IsValid returns true if the AuthType is a known valid value.
func (t AuthType) IsValid() bool {
	return validAuthTypes[t]
}

// Status defines the customer-facing lifecycle state of a registered MCP
// server.
type Status string

const (
	StatusActive Status = "active"
	// StatusDisabled = customer explicitly deactivated; excluded from
	// ListTools/CallTool.
	StatusDisabled Status = "disabled"
)

var validStatuses = map[Status]bool{
	StatusActive: true, StatusDisabled: true,
}

// IsValid returns true if the Status is a known valid value.
func (s Status) IsValid() bool {
	return validStatuses[s]
}

// McpServer represents a customer-registered remote MCP (Model Context
// Protocol) server. See docs/plans/2026-09-11-mcp-tool-integration-design.md
// §5.
type McpServer struct {
	identity.Identity // ID, CustomerID

	Name   string `json:"name,omitempty" db:"name"`
	Detail string `json:"detail,omitempty" db:"detail"`

	URL    string `json:"url,omitempty" db:"url"` // Streamable-HTTP MCP endpoint, https only
	Status Status `json:"status,omitempty" db:"status"`

	AuthType     AuthType `json:"auth_type,omitempty" db:"auth_type"`
	APIKeyHeader string   `json:"api_key_header,omitempty" db:"api_key_header"` // only meaningful for AuthTypeAPIKey, e.g. "X-API-Key"

	// SecretCiphertext is the AES-256-GCM-encrypted bearer token / API key.
	// NEVER included in WebhookMessage or any GET response body -- see webhook.go.
	SecretCiphertext []byte `json:"-" db:"secret_ciphertext"`
	SecretNonce      []byte `json:"-" db:"secret_nonce"`
	// KeyVersion records which entry of MCP_SECRET_ENCRYPTION_KEYS encrypted
	// this row's secret, so rotating the configured key set never breaks
	// decryption of rows encrypted under a still-configured older version.
	// Also covers the OAuth token ciphertext fields below (same key set,
	// same rotation story -- see docs/plans/2026-09-12-mcp-server-oauth-support-design.md §4).
	KeyVersion int  `json:"-" db:"key_version"`
	HasSecret  bool `json:"has_secret" db:"-"` // derived, true whenever SecretCiphertext OR AccessTokenCiphertext is non-empty

	// OAuthVendor identifies which entry of the vendor catalog (design §6)
	// this row is bound to. Empty for non-oauth auth types: it is set by
	// completing the flow and cleared, along with the stored tokens, when the
	// row moves to a static auth type. Changing vendor while connected
	// requires reconnecting, not an update.
	OAuthVendor string `json:"oauth_vendor,omitempty" db:"oauth_vendor"`

	// AccessTokenCiphertext/-Nonce hold the encrypted OAuth access token,
	// same AES-256-GCM envelope and KeyVersion column as SecretCiphertext
	// above (the shared secretcrypto package through mcpserverhandler.EncryptSecret
	// and DecryptSecret, not a new key set).
	AccessTokenCiphertext []byte     `json:"-" db:"access_token_ciphertext"`
	AccessTokenNonce      []byte     `json:"-" db:"access_token_nonce"`
	AccessTokenExpiresAt  *time.Time `json:"-" db:"access_token_expires_at"` // nil = vendor did not report an expiry (treat as long-lived, e.g. GitHub)

	// RefreshTokenCiphertext/-Nonce are nil when the vendor did not issue a
	// refresh token (GitHub) -- a normal, not an error, state.
	RefreshTokenCiphertext []byte `json:"-" db:"refresh_token_ciphertext"`
	RefreshTokenNonce      []byte `json:"-" db:"refresh_token_nonce"`

	// RequireVerifiedVisitor allows a tool call of this server only in a conversation with a verified person.
	RequireVerifiedVisitor bool `json:"require_verified_visitor" db:"require_verified_visitor"`

	TMCreate *time.Time `json:"tm_create" db:"tm_create"`
	TMUpdate *time.Time `json:"tm_update" db:"tm_update"`
	TMDelete *time.Time `json:"tm_delete" db:"tm_delete"`
}
