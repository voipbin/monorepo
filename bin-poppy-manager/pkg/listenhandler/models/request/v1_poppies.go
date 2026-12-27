package request

import (
	"github.com/gofrs/uuid"

	"monorepo/bin-poppy-manager/models/poppy"
)

// V1DataPoppiesPost is
// v1 data type request struct for
// /v1/poppies POST
type V1DataPoppiesPost struct {
	CustomerID uuid.UUID `json:"customer_id,omitempty"`

	Name             string   `json:"name,omitempty"`
	OrganizationName string   `json:"organization_name,omitempty"`
	AgentDescription string   `json:"agent_description,omitempty"`
	Domains          []string `json:"domains,omitempty"`

	SessionFlowID uuid.UUID `json:"session_flow_id,omitempty"`
	MessageFlowID uuid.UUID `json:"message_flow_id,omitempty"`

	SignInEnabled      *bool   `json:"sign_in_enabled,omitempty"`
	SignInPhoneEnabled *bool   `json:"sign_in_phone_enabled,omitempty"`
	SignInEmailEnabled *bool   `json:"sign_in_email_enabled,omitempty"`
	SignInSourceNumber *string `json:"sign_in_source_number,omitempty"`
}

// V1DataPoppiesIDGet is
// v1 data type request struct for
// /v1/poppies/<poppy-id> GET
type V1DataPoppiesIDGet struct {
	CustomerID uuid.UUID `json:"customer_id,omitempty"`

	// Fresh asks for the stored row instead of a cached one.
	Fresh bool `json:"fresh,omitempty"`
}

// V1DataPoppiesIDPut is
// v1 data type request struct for
// /v1/poppies/<poppy-id> PUT
type V1DataPoppiesIDPut struct {
	CustomerID uuid.UUID `json:"customer_id,omitempty"`

	// the descriptive fields are replaced as a whole
	Name             string    `json:"name,omitempty"`
	OrganizationName string    `json:"organization_name,omitempty"`
	AgentDescription string    `json:"agent_description,omitempty"`
	Domains          []string  `json:"domains,omitempty"`
	SessionFlowID    uuid.UUID `json:"session_flow_id,omitempty"`
	MessageFlowID    uuid.UUID `json:"message_flow_id,omitempty"`

	// nil (omitted) keeps the stored value; an empty list clears BlockedClientIDs.
	Status           *poppy.Status `json:"status,omitempty"`
	BlockedClientIDs *[]string     `json:"blocked_client_ids,omitempty"`

	// sign-in settings: nil keeps the stored value; an empty string or list clears.
	SignInEnabled        *bool          `json:"sign_in_enabled,omitempty"`
	SignInPhoneEnabled   *bool          `json:"sign_in_phone_enabled,omitempty"`
	SignInEmailEnabled   *bool          `json:"sign_in_email_enabled,omitempty"`
	SignInSourceNumber   *string        `json:"sign_in_source_number,omitempty"`
	SignInScopes         *[]poppy.Scope `json:"sign_in_scopes,omitempty"`
	SignInDailySendLimit *int           `json:"sign_in_daily_send_limit,omitempty"`
}

// V1DataPoppiesIDDelete is
// v1 data type request struct for
// /v1/poppies/<poppy-id> DELETE
type V1DataPoppiesIDDelete struct {
	CustomerID uuid.UUID `json:"customer_id,omitempty"`
}

// V1DataPoppiesIDDocumentsGet is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/documents GET
type V1DataPoppiesIDDocumentsGet struct {
	CustomerID uuid.UUID `json:"customer_id,omitempty"`
	Domain     string    `json:"domain,omitempty"`
}

// V1DataPoppiesIDPublicDocumentsGet is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/public-documents GET
type V1DataPoppiesIDPublicDocumentsGet struct {
	Domain string `json:"domain,omitempty"`
}

// V1DataPoppiesIDDomainCheckPost is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/domain-check POST
type V1DataPoppiesIDDomainCheckPost struct {
	CustomerID uuid.UUID `json:"customer_id,omitempty"`
}
