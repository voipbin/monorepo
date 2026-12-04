package utterance

import (
	"encoding/json"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

// Failed is the payload of the interpret_utterance_failed event: one utterance that could not be
// interpreted at one stage. It carries no customer content.
type Failed struct {
	commonidentity.Identity // the id is the interpretation session, the customer id is its owner

	SpeakerCallID  uuid.UUID `json:"speaker_call_id"`
	ListenerCallID uuid.UUID `json:"listener_call_id"`
	Stage          Stage     `json:"stage"`
	Error          string    `json:"error,omitempty"` // provider error class (for example NOT_FOUND), never the provider message, the text or a key

	TMCreate *time.Time `json:"tm_create,omitempty"`
}

// EventSubscriptionID returns the subscription address: the interpretation session.
func (h *Failed) EventSubscriptionID() string {
	return h.ID.String()
}

// CreateWebhookEvent generates the WebhookEvent payload.
func (h *Failed) CreateWebhookEvent() ([]byte, error) {
	return json.Marshal(h)
}
