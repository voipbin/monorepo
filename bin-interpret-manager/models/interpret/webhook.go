package interpret

import (
	"encoding/json"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

// WebhookMessage defines the interpret webhook event and the external response.
// The internal media ids, the pod ids, the rotation fields and the error message are not part
// of it.
type WebhookMessage struct {
	commonidentity.Identity

	ActiveflowID uuid.UUID `json:"activeflow_id"`
	ConfbridgeID uuid.UUID `json:"confbridge_id"`
	OriginCallID uuid.UUID `json:"origin_call_id"`
	PeerCallID   uuid.UUID `json:"peer_call_id"`

	OriginLanguage string `json:"origin_language"`
	PeerLanguage   string `json:"peer_language"`

	KeepOriginalAudio     bool `json:"keep_original_audio"`
	OriginalAttenuationDB int  `json:"original_attenuation_db"`

	Provider      string `json:"provider,omitempty"`
	OriginVoiceID string `json:"origin_voice_id,omitempty"`
	PeerVoiceID   string `json:"peer_voice_id,omitempty"`

	Status    Status    `json:"status"`
	EndReason EndReason `json:"end_reason,omitempty"`

	UtteranceCount    int `json:"utterance_count"`
	TranslateInChars  int `json:"translate_in_chars"`
	TranslateOutChars int `json:"translate_out_chars"`
	TTSChars          int `json:"tts_chars"`

	TMStart  *time.Time `json:"tm_start,omitempty"`
	TMEnd    *time.Time `json:"tm_end,omitempty"`
	TMCreate *time.Time `json:"tm_create,omitempty"`
	TMUpdate *time.Time `json:"tm_update,omitempty"`
	TMDelete *time.Time `json:"tm_delete,omitempty"`
}

// ConvertWebhookMessage converts the Interpret to its WebhookMessage.
func (h *Interpret) ConvertWebhookMessage() *WebhookMessage {
	return &WebhookMessage{
		Identity: h.Identity,

		ActiveflowID: h.ActiveflowID,
		ConfbridgeID: h.ConfbridgeID,
		OriginCallID: h.OriginCallID,
		PeerCallID:   h.PeerCallID,

		OriginLanguage: h.OriginLanguage,
		PeerLanguage:   h.PeerLanguage,

		KeepOriginalAudio:     h.KeepOriginalAudio,
		OriginalAttenuationDB: h.OriginalAttenuationDB,

		Provider:      h.Provider,
		OriginVoiceID: h.OriginVoiceID,
		PeerVoiceID:   h.PeerVoiceID,

		Status:    h.Status,
		EndReason: h.EndReason,

		UtteranceCount:    h.UtteranceCount,
		TranslateInChars:  h.TranslateInChars,
		TranslateOutChars: h.TranslateOutChars,
		TTSChars:          h.TTSChars,

		TMStart:  h.TMStart,
		TMEnd:    h.TMEnd,
		TMCreate: h.TMCreate,
		TMUpdate: h.TMUpdate,
		TMDelete: h.TMDelete,
	}
}

// CreateWebhookEvent generates the WebhookEvent payload.
func (h *Interpret) CreateWebhookEvent() ([]byte, error) {
	e := h.ConvertWebhookMessage()

	m, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}

	return m, nil
}
