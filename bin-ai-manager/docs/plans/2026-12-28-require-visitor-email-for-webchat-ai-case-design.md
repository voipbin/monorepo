# Require the visitor's email address for web chat AI cases (VOIP-1854)

## Problem

The AI tool `case_create` does not look at whether the visitor gave an email address. A web chat visitor is identified only by a session id, which cannot be used to reach them again, so a case opened without an address has no contact.

## Goals

1. In a web chat conversation, `case_create` creates a case only when the visitor typed an email address in that conversation.
2. The address is in the case `detail`.
3. The request that creates a case or a case note is not written to the logs with its content.

## Non-goals

- Calls, SMS, LINE, WhatsApp and KakaoTalk keep their current conditions and results.
- No AI setting and no global flag.
- The `case_create` flow action is unchanged: the customer places it in the flow on purpose.
- No check that the address belongs to the visitor, and no list of blocked addresses. The email verification flow actions are the way to prove ownership.
- No database, API or shared library change.

## Decisions

### D1. When the check applies

The AIcall reference type is `conversation` and the conversation `type` is `webchat`. The conversation is already read to derive the peer and self addresses, so no extra request is needed. The check is in the AI tool only, after the existing checks (supported reference type, CRM eligible peer, a case already recorded in this activeflow) and before the create request. A second request from the same conversation still finds the address typed earlier and receives `CASE_ALREADY_EXISTS` as before.

### D2. Where the address comes from

The messages stored by conversation-manager, filtered by conversation id, customer id, direction `incoming` and not deleted. Messages written by the AI or by an agent do not count. Flow variables and AI messages are not used: the email verification actions clear the variable that carries the visitor's text.

### D3. Limit

One request for the newest 100 incoming messages, no paging. If none of them holds an address, no case is created; a visitor who types the address again is then inside the window. If the request fails, no case is created.

### D4. Finding an address in text

The candidate pattern is ASCII only: `[A-Za-z0-9._%+'-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+`. Leading `.` and `'` and trailing `-` are removed. A candidate that is only part of a longer address is dropped: one that directly follows a non-ASCII Latin letter, or is directly followed (after an optional `.` or `-`) by a non-ASCII Latin letter or by `_` and an ASCII letter or digit. The same holds for a decomposed letter (a Latin letter with combining marks); variation selectors, which follow emoji, do not count. Each candidate must pass `normalizeDraftEmailAddress` (the address rule already used for email drafts), which also lower-cases it.

The pattern stops at punctuation, `=`, angle brackets and Hangul, so `mail=kim@example.com` and an address followed by a Korean particle give `kim@example.com`. The `EmailPattern` of flow-manager is not reused: it is meant to hide text that looks like an address and keeps `mail=` and the particle in the match. The code has one user, so it stays in bin-ai-manager.

Known limits (ownership is not checked, so no further rules are added): a local part with another character outside the pattern (for example `#` or a typographic apostrophe) is read from after that character; a word written right after a full stop without a space is read as part of the domain; a markdown underscore before the address stays in it.

### D5. What goes into `detail`

The addresses in `detail` are read with the same function and compared as whole addresses (case ignored).

- One of them is an address the visitor typed: `detail` is not changed.
- Otherwise: `Email: <address>` is put in front of `detail` (on its own line), where `<address>` is the last address of the newest visitor message that has one.

### D6. Result of a refusal

`failed`. The two existing refusals with `success` (reference type, peer type) are permanent: nothing can be done about them. This one is corrected by the visitor typing an address, and `success` invites an assistant without specific instructions to say the case was opened. The messages start with `No case was created` and hold no address:

- No address: `No case was created: the visitor has not typed an email address in this web chat. A case can be created only after the visitor types their email address in a chat message.`
- Messages not readable: `No case was created: the messages of this web chat could not be read, so the visitor's email address could not be checked.`

### D7. Expected results

| Situation | Result |
|---|---|
| No address typed, or only an invalid one | refused |
| Address only in AI or agent messages | refused |
| Address typed in an earlier message | created |
| The AI writes an address the visitor never typed | created, the visitor's address is put in front; both remain |
| The visitor corrects the address and the AI writes the old one | created, `detail` unchanged (the old one was typed by the visitor) |
| The visitor's last address is someone else's | created; if the AI wrote no visitor address, that last one is put in front |
| The visitor typed their own and someone else's address and the AI wrote only the other one | created, `detail` unchanged |
| `n@example.com` in `detail`, visitor typed `john@example.com` | different addresses; the visitor's one is put in front |

### D8. Logs

ai-manager does not log the messages it reads or the addresses it finds.

contact-manager: for `POST /v1/cases` and `POST /v1/cases/{id}/notes` the log entry of the request dispatcher holds only the URI, method, publisher, data type, request id, body length and, for the response, status code, data type and body length. The same applies to the handlers' own request log. The choice of the routes uses the same patterns and method as the dispatch.

### D9. Tool description

The description says that the email address is needed in web chat only, that calls, SMS and messaging apps do not need one, and what to do when the assistant cannot tell which channel it is on (call the tool; the result says when an address is missing). "Do not retry on failure" is narrowed to the case that already exists.

The one line catalog entry in `builderhandler/prompt.go` is not changed: it only lists what the tool does, the running assistant reads the tool description, and a change of the builder prompt needs the model evaluation of its review checklist.

### D10. Documents

`ai_struct_tool.rst` (the `case_create` section, including its note about retrying) and `ai_overview.rst` (the conversation tool table), with the built HTML.

## Risk

- An assistant whose own instructions say not to call the tool again after a refusal does not recover in that conversation by itself. Instructions that ask for the address before the first call make the refusal rare.
- A customer who collects only a phone number in web chat can no longer open a case with the AI tool.
- One more request for each web chat case.
- Rollback is a revert: no contract changes. The two services can be deployed and reverted independently. A `detail` line already added to a case stays.

## Implementation plan

### bin-ai-manager

New file `pkg/aicallhandler/visitor_email.go`:

- `caseCreateVisitorMessageLimit = 100`, the two refusal messages of D6, the pattern of D4.
- `findEmailAddresses(text string) []string`: the valid addresses of a text in the order written, normalized (D4).
- `(h *aicallHandler) getVisitorEmails(ctx, c) (typed map[string]bool, latest string, err error)`: one `ConversationV1MessageList(ctx, "", 100, {conversation_id: c.ReferenceID, customer_id: c.CustomerID, direction: incoming, deleted: false})`. A row whose direction is not `incoming` is skipped as well. Rows come newest first; `latest` is the last address of the first row that has one.
- `caseDetailWithEmail(detail string, typed map[string]bool, latest string) string` (D5): `Email: <latest>` alone when `detail` is empty, else followed by a newline and `detail`.

`pkg/aicallhandler/tool.go`:

- `deriveCaseEndpointsForAIcall` also returns the conversation type (empty for a call). The existing test only changes its call statement.
- `toolHandleCaseCreate`: after the activeflow variable check, when the type is `webchat`: lookup error gives the "not readable" refusal (the error is logged, no message content), no address gives the "not typed" refusal, otherwise the create request gets the detail of D5.

`pkg/toolhandler/definitions.go`: `case_create` description (D9).

Tests:

- `findEmailAddresses`: the six forms of the requirements (trailing `.` and `!`, a Korean particle before and after, `mail=`, angle brackets), several addresses, quotes, truncated candidates, invalid addresses.
- `toolHandleCaseCreate` for web chat: every row of the D7 table, the exact filters and limit, lookup error, no create request on refusal, no address in the result message, no address, name or detail in the logs at debug level, `CASE_ALREADY_EXISTS` passed through.
- The detail of the create request is asserted as an exact string. One case has two addresses in the newest message and another in an older one. The "AI or agent only" case returns an `outgoing` row from the mock.
- The other conversation types (message, line, whatsapp, kakaotalk) create without reading messages; a case already recorded in the activeflow reads no messages. Existing assertions are not changed.

### bin-contact-manager

- `pkg/listenhandler/main.go`: `isCaseContentRequest(m)` (POST with `regV1Cases` or `regV1CasesIDNotes`), `requestForLog(m)` and `responseForLog(m, res)` (D8). The dispatcher builds its log entry and its response log with them.
- `pkg/listenhandler/v1_cases.go`: the two POST handlers log `requestForLog(req)`.
- Test: both routes through `processRequest` at debug level, success and failure of the case handler, no body content in any log line (the returned case and note carry markers that differ from the request, so the response log is checked on its own); another route still logs its request as before.

### Documents and verification

- `bin-api-manager/docsdev/source/ai_struct_tool.rst`, `ai_overview.rst`, clean Sphinx rebuild.
- `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run` in bin-ai-manager and bin-contact-manager, `python3 scripts/go-coverage.py`, the repository check scripts.
