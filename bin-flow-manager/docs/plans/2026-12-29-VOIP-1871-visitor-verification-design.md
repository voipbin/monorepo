# VOIP-1871: visitor_verification, one action for webchat SMS and email verification

## Problem

Verifying a webchat visitor takes three actions (`verification_check`, `phone_number_collect` or `email_collect`,
`sms_verification` or `email_verification`) and six connections. The layout is long, and the method of the check and
of the verifying action have to be set to the same value by hand.

## Goal and non-goals

Goal: one action, `visitor_verification`, with the option `method` (`sms` or `email`) and two exits: `next_id` (the
visitor is verified) and `failure_target_id`.

Non-goals: no change of the existing actions, their stores, limits, variables or prompts. No new redis key, setting,
database change or metric. No contact option: the visitor always types the contact.

## Option

| key | method | rule | default |
|---|---|---|---|
| `method` | both | `sms` or `email`, required | none |
| `source` | sms | address of a number of the customer | the default outgoing number |
| `subject` | email | up to 200 characters after the substitution | `Your verification code` |
| `message` | both | up to 300 (sms) or 5000 (email) characters after the substitution; without `${verify.code}` the code is added at the end | sms: the code; email: `Your verification code is ${verify.code}.` |
| `code_length` | both | 4 to 8, 0 is omitted | 6 |
| `max_attempts` | both | 1 to 3, 0 is omitted | 3 |
| `max_retries` | both | 0 to 4, 0 is no send again | 1 |
| `code_timeout` | both | 10 to 600 seconds, 0 is omitted | 600 |
| `prompts` | both | `ask_contact`, `invalid_contact`, `code_sent`, `wrong_code`, `waiting`, `no_resend`, `retry`, `verified`, `failed`; 300 characters; omitted is the default text, empty sends nothing | the default texts of the method |
| `failure_target_id` | both | another action | none |

An option of the other method (`source`, `subject`) is ignored and not checked. `waiting` and `no_resend` are used by
email only. The default of `verified` is new: `Thank you. You are verified. How can we help you?`, because the run
ends after it. It is also the text that replaces a `verified` prompt that is too long or can not be substituted.

## One step per visitor message

The order of the decision: option, text of the visitor, conversation, failure record, stored state.

| state | handling |
|---|---|
| option not usable | end the run, no text, no failure target. The text of the visitor is still read to empty it; a failed read is the next row. Without a known `method` no method counter is raised and only `verify.issue_result` and `verify.issue_reason` are written |
| text can not be read | error, the activeflow stops |
| not a webchat conversation of the customer (also when it can not be read) | failure target or end; no text, store not touched |
| failure record of the conversation | failure target or the `failed` text |
| verified (read at the start of the run) | send nothing, go to the next action, the text of the visitor stays |
| code waiting (also expired) | the rules of the method: check, or send again |
| none | a valid contact: send a code (`code_sent`); a malformed one: `invalid_contact`; else `ask_contact`; end the run |

An unknown key of `prompts`, a missing or unknown `method` and a value out of range are refused when the flow is
saved.

In every state the handler registers the text of the visitor for log redaction when it has the shape of a code, of a
phone number or holds an email address, also in the verified state where the text stays.

With no code waiting, the handler decides what the text is before it calls an issue function (those answer a missing
contact with `retry`): for `sms` as `phone_number_collect` does; for `email` as `email_collect` does, that is a text
without `@` gets `ask_contact`, otherwise the address is read from the visitor message itself, a failure to read it
ends the run with no text, and a text that is not one plain address gets `invalid_contact`.

Going to the next action has exactly one condition: the state read at the start of the run is verified. A run that
verifies the visitor sends `verified` and ends. A run that finds out in the middle that another message verified the
conversation ends with no text.

## Approach: the existing functions with a marker on the run

The issue, check, limit, failure and prompt functions of `sms_verification` and `email_verification` are reused. The
new handler builds the run of the method (`smsVerificationRun` or `emailVerificationRun`) with its existing option
struct filled from the new option, and sets `visitor` on the run. The marker changes only these points; with the
marker false the behaviour is the same as before:

1. A verified outcome found during the run ends the run instead of returning to the next action. The rule sits at
   the two places where the existing functions return to the next action: the success (or already verified) answer of
   the check, and `smsVerificationVerifiedElsewhere` / `emailVerificationVerifiedElsewhere`. Every other way there
   goes through the second one: the reserve says already verified, the failure record is refused, and a check that
   finds no state and reads the state again (`*VerificationAfterNone`). With the marker set neither place can return
   without ending the run. After a successful check of this run the `verified` text uses the new default.
2. A limit refusal, and an email code that expired during the check, read the state again: when it is verified the
   run ends with no text.
3. The destination of an email code is the address that the visitor typed in this message, marked as typed by the
   visitor, also when the waiting code was sent to an address that another flow decided.

Alternatives not taken:

- Expanding the action into the three actions at execution time: the existing actions continue to the next action in
  the message that verifies, and the stack would hold actions that the customer did not write.
- A second copy of the two handlers: two places to keep the rules of the gate.

Two pieces of the existing handlers move into functions so that both callers use them: the handling of a waiting
email code, and the reads of the failure record and of the state.

## Text of the visitor

The new action does not run `phone_number_collect` or `email_collect`, so it handles the variable itself. The new
handler empties the variable once, as soon as it knows that the
run does not start verified (option not usable, conversation not accepted, failure record, any other state), when the
text is or holds a code, a phone number or an email address, holds `@`, or holds four or more digits. The handler
keeps the text in memory for the rest of the step. When the variable can not be emptied the handler returns an error
and the activeflow stops.

The default of `max_retries` (1) and of `code_timeout` (600) are filled by the new handler, because the SMS functions
read an omitted value as 0 and 300 seconds. The action never writes the contact to its option.

## Other places

- `substituteActionOption`: the prompts stay templates and `${verify.code}` survives in `message` and `subject`.
- `pkg/logredact`: the option of the new type is masked like the ones of the other verification actions.
- Registration: type list, media type `none` (never skipped by reference type), meta `sensitive`/`continue`, option
  struct, save validation, execute switch. The dispatch metric has one target per type: `conversation-manager`. The
  steps of the action are counted in the existing `sms_verification_total` and `email_verification_total` with the
  same outcomes as the steps of the existing actions, plus the contact steps (`ask_phone`, `invalid_number`,
  `ask_email`, `invalid_email`) and the verified state at the start. `docs/operations.md` says that these counters
  cover both actions of a method.
- OpenAPI, the AI flow builder catalog, the API contract test, service and public documents, one example flow per
  method.

## Risks

- An older flow-manager skips an unknown action, so the gate of a flow with the new action is open while versions are
  mixed and after a rollback. Prefer a forward fix.
- The state is shared with the existing actions of the same method. The documents say not to combine the new action
  in one conversation with a verification that pins the contact.
- Each send is billed. The limits are the existing ones.
