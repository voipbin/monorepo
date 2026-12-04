package interpret

import "github.com/gofrs/uuid"

// FieldStruct defines the allowed filters for Interpret queries.
// Each field corresponds to a filterable database column.
type FieldStruct struct {
	ID           uuid.UUID `filter:"id"`
	CustomerID   uuid.UUID `filter:"customer_id"`
	ActiveflowID uuid.UUID `filter:"activeflow_id"`
	ConfbridgeID uuid.UUID `filter:"confbridge_id"`
	OriginCallID uuid.UUID `filter:"origin_call_id"`
	PeerCallID   uuid.UUID `filter:"peer_call_id"`
	Status       Status    `filter:"status"`
	Deleted      bool      `filter:"deleted"`
}
