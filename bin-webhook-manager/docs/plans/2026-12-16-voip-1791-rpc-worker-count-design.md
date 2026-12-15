# VOIP-1791: raise the RPC request consumer worker count of bin-webhook-manager

## 1. Issue review

Premises checked against the branch base (merge-base d7809e8b1; bin-webhook-manager and the rabbitmqhandler and sockhandler packages are identical on a newer origin/main):

- `pkg/listenhandler/main.go` consumed the request queue with the literal `10` as the worker count. `pkg/subscribehandler/main.go` consumed the subscribe queue with the literal `10`. Both are valid.
- The subscribe consumer is not a concurrency limit: `processEventRun` starts `go h.processEvent(m)` for every message and returns, so the number of subscribe workers only bounds how fast messages are handed to goroutines. It is left unchanged.
- The RPC worker acks a message when it takes it from the delivery channel and then processes it (`consumeRPCWorker` in `bin-common-handler/pkg/rabbitmqhandler/consume.go`); prefetch (QoS) equals the worker count. A message being processed is already acked, so it is not counted as unacked. A busy worker does not take the next message, so the messages that wait at the consumer stay unacked, and the broker holds at most the worker count of them. The queue therefore shows: processing = workers (not visible as unacked), waiting at the consumer = unacked (at most the worker count per instance), the rest = ready. Request queue ready and unacked alone do not show how many requests are being processed.
- The request is a capacity margin, not a response to a measured saturation. Whether the request queue saturates is not established by this change.

## 2. Change

- `pkg/listenhandler/main.go`: a named constant `ConsumerWorkers` (value 20) replaces the literal in `ConsumeRPC`. No environment variable, no flag.
- Tests that expected the literal `10` for `ConsumeRPC` are updated: `pkg/listenhandler/main_test.go`, `cmd/webhook-manager/main_test.go`, `cmd/webhook-manager/run_test.go`. A pin test asserts the constant value.
- `docs/operations.md` states the worker count and what it bounds.
- Subscribe workers stay at 10 (see section 1).

Name and place follow `bin-call-manager/pkg/listenhandler` (`ConsumerWorkers` for the request queue). The subscribe-side `ConsumerWorkers` of call-manager is a different queue and is not a basis for this value. The value 20 doubles the previous count. It is a judgement value, not a derived one; a later change can move it when measurements exist.

## 3. Resource impact

- SQL: not used by request handling. `DBHandler` has only `AccountGet` and `AccountSet`, both backed by the Redis cache. The SQL connection in `cmd/webhook-manager` is used for the start-up ping only. No database pool is affected.
- Redis: the cache client is created without `PoolSize`, so the go-redis v8 default (10 x GOMAXPROCS) applies. The value depends on the CPU the container sees and is not stated here. A connection is checked out per command, not per worker or per request, and the request path issues its Redis commands one after another, so the concurrent connections from request handling are bounded by the number of workers that happen to be inside a Redis command at the same moment, which is below the worker count and held for the command duration only. Subscribe handling starts a goroutine per event (unchanged by this change) and also uses short commands. The goroutines that outlive the response (`sendMessage`) do not touch Redis. The request workers added by this change can hold at most the worker count of connections at once even in the worst case, so the change does not by itself require a pool change. When the pool is exhausted a command waits for the pool timeout and then fails; the callers treat a Redis error as a cache miss (`accounthandler.Get` falls back to `CustomerV1CustomerGet`, `activeflowhandler.Get` falls back to `FlowV1ActiveflowGet`), so a slow or exhausted Redis raises the downstream RPC rate (section 4). That is why the Redis pool statistics are in the watch list (section 7). A pool increase is not part of this change.
- RabbitMQ channels: this service does not use `sockhandler.WithChannelReuse`, so every RPC response and every `RequestPublish` or event publish opens and closes its own channel on the shared connection. The request path also publishes the routing-keyed topic events from inside the worker, one publish per routing key. Doubling the workers can double the concurrent channel open and close operations on the connection. This is existing behavior that the higher worker count makes reachable sooner. Switching the service to channel reuse would be a separate change.
- Outbound HTTP: delivery runs in a goroutine per destination (up to two per request: the customer and the activeflow destination), each bounded by the 30 second client timeout per attempt, up to three attempts, and a 1 second pause after every failed attempt (a delivery goroutine can live for a little over a minute and a half). `validateWebhookURL` resolves the host in the goroutine without its own timeout. There is no upper bound on concurrent delivery goroutines. A higher worker count drains the request queue faster, so the number of live delivery goroutines can rise faster when many requests arrive at once, up to the arrival rate times the delivery duration. The HTTP transport has no `MaxConnsPerHost`, so concurrent connections to one slow customer endpoint can grow the same way. This is an existing property; the change makes it reachable sooner. A cap would change delivery behavior and is out of scope.

## 4. Downstream RPC impact

All of these run inside the RPC worker with the default 3 second wait:

| Call | When | Source |
|---|---|---|
| `FlowV1ActiveflowGet` | activeflow cache miss or Redis error; coalesced per activeflow by singleflight | `pkg/activeflowhandler/get.go` |
| `CustomerV1CustomerGet` | account not served from Redis (missing, or any Redis error) | `pkg/accounthandler/account.go` |
| `TalkV1ParticipantList` | chat family events | `pkg/webhookhandler/routingkey.go` |
| `ConversationV1ConversationGet` | conversation message events | `pkg/webhookhandler/routingkey.go` |
| `CustomerV1CustomerGet` | `SendWebhookToURI` also resolves the account for the signing secret (the `webhook_send` action path), same cache-first rule | `pkg/webhookhandler/webhook.go` |

- Nesting depth is one: each call is a leaf RPC from webhook-manager, and the callee handlers do not call webhook-manager back. The flow-manager `webhook_send` sync path calls `SendWebhookToURI`, which does no activeflow lookup, so there is no flow-manager to webhook-manager to flow-manager cycle.
- Upper bound: with W workers per instance, at most W concurrent downstream calls per instance (each worker is inside at most one call at a time), so doubling the workers at most doubles the concurrent downstream demand per instance. It is a ceiling, reached only if every in-flight request misses its cache. The actual rate is read from `webhook_manager_activeflow_cache_total` (`miss` and `error` against the hit labels) and `webhook_manager_activeflow_resolve_total`; it is not known before deployment.
- Per instance, the flow-manager request queue is consumed by 10 workers today (`bin-flow-manager/pkg/listenhandler/main.go`); VOIP-1790 changes it in a separate change. With this change one webhook-manager instance can have up to 20 activeflow lookups waiting at the same time, against 10 flow-manager workers per instance, and only when every one of those requests misses the cache. The excess is not lost: the lookups queue in the flow-manager request queue and each caller gives up after 3 seconds, the miss path is coalesced per activeflow, and a failed activeflow lookup only skips the extra per-activeflow delivery (the customer delivery is unaffected, `sendWebhookToActiveflow` returns without error). The same holds for customer-manager, talk-manager and conversation-manager, whose request queues are also consumed by 10 workers per instance and whose calls here differ in frequency: the customer-manager call fills the account cache, while the talk-manager and conversation-manager lookups are made per matching event without a cache, so their frequency is not measured yet. The ceiling (at most the worker count of concurrent calls per instance) holds for each of them. A failed talk or conversation lookup is logged and the event is published with the customer and agent scoped keys only. The instance counts are not part of this document; at measurement time the ceiling is compared with the flow-manager count after VOIP-1790.
- Timeouts: a downstream call that does not answer holds the worker for up to the 3 second wait, then the lookup fails. A failed account lookup makes `SendWebhookToCustomer` return an error before any delivery; that is the existing behavior when customer-manager does not answer on a cache miss and does not depend on the worker count. The failed response is counted by the caller and by the circuit breaker of the callee queue. More workers means more workers can be held at once, but also more requests are served meanwhile, so the effect on a stall is bounded by the same 3 second wait.
- None of these conditions requires a downstream change, so no stop condition applies.

## 5. Behavior that does not change

Delivery order, retry, destinations, signing, topic-exchange publishing and the response contract are untouched. Only the number of concurrently handled requests changes. Requests were never ordered across workers. The RPC worker acks a message before processing it, so a restart can lose the requests that were being processed; that number is bounded by the worker count and therefore grows with it. The caller sees a timeout for such a request, as it does today.

## 6. Verification plan

- Root workflow in `bin-webhook-manager`: `go mod tidy`, `go mod vendor`, `go generate ./...`, `go test -race ./...`, `golangci-lint run -v --timeout 5m`.
- After `git fetch origin main`, from the repo root: `scripts/check-test-conventions.sh`, `scripts/check-service-docs.sh`, `scripts/check-structure-conventions.sh`.
- Value guarantee: the pin test `Test_ConsumerWorkers` is the only test that fails when the value changes. The `Run` and cmd tests take the constant and assert that `ConsumeRPC` receives it (wiring check, not a value check).
- Concurrency is exercised by the existing handler tests; no real delivery or real call is made.

## 7. Metrics to watch after deployment

Request queue ready and unacked counts of webhook-manager (processing requests are acked and not visible there, so read them together with `webhook_manager_receive_request_process_time`); the `request_process_time` histogram of the calling services' requesthandler, filtered by `target="webhook-manager"`; `webhook_manager_receive_request_process_time` (integer ms, lowest bucket 50, so a lower bound); `webhook_manager_activeflow_cache_total`; `webhook_manager_activeflow_resolve_total`; `webhook_manager_delivery_total`; request queue ready and unacked of flow-manager; RPC timeout and circuit-open counts; Redis connection and pool statistics; goroutine count and outbound connections of webhook-manager. The effect is not asserted; compare before and after.

## 8. Implementation plan

1. `pkg/listenhandler/main.go`: add `// ConsumerWorkers ...` doc comment and `const ConsumerWorkers = 20`, next to `constCosumerName`; `Run` passes `ConsumerWorkers` to `ConsumeRPC`.
2. `pkg/listenhandler/consumer_workers_test.go` (new): `Test_ConsumerWorkers` pins the value 20.
3. `pkg/listenhandler/main_test.go:57`, `cmd/webhook-manager/main_test.go:73`, `cmd/webhook-manager/run_test.go:126`: expect `listenhandler.ConsumerWorkers` instead of the literal 10 (the two cmd test files add the `pkg/listenhandler` import; `cmd/webhook-manager/main.go` already imports it, so there is no cycle).
4. Subscribe literals (`subscribehandler/main.go:129` and its tests) stay as they are.
5. `docs/operations.md`: a short "Concurrency" section between the configuration and metrics sections: RPC worker count (constant, not configurable), what it bounds, subscribe workers are not a limit; no queue depth or measured values. `docs/architecture.md` gets one line that the request queue worker count is `listenhandler.ConsumerWorkers` (this also satisfies `scripts/check-service-docs.sh`, which asks for it when `pkg/listenhandler/main.go` changes).
6. Verification: full workflow of the root CLAUDE.md (`go mod tidy`, `go mod vendor`, `go generate ./...`, `go test -race ./...`, `golangci-lint run`), root `scripts/check-*.sh`.
