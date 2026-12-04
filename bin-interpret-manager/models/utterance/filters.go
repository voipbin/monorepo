package utterance

import "github.com/gofrs/uuid"

// FieldStruct defines the allowed filters for Utterance queries.
// Each field corresponds to a filterable database column.
type FieldStruct struct {
	ID          uuid.UUID `filter:"id"`
	CustomerID  uuid.UUID `filter:"customer_id"`
	InterpretID uuid.UUID `filter:"interpret_id"`
	Deleted     bool      `filter:"deleted"`
}
