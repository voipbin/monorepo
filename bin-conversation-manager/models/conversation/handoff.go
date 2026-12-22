package conversation

import "encoding/json"

// HandoffReason tells why the handoff or the responder of a conversation changed.
type HandoffReason string

// list of HandoffReason
const (
	HandoffReasonRequested  HandoffReason = "requested"
	HandoffReasonAssigned   HandoffReason = "assigned"
	HandoffReasonUnassigned HandoffReason = "unassigned"
	HandoffReasonCanceled   HandoffReason = "canceled"
	HandoffReasonExpired    HandoffReason = "expired"
	HandoffReasonClosed     HandoffReason = "closed"
)

// HandoffEvent is the data of the conversation_handoff_updated event. The subscription address
// is the one of the embedded conversation.
type HandoffEvent struct {
	Conversation

	Handoff   string        `json:"handoff"`
	Responder string        `json:"responder"`
	Reason    HandoffReason `json:"reason"`
}

// NewHandoffEvent returns the event data of the handoff change of the conversation.
func NewHandoffEvent(cv *Conversation, handoff string, responder string, reason HandoffReason) *HandoffEvent {
	return &HandoffEvent{Conversation: *cv, Handoff: handoff, Responder: responder, Reason: reason}
}

// HandoffWebhookMessage is the webhook payload of the conversation_handoff_updated event.
type HandoffWebhookMessage struct {
	WebhookMessage

	Handoff   string        `json:"handoff"`
	Responder string        `json:"responder"`
	Reason    HandoffReason `json:"reason"`
}

// CreateWebhookEvent generates the WebhookEvent
func (h *HandoffEvent) CreateWebhookEvent() ([]byte, error) {
	return json.Marshal(&HandoffWebhookMessage{
		WebhookMessage: *h.ConvertWebhookMessage(),
		Handoff:        h.Handoff,
		Responder:      h.Responder,
		Reason:         h.Reason,
	})
}
