package poppy

// CheckReason is the result of the check of one published document.
type CheckReason string

// list of check reasons
const (
	CheckReasonOK          CheckReason = "ok"
	CheckReasonBlocked     CheckReason = "blocked"     // the address or the domain was refused before connecting
	CheckReasonUnreachable CheckReason = "unreachable" // DNS, connect, TLS, timeout or read error
	CheckReasonRedirect    CheckReason = "redirect"    // any 3xx answer
	CheckReasonNotFound    CheckReason = "not_found"   // 404
	CheckReasonStatus      CheckReason = "status"      // any other answer that is not 200
	CheckReasonTooLarge    CheckReason = "too_large"
	CheckReasonMismatch    CheckReason = "mismatch"
)

// DocumentCheck is the check result of one document of a domain.
type DocumentCheck struct {
	Verified bool        `json:"verified"`
	Reason   CheckReason `json:"reason"`
}

// DomainCheck is the check result of one domain: both documents have to pass.
type DomainCheck struct {
	Domain                      string        `json:"domain"`
	Verified                    bool          `json:"verified"`
	PoppyJSONCheck              DocumentCheck `json:"poppy_json_check"`
	OAuthProtectedResourceCheck DocumentCheck `json:"oauth_protected_resource_check"`
}

// DomainCheckResult is the response of an on-demand domain check. Domains are in the stored order.
type DomainCheckResult struct {
	Poppy   *Poppy        `json:"poppy"`
	Domains []DomainCheck `json:"domains"`
}

// Documents are the exact bytes a customer publishes on one domain.
type Documents struct {
	Domain                 string `json:"domain"`
	PoppyJSON              string `json:"poppy_json"`
	OAuthProtectedResource string `json:"oauth_protected_resource"`
}

// PublicStateReason tells why a configuration is not served.
type PublicStateReason string

// list of public state reasons
const (
	PublicStateReasonIssuerUnavailable  PublicStateReason = "issuer_unavailable"
	PublicStateReasonNoDomains          PublicStateReason = "no_domains"
	PublicStateReasonNotVerified        PublicStateReason = "not_verified"
	PublicStateReasonVerificationFailed PublicStateReason = "verification_failed"
	PublicStateReasonVerificationStale  PublicStateReason = "verification_stale"
)

// PublicState tells a public route whether the configuration of a slug may be served.
// Poppy, Issuer and ConversationEndpoint are set only while serving.
type PublicState struct {
	Serving              bool              `json:"serving"`
	Reason               PublicStateReason `json:"reason"`
	Poppy                *Poppy            `json:"poppy"`
	Issuer               string            `json:"issuer"`
	ConversationEndpoint string            `json:"conversation_endpoint"`
}
