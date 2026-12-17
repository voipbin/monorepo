# VOIP-1809: sms_code_issue message template with the `${verify.code}` placeholder

> The length of the code is no longer fixed at 6 digits: see `VOIP-1807-sms-code-length-design.md` (option `code_length`, 4 to 8). Statements in this document that say 6 digits are the default.

Follow-up of `VOIP-1807-webchat-sms-verification-design.md`. This document replaces the parts of that design that
describe a fixed message text and the `brand` option (see "Superseded items" at the end).

## 1. Ticket review

- Reviewed against origin/main (56b9fa03d, the VOIP-1807 merge). `sms_code_issue` has no `message` option; the body is
  built by `smsCodeBuildBody` and `brand` is the only variable part. No open or merged PR touches these files after
  VOIP-1807.
- No saved flow or activeflow uses `sms_code_issue` at all (checked by a read-only count over every flow, deleted flow
  and activeflow, not only over `brand`), so neither the removal of `brand` nor the new body (a flow without `message`
  now sends the bare code instead of the fixed sentence) changes an existing flow. `brand` is therefore removed instead
  of being kept as an alias. A saved `brand` key is ignored by the handler (`json.Unmarshal` without
  `DisallowUnknownFields`); the AI flow builder drops it as an invalid option.
- Not refuted: the general substitution runs before the handler (`updateNextAction`, `db.go`), so an unknown
  `${...}` is already an empty string when the handler runs (`variablehandler/substitute.go`).

## 2. Requirement

- Option `message` (string, optional, any text including Korean) replaces `brand`.
- `${verify.code}` in the message is replaced by the issued code. Every occurrence is replaced. The match is exact:
  `${ verify.code }`, `${Verify.Code}` and similar are not the placeholder (the general substitution turns them into an
  empty string).
- No placeholder: the code is appended to the end of the message. Empty or whitespace-only message: the code alone is
  sent.
- The general `${...}` substitution of the message stays. The placeholder check is made on the string after that
  substitution.
- The placeholder is not a variable: the code is not stored in the activeflow variables, the option, the database or a
  webhook. A variable named `verify.code` that is injected from outside is never used for the substitution. In every
  other action this change gives `${verify.code}` no value (it resolves only if the flow itself set a variable of that
  name, as before).

## 3. Design

### 3.1 Keeping the placeholder through the general substitution

`updateNextAction` calls `SubstituteOption` once for the whole option (`db.go`), which would turn the placeholder into
an empty string. For an action of type `sms_code_issue` whose `message` is a string, the order is: (1) take `message`
out of the option map, (2) `SubstituteOption` on the rest of the option with the normal variables, (3) put `message`
into a temporary map and call `SubstituteOption` on it with a copy of the variables (a new map with all entries copied,
then `verify.code` set to the literal `${verify.code}`; the `Variable` struct is copied as a whole, `ID` included,
because the dynamic variables use it; the original is not touched), (4) write the result
back into the option map. The option map is the one that `updateNextAction` already changes in place today, so the saved
stack map keeps the original (the saved action is re-read in `updateCurrentAction`). The substitution is a single
pass, so the literal is not substituted again. Everything else, including every other action type, is unchanged.

Chosen over: (a) a change of `SubstituteOption` or `VariableHandler` (interface and mock change for one action),
(b) a new placeholder syntax (the name follows the existing `verify.*` variables), (c) re-reading the stored option in the handler
and substituting again (two substitutions, and the stored option is the saved action).
The copy of the variables overrides an injected `verify.code`, so the placeholder can not be forged or filled from
outside. The copy is local and is never stored.

A `message` that is not a string (number, object, list) is not handled by the special path. It goes through the normal
substitution and the handler fails the option parse, which is the existing `internal` result.

### 3.2 Handler

`smsCodeBuildBody(message, code)` builds the string that is sent and returns it. The handler does not write it into the
option (`af.CurrentAction.Option` keeps the template with the `${verify.code}` token only).

- empty after trimming whitespace: body is the code;
- contains `${verify.code}`: every occurrence is replaced by the code;
- otherwise: the message without trailing whitespace, one space, the code.

The second replacement runs on the text after the general substitution. A visitor-supplied value that contains the
literal `${verify.code}` and was put into the message by the customer through a variable is therefore replaced by the
code too. The recipient of the message is the number that the visitor entered, so this does not send the code to a
third party; the only effect is that the code is not appended at the end. No other token of a visitor value is
substituted again.

### 3.3 Length limit

- Unit: UTF-16 code units, the unit of the SMS UCS-2 segmentation (a Korean character is 1, an emoji is 2). Limit 300.
  300 is at most 5 UCS-2 segments (67 each). A GSM-7 text counts the extension characters (`^ { } \ [ ~ ] | €`) as
  two septets in the message service, so the worst case of a 300 character GSM-7 text is 4 segments. The limit is a
  character count and is not a segment count; the segment rule stays in the message service.
- When: on the final body (message after substitution, with the code in place), because that is what is sent and billed.
  It is checked after the code is generated and before the reservation, so a rejected message does not use the rate
  counters. The body needs the code, and the length of the code is fixed (6 digits), so the check is made where the
  code exists and before `VerificationReserve`; no new branch is needed between the reserve result and the send.
- Over the limit: no message is sent and the action writes `verify.issue_result` = `failed`, `verify.issue_reason` =
  `message_too_long` (new reason, documented in the RST and the catalog). The flow continues. Changes: the
  `ReasonMessageTooLong` constant in `models/verification`, the RST list of reasons and the AI catalog summary. The path uses `fail()` and not
  `failStored()`: the store is not touched before the reservation, so there is no stored state to add.
- At flow creation nothing is validated (the only creation-time option checks are for call and connect anonymous
  addresses; the final length depends on the variables). The OpenAPI schema documents `maxLength: 300` for the
  template as the guide for the customer. The limit is on the final body, so a template without the placeholder fails
  from 294 characters (one space and 6 digits are appended), and one with the placeholder has 8 characters of room per
  placeholder; the RST says so, and boundary tests cover both.

### 3.4 Logs and storage

- The code is generated and registered with `logredact.Register` before the body is built, as before. The handler does
  not log the body or the message.
- Stored option and webhook: the template with the `${verify.code}` token. No code.
- The code is registered with `logredact`, whose value matching skips a digit-only value that has a letter or digit
  next to it. A customer text such as `code123456is` (no space) would not be recognised if the body were ever logged.
  The handler never logs the body or the message. The error of the send is logged with the body cut out of its text
  (`[text]`), because the log hook can not see a code that is next to a letter; a test pins that rule (the send error mock has the shape of the real request handler error, wrapped with `fmt`).
- A test with a Korean template (`인증번호 ${verify.code}입니다`) and an error mock of the send pins that the error log does
  not carry the body.
- `maskOption` masks the `message` key of an `sms_code_issue` option as a whole in the shared debug logs (the existing exemption for values that contain `${` is not applied to this key,
  so a template is masked too), because the
  message may hold substituted variable values (a phone number, a visitor text) that the key-based masking can not
  recognise. The substituted message still is in the stored `CurrentAction`/`ExecutedActions`, in the
  `activeflow_updated` webhook and in the activeflow GET response. That is the value the customer wrote into the
  message, and it is covered by the documentation warning (section 5).
- The shared log hook works on the `option` of an action whose `type` is `sms_code_issue`; no path logs the option map
  alone, and a test pins it.
- Leak tests call the real `updateNextAction` (not a copy of its logging, as `actionhandle_sms_code_log_test.go` does
  today; that file is changed to call it): the handler is built like `newDBErrorTestHandler` but with the real
  `variablehandler`; `ActiveflowGetWithLock` and `ActiveflowGet` return different instances (a shared pointer would hide
  the in-place change); the saved option is captured from the `ActiveflowUpdate` argument and the webhook from the
  `PublishWebhookEvent` argument; the log output is captured with the hook installed. A mutation check removes the
  helper call and the tests must fail.

### 3.5 Policy change

VOIP-1807 guaranteed that visitor input never is in the body. Now the customer decides: a message that does not contain a
visitor-input variable never has visitor input in it (this stays tested). A customer that puts a visitor-input variable in
the message accepts that it is sent.

## 4. Threat table

| Threat | Before | Now | Remaining mitigation |
|---|---|---|---|
| Fixed text control (phishing text sent to a number chosen by a visitor) | fixed text, validated brand | customer text | customer responsibility; `ReserveRateLimited`, `ReserveDailyCap`, VOIP-1806 destination country limit, widget-level cap |
| Visitor input in the body | impossible | only if the customer puts a visitor variable in the message | documentation warning |
| Code leak from flow-manager (option, variables, activeflow DB, activeflow webhook and API, logs) | not stored | not stored (tested) | `logredact`, no write-back. The message record and the `message_created` event of the message service hold the sent body, as accepted in VOIP-1807 |
| Cost (long messages are split per segment) | 1 segment | up to the limit | limit 300, `message_too_long` |
| Forged placeholder through an injected variable | n/a | override in 3.1 | test |

## 5. Documentation

OpenAPI `message`, RST (`flow_struct_action.rst`, `flow_tutorial_scenario.rst`, `variable_variable.rst`), AI catalog,
`domain.md`, example flow. Warnings: do not put a variable holding visitor input in the message (a visitor can enter
someone else's number, and the message would be sent to that number); an empty message sends a bare number that the
recipient may not trust (a flow without `message` sends the bare code, not the former fixed sentence); more than 70 Korean characters (or a character outside GSM-7) is sent as several segments and
billed per segment; `brand` is no longer used and is ignored in saved flows.

## 6. Verify plan (written before the code)

0. Helper tests use the real `variablehandler` (the mock does not change the option). Edge cases: `${a${verify.code}}`,
   a newline inside `${...}`, an unclosed `${verify.code`.
1. Unit: placeholder once, several times, none (appended), empty, whitespace only, Korean, case and space variants,
   injected `verify.code` ignored, other action types keep an empty string, general variables kept, length limit
   (exactly 300 passes, 301 fails, emoji counted twice), failure does not use the counters.
2. Leak: real log capture of `updateNextAction` + handler, saved option, webhook payload, activeflow variables.
3. `logredact`: `message` masked.
4. `TestActionCatalogFieldsMatchOptionStructs`, example flow test, `go test -race ./...` of bin-flow-manager,
   bin-ai-manager catalog test, openapi regeneration builds in bin-api-manager.

Code comments (`actionhandle_sms_code.go` header of the send step and `smsCodeBuildBody`), `smsCodeBrandRegex`, the
`logredact` test that uses `brand` and the example flow test are updated with the code.

## 7. Superseded items of VOIP-1807 design

The fixed text and brand rules (VOIP-1807 design, the sections about the `brand` validation, the ASCII-only one segment
guarantee and the body length test) are replaced by this document. That document keeps its text and carries a note at
each place.

## 8. Implementation plan (file by file)

bin-flow-manager
- `models/action/option.go`: `OptionSMSCodeIssue.Brand` becomes `Message string json:"message,omitempty"`.
- `models/verification/main.go`: `ReasonMessageTooLong = "message_too_long"`; `CodePlaceholder = "${verify.code}"`;
  `MessageMaxLength = 300`.
- `pkg/activeflowhandler/db.go`: in `updateNextAction`, replace the single `SubstituteOption` call by a small helper
  `substituteActionOption(ctx, act, vars)` that implements 3.1 and falls back to `SubstituteOption` for every other case.
- `pkg/activeflowhandler/actionhandle_sms_code.go`: remove `smsCodeBrandRegex`; `smsCodeBuildBody(message, code)`;
  `smsCodeBodyLength`; the length check after the code is generated and before the reservation; comments.
- `pkg/logredact/main.go`: `maskOption` masks `message` as a whole.
- Tests: `actionhandle_sms_code_test.go` (the success table with the brand case, `Test_smsCodeBuildBody` with its brand
  table and the 160 character check, and the visitor text test are rewritten; build body table, length, visitor-input tests rewritten as described in
  section 3.5, leak tests with a captured log), `db_test.go` (the helper: token kept, injected variable ignored, other
  action types, non-string message, general variables), `logredact/main_test.go`, `pkg/actionhandler/example_flow_test.go`.
- Docs: `docs/domain.md`, `docs/examples/sms-code-verification-flow.json`, the VOIP-1807 design notes.

Other services
- `bin-openapi-manager/openapi/openapi.yaml` (`message`, `maxLength: 300` counted in characters, while the handler counts UTF-16 units, so an emoji is 2; no `brand`) and the regenerated
  `gens/models/gen.go`; `bin-api-manager` regenerated server code; `bin-api-manager/docsdev/source` RST and the rebuilt HTML.
- `bin-ai-manager/pkg/actioncatalog/main.go`: the `message` field replaces `brand` (the catalog has no reason list; the
  new reason is documented in the RST, which lists the reasons).
- Not touched: `SubstituteOption`, `VariableHandler` (no mock change), the square-admin editor (separate ticket).
