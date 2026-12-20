package request

import (
	commonaddress "monorepo/bin-common-handler/models/address"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/media"

	"github.com/gofrs/uuid"
)

// V1DataAccountsPost is
// v1 data type request struct for
// /v1/accounts POST
type V1DataConversationsPost struct {
	CustomerID uuid.UUID             `json:"customer_id,omitempty"`
	Name       string                `json:"name,omitempty"`
	Detail     string                `json:"detail,omitempty"`
	Type       conversation.Type     `json:"type,omitempty"`
	DialogID   string                `json:"dialog_id,omitempty"`
	Self       commonaddress.Address `json:"self,omitempty"`
	Peer       commonaddress.Address `json:"peer,omitempty"`
}

// V1DataConversationsIDMessagesPost is
// v1 data type request struct for
// /v1/conversations/<conversation-id>/messages POST
type V1DataConversationsIDMessagesPost struct {
	Text   string        `json:"text"`
	Medias []media.Media `json:"medias"`
}

// V1DataConversationsGetOrCreateBySelfAndPeerPost is
// v1 data type request struct for
// /v1/conversations/get_or_create_by_self_and_peer POST
//
// Used by bin-contact-manager's agent-send Case-linked messaging path
// (contact-case-management design §4.5, round-12 correction). This
// request is correct to create a Conversation on a miss, because a real
// message is genuinely about to be sent through the resulting
// Conversation.
type V1DataConversationsGetOrCreateBySelfAndPeerPost struct {
	CustomerID       uuid.UUID             `json:"customer_id,omitempty"`
	ConversationType conversation.Type     `json:"type,omitempty"`
	DialogID         string                `json:"dialog_id,omitempty"`
	Self             commonaddress.Address `json:"self,omitempty"`
	Peer             commonaddress.Address `json:"peer,omitempty"`
}

// V1DataConversationsCreateAndExecuteFlowPost is
// v1 data type request struct for
// /v1/conversations/create_and_execute_flow POST
//
// Used by bin-webchat-manager's sessionhandler.Create at webchat
// session-create time to trigger Widget.SessionFlowID (design doc
// 2026-07-17-webchat-widget-session-message-flow-split-design.md §3.3).
// Always creates a new Conversation (no dedup lookup) -- callers must
// pass a self/peer pair that is unique per call.
type V1DataConversationsCreateAndExecuteFlowPost struct {
	CustomerID       uuid.UUID             `json:"customer_id,omitempty"`
	FlowID           uuid.UUID             `json:"flow_id,omitempty"`
	ConversationType conversation.Type     `json:"type,omitempty"`
	DialogID         string                `json:"dialog_id,omitempty"`
	Self             commonaddress.Address `json:"self,omitempty"`
	Peer             commonaddress.Address `json:"peer,omitempty"`

	// OnCompleteFlowID overrides the Flow definition's own on_complete_flow_id for the
	// created activeflow only (flow-manager's FlowV1ActiveflowCreateWithOnCompleteFlow).
	// Used by the webchat "run Message Flow after Session Flow" widget option. See
	// bin-webchat-manager/docs/plans/2026-12-21-webchat-message-flow-after-session-flow-design.md.
	OnCompleteFlowID uuid.UUID `json:"on_complete_flow_id,omitempty"`
}

// V1DataConversationsIDMetadataPut is
// v1 data type request struct for
// /v1/conversations/<conversation-id>/metadata PUT
//
// Whole-struct-replace update, used by bin-contact-manager's
// Case-linking write paths (contact-case-management design
// §4.3/§4.4/§4.5). Deliberately a dedicated route, NOT reachable via
// the general /v1/conversations/<conversation-id> PUT field allowlist.
type V1DataConversationsIDMetadataPut struct {
	Metadata conversation.Metadata `json:"metadata,omitempty"`
}
