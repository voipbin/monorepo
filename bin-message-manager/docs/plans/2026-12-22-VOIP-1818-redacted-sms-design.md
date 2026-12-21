# VOIP-1818 Redacted SMS body (internal route)

## 1. Problem

A sign-in code that a service sends as an SMS must not stay readable in the customer's message records, webhooks, events and logs. Today `POST /v1/messages` stores the text in `message_messages.text`, publishes it in `message_created`, `message_updated` and `message_deleted`, returns it from `GET /v1/messages`, and writes the request body to the debug log of `processRequest`.

## 2. Goals

1. An internal RPC route sends an SMS whose stored text is a fixed placeholder. The provider still receives the real text.
2. The placeholder is the only text in the database, the cache, the events, the webhooks, the websocket fan-out, the timeline archive, the RPC response and the logs of this service.
3. Segment count, message type (sms or mms promotion), balance check and `Target.Parts` are decided from the real text, so billing is unchanged.
4. The public API cannot select the route. Every existing send path is unchanged.

## 3. Non-goals

- The webchat `sms_code` action, `SendMMS`, and the logs of the callers.
- Messages stored before this change.
- A caller for the new route (added where it is used).
- Redacting inbound messages.

## 4. Decisions

| # | Decision | Reason |
|---|---|---|
| D1 | New route `POST /v1/messages/redacted`, same request body as `POST /v1/messages`, no new field | A new field on the existing route is ignored by an older instance during a rolling deploy, which would store the text. An older instance answers 404 for a route it does not know, the same reason the MMS route is separate. The 404 protects the stored text only: an older instance still writes the request to its debug log before it routes (see section 6). |
| D2 | Stored text is the constant `[redacted]` (`message.TextRedacted`) | A fixed value shows no length. The segment count (1 to 10) stays in `Target.Parts` because billing needs it. |
| D3 | The text is replaced when the `Message` is built (`create`), before `dbCreate` | Every later read, event and log field (including the `message` log field of `dbCreate`) already holds the placeholder. No later layer has to remember to redact. |
| D4 | The real text lives only in the arguments of the dispatch goroutine | The dispatch never reads the text back from the database. Nothing is stored for a retry. A process that stops during the dispatch does not resend. Invariant: no code path reads `Message.Text` from the database or the cache to send it; `finalWrite` and `publishUpdated` read the row only to publish it. |
| D5 | The handler of the new route does not log the request, the body or the text length. `loggableRequest` clears `Data` for the new URI. `Send` and the new `SendRedacted` share one internal function with a `redact` argument; when it is set, the function skips the `message_len` debug log and the stored text is the placeholder | The debug log of `processRequest` and the `request` log field would otherwise carry the body, and `Send` logs the exact length. |
| D6 | `bin-common-handler` gets `MessageV1MessageSendRedacted` with the signature of `MessageV1MessageSend` | The caller needs a typed client. The caller must not retry on the ordinary route when the redacted route answers 404. |
| D7 | The public API (`bin-api-manager`) is not changed | It only calls `MessageV1MessageSend` with fixed arguments; there is no way to reach the new route. |

## 4.1 Alternatives considered

- Existing route plus a field: rejected (D1), an older instance would store the text.
- Empty string or a hash instead of a fixed value (D2): an empty text looks like a bug to a customer and a hash of a short numeric code can be guessed by brute force. A fixed value is neither.
- Redacting at publish or at log time instead of at creation (D3): the row, the cache, the `List` and `Get` responses and every future log field would each need their own redaction. Redacting once, when the stored message is built, covers them all.

## 5. Leak paths and result

| Path | Result |
|---|---|
| database row, cache, `List`, `Get`, `MessageListByProviderReference` | placeholder (D3) |
| `message_created`, `message_updated`, `message_deleted`, webhook, websocket fan-out, timeline archive, conversation record of an outbound message | placeholder, published from the stored row |
| RPC response | placeholder |
| `processRequest` request log, handler logs | no body (D5) |
| handler `request` log field of a failed send (`messages.go` `Errorf`) | the new handler does not put the request into its log fields |
| JSON parse failure `Debugf` that prints `m.Data` | the new handler logs the error only, not the data |
| `dbCreate` log fields | placeholder (D3) |
| provider request | real text (D4) |
| provider error log | provider error code and description only; long digit runs are replaced (existing behavior) |

## 6. Compatibility and rollout

- Existing routes, request types and handler signatures other than the interface addition are unchanged.
- The route is added to message-manager first. A caller is added only after message-manager with the route is deployed, so a caller never reaches an instance that does not know the route. This order also keeps the request body out of the debug log of an older instance, which logs every request before routing it.
- `bin-common-handler` change: one interface method, its implementation and the regenerated mock. Consumers need no code change: no hand-written type implements the interface (the only other implementation of `MessageV1MessageSend` is the generated mock, checked with a search of all modules), so a new interface method breaks no build.
- Service documents: `docs/architecture.md` (routing table) and `docs/domain.md` (the placeholder and the send flow) are updated with the code.
- No new environment variable, no migration, no flag.

## 7. Verification plan

- Redacted send: stored `Text` is `[redacted]`; `MessageCreate` argument, the `message_created` payload and the response never contain the real text; the provider receives the real text; `Parts`, type, balance check type and count follow the real text for one segment and for a promoted multi-segment text.
- Debug-level log capture across the route handler and the send path contains neither the real text nor an exact length.
- A first provider that is rejected and a second provider that accepts both receive the real text, and `finalWrite` and `publishUpdated` publish the placeholder from the stored row.
- Ordinary `Send` and `SendMMS`: stored text is the real text (unchanged).
- Route table: `/v1/messages/redacted` reaches the new handler, `/v1/messages` and `/v1/messages/mms` are unchanged; `loggableRequest` clears the body only for hooks and the new route.
- Request handler: the request carries the same JSON shape on the new URI.
