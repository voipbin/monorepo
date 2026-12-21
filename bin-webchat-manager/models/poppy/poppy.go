package poppy

import (
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

// Poppy defines one Personal Agent Protocol (Poppy) configuration:
// one company and one issuer. The slug is part of the issuer identifier,
// so it is fixed at creation and never changes.
type Poppy struct {
	commonidentity.Identity

	Name             string `json:"name" db:"name"`
	Slug             string `json:"slug" db:"slug"`
	Status           Status `json:"status" db:"status"`
	OrganizationName string `json:"organization_name" db:"organization_name"`
	AgentDescription string `json:"agent_description" db:"agent_description"`

	// Domains are the customer's host names (lowercase, no port or path).
	// Always a non-nil list in responses.
	Domains []string `json:"domains" db:"domains,json"`

	// SessionFlowID runs once per conversation, MessageFlowID on every
	// inbound message (same meaning as the webchat widget).
	SessionFlowID uuid.UUID `json:"session_flow_id" db:"session_flow_id,uuid"`
	MessageFlowID uuid.UUID `json:"message_flow_id" db:"message_flow_id,uuid"`

	// DomainStatus and TMDomainCheck hold the result of the domain check.
	DomainStatus  DomainStatus `json:"domain_status" db:"domain_status"`
	TMDomainCheck *time.Time   `json:"tm_domain_check,omitempty" db:"tm_domain_check"`

	// BlockedClientIDs lists the client ids the customer blocks.
	// Always a non-nil list in responses.
	BlockedClientIDs []string `json:"blocked_client_ids" db:"blocked_client_ids,json"`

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
