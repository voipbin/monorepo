package actioncatalog

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	fmaction "monorepo/bin-flow-manager/models/action"
)

// ErrUnknownActionType is returned by DescribeAction when the requested action
// type is not in the catalog. The error message echoes the received value and
// lists the valid types so an LLM can self-correct.
var ErrUnknownActionType = errors.New("unknown action type")

// ActionTypeEnum returns the JSON-schema enum of all flow action types, sourced
// from the authoritative flow-manager action.TypeListAll. Both the create_call
// "actions[].type" schema and the describe_action "action_type" schema use this
// so the two enums cannot drift from each other or from flow-manager.
func ActionTypeEnum() []string {
	out := make([]string, len(fmaction.TypeListAll))
	for i, t := range fmaction.TypeListAll {
		out[i] = string(t)
	}
	return out
}

// actionOptionField describes a single option field of a flow action, for the
// describe_action tool. Name MUST match the option struct's top-level json tag
// (verified by TestActionCatalogFieldsMatchOptionStructs); Type and Description
// are human-readable text condensed from option.go comments and the RST docs.
type actionOptionField struct {
	Name        string
	Type        string
	Required    bool
	Description string
}

// actionCatalogEntry describes one flow action type for the LLM.
type actionCatalogEntry struct {
	Type    fmaction.Type
	Summary string
	Options []actionOptionField
}

// actionCatalog is the authoritative hand-authored catalog: one entry per
// flow-manager action type. It is condensed from
// bin-flow-manager/models/action/option.go (field names + comments) and the
// user-facing bin-api-manager/docsdev/source/flow_struct_action.rst.
//
// DRIFT GUARDS:
//   - TestActionCatalogMatchesTypeListAll: one entry per action.TypeListAll
//     (no missing / extra / duplicate type).
//   - TestActionCatalogFieldsMatchOptionStructs: each entry's option field
//     Names equal the real option struct's top-level json fields (via
//     action.OptionStructByType). Field TYPE/Description text is NOT machine
//     checked; keep it in sync by hand when option.go changes.
var actionCatalog = []actionCatalogEntry{
	{Type: fmaction.TypeAMD, Summary: "Answering machine detection. It cannot branch on the result: with machine_handle hangup it ends the call when a machine answered, otherwise it only continues.", Options: []actionOptionField{
		{Name: "machine_handle", Type: "string (hangup|continue)", Required: false, Description: "What to do if a machine answered: \"hangup\" or \"continue\"."},
		{Name: "async", Type: "bool", Required: false, Description: "If false, the flow waits until AMD finishes before continuing."},
	}},
	{Type: fmaction.TypeAnswer, Summary: "Answer the incoming call.", Options: nil},
	{Type: fmaction.TypeAISummary, Summary: "Generate an AI summary of a reference (e.g. a recording or transcribe).", Options: []actionOptionField{
		{Name: "on_end_flow_id", Type: "uuid", Required: false, Description: "Flow id to run when the summary finishes."},
		{Name: "reference_type", Type: "string (call|conference|transcribe|recording)", Required: true, Description: "Type of the resource to summarize."},
		{Name: "reference_id", Type: "uuid", Required: true, Description: "Id of the resource to summarize."},
		{Name: "language", Type: "string", Required: false, Description: "Output language (IETF locale, e.g. en-US)."},
	}},
	{Type: fmaction.TypeAITalk, Summary: "Start an AI conversation on the call or in a chat conversation. Any other trigger (API, campaign) makes the flow stop with an error.", Options: []actionOptionField{
		{Name: "ai_id", Type: "uuid", Required: false, Description: "Deprecated; use assistance_type + assistance_id."},
		{Name: "assistance_type", Type: "string", Required: true, Description: "\"ai\" or \"team\"."},
		{Name: "assistance_id", Type: "uuid", Required: true, Description: "Id of the AI or team to converse with."},
		{Name: "duration", Type: "int (seconds)", Required: false, Description: "Maximum length of the AI talk on a phone call, in seconds. Left out, 0, or above 21600 (6 hours), it is 21600. When the time is up the AI talk ends like a normal end and the flow moves to the next action. Not applied to chat conversations."},
	}},
	{Type: fmaction.TypeAITask, Summary: "Run an AI task (non-conversational). It runs in flows that are not a phone call and is skipped on a call.", Options: []actionOptionField{
		{Name: "ai_id", Type: "uuid", Required: false, Description: "Deprecated; use assistance_type + assistance_id."},
		{Name: "assistance_type", Type: "string", Required: true, Description: "\"ai\" or \"team\"."},
		{Name: "assistance_id", Type: "uuid", Required: true, Description: "Id of the AI or team to run the task."},
	}},
	{Type: fmaction.TypeBeep, Summary: "Play a beep tone on the call.", Options: nil},
	{Type: fmaction.TypeBlock, Summary: "Internal grouping/block action.", Options: nil},
	{Type: fmaction.TypeBranch, Summary: "Branch the flow to different actions based on a variable / received DTMF.", Options: []actionOptionField{
		{Name: "variable", Type: "string", Required: false, Description: "Variable name to branch on, written bare (never ${name}: it would be replaced by the value and the lookup would use the value as a name). Defaults to received digits. The variable is cleared after the branch reads it, so a later node cannot read it again."},
		{Name: "default_target_id", Type: "uuid", Required: false, Description: "Action id to go to when no target matches. Left out, an unmatched value (including no input at all) stops the flow."},
		{Name: "target_ids", Type: "object (map of value -> action id)", Required: true, Description: "Map of matched value to the action id to jump to."},
	}},
	{Type: fmaction.TypeCaseCreate, Summary: "Create a new CRM case for the current call/conversation's contact. No-op if the reference type is not call/conversation, the peer is not CRM-eligible, or an open case already exists for the same customer (caller). In that last case nothing is created and name, detail and note are dropped without an error.", Options: []actionOptionField{
		{Name: "name", Type: "string", Required: false, Description: "Short case title."},
		{Name: "detail", Type: "string", Required: false, Description: "Longer free-text description of the issue."},
		{Name: "note", Type: "string", Required: false, Description: "An initial internal note for the agent (not shown to the customer)."},
		{Name: "sync", Type: "bool", Required: false, Description: "Not applied by the executor today: the action always waits for the result."},
	}},
	{Type: fmaction.TypeCall, Summary: "Originate one or more new outbound calls (each runs its own flow or actions).", Options: []actionOptionField{
		{Name: "source", Type: "address object {type,target,target_name}", Required: false, Description: "Source endpoint / caller id. type is one of tel, sip, extension, agent."},
		{Name: "destinations", Type: "array of address objects {type,target,target_name}", Required: true, Description: "Destinations to call. type is one of tel, sip, extension, agent. conference is not supported."},
		{Name: "flow_id", Type: "uuid", Required: false, Description: "Pre-built flow the new call runs (use flow_id OR actions)."},
		{Name: "actions", Type: "array of action objects", Required: false, Description: "Inline actions the new call runs (use flow_id OR actions)."},
		{Name: "chained", Type: "bool", Required: false, Description: "If true, the created calls hang up when the master call hangs up."},
		{Name: "early_execution", Type: "bool", Required: false, Description: "If true, the created call runs its flow before being answered."},
		{Name: "anonymous", Type: "string (yes|no|auto)", Required: false, Description: "Anonymous caller id on outbound PSTN."},
	}},
	{Type: fmaction.TypeConditionCallDigits, Summary: "Branch to a false target unless the call's received digits meet the condition.", Options: []actionOptionField{
		{Name: "length", Type: "int", Required: false, Description: "Passes when at least this many digits were received. Either length or key is enough (OR, not AND). With neither set the condition is always false."},
		{Name: "key", Type: "string", Required: false, Description: "Passes when the received digits contain this key. Either length or key is enough (OR, not AND)."},
		{Name: "false_target_id", Type: "uuid", Required: true, Description: "Action id to jump to when the condition is false."},
	}},
	{Type: fmaction.TypeConditionCallStatus, Summary: "Branch to a false target unless the call's status matches.", Options: []actionOptionField{
		{Name: "status", Type: "string (dialing|ringing|progressing|terminating|canceling|hangup)", Required: true, Description: "Call status to test for."},
		{Name: "false_target_id", Type: "uuid", Required: true, Description: "Action id to jump to when the condition is false."},
	}},
	{Type: fmaction.TypeConditionDatetime, Summary: "Branch to a false target unless the current date/time matches. The check runs in UTC. Each component given is compared on its own and all must hold, and the operator reads as: configured value <op> current value (so \">=\" with hour 9 is true until 09:xx UTC).", Options: []actionOptionField{
		{Name: "condition", Type: "string (==|!=|>|>=|<|<=)", Required: true, Description: "Comparison operator, applied as: configured value <op> current value, for every component given."},
		{Name: "minute", Type: "int (0-59, or -1 to ignore)", Required: false, Description: "Minute component in UTC. Left out it is compared as 0, so send -1 when the minute must not matter."},
		{Name: "hour", Type: "int (0-23, or -1 to ignore)", Required: false, Description: "Hour component in UTC. Left out it is compared as 0, so send -1 when the hour must not matter."},
		{Name: "day", Type: "int (1-31)", Required: false, Description: "Day of month in UTC. Left out or 0 it is ignored."},
		{Name: "month", Type: "int (1-12)", Required: false, Description: "Month in UTC. Left out or 0 it is ignored."},
		{Name: "weekdays", Type: "array of int (Sun=0..Sat=6)", Required: false, Description: "DO NOT SET. A weekdays list makes the flow fail when it runs (the executor turns its numbers into text and cannot read them back). If the user wants a weekday rule, say it cannot be built yet."},
		{Name: "false_target_id", Type: "uuid", Required: true, Description: "Action id to jump to when the condition is false."},
	}},
	{Type: fmaction.TypeConditionVariable, Summary: "Branch to a false target unless a flow variable matches the condition.", Options: []actionOptionField{
		{Name: "condition", Type: "string (==|!=|>|>=|<|<=)", Required: true, Description: "Comparison operator."},
		{Name: "variable", Type: "string", Required: true, Description: "The variable written as a reference, \"${name}\" (for example \"${voipbin.call.digits}\"). The reference is substituted before the compare. A bare name is compared as literal text, so it never matches the variable. Unlike branch, whose variable is the bare name."},
		{Name: "value_type", Type: "string (string|number|length)", Required: true, Description: "Type of the value to compare."},
		{Name: "value_string", Type: "string", Required: false, Description: "String value to compare against."},
		{Name: "value_number", Type: "number", Required: false, Description: "Numeric value to compare against."},
		{Name: "value_length", Type: "int", Required: false, Description: "Length value to compare against."},
		{Name: "false_target_id", Type: "uuid", Required: true, Description: "Action id to jump to when the condition is false."},
	}},
	{Type: fmaction.TypeConfbridgeJoin, Summary: "Join the call into a confbridge (advanced/internal).", Options: []actionOptionField{
		{Name: "confbridge_id", Type: "uuid", Required: true, Description: "Confbridge id to join."},
	}},
	{Type: fmaction.TypeConferenceJoin, Summary: "Join the call into a conference.", Options: []actionOptionField{
		{Name: "conference_id", Type: "uuid", Required: true, Description: "Conference id to join."},
	}},
	{Type: fmaction.TypeConnect, Summary: "Originate new call(s) and bridge them into the current call (transfer/connect).", Options: []actionOptionField{
		{Name: "source", Type: "address object {type,target,target_name}", Required: true, Description: "Caller id the new call is placed from. Use a phone number the customer owns (type tel). Without a usable one the connect fails and the flow stops."},
		{Name: "destinations", Type: "array of address objects {type,target,target_name}", Required: true, Description: "Endpoints to connect to. type is one of tel, sip, extension, agent. conference is not supported."},
		{Name: "early_media", Type: "bool", Required: false, Description: "If true, get early media from the destination."},
		{Name: "relay_reason", Type: "bool", Required: false, Description: "If true, hang up the master call with the destination's hangup reason."},
		{Name: "anonymous", Type: "string (yes|no|auto)", Required: false, Description: "Anonymous caller id on outbound PSTN."},
		{Name: "interpret_origin_language", Type: "string (BCP47)", Required: false, Description: "Real-time voice interpretation: language spoken on the call that runs this connect, for example en-US. Both interpret languages empty means no interpretation. A wrong value never fails the connect."},
		{Name: "interpret_speakers", Type: "string (both|origin|peer)", Required: false, Description: "Direction of the interpretation session on the call that runs this connect: both (default, each side hears the other interpreted), origin (the connected call hears the call that runs this connect interpreted) or peer (the call that runs this connect hears the connected call interpreted). One session is created on the call that runs this connect."},
		{Name: "interpret_peer_language", Type: "string (BCP47)", Required: false, Description: "Real-time voice interpretation: language spoken on the connected call, for example es-ES. It must differ from interpret_origin_language."},
		{Name: "interpret_keep_original_audio", Type: "bool", Required: false, Description: "If true, the original voice stays audible but attenuated. Default: the original voice is silenced."},
		{Name: "interpret_original_attenuation_db", Type: "int (dB)", Required: false, Description: "Attenuation of the original voice, 6 to 40. Used with interpret_keep_original_audio. Default 12."},
		{Name: "interpret_provider", Type: "string (elevenlabs|gcp|aws|piper)", Required: false, Description: "Text to speech provider for the interpreted voice. Default: the platform default. piper is a local provider for English and Spanish only."},
		{Name: "interpret_stt_provider", Type: "string (gcp|aws|moonshine)", Required: false, Description: "Speech to text provider for the interpreted calls. Default: the platform default order. moonshine is a local provider for English and Spanish only."},
		{Name: "interpret_origin_voice_id", Type: "string", Required: false, Description: "Voice that the call running the connect hears. Used with interpret_speakers both and peer, ignored with origin."},
		{Name: "interpret_peer_voice_id", Type: "string", Required: false, Description: "Voice that the connected call hears. Used with interpret_speakers both and origin, ignored with peer."},
	}},
	{Type: fmaction.TypeConversationSend, Summary: "Send a message into a conversation (chat/SNS).", Options: []actionOptionField{
		{Name: "conversation_id", Type: "uuid", Required: true, Description: "Conversation id to send into."},
		{Name: "text", Type: "string", Required: true, Description: "Message text."},
		{Name: "sync", Type: "bool", Required: false, Description: "Whether to send synchronously. A failed send is only logged and the flow continues either way."},
	}},
	{Type: fmaction.TypeDigitsReceive, Summary: "Receive DTMF digits from the caller.", Options: []actionOptionField{
		{Name: "duration", Type: "int (ms)", Required: true, Description: "How long to wait for digits, in milliseconds. Left out, the action does not wait and the flow moves on at once."},
		{Name: "key", Type: "string", Required: false, Description: "Finishing key characters; the first one received ends the input. The key is part of the resulting variable (for example \"123#\"), so a branch on it needs the key in its match values, or leave key unset and use length. If unset, no key finishes."},
		{Name: "length", Type: "int", Required: false, Description: "Max number of DTMF events to gather before continuing."},
	}},
	{Type: fmaction.TypeDigitsSend, Summary: "Send DTMF tones on the call.", Options: []actionOptionField{
		{Name: "digits", Type: "string", Required: true, Description: "Keys to send (0-9, A-D, #, *; max 100)."},
		{Name: "duration", Type: "int (ms)", Required: true, Description: "DTMF tone duration per key (100-1000). Always set it: the flow waits duration times the number of keys, and with 0 it moves on while the tones are still playing."},
		{Name: "interval", Type: "int (ms)", Required: true, Description: "Interval between keys (0-5000). Set it together with duration."},
	}},
	{Type: fmaction.TypeEcho, Summary: "Echo the caller's audio back to them.", Options: []actionOptionField{
		{Name: "duration", Type: "int", Required: false, Description: "Echo duration."},
	}},
	{Type: fmaction.TypeEmailSend, Summary: "Send an email.", Options: []actionOptionField{
		{Name: "destinations", Type: "array of address objects {type,target,target_name}", Required: true, Description: "Email recipients. type is email."},
		{Name: "subject", Type: "string", Required: true, Description: "Email subject."},
		{Name: "content", Type: "string", Required: true, Description: "Email body (HTML or plain text)."},
		{Name: "attachments", Type: "array of attachment objects {reference_type,reference_id}", Required: false, Description: "Optional attachments, at most 5 and at most 18 MiB in total. reference_type is recording (reference_id is a recording id) or file (reference_id is a storage file id of type talk, media or recording). Each must belong to the customer."},
	}},
	{Type: fmaction.TypeExternalMediaStart, Summary: "Start streaming external media (advanced/infra).", Options: []actionOptionField{
		{Name: "external_host", Type: "string", Required: true, Description: "External media target host address."},
		{Name: "encapsulation", Type: "string", Required: false, Description: "Encapsulation (default rtp)."},
		{Name: "transport", Type: "string", Required: false, Description: "Transport (default udp)."},
		{Name: "transport_data", Type: "string", Required: false, Description: "Transport-specific data."},
		{Name: "connection_type", Type: "string", Required: false, Description: "Connection type (default client)."},
		{Name: "format", Type: "string", Required: false, Description: "Audio format (default ulaw)."},
		{Name: "direction_listen", Type: "string", Required: false, Description: "Listen direction."},
		{Name: "direction_speak", Type: "string", Required: false, Description: "Speak direction."},
		{Name: "data", Type: "string", Required: false, Description: "Data."},
	}},
	{Type: fmaction.TypeExternalMediaStop, Summary: "Stop external media streaming (advanced/infra).", Options: nil},
	{Type: fmaction.TypeEmailCollect, Summary: "Check the message of the webchat visitor for one email address. A valid address is written to the variable voipbin.collect.email, the text of the visitor message is emptied and the flow goes on with the next node. A text with an @ that is not one plain address gets the invalid_email text, any other text gets the ask_email text, and the run ends until the visitor sends an address. It runs in webchat conversations only; elsewhere it sends nothing and ends the run. It is the second node of the email verification layout: put verification_check with method email before it and email_verification after it. In a new flow use visitor_verification instead of this layout.", Options: []actionOptionField{
		{Name: "prompts", Type: "object {ask_email, invalid_email}", Required: false, Description: "Texts sent to the visitor, each at most 300 characters. A key that is left out is the default English text; an empty string sends nothing in that step. The text of the visitor is empty in them."},
	}},
	{Type: fmaction.TypeEmailVerification, Summary: "Send a numeric code by email to the address of the option and check the code that the webchat visitor enters in the next messages. Every visitor message starts the flow again and the action handles one step of it and ends the run until the visitor is verified, then the flow goes on with the next node. Use it with verification_check (method = email) before it and email_collect between them: verification_check (next node = the main flow, pending_target_id = this node, none_target_id = email_collect), email_collect, this node (email = ${voipbin.collect.email}, next node = the main flow), then the main flow. With a code waiting only a code of 4 to 8 digits uses an attempt, and an email address sent again asks for a new code when a send is left. A new address replaces the old one only when the email option is exactly ${voipbin.collect.email}. A failure is final for the conversation: the flow goes to failure_target_id or the failed text is sent. It runs in webchat conversations only; elsewhere it is closed with verify.issue_reason not_supported. The result is in the variables verify.email_state, verify.email (the verified address), verify.issue_result, verify.issue_reason, verify.result and verify.remaining_attempts. Each sent code is a billed email. Use one verification method (SMS or email) per flow. In a new flow use visitor_verification instead of this layout.", Options: []actionOptionField{
		{Name: "email", Type: "string", Required: true, Description: "Address to send the code to, one plain address. Variables are substituted: use ${voipbin.collect.email}, which email_collect wrote."},
		{Name: "subject", Type: "string", Required: false, Description: "Subject of the email. ${verify.code} in it is replaced by the code. At most 200 characters after the substitution."},
		{Name: "message", Type: "string", Required: false, Description: "Plain text of the email. ${verify.code} in it is replaced by the code; without it the code is added to the end. At most 5000 characters after the substitution."},
		{Name: "code_length", Type: "int", Required: false, Description: "Number of digits of the code, 4 to 8. Left out, it is 6."},
		{Name: "max_attempts", Type: "int", Required: false, Description: "Codes that the visitor can try for one sent code, 1 to 3. Left out, it is 3. It can not be raised."},
		{Name: "max_retries", Type: "int", Required: false, Description: "How many times the code can be sent again after the first send, 0 to 4. Left out, it is 1. 0 is no send again; then also change the code_sent and waiting prompts, which offer one."},
		{Name: "code_timeout", Type: "int (seconds)", Required: false, Description: "How long the code can be used, 10 to 600. Left out, it is 600."},
		{Name: "prompts", Type: "object {code_sent, wrong_code, waiting, no_resend, retry, verified, failed}", Required: false, Description: "Texts sent to the visitor, each at most 300 characters. A key that is left out is the default English text; an empty string sends nothing in that step."},
		{Name: "failure_target_id", Type: "label of a node", Required: false, Description: "Node to go to when the verification fails. Can be left empty: the failed text is sent and the run ends."},
	}},
	{Type: fmaction.TypeFetch, Summary: "Fetch the next actions from an external HTTP endpoint.", Options: []actionOptionField{
		{Name: "event_url", Type: "string", Required: true, Description: "URL to fetch actions from."},
		{Name: "event_method", Type: "string", Required: false, Description: "HTTP method."},
	}},
	{Type: fmaction.TypeFetchFlow, Summary: "Fetch and run the actions of another flow.", Options: []actionOptionField{
		{Name: "flow_id", Type: "uuid", Required: true, Description: "Flow id whose actions to run."},
	}},
	{Type: fmaction.TypeGoto, Summary: "Jump to another action in the flow (optionally looping).", Options: []actionOptionField{
		{Name: "target_id", Type: "uuid", Required: true, Description: "Action id to jump to."},
		{Name: "loop_count", Type: "int", Required: false, Description: "Number of times to loop."},
	}},
	{Type: fmaction.TypeHangup, Summary: "Hang up the call.", Options: []actionOptionField{
		{Name: "reason", Type: "string (normal|failed|busy|cancel|timeout|noanswer|dialout|amd)", Required: false, Description: "Hangup reason code. Empty means normal."},
		{Name: "reference_id", Type: "uuid", Required: false, Description: "Hang up with the same reason as this referenced call id (overrides reason)."},
	}},
	{Type: fmaction.TypeInterpretStart, Summary: "Start real-time voice interpretation of the current call. With direction out (default) the call it is connected to hears the speech of the current call in peer_language, with direction in the current call hears the connected call in language, with direction both each side hears the other. It acts on the current call only. The current call must already be joined to a two party connect. A failure is only logged and the flow continues.", Options: []actionOptionField{
		{Name: "language", Type: "string (BCP47)", Required: true, Description: "Language spoken on the current call, for example en-US."},
		{Name: "peer_language", Type: "string (BCP47)", Required: true, Description: "Language spoken on the connected call, for example es-ES. It must differ from language."},
		{Name: "keep_original_audio", Type: "bool", Required: false, Description: "If true, the original voice stays audible but attenuated. Default: the original voice is silenced."},
		{Name: "original_attenuation_db", Type: "int (dB)", Required: false, Description: "Attenuation of the original voice, 6 to 40. Used with keep_original_audio. Default 12."},
		{Name: "provider", Type: "string (elevenlabs|gcp|aws|piper)", Required: false, Description: "Text to speech provider for the interpreted voice. Default: the platform default. piper is a local provider for English and Spanish only."},
		{Name: "stt_provider", Type: "string (gcp|aws|moonshine)", Required: false, Description: "Speech to text provider for the interpreted call. Default: the platform default order. moonshine is a local provider for English and Spanish only."},
		{Name: "peer_voice_id", Type: "string", Required: false, Description: "Voice that the connected call hears. Used with direction out and both."},
		{Name: "direction", Type: "string (in|out|both)", Required: false, Description: "Which speech is interpreted: out (default) the connected call hears the current call, in the current call hears the connected call, both for both sides."},
		{Name: "voice_id", Type: "string", Required: false, Description: "Voice that the current call hears. Used with direction in and both."},
	}},
	{Type: fmaction.TypeInterpretStop, Summary: "Stop the real-time voice interpretation of the current call. Nothing happens when there is none.", Options: []actionOptionField{}},
	{Type: fmaction.TypeMediaStreamStart, Summary: "Dial a customer-provided wss:// URL and relay the current call's audio with it (push media stream). Non-blocking: the flow continues immediately while the connection is set up in the background. Call only.", Options: []actionOptionField{
		{Name: "url", Type: "string (wss:// URL)", Required: true, Description: "Customer websocket endpoint to push the call's audio to. Must use wss://. Use only a URL the user gave; never invent one."},
		{Name: "media_mode", Type: "string (json|binary)", Required: false, Description: "json: audio is a JSON \"media\" text message (base64). binary: audio is a raw binary frame; control stays JSON text. Default: json."},
		{Name: "direction_listen", Type: "string (none|in|out|both)", Required: false, Description: "Audio sent to the customer. Default: in (the remote party)."},
		{Name: "direction_speak", Type: "string (none|in|out|both)", Required: false, Description: "Audio accepted from the customer and injected into the call. Default: out."},
		{Name: "custom", Type: "string", Required: false, Description: "Opaque value echoed back to the customer in the stream's start message."},
	}},
	{Type: fmaction.TypeMessageSend, Summary: "Send an SMS text message, or an MMS when medias are given.", Options: []actionOptionField{
		{Name: "source", Type: "address object {type,target,target_name}", Required: true, Description: "Source phone number the message is sent from. type is tel. Required: the sender cannot work without it."},
		{Name: "destinations", Type: "array of address objects {type,target,target_name}", Required: true, Description: "Destination phone numbers. type is tel."},
		{Name: "text", Type: "string", Required: true, Description: "Message text."},
		{Name: "medias", Type: "array of uuid", Required: false, Description: "Storage file ids of uploaded files to attach, which sends an MMS. Always left empty in a draft: the user attaches files later. Never invent an id and never use a URL."},
	}},
	{Type: fmaction.TypeMute, Summary: "Mute audio on the call.", Options: nil},
	{Type: fmaction.TypePhoneNumberCollect, Summary: "Check the message of the webchat visitor for a phone number. A phone number (+ and the country code, spaces and hyphens allowed) is written to the variable voipbin.collect.phone_number in E.164 format, the text of the visitor message is emptied and the flow goes on with the next node. A text that looks like a phone number but can not be used gets the invalid_number text, any other text gets the ask_phone text, and the run ends until the visitor sends a number. It runs in webchat conversations only; elsewhere it sends nothing and ends the run. It is the second node of the SMS verification layout: put verification_check before it and sms_verification after it. In a new flow use visitor_verification instead of this layout.", Options: []actionOptionField{
		{Name: "prompts", Type: "object {ask_phone, invalid_number}", Required: false, Description: "Texts sent to the visitor, each at most 300 characters. A key that is left out is the default English text; an empty string sends nothing in that step. The text of the visitor is empty in them."},
	}},
	{Type: fmaction.TypePlay, Summary: "Play audio from one or more media URLs.", Options: []actionOptionField{
		{Name: "stream_urls", Type: "array of string", Required: true, Description: "Publicly reachable WAV or MP3 URLs, played in order. Use only URLs the user gave. Never invent one."},
	}},
	{Type: fmaction.TypePoppyAuthorizationRequest, Summary: "Ask the user of a Personal Agent (Poppy) conversation to sign in with scopes. Unless this message is already signed in with every named scope, it records an authorization event in the conversation. The flow goes on without waiting: send a message that asks the user to sign in as well. It writes the variable voipbin.poppy.authorization_granted (true when this message is already signed in with every named scope, else false); branch on it. Outside a Poppy conversation it only writes that variable.", Options: []actionOptionField{
		{Name: "scope", Type: "string", Required: true, Description: "Space separated names of the scopes: scopes of the Poppy sign-in settings, or voipbin:history. A name that is not offered records nothing."},
	}},
	{Type: fmaction.TypeQueueJoin, Summary: "Place the call into a queue. When the wait ends without an agent (timeout or kick) the flow continues with the next node.", Options: []actionOptionField{
		{Name: "queue_id", Type: "uuid", Required: true, Description: "Queue id to join."},
	}},
	{Type: fmaction.TypeRecordingStart, Summary: "Start recording the call. If it cannot start (already recording, no balance, call not answered yet) the flow still continues with no recording.", Options: []actionOptionField{
		{Name: "format", Type: "string (wav|mp3|ogg)", Required: true, Description: "Recording file format. There is no default."},
		{Name: "end_of_silence", Type: "int (seconds)", Required: false, Description: "Max silence duration; 0 for no limit."},
		{Name: "end_of_key", Type: "string", Required: false, Description: "DTMF input to terminate recording: none, any, *, #."},
		{Name: "duration", Type: "int (seconds)", Required: false, Description: "Max recording duration; 0 for no limit."},
		{Name: "beep_start", Type: "bool", Required: false, Description: "Not applied by the executor today: no beep is played."},
		{Name: "on_end_flow_id", Type: "uuid", Required: false, Description: "Flow id to run when recording ends."},
	}},
	{Type: fmaction.TypeRecordingStop, Summary: "Stop the current recording.", Options: nil},
	{Type: fmaction.TypeSMSCodeIssue, Summary: "Send a numeric verification code (6 digits unless code_length says otherwise) by SMS to a phone number that a webchat visitor entered, and keep it for the webchat conversation (5 minutes). It runs in webchat conversations only. It never stops the flow: the result is in the variables verify.issue_result (sent or failed), verify.issue_reason (invalid_number, rate_limited, daily_cap, already_verified, not_supported, source_required, source_not_owned, source_invalid, destination_not_allowed, send_rejected, message_too_long, invalid_code_length, internal), verify.state, verify.expire_at and verify.sender_note. Sent means message-manager accepted the SMS, not that the phone received it.", Options: []actionOptionField{
		{Name: "phone_number", Type: "string", Required: true, Description: "Destination phone number in E.164 format: + and the country code (for example +821012345678). Spaces and hyphens between digits are allowed. No other format is accepted (invalid_number)."},
		{Name: "source", Type: "address (tel)", Required: false, Description: "Sender number. Left out, the default outgoing source number of the customer is used."},
		{Name: "code_length", Type: "int", Required: false, Description: "Number of digits of the code, 4 to 8. Left out or 0, it is 6. Any other value is refused when the flow is saved. A shorter code is easier to guess (3 wrong tries are accepted per code), so use 6 or more unless the customer asks for less. sms_code_verify accepts the length that was issued."},
		{Name: "message", Type: "string", Required: false, Description: "Text of the SMS. ${verify.code} in it is replaced by the issued code (only this exact token, it is not a variable); without it the code is added to the end; empty sends the code alone. Other ${variable} tokens are substituted as usual. At most 300 characters after the substitution, otherwise nothing is sent and verify.issue_reason is message_too_long. Never put a variable that holds text of the visitor in it."},
	}},
	{Type: fmaction.TypeSMSCodeVerify, Summary: "Check the verification code that the webchat visitor entered against the code issued to the same conversation. At most 3 wrong codes are accepted, then the code is void. A code can be used once. The result is in the variables verify.result (success, mismatch, locked, expired, already_verified, none, invalid_format, not_supported, error), verify.remaining_attempts, verify.state and, on success, verify.phone_number. Branch on verify.result right after this action.", Options: []actionOptionField{
		{Name: "code", Type: "string", Required: true, Description: "The code that the visitor entered, the number of digits that sms_code_issue issued (6 by default). A text with another length is invalid_format and does not use an attempt."},
	}},
	{Type: fmaction.TypeSMSVerification, Summary: "Send a numeric code by SMS to the phone number of the option and check the code that the webchat visitor enters in the next messages. Every visitor message starts the flow again and the action handles one step of it and ends the run until the visitor is verified, then the flow goes on with the next node. Use it with verification_check before it and phone_number_collect between them: verification_check (next node = the main flow, pending_target_id = this node, none_target_id = phone_number_collect), phone_number_collect, this node (phone_number = ${voipbin.collect.phone_number}, next node = the main flow), then the main flow. With no code waiting it sends the code. With a code waiting every input is a check, and an input that is not the code (a question, the number sent again) is a wrong attempt. When the attempts of a code are used and a send is left (max_retries) the code is dropped and the visitor sends the number again; otherwise the verification fails. A code checked after code_timeout fails. A failure is final for the conversation: the flow goes to failure_target_id or the failed text is sent, and every later run of the action fails at once. It runs in webchat conversations only; elsewhere it is closed with verify.issue_reason not_supported and never lets an unverified visitor pass. Do not use it together with sms_code_issue or sms_code_verify in one flow. The result is in the variables verify.state, verify.phone_number (the verified number), verify.issue_result, verify.issue_reason (the reasons of sms_code_issue, retries_exhausted and code_expired), verify.result and verify.remaining_attempts. Each sent code is a billed SMS. In a new flow use visitor_verification instead of this layout.", Options: []actionOptionField{
		{Name: "phone_number", Type: "string", Required: true, Description: "Phone number to send the code to, in E.164 format with + and the country code. Variables are substituted: use ${voipbin.collect.phone_number}, which phone_number_collect wrote. A value that is not a phone number fails the verification with invalid_number."},
		{Name: "source", Type: "address (tel)", Required: false, Description: "Sender number. Left out, the default outgoing source number of the customer is used."},
		{Name: "message", Type: "string", Required: false, Description: "Text of the SMS. ${verify.code} in it is replaced by the issued code; without it the code is added to the end; empty sends the code alone. At most 300 characters after the substitution."},
		{Name: "code_length", Type: "int", Required: false, Description: "Number of digits of the code, 4 to 8. Left out, it is 6."},
		{Name: "max_attempts", Type: "int", Required: false, Description: "Inputs that one code accepts, 1 to 3. Left out, it is 3. It can not be raised."},
		{Name: "max_retries", Type: "int", Required: false, Description: "How many times the code can be sent again after the first send, 0 to 4. Left out, it is 0 (no send again). Set it only when the user asks for a resend. The system limit of 5 sends per conversation is not raised."},
		{Name: "code_timeout", Type: "int (seconds)", Required: false, Description: "How long the code can be used, 10 to 600. Left out, it is 300. A code checked later fails the verification."},
		{Name: "prompts", Type: "object {code_sent, wrong_code, retry, verified, failed}", Required: false, Description: "Texts sent to the visitor, each at most 300 characters. A key that is left out is the default English text; an empty string sends nothing in that step. ${verify.code} and the text of the visitor are empty in them."},
		{Name: "failure_target_id", Type: "label of a node", Required: false, Description: "Node to go to when the verification fails (the attempts and sends are used up, the code expired, rate limited, the send is refused). Can be left empty: the failed text is sent and the run ends."},
	}},
	{Type: fmaction.TypeSleep, Summary: "Pause the flow for a duration.", Options: []actionOptionField{
		{Name: "duration", Type: "int (ms)", Required: true, Description: "Sleep duration in milliseconds."},
	}},
	{Type: fmaction.TypeStop, Summary: "Stop the flow execution.", Options: nil},
	{Type: fmaction.TypeStreamEcho, Summary: "Stream-echo the caller's audio (advanced).", Options: []actionOptionField{
		{Name: "duration", Type: "int", Required: false, Description: "Echo duration."},
	}},
	{Type: fmaction.TypeTalk, Summary: "Speak text to the call using TTS (SSML or plain text).", Options: []actionOptionField{
		{Name: "text", Type: "string", Required: true, Description: "Text to read (SSML or plain text)."},
		{Name: "language", Type: "string", Required: true, Description: "IETF locale, e.g. ko-KR, en-US. Always set it: with no language and no voice_id speech synthesis can fail and the flow skips the message."},
		{Name: "provider", Type: "string", Required: false, Description: "TTS provider (gcp/aws)."},
		{Name: "voice_id", Type: "string", Required: false, Description: "Provider-specific voice ID."},
		{Name: "digits_handle", Type: "string (next or empty)", Required: false, Description: "What to do when DTMF digits are received during talk: \"next\" moves to the next action; empty does nothing."},
		{Name: "async", Type: "bool", Required: false, Description: "If true, the flow continues without waiting for talk to finish."},
	}},
	{Type: fmaction.TypeTranscribeStart, Summary: "Start live transcription of the call.", Options: []actionOptionField{
		{Name: "language", Type: "string", Required: false, Description: "BCP47 language, e.g. ko-KR. Left out it is en-US, so set it for any other language."},
		{Name: "on_end_flow_id", Type: "uuid", Required: false, Description: "Flow id to run when transcription ends."},
		{Name: "provider", Type: "string", Required: false, Description: "Transcribe provider (gcp/aws)."},
		{Name: "direction", Type: "string", Required: false, Description: "in|out|both (default both)."},
	}},
	{Type: fmaction.TypeTranscribeStop, Summary: "Stop live transcription.", Options: nil},
	{Type: fmaction.TypeTranscribeRecording, Summary: "Transcribe the finished, stored recordings of the current call. It cannot pick one recording and does nothing outside a phone call. A recording that is still running or was just stopped has no stored file yet, so nothing is transcribed and no error is raised: use transcribe_start for live transcription during the call. It only starts the transcriptions and does not wait, so the next actions do not have the transcripts yet.", Options: []actionOptionField{
		{Name: "language", Type: "string", Required: false, Description: "BCP47 language, e.g. ko-KR. Left out it is en-US, so set it for any other language."},
		{Name: "on_end_flow_id", Type: "uuid", Required: false, Description: "Flow id to run when transcription ends."},
		{Name: "provider", Type: "string", Required: false, Description: "Not applied by the executor today: the default provider is used."},
		{Name: "direction", Type: "string", Required: false, Description: "Not applied by the executor today: both directions are always transcribed."},
	}},
	{Type: fmaction.TypeVariableSet, Summary: "Set a flow variable.", Options: []actionOptionField{
		{Name: "key", Type: "string", Required: true, Description: "Variable name."},
		{Name: "value", Type: "string", Required: true, Description: "Variable value."},
	}},
	{Type: fmaction.TypeVerificationCheck, Summary: "Branch by the stored verification state of the webchat conversation: SMS by default, email with method email. It sends nothing. A verified visitor goes on with the next node (set the next node to the first node of the main flow). A visitor with a code waiting (also an expired one), and a conversation whose verification failed, goes to pending_target_id, the node that verifies (sms_verification, or email_verification with method email; a failed conversation fails there at once, so nothing is asked again). Any other visitor, and a conversation that is not webchat, goes to none_target_id, the node that collects (phone_number_collect, or email_collect with method email). It is the first node of the verification layout: every visitor message starts the flow again from the first node. In a new flow use visitor_verification instead of this layout.", Options: []actionOptionField{
		{Name: "method", Type: "string (sms|email)", Required: false, Description: "Verification to check. Left out, it is sms. Set email in a flow that uses email_verification."},
		{Name: "pending_target_id", Type: "label of a node", Required: true, Description: "Node to go to when a code is waiting or the verification failed: the sms_verification node, or email_verification for method email."},
		{Name: "none_target_id", Type: "label of a node", Required: true, Description: "Node to go to when the visitor is not verified, no code is waiting and the verification did not fail: the phone_number_collect node, or email_collect for method email."},
	}},
	{Type: fmaction.TypeVisitorVerification, Summary: "Verify the webchat visitor by a code sent by SMS or email, with this one node. Use it for every new webchat verification instead of verification_check, phone_number_collect, email_collect, sms_verification and email_verification. Put it first, and the main flow after it; when failure_target_id is used, put a stop between the main flow and the failure flow. It asks for the phone number or the email address, sends the code and checks it, one step per visitor message. The message that verifies the visitor gets the verified text and ends the run; the main flow runs from the next message on. Do not ask for the contact with other nodes. A failure is final for the conversation: the flow goes to failure_target_id or the failed text is sent. With sms every text is an attempt while a code waits and an expired code fails; with email only a code uses an attempt and the address can be sent again for a new code. It runs in webchat conversations only; elsewhere it is closed with verify.issue_reason not_supported. The result is in the variables verify.state and verify.phone_number (sms) or verify.email_state and verify.email (email), verify.issue_result, verify.issue_reason, verify.result and verify.remaining_attempts. Each sent code is a billed SMS or email. Do not combine it with a verification that pins the phone number or email address.", Options: []actionOptionField{
		{Name: "method", Type: "string (sms|email)", Required: true, Description: "How the code is sent."},
		{Name: "source", Type: "address object {type, target}", Required: false, Description: "sms only. Sender number of the SMS, a normal, active number of the customer in E.164 format. Left out, the default outgoing number of the customer is used."},
		{Name: "subject", Type: "string", Required: false, Description: "email only. Subject of the email. ${verify.code} in it is replaced by the code. At most 200 characters after the substitution."},
		{Name: "message", Type: "string", Required: false, Description: "Text that carries the code. ${verify.code} in it is replaced by the code; without it the code is added to the end. At most 300 characters for sms and 5000 for email after the substitution."},
		{Name: "code_length", Type: "int", Required: false, Description: "Number of digits of the code, 4 to 8. Left out, it is 6."},
		{Name: "max_attempts", Type: "int", Required: false, Description: "Inputs that the visitor can try for one code, 1 to 3. Left out, it is 3. It can not be raised."},
		{Name: "max_retries", Type: "int", Required: false, Description: "How many times the code can be sent again after the first send, 0 to 4. Left out, it is 1. 0 is no send again."},
		{Name: "code_timeout", Type: "int (seconds)", Required: false, Description: "How long the code can be used, 10 to 600. Left out, it is 600."},
		{Name: "prompts", Type: "object {ask_contact, invalid_contact, code_sent, wrong_code, waiting, no_resend, retry, verified, failed}", Required: false, Description: "Texts sent to the visitor, each at most 300 characters. A key that is left out is the default English text; an empty string sends nothing in that step. waiting and no_resend are used by email only."},
		{Name: "failure_target_id", Type: "label of a node", Required: false, Description: "Node to go to when the verification fails. Can be left empty: the failed text is sent and the run ends."},
	}},
	{Type: fmaction.TypeWebhookSend, Summary: "Send an HTTP webhook request.", Options: []actionOptionField{
		{Name: "sync", Type: "bool", Required: false, Description: "Whether to wait until the request is queued. Only public http(s) URLs work: an internal or private address is refused without any error in the flow. The flow never waits for the remote server's answer and cannot use it."},
		{Name: "uri", Type: "string", Required: true, Description: "Target URL."},
		{Name: "method", Type: "string (POST|GET|PUT|DELETE)", Required: false, Description: "HTTP method. Empty means GET."},
		{Name: "data_type", Type: "string", Required: false, Description: "Content type. Set application/json for a JSON body: left empty, no Content-Type header is sent."},
		{Name: "data", Type: "string", Required: true, Description: "Request body as JSON text, for example {\"event\":\"done\"}. It must be valid JSON: an empty or plain-text body is rejected and nothing is sent."},
	}},
}

// catalogByType is the O(1) lookup map, built once at package load from
// actionCatalog. Duplicate Types would be a programming error; the build panics
// so they are caught at startup (and by TestActionCatalogMatchesTypeListAll).
var catalogByType = buildCatalogByType()

func buildCatalogByType() map[fmaction.Type]actionCatalogEntry {
	m := make(map[fmaction.Type]actionCatalogEntry, len(actionCatalog))
	for _, e := range actionCatalog {
		if _, dup := m[e.Type]; dup {
			panic(fmt.Sprintf("duplicate action catalog entry for type %s", e.Type))
		}
		m[e.Type] = e
	}
	return m
}

// renderActionCatalogEntry renders a catalog entry to the compact readable text
// returned by describe_action. This format is a load-bearing contract consumed
// by the LLM; it is pinned by a golden test.
func renderActionCatalogEntry(e actionCatalogEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "action: %s\n", e.Type)
	fmt.Fprintf(&b, "summary: %s\n", e.Summary)
	if len(e.Options) == 0 {
		b.WriteString("options: this action takes no options.")
		return b.String()
	}
	b.WriteString("options:\n")
	lines := make([]string, 0, len(e.Options))
	for _, o := range e.Options {
		req := "optional"
		if o.Required {
			req = "required"
		}
		lines = append(lines, fmt.Sprintf("  - %s (%s, %s): %s", o.Name, o.Type, req, o.Description))
	}
	b.WriteString(strings.Join(lines, "\n"))
	return b.String()
}

// sortedActionTypeList returns the action types as a sorted, comma-joined string
// for use in error messages (so a wrong action_type self-corrects).
func sortedActionTypeList() string {
	out := ActionTypeEnum()
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// RequiredFields returns the set of option field json-names marked Required
// for the given action type. It is the single source of truth the Flow AI
// Builder's graph validator (bin-ai-manager/pkg/builderhandler) reads for its
// `missing_required` check (VOIP-1573 design doc §2.3). The builder does not
// define its own "required" tag, to avoid a second source of truth that can
// drift from this catalog. An unknown type returns a non-nil empty map.
func RequiredFields(actionType fmaction.Type) map[string]bool {
	entry, ok := catalogByType[actionType]
	out := make(map[string]bool, len(entry.Options))
	if !ok {
		return out
	}
	for _, o := range entry.Options {
		if o.Required {
			out[o.Name] = true
		}
	}
	return out
}

// DescribeAction returns the rendered option-field description for a flow action
// type. On an unknown/empty type it returns an error wrapping ErrUnknownActionType
// whose message echoes the received value and lists the valid types so the LLM
// can self-correct. This is a pure, customer-agnostic, read-only lookup.
func DescribeAction(actionType string) (string, error) {
	if actionType == "" {
		return "", fmt.Errorf("%w: action_type is required. valid types: %s", ErrUnknownActionType, sortedActionTypeList())
	}
	entry, ok := catalogByType[fmaction.Type(actionType)]
	if !ok {
		return "", fmt.Errorf("%w: %q. valid types: %s", ErrUnknownActionType, actionType, sortedActionTypeList())
	}
	return renderActionCatalogEntry(entry), nil
}
