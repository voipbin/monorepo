# VOIP-1876 design: on-demand verification by an AI, and an MCP gate

See the analysis next to this file. This document fixes the architecture; the implementation plan fixes files and signatures.

## 1. Overview

```
webchat:  visitor message -> flow -> ai_talk -> ai-manager --(input)--> flow-manager (store, send)
call:     DTMF -> call-manager --(input, ARI time)--> flow-manager
                      |-- DTMF event (with the outcome) --> ai-manager --> AI
AI tool:  request_verification -> ai-manager --(start)--> flow-manager
MCP gate: tools/call -> ai-manager --(get)--> flow-manager
```

flow-manager is the only owner of verification state (its Redis). ai-manager and call-manager never decide a result. The existing send, reserve, attempt functions and limits are reused.

## 2. Verification state

A verification belongs to a **reference**: `call` + call id, or `conversation` + conversation id (webchat conversations of the customer only). The existing store keys take that id, so a call gets the same reserve, code, attempt and verified states as a conversation.

- A call reference is accepted only when the call exists, belongs to the customer and is not ending or ended. A campaigncall id, or another customer's call, fails this and is refused.
- A call id is new for each call, so nothing carries to another call. A verified call state is also refused once the call ended.
- Within one call, a later AI talk or a team member change sees the same state.
- A verified state is used only while it has not expired (explicit time check, in addition to the redis TTL).

One more key per reference holds the **AI session** (`verify:ai:<reference type>:<id>`): the channel to use (sms or email), the phase (`contact` or `code`), the masked target, and for a call the pressed digits. It exists only for a verification that an AI started, so the state of a flow verification action (for example `sms_code_issue` followed later by `sms_code_verify`) is never taken over by the AI path. It expires 15 minutes after the last send, or after the last request of the AI that opened a session or changed its step, longer than the 10 minute life of a code, so no valid code is left without a session. A pressed key does not renew it; only a new code that a typed number asked for does.

A send by the AI path replaces a waiting code of the same reference, including one a flow action sent: there is one code per reference and method, the latest. The send counters and the stored failure of a conversation are shared with the actions.

Session transitions: verified, or a third typed number that cannot be used -> session done (it takes no more digits except late ones pressed before the completion); code expired or attempts used up -> phase `contact` (a new send stays within the limits); a new send -> phase `code`; every send and every phase change clears the pressed digits.

### Limits

Same constants and scripts as the actions: 3 attempts per code, 5 sends per reference, 30 s cooldown, number limits 3 per 10 minutes and 10 per 24 hours per customer and number (shared by webchat and calls), 300 sends per day. The daily counter is per widget for webchat (as now) and per customer for calls, so calling again does not reset it. Email keeps its separate counters, as now.

### Sends

SMS: `MessageV1MessageSendRedacted`, text `Your verification code is <code>`, default source of the customer. Email: `EmailV1EmailSendRedacted`, the default subject and message.

## 3. The AI tool

`request_verification(method: sms | email)`. No number, address or code argument.

- Allowed for normal AIs, not for Insight AIs. `all` does not expand to it; `["all","request_verification"]` and a plain list work. It runs only when the active AI names it.
- Result status: `contact_required`, `code_required`, `verified`, `failed` (with a reason), `not_supported`. Targets are masked (`+82********78`, `j***@example.com`).
- Already verified for the asked method or the other one: `verified`.
- Webchat: the first call asks for the contact (`contact_required`); the server reads it from the next messages. A later call while a code waits answers `code_required`.
- Call, `email`: `not_supported`. Call, `sms`: the code is sent to the other party (source of an incoming call, destination of an outgoing one) when it is a `tel` number in E.164 form. Otherwise, or when the send is refused for the number, `contact_required`: the caller types a mobile number.
- Call again while a code waits for the other party's number (the caller did not get it, or the number cannot receive SMS): after the cooldown the session switches to `contact_required`. Before the cooldown, and while keys are being typed (the last one less than 30 seconds ago), it answers `code_required` and changes nothing; the tool description tells the AI not to call only to check. The waiting code stays usable after the switch (also after a webchat switch of the method): a webchat message with the code is checked, and on the keypad the code followed by `#` is checked. This holds for a typed number too, so a wrong number can be corrected. A wrong code does not end the wait for another contact. In that wait a webchat message is taken only when it holds a contact or a code of the length. A new send that fails after it was reserved removes the earlier code; entering it then fails and a new one is asked for. A pressed key does not extend the life of the session.

## 4. Webchat input

ai-manager calls the input RPC as the first step of `startReferenceTypeConversation`, before any variable is read, prompt substituted or aicall changed, only when the AI names `request_verification`, or for a team (any member can have started a verification; a team conversation is not checked member by member, so nothing else is read). Other AIs are unchanged. flow-manager reads the raw visitor message itself (the message id in the activeflow), classifies it, acts, empties `voipbin.conversation_message.text` when the message was consumed, and returns what happened. If the call or the emptying fails, the AI is not run.

| AI session phase | Message holds | Action |
|---|---|---|
| none | anything | pass to the AI unchanged |
| contact | a phone number (`sms`) or an email address (`email`), alone or inside a sentence | send the code; consumed |
| contact | anything else | pass |
| code | a contact of the session's channel | send again to it (same limits); consumed |
| code | a digit group of at least the code length | consumed; when a group of exactly the code length is found it is checked as the code |
| code | anything else (a question) | pass; no attempt is used |

A digit group is digits that may be split by up to three separators (any Unicode space including newline, tab and no-break space, or `-`, `.`, `,`, `_`, `/`, `(`, `)`, `~`, en dash); full-width digits count as digits. So "the code is 123456" and "123456 5 minutes left?" (joined or not) are both consumed. To find the code, the plain runs of digits are looked at first, then the joined groups, then the leading parts of a group that have the same length (`123 456 5`).

A consumed message is replaced for the AI by a notice with the outcome, followed by the text of the message with every digit group of 4 or more digits and every phone number and email address removed:

```
type: VERIFICATION_EVENT
status: verified
message: the code is [removed], can you check my order?
```

So the AI answers a question that came with the code and goes on with the original request.

A flow verification action placed before `ai_talk` still handles its messages first; if it ends the run, the AI never sees them. Both use one store, so a verification done by either is seen by the other.

## 5. Keypad input

call-manager asks flow-manager about a digit only during an AI talk: the current action is `confbridge_join` and the confbridge it joins has reference type `ai` (call-manager reads its own confbridge; the confbridges of connect, queue, conference and SIP calls have other types). Every other case behaves exactly as before and makes no new request.

- flow-manager keeps the digits of a session in a sorted set scored by the ARI event timestamp, with member `<timestamp>:<digit>`, so redelivered or reordered events give the same result on any replica.
- Code phase: complete when the set holds as many digits as the code; `#` is ignored. Contact phase: the number is typed with the country code and ends with `#`. Because `#` can be handled before an earlier digit, flow-manager waits one second before reading the set, after `#` and after the last digit of a code (so a late `*` still counts). The number is normalized by the same function as the actions.
- `*` removes the digits pressed at or before it (by timestamp), so the person can start again. Digits are also discarded after 30 seconds without a new one.
- Completion is claimed by one Lua script (read and remove), so exactly one handler checks or sends. Digits with a timestamp at or before the last claimed or cleared one are dropped.
- One input of a call is waited for and handled at a time. A wait key with an expiry is taken when an input is complete, kept by the claim and freed when the input is handled. Meanwhile keys are only added. When an instance dies, the key expires (3 seconds during the wait, 12 seconds during a send or a check) and a later key is handled again; while the session asks for a number that is the next `#`.
- A typed number that cannot be used (`invalid_number` or `destination_not_allowed`, also a `#` with nothing before it) is counted in the session. The third one ends the verification with `failed`: the session is done, a waiting code can no longer be entered, and later keys are normal keys. A sent code or a new session starts the count again.
- The response says whether the digit was consumed and, when a step finished, the outcome. call-manager then does not write `voipbin.call.digits`, does not run `digits_receive` or `talk` handling, and publishes the DTMF event with a `verification` field (consumed, status, reason, masked target, remaining attempts).
- ai-manager never passes a consumed digit to the AI; when the field has a status it sends a notice to the AI instead. A DTMF event without the field goes to the AI as today.
- When the digit RPC fails in that state, call-manager treats the digit as consumed with no status: the digit must not leak into variables or the AI. The one exception is "no such route" (404), which only a flow-manager without the verification answers: the digit is a normal key, and ai-manager handles a webchat message as before. flow-manager never answers a verification request with 404 for any other reason. The MCP gate refuses on every error.
- call-manager removes the digit from the log fields of the DTMF path (including the ARI event field).

Which call is waiting is known only from the store (the answer of the RPC), so call-manager keeps no state.

## 6. `verify.*` protection

The prefix is compared case-insensitively after trimming.

- `POST /v1/variables/{id}/variables` (AI `set_variables` and every other service): the request is refused, like the reserved Poppy prefix.
- `variable_set`: the action is skipped with a warning.
- `sanitizeInitialVariables` (call and activeflow creation): the keys are dropped.
- AI `set_variables` also refuses the prefix itself.

flow-manager's own writes and the inheritance to `on_complete` flows are unchanged, so the existing actions work as before.

## 7. MCP gate and identity

MCP server field `require_verified_visitor` (default false; omitted in PUT keeps the value). Migration: one `ADD COLUMN ... NOT NULL DEFAULT 0`.

Before `tools/call` to a server with the field set:

| AI call reference | Gate |
|---|---|
| call | allowed only when that call is verified |
| conversation (webchat) | allowed only when that conversation is verified |
| conversation (other channel), contact_case, task, none | refused |

An empty id, a refused reference, a read error, an expired state, another customer's call: refused, and no request goes to the server. Only the store decides; AI messages and variables are not used. SMS or email verification is enough; both are passed when both are verified.

Identity goes in the MCP `_meta` object of `tools/call`, never in `arguments`:

```json
{"name": "lookup_order", "arguments": {"order": "A-1"},
 "_meta": {"voipbin.net/verified_visitor": {"phone_number": "+821012345678", "email": "visitor@example.com"}}}
```

Only the verified fields are present, with the full E.164 number and address (not the masked form). Built-in carrier servers get no identity. `tools/list` is unchanged: the AI can see tool names before the verification.

## 8. The 11 open problems

1. Daily limit for calls: per customer, 300 per UTC day, with the per number limits.
2. Other party number: source for incoming, destination for outgoing; only `tel` in E.164; else keypad. The call is read and checked for customer and status.
3. Keypad number: country code first, `#` ends; `+` is added.
4. Order and duplicates: ARI timestamp as score and member, claim by script, settle time after `#`.
5. How call-manager knows: it asks per digit during `confbridge_join`; no local state.
6. Webchat classification: table in section 4; a question is not an attempt.
7. Flow node and AI tool in one conversation: shared store, separate AI session key (section 4).
8. AI change within a call: same call id, same state; a new call starts from nothing.
9. Identity: MCP `_meta`, not arguments; not for carrier servers.
10. Telling the AI: the replaced webchat message, and a notice from the DTMF event on calls, both run the AI.
11. Log redaction: this change adds no log of a message, a key, a code or a full phone number or email address, and the existing redaction rules are unchanged.

## 9. Rollout and rollback

Deploy order: flow-manager, call-manager, ai-manager, pipecat-manager, api-manager, then the frontend. With the new RPC missing the tool answers failed and the gate refuses. The MCP field and the tool can be set only through api-manager, so it is deployed after ai-manager. Before rolling ai-manager back, disable the MCP servers that have the field set; prefer to fix forward.

While flow-manager cannot answer, digits pressed during an AI talk reach neither the AI nor the variables, also for an AI without the tool.

While old and new flow-manager instances run together (a deploy or a rollback), an input that reaches an old one is handled as without a verification, also when a new one holds a session.

### Known limitations

- Keys pressed while an input of the call is handled may have to be typed again: the handling can drop them, and a `#` alone then counts as a number that cannot be used.
- A code typed with a wrong length while the session asks for a number counts as a number that cannot be used.
- When the AI calls the tool again after the cooldown and nothing has been typed for 30 seconds, the step changes to the number, and a waiting code then needs `#`.
- A session that asks for a number after an expired or locked code keeps its remaining life, which can be short.
- When a send takes longer than the request timeout of the caller, the AI is not told the outcome.
- A party that sends DTMF only in band cannot type (as for other keypad features).

## 10. Schema impact

- Destructive: no (one column added).
- Old and new: old code ignores the column (explicit column lists); new code with the old schema cannot happen (the migration runs before the service listens).
- Lock and duration: `ALGORITHM=INPLACE, LOCK=NONE` on a small table. Measured on a scratch table with 100,000 rows: up 0.1 s on MariaDB 12.3 and 22 s on MySQL 8.0 (rebuild, reads and writes go on), down 0.1 s and 9 s.
- Rollback: the previous image starts on the new schema (the migrator does nothing when the database version is newer than its files), and the column can stay. `migrate force <version>` is only the recovery of a migration that failed and left the version dirty: force 6 when the column exists, force 5 when it does not (running the `ADD COLUMN` again on an existing column fails).
- Data loss: none; the down migration drops the column and its settings.

## 11. Out of scope

Frontend (separate change), hiding the tool list before verification, keeping already received MCP results out of the AI history.
