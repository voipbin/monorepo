# VOIP-1794: subscribe event processing instrumentation (M1-M5)

## 0. Status of this document

Sections 1 to 3 are the three stages of the design-first process (issue analysis, design, detailed design).
Section 4 is the final metric table that is filled with the observation points (file:line) after the code is written.

## 1. Issue analysis

### 1.1 Ticket review (the claims of the request were assumed wrong and checked against origin/main)

| Claim | Result | Evidence |
|---|---|---|
| Existing subscribe and ARI timers observe `elapsed.Milliseconds()` into buckets 50..3000 | Confirmed | `bin-call-manager/pkg/subscribehandler/main.go` `promSubscribeProcessTime`, `promARIProcessTime`, `processEvent`; `asterisk_proxy.go` `processEventAsteriskProxy` |
| `consumeMessageWorker` has no measurement outside the handler timer | Confirmed | `bin-common-handler/pkg/rabbitmqhandler/consume.go`; `metrics.go` has only retry, drop, publisher, replier and rpc metrics |
| `amqp.Publishing.Timestamp` can give the queue sojourn time | **Wrong at the needed precision** | The AMQP 0-9-1 timestamp is a POSIX time in whole seconds. `amqp091-go` v1.14.0 writes `uint64(Timestamp.Unix())` (`write.go`). A sojourn in the millisecond range cannot be read from it |
| `ari_event_listen_total` labels are swapped | Confirmed (out of scope, not fixed) | labels are `{"type","asterisk_id"}` but the call is `WithLabelValues(event.AsteriskID, string(event.Type))` |
| No sibling change conflicts | Confirmed | No open PR touches the files; the last commits on these paths are VOIP-1782, 1783, 1786, 1788 (merged) |

Correction applied to M3: the publish time is carried in a message header (`x-published-at-ns`, int64 unix nanoseconds)
instead of `amqp.Publishing.Timestamp`. The intent (queue sojourn per queue) is unchanged.

### 1.2 Findings that shape the design

1. `consume.go` has two worker types. The event worker (`consumeMessageWorker`) acks after the callback and has the retry path
   (`ackOrRetry`). The RPC worker (`consumeRPCWorker`) acks before the callback.
2. The retry path copies the delivery headers into the delayed copy (`cloneHeaders`). A copied publish-time header would turn
   the intentional retry delay (seconds to minutes) into a false queue sojourn, so it must be removed from the copy.
   Delayed publishes (`x-delay`) have the same problem, so they are not stamped.
3. Publish paths that build an `amqp.Publishing` (the stamp is put by the caller, never inside `publishExchange`, because `publishExchange` also
   carries the delayed publishes and the retry copy of `ackOrRetry`, and `EventPublish` passes nil headers to it):

   | Path | Stamp | Reason |
   |---|---|---|
   | `EventPublishOnPublisherChannel` (`publisher_channel.go`) | yes | event, no intentional delay |
   | `EventPublish` (`publish.go`, through `publishExchange`) | yes, by the caller | event, no intentional delay |
   | `RequestPublishOnRPCChannel` (`rpc_channel.go`) | yes | RPC request |
   | `RequestPublish` (`publish.go`) | yes | RPC request |
   | `EventPublishWithDelay`, `RequestPublishWithDelay`, the two `...WithDelayOnPublisherChannel` | no | the wait is intentional |
   | retry copy in `ackOrRetry` | no, and the copied header is removed | the wait is intentional |
   | RPC responses (`executeConsumeRPC`, `publishRPCErrorResponse`, `replyOnReplierChannel`) | no | consumed by the RPC client, not by a consume worker |
   | `bin-trigger-sender` `main.go` (own `amqp.Publishing`, outside the common handler) | no | outside this task; a missing header is a normal case |

4. `bin-call-manager/pkg/dbhandler` has 56 call sites: `h.db.ExecContext` 35, `h.db.QueryContext` 18, `tx.ExecContext` 2, `tx.QueryContext` 1 (non test files; no `QueryRowContext`, `Exec` or `Query` without context).
   The SQL text is built by squirrel, so the verb and the table are readable from the text.
5. All Redis access of the service goes through one `*redis.Client` created in `cachehandler.NewHandler`. go-redis v8 has a hook interface.
6. `StasisStart` runs in `arieventhandler.EventHandlerStasisStart`, which calls `callHandler.Start` (incoming flow, outgoing, service, recording
   and others) or `confbridgeHandler`. The long incoming path is `startCallTypeFlowWithOwner`.
7. CI scope: `.circleci/config.yml` path filtering maps `bin-common-handler/.*` only to the `bin-common-handler` workflow
   (test jobs only, no build or deploy of other services). `bin-call-manager/.*` runs the call-manager workflow, which is an auto deploy service.
   Other services pick up the common-handler change at their next build, so their compile check is done locally in this task
   (every module with a `replace` of the common handler, 39 modules at the time of writing, including `voip-asterisk-proxy`, the publisher of the ARI
   events). `voip-asterisk-proxy/.*` has its own workflow, which this PR does not trigger; the publisher side of M3 for the subscribe queue works only
   after `voip-asterisk-proxy` is rebuilt with this library. Open PRs were read with `gh pr list --state open` (read only): none touches these files.
8. Not a problem for other readers: AMQP consumers ignore an unknown header. Go consumers of the monorepo read `Headers` only for
   `x-retry-count` (`consume.go`); no Python or JavaScript AMQP consumer was found by a source search.
9. Measurement point of M3. `prefetch = numWorkers`, so a delivery that the client library already received can wait in the delivery channel until a
   worker is free. The observation is made when a worker takes the delivery, so the value is broker residence + network + that client side wait, and
   the doc does not split them. The client side wait is the part that M2 `inflight` and the handler timers explain.
10. Invariants that make a rolling deployment safe: (a) no header, a header that is not an `int64` (the type check is strict, like `getRetryCount`),
    or a value in the future means no observation; (b) a redelivered delivery (`Delivery.Redelivered`, for example the Nack(requeue) fallback of
    `ackOrRetry`) keeps its original header and would show an inflated sojourn, so it is not observed; (c) a publisher or a consumer that runs the
    old library is a normal case.
11. Clock. The ARI events are published by `voip-asterisk-proxy`, which can run on another host than call-manager. The publish time is a wall clock
    reading of the publisher and the observation uses the wall clock of the consumer, so the value contains the clock offset of the two hosts. With a
    consumer clock ahead of the publisher the values are inflated by the offset; with a consumer clock behind, the values are lowered by the offset
    and the deliveries that come out negative are dropped, so the short end of the distribution is cut. The value is exact only if the host clocks are
    synchronized, and the metric help says so. A skip counter (`rabbitmqhandler_consume_sojourn_skipped_total{queue,reason}`, reason in missing,
    invalid, future, redelivered) makes the dropped part visible, so a cut distribution can be told from a healthy one. `missing` counts both a publisher that is not upgraded yet and the messages that carry no header by
    design (a delayed publish or a retry copy that returns to a queue); the `queue` label and the publisher side rollout state tell them apart.
    The publish time is taken at the start of the publish call (before the channel lock and a channel open). The wait inside the publisher is measured
    by the existing `rabbitmqhandler_publisher_publish_duration_seconds` and is part of the sojourn by design.
12. Scope of M1. The new histograms are observed at exactly the places of the existing ones: M1a after a matched publisher/type case (an ignored event
    in `default` is not observed), before the error check; M1b after a handler found for the ARI type (an ARI type without a handler is not observed).
    `processEventAsteriskProxy` logs a handler error and returns nil, so the timers cannot tell success from failure; M1 therefore has no `result` label.
    The new metrics name their labels `asterisk_id` and `type` and are called in that order (the swapped order of `ari_event_listen_total` is not copied).
13. Label sources. `queue` values are the queue names a process registers in code. Most are constants of the service name. The per-pod queues of
    `bin-pipecat-manager` (`<service>.request.<host id>`, `docs/patterns/per-pod-queues.md`) put a host id into the name, so the label of that
    service makes one series per pod life, the same as the existing `rabbitmqhandler_event_dropped_total` label. The call-manager queues are constants.
    This is accepted; no per-pod normalization is added (no measured need).

### 1.3 Scope

In: M1 to M5 as written in the request. Out: M6, M7, worker counts, pool sizes, filters, `processEventRun` return value, the swapped label bug.

## 2. Design

### 2.1 Principles

- New metrics only. Existing names, units and buckets stay as they are. The new second based M1 histograms exist next to the millisecond based ones on
  purpose (dashboards and alerts keep working). No new env flag or config key.
- Every observation is made once each time its operation is reached (a conditional operation that is not reached is not observed), on the success
  and on the error path of that operation.
- Label values come from fixed code-owned sets. No id, number or URI is a label value.
- Reuse the existing registration style: `prometheus.NewXxxVec` at package level and one `MustRegister` in `init()`.

### 2.2 Metrics

| ID | Name | Type | Labels | Buckets (seconds) |
|---|---|---|---|---|
| M1a | `call_manager_subscribe_event_process_seconds` | histogram | `publisher`, `type` (same as the existing metric) | 0.0005, 0.001, 0.002, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1, 3 |
| M1b | `call_manager_ari_event_listen_process_seconds` | histogram | `asterisk_id`, `type` (same as the existing metric) | same as M1a |
| M2a | `rabbitmqhandler_consume_deliver_to_start_seconds` | histogram | `queue` | 0.0002, 0.0005, 0.001, 0.002, 0.005, 0.01, 0.02, 0.05, 0.1 |
| M2b | `rabbitmqhandler_consume_unmarshal_seconds` | histogram | `queue` | same as M2a |
| M2c | `rabbitmqhandler_consume_ack_or_retry_seconds` | histogram | `queue`, `kind` (ack, retry, drop, requeue) | same as M2a |
| M2d | `rabbitmqhandler_consume_inflight` | gauge | `queue` | - |
| M2e | `rabbitmqhandler_consume_total_seconds` | histogram | `queue` | 0.0005, 0.001, 0.002, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1, 3 |
| M3a | `rabbitmqhandler_consume_queue_sojourn_seconds` | histogram | `queue` | 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10 |
| M3b | `rabbitmqhandler_consume_sojourn_skipped_total` | counter | `queue`, `reason` (missing, invalid, future, redelivered) | - |
| M4a | `call_manager_db_query_seconds` | histogram | `op`, `result` | 0.0005, 0.001, 0.002, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1 |
| M4b | `call_manager_cache_op_seconds` | histogram | `op`, `result` | 0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.5 |
| M5 | `call_manager_stasis_start_stage_seconds` | histogram | `level` (top, sub), `stage` | same as M1a |

Semantics:

- M1a, M1b: the same interval and position as the existing timers, in seconds as a float (`elapsed.Seconds()`); no `result` label (see 1.2 #12). M1a
  holds the whole `processEventAsteriskProxy` (ARI parse included) and M1b only the handler call, so for ARI events `M1a - M1b` is the parse and dispatch preparation time (parse, the event counter and the handler map). M1a also observes events whose parse failed or whose ARI type has no handler, and M1b does not, and
  the label sets differ (`publisher`/`type` against `asterisk_id`/`type`), so the sum difference is used only for `publisher` asterisk-proxy over a window
  where the two counts are equal.
- M2 covers the event workers only (the RPC worker acks first and has no retry path). "taken" is the moment the worker receives the delivery from the
  client library channel.
  - M2e: taken until `ackOrRetry` returns, the occupancy time of a worker per message. `M2e - (M1a or the handler timer)` is the time outside the timer,
    and `M2e - M2a - M2c` is the callback time (only when the callback started; on an unmarshal error M2a is not observed); `rate * mean(M2e)` is the number of busy workers (read against the configured worker count; the worker
    count is not a metric).
  - M2a: taken until the callback starts. It is the unmarshal plus the wrapper work (about nothing), so it is a check that no hidden gap exists before the
    callback; M2b is its main part. M2b is `json.Unmarshal` of the body (an unmarshal error does not start the callback, so M2a is not observed; the error goes through `ackOrRetry` like a callback error, so M2c with kind `retry` or `drop`, M2e and the M2d restore are observed; a poison message that returns as a retry copy has no publish header and counts as `missing` in M3b).
  - M2c: the whole `ackOrRetry`. For `ack` and `drop` it is the time of the Ack write; for `retry` and `requeue` it also holds the delayed republish
    (channel acquire and publish) or the Nack. `kind` is the path taken: `ack` (processing succeeded, or the Ack of a success), `retry` (delayed copy
    published, then Ack of the original), `drop` (retries exhausted, Ack), `requeue` (republish failed, Nack requeue fallback).
  - M2d: deliveries held by workers of the queue, incremented when taken and decremented after `ackOrRetry` and the end of the message work. There is no
    recover in the worker loop, so a callback panic ends the process and the gauge is not relevant to it; the gauge returns to its start value on the
    success, error, unmarshal error and Nack fallback paths.
- M3a: `now - x-published-at-ns` observed when a worker takes the delivery, event workers and RPC workers (an RPC worker takes the delivery before its
  ack, which is at the same point). It contains the broker residence, the network and the wait in the client side delivery buffer. Not observed when the
  header is missing, is not an int64, the value is in the future (clock offset between hosts) or the delivery is a redelivery (`Delivery.Redelivered`).
  The retry copy and delayed publishes carry no header. The value is exact only if the clocks of the publisher host and the consumer host are synchronized
  (the same statement is in the metric help); each skipped delivery is counted in M3b by reason.
- M4a: time of one `ExecContext` or `QueryContext`, including the wait for a pool connection and the round trip. The scan of rows after `QueryContext`
  (network time of a large result) is not included. `op` is `<verb>.<table>` such as `select.call_calls`, with verb in select, insert, update, delete and table in the seven
  table names as they are in the SQL (`call_bridges`, `call_calls`, `call_channels`, `call_confbridges`, `call_groupcalls`, `call_outbound_configs`,
  `call_recordings`, no quoting or prefix change; `other` for anything else), plus `tx_begin`, `tx_commit` and `tx_rollback` for the transaction control of
  `CallTXStart`/`CallTXFinish`. `result` is `ok` or `error`. The verb is the first token of the SQL text, then one keyword per verb is searched: `FROM` for select
  (the first one) and delete, `INTO` for insert, the token right after the leading `UPDATE` for update (a `FOR UPDATE` suffix is not a table keyword). The
  table token is compared with the fixed list; nothing is cached. Passing an `op` constant at each of the 56 call sites was considered and not chosen:
  it needs 56 edits that drift when a query is added, while the parser needs none; the `other` check below catches the cases that the parser cannot read. The existing `TestMain` of the dbhandler package is extended: after `m.Run()` it fails the run (merged into the exit code) when the
  tests produced an `other` observation. The check covers the call sites that the existing tests execute, which is not shown to be all 56; a call site that
  no test executes and that the parser cannot read would show as `other` in operation. `tx_begin` is `BeginTx`; `tx_commit` and
  `tx_rollback` are the commit and every rollback of a transaction of `CallTXStart` and `CallTXFinish` (including the rollbacks on its error paths). The
  time that a transaction holds its row locks (begin until finish) is not an observation and must not be read from these values.
- M4b: time of one Redis command through a go-redis hook, including the pool wait and the client retries. `op` is the command name from this fixed list
  (`SetNX` with a ttl is sent as `set`, so `setnx` is the no-ttl form only):
  get, set, setnx, del, hget, hgetall, hmget, mget, ping, hset, expire, eval, evalsha, plus `pipeline`, `tx_pipeline` (a MULTI/EXEC pipeline, detected by
  its first command) and `other` (16 values). A pipeline is one observation. `result` is `error` for a non redis.Nil error (for a pipeline, the first
  such error of its commands); a `redis.Nil` miss is `ok`. A `NOSCRIPT` error of `evalsha` is also `ok`: `Script.Run` retries with `eval` (observed as its own
  `eval`), so one logical script call can appear as two observations after a Redis or process restart.
- M5: stage durations of StasisStart, see 2.3.

### 2.3 StasisStart stages (M5)

Level `top` stages of `EventHandlerStasisStart`, mutually exclusive:

| stage | interval |
|---|---|
| `channel_get` | `channelHandler.Get` |
| `channel_update` | `channelHandler.ARIStasisStart` |
| `context_start` | `callHandler.ARIStasisStart` or `confbridgeHandler.ARIStasisStart` |
| `error_hangup` | each of the three hangup call sites on an error path of `EventHandlerStasisStart` (channel not found, channel update failure, context handler failure with its fail-safe fallback) |

Level `sub` stages inside `context_start` (call handler). They never overlap each other, so `context_start - sum(sub)` is the part that is not
explained. The sub stages are the shared tail `startCallTypeFlowWithOwner` (every incoming domain type ends there), the PSTN number lookup, and the
outgoing path. The lookups of the other incoming domain types before the tail (SIP, trunk, registrar, conference), the error hangups inside the call
handler and the other contexts (service, recording, external media, join, application, recovery) are not staged and stay in the remainder.

| stage | interval |
|---|---|
| `delayed_hangup_set` | `HangingUpWithDelay` at the call sites of `startContextIncomingCall` and `startContextOutgoingCall` (the recovery call site in `recoverySwitch` is not wrapped) |
| `number_lookup` | number list RPC of the incoming PSTN path |
| `customer_validate` | `ValidateCustomerStatusIncoming` |
| `balance_validate` | `ValidateCustomerBalance` |
| `bridge_add` | `addCallBridge` at the call sites of the outgoing start and of `startCallTypeFlowWithOwner` (the recovery call site is not wrapped) |
| `owner_resolve` | `getAddressOwner` |
| `activeflow_create` | flow activeflow create RPC |
| `call_create` | `callHandler.Create` |
| `variables_set` | `setVariablesCall` |
| `action_next` | `ActionNext` of the first action |
| `bridge_id_set` | `CallSetBridgeID` (outgoing) |
| `dial` | `channelHandler.Dial` at the call site of `startContextOutgoingCall` only (the join and recovery call sites are not wrapped) |

`action_next` runs the first action of the flow synchronously, so it can be the longest sub stage; it is a stage of its own, not part of the remainder. The wrapping is done at the call sites, not inside the helpers, so the recovery path stays in the remainder. The stage set is a typed constant list, so the label cardinality is 16 values with 2 levels.

### 2.4 Cardinality bound

| Label | Values |
|---|---|
| `queue` | queues registered by one process (see 1.2 #13), applies to M2a to M2e, M3a and M3b. Worst case of the per-pod queue service (`bin-pipecat-manager`): one series set per live pod, each histogram series has 9 to 14 buckets plus sum and count |
| `publisher`, `type` (M1a) | unchanged from the existing metric |
| `asterisk_id`, `type` (M1b) | unchanged from the existing metric |
| `op` (M4a) | 4 verbs x 7 tables + `other` + 3 transaction ops = 32 at most; with `result` 64 series of 11 buckets (about 0.9 thousand samples) |
| `op` (M4b) | the 16 listed values; with `result` 32 series of 11 buckets (about 0.4 thousand samples) |
| `result` | 2 |
| `kind` (M2c) | 4 |
| `reason` (M3b) | 4 |
| `level`, `stage` (M5) | 16 stage values, each with one fixed level |

### 2.5 Overhead estimate

Per event the new work is: on the consume path the histograms M2a, M2b, M2c, M2e and M3a (or a skip counter), plus the M2d gauge increment and decrement;
on the subscribe path M1a and, for ARI events, M1b; one per DB or Redis operation, and one per stage. Each observation is a label lookup and atomic adds. The plan is to confirm
the cost with Go benchmarks (`-benchmem`) in the task, with the SQL op parser and the Redis hook as the two benchmarked hot paths (they run most often),
and report the per-operation numbers. The expectation is below a few microseconds per event in total for the consume path, against handler times in
the millisecond range. Publish side: one map with one int64 per publish.

### 2.6 Compatibility and rollout

- The header is additive. The publisher change takes effect per service when that service is rebuilt with the new common handler. A consumer sees
  no sojourn observation for messages from a publisher that is not rebuilt yet. Therefore the asterisk event publisher must also run the new library
  before the sojourn of the subscribe queue can be read.
- No behavior of a call, a flow or an API changes.

## 3. Detailed design

### 3.1 bin-common-handler/pkg/rabbitmqhandler

- `metrics.go`: add M2a to M3b and the header name constant `headerPublishedAt = "x-published-at-ns"`; register them in the existing `init()`.
- `consume.go`:
  - `consumeMessageWorker(messages, queueName, cb)`: for each delivery call `r.consumeOne(message, queueName, cb)`. `consumeOne` does
    `taken := time.Now()`, the sojourn observation, `inflight.Inc()`, a deferred `inflight.Dec()` and a deferred M2e observation, then
    `executeConsumeMessage(message, queueName, taken, cb)` and `ackOrRetry`.
  - `executeConsumeMessage` observes the unmarshal time around `json.Unmarshal` and the deliver-to-start time right before `messageConsume`.
  - `ackOrRetry` observes M2c once, by a deferred function that reads the `kind` set by the path taken (`ack`, `retry`, `drop`, `requeue`), for every
    return path, and deletes `headerPublishedAt` from the cloned retry headers.
  - `consumeRPCWorker` gets the queue name and observes the sojourn only. The only caller that changes is `startConsumers`; no existing test calls
    `executeConsumeMessage`, `consumeMessageWorker` or `consumeRPCWorker`, and the signature of `ackOrRetry` does not change (`retry_test.go` keeps working).
  - Test seam: `rabbit` gets one field `publishDelayed func(exchange, key string, body []byte, headers amqp.Table, mode uint8) error`; when nil, `ackOrRetry`
    uses `r.publishExchange` (production behavior unchanged). It lets the retry, requeue and Ack failure paths run without a broker. `amqp.Delivery`
    has an exported `Acknowledger` field, so a fake acknowledger that records Ack and Nack calls is used (the zero `Delivery` is only usable for the
    success path).
  - `sojournObserve(queue, message)`: helper that reads and validates the header and counts a skip by reason.
- Stamp placement (the stamp is taken at the entry of the publish call, before any channel lock, semaphore or channel open, as stated in 1.2 #11):
  - `publish.go` `EventPublish`: `time.Now().UnixNano()` at entry, passed to `publishExchange` as `amqp.Table{headerPublishedAt: ts}`.
  - `publish.go` `RequestPublish`: stamp at entry (before the channel open, queue declare and consume), put into the `Headers` of its `amqp.Publishing`.
  - `publisher_channel.go` `EventPublishOnPublisherChannel`: stamp after `json.Marshal` and before `publishTimed` (so before the lock and a channel open),
    `Headers` on the `amqp.Publishing`.
  - `rpc_channel.go`: `RequestPublishOnRPCChannel` takes the stamp at entry and passes it through `rpcRoundTrip` to `rpcRegisterAndPublishLocked` as a new
    argument (the semaphore wait and the channel open then belong to the sojourn, and are also visible in the existing `rpc_publish_lock_wait` metric). No
    test calls `rpcRegisterAndPublishLocked` directly.
- Delayed publishers (`channel_reuse.go`, `EventPublishWithDelay`, `RequestPublishWithDelay`) and the retry publish are not changed.

### 3.2 bin-call-manager

- `pkg/subscribehandler/main.go`, `asterisk_proxy.go`: add M1a, M1b with the same labels, observed next to the existing observation.
- `pkg/dbhandler/metrics.go` (new; `BeginTx` exists at one place, `call.go` `CallTXStart`, and `tx_begin` is observed there): M4a, `opName(query)` parser, `execContext`, `queryContext` helpers taking an interface that both `*sql.DB` and `*sql.Tx`
  satisfy. `opName(query)` is a pure function (no observation); the helpers call it and then observe, so the parser unit tests do not touch the histogram.
  Unknown SQL is tested only through `opName`; the error-path test of the helpers runs a known table with a bad column, so the `TestMain` check needs no switch. All 56 call sites in the package are switched to the helpers. `rows.Close` and scanning stay in the call sites. `CallTXStart` and
  `CallTXFinish` observe `tx_begin`, `tx_commit`, `tx_rollback`.
- `pkg/cachehandler/metrics.go` (new): M4b and a `redis.Hook` implementing the four hook methods (`BeforeProcess`, `AfterProcess`, `BeforeProcessPipeline`,
  `AfterProcessPipeline`) that keeps the start time in the context under an unexported key type; an `After` method that finds no start time observes
  nothing. `NewHandler` registers the hook on the client, so the `ping` of `Connect()` is observed too and the existing tests that build the handler
  through `NewHandler` with miniredis get the hook without change. The first test of the hook pins that a `TxPipeline` reaches the hook with `multi`
  as the first command.
- `pkg/stasismetric` (new, tiny): typed `Stage` constants with their level, the M5 histogram, `Start(stage)` returning a value with `Done()`.
- `pkg/arieventhandler/ari_stasis.go`, `pkg/callhandler/start.go`: wrap the intervals of 2.3. A stage is one `Start` and one explicit `Done` around the call
  (no defer, because `startCallTypeFlowWithOwner` has many early returns and each wrapped call is a single statement). `context_start` is closed before the error hangup that follows a failure, so the top level stages do not overlap. The `error_hangup` third call site
  wraps the `HangingUp` call together with its fail-safe fallback as one observation. Before the sub stages are wrapped, the call graph of `ActionNext`
  is read to confirm that no other sub stage call site is reached from inside it, by a direct call or by an RPC that re-enters this process (the non overlap
  claim of 2.3). The `default` branch of the context type switch (no handler) makes no `context_start` observation.

### 3.3 Tests

- Unit tests read the sample count of the metric before and after one operation, through one helper per package that calls `Write` on the observer
  (`prometheus.Metric`) and reads `dto.Metric.Histogram.SampleCount` (the testutil package is not used). Isolation: the rabbitmqhandler tests use a unique
  `queue` label value per test; the tests on global label values (dbhandler, cachehandler, stasismetric, subscribehandler) do not call `t.Parallel`, read the
  delta in the goroutine that ran the operation, and use a table or key that no other test uses where possible. Cases:
  - consume: success (ack), callback error with a scheduled retry (kind retry; header removed from the copy), retries exhausted (drop), republish failure
    (requeue, Nack), Ack failure after a successful republish (observed once, kind retry), unmarshal error (M2b, M2c with kind retry or drop, M2e; no M2a), the inflight gauge back at
    its start value on each of these paths, the sojourn of a valid header, and a skip for each of missing, invalid type, future and redelivered.
  - publish: the stamped paths carry a header that decodes as int64 and the delayed paths carry none.
  - dbhandler: op parsing for the seven tables and the four verbs, unknown to `other`, `FOR UPDATE` statements, a long select, no id in a label, `result` on an error, a transaction begin, commit
    and rollback; the existing tests of the package must not produce an `other` observation (checked once in `TestMain`).
  - cachehandler: the hook with miniredis (ok, `redis.Nil` miss as ok, error, pipeline, tx pipeline, script run with and without `NOSCRIPT`).
  - subscribehandler: M1a and M1b observed once per event on the paths where the existing timers are observed and not where they are not.
  - stages: every stage constant observed once per reach on a mocked incoming and outgoing call start, plus the error paths of the top level.
- The consume tests use the `publishDelayed` seam and the fake acknowledger of 3.1.
- `go test -race ./...` in `bin-common-handler` and `bin-call-manager`. A local `go build ./...` of every module that uses the common handler.
- Benchmarks of the observation cost with `-benchmem`, including the SQL op parser (with a select of about forty columns) and the Redis hook (the context
  value of the start time allocates once per command) and of the deferred closures added to the consume worker.

### 3.4 Docs

- `bin-call-manager/docs/operations.md` and `bin-common-handler/docs/architecture.md`: the metric tables.

## 4. Final metric table with observation points

Definitions are in the `metrics.go` of each package (the `Obs` column is the observation point, `file:line` at the time of the last edit).
Labels and buckets are as in 2.2.

| ID | Name | Type | Labels | Definition | Observation point(s) |
|---|---|---|---|---|---|
| M1a | `call_manager_subscribe_event_process_seconds` | histogram | `publisher`, `type` | `bin-call-manager/pkg/subscribehandler/main.go:111` | `main.go:266` (`processEvent`, next to the existing observation) |
| M1b | `call_manager_ari_event_listen_process_seconds` | histogram | `asterisk_id`, `type` | `subscribehandler/main.go:121` | `subscribehandler/asterisk_proxy.go:63` |
| M2a | `rabbitmqhandler_consume_deliver_to_start_seconds` | histogram | `queue` | `bin-common-handler/pkg/rabbitmqhandler/metrics.go:240` | `consume.go:290` (`executeConsumeMessage`) |
| M2b | `rabbitmqhandler_consume_unmarshal_seconds` | histogram | `queue` | `metrics.go:249` | `consume.go:285` |
| M2c | `rabbitmqhandler_consume_ack_or_retry_seconds` | histogram | `queue`, `kind` | `metrics.go:258` | `consume.go:187` (one deferred observation in `ackOrRetry`) |
| M2d | `rabbitmqhandler_consume_inflight` | gauge | `queue` | `metrics.go:267` | `consume.go:135` (Inc), `consume.go:137` (Dec), in `consumeOne` |
| M2e | `rabbitmqhandler_consume_total_seconds` | histogram | `queue` | `metrics.go:275` | `consume.go:138` |
| M3a | `rabbitmqhandler_consume_queue_sojourn_seconds` | histogram | `queue` | `metrics.go:286` | `consume.go:173` (`sojournObserve`, called at `consume.go:133` and `consume.go:329`) |
| M3b | `rabbitmqhandler_consume_sojourn_skipped_total` | counter | `queue`, `reason` | `metrics.go:298` | `consume.go:150`, `156`, `162`, `169` |
| M3 stamp | header `x-published-at-ns` | message header | - | `metrics.go` (`headerPublishedAt`), `publish.go` (`publishedAtHeaders`) | `publish.go:112` (`RequestPublish`), `publish.go:144` (`EventPublish`), `publisher_channel.go:156`, `rpc_channel.go:281` |
| M4a | `call_manager_db_query_seconds` | histogram | `op`, `result` | `bin-call-manager/pkg/dbhandler/metrics.go:25` | `dbhandler/metrics.go:66` and `:75` (all 56 call sites of the package go through `execContext` and `queryContext`), `:84` (commit), `:93` (rollback), `call.go` `CallTXStart` (begin) |
| M4b | `call_manager_cache_op_seconds` | histogram | `op`, `result` | `bin-call-manager/pkg/cachehandler/metrics.go:23` | the hook of `cachehandler/metrics.go`, registered at `cachehandler/main.go:112` |
| M5 | `call_manager_stasis_start_stage_seconds` | histogram | `level`, `stage` | `bin-call-manager/pkg/stasismetric/main.go:71` | top: `arieventhandler/ari_stasis.go:24`, `36`, `54`, `59`, and `error_hangup` at `29`, `43`, `69`; sub: `callhandler/start.go:243`, `297`, `307`, `316`, `328`, `617`, `662`, `673`, `683`, `698`, `707`, `741`, `792`, `805` |

Measured cost (Go benchmarks on the development host, `-benchmem`; relative to the handler times these are small): one observation of a
histogram series about 0.1 microsecond with no allocation; the SQL op parser about 0.4 microsecond for a select of forty columns with no allocation;
the Redis hook about 0.27 microsecond with two allocations per command; one successful message of an event worker (unmarshal, the metrics and an ack
on a fake acknowledger) about 2.3 microseconds with ten allocations, of which the metrics are a fraction.

CI scope: a change under `bin-common-handler/` runs only the `bin-common-handler` workflow (test jobs), and a change under `bin-call-manager/` runs
the `bin-call-manager` workflow (test, build, deploy on `main`). No other service is built or deployed by this change. The other modules that use the
common handler (38) were built and vetted locally.
