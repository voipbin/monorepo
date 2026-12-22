package request

import (
	"github.com/gofrs/uuid"

	"monorepo/bin-conversation-manager/models/poppy"
)

// V1DataPoppyConversationsPost is the request of POST /v1/poppy_conversations.
type V1DataPoppyConversationsPost struct {
	Owner                poppy.Owner    `json:"owner"`
	RequestID            string         `json:"request_id"`
	RequestHash          string         `json:"request_hash"`
	FlowID               uuid.UUID      `json:"flow_id"`
	ParentConversationID uuid.UUID      `json:"parent_conversation_id"`
	UserRequestedEventID string         `json:"user_requested_event_id"`
	Message              *poppy.Message `json:"message"`
}

// V1DataPoppyConversationsIDMessagesPost is the request of POST /v1/poppy_conversations/<id>/messages.
type V1DataPoppyConversationsIDMessagesPost struct {
	Owner       poppy.Owner    `json:"owner"`
	RequestID   string         `json:"request_id"`
	RequestHash string         `json:"request_hash"`
	FlowID      uuid.UUID      `json:"flow_id"`
	Message     *poppy.Message `json:"message"`
}

// V1DataPoppyConversationsIDEventsGet is the request of GET /v1/poppy_conversations/<id>/events.
type V1DataPoppyConversationsIDEventsGet struct {
	Owner  poppy.Owner `json:"owner"`
	Cursor string      `json:"cursor"`
	Size   int         `json:"size"`
}

// V1DataPoppyConversationsIDActionPost is the request of the POST of handoff, handoff/cancel and close.
type V1DataPoppyConversationsIDActionPost struct {
	Owner       poppy.Owner `json:"owner"`
	RequestID   string      `json:"request_id"`
	RequestHash string      `json:"request_hash"`
}

// V1DataPoppyConversationsIDAuthorizationPost is the request of
// /v1/poppy_conversations/<id>/authorization POST
type V1DataPoppyConversationsIDAuthorizationPost struct {
	CustomerID uuid.UUID `json:"customer_id"`
	Scope      string    `json:"scope"`
}
