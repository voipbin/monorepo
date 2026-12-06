# VOIP-1753 websocket duplicate event delivery

## 1. Issue review (re-verified against origin/main f19f5ca42, code read directly)

Evidence tags: [read] code read, [infer] inferred from code, [unverified] not observed.

- Cause 1 [read]: `bin-api-manager/pkg/subscribehandler/webhookmanager.go` `createTopics` builds old-format and new-format topics for one event, and `processEventWebhookManagerRoutingKeyedEvent` calls `PubHandler.Publish` once per topic. For routing-keyed events service == resource (`getServiceNamespace` map keys are all `*-manager`). The deliver-once rule in `pubsubhandler` holds only inside one `Publish` call.
- Scope of cause 1 [read]: only the default branch resources and the prefix forms: `<scope>:<id>`, `<scope>:<id>:<resource>`, trailing colon, partial resource names (`chat` covers chat, chatmessage, chatparticipant; `webchat`). Not affected (one match): a full 4-part old-format id, `...:chatmessage`, `...:webchat_session`, `...:aicall`, `...:aimessage`, direct tokens.
- The observed doubling (interpret, 24 frames for 12 events) is explained by cause 1 alone [infer]: interpret payloads carry no owner, so one routing key, two topics.
- Cause 2 [infer, not observed in production]: `bin-webhook-manager` `publishRoutingKeyedEvent` publishes one AMQP message per routing key (customer, owner, every chat participant) with an identical payload. `sock.Event` has Type, Publisher, DataType, Data only (no routing key, no id). api-manager rebuilds the full topic set for each message. A pod queue bound to several keys of one event therefore multiplies frames per connection; for chat the count grows with the number of participants. The RED unit test (R3) is what proves it.
- No open or merged PR duplicates this (checked); `Publish` callers are only the two sites in `subscribehandler`. `websockhandler` does not use `PubHandler`.

AC mapping: AC1,AC2 -> test T2; AC3 -> T2; AC4 -> T2; AC5 -> T3 (+ T1); AC6 -> T4; AC7 -> T2 (direct token); AC8 -> docs.

## 2. Design

### 2.1 Alternatives
| Option | Verdict |
|---|---|
| Content hash of payload | Rejected: suppresses separately published identical events (AC6) and consecutive identical updates; loss risk. |
| Global (per pod) skip after the first message of an event | Rejected: each message rebuilds topics (participant RPC may fail once and succeed once), so later messages can legitimately reach connections the first did not. Loss. |
| Fix cause 1 only | Rejected: R1/R3 require cause 2. |
| Explicit event uid inside the payload | Rejected: bin-timeline-manager stores the payload as is and exposes it, and the deploy order of the two services cannot be enforced. |
| Optional `event_id` field on `sock.Event` (chosen) | The envelope is not the payload. Old consumers ignore the unknown field. Payload, customer HTTP body, timeline data are unchanged. |

### 2.2 Cause 1: one Publish per message
`PubHandler.Publish(topics []string, message string, eventID string) error`. The subscriber matches when any subscribed prefix matches any topic and then enqueues once. The topic set from `createTopics` is unchanged (R2), including possible duplicates inside it. Publish still always returns nil (as before). `message.topic` (log only) holds the first matching topic. The unrouted branch `processEventWebhookManagerWebhookPublished` also moves to one Publish of its topic set (eventID empty), so its cause 1 duplicates disappear too (same topic union); a test covers it.

### 2.3 Cause 2: logical event identity (event_id on the envelope)
- `bin-common-handler/models/sock.Event` gets `EventID string `json:"event_id,omitempty"``. `notifyhandler` gets one additive interface method `PublishEventWithRoutingKeyAndEventID(ctx, eventType, routingKey, eventID, data)`; `PublishEventWithRoutingKey` keeps its signature and delegates with an empty id. Mock regenerated. No existing method changes.
- webhook-manager `publishRoutingKeyedEvent`: when `len(keys) >= 2` one uuid is generated once and every key's message is published with it (payload bytes untouched, no injection). With 0 or 1 key the id is empty. uuid failure: publish with an empty id (fail open). Customer HTTP body unchanged.
- api-manager: `m.EventID` is passed to `Publish`. Valid when non-empty and at most 64 bytes, otherwise treated as empty. The frame payload is not touched.
- Identity criterion (AC6): only an explicit id makes messages one logical event. Equal content never suppresses; separately published events have different ids. Empty id (single key, old publisher, other service) always delivers.

### 2.4 Per-connection dedup state (pubsubhandler)
`subHandler` keeps a seen set under its existing `s.mu`: a FIFO slice of (id, time), linearly searched (at most the cap). Constants cap 1024 and TTL 30 s are fields set from package defaults so tests can shrink them; the clock is an injectable `now func() time.Time`. `deliver(topics, eventID, msg)` runs entirely inside one `s.mu` critical section in this fixed order:
1. match any topic against any prefix; no match: return (nothing recorded, so a later message of the same event id with a different topic set is unaffected);
2. if eventID != "": evict expired entries (also before lookup, so an entry older than TTL never suppresses), then if the id is present: return;
3. non-blocking enqueue; on drop increment the drop counter and do not record;
4. on success and eventID != "": record, evicting the oldest when over cap.
The non-blocking send is safe under the lock. Lock order is `broker.mu(R)` then `s.mu`, one direction only. Empty eventID never reads or writes the set. Limits of R1: at cap or TTL overflow (about 34 multi-key events per second per connection, or a second message later than 30 s) a duplicate can return; it can never cause loss. A change of subscription within 30 s does not re-deliver an already received event id (accepted). The participant RPC count is unchanged (still one per message).

### 2.5 Build, deploy order, mixed versions
- Monorepo services use a local `replace` of bin-common-handler, so no go.mod version bump is needed. `.circleci/config.yml` path filtering triggers only the pipelines of the changed directories: bin-common-handler (test only, it is not deployed), bin-webhook-manager, bin-api-manager (both auto deploy on main, independent pipelines). Other services do not rebuild or redeploy; they pick up the new field when next built. Their published events carry no event_id (omitempty), JSON wire unchanged. Decoding ignores unknown fields (no DisallowUnknownFields in the sock decode path, checked).
- Any deploy order is safe: new webhook-manager + old api-manager: old api-manager ignores `event_id`, frames identical to today (duplicates remain, no loss, no payload change). Old webhook-manager + new api-manager: no ids, cause 1 fixed, cause 2 duplicates remain. Rollback in any order is also safe. No global on/off flag is added.
- Redelivery of a single-key event by AMQP is out of scope (no id, delivered).

### 2.6 Scope
`bin-common-handler` (`models/sock`, `pkg/notifyhandler` additive method and mock), `bin-api-manager/pkg/pubsubhandler`, `bin-api-manager/pkg/subscribehandler`, `bin-webhook-manager/pkg/webhookhandler/routingkey.go`, `docsdev/source/websocket_overview.rst` plus rebuilt HTML. `websockhandler` untouched. Existing tests to adapt: `pubsubhandler/main_test.go`, `run_test.go`, `subscribehandler/webhookmanager_test.go` (per-topic Publish expectations become one call with the topic slice), webhook-manager routing key tests that compare exact payloads of multi-key events.

## 3. Verify plan
- T1 webhook-manager (RED first): multi-key event (customer+owner, chat with participants, conversation message with owner injection) publishes every message with the same byte-identical payload and the same non-empty event id (via the new notify method); single-key has an empty id; two events differ; customer HTTP body unchanged; participant RPC count unchanged.
- T2 subscribehandler integration with real broker and websocket: one frame for each prefix form of AC1/AC2, old 4-part and new prefix each once (AC3), overlapping prefixes and customer+agent scopes on one connection one frame (AC4), direct-token 4-part unchanged (AC7), `event_type` present and no event_id key in the frame, topic union identical to before (R2).
- T3 AC5 (RED first, cause 2 isolated): subscribe with the exact new-format topic tokens (one matching topic per message, so cause 1 does not contribute); call `processEventWebhookManagerRoutingKeyedEvent` directly from N goroutines with the same payload and event id under `-race -count`; wait for completion, then publish a sentinel (no uid) and read frames up to the sentinel to count deterministically. Two connections (customer scope, agent scope) each get one.
- T4 AC6: same payload with different ids delivered each time; no-id duplicates delivered each time; empty id never recorded.
- T5 pubsubhandler unit with injected clock and small cap: TTL expiry and boundary, cap eviction, drop does not record, non-match does not record.
- T6 too long event id (over 64 bytes) is treated as empty and does not dedup. T7 common-handler: sock.Event JSON omits event_id when empty and round trips when set; the new notify method publishes the id in the envelope; the old method publishes none.
- RED order: tests are first written against a temporary compiling state (new signatures, old behavior: Publish ignores the id and does not dedup) so that the failing assertions, not compile errors, are the RED evidence.
- Service docs sync: `bin-common-handler` docs for the Event model, `bin-api-manager/docs/architecture.md` (event flow) and `bin-webhook-manager/docs/architecture.md` are updated where they describe the envelope or routing.
