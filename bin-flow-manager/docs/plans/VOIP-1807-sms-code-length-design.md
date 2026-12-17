# VOIP-1807: `code_length` option of sms_code_issue

Follow-up of `VOIP-1807-webchat-sms-verification-design.md` and `VOIP-1809-sms-code-issue-message-template-design.md`.

## 1. Ticket review

- Reviewed against origin/main (784afd1ca, the VOIP-1809 merge). The code length is fixed at 6 in several places (the full list is below):
  `smsCodeCodeRegex` (`actionhandle_sms_code.go`, `^[0-9]{6}$`, used by verify), `smsCodeGenerate` (`1000000`, `%06d`),
  the doc and catalog texts, and `logredact` (`minLiteralLen = 6`, `regexCodeShape = \d{6}`). No open or merged PR
  touches these after VOIP-1807 and VOIP-1809.
- Not refuted, with a correction: `ValidateActions` (`pkg/actionhandler/action.go`) is called only by
  `GenerateFlowActions` (`generate.go:18`). Its callers are flow create (`flowhandler/db.go:101`), flow update
  (`:210`) and flow actions update (`:297`), and `PushActions` (`activeflow.go:47`) and `AddActions` (`:66`), which serve
  the push_actions and add_actions requests (also the AI flow builder tool of bin-ai-manager). `activeflowhandler.Create`
  (`db.go:57-70`) does not validate: it takes the actions of the stored Flow (`f.Actions`) and has no actions input, so
  the Flow validation at create and update time is its validation. One check in `ValidateActions` therefore covers
  every way an action list enters the system through the API.
- Paths that do not go through `ValidateActions`: Flows that were stored before this change, and the actions that
  `ActionFetchGet` (`actionhandle.go:91`) fetches from a remote URL and pushes with `PushStack` (`:97`), and the actions of
  a stored Flow that the fetch-flow action pushes with `PushStack` (`:132`). The
  runtime check of 3.3 is the only defence on those paths and is tested with an option that bypassed the validation.
- Refuted detail: the ticket says "store the length in the state". The state already holds the code, whose length is the
  issued length (leading zeros are kept), so a separate field would be a second copy that can disagree with the code.
  The length is derived from the stored code (3.3). The behaviour asked for is the same, including the old pending state
  (its code has 6 digits, so it is 6).
- All the places that fix the length at 6 (each is changed or checked): `smsCodeCodeRegex` (`actionhandle_sms_code.go:55`);
  `smsCodeGenerate` (`:384-391`); `logredact` (`main.go:47` comment, `minLiteralLen`, `regexCodeShape`);
  comments of `OptionSMSCodeVerify.Code` (`models/action/option.go:412`) and `TypeSMSCodeIssue` (`models/action/action.go:250`);
  the `Register` comment of `logredact` (`main.go:76`); `docs/operations.md:161`, `docs/examples/sms-code-verification-flow.json:193`; the older design
  documents (VOIP-1807, VOIP-1809 text; this document wins, see 5); the AI catalog (`bin-ai-manager/pkg/actioncatalog/main.go:245`,
  `:251`); the OpenAPI descriptions (`openapi.yaml` issue option at `:6391`, `:6418`, verify `code` at `:6437`) and their
  generated copies (`bin-openapi-manager/gens/models/gen.go`, `bin-api-manager/gens/openapi_server/gen.go`,
  `gens/openapi_redoc/openapi.json`, `api.html`); the RST (`flow_struct_action.rst` 79, 1385, 1406, 1461, 1477;
  `flow_tutorial_scenario.rst` 385, 399, 597). `variable_variable.rst` and `flow_overview.rst` name no length; only the
  list of `verify.issue_reason` values there (if it lists them) gets the new reason.
- Found while checking: `logredact.Register` ignores values shorter than 6 characters, so a 4 or 5 digit code would not
  be redacted in the debug logs (the flow-manager log level is always debug). It is in scope (acceptance 2) and is
  changed in 3.5.
- The other `PushStack` callers in `actionhandle.go` (`:469`, `:623`, `:805`, `:1128`, `:1149`, `:1227`, `:1276`) push actions that the
  service built itself, not an action list from a user, so `sms_code_issue` cannot enter there.
- Other consumers: `git grep -il "sms_code\|SMSCode" origin/main` in each of the other active repositories returned
  nothing (the check is reproducible with that command). The monorepo consumers are the files above.

## 2. Requirement

- `code_length` (integer, optional): omitted or 0 is 6. 4 to 8 is accepted. Anything else is rejected when a Flow is
  created or updated and when actions are pushed or added to a running activeflow (push_actions, add_actions). An activeflow that
  is created from a stored Flow takes the already validated actions and has no validation of its own.
- The code has exactly that number of digits, uniformly random, leading zeros kept.
- `sms_code_verify` accepts a code of the issued length only. A text of digits with another length is `invalid_format`
  and does not use an attempt (as a non-digit text does today). A code of the issued length that differs is `mismatch`.
- The result variable names and values do not change. No new variable (3.6).

## 3. Design

### 3.1 Constants and option

`verification.CodeLengthDefault = 6`, `CodeLengthMin = 4`, `CodeLengthMax = 8` (constants, no flag, no config).
`OptionSMSCodeIssue.CodeLength int json:"code_length,omitempty"`.

### 3.2 Validation (Flow create, Flow update, push_actions, add_actions)

`ValidateActions` gets a case for `TypeSMSCodeIssue` that reads `a.Option["code_length"]` (raw map, so a value of the
wrong type is also caught) with `action.ValidateSMSCodeLength(option)`: absent or `null` is ok; a number that is a whole
number is ok when it is 0 or in 4..8; any other value (a string including `${...}`, a fraction, a bool, 1..3, 9+, a
negative number) is `cerrors.InvalidArgument(flow-manager, "INVALID_SMS_CODE_LENGTH", ...)`. Values arrive as `float64`
(JSON), `json.Number` or Go integers. `float64`, `float32`, `int`, `int32` and `int64` are converted to `float64` (no JSON decode produces another type; any other type is refused), a `json.Number` must be an integer (the option struct takes an integer only), and the value is accepted only when it is finite,
whole (so `4.0` is 4, `4.5` is refused) and 0 or in 4..8 (`1e20`, NaN and infinity are refused). This is stricter than the anonymous check of call and connect (which only warns when the option cannot be parsed):
here the raw map is read, so a wrong type is an error. A template is refused on purpose: the length is part of the stored
Flow and the runtime check must not depend on a variable.

### 3.3 Runtime (issue)

First thing in the handler (before the `not_supported` and conversation checks, so a wrong option is reported whatever the
context is), before the option is parsed into the struct, `action.ValidateSMSCodeLength(option)` of 3.2
runs on the raw option. Any value it refuses (out of range, or a wrong type such as a string, which the struct parse would
turn into `internal`) fails with the new reason `invalid_code_length` (`verify.issue_reason` and the
`verification_issue_total` label). Nothing is generated, reserved or sent, so no counter is used and the only metric is
that label. Then the struct is parsed, and 0 means 6.
`smsCodeGenerate(length)` draws `rand.Int` below `10^length` and formats with `%0*d`. The code, and so its length, is
what `VerificationReserve` stores (`ReserveParams` and the reserve script do not change).
Rolling deploy, both directions: an old instance that issues for a Flow that has `code_length` ignores the option and
issues 6 digits, and the new verify accepts the stored length, so that case has no failure. An old instance that
verifies a code of 4, 5, 7 or 8 digits issued by a new instance answers `invalid_format` (its regex is 6 digits), which
uses no attempt, so the visitor can enter it again. The third case: an old instance that gets a 6 digit text for a 4, 5, 7 or 8 digit state compares it as a wrong code (`mismatch`, one attempt used), which the new version would answer with `invalid_format`. Both exist only while instances of two versions run together, and a
Flow with `code_length` can be saved only through a new instance (the validation) and is added by the screen after
the backend is deployed (SQUARE-162), so the window is short and touches only API users who set the option (the length of the window, one rolling deploy, is an estimate
that this document does not verify).

### 3.4 Runtime (verify) and the check order

Today the Go side checks the format before the store and sends an empty code when the format is wrong, so the visitor
text never reaches Redis and the attempt counter is untouched. The length of the issued code is known only in the store,
so the check is split:

- Go: `smsCodeCodeRegex` becomes `^[0-9]{4,8}$` (any supported length). Text that does not match is sent as an empty code
  with `formatOK = 0` exactly as now. A text that matches is registered in `logredact` and sent.
- Lua `verifyScript`: the order of the existing checks stays (none, already_verified, expired). Then
  `if ARGV[3] ~= '1' or #ARGV[2] ~= #stored_code then return {'invalid_format', left} end`, where `stored_code` is
  `redis.call('HGET', KEYS[1], 'code') or ''` read once, after `left` (HGET returns Lua `false` for a missing field, which
  would make `#` raise an error, hence `or ''`; an empty stored code never has the length of a 4..8 digit input, so the
  result is `invalid_format`). `left` is read before this check, as now, so the 2 element `invalid_format` result carries
  the unchanged attempts. Only after that the code is compared, and the attempt is decremented only on a same-length mismatch.
  The length of the stored code is the issued length, a state of the previous version holds 6 digits and is therefore 6.
  The whole script stays one atomic script, so concurrent checks cannot both pass or both skip the decrement.
- The code never enters a log: digits-only text of 4 to 8 characters is sent to Redis only as a script argument, which
  the client does not log; the action option and variables are covered by `logredact` (3.5).

No change of the `VerificationVerify` signature, the mocks or the dbhandler.

### 3.5 Log redaction

`logredact`: `minLiteralLen` 6 to 4 (also the prefix length of the index), `regexCodeShape` `\d{6}` to `\d{4,8}`.
The phone numbers have at least 7 digits, so only codes are affected. Digits-only values keep the existing boundary rule
(no letter or digit next to the value, no decimal number), so a registered 4 digit code does not redact a longer number.
A standalone number equal to the code in another log line (a year, a port, an all-digit group of an id between hyphens;
the chance that such a group equals the code is about 1 in 10,000 per group for a 4 digit code) is also redacted for the 2
hours that a value is registered: accepted, it is the safe side and the only effect is a less readable log line.
The shape of a code (4 to 8 digits) overlaps the phone number shape (7 or more digits) for 7 and 8 digits: both rules
produce the same masking of that variable, so the order does not matter. The registry has room for 4096 values with the
earliest expiring evicted first; the visitor text is registered only when it is 4 to 8 digits, as it is at 6 today. The registry evicts the expired values and then the quarter that expires first, so about 1,000 further registrations
in 2 hours can push an issued code out. That gains nothing for a visitor, who does not read the logs: not
mitigated. A visitor can fill about 40% of the 4 digit space with 4096 messages in 2 hours; the effect is that independent 4
digit numbers in the logs of that time are masked (less visible logs, no leak), and the visitor text must be registered
because the code may have been issued by another instance. The index is keyed by 4 bytes instead of 6 (one index, no second index; decided, not conditional).
A code is a map hit and at most a few `HasPrefix` calls per byte. Phone numbers share the 4 byte prefix (`+821` for most
Korean numbers) where they shared a 6 byte prefix before, so with a registry full of phone numbers a text that contains
`+821` calls `HasPrefix` up to 4096 times per hit (the registry holds at most 4096 values). Measure, do not guess: the
existing `Benchmark_Fire_*` and a new benchmark with 4096 phone numbers of one country and a log text that contains the
prefix are run before and after, and the numbers go in the PR. One entry is one `Fire` call on one log entry whose message is about 200 characters and
contains `+821` once; the registry holds 4096 values (2,048 normalized numbers and their 2,048 raw forms of one country
code, because both forms are registered). Acceptance: the worst case stays under 1 ms per entry in absolute terms;
if it does not, the work is blocked and reported to the coordinator instead of changing the design during the
implementation. The visitor message variable that is 4 to 8 digits only is
masked in the variable logs (it was 6 digits).

### 3.6 No new variable

`verify.code_length` is not added: the flow author set the length, the message text is the author's, and nothing in a
flow needs the stored length to branch. It can be added later without a change of this contract.

### 3.7 Result reason

New `IssueReason` `invalid_code_length`. Documented in the RST, OpenAPI description and the catalog.

### 3.8 Short codes

A 4 digit code is guessed with probability 3 in 10,000 per issued code (3 attempts). Per conversation at most 5 codes can
be issued (`ConversationMax`, 15 guesses, 0.15%), and per customer and phone number at most 10 codes in 24 hours
(`Number24hMax`, which holds across conversations: 30 guesses, 0.3%; the window is a fixed day bucket, so up to twice that around the edge of a bucket). The bound that is written in the docs is the second
one. The limits (3 attempts, cooldown, per-number and per-widget issue
caps) are unchanged and are the mitigation. This is written in the RST and OpenAPI description.

## 4. Message length

The 300 character limit is on the sent text. Without the placeholder the code is added after a space, so the text fails
from `300 - (1 + length)` plus 1 characters: 292 for 8 digits, 296 for 4 digits, 294 for 6 digits. Each placeholder
(`${verify.code}`, 14 characters) shrinks the text by `14 - length` characters, so the template may be that much longer
than 300 per placeholder. Trailing white space of the message is removed before the code is added, so the boundary is
tested at 4, 6 and 8 digits. The docs say "the code length" and state these.

## 5. Files

bin-flow-manager: `models/action/option.go` (field, comment), `models/action/option_validate.go` (new, 3.2),
`models/verification/main.go` (constants, reason), `models/action/action.go` (comment), `pkg/actionhandler/action.go`, `pkg/activeflowhandler/actionhandle_sms_code.go`,
`pkg/cachehandler/verification.go`, `pkg/logredact/main.go`, tests, `docs/domain.md` (a line for `code_length` and the reason `invalid_code_length`), `docs/operations.md`,
`docs/examples/sms-code-verification-flow.json`. bin-ai-manager: `pkg/actioncatalog/main.go`. bin-openapi-manager:
`openapi/openapi.yaml` (the option schema gets the property `code_length`: integer, `minimum: 4`, `maximum: 8`, `default: 6`, with a
description that omitting it means 6 and that 0 is accepted as omitted; the schema of the action option is documentation only
(`option` is `additionalProperties: true` and no request validator enforces it), so `minimum` does not reject 0; the descriptions of the issue option, the message
length example and the verify `code` change; `invalid_code_length` is added to the reasons text) and `gens`. bin-api-manager: `gens`, `docsdev/source` (flow_struct_action.rst,
flow_tutorial_scenario.rst, variable_variable.rst if it names the 6 digits) and the rebuilt `docsdev/build`.
`pkg/actionhandler/example_flow_test.go` runs the example json through `ValidateActions`; the example gets `code_length`
(for example 6, the default shown explicitly), so the test also covers the new validation with a valid value.
`models/action/option_registry.go` and `meta.go` do not change (the golden fixes only the exposure of the types).
The two older design documents get a short note at the top that this document supersedes the fixed 6 digit statements.
Out of scope: square-admin (SQUARE-162), install.

## 6. Verify items (tests)

1. Option: default (omitted and 0) generates 6; 4 and 8 generate 4 and 8; leading zero kept (reader bytes giving 0042 and
   00000007); 3 and 9 are rejected by `ValidateActions` for create, update and activeflow paths; types (string, `${x}`,
   1.5, true, -1) rejected; null, absent, 0, 4, 8 accepted as float64, int and json.Number; 4.0 accepted, 4.5, 1e20, NaN and infinity refused.
2. Runtime out of range (3, 9, -1) with a bypassing stored option: `invalid_code_length`, no reserve call, no send, no
   metric other than that label.
1b. `OptionSMSCodeVerify` has no length field (the catalog and struct field list say so).
2b. The raw-option check at runtime also maps a string (`"abc"`, `"${x}"`), 1.5, true to `invalid_code_length`, and an
   option with a bad length plus a bad phone number reports `invalid_code_length`.
   Fixed reader bytes: 4 digits read 2 bytes (`0x00 0x2A` gives 0042), 6 digits 3 bytes (existing), 8 digits 4 bytes
   (`0x00 0x00 0x00 0x07` gives 00000007); a reader whose first draw is at or above the limit shows the draw is repeated
   (rejection sampling, so the values are uniform).
2c. Handler format gate: 3 digits, 9 digits and a text with a letter are sent to the store as an empty code with
   `formatOK = false`; 4, 5, 6, 7 and 8 digits are sent as they are with `formatOK = true` (the existing cases "five
   digits is not a code" and "seven digits is not a code" in `actionhandle_sms_code_test.go` change to this; the regex
   assertion of `Test_smsCodeGenerate_production` is changed to the generated length).
2d. Message length: the boundary is tested for 4, 6 and 8 digits (a text without the placeholder, accepted at
   `299 - length` and refused at `300 - length` UTF-16 units, one case with an emoji that counts as 2; a text with the
   placeholder that is `14 - length` units longer than 300 per placeholder).
2e. `flow_tutorial_scenario.rst` wording (a text that is not the issued length is not an attempt) and the catalog and
   OpenAPI `code_length` property are checked by reading and by the catalog test.
3. Store (miniredis): 4 digit issued, 4 digit right code is success; 5 digit text is `invalid_format` with the attempts
   unchanged; 4 digit wrong is `mismatch` and decrements; legacy state (a hash written directly with `HSET` in the shape the previous version wrote: state, phone, code, attempts, issue_id, issued_ms, expire_ms; the new reserve helper is not used) verifies with 6;
   a 4 digit text against a 6 digit state, a 6 digit text against a 4 digit state, and a 7 digit text against an 8 digit
   state are `invalid_format`; with 1 attempt left a text of another length is still `invalid_format` and does not lock; expired and already_verified still come first; a pending hash without a `code` field gives `invalid_format` with the attempts unchanged (no script error); a concurrent mix of n wrong codes of the right length and other-length texts decrements exactly n; the existing concurrency tests are repeated with a 4 and an 8 digit code (n parallel wrong codes decrement exactly n,
   one right code wins once).
4. Logs and storage: for 4, 5, 6, 7 and 8 digit codes, a real log capture (Debug, hook installed) of issue and of verify
   with a right code, a wrong code of the same length (`mismatch`) and a code of another length (`invalid_format`) has
   none of the issued code, the entered code or the body; the saved option, the activeflow variables and the
   activeflow event that the webhook sends (the `PublishWebhookEvent` call with `EventTypeActiveflowUpdated` that the existing test captures, parsed as text) hold no code (the existing `codeStaysInTheHandler` test is run for each length, and also asserts that the option of the current action in the saved activeflow holds no code); `logredact` unit tests for 4 and 5 digit registration, the boundary rule and the shape; the whole `logredact` test file is read
   and every assertion that assumed the minimum of 6 is changed to 4.
5. The `bin-ai-manager` catalog test (names of the option fields) is run before the catalog edit (it fails on the new
   field) and after (it passes). The `logredact` benchmarks are run before and after. Verification workflow of each
   changed service (`go mod tidy`, `go mod vendor`, `go generate ./...`, `go test ./...`, `golangci-lint run`) and
   `go test -race ./...` for bin-flow-manager, bin-ai-manager, bin-openapi-manager and bin-api-manager.
6. The existing tests that change are exactly those that assert the 6 digit rule (the two verify format cases, the regex use in
   `Test_smsCodeGenerate_production`, the `smsCodeGenerate` call sites, and the `logredact` assertions of 6): the PR lists them.
   Every other existing test is unchanged and passing; meta golden and the AI catalog test (`TestActionCatalogFieldsMatchOptionStructs`)
   pass with the new field; `go test -race` of bin-flow-manager, bin-ai-manager, bin-openapi-manager, bin-api-manager.
