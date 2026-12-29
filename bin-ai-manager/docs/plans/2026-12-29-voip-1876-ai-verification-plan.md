# VOIP-1876 implementation plan

Follows the design next to this file. Names here are the names in the code.

## A. bin-flow-manager

`models/verification/ai.go`
- `ReferenceType` `call` | `conversation`; `AIStatus` `none, contact_required, code_required, verified, failed, not_supported`.
- `AIResult{Consumed bool, Status, Reason IssueReason|VerifyResult string, Method, Target (masked), RemainingAttempts int, Message string (webchat: redacted text of the visitor)}`.
- `AIStatusResult{Verified bool, PhoneNumber, Email}` for the gate.
- `AISession{Method, Phase contact|code|done, Target (masked), Destination (full, to resend/compare), CodeLength}`.

`pkg/cachehandler/verification_ai.go` (keys `verify:ai:<type>:<id>`, digits `verify:aidigits:<type>:<id>` sorted set, floor field in the session hash)
- `VerificationAISessionGet/Set/Delete`; Set clears the digits and moves the floor to the newest buffered digit.
- `VerificationAIDigitAdd(ctx, key, ts, digit, now) (claimed []string, ok)` one Lua script: drop when ts<=floor; drop the buffer when the last digit is older than 30 s; `*` removes digits with score<=ts and sets floor=ts; `ZADD ts ts:digit`; in phase code, when ZCARD>=code length: return "ready". `#` ignored in phase code; in phase contact `#` returns "ready". The caller waits the settle time (1 s) and then claims, for the code too, so a `*` that is handled late still removes the digits before it.
- `VerificationAIDigitClaim(ctx, key, uptoTS)` one script: phase contact: the digits with score<=ts of the `#`; phase code: the first code length digits, only when that many are still there. It removes them, moves the floor and returns them; empty result when already claimed or cleared.
- A finished session is kept as phase `done` (not removed) so its floor still holds: a key pressed before the completion and handled late stays consumed; a later key is a normal key.
- `pkg/dbhandler/verification.go` (and the `DBHandler` interface and mock) forwards the new methods, as for the existing ones; `activeflowHandler` only depends on `db`.
- Status read: existing `VerificationStatusGet(referenceID)` (both methods).

`pkg/activeflowhandler/verification_ai.go` (the logic; it reuses `smsCodeIssueRun`, `emailCodeIssueRun`, `db.VerificationAttempt`, `db.VerificationEmailAttempt`)
- `VerificationAIStart(ctx, customerID, refType, refID, activeflowID, method)`.
- `VerificationAIInput(ctx, customerID, refID, activeflowID)` webchat: reads the variables and the raw message (`emailVisitorText`), classifies, acts, sets `voipbin.conversation_message.text` to "" when consumed; returns an error when it cannot.
- `VerificationAIDigit(ctx, customerID, callID, digit, timestamp)`.
- `VerificationAIGet(ctx, customerID, refType, refID)`: checks the reference, then the store; `Verified` only with unexpired state.
- reference check: call -> `CallV1CallGet`, same customer, status not terminating/canceling/hangup; conversation -> `smsCodeResolveConversation` (webchat of the customer).
- `smsCodeIssueInput.Redacted` selects `MessageV1MessageSendRedacted`; false for the actions.
- `smsCodeIssueRun` gets the widget id; for calls the customer id is passed (daily limit per customer).
- Text scanning (digit groups, contacts, redaction) in `verification_ai_text.go`.
- Added to the `ActiveflowHandler` interface. Nothing logs a text, digit, code or full target.

`pkg/listenhandler/v1_verifications.go` routes (no request logging):
- `POST /v1/verifications/start`, `/input`, `/digit`, `/status` (JSON body; response `AIResult` / `AIStatusResult`).

`verify.` protection: `v1VariablesIDVariablesPost` returns the reserved key error (same mapping as Poppy); `actionHandleVariableSet` skips; `sanitizeInitialVariables` drops. `verification.IsReservedKey(key)`.

## B. bin-common-handler

`pkg/requesthandler/flow_verifications.go`: `FlowV1VerificationStart`, `FlowV1VerificationInput`, `FlowV1VerificationDigit` (timeout 10 s, one send can happen), `FlowV1VerificationStatusGet`. `AIV1McpServerCreate` gets `requireVerifiedVisitor bool`, `AIV1McpServerUpdate` `requireVerifiedVisitor *bool`.

## C. bin-call-manager

- `models/dtmf`: field `Verification *Verification json:"verification,omitempty"` with `Consumed, Status, Reason, Method, Target, RemainingAttempts`.
- `ARIChannelDtmfReceived(ctx, cn, digit, duration, timestamp)`.
- `digitsReceived`: when the current action is `confbridge_join` and `confbridgeHandler.Get(option.confbridge_id).ReferenceType == ai`, call `FlowV1VerificationDigit`; error -> consumed without status; consumed -> publish the event with the field and return. Otherwise unchanged. A confbridge read error counts as not an AI talk only when the action option cannot be read; a failed confbridge read is treated as consumed (the digit must not leak).
- Remove the digit from log fields and messages of the DTMF path: `digitsReceived`, `checkDigitsCondition`, `EventHandlerChannelDtmfReceived` (no `event` field), and the event log fields of the subscribe handler: the `message` field of `processEventAsteriskProxy` and the `event` field of `processEvent` and `processEventRun` (`subscribehandler/main.go`) for a DTMF event. The error paths are tested with a log hook too.

## D. bin-ai-manager

- `tool.ToolNameRequestVerification`, `tool.OptInToolNames`; `AllowedToolNames(TypeNormal)` = AllToolNames + OptInToolNames; `ExpandAllToolNames` unchanged. Definition in `toolhandler/definitions.go` (`method` enum, RunLLM true). `message.FunctionCallNameRequestVerification`. Reserved transition name in `teamhandler/validation.go`; warning list in `builderhandler/parse.go`.
- `aicallhandler/tool_verification.go`: refuse unless the active AI names the tool; reference call|conversation and non-nil id; call+email -> not_supported; `FlowV1VerificationStart`; result JSON with status, masked target.
- `aicallhandler/verification.go`: `conversationUsesVerification(ctx, a, assistanceType, assistanceID)` (the AI, or any team member). A failed team or member read returns an error and the AI is not run. `verificationInput(...)` is the FIRST step of `startReferenceTypeConversation`, before the variables are read, any prompt is substituted, any aicall is created or changed and any pipecat session is touched; the text read afterwards is the replaced one. A test pins this order. An AI that does not name the tool and joins a conversation while a code waits gets the raw message (as without this feature); noted in the docs.
- AI `set_variables` refuses `verify.` keys like the other reserved prefix.
- `EventCMDTMFReceived`: consumed without status -> nothing; with status -> send the notice; no field -> as today. Debug log without the message.
- MCP: field on `McpServer`, `WebhookMessage`, `Field`, db create/update, `mcpserverhandler.Create/Update`, listenhandler request models. `mcptoolhandler.CallTool(..., meta map[string]any)` puts `_meta` in `toolsCallParams` (omitempty); carrier path ignores it. `toolHandleMcpCall`: after `mcpServerIsUsable`, `mcpVerifiedVisitorMeta(ctx, c, server)`; refusal -> generic failed result, no call.
- Migration `000006_ai_mcp_servers_add_column_require_verified_visitor` + sqlite test schema.

## E. bin-openapi-manager, bin-api-manager

`require_verified_visitor` on `AIManagerMcpServer`, POST and PUT; `request_verification` in the tool name enum. api-manager server and servicehandler pass the field. RST: `ai_struct_tool`, `ai_struct_mcpserver`, `ai_overview`, `variable_variable`, `flow_struct_action`; rebuild html.

Service docs: flow-manager `docs/architecture.md` (routes) and `docs/domain.md`; call-manager `docs/domain.md`; ai-manager `docs/architecture.md`, `docs/domain.md`, `CLAUDE.md` tool list, `docs/operations.md` (deploy order and rollback of the gate).

## F. Tests and checks

Table tests with gomock and miniredis. Each "not passed / not written" cell of the design has a test; logs checked with a DebugLevel hook. Keypad tests: reordered and repeated digits, two handler instances on one miniredis, `-race`. Gate tests per row. `verify.*` tests per path. Existing verification action tests unchanged. Verification workflow per service, `scripts/verify-service-migrations.sh bin-ai-manager`, `scripts/go-coverage.py`, `scripts/check-*.sh`.
