package provider

import (
	"time"

	"github.com/gofrs/uuid"
)

// Provider defines
type Provider struct {
	ID uuid.UUID `json:"id" db:"id,uuid"`

	Type     Type   `json:"type" db:"type"`
	Hostname string `json:"hostname" db:"hostname"` // destination

	// sip type techs
	TechPrefix  string            `json:"tech_prefix" db:"tech_prefix"`        // tech prefix. valid only for the sip type.
	TechPostfix string            `json:"tech_postfix" db:"tech_postfix"`      // tech postfix. valid only for the sip type.
	TechHeaders map[string]string `json:"tech_headers" db:"tech_headers,json"` // tech headers. valid only for the sip type.

	Name   string `json:"name" db:"name"`
	Detail string `json:"detail" db:"detail"`

	// metadata stores carrier-specific resource IDs (e.g. Telnyx profile/connection/IP IDs).
	Metadata map[string]interface{} `json:"metadata" db:"metadata,json"`

	Codecs string `json:"codecs" db:"codecs"`

	// health check
	HealthStatus    string     `json:"health_status"     db:"health_status"`
	HealthCheckedAt *time.Time `json:"health_checked_at" db:"health_checked_at"`
	ResultCode      string     `json:"result_code"       db:"result_code"` // last probe result: a SIP response code, no-response, dns-failure or check-failed

	// timestamp
	TMCreate *time.Time `json:"tm_create" db:"tm_create"`
	TMUpdate *time.Time `json:"tm_update" db:"tm_update"`
	TMDelete *time.Time `json:"tm_delete" db:"tm_delete"`
}

// EventSubscriptionID returns the subscription address of this type on the global topic
// exchange `bin-manager.event`: the resource's own id (VOIP-1404 §4.2, VOIP-1419).
func (h *Provider) EventSubscriptionID() string {
	return h.ID.String()
}

// Type defines provider's type.
type Type string

// list of types
const (
	TypeSIP = "sip" // VoIP/SIP provider
)

// Health status values
const (
	HealthStatusUnknown   = "unknown"
	HealthStatusHealthy   = "healthy"
	HealthStatusUnhealthy = "unhealthy"
)

// Result code values that are not a SIP response code.
const (
	ResultCodeNoResponse  = "no-response"  // nothing answered within the timeout
	ResultCodeDNSFailure  = "dns-failure"  // the name does not resolve
	ResultCodeCheckFailed = "check-failed" // the probe means failed, health_status is unknown
)
