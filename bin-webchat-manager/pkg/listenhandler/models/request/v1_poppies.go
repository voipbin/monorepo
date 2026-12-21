package request

import (
	"github.com/gofrs/uuid"

	"monorepo/bin-webchat-manager/models/poppy"
)

// V1DataPoppiesPost is
// v1 data type request struct for
// /v1/poppies POST
type V1DataPoppiesPost struct {
	CustomerID uuid.UUID `json:"customer_id,omitempty"`

	Name             string   `json:"name,omitempty"`
	Slug             string   `json:"slug,omitempty"`
	OrganizationName string   `json:"organization_name,omitempty"`
	AgentDescription string   `json:"agent_description,omitempty"`
	Domains          []string `json:"domains,omitempty"`

	SessionFlowID uuid.UUID `json:"session_flow_id,omitempty"`
	MessageFlowID uuid.UUID `json:"message_flow_id,omitempty"`
}

// V1DataPoppiesIDGet is
// v1 data type request struct for
// /v1/poppies/<poppy-id> GET
type V1DataPoppiesIDGet struct {
	CustomerID uuid.UUID `json:"customer_id,omitempty"`
}

// V1DataPoppiesIDPut is
// v1 data type request struct for
// /v1/poppies/<poppy-id> PUT
//
// There is no slug field on purpose: the slug can not be changed, and a body that
// carries a slug key is rejected before this struct is decoded.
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

// V1DataPoppiesIDDomainCheckPost is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/domain-check POST
type V1DataPoppiesIDDomainCheckPost struct {
	CustomerID uuid.UUID `json:"customer_id,omitempty"`
}
