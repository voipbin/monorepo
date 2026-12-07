package interpret

import (
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

// Interpret is one real-time voice interpretation session of one call.
//
// A session touches only its own call (CallID). PeerCallID is the other call of the connect: a
// read-only reference and the key of the echo cache, never a target of a media operation.
// The origin_* and peer_* columns of the previous pair model are not part of the struct: they
// stay in the table for the contract step and are neither read nor written.
type Interpret struct {
	commonidentity.Identity

	ActiveflowID uuid.UUID `json:"activeflow_id,omitempty" db:"activeflow_id,uuid"`
	ConfbridgeID uuid.UUID `json:"confbridge_id,omitempty" db:"confbridge_id,uuid"`
	CallID       uuid.UUID `json:"call_id,omitempty" db:"call_id,uuid"`           // the session call. uuid.Nil (NULL) while a peer session waits to be bound
	PeerCallID   uuid.UUID `json:"peer_call_id,omitempty" db:"peer_call_id,uuid"` // the other call of the connect

	Language     string `json:"language,omitempty" db:"language"`           // language spoken on the session call (BCP-47)
	PeerLanguage string `json:"peer_language,omitempty" db:"peer_language"` // language the peer hears (BCP-47)

	KeepOriginalAudio     bool `json:"keep_original_audio" db:"keep_original_audio"`          // keep the original voice audible, attenuated, instead of silencing it
	OriginalAttenuationDB int  `json:"original_attenuation_db,omitempty" db:"attenuation_db"` // attenuation of the original voice in dB, used when KeepOriginalAudio is true

	Provider    string `json:"provider,omitempty" db:"provider"`           // TTS provider. empty is the tts-manager default
	STTProvider string `json:"stt_provider,omitempty" db:"stt_provider"`   // STT provider of the transcribe. empty is the transcribe-manager default order
	PeerVoiceID string `json:"peer_voice_id,omitempty" db:"peer_voice_id"` // voice the peer hears (spoken in the peer language)

	Status       Status    `json:"status,omitempty" db:"status"`
	EndReason    EndReason `json:"end_reason,omitempty" db:"end_reason"`
	ErrorMessage string    `json:"error_message,omitempty" db:"error_message"`

	// internal media session. The transcribe and speaking ids are saved before the media is
	// started so that every cleanup path can find them.
	TranscribeID  uuid.UUID `json:"transcribe_id,omitempty" db:"transcribe_id,uuid"`
	SpeakingID    uuid.UUID `json:"speaking_id,omitempty" db:"speaking_id,uuid"`
	SpeakingPodID string    `json:"speaking_pod_id,omitempty" db:"speaking_pod_id"` // speak requests are pod addressed

	// transcribe rotation (make-before-break). The owner of the transcribe alternates by the
	// parity of TranscribeGeneration, and the rotation is claimed by a lease in TMRotate.
	TranscribeGeneration int        `json:"transcribe_generation,omitempty" db:"transcribe_generation"`
	TMRotate             *time.Time `json:"tm_rotate,omitempty" db:"tm_rotate"`
	PrevTranscribeID     uuid.UUID  `json:"prev_transcribe_id,omitempty" db:"prev_transcribe_id,uuid"`

	// usage counters
	UtteranceCount    int `json:"utterance_count,omitempty" db:"utterance_count"`
	TranslateInChars  int `json:"translate_in_chars,omitempty" db:"translate_in_chars"`
	TranslateOutChars int `json:"translate_out_chars,omitempty" db:"translate_out_chars"`
	TTSChars          int `json:"tts_chars,omitempty" db:"tts_chars"`

	TMStart  *time.Time `json:"tm_start,omitempty" db:"tm_start"` // the session became progressing
	TMEnd    *time.Time `json:"tm_end,omitempty" db:"tm_end"`     // the session ended
	TMCreate *time.Time `json:"tm_create,omitempty" db:"tm_create"`
	TMUpdate *time.Time `json:"tm_update,omitempty" db:"tm_update"`
	TMDelete *time.Time `json:"tm_delete,omitempty" db:"tm_delete"`
}

// Options are the interpretation settings of one session given by the API, the connect option
// and the interpret_start action. It is the contract shared with bin-flow-manager and
// bin-api-manager.
type Options struct {
	Language              string `json:"language,omitempty"`      // language spoken on the session call
	PeerLanguage          string `json:"peer_language,omitempty"` // language the peer hears
	KeepOriginalAudio     bool   `json:"keep_original_audio,omitempty"`
	OriginalAttenuationDB int    `json:"original_attenuation_db,omitempty"`
	Provider              string `json:"provider,omitempty"`
	STTProvider           string `json:"stt_provider,omitempty"`  // STT provider of the transcribe
	PeerVoiceID           string `json:"peer_voice_id,omitempty"` // voice the peer hears
}

// Status defines the state of an interpretation session.
type Status string

// list of statuses
//
// initiating -> starting -> progressing -> ending -> ended|failed
// initiating|starting|progressing -> ending on any end trigger.
// ended and failed are terminal: failed when the end reason is failure or start_failed,
// ended otherwise.
const (
	StatusInitiating  Status = "initiating"  // the row exists, waiting to be promoted (a peer session also waits to be bound to its call)
	StatusStarting    Status = "starting"    // one replica owns the start: media is being created
	StatusProgressing Status = "progressing" // interpreting
	StatusEnding      Status = "ending"      // one replica owns the cleanup
	StatusEnded       Status = "ended"       // terminal, ended normally
	StatusFailed      Status = "failed"      // terminal, ended by a failure
)

// EndReason defines why a session ended.
type EndReason string

// list of end reasons
const (
	EndReasonNone             EndReason = ""
	EndReasonAPIStop          EndReason = "api_stop"          // stopped by the API
	EndReasonFlowStop         EndReason = "flow_stop"         // stopped by the interpret_stop action
	EndReasonCallHangup       EndReason = "call_hangup"       // one of the calls hung up
	EndReasonStructureChanged EndReason = "structure_changed" // the confbridge is not a two party connect any more
	EndReasonFailure          EndReason = "failure"           // the interpretation failed while running
	EndReasonStartFailed      EndReason = "start_failed"      // the session could not be started
)

// IsActive returns true when the status is one of the non terminal states.
func (s Status) IsActive() bool {
	switch s {
	case StatusInitiating, StatusStarting, StatusProgressing, StatusEnding:
		return true
	default:
		return false
	}
}

// IsTerminal returns true for ended and failed.
func (s Status) IsTerminal() bool {
	return s == StatusEnded || s == StatusFailed
}

// ActiveStatuses returns the statuses that count as an active session (the concurrent limit
// and the "call already has a session" check).
func ActiveStatuses() []Status {
	return []Status{StatusInitiating, StatusStarting, StatusProgressing, StatusEnding}
}
