package interpret

import (
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

// Interpret is one real-time voice interpretation session of a two party (connect) call.
//
// origin_* and peer_* are raw facts: the origin side is the call that was given (or executed)
// the connect, the peer side is its connected counterpart. They are not source/destination, so
// they cannot be mistaken for the source address of a connect.
type Interpret struct {
	commonidentity.Identity

	ActiveflowID uuid.UUID `json:"activeflow_id,omitempty" db:"activeflow_id,uuid"`
	ConfbridgeID uuid.UUID `json:"confbridge_id,omitempty" db:"confbridge_id,uuid"`
	OriginCallID uuid.UUID `json:"origin_call_id,omitempty" db:"origin_call_id,uuid"`
	PeerCallID   uuid.UUID `json:"peer_call_id,omitempty" db:"peer_call_id,uuid"`

	OriginLanguage string `json:"origin_language,omitempty" db:"origin_language"` // language spoken on the origin call (BCP-47)
	PeerLanguage   string `json:"peer_language,omitempty" db:"peer_language"`     // language spoken on the peer call (BCP-47)

	KeepOriginalAudio     bool `json:"keep_original_audio" db:"keep_original_audio"`          // keep the original voice audible, attenuated, instead of silencing it
	OriginalAttenuationDB int  `json:"original_attenuation_db,omitempty" db:"attenuation_db"` // attenuation of the original voice in dB, used when KeepOriginalAudio is true

	Provider      string `json:"provider,omitempty" db:"provider"`               // TTS provider. empty is the tts-manager default
	OriginVoiceID string `json:"origin_voice_id,omitempty" db:"origin_voice_id"` // voice the origin side hears (spoken in the origin language)
	PeerVoiceID   string `json:"peer_voice_id,omitempty" db:"peer_voice_id"`     // voice the peer side hears (spoken in the peer language)

	Status       Status    `json:"status,omitempty" db:"status"`
	EndReason    EndReason `json:"end_reason,omitempty" db:"end_reason"`
	ErrorMessage string    `json:"error_message,omitempty" db:"error_message"`

	// internal media sessions. The transcribe and speaking ids are saved before the media is
	// started so that every cleanup path can find them.
	OriginTranscribeID uuid.UUID `json:"origin_transcribe_id,omitempty" db:"origin_transcribe_id,uuid"`
	PeerTranscribeID   uuid.UUID `json:"peer_transcribe_id,omitempty" db:"peer_transcribe_id,uuid"`
	OriginSpeakingID   uuid.UUID `json:"origin_speaking_id,omitempty" db:"origin_speaking_id,uuid"`
	PeerSpeakingID     uuid.UUID `json:"peer_speaking_id,omitempty" db:"peer_speaking_id,uuid"`
	OriginSpeakingPod  string    `json:"origin_speaking_pod_id,omitempty" db:"origin_speaking_pod_id"` // speak requests are pod addressed
	PeerSpeakingPod    string    `json:"peer_speaking_pod_id,omitempty" db:"peer_speaking_pod_id"`

	// transcribe rotation (make-before-break). The owner of the transcribes alternates by the
	// parity of TranscribeGeneration, and the rotation is claimed by a lease in TMRotate.
	TranscribeGeneration   int        `json:"transcribe_generation,omitempty" db:"transcribe_generation"`
	TMRotate               *time.Time `json:"tm_rotate,omitempty" db:"tm_rotate"`
	OriginPrevTranscribeID uuid.UUID  `json:"origin_prev_transcribe_id,omitempty" db:"origin_prev_transcribe_id,uuid"`
	PeerPrevTranscribeID   uuid.UUID  `json:"peer_prev_transcribe_id,omitempty" db:"peer_prev_transcribe_id,uuid"`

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

// Options are the interpretation settings given by the API, the connect option and the
// interpret_start action. It is the contract shared with bin-flow-manager and bin-api-manager.
type Options struct {
	OriginLanguage        string `json:"origin_language,omitempty"`
	PeerLanguage          string `json:"peer_language,omitempty"`
	KeepOriginalAudio     bool   `json:"keep_original_audio,omitempty"`
	OriginalAttenuationDB int    `json:"original_attenuation_db,omitempty"`
	Provider              string `json:"provider,omitempty"`
	OriginVoiceID         string `json:"origin_voice_id,omitempty"`
	PeerVoiceID           string `json:"peer_voice_id,omitempty"`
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
	StatusInitiating  Status = "initiating"  // the row exists, waiting for both calls to be answered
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
