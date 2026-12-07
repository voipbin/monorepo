package request

import (
	"github.com/gofrs/uuid"

	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/summary"
)

// V1DataServicesTypeAIcallPost is
// data type request struct for
// /v1/services/type/aicall POST
type V1DataServicesTypeAIcallPost struct {
	AssistanceType aicall.AssistanceType `json:"assistance_type"`
	AssistanceID   uuid.UUID             `json:"assistance_id"`

	ActiveflowID  uuid.UUID            `json:"activeflow_id"`
	ReferenceType aicall.ReferenceType `json:"reference_type"`
	ReferenceID   uuid.UUID            `json:"reference_id"`

	// Duration is the ai_talk duration option in seconds. 0 or less (and an old sender that does not
	// send it) means the default.
	Duration int `json:"duration,omitempty"`
}

// V1DataServicesTypeSummaryPost is
// data type request struct for
// /v1/services/type/summary POST
type V1DataServicesTypeSummaryPost struct {
	CustomerID uuid.UUID `json:"customer_id,omitempty"`

	ActiveflowID uuid.UUID `json:"activeflow_id,omitempty"`
	OnEndFlowID  uuid.UUID `json:"on_end_flow_id,omitempty"`

	ReferenceType summary.ReferenceType `json:"reference_type,omitempty"`
	ReferenceID   uuid.UUID             `json:"reference_id,omitempty"`

	Language string `json:"language,omitempty"`
}

// V1DataServicesTypeTaskPost is
// data type request struct for
// /v1/services/type/task POST
type V1DataServicesTypeTaskPost struct {
	AssistanceType aicall.AssistanceType `json:"assistance_type"`
	AssistanceID   uuid.UUID             `json:"assistance_id"`
	ActiveflowID   uuid.UUID             `json:"activeflow_id"`
}
