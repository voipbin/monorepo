// Package poppy holds the public wire types of the Poppy issuer routes of the API gateway.
package poppy

// GrantTypeRefreshToken is the only grant type the token endpoint lists.
const GrantTypeRefreshToken = "refresh_token"

// Endpoint suffixes of an issuer.
const (
	TokenEndpointSuffix      = "/token"
	RevocationEndpointSuffix = "/revoke"
)

// AuthorizationServerMetadata is the RFC 8414 metadata document of one issuer.
// The field order is the order of the JSON members.
type AuthorizationServerMetadata struct {
	Issuer                 string   `json:"issuer"`
	TokenEndpoint          string   `json:"token_endpoint"`
	RevocationEndpoint     string   `json:"revocation_endpoint"`
	GrantTypesSupported    []string `json:"grant_types_supported"`
	ResponseTypesSupported []string `json:"response_types_supported"`
	ProtectedResources     []string `json:"protected_resources"`

	// The members below are present only when the configuration offers sign-in.
	AuthorizationEndpoint                      string   `json:"authorization_endpoint,omitempty"`
	DeviceAuthorizationEndpoint                string   `json:"device_authorization_endpoint,omitempty"`
	CodeChallengeMethodsSupported              []string `json:"code_challenge_methods_supported,omitempty"`
	ScopesSupported                            []string `json:"scopes_supported,omitempty"`
	AuthorizationResponseIssParameterSupported bool     `json:"authorization_response_iss_parameter_supported,omitempty"`
	TokenEndpointAuthMethodsSupported          []string `json:"token_endpoint_auth_methods_supported,omitempty"`
	TokenEndpointAuthSigningAlgs               []string `json:"token_endpoint_auth_signing_alg_values_supported,omitempty"`
	RevocationEndpointAuthMethodsSupported     []string `json:"revocation_endpoint_auth_methods_supported,omitempty"`
	RevocationEndpointAuthSigningAlgs          []string `json:"revocation_endpoint_auth_signing_alg_values_supported,omitempty"`
}
