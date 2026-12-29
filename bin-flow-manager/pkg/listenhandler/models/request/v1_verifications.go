package request

import (
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/verification"
)

// V1DataVerificationsStartPost is the data of /v1/verifications/start POST.
type V1DataVerificationsStartPost struct {
	CustomerID    uuid.UUID                  `json:"customer_id"`
	ReferenceType verification.ReferenceType `json:"reference_type"`
	ReferenceID   uuid.UUID                  `json:"reference_id"`
	ActiveflowID  uuid.UUID                  `json:"activeflow_id"`
	Method        verification.Method        `json:"method"`
}

// V1DataVerificationsInputPost is the data of /v1/verifications/input POST. The message is read by flow-manager
// itself; the request holds no text.
type V1DataVerificationsInputPost struct {
	CustomerID     uuid.UUID `json:"customer_id"`
	ConversationID uuid.UUID `json:"conversation_id"`
	ActiveflowID   uuid.UUID `json:"activeflow_id"`
}

// V1DataVerificationsDigitPost is the data of /v1/verifications/digit POST.
type V1DataVerificationsDigitPost struct {
	CustomerID uuid.UUID  `json:"customer_id"`
	CallID     uuid.UUID  `json:"call_id"`
	Digit      string     `json:"digit"`
	TMPressed  *time.Time `json:"tm_pressed"`
}

// V1DataVerificationsStatusPost is the data of /v1/verifications/status POST.
type V1DataVerificationsStatusPost struct {
	CustomerID    uuid.UUID                  `json:"customer_id"`
	ReferenceType verification.ReferenceType `json:"reference_type"`
	ReferenceID   uuid.UUID                  `json:"reference_id"`
}
