package utterance

import (
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

// Utterance is one translated sentence of an interpretation session.
//
// SpeakerCallID and ListenerCallID are raw facts (the call the words came from and the call
// that heard the translation), not identities. SpeechText and TranslatedText are customer
// content: never log them at info level and never put them in a metric label.
type Utterance struct {
	commonidentity.Identity

	InterpretID    uuid.UUID `json:"interpret_id,omitempty" db:"interpret_id,uuid"`
	SpeakerCallID  uuid.UUID `json:"speaker_call_id,omitempty" db:"speaker_call_id,uuid"`
	ListenerCallID uuid.UUID `json:"listener_call_id,omitempty" db:"listener_call_id,uuid"`

	SpeakerLanguage  string `json:"speaker_language,omitempty" db:"speaker_language"`
	ListenerLanguage string `json:"listener_language,omitempty" db:"listener_language"`

	SpeechText     string `json:"speech_text,omitempty" db:"speech_text"`
	TranslatedText string `json:"translated_text,omitempty" db:"translated_text"`

	// times. The speech times are the receive times at the transcribe service, later than the
	// real speech. The play start is an estimate. All are null when not known.
	TMSpeechStart  *time.Time `json:"tm_speech_start,omitempty" db:"tm_speech_start"`
	TMSpeechEnd    *time.Time `json:"tm_speech_end,omitempty" db:"tm_speech_end"`
	TMPlayStartEst *time.Time `json:"tm_play_start_est,omitempty" db:"tm_play_start_est"`
	LatencyMS      int        `json:"latency_ms,omitempty" db:"latency_ms"` // from the final transcript to the say response

	TMCreate *time.Time `json:"tm_create,omitempty" db:"tm_create"`
	TMDelete *time.Time `json:"tm_delete,omitempty" db:"tm_delete"`
}

// EventSubscriptionID returns the subscription address of the global topic exchange: the
// parent interpretation session, so one binding follows the whole session (the session
// events and the utterance events resolve to the same resource, interpret).
// The receiver is a pointer because the event data reaches notifyhandler as a pointer.
func (h *Utterance) EventSubscriptionID() string {
	return h.InterpretID.String()
}

// Stage defines the pipeline stage that failed in an interpret_utterance_failed event.
type Stage string

// list of stages
const (
	StageSTT       Stage = "stt"
	StageTranslate Stage = "translate"
	StageTTS       Stage = "tts"
	StageQueue     Stage = "queue"
)
