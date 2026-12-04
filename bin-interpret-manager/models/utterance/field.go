package utterance

// Field represents the database field names of Utterance.
type Field string

const (
	FieldID         Field = "id"
	FieldCustomerID Field = "customer_id"

	FieldInterpretID    Field = "interpret_id"
	FieldSpeakerCallID  Field = "speaker_call_id"
	FieldListenerCallID Field = "listener_call_id"

	FieldSpeakerLanguage  Field = "speaker_language"
	FieldListenerLanguage Field = "listener_language"

	FieldSpeechText     Field = "speech_text"
	FieldTranslatedText Field = "translated_text"

	FieldTMSpeechStart  Field = "tm_speech_start"
	FieldTMSpeechEnd    Field = "tm_speech_end"
	FieldTMPlayStartEst Field = "tm_play_start_est"
	FieldLatencyMS      Field = "latency_ms"

	FieldTMCreate Field = "tm_create"
	FieldTMDelete Field = "tm_delete"

	// filter only
	FieldDeleted Field = "deleted"
)
