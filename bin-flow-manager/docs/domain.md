# Domain: bin-flow-manager

## Domain Entities

### Flow

A named template for call behavior — an ordered sequence of Actions that defines what should happen during a call (answer, play TTS, collect digits, transfer, hang up, etc.). Flows are authored at design time and stored in the database; they are not executed directly.

Key fields: `customer_id`, `name`, `actions` (ordered list), `direct_hash` (for direct execution without API auth).

### Action

An atomic step within a Flow. Each action specifies a `type` (the operation to perform) and an `option` map (type-specific configuration). Actions are executed in sequence during activeflow execution; branching is handled by setting the next action ID or by pushing a new action stack.

Common action types: `answer`, `hangup`, `play`, `talk`, `digits_receive`, `condition_call_digits`, `condition_variable`, `branch`, `queue_join`, `conference_join`, `connect`, `sleep`, `ai_talk`, `recording_start`, `transcribe_start`, `interpret_start`, `interpret_stop`, `media_stream_start` (push media stream to a customer `wss://` URL, non-blocking; options `url`, `media_mode`, `direction_listen`, `direction_speak`, `custom`).

Interpretation options (one session is one call and has a direction: `in` the call hears the other party interpreted, `out` the other party hears the call interpreted, `both`):
- `interpret_start` options: `language` (spoken on the call of the activeflow), `peer_language` (what the other party hears), `keep_original_audio`, `original_attenuation_db`, `provider`, `stt_provider`, `peer_voice_id` (voice the other party hears, used by `out` and `both`), `direction` (`in`, `out` or `both`, default `out`) and `voice_id` (voice the call of the activeflow hears, used by `in` and `both`). It acts on the call of the activeflow only; `interpret_stop` stops the session of that call only. The action compares the `direction` of the returned row with the requested one (an empty value counts as `out`); on a mismatch (an interpret-manager that ignores `direction`) it stops that row and the action fails.
- `connect` always creates its legs with `connect=true`: the call running the action waits in the confbridge, and call-manager releases it (the next action runs) as soon as no leg can answer anymore.
- `connect` options `interpret_origin_language`, `interpret_peer_language`, `interpret_keep_original_audio`, `interpret_original_attenuation_db`, `interpret_provider`, `interpret_stt_provider`, `interpret_origin_voice_id`, `interpret_peer_voice_id` and `interpret_speakers` (`both` default, `origin`, `peer`; an unknown value is a start failure). The connect creates one session on the origin call (the call running the connect) through `InterpretV1InterpretCreateForConfbridge` with origin options only (peer options nil), `Language = interpret_origin_language` and `PeerLanguage = interpret_peer_language`. `interpret_speakers` selects the direction and the voices sent (interpret-manager rejects a voice that the direction does not use): `both` is direction `both` with `VoiceID = interpret_origin_voice_id` and `PeerVoiceID = interpret_peer_voice_id`; `origin` is direction `out` with `PeerVoiceID = interpret_peer_voice_id` only; `peer` is direction `in` (the origin call hears the connected call interpreted) with `VoiceID = interpret_origin_voice_id` only. Both languages empty: nothing is created. The creation runs in the background; when a returned row has another direction or call than requested (an interpret-manager that ignores `direction`), the connect logs it and stops the session of the confbridge.

### Activeflow

A live execution instance of a Flow attached to a specific call (or other resource). Tracks the current position in the action sequence, execution stack (for nested/branching flows), and runtime variables.

Key fields: `reference_id` (the call/resource UUID), `flow_id`, `current_action`, `stack_map` (nested execution stacks), `status`, and the optional per-activeflow `webhook_uri` / `webhook_method`.

Statuses: `running`, `ended`. A failed activeflow is also `ended`.

**Per-activeflow webhook (`webhook_uri` / `webhook_method`)**: an activeflow may carry its own additional webhook destination, set at creation time and IMMUTABLE thereafter (the update path rejects changes). These values are the customer's OWN data and are documented response fields: they are persisted on the activeflow, returned on `GET /activeflows`, and INCLUDED in the `WebhookMessage` / `ConvertWebhookMessage` lifecycle payload (`ConvertWebhookMessage()` powers both the REST response and the lifecycle event, so the fields are kept consistent across both). They are delivered only to the customer's OWN webhook endpoint, so this is not a cross-tenant leak. NOTE: because the `webhook_uri` is echoed in the activeflow lifecycle webhook payloads delivered to the customer-level endpoint, customers MUST NOT embed secrets or tokens in the `webhook_uri` query string.

### Stack

The activeflow execution uses a stack structure to support nested flows and branching. When a flow calls a sub-flow or branches, a new stack frame is pushed. When the sub-flow completes, the frame is popped and execution returns to the parent context.

### Variable

Named values scoped to an activeflow instance. Variables are set by flow actions (e.g., `digits_receive` results, `variable_set`) and substituted into subsequent action options using `${variable_name}` syntax.

## Key Business Rules

1. **Flows are templates; activeflows are instances**: Modifying a flow template does not affect already-running activeflows. Each activeflow captures its action sequence at creation time.

2. **Action execution is sequential with stack-based branching**: Actions execute in order. Branching (e.g., a `branch` or `condition_variable` action) works by setting `forward_action_id` or pushing a new action stack. The `next` endpoint advances execution to the next action in the current stack frame.

3. **Variable substitution is late-bound**: Variable tokens (`${var_name}`) in action parameters are resolved at execution time, not at flow design time. This allows dynamic values (caller input, API responses) to be injected into later actions.

4. **Activeflows stop on terminal actions or explicit stop**: Execution halts when a terminal action (e.g., `hangup`) is reached, when `stop` is called externally (e.g., by call-manager when the call hangs up), or when an error occurs.

5. **Stack push enables sub-flow execution**: The `push_actions` endpoint inserts a new action stack frame, allowing a set of actions (e.g., a queue wait sequence) to be injected mid-flow and then return to the original flow when complete.

6. **Direct hash enables direct SIP calls**: Flows have a `direct_hash` field; call-manager runs the flow for an incoming SIP call to that hash. This hash can be regenerated via the `direct-hash-regenerate` endpoint.

7. **Customer deletion cascades to flows**: The service subscribes to `customer-manager` events. When a customer is deleted, all associated flows and activeflows are cleaned up.

8. **Action dispatch is service-specific**: The `activeflowhandler` runs each action type with an RPC to the appropriate downstream service (e.g., `queue_join` → `bin-queue-manager`, `ai_talk` → `bin-ai-manager`) or returns it to the caller that asked for the next action (e.g., `talk` and `play` for call-manager). The flow-manager is the central orchestrator of call behavior.

9. **A conversation does not wait at `ai_talk` when nothing follows it**: `ai_talk` normally pushes the actions that ai-manager returns (`block` for a conversation, `confbridge_join` for a call) and waits until the AI session is terminated. A conversation session is reused across messages, so its termination moves on only the activeflow of the latest message it handled. In an activeflow with the reference type `conversation`, when the next action is absent or is `stop` and the activeflow has no `on_complete_flow`, nothing is pushed and the activeflow ends right away. The AI session stays open. In every other case, also when the next action cannot be determined, it waits. Calls and `ai_task` are not affected.

## Queue stack

The stack that `queue_join` pushes is recognized by its `sleep` action whose id equals the stack id (the queuecall id); other stacks have random ids, so a flow author cannot create one (`pkg/activeflowhandler/queuestack.go`). Inside it and its sub stacks:

- **Execution limit**: these actions do not increase `execute_count` (limit 100): `answer`, `beep`, `branch`, `condition_call_digits`, `condition_call_status`, `condition_datetime`, `condition_variable`, `digits_receive`, `empty`, `fetch_flow`, `goto`, `play`, `sleep`, `talk`, `variable_set`. All other actions still count. If the wait flow nests sub stacks more than 100 deep (a flow that fetches itself), the listed actions count again. The limit of 1000 actions in one request is unchanged.
- **History**: `executed_actions` stops growing at 100 entries while in the queue stack, and sub stacks of earlier wait flow rounds are deleted on the next push.
- **Forward**: a pending forward that points at the action the call already executes is ignored, so `confbridge_join` is not run twice. A forced move to a queue stack action other than its `sleep` is sent with the target action id, so call-manager ignores it when the call is already there.
- **Stale requests**: when the current action id of a `next` request does not match, a call activeflow with a pending forward follows the forward. Without one, if the activeflow is in a queue stack or the requested id belongs to one, the request fails but the activeflow is **not** stopped. Otherwise the activeflow is stopped as before.
- **`service_exit`**: forwards to the action after the queue stack's return point and forces the call to take it. It returns `true` when the activeflow ended, does not exist, or has left the stack with no forward pending. The queue stacks stay in the stack map so that stale requests are recognized.

## State Machines

### Activeflow Lifecycle

```mermaid
stateDiagram-v2
    [*] --> running : activeflow created
    running --> running : next action / continue / execute
    running --> ended : last action done OR stop called OR action failure
    ended --> [*]
```

### message_send medias

The `message_send` action option has an optional `medias` list of storage file ids (uploaded with type `media`). Without it the action calls `MessageV1MessageSend`, and message-manager sends a text of one segment as an SMS and, when possible, a longer text as an MMS. With a non empty list it calls `MessageV1MessageSendMMS`; message-manager checks the owner and the limits of the files. URLs are not accepted, and variable substitution does not apply to the list.

### sms_code_issue and sms_code_verify

Webchat SMS verification actions. The design, limits and the key layout are in `docs/plans/VOIP-1807-webchat-sms-verification-design.md`.

- The state of a conversation is a redis hash `verify:state:<conversation_id>` (`none` is no key). Issue, check and cancel are lua scripts in `pkg/cachehandler/verification.go`, so concurrent messages of a conversation on any number of instances cannot both pass a check. `pkg/dbhandler/verification.go` hands the calls to the cache.
- The code length is the option `code_length` of `sms_code_issue` (4 to 8, omitted or 0 is 6; `docs/plans/VOIP-1807-sms-code-length-design.md`). `ValidateActions` refuses any other value (`INVALID_SMS_CODE_LENGTH`) when a flow is created or updated and when actions are pushed or added; the handler refuses it again at run time (`verify.issue_reason` is `invalid_code_length`, nothing is sent), for a flow that was saved before or actions that were fetched. No length is stored: the length of the stored code, which keeps its leading zeros, is the issued length, so a state of an older version is 6 digits. `sms_code_verify` sends a text of 4 to 8 digits to the check script, which answers `invalid_format` (no attempt used) when the length is not the issued one.
- The actions never return an error: every result is written to the `verify.*` variables and the activeflow continues.
- The SMS of `sms_code_issue`, `sms_verification`, `visitor_verification` (method `sms`) and the AI verification is sent with `MessageV1MessageSendRedacted`: message-manager stores, publishes and returns `[redacted]` instead of the text, so the code is not in the message record, the webhooks or the SMS conversation. A send that fails is not repeated with the ordinary send.
- `variableCreate` puts `verify.state` (and `verify.expire_at`, `verify.phone_number`) into the variables of every new activeflow that has a conversation reference. Injected or inherited `verify.*` keys are removed first.
- The sent text is the `message` option (`smsCodeBuildBody`): `${verify.code}` is replaced by the code, without it the code is added to the end, an empty message sends the code only. The placeholder is kept through the general variable substitution by `substituteActionOption` (`db.go` calls it) and is replaced inside the handler only, so the code is never in the option, the variables, the stored activeflow or the webhook. The text is limited to 300 UTF-16 code units (`message_too_long`). The code and the full phone number are never logged by these handlers and the phone number never is in a redis key. See `docs/plans/VOIP-1809-sms-code-issue-message-template-design.md`.

### Verification started by an AI

`pkg/activeflowhandler/verification_ai.go`. A call or a webchat conversation is verified with the stores, limits, send and attempt functions of the actions; the design is `bin-ai-manager/docs/plans/2026-12-29-voip-1876-ai-verification-design.md`.

- One input of a call is handled at a time (`verify:aiwait:<type>:<id>`, expires by itself). A pressed key does not renew the session, and the third typed number that cannot be used ends it. A verification request is never answered with 404.
- The session (`verify:ai:<type>:<id>`, 15 minutes) holds the method, the phase (`contact`, `code`, `done`) and the masked target. Pressed keys are kept in `verify:aidigits:<type>:<id>`, scored by the ARI event time, and a complete input is claimed by one lua script.
- The daily limit of the sends of a call is per customer; the SMS is sent redacted.
- Keys that begin with `verify.` are written by flow-manager only: the variable RPC refuses them, `variable_set` skips them and the initial variables drop them.
- Nothing of this path logs a message, a key, a code or a full phone number or email address.

### poppy_authorization_request

Option `scope` (space separated names, variables substituted). It writes `voipbin.poppy.authorization_granted` first (true only when the message of the activeflow is signed in with every named scope) and, when false and the reference is a conversation, asks conversation-manager to record an `authorization` event. The flow goes on also when no event can be recorded; only a failed variable write stops it. flow-manager masks the values of `voipbin.poppy.phone_number`, `voipbin.poppy.email` and `voipbin.poppy.history` in the variable maps it logs (`pkg/logredact`).

### email_collect, email_verification and verification_check with method email

The email counterpart of the three SMS actions, with a store of its own (`verifyemail:*`). The design and the contract are in `docs/plans/VOIP-1853-email-verification-design.md`; a Flow example is `docs/examples/email-verification-flow.json`. It differs from `sms_verification` in the resend rule: while a code waits only a code shape uses an attempt, an address sends a new code when a send is left (`max_retries`, default 1), and an expired code is not a failure while a send is left. The visitor can replace the address only when the option `email` is exactly `${voipbin.collect.email}`; the substitution step writes this as the option key `email_from_collect`. The address is read from the visitor message itself. Variables: `voipbin.collect.email`, `verify.email`, `verify.email_state`, `verify.email_expire_at`; `verify.state` and `verify.phone_number` stay SMS only.

### visitor_verification

One action for the verification of a webchat visitor, with the option `method` (`sms` or `email`). It holds the steps of `verification_check`, `phone_number_collect` or `email_collect`, and `sms_verification` or `email_verification`, and runs the functions of those actions with the visitor mark set on the run: the stores, limits, variables and counters are the same. The design and the contract are in `docs/plans/2026-12-29-VOIP-1871-visitor-verification-design.md`; Flow examples are `docs/examples/visitor-verification-sms-flow.json` and `visitor-verification-email-flow.json`.

Layout: `[visitor_verification(next_id = M, failure_target_id = F), M main flow, stop (only with F), F failure flow]`.

Differences from the three actions:

- Only a run that starts with a verified visitor goes on to the next action. The run that verifies the visitor, or finds that another message did, ends; the main flow runs from the next message on, with the text of that message unchanged.
- There is no option for the contact: the code goes to what the visitor types, never to a stored address.
- `max_retries` left out is 1 for both methods (`sms_verification`: 0) and `code_timeout` left out or 0 is 600 seconds (`sms_verification`: 300). The default `verified` text asks the visitor to go on.
- The prompts are `ask_contact`, `invalid_contact`, `code_sent`, `wrong_code`, `waiting`, `no_resend`, `retry`, `verified`, `failed`; `waiting` and `no_resend` are used by `email` only. The default texts are the ones of the method. An unknown key is refused on save (`INVALID_VISITOR_VERIFICATION_OPTION`).
- Every run that does not start verified empties the variable of the text of the visitor when the text is or can hold a code, a number or an address. When it can not be emptied, the activeflow stops.
- An option that can not be used at run time ends the run with no text, and `failure_target_id` is not used.

The resend and expiry rules of each method are the ones of `sms_verification` and `email_verification`.

### verification_check, phone_number_collect and sms_verification

Three actions that verify the phone number of a webchat visitor by SMS. Each visitor message, except while the conversation is assigned to an agent, is one activeflow that runs the Flow from its first action, so the actions keep their state in redis and handle one step per message. The design and the final contract are in `docs/plans/VOIP-1811-three-actions-design.md` (it replaces the single action of `docs/plans/VOIP-1811-sms-verification-design.md`); a Flow example in the standard layout is `docs/examples/sms-verification-flow.json`.

Standard layout: `[verification_check(next_id = M, pending_target_id = C, none_target_id = B), phone_number_collect (B), sms_verification (C, next_id = M, failure_target_id = F), M main flow, stop (only with F), F failure flow]`.

- `verification_check`: sends nothing and writes nothing. Verified goes on with the next action, a waiting code (also an expired one) and a conversation that has failed (its failure is kept, so `sms_verification` fails every message at once and the number is not asked again) go to `pending_target_id`, anything else (and a conversation that is not webchat, and a store error, also of the failure) goes to `none_target_id`. The state is read first, then the failure. Both targets are required.
- `phone_number_collect`: a text that starts with `+` and passes the E.164 normalization is written to the variable `voipbin.collect.phone_number`, `voipbin.conversation_message.text` is emptied and the flow goes on. A text that looks like a number but can not be used gets `invalid_number`, any other text gets `ask_phone`, and the run ends. Prompts: `ask_phone`, `invalid_number`.
- `sms_verification`: option `phone_number` (required, variables are substituted), `source`, `message` (`${verify.code}` is replaced by the code), `code_length` (4 to 8, default 6), `max_attempts` (inputs per code, 1 to 3, default 3), `max_retries` (sends again after the first send, 0 to 4, default 0; the system limit of 5 sends per conversation and the limit per number can come first), `code_timeout` (seconds, 10 to 600, default 300), `prompts` (`code_sent`, `wrong_code`, `retry`, `verified`, `failed`; a key that is left out is the default English text, an empty string sends nothing in that step; 300 characters at most; `${verify.code}` and `${voipbin.conversation_message.text}` are empty in a prompt), `failure_target_id`. The steps of a run, in order: the failure of the conversation (`verify:failed:<conversation_id>`) fails the action at once with the stored reason; a verified conversation goes on; with no code waiting the code is sent (`code_sent`); with a code waiting every input is an attempt (`attemptScript`: a text that is not a code and the number sent again too); the attempts used up with a send left drops the code (`retry`, no record), without a send left it fails (`retries_exhausted`); a code that is checked after `code_timeout` fails (`code_expired`).
- A failure is written to the store by `failScript` in the step that consumes the state, with the first reason kept (`SET NX`), and the failure exit is taken: `failure_target_id`, or the `failed` prompt and the end of the run. A verified state is never overwritten (the action goes on). Configuration errors that read no option (`invalid_code_length`, an option that does not parse), a conversation that is not webchat (`not_supported`) and a conversation that can not be read write no failure. The failure lives for 24 hours (`ConversationTTL`), the time of the counter of sends; flow-manager has no signal of the end of a conversation. A transient error of the store or of the send (`internal`) takes the failure exit of that run only and writes no failure, so the next message can try again. The counters of the sends are not given back (the message may have been sent), so after an error of the send the next send needs a send that is left (`max_retries` of 1 or more, after the cooldown); with the default of 0 the next number ends as `retries_exhausted`. An error of the check of a code uses no counter and the same code can be checked again.
- Variables: `verify.state`, `verify.expire_at`, `verify.phone_number` (the verified number), `verify.issue_result`, `verify.issue_reason` (the reasons of `sms_code_issue`, `retries_exhausted` and `code_expired`), `verify.result` (also `locked_final`), `verify.remaining_attempts`, `verify.sender_note`. The code is never a variable or an option. The names do not follow the `voipbin.` prefix because the atomic actions use them.
- The text of the visitor is read from the variable `voipbin.conversation_message.text` by the handlers, not from an option. The phone number is an option of `sms_verification` (the variable substituted), so it is in the executed action and the webhooks; the logs do not have it (`pkg/logredact`: the variable `voipbin.collect.phone_number`, the option `phone_number`). A text that is a code or a number is emptied from the variable when it is consumed (a code that verifies, a failure that goes to the target); a question stays.
- All three actions need the media `none`: in a reference that is not a webchat conversation they never touch the store. `verification_check` goes to `none_target_id` and reads nothing, `phone_number_collect` ends the run without a text, `sms_verification` is closed with the reason `not_supported` (fail closed). If a run can not be closed the activeflow is stopped.
- Do not mix them with `sms_code_issue` and `sms_code_verify` in one Flow: they share the counter of sends of the conversation.
- Cache: `reserveScript` has the failure key as `KEYS[8]` (the atomic actions never write it), `attemptScript` and `failScript` are new, `VerificationProgressGet` reports an expired code as pending with `Expired` (the status of the atomic actions is unchanged), and the state of `sms_verification` lives for `code_timeout` plus 24 hours so that the next run can answer an expired code.

### fetch

`fetch` reads the next actions from `event_url`. The client is `netguard.NewHTTPClient` of bin-common-handler: it connects to public addresses only (also after redirects), uses no proxy, takes at most 10 seconds and reads at most 1 MiB. A failure, including a refused address, ends the activeflow like any other action error.
