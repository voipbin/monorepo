# Domain: bin-flow-manager

## Domain Entities

### Flow

A named template for call behavior — an ordered sequence of Actions that defines what should happen during a call (answer, play TTS, collect digits, transfer, hang up, etc.). Flows are authored at design time and stored in the database; they are not executed directly.

Key fields: `customer_id`, `name`, `actions` (ordered list), `direct_hash` (for direct execution without API auth).

### Action

An atomic step within a Flow. Each action specifies a `type` (the operation to perform) and a `param` map (type-specific configuration). Actions are executed in sequence during activeflow execution; branching is handled by setting the next action ID or by pushing a new action stack.

Common action types: `answer`, `hangup`, `play`, `talk`, `gather`, `condition`, `queue`, `conference`, `connect`, `transfer`, `silence`, `ai_talk`, `record`, `transcribe`, `interpret_start`, `interpret_stop`, `media_stream_start` (push media stream to a customer `wss://` URL, non-blocking; options `url`, `media_mode`, `direction_listen`, `direction_speak`, `custom`).

Interpretation options (one session is one call and has a direction: `in` the call hears the other party interpreted, `out` the other party hears the call interpreted, `both`):
- `interpret_start` options: `language` (spoken on the call of the activeflow), `peer_language` (what the other party hears), `keep_original_audio`, `original_attenuation_db`, `provider`, `stt_provider`, `peer_voice_id` (voice the other party hears, used by `out` and `both`), `direction` (`in`, `out` or `both`, default `out`) and `voice_id` (voice the call of the activeflow hears, used by `in` and `both`). It acts on the call of the activeflow only; `interpret_stop` stops the session of that call only. The action compares the `direction` of the returned row with the requested one (an empty value counts as `out`); on a mismatch (an interpret-manager that ignores `direction`) it stops that row and the action fails.
- `connect` options `interpret_origin_language`, `interpret_peer_language`, `interpret_keep_original_audio`, `interpret_original_attenuation_db`, `interpret_provider`, `interpret_stt_provider`, `interpret_origin_voice_id`, `interpret_peer_voice_id` and `interpret_speakers` (`both` default, `origin`, `peer`; an unknown value is a start failure). The connect creates one session on the origin call (the call running the connect) through `InterpretV1InterpretCreateForConfbridge` with origin options only (peer options nil), `Language = interpret_origin_language` and `PeerLanguage = interpret_peer_language`. `interpret_speakers` selects the direction and the voices sent (interpret-manager rejects a voice that the direction does not use): `both` is direction `both` with `VoiceID = interpret_origin_voice_id` and `PeerVoiceID = interpret_peer_voice_id`; `origin` is direction `out` with `PeerVoiceID = interpret_peer_voice_id` only; `peer` is direction `in` (the origin call hears the connected call interpreted) with `VoiceID = interpret_origin_voice_id` only. Both languages empty: nothing is created. The creation runs in the background; when a returned row has another direction or call than requested (an interpret-manager that ignores `direction`), the connect logs it and stops the session of the confbridge.

### Activeflow

A live execution instance of a Flow attached to a specific call (or other resource). Tracks the current position in the action sequence, execution stack (for nested/branching flows), and runtime variables.

Key fields: `reference_id` (the call/resource UUID), `flow_id`, `current_action_id`, `stack_map` (nested execution stacks), `status`, and the optional per-activeflow `webhook_uri` / `webhook_method`.

Statuses: `executing`, `done`, `error`.

**Per-activeflow webhook (`webhook_uri` / `webhook_method`)**: an activeflow may carry its own additional webhook destination, set at creation time and IMMUTABLE thereafter (the update path rejects changes). These values are the customer's OWN data and are documented response fields: they are persisted on the activeflow, returned on `GET /activeflows`, and INCLUDED in the `WebhookMessage` / `ConvertWebhookMessage` lifecycle payload (`ConvertWebhookMessage()` powers both the REST response and the lifecycle event, so the fields are kept consistent across both). They are delivered only to the customer's OWN webhook endpoint, so this is not a cross-tenant leak. NOTE: because the `webhook_uri` is echoed in the activeflow lifecycle webhook payloads delivered to the customer-level endpoint, customers MUST NOT embed secrets or tokens in the `webhook_uri` query string.

### Stack

The activeflow execution uses a stack structure to support nested flows and branching. When a flow calls a sub-flow or branches, a new stack frame is pushed. When the sub-flow completes, the frame is popped and execution returns to the parent context.

### Variable

Named values scoped to an activeflow instance. Variables are set by flow actions (e.g., DTMF gather results, external API responses) and substituted into subsequent action parameters using `{{variable_name}}` syntax.

## Key Business Rules

1. **Flows are templates; activeflows are instances**: Modifying a flow template does not affect already-running activeflows. Each activeflow captures its action sequence at creation time.

2. **Action execution is sequential with stack-based branching**: Actions execute in order. Branching (e.g., a `condition` action) works by setting `forward_action_id` or pushing a new action stack. The `next` endpoint advances execution to the next action in the current stack frame.

3. **Variable substitution is late-bound**: Variable tokens (`{{var_name}}`) in action parameters are resolved at execution time, not at flow design time. This allows dynamic values (caller input, API responses) to be injected into later actions.

4. **Activeflows stop on terminal actions or explicit stop**: Execution halts when a terminal action (e.g., `hangup`) is reached, when `service_stop` or `stop` is called externally (e.g., by call-manager when the call hangs up), or when an error occurs.

5. **Stack push enables sub-flow execution**: The `push_actions` endpoint inserts a new action stack frame, allowing a set of actions (e.g., a queue wait sequence) to be injected mid-flow and then return to the original flow when complete.

6. **Direct hash enables webhook-triggered execution**: Flows have a `direct_hash` field that allows them to be triggered directly (e.g., from an external webhook) without going through the normal API authentication path. This hash can be regenerated via the `direct-hash-regenerate` endpoint.

7. **Customer deletion cascades to flows**: The service subscribes to `customer-manager` events. When a customer is deleted, all associated flows and activeflows are cleaned up.

8. **Action dispatch is service-specific**: The `actionhandler` routes each action type to the appropriate downstream service via RabbitMQ RPC (e.g., `talk` → `bin-tts-manager`, `queue` → `bin-queue-manager`, `ai_talk` → `bin-ai-manager`). The flow-manager is the central orchestrator of call behavior.

## State Machines

### Activeflow Lifecycle

```mermaid
stateDiagram-v2
    [*] --> executing : activeflow created
    executing --> executing : next action / continue / execute
    executing --> done : terminal action reached (hangup, etc.) OR stop called
    executing --> error : action dispatch failure (unrecoverable)
    done --> [*]
    error --> [*]
```

### message_send medias

The `message_send` action option has an optional `medias` list of storage file ids (uploaded with type `media`). Without it the action calls `MessageV1MessageSend` (SMS). With a non empty list it calls `MessageV1MessageSendMMS`; message-manager checks the owner and the limits of the files. URLs are not accepted, and variable substitution does not apply to the list.

### sms_code_issue and sms_code_verify

Webchat SMS verification actions. The design, limits and the key layout are in `docs/plans/VOIP-1807-webchat-sms-verification-design.md`.

- The state of a conversation is a redis hash `verify:state:<conversation_id>` (`none` is no key). Issue, check and cancel are lua scripts in `pkg/cachehandler/verification.go`, so concurrent messages of a conversation on any number of instances cannot both pass a check. `pkg/dbhandler/verification.go` hands the calls to the cache.
- The code length is the option `code_length` of `sms_code_issue` (4 to 8, omitted or 0 is 6; `docs/plans/VOIP-1807-sms-code-length-design.md`). `ValidateActions` refuses any other value (`INVALID_SMS_CODE_LENGTH`) when a flow is created or updated and when actions are pushed or added; the handler refuses it again at run time (`verify.issue_reason` is `invalid_code_length`, nothing is sent), for a flow that was saved before or actions that were fetched. No length is stored: the length of the stored code, which keeps its leading zeros, is the issued length, so a state of an older version is 6 digits. `sms_code_verify` sends a text of 4 to 8 digits to the check script, which answers `invalid_format` (no attempt used) when the length is not the issued one.
- The actions never return an error: every result is written to the `verify.*` variables and the activeflow continues.
- `variableCreate` puts `verify.state` (and `verify.expire_at`, `verify.phone_number`) into the variables of every new activeflow that has a conversation reference. Injected or inherited `verify.*` keys are removed first.
- The sent text is the `message` option (`smsCodeBuildBody`): `${verify.code}` is replaced by the code, without it the code is added to the end, an empty message sends the code only. The placeholder is kept through the general variable substitution by `substituteActionOption` (`db.go` calls it) and is replaced inside the handler only, so the code is never in the option, the variables, the stored activeflow or the webhook. The text is limited to 300 UTF-16 code units (`message_too_long`). The code and the full phone number are never logged by these handlers and the phone number never is in a redis key. See `docs/plans/VOIP-1809-sms-code-issue-message-template-design.md`.

### sms_verification

One action that runs the whole webchat SMS verification: ask for the number, send the code, check the code, answer a wrong code and send again. The design and the final contract are in `docs/plans/VOIP-1811-sms-verification-design.md`; a Flow example is `docs/examples/sms-verification-flow.json`.

- Put it first in the Flow. Each visitor message is one activeflow, and the action handles one step of it (a phone number starting with `+` is a send, 4 to 8 digits are a code, any other text gets the prompt of the state) and then ends the run until the visitor is verified. When the visitor is verified the flow goes on with the next action. A verified visitor passes at once with no message.
- Options: `source`, `message` (`${verify.code}` is replaced by the code), `code_length` (4 to 8, default 6), `max_attempts` (wrong codes per code, 1 to 3, default 3), `max_retries` (sends again after the first send, 0 to 4, default 2; 0 means no send again and is different from leaving it out; the system limit of 5 sends per conversation and the limit per number can come first), `prompts` (7 texts: `ask_phone`, `code_sent`, `invalid_number`, `wrong_code`, `retry`, `failed`, `verified`; a key that is left out is the default English text, an empty string sends nothing in that step; 300 characters at most; `${verify.code}` and `${voipbin.conversation_message.text}` are empty in a prompt), `failure_target_id` (the action to go to when the verification can not be completed; without it the `failed` prompt is sent and the run ends).
- Variables: `verify.state`, `verify.expire_at`, `verify.phone_number` (the verified number), `verify.issue_result`, `verify.issue_reason` (the reasons of `sms_code_issue` and `retries_exhausted`), `verify.result`, `verify.remaining_attempts`, `verify.sender_note`. The code is never a variable or an option.
- The text of the visitor is read from the variable `voipbin.conversation_message.text` by the handler, not from an option, so a number or a code is not in the stored actions, the webhooks or the logs. When a number or a code lets the flow go on (or go to the failure target) the variable is emptied first. A message of an already verified visitor passes with its text unchanged.
- The action is required for any reference (media `none`); in a reference that is not a webchat conversation it is closed with the reason `not_supported` (fail closed), it is not skipped. If the run can not be closed the activeflow is stopped.
- Do not mix it with `sms_code_issue` and `sms_code_verify` in one Flow: they share the counter of sends of the conversation.
- The counter of sends is kept for 24 hours and the verified state for 30 minutes, so a visitor who verifies again after the verified state ended has fewer sends left. With `failure_target_id` set to a hand over to a person, such a visitor is not stuck.

