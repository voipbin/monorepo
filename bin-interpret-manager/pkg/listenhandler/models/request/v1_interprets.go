package request

import (
	"github.com/gofrs/uuid"

	"monorepo/bin-interpret-manager/models/interpret"
)

// V1DataInterpretsPost is the body of POST /v1/interprets.
type V1DataInterpretsPost struct {
	CustomerID   uuid.UUID         `json:"customer_id"`
	ActiveflowID uuid.UUID         `json:"activeflow_id"`
	CallID       uuid.UUID         `json:"call_id"`
	Options      interpret.Options `json:"options"`
}

// V1DataInterpretsConfbridgePost is the body of POST /v1/interprets/confbridge.
type V1DataInterpretsConfbridgePost struct {
	CustomerID   uuid.UUID         `json:"customer_id"`
	ActiveflowID uuid.UUID         `json:"activeflow_id"`
	ConfbridgeID uuid.UUID         `json:"confbridge_id"`
	OriginCallID uuid.UUID         `json:"origin_call_id"`
	Options      interpret.Options `json:"options"`
}

// V1DataInterpretsStopPost is the body of POST /v1/interprets/stop. Exactly one id is set.
type V1DataInterpretsStopPost struct {
	CallID       *uuid.UUID `json:"call_id,omitempty"`
	ConfbridgeID *uuid.UUID `json:"confbridge_id,omitempty"`
}
