package interpret

// Field represents the database field names of Interpret.
type Field string

const (
	FieldID         Field = "id"
	FieldCustomerID Field = "customer_id"

	FieldActiveflowID Field = "activeflow_id"
	FieldConfbridgeID Field = "confbridge_id"
	FieldCallID       Field = "call_id"
	FieldPeerCallID   Field = "peer_call_id"

	FieldLanguage     Field = "language"
	FieldPeerLanguage Field = "peer_language"

	FieldKeepOriginalAudio Field = "keep_original_audio"
	FieldAttenuationDB     Field = "attenuation_db"

	FieldProvider    Field = "provider"
	FieldSTTProvider Field = "stt_provider"
	FieldPeerVoiceID Field = "peer_voice_id"
	FieldVoiceID     Field = "voice_id"
	FieldDirection   Field = "direction"

	FieldStatus       Field = "status"
	FieldEndReason    Field = "end_reason"
	FieldErrorMessage Field = "error_message"

	FieldTranscribeID  Field = "transcribe_id"
	FieldSpeakingID    Field = "speaking_id"
	FieldSpeakingPodID Field = "speaking_pod_id"

	FieldTranscribeGeneration Field = "transcribe_generation"
	FieldTMRotate             Field = "tm_rotate"
	FieldPrevTranscribeID     Field = "prev_transcribe_id"

	FieldInTranscribeID         Field = "in_transcribe_id"
	FieldInPrevTranscribeID     Field = "in_prev_transcribe_id"
	FieldInSpeakingID           Field = "in_speaking_id"
	FieldInSpeakingPodID        Field = "in_speaking_pod_id"
	FieldInTranscribeGeneration Field = "in_transcribe_generation"
	FieldInTMRotate             Field = "in_tm_rotate"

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
