# VOIP-1871: implementation plan

Design: `2026-12-29-VOIP-1871-visitor-verification-design.md`. Paths are relative to the repository root.

## 1. Tests first (`bin-flow-manager/pkg/activeflowhandler/actionhandle_visitor_verification_test.go`)

The worlds of the existing SMS and email tests are used (miniredis store, real variable and stack handlers, request
mocks). Their two action switches get a case for the new type; no assertion of an existing test changes. Layout:
`[visitor_verification (next = M, failure_target_id = F), M, stop, F]`.

| check | test |
|---|---|
| full SMS path: ask, malformed number, code sent, wrong code, resend after the attempts, expiry, success, failure | table of messages with expected outcome, prompts and variables |
| full email path: ask, malformed address, code sent, waiting, resend, expiry, success, failure, message read failure | same |
| the message that verifies does not reach M; the next one does and its text is unchanged | both methods, also a number, a code and an address as the next text |
| the other method does not pass | verified by sms, `method: email` asks, and the reverse |
| never M when not verified | store errors (progress, failure, reserve, attempt, fail), conversation errors, not a webchat conversation, bad option, send errors, with and without `failure_target_id` |
| found verified in the middle of a run ends silently | hooks in the fake store that verify before reserve, attempt, fail and before the second progress read |
| defaults: omitted `max_retries` is 1 and `code_timeout` 600 | SMS, also the 0 values |
| the default `verified` text, also for a prompt that is too long or can not be substituted | both methods |
| the waiting code of a fixed address goes to the typed address | email |
| the variable of the text is emptied at every unverified end; emptying failure is an error | both methods |
| debug log buffer and the stored action have no code, number or address | both methods, run through `ExecuteNextAction` so that `CurrentAction` and `ExecutedActions` are captured from the stored update |
| the text of the visitor can not be read: error, no text sent, never M | both methods and the bad option run |
| a `phone_number` or `email` key left in the option is not used | both methods, the code goes to the typed contact |
| `verify.issue_reason` of a bad option | `invalid_code_length` for the length, `internal` otherwise, as the existing actions |
| concurrent messages: one send, no run that verified or found verified reaches M | `-race` |

Also `models/action/option_validate_visitor_test.go` (table of the save validation), a refused save in
`pkg/actionhandler/validate_test.go`, one row in
`meta_golden_test.go`, `pkg/logredact` test, substitution test, `example_flow_test.go` for the two new examples.

## 2. Code (`bin-flow-manager`)

1. `models/action/action.go`: `TypeVisitorVerification = "visitor_verification"`, in `TypeListAll`, media `none`.
2. `models/action/option.go`: `OptionVisitorVerification` (`method`, `source` with `ref:"address"`, `subject`,
   `message`, `code_length`, `max_attempts`, `max_retries *int`, `code_timeout`, `prompts`,
   `failure_target_id` with `ref:"action"`) and `OptionVisitorVerificationPrompts` (9 keys, `*string`).
   `option_registry.go`, `meta.go` (sensitive, continue).
3. `models/action/option_validate.go`: `ValidateVisitorVerification(option, ownID)`: `method`, `code_length`, the
   counts, `message`, `source` (sms) or `subject` (email), the 9 prompt keys, the failure target.
4. `models/verification`: `PromptKeyAskContact`, `PromptKeyInvalidContact`, `VisitorVerificationPromptKeys`,
   `VisitorVerifiedPrompts`.
5. `pkg/activeflowhandler`:
   - `visitor bool` on the two run structs.
   - `smsVerificationStoredFailure`, `smsVerificationProgress`, `emailVerificationStoredFailure` (the reads of the
     handlers, moved), `emailVerificationPending` (the waiting case of the email handler, moved).
   - `smsVerificationVerifiedExit` / `emailVerificationVerifiedExit`: visitor ends the run, else empties the text as
     before. Used by the check success and by `*VerifiedElsewhere`. The `verified` prompt uses
     `VisitorVerifiedPrompts` for a visitor run.
   - `*VerificationRefused` and the expired case of the email check: a visitor run that reads verified goes to
     `*VerifiedElsewhere`.
   - `emailVerificationDestination`: a visitor run returns the typed address, from the visitor.
   - new `actionhandle_visitor_verification.go`: `actionHandleVisitorVerification`, the option load (the key of the
     other method is removed before parsing and the option struct has no contact field; SMS defaults 1 and 600 are filled; a bad
     `code_length` keeps its own reason), `visitorScrubText`, and one
     function per method with the order of the design.
   - `execute.go` case (an error stops the activeflow), `main.go` dispatch target `conversation-manager`,
     `substituteActionOption` case with `message` and `subject` as text keys.
6. `pkg/actionhandler/action.go`: validation case. `pkg/logredact/main.go`: type and marker.

## 3. Other services

- `bin-openapi-manager/openapi/openapi.yaml`: enum and var name, `FlowManagerActionOptionVisitorVerification`, the
  list of options; regenerate `gens/models`. `bin-api-manager`: regenerate, contract test of the option and type.
- `bin-ai-manager/pkg/actioncatalog/main.go`: entry that tells the builder to use this action for a new webchat
  verification, and one sentence in the entries of the three-action layouts that points new flows to it; test;
  builder catalog test.

## 4. Documents

`bin-flow-manager/docs/domain.md`, `architecture.md`, `operations.md` (counters, older versions skip the action,
forward fix), `docs/examples/visitor-verification-sms-flow.json` and `visitor-verification-email-flow.json`,
`bin-api-manager/docsdev/source/` `flow_overview`, `flow_struct_action`, `flow_tutorial_scenario`,
`variable_variable`, clean Sphinx build.

The public documents say: the message that verifies does not run the main flow; the resend and expiry rules of the
two methods (never that an expired SMS code can be replaced); the limits; `on_complete_flow` runs also for messages
before the verification, so nothing that needs it belongs there; do not mix with a verification that pins the contact
in the same conversation; an empty `verified` text leaves the visitor without an answer.

## 5. Verification

Per changed module `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run`,
`go test -race` for `pkg/activeflowhandler`, root `scripts/check-*.sh`, and after the commit `python3 scripts/go-coverage.py` (it measures committed content).
