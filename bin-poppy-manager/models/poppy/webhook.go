package poppy

import (
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
)

// WebhookMessage defines the poppy external response of the management API.
// It carries every stored field: the model holds no internal-only value, and
// this conversion is the single place that decides what is exposed.
type WebhookMessage struct {
	commonidentity.Identity

	Name             string `json:"name"`
	Status           Status `json:"status"`
	OrganizationName string `json:"organization_name"`
	AgentDescription string `json:"agent_description"`

	// Domains and BlockedClientIDs are never null.
	Domains []string `json:"domains"`

	SessionFlowID string `json:"session_flow_id"`
	MessageFlowID string `json:"message_flow_id"`

	DomainStatus  DomainStatus `json:"domain_status"`
	TMDomainCheck *time.Time   `json:"tm_domain_check,omitempty"`

	BlockedClientIDs []string `json:"blocked_client_ids"`

	SignInEnabled        bool    `json:"sign_in_enabled"` // true when a sign-in method is on
	SignInPhoneEnabled   bool    `json:"sign_in_phone_enabled"`
	SignInEmailEnabled   bool    `json:"sign_in_email_enabled"`
	SignInSourceNumber   string  `json:"sign_in_source_number"`
	SignInScopes         []Scope `json:"sign_in_scopes"`
	SignInDailySendLimit int     `json:"sign_in_daily_send_limit"`

	TMCreate *time.Time `json:"tm_create,omitempty"`
	TMUpdate *time.Time `json:"tm_update,omitempty"`
	TMDelete *time.Time `json:"tm_delete,omitempty"`
}

// ConvertWebhookMessage converts the Poppy into a WebhookMessage.
// The lists are copied, and a nil list becomes an empty one.
func (h *Poppy) ConvertWebhookMessage() *WebhookMessage {
	domains := make([]string, len(h.Domains))
	copy(domains, h.Domains)

	blocked := make([]string, len(h.BlockedClientIDs))
	copy(blocked, h.BlockedClientIDs)

	scopes := make([]Scope, len(h.SignInScopes))
	copy(scopes, h.SignInScopes)

	return &WebhookMessage{
		Identity: h.Identity,

		Name:             h.Name,
		Status:           h.Status,
		OrganizationName: h.OrganizationName,
		AgentDescription: h.AgentDescription,

		Domains: domains,

		SessionFlowID: h.SessionFlowID.String(),
		MessageFlowID: h.MessageFlowID.String(),

		DomainStatus:  h.DomainStatus,
		TMDomainCheck: h.TMDomainCheck,

		BlockedClientIDs: blocked,

		SignInEnabled:        h.SignInOn(),
		SignInPhoneEnabled:   h.SignInEnabled,
		SignInEmailEnabled:   h.SignInEmailEnabled,
		SignInSourceNumber:   h.SignInSourceNumber,
		SignInScopes:         scopes,
		SignInDailySendLimit: h.SignInDailySendLimit,

		TMCreate: h.TMCreate,
		TMUpdate: h.TMUpdate,
		TMDelete: h.TMDelete,
	}
}
