package utterance

import (
	"encoding/json"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

// WebhookMessage defines the utterance webhook event and the external response.
type WebhookMessage struct {
	commonidentity.Identity

	InterpretID    uuid.UUID `json:"interpret_id"`
	SpeakerCallID  uuid.UUID `json:"speaker_call_id"`
	ListenerCallID uuid.UUID `json:"listener_call_id"`

	SpeakerLanguage  string `json:"speaker_language"`
	ListenerLanguage string `json:"listener_language"`

	SpeechText     string `json:"speech_text"`
	TranslatedText string `json:"translated_text"`

	TMSpeechStart  *time.Time `json:"tm_speech_start,omitempty"`
	TMSpeechEnd    *time.Time `json:"tm_speech_end,omitempty"`
	TMPlayStartEst *time.Time `json:"tm_play_start_est,omitempty"`
	LatencyMS      int        `json:"latency_ms"`

	TMCreate *time.Time `json:"tm_create,omitempty"`
}

// EventSubscriptionID returns the subscription address: the parent interpretation session.
// The embedded Identity would shadow it with the utterance id otherwise.
func (h *WebhookMessage) EventSubscriptionID() string {
	return h.InterpretID.String()
}

// ConvertWebhookMessage converts the Utterance to its WebhookMessage.
func (h *Utterance) ConvertWebhookMessage() *WebhookMessage {
	return &WebhookMessage{
		Identity: h.Identity,

		InterpretID:    h.InterpretID,
		SpeakerCallID:  h.SpeakerCallID,
		ListenerCallID: h.ListenerCallID,

		SpeakerLanguage:  h.SpeakerLanguage,
		ListenerLanguage: h.ListenerLanguage,

		SpeechText:     h.SpeechText,
		TranslatedText: h.TranslatedText,

		TMSpeechStart:  h.TMSpeechStart,
		TMSpeechEnd:    h.TMSpeechEnd,
		TMPlayStartEst: h.TMPlayStartEst,
		LatencyMS:      h.LatencyMS,

		TMCreate: h.TMCreate,
	}
}

// CreateWebhookEvent generates the WebhookEvent payload.
func (h *Utterance) CreateWebhookEvent() ([]byte, error) {
	e := h.ConvertWebhookMessage()

	m, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}

	return m, nil
}
