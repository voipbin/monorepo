package interpret

// Field represents the database field names of Interpret.
type Field string

const (
	FieldID         Field = "id"
	FieldCustomerID Field = "customer_id"

	FieldActiveflowID Field = "activeflow_id"
	FieldConfbridgeID Field = "confbridge_id"
	FieldOriginCallID Field = "origin_call_id"
	FieldPeerCallID   Field = "peer_call_id"

	FieldOriginLanguage Field = "origin_language"
	FieldPeerLanguage   Field = "peer_language"

	FieldKeepOriginalAudio Field = "keep_original_audio"
	FieldAttenuationDB     Field = "attenuation_db"

	FieldProvider      Field = "provider"
	FieldOriginVoiceID Field = "origin_voice_id"
	FieldPeerVoiceID   Field = "peer_voice_id"

	FieldStatus       Field = "status"
	FieldEndReason    Field = "end_reason"
	FieldErrorMessage Field = "error_message"

	FieldOriginTranscribeID  Field = "origin_transcribe_id"
	FieldPeerTranscribeID    Field = "peer_transcribe_id"
	FieldOriginSpeakingID    Field = "origin_speaking_id"
	FieldPeerSpeakingID      Field = "peer_speaking_id"
	FieldOriginSpeakingPodID Field = "origin_speaking_pod_id"
	FieldPeerSpeakingPodID   Field = "peer_speaking_pod_id"

	FieldTranscribeGeneration   Field = "transcribe_generation"
	FieldTMRotate               Field = "tm_rotate"
	FieldOriginPrevTranscribeID Field = "origin_prev_transcribe_id"
	FieldPeerPrevTranscribeID   Field = "peer_prev_transcribe_id"

	FieldUtteranceCount    Field = "utterance_count"
	FieldTranslateInChars  Field = "translate_in_chars"
	FieldTranslateOutChars Field = "translate_out_chars"
	FieldTTSChars          Field = "tts_chars"

	FieldTMStart  Field = "tm_start"
	FieldTMEnd    Field = "tm_end"
	FieldTMCreate Field = "tm_create"
	FieldTMUpdate Field = "tm_update"
	FieldTMDelete Field = "tm_delete"

	// filter only
	FieldDeleted Field = "deleted"
)
