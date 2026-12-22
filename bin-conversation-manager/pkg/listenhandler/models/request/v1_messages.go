package request

import (
	commonaddress "monorepo/bin-common-handler/models/address"
	"monorepo/bin-conversation-manager/models/media"
	"monorepo/bin-conversation-manager/models/message"

	"github.com/gofrs/uuid"
)

// V1DataMessagesPost is
// v1 data type request struct for
// /v1/messages POST
type V1DataMessagesPost struct {
	ConversationID uuid.UUID     `json:"conversation_id,omitempty"`
	Text           string        `json:"text,omitempty"`
	Medias         []media.Media `json:"medias,omitempty"`
	// AgentID is the agent who sends the message. It is empty when no agent sends it.
	AgentID *uuid.UUID `json:"agent_id,omitempty"`
}

// V1DataMessagesCreatePost is
// v1 data type request struct for
// /v1/messages/create POST
type V1DataMessagesCreatePost struct {
	ID             uuid.UUID             `json:"id,omitempty"`
	CustomerID     uuid.UUID             `json:"customer_id,omitempty"`
	ConversationID uuid.UUID             `json:"conversation_id,omitempty"`
	Direction      message.Direction     `json:"direction,omitempty"`
	Status         message.Status        `json:"status,omitempty"`
	ReferenceType  message.ReferenceType `json:"reference_type,omitempty"`
	ReferenceID    uuid.UUID             `json:"reference_id,omitempty"`
	TransactionID  string                `json:"transaction_id,omitempty"` // uniq id for message's transaction
	Text           string                `json:"text,omitempty"`
	Medias         []media.Media         `json:"medias,omitempty"`

	// Absolute endpoints, caller-derived (DeriveEndpoints). The RPC caller (which
	// holds the conversation) fills these; the handler stores them as-is.
	Source      commonaddress.Address `json:"source,omitempty"`
	Destination commonaddress.Address `json:"destination,omitempty"`
}
