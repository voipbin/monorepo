# VOIP-1807: `code_length` option of sms_code_issue

Follow-up of `VOIP-1807-webchat-sms-verification-design.md` and `VOIP-1809-sms-code-issue-message-template-design.md`.

## 1. Ticket review

- Reviewed against origin/main (784afd1ca, the VOIP-1809 merge). The code length is fixed at 6 in four places:
  `smsCodeCodeRegex` (`actionhandle_sms_code.go`, `^[0-9]{6}$`, used by verify), `smsCodeGenerate` (`1000000`, `%06d`),
  the doc and catalog texts, and `logredact` (`minLiteralLen = 6`, `regexCodeShape = \d{6}`). No open or merged PR
  touches these after VOIP-1807 and VOIP-1809.
- Not refuted: `ValidateActions` (`pkg/actionhandler/action.go`) is reached by every path that stores or starts actions:
  `GenerateFlowActions` from flow create (`flowhandler/db.go:101`), flow update (`:210`, `:297`) and activeflow create
  (`activeflow.go:47`, `:66`). So one check in `ValidateActions` covers "Flow create, update and activeflow create".
- Refuted detail: the ticket says "store the length in the state". The state already holds the code, whose length is the
  issued length (leading zeros are kept), so a separate field would be a second copy that can disagree with the code.
  The length is derived from the stored code (3.3). The behaviour asked for is the same, including the old pending state
  (its code has 6 digits, so it is 6).
- Found while checking: `logredact.Register` ignores values shorter than 6 characters, so a 4 or 5 digit code would not
  be redacted in the debug logs (the flow-manager log level is always debug). It is in scope (acceptance 2) and is
  changed in 3.5.
- Other consumers searched on the latest main of every active repository (monorepo-javascript, monorepo-mobile,
  monorepo-voip, monorepo-etc, monorepo-monitoring, mcp, voipbin/voipbin) for `sms_code_issue`, `sms_code_verify`,
  `SMSCode`: none outside the monorepo files in the impact table of the card.

## 2. Requirement

- `code_length` (integer, optional): omitted or 0 is 6. 4 to 8 is accepted. Anything else is rejected when a Flow is
  created or updated and when an activeflow is created with actions.
- The code has exactly that number of digits, uniformly random, leading zeros kept.
- `sms_code_verify` accepts a code of the issued length only. A text of digits with another length is `invalid_format`
  and does not use an attempt (as a non-digit text does today). A code of the issued length that differs is `mismatch`.
- The result variable names and values do not change. No new variable (3.6).

## 3. Design

### 3.1 Constants and option

`verification.CodeLengthDefault = 6`, `CodeLengthMin = 4`, `CodeLengthMax = 8` (constants, no flag, no config).
`OptionSMSCodeIssue.CodeLength int json:"code_length,omitempty"`.

### 3.2 Validation (Flow create, update, activeflow create)

`ValidateActions` gets a case for `TypeSMSCodeIssue` that reads `a.Option["code_length"]` (raw map, so a value of the
wrong type is also caught) with `action.ValidateSMSCodeLength(option)`: absent or `null` is ok; a number that is a whole
number is ok when it is 0 or in 4..8; any other value (a string including `${...}`, a fraction, a bool, 1..3, 9+, a
negative number) is `cerrors.InvalidArgument(flow-manager, "INVALID_SMS_CODE_LENGTH", ...)`. Values arrive as `float64`
(JSON), `json.Number` or Go integers; all are handled. A template is refused on purpose: the length is part of the stored
Flow and the runtime check must not depend on a variable.

### 3.3 Runtime (issue)

After the option is parsed, before the conversation lookup and before any store call, the length is resolved: 0 means 6;
a value outside 4..8 (a stored value that bypassed 3.2) fails with the new reason `invalid_code_length`
(`verify.issue_reason`, metric label). Nothing is generated, reserved or sent, so no counter is used.
`smsCodeGenerate(length)` draws `rand.Int` below `10^length` and formats with `%0*d`. The code, and so its length, is
what `VerificationReserve` stores (`ReserveParams` and the reserve script do not change).
A rolling deploy note: an instance that does not know the option ignores it and issues 6 digits; the verify of any
instance accepts the stored length, so there is no failure, only the old length.

### 3.4 Runtime (verify) and the check order

Today the Go side checks the format before the store and sends an empty code when the format is wrong, so the visitor
text never reaches Redis and the attempt counter is untouched. The length of the issued code is known only in the store,
so the check is split:

- Go: `smsCodeCodeRegex` becomes `^[0-9]{4,8}$` (any supported length). Text that does not match is sent as an empty code
  with `formatOK = 0` exactly as now. A text that matches is registered in `logredact` and sent.
- Lua `verifyScript`: the order of the existing checks stays (none, already_verified, expired). Then
  `if ARGV[3] ~= '1' or #ARGV[2] ~= #stored_code then return {'invalid_format', left} end`, where `stored_code` is
  `redis.call('HGET', KEYS[1], 'code')` read once (empty string when the field is missing, which never matches a 4..8
  digit input). Only after that the code is compared, and the attempt is decremented only on a same-length mismatch.
  The length of the stored code is the issued length, a state of the previous version holds 6 digits and is therefore 6.
  The whole script stays one atomic script, so concurrent checks cannot both pass or both skip the decrement.
- The code never enters a log: digits-only text of 4 to 8 characters is sent to Redis only as a script argument, which
  the client does not log; the action option and variables are covered by `logredact` (3.5).

No change of the `VerificationVerify` signature, the mocks or the dbhandler.

### 3.5 Log redaction

`logredact`: `minLiteralLen` 6 to 4 (also the prefix length of the index), `regexCodeShape` `\d{6}` to `\d{4,8}`.
The phone numbers have at least 7 digits, so only codes are affected. Digits-only values keep the existing boundary rule
(no letter or digit next to the value, no decimal number), so a registered 4 digit code does not redact a longer number.
A standalone 4 digit number equal to the code in another log line (a year, a port) is also redacted for the 2 hours
that a value is registered: accepted, it is the safe side. The visitor message variable that is 4 to 8 digits only is
masked in the variable logs (it was 6 digits).

### 3.6 No new variable

`verify.code_length` is not added: the flow author set the length, the message text is the author's, and nothing in a
flow needs the stored length to branch. It can be added later without a change of this contract.

### 3.7 Result reason

New `IssueReason` `invalid_code_length`. Documented in the RST, OpenAPI description and the catalog.

### 3.8 Short codes

A 4 digit code is guessed with probability 3 in 10,000 per issued code (3 attempts); one conversation can issue 5 codes
(`ConversationMax`), so at most 15 guesses (0.15%). The limits (3 attempts, cooldown, per-number and per-widget issue
caps) are unchanged and are the mitigation. This is written in the RST and OpenAPI description.

## 4. Message length

The 300 character limit is on the sent text. Without the placeholder the code is added after a space, so the text fails
from `300 - (1 + length)` plus 1 characters: 292 for 8 digits, 296 for 4 digits, 294 for 6 digits. Each placeholder
(`${verify.code}`, 14 characters) leaves `14 - length` characters of room. The docs say "the code length" and state these.

## 5. Files

bin-flow-manager: `models/action/option.go` (field, comment), `models/action/option_validate.go` (new, 3.2),
`models/verification/main.go` (constants, reason), `pkg/actionhandler/action.go`, `pkg/activeflowhandler/actionhandle_sms_code.go`,
`pkg/cachehandler/verification.go`, `pkg/logredact/main.go`, tests, `docs/domain.md`, `docs/operations.md`,
`docs/examples/sms-code-verification-flow.json`. bin-ai-manager: `pkg/actioncatalog/main.go`. bin-openapi-manager:
`openapi/openapi.yaml` and `gens`. bin-api-manager: `gens`, `docsdev/source` (flow_struct_action.rst,
flow_tutorial_scenario.rst, variable_variable.rst if it names the 6 digits) and the rebuilt `docsdev/build`.
Out of scope: square-admin (SQUARE-162), install.

## 6. Verify items (tests)

1. Option: default (omitted and 0) generates 6; 4 and 8 generate 4 and 8; leading zero kept (reader bytes giving 0042 and
   00000007); 3 and 9 are rejected by `ValidateActions` for create, update and activeflow paths; types (string, `${x}`,
   1.5, true, -1) rejected; null, absent, 0, 4, 8 accepted as float64, int and json.Number.
2. Runtime out of range (3, 9, -1) with a bypassing stored option: `invalid_code_length`, no reserve call, no send, no
   metric other than that label.
3. Store (miniredis): 4 digit issued, 4 digit right code is success; 5 digit text is `invalid_format` with the attempts
   unchanged; 4 digit wrong is `mismatch` and decrements; legacy state (6 digit code, no other field) verifies with 6;
   a 4 digit text against a 6 digit state is `invalid_format`; expired and already_verified still come first; the
   existing concurrency tests are repeated with a 4 and an 8 digit code (n parallel wrong codes decrement exactly n,
   one right code wins once).
4. Logs: with a 4 digit and a 5 digit code, real log capture (Debug) of issue and verify has none of the issued code,
   the entered code, the body; `logredact` unit tests for 4 and 5 digit registration, the boundary rule and the shape.
5. Existing tests unchanged and passing; meta golden and the AI catalog test (`TestActionCatalogFieldsMatchOptionStructs`)
   pass with the new field; `go test -race` of bin-flow-manager, bin-ai-manager, bin-openapi-manager, bin-api-manager.
