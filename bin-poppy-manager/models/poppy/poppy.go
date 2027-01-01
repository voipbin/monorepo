package poppy

import (
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

// Poppy defines one Personal Agent Protocol (Poppy) configuration:
// one company and one issuer. The id is part of the issuer identifier.
type Poppy struct {
	commonidentity.Identity

	Name string `json:"name" db:"name"`
	// Slug is not used and not part of a response. The column is not nullable and unique, so a
	// new row holds its id.
	Slug             string `json:"slug" db:"slug"`
	Status           Status `json:"status" db:"status"`
	OrganizationName string `json:"organization_name" db:"organization_name"`
	AgentDescription string `json:"agent_description" db:"agent_description"`

	// Domains are the customer's host names (lowercase, no port or path).
	// Always a non-nil list in responses.
	Domains []string `json:"domains" db:"domains,json"`

	// SessionFlowID runs for the first message of a conversation. MessageFlowID
	// runs for every later message that has text, data or extensions (and for the
	// first one when no SessionFlowID is set), except while a person answers.
	SessionFlowID uuid.UUID `json:"session_flow_id" db:"session_flow_id,uuid"`
	MessageFlowID uuid.UUID `json:"message_flow_id" db:"message_flow_id,uuid"`

	// DomainStatus and TMDomainCheck hold the result of the domain check.
	DomainStatus  DomainStatus `json:"domain_status" db:"domain_status"`
	TMDomainCheck *time.Time   `json:"tm_domain_check,omitempty" db:"tm_domain_check"`

	// BlockedClientIDs lists the client ids the customer blocks.
	// Always a non-nil list in responses.
	BlockedClientIDs []string `json:"blocked_client_ids" db:"blocked_client_ids,json"`

	// Sign-in settings (specification 4). The daily send limit is the number of sign-in code
	// messages per day; the scopes are what a personal agent can ask for.
	SignInEnabled        bool    `json:"sign_in_enabled" db:"sign_in_enabled"` // phone sign-in; the external master switch is computed
	SignInEmailEnabled   bool    `json:"sign_in_email_enabled" db:"sign_in_email_enabled"`
	SignInSourceNumber   string  `json:"sign_in_source_number" db:"sign_in_source_number"`
	SignInScopes         []Scope `json:"sign_in_scopes" db:"sign_in_scopes,json"`
	SignInDailySendLimit int     `json:"sign_in_daily_send_limit" db:"sign_in_daily_send_limit"`

	TMCreate *time.Time `json:"tm_create,omitempty" db:"tm_create"`
	TMUpdate *time.Time `json:"tm_update,omitempty" db:"tm_update"`
	TMDelete *time.Time `json:"tm_delete,omitempty" db:"tm_delete"`
}

// Status type
type Status string

// list of statuses
const (
	StatusActive   Status = "active"
	StatusInactive Status = "inactive"
)

// IsValid returns true if the status is a known value.
func (s Status) IsValid() bool {
	return s == StatusActive || s == StatusInactive
}

// DomainStatus is the result of the last domain check.
type DomainStatus string

// list of domain statuses
const (
	DomainStatusUnverified DomainStatus = "unverified"
	DomainStatusVerified   DomainStatus = "verified"
	DomainStatusFailed     DomainStatus = "failed"
)

// limits
const (
	MaxNameRunes             = 255
	MaxOrganizationNameRunes = 255
	MaxAgentDescriptionRunes = 1024
	MaxDomains               = 10
	MaxBlockedClientIDs      = 100
	MaxBlockedClientIDRunes  = 512
)
