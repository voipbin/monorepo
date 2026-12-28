package action

// SYNC NOTE: The OptionXxx structs below are the authoritative source for the
// option fields each flow action accepts. They are mirrored, for the AI agent's
// describe_action tool, by the hand-authored catalog in
// bin-ai-manager/pkg/actioncatalog/main.go.
//
// When you ADD / REMOVE / RENAME an option field here, update that catalog or
// the test TestActionCatalogFieldsMatchOptionStructs (in pkg/actioncatalog)
// will fail. When you change a field's TYPE or MEANING (e.g. add an enum value,
// reword a purpose), the reflection test does NOT catch it (it cannot read
// comments); update the catalog's human-readable Type/Description text by hand,
// and the user-facing docs in
// bin-api-manager/docsdev/source/flow_struct_action.rst.
//
// See also OptionStructByType in option_registry.go.

import (
	"encoding/json"
	commonaddress "monorepo/bin-common-handler/models/address"

	amaicall "monorepo/bin-ai-manager/models/aicall"
	amsummary "monorepo/bin-ai-manager/models/summary"
	ememail "monorepo/bin-email-manager/models/email"

	"github.com/gofrs/uuid"
)

// ConvertOption converts the option struct to map[string]any.
func ConvertOption(opt any) map[string]any {

	var res map[string]any
	tmp, err := json.Marshal(opt)
	if err != nil {
		return res
	}

	if errUnmarshal := json.Unmarshal(tmp, &res); errUnmarshal != nil {
		return res
	}

	return res
}

// ParseOption parses the option map to the target option struct.
func ParseOption(opt map[string]any, target any) error {
	tmp, err := json.Marshal(opt)
	if err != nil {
		return err
	}

	return json.Unmarshal(tmp, target)
}

// validAnonymousValues defines the set of valid values for the Anonymous option field.
var validAnonymousValues = map[string]bool{
	"":     true, // empty is valid (defaults to auto)
	"yes":  true,
	"no":   true,
	"auto": true,
}

// ValidateAnonymous checks if the given anonymous value is valid.
func ValidateAnonymous(anonymous string) bool {
	return validAnonymousValues[anonymous]
}

// OptionAISummary defines action ai_summary's option.
type OptionAISummary struct {
	OnEndFlowID   uuid.UUID               `json:"on_end_flow_id,omitempty" ref:"resource"` // flow id for the end of recording.
	ReferenceType amsummary.ReferenceType `json:"reference_type,omitempty"`
	ReferenceID   uuid.UUID               `json:"reference_id,omitempty" ref:"resource"`
	Language      string                  `json:"language,omitempty"`
}

// OptionAITalk defines action ai_talk's option.
type OptionAITalk struct {
	AIID           uuid.UUID               `json:"ai_id,omitempty" ref:"resource"` // Deprecated: use AssistanceType+AssistanceID. Kept for backward compatibility with existing flows.
	AssistanceType amaicall.AssistanceType `json:"assistance_type,omitempty"`      // "ai" or "team"
	AssistanceID   uuid.UUID               `json:"assistance_id,omitempty" ref:"resource"`
	Duration       int                     `json:"duration,omitempty"` // ai talk duration. seconds
}

// GetAssistanceTypeAndID returns the resolved assistance type and ID.
// If the new fields are set, use them. Otherwise fall back to AIID for backward compatibility.
func (o *OptionAITalk) GetAssistanceTypeAndID() (amaicall.AssistanceType, uuid.UUID) {
	if o.AssistanceType != "" {
		return o.AssistanceType, o.AssistanceID
	}
	return amaicall.AssistanceTypeAI, o.AIID
}

// OptionAITask defines action ai_task's option
type OptionAITask struct {
	AIID           uuid.UUID               `json:"ai_id,omitempty" ref:"resource"` // Deprecated: use AssistanceType+AssistanceID. Kept for backward compatibility with existing flows.
	AssistanceType amaicall.AssistanceType `json:"assistance_type,omitempty"`      // "ai" or "team"
	AssistanceID   uuid.UUID               `json:"assistance_id,omitempty" ref:"resource"`
}

// GetAssistanceTypeAndID returns the resolved assistance type and ID.
// If the new fields are set, use them. Otherwise fall back to AIID for backward compatibility.
func (o *OptionAITask) GetAssistanceTypeAndID() (amaicall.AssistanceType, uuid.UUID) {
	if o.AssistanceType != "" {
		return o.AssistanceType, o.AssistanceID
	}
	return amaicall.AssistanceTypeAI, o.AIID
}

// OptionAMD defines action amd's option.
type OptionAMD struct {
	MachineHandle OptionAMDMachineHandleType `json:"machine_handle,omitempty"` // hangup,continue if the machine answered a call
	Async         bool                       `json:"async,omitempty"`          // if it's false, the call flow will be stop until amd done.
}

// OptionAnswer defines action answer's option.
type OptionAnswer struct {
	// no option
}

// OptionBeep defines action beep's option.
type OptionBeep struct {
	// no option
}

// OptionBlock defines action block's option.
type OptionBlock struct {
	// no option
}

// OptionBranch defines action branch's option.
type OptionBranch struct {
	Variable        string               `json:"variable,omitempty"`
	DefaultTargetID uuid.UUID            `json:"default_target_id,omitempty" ref:"action"` // default id for the input dtmf does not match any of branch targets.
	TargetIDs       map[string]uuid.UUID `json:"target_ids,omitempty" ref:"action"`        // branch target ids.
}

// OptionCall defines action call's option.
type OptionCall struct {
	Source         *commonaddress.Address  `json:"source,omitempty" ref:"address"`
	Destinations   []commonaddress.Address `json:"destinations,omitempty" ref:"address"`
	FlowID         uuid.UUID               `json:"flow_id,omitempty" ref:"resource"`
	Actions        []Action                `json:"actions,omitempty"`
	Chained        bool                    `json:"chained,omitempty"`         // If it sets to true, the created calls will be hungup when the master call is hangup. Default false.
	EarlyExecution bool                    `json:"early_execution,omitempty"` // if it sets to true, the created call executes the flow(activeflow) before call answer.
	Anonymous      string                  `json:"anonymous,omitempty"`       // Tri-state: "yes", "no", "auto". Controls anonymous caller ID on outbound PSTN calls.
}

// OptionConfbridgeJoin defines action confbridge_join's option.
type OptionConfbridgeJoin struct {
	ConfbridgeID uuid.UUID `json:"confbridge_id,omitempty" ref:"resource"`
}

// OptionConditionCallDigits defines action condition_call_digits's option.
type OptionConditionCallDigits struct {
	Length int    `json:"length,omitempty"` // digit length for finish
	Key    string `json:"key,omitempty"`    // digit key for finish

	FalseTargetID uuid.UUID `json:"false_target_id,omitempty" ref:"action"` // target id for false case.
}

// OptionConditionCallStatus defines action condition_call_status's option.
type OptionConditionCallStatus struct {
	Status OptionConditionCallStatusStatus `json:"status,omitempty"` // call's status

	FalseTargetID uuid.UUID `json:"false_target_id,omitempty" ref:"action"` // target id for false case.
}

// OptionConditionDatetime defines action condition_datetime's option.
type OptionConditionDatetime struct {
	Condition OptionConditionCommonCondition `json:"condition,omitempty"`

	Minute   int   `json:"minute,omitempty"`   // 0 - 59
	Hour     int   `json:"hour,omitempty"`     // 0 - 23
	Day      int   `json:"day,omitempty"`      // 1 - 31
	Month    int   `json:"month,omitempty"`    // 1 - 12
	Weekdays []int `json:"weekdays,omitempty"` // Sunday: 0, Monday: 1, Tuesday: 2, Wednesday: 3, Thursday: 4, Friday: 5, Saturday: 6

	FalseTargetID uuid.UUID `json:"false_target_id,omitempty" ref:"action"` // target id for false case.
}

// OptionConditionVariable defines action condition_variable's option.
type OptionConditionVariable struct {
	Condition OptionConditionCommonCondition `json:"condition,omitempty"`

	Variable    string                           `json:"variable,omitempty"`   // variable name.
	ValueType   OptionConditionVariableValueType `json:"value_type,omitempty"` // value's type.
	ValueString string                           `json:"value_string,omitempty"`
	ValueNumber float32                          `json:"value_number,omitempty"`
	ValueLength int                              `json:"value_length,omitempty"`

	FalseTargetID uuid.UUID `json:"false_target_id,omitempty" ref:"action"` // target id for false case.
}

// OptionConferenceJoin defines action conference_join's option.
type OptionConferenceJoin struct {
	ConferenceID uuid.UUID `json:"conference_id,omitempty" ref:"resource"`
}

// OptionConnect defines action connect's optoin.
type OptionConnect struct {
	// source address.
	Source commonaddress.Address `json:"source,omitempty" ref:"address"`

	// target destination addresses.
	Destinations []commonaddress.Address `json:"destinations,omitempty" ref:"address"`

	// if it sets to true, the call will get early media from the destination.
	EarlyMedia bool `json:"early_media,omitempty"`

	// if it sets to true, the master call will try to the hangup the call with the same reason of the first of the destination calls.
	// this is valid only the first destination call hungup earlier than the master call.
	RelayReason bool `json:"relay_reason,omitempty"`

	// Tri-state: "yes", "no", "auto". Controls anonymous caller ID on outbound PSTN calls.
	// "yes" = always anonymous, "no" = never anonymous, "auto" = inherit from incoming Privacy header.
	Anonymous string `json:"anonymous,omitempty"`

	// Real-time voice interpretation of the connected call. Both languages empty: no interpretation.
	// A wrong value never fails the connect: the call is connected without the interpretation.
	// The origin side is the call that runs this connect, the peer side is the connected call.
	// One session sits on the origin call and interpret_speakers selects its direction:
	// both (default) is direction both, origin is direction out (the connected call hears the origin call
	// interpreted), peer is direction in (the origin call hears the connected call interpreted).
	InterpretOriginLanguage        string `json:"interpret_origin_language,omitempty"`         // BCP47 language spoken on the call that runs the connect. en-US
	InterpretPeerLanguage          string `json:"interpret_peer_language,omitempty"`           // BCP47 language spoken on the connected call. es-ES
	InterpretKeepOriginalAudio     bool   `json:"interpret_keep_original_audio,omitempty"`     // true keeps the original voice audible but attenuated. default: silenced
	InterpretOriginalAttenuationDB int    `json:"interpret_original_attenuation_db,omitempty"` // attenuation of the original voice in dB, 6..40, used with keep_original_audio. default: 12
	InterpretProvider              string `json:"interpret_provider,omitempty"`                // TTS provider with realtime streaming (elevenlabs/gcp/aws/piper). default: the platform default, piper for an en or es listener without a voice
	InterpretSTTProvider           string `json:"interpret_stt_provider,omitempty"`            // STT provider of the interpreted calls (gcp/aws/moonshine). default: the platform default order
	InterpretOriginVoiceID         string `json:"interpret_origin_voice_id,omitempty"`         // voice the call that runs the connect hears. used by speakers both and peer
	InterpretPeerVoiceID           string `json:"interpret_peer_voice_id,omitempty"`           // voice the connected call hears. used by speakers both and origin
	InterpretSpeakers              string `json:"interpret_speakers,omitempty"`                // direction of the session on the call that runs the connect: both (default), origin (out) or peer (in). an unknown value is a start failure
}

// list of interpret_speakers values of the connect option
const (
	InterpretSpeakersBoth   = "both"
	InterpretSpeakersOrigin = "origin"
	InterpretSpeakersPeer   = "peer"
)

// OptionInterpretStart defines action TypeInterpretStart's option.
// It starts the interpretation of the call of the activeflow, which must be joined to a two party connect.
// Only that call is interpreted.
type OptionInterpretStart struct {
	Language              string `json:"language,omitempty"`                // BCP47 language spoken on the call of the activeflow. en-US
	PeerLanguage          string `json:"peer_language,omitempty"`           // BCP47 language the other party hears. es-ES
	KeepOriginalAudio     bool   `json:"keep_original_audio,omitempty"`     // true keeps the original voice audible but attenuated. default: silenced
	OriginalAttenuationDB int    `json:"original_attenuation_db,omitempty"` // attenuation of the original voice in dB, 6..40, used with keep_original_audio. default: 12
	Provider              string `json:"provider,omitempty"`                // TTS provider with realtime streaming (elevenlabs/gcp/aws/piper). default: the platform default, piper for an en or es listener without a voice
	STTProvider           string `json:"stt_provider,omitempty"`            // STT provider of the interpreted call (gcp/aws/moonshine). default: the platform default order
	PeerVoiceID           string `json:"peer_voice_id,omitempty"`           // voice the other party hears. used by direction out and both
	Direction             string `json:"direction,omitempty"`               // in (the call of the activeflow hears the other party interpreted), out (the other party hears the call interpreted) or both. default: out
	VoiceID               string `json:"voice_id,omitempty"`                // voice the call of the activeflow hears. used by direction in and both
}

// OptionInterpretStop defines action TypeInterpretStop's option.
type OptionInterpretStop struct {
	// no option
}

// OptionCaseCreate defines action case_create's option.
// ReferenceID is intentionally NOT a field here: it is not a user-supplied
// value. It is the actual VoIPBin-internal id of the resource that
// Activeflow.ReferenceType points at (e.g. the call id or conversation id),
// and is auto-derived from the activeflow at execution time in
// actionHandleCaseCreate. See design VOIP-1243 §2/§6.6 (corrected).
type OptionCaseCreate struct {
	Name   string `json:"name,omitempty"`
	Detail string `json:"detail,omitempty"`
	Note   string `json:"note,omitempty"`
	Sync   bool   `json:"sync,omitempty"` // matches conversation_send/email_send's sync/async toggle
}

// OptionConversationSend defines action conversation_send's optoin.
type OptionConversationSend struct {
	ConversationID uuid.UUID `json:"conversation_id,omitempty" ref:"resource"` // conversation's id.
	Text           string    `json:"text,omitempty"`                           // message text.
	Sync           bool      `json:"sync,omitempty"`
}

// OptionPoppyAuthorizationRequest defines action poppy_authorization_request's option.
type OptionPoppyAuthorizationRequest struct {
	Scope string `json:"scope,omitempty"` // space separated names of the scopes the user is asked to sign in with.
}

// OptionDigitsReceive defines action dtmf_receive's option.
type OptionDigitsReceive struct {
	Duration int    `json:"duration,omitempty"` // dtmf receiving duration. ms
	Key      string `json:"key,omitempty"`      // If set, determines which DTMF triggers the next step. The end key is part of the resulting variable (for example "123#"). If not set, no key will trigger the next step.
	Length   int    `json:"length,omitempty"`   // An optional limit to the number of DTMF events that should be gathered before continuing to the next step.
}

// OptionDigitsSend defines action dtmf_send's option.
type OptionDigitsSend struct {
	Digits   string `json:"digits,omitempty"`   // Keys to send. Allowed set of characters: 0-9, A-D, #, *; with a maximum of 100 keys.
	Duration int    `json:"duration,omitempty"` // Duration of DTMF tone per key in milliseconds. Allowed values: Between 100 and 1000.
	Interval int    `json:"interval,omitempty"` // Interval between sending keys in milliseconds. Allowed values: Between 0 and 5000.
}

// OptionEcho struct
type OptionEcho struct {
	Duration int `json:"duration,omitempty"`
}

// OptionEmailSend defines action email_send's option.
type OptionEmailSend struct {
	Destinations []commonaddress.Address `json:"destinations,omitempty" ref:"address"`
	Subject      string                  `json:"subject,omitempty"`
	Content      string                  `json:"content,omitempty"`
	Attachments  []ememail.Attachment    `json:"attachments,omitempty"`
}

// OptionEmpty defines action empty's option.
type OptionEmpty struct {
}

// OptionExternalMediaStart defines action OptionExternalMediaStart's option.
type OptionExternalMediaStart struct {
	ExternalHost    string `json:"external_host,omitempty"`    // external media target host address
	Encapsulation   string `json:"encapsulation,omitempty"`    // encapsulation. default: rtp
	Transport       string `json:"transport,omitempty"`        // transport. default: udp
	TransportData   string `json:"transport_data,omitempty"`   // transport-specific data
	ConnectionType  string `json:"connection_type,omitempty"`  // connection type. default: client
	Format          string `json:"format,omitempty"`           // format default: ulaw
	DirectionListen string `json:"direction_listen,omitempty"` // direction. default: ""
	DirectionSpeak  string `json:"direction_speak,omitempty"`  // direction. default: ""
	Data            string `json:"data,omitempty"`             // data
}

// OptionExternalMediaStop defines action OptionExternalMediaStop's option
type OptionExternalMediaStop struct {
	// no option
}

// OptionMediaStreamStart defines action media_stream_start's option (VOIP-1750 push).
// Non-blocking: call-manager validates this option synchronously and returns to the Flow
// at once; the customer dial and the Asterisk external media setup run in the background.
type OptionMediaStreamStart struct {
	URL             string `json:"url"`                        // customer push target, wss:// only
	MediaMode       string `json:"media_mode,omitempty"`       // json (default) or binary
	DirectionListen string `json:"direction_listen,omitempty"` // none, in, out, both. default: in
	DirectionSpeak  string `json:"direction_speak,omitempty"`  // none, in, out, both. default: out
	Custom          string `json:"custom,omitempty"`           // echoed back in the "start" message, at most 256 bytes
}

// OptionFetch defines action fetch's option.
type OptionFetch struct {
	EventURL    string `json:"event_url,omitempty"`
	EventMethod string `json:"event_method,omitempty"`
}

// OptionFetchFlow defines action fetch_flow's option.
type OptionFetchFlow struct {
	FlowID uuid.UUID `json:"flow_id,omitempty" ref:"resource"`
}

// OptionGoto defines action goto's option
type OptionGoto struct {
	TargetID  uuid.UUID `json:"target_id,omitempty" ref:"action"` // target's action id in the flow array for go to.
	LoopCount int       `json:"loop_count,omitempty"`             // loop count.
}

// OptionHangup defines action hangup's option.
type OptionHangup struct {
	Reason      string    `json:"reason,omitempty"`                      // hangup reason code. See detail cmcall.HangupReason
	ReferenceID uuid.UUID `json:"reference_id,omitempty" ref:"resource"` // if it's set will hangup the call with the same reason of this referenced call id. This will overwrite the reason option.
}

// OptionMessageSend defines action message_send's option.
type OptionMessageSend struct {
	Source       *commonaddress.Address  `json:"source,omitempty" ref:"address"`
	Destinations []commonaddress.Address `json:"destinations,omitempty" ref:"address"`
	Text         string                  `json:"text,omitempty"`
	Medias       []uuid.UUID             `json:"medias,omitempty" ref:"resource"` // storage file ids (uploaded with type media). Not urls. When set, the message is sent as an mms.
}

// OptionPlay defines action play's option.
type OptionPlay struct {
	StreamURLs []string `json:"stream_urls,omitempty"` // stream url for media
}

// OptionQueueJoin defines action queue_join's option.
type OptionQueueJoin struct {
	QueueID uuid.UUID `json:"queue_id,omitempty" ref:"resource"` // queue's id.
}

// OptionRecordingStart defines action record's option.
type OptionRecordingStart struct {
	Format       string    `json:"format,omitempty"`                        // Format to encode audio in. wav, mp3, ogg
	EndOfSilence int       `json:"end_of_silence,omitempty"`                // Maximum duration of silence, in seconds. 0 for no limit.
	EndOfKey     string    `json:"end_of_key,omitempty"`                    // DTMF input to terminate recording. none, any, *, #
	Duration     int       `json:"duration,omitempty"`                      // Maximum duration of the recording, in seconds. 0 for no limit.
	BeepStart    bool      `json:"beep_start,omitempty"`                    // Play beep when recording begins.
	OnEndFlowID  uuid.UUID `json:"on_end_flow_id,omitempty" ref:"resource"` // flow id for the end of recording.
}

// OptionRecordingStop defines action record's option.
type OptionRecordingStop struct {
	// no option
}

// OptionSleep defines action sleep's option.
type OptionSleep struct {
	Duration int `json:"duration,omitempty"` // Sleep duration. Milliseconds.
}

// OptionSMSCodeIssue defines action sms_code_issue's option.
type OptionSMSCodeIssue struct {
	PhoneNumber string                 `json:"phone_number,omitempty"`         // destination phone number in E.164 format (+ and the country code). Digits may be separated by spaces or hyphens.
	Source      *commonaddress.Address `json:"source,omitempty" ref:"address"` // sender number. If it is not set, the default outgoing source number of the customer is used.
	Message     string                 `json:"message,omitempty"`              // optional message text. ${verify.code} is replaced by the code; without it the code is added to the end; empty sends the code only. Up to 300 characters after the substitution.
	CodeLength  int                    `json:"code_length,omitempty"`          // optional number of digits of the code, 4 to 8. Omitted or 0 is 6.
}

// OptionSMSCodeVerify defines action sms_code_verify's option.
type OptionSMSCodeVerify struct {
	Code string `json:"code,omitempty"` // the verification code that the visitor entered. It has the number of digits of the issued code.
}

// OptionVerificationCheck defines action verification_check's option.
type OptionVerificationCheck struct {
	PendingTargetID uuid.UUID `json:"pending_target_id,omitempty" ref:"action"` // action to go to when a code is waiting for the check or the conversation has failed. Required.
	NoneTargetID    uuid.UUID `json:"none_target_id,omitempty" ref:"action"`    // action to go to when the visitor is not verified, no code is waiting and the conversation has not failed. Required.
	Method          string    `json:"method,omitempty"`                         // verification that is checked: sms or email. Omitted or empty is sms.
}

// OptionVisitorVerification defines action visitor_verification's option. The contact of the visitor is not an
// option: the visitor always types it.
type OptionVisitorVerification struct {
	Method          string                            `json:"method,omitempty"`                         // sms or email. Required.
	Source          *commonaddress.Address            `json:"source,omitempty" ref:"address"`           // sms only: sender number. If it is not set, the default outgoing source number of the customer is used.
	Subject         string                            `json:"subject,omitempty"`                        // email only: subject of the email. ${verify.code} is replaced by the code. Up to 200 characters after the substitution.
	Message         string                            `json:"message,omitempty"`                        // text that is sent. ${verify.code} is replaced by the code; without it the code is added to the end. Up to 300 (sms) or 5000 (email) characters after the substitution.
	CodeLength      int                               `json:"code_length,omitempty"`                    // number of digits of the code, 4 to 8. Omitted or 0 is 6.
	MaxAttempts     int                               `json:"max_attempts,omitempty"`                   // wrong inputs accepted per code, 1 to 3. Omitted or 0 is 3.
	MaxRetries      *int                              `json:"max_retries,omitempty"`                    // sends again after the first send, 0 to 4. Omitted is 1, 0 is no send again.
	CodeTimeout     int                               `json:"code_timeout,omitempty"`                   // life of the code in seconds, 10 to 600. Omitted or 0 is 600.
	Prompts         *OptionVisitorVerificationPrompts `json:"prompts,omitempty"`                        // texts that are sent to the visitor. A key that is left out is the default text of the method, an empty string sends nothing.
	FailureTargetID uuid.UUID                         `json:"failure_target_id,omitempty" ref:"action"` // action to go to when the verification fails. Without it the failed text is sent and the run ends.
}

// OptionVisitorVerificationPrompts defines the prompts of action visitor_verification. nil is the default text, an
// empty string sends nothing in that case. waiting and no_resend are used by the method email only.
type OptionVisitorVerificationPrompts struct {
	AskContact     *string `json:"ask_contact,omitempty"`
	InvalidContact *string `json:"invalid_contact,omitempty"`
	CodeSent       *string `json:"code_sent,omitempty"`
	WrongCode      *string `json:"wrong_code,omitempty"`
	Waiting        *string `json:"waiting,omitempty"`
	NoResend       *string `json:"no_resend,omitempty"`
	Retry          *string `json:"retry,omitempty"`
	Verified       *string `json:"verified,omitempty"`
	Failed         *string `json:"failed,omitempty"`
}

// OptionEmailCollect defines action email_collect's option.
type OptionEmailCollect struct {
	Prompts *OptionEmailCollectPrompts `json:"prompts,omitempty"` // texts that are sent to the visitor. A key that is left out is the default text, an empty string sends nothing.
}

// OptionEmailCollectPrompts defines the prompts of action email_collect. nil is the default text, an empty string
// sends nothing in that case.
type OptionEmailCollectPrompts struct {
	AskEmail     *string `json:"ask_email,omitempty"`
	InvalidEmail *string `json:"invalid_email,omitempty"`
}

// OptionEmailVerification defines action email_verification's option.
type OptionEmailVerification struct {
	Email           string                          `json:"email,omitempty"`                          // destination address, one plain address. Variables are substituted, for example ${voipbin.collect.email}. Required.
	Subject         string                          `json:"subject,omitempty"`                        // subject of the email. ${verify.code} is replaced by the code. Up to 200 characters after the substitution.
	Message         string                          `json:"message,omitempty"`                        // plain text of the email. ${verify.code} is replaced by the code; without it the code is added to the end. Up to 5000 characters after the substitution.
	CodeLength      int                             `json:"code_length,omitempty"`                    // number of digits of the code, 4 to 8. Omitted or 0 is 6.
	MaxAttempts     int                             `json:"max_attempts,omitempty"`                   // wrong codes accepted per code, 1 to 3. Omitted or 0 is 3.
	MaxRetries      *int                            `json:"max_retries,omitempty"`                    // sends again after the first send, 0 to 4. Omitted is 1, 0 is no send again.
	CodeTimeout     int                             `json:"code_timeout,omitempty"`                   // life of the code in seconds, 10 to 600. Omitted or 0 is 600.
	Prompts         *OptionEmailVerificationPrompts `json:"prompts,omitempty"`                        // texts that are sent to the visitor. A key that is left out is the default text, an empty string sends nothing.
	FailureTargetID uuid.UUID                       `json:"failure_target_id,omitempty" ref:"action"` // action to go to when the verification fails. Without it the failed text is sent and the run ends.
}

// OptionEmailVerificationPrompts defines the prompts of action email_verification. nil is the default text, an empty
// string sends nothing in that case.
type OptionEmailVerificationPrompts struct {
	CodeSent  *string `json:"code_sent,omitempty"`
	WrongCode *string `json:"wrong_code,omitempty"`
	Waiting   *string `json:"waiting,omitempty"`
	NoResend  *string `json:"no_resend,omitempty"`
	Retry     *string `json:"retry,omitempty"`
	Verified  *string `json:"verified,omitempty"`
	Failed    *string `json:"failed,omitempty"`
}

// OptionPhoneNumberCollect defines action phone_number_collect's option.
type OptionPhoneNumberCollect struct {
	Prompts *OptionPhoneNumberCollectPrompts `json:"prompts,omitempty"` // texts that are sent to the visitor. A key that is left out is the default text, an empty string sends nothing.
}

// OptionPhoneNumberCollectPrompts defines the prompts of action phone_number_collect. nil is the default text, an
// empty string sends nothing in that case.
type OptionPhoneNumberCollectPrompts struct {
	AskPhone      *string `json:"ask_phone,omitempty"`
	InvalidNumber *string `json:"invalid_number,omitempty"`
}

// OptionSMSVerification defines action sms_verification's option.
type OptionSMSVerification struct {
	PhoneNumber     string                        `json:"phone_number,omitempty"`                   // destination phone number in E.164 format. Variables are substituted, for example ${voipbin.collect.phone_number}.
	Source          *commonaddress.Address        `json:"source,omitempty" ref:"address"`           // sender number. If it is not set, the default outgoing source number of the customer is used.
	Message         string                        `json:"message,omitempty"`                        // text of the SMS. ${verify.code} is replaced by the code; without it the code is added to the end. Up to 300 characters after the substitution.
	CodeLength      int                           `json:"code_length,omitempty"`                    // number of digits of the code, 4 to 8. Omitted or 0 is 6.
	MaxAttempts     int                           `json:"max_attempts,omitempty"`                   // wrong inputs accepted per code, 1 to 3. Omitted or 0 is 3.
	MaxRetries      int                           `json:"max_retries,omitempty"`                    // sends again after the first send, 0 to 4. Omitted or 0 is no send again.
	CodeTimeout     int                           `json:"code_timeout,omitempty"`                   // life of the code in seconds, 10 to 600. Omitted or 0 is 300.
	Prompts         *OptionSMSVerificationPrompts `json:"prompts,omitempty"`                        // texts that are sent to the visitor. A key that is left out is the default text, an empty string sends nothing.
	FailureTargetID uuid.UUID                     `json:"failure_target_id,omitempty" ref:"action"` // action to go to when the verification fails. Without it the failed text is sent and the run ends.
}

// OptionSMSVerificationPrompts defines the prompts of action sms_verification. nil is the default text, an
// empty string sends nothing in that case.
type OptionSMSVerificationPrompts struct {
	CodeSent  *string `json:"code_sent,omitempty"`
	WrongCode *string `json:"wrong_code,omitempty"`
	Retry     *string `json:"retry,omitempty"`
	Verified  *string `json:"verified,omitempty"`
	Failed    *string `json:"failed,omitempty"`
}

// OptionStreamEcho defines action stream_echo's option.
type OptionStreamEcho struct {
	Duration int `json:"duration,omitempty"`
}

// OptionTalk defines action talk's option.
type OptionTalk struct {
	Text         string                 `json:"text,omitempty"`          // the text to read(SSML format or plain text)
	Language     string                 `json:"language,omitempty"`      // IETF locale-name(ko-KR, en-US)
	Provider     string                 `json:"provider,omitempty"`      // tts provider(gcp/aws)
	VoiceID      string                 `json:"voice_id,omitempty"`      // provider-specific voice ID
	DigitsHandle OptionTalkDigitsHandle `json:"digits_handle,omitempty"` // define action when it receives the digits.
	Async        bool                   `json:"async,omitempty"`         // if true, the call flow continues immediately without waiting for talk to complete; if false, the call flow waits until talk is done.
}

// OptionTranscribeStart defines action TypeTranscribeStart's option.
type OptionTranscribeStart struct {
	Language    string    `json:"language,omitempty"`                      // BCP47 format. en-US
	OnEndFlowID uuid.UUID `json:"on_end_flow_id,omitempty" ref:"resource"` // flow id for the end of recording.
	Provider    string    `json:"provider,omitempty"`                      // transcribe provider(gcp/aws)
	Direction   string    `json:"direction,omitempty"`                     // in|out|both. default: both
}

// OptionTranscribeStop defines action TypeTranscribeStop's option.
type OptionTranscribeStop struct {
	// no option
}

// OptionTranscribeRecording defines action TypeTranscribeRecording's option.
type OptionTranscribeRecording struct {
	Language    string    `json:"language,omitempty"`                      // BCP47 format. en-US
	OnEndFlowID uuid.UUID `json:"on_end_flow_id,omitempty" ref:"resource"` // flow id for the end of recording.
	Provider    string    `json:"provider,omitempty"`                      // transcribe provider(gcp/aws)
	Direction   string    `json:"direction,omitempty"`                     // in|out|both. default: both
}

// OptionVariableSet defines action TypeVariableSet's option.
type OptionVariableSet struct {
	Key   string `json:"key,omitempty"`
	Value string `json:"value,omitempty"`
}

// OptionWebhookSend defines action TypeWebhookSend's option.
type OptionWebhookSend struct {
	Sync     bool   `json:"sync,omitempty"`
	URI      string `json:"uri,omitempty"`
	Method   string `json:"method,omitempty"`    // POST/GET/PUT/DELETE
	DataType string `json:"data_type,omitempty"` // application/json
	Data     string `json:"data,omitempty"`
}
