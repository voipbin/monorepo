# Architecture: bin-queue-manager

## Component Overview

```mermaid
graph TD
    CMD["cmd/queue-manager"] --> LH["pkg/listenhandler\n(RabbitMQ RPC server)"]
    CMD --> SH["pkg/subscribehandler\n(Event consumer)"]

    LH --> QH["pkg/queuehandler\n(Queue business logic)"]
    LH --> QCH["pkg/queuecallhandler\n(Queuecall management)"]

    QH --> DBH["pkg/dbhandler\n(MySQL)"]
    QH --> Cache["pkg/cachehandler\n(Redis)"]
    QCH --> DBH
    QCH --> Cache
```

## Layer Responsibilities

| Package | Role | Key Types |
|---------|------|-----------|
| `pkg/queuehandler` | Queue CRUD, routing configuration, agent membership management, queue execution logic | `queue.Queue`, `queue.RoutingMethod` |
| `pkg/queuecallhandler` | Queuecall lifecycle: create, execute, kick, timeout handling, health checks, status transitions | `queuecall.Queuecall`, `queuecall.Status` |
| `pkg/listenhandler` | RabbitMQ RPC request router (regex pattern matching) | `sock.Request`, `sock.Response` |
| `migrations` | Embedded golang-migrate SQL files (service-owned schema of the three queue tables); `cmd/queue-manager` applies them right after the DB connection (before the cache and RabbitMQ), `cmd/queue-control migrate` manages them | `migrations.FS`, `migrations.VersionTable` |
| `pkg/subscribehandler` | Consumes call-manager, customer-manager, and agent-manager events via pattern bindings on the global topic exchange `bin-manager.event` (sole intake mechanism since VOIP-1407) | queue event structs |
| `pkg/dbhandler` | MySQL CRUD operations | all model structs |
| `pkg/cachehandler` | Redis fast-path lookups for queues and queuecalls; short-lived state of the agent assignment (see [operations.md](operations.md#redis-keys)) | `queue.Queue`, `queuecall.Queuecall` |
| `models/queue` | Queue data model, routing method constants | `queue.Queue`, `queue.RoutingMethod` |
| `models/queuecall` | Queuecall data model, status constants | `queuecall.Queuecall`, `queuecall.Status` |

## Event Subscriptions

SubscribeHandler (`pkg/subscribehandler/`) consumes from the queue `bin-manager.queue-manager.subscribe`. Since VOIP-1406 the queue is bound to the **global topic exchange `bin-manager.event`** with one pattern per dispatched (publisher, event-type) pair — 6 patterns total, pinned byte-for-byte by the binding golden test (`pkg/subscribehandler/binding_golden_test.go`). As of VOIP-1407 this topic-pattern binding is the **sole intake mechanism**; the old per-service fanout subscriptions (`QueueSubscribe` to `bin-manager.call-manager.event`, `bin-manager.agent-manager.event`, `bin-manager.conference-manager.event`) have been removed from `Run()` entirely, along with the fanout-unbind step that used to follow a successful topic bind:

| Pattern | Purpose |
|---------|---------|
| `call-manager.call.*.hangup` | Call hangup — kicks the queuecall out of the queue |
| `call-manager.confbridge.*.joined` / `call-manager.confbridge.*.leaved` | Confbridge join/leave — triggers the evaluation of a `connecting` queuecall and drives the service/done transitions |
| `call-manager.groupcall.*.hangup` | Agent dial ended: triggers the evaluation (rollback and reassign when unanswered) |
| `customer-manager.customer.*.deleted` | Customer deletion — cascades cleanup to the customer's queues and queuecalls |
| `agent-manager.agent.*.status_updated` | Agent becomes available — event entry point B (VOIP-1539 §3.5): skipped if the agent is in cooldown; reverse-looks-up eligible queues via `queuehandler.GetQueuesByAgent` and offers the agent to the oldest waiting queuecall (of up to 10) that is not being assigned, in each |

The `customer-manager.customer.*.deleted` pattern was activated by VOIP-1422: no other cleanup path into this service exists on customer deletion (no RPC, no sweep, no TTL), so leaving it unbound meant queue/queuecall records survived customer deletion indefinitely. `queuehandler.EventCUCustomerDeleted` and `queuecallhandler.EventCUCustomerDeleted` (the dispatch targets) each page through at most 1,000 undeleted rows per customer (`h.List(ctx, 1000, ...)`) — a pre-existing cap matching `bin-flow-manager`'s equivalent handler for the same event, not a new limitation introduced here. A customer with more than 1,000 live queues or queuecalls would only be partially cleaned per event; out of scope for this change.

## Agent Assignment

The caller is moved into the queuecall's confbridge only after the agent has joined it. The rules are in [domain.md](domain.md#key-business-rules).

```
waiting -> connecting             agent rings, caller stays on the wait flow
  agent joins the confbridge  -> caller moved to confbridge_join -> service
  groupcall ends unanswered   -> waiting -> next agent at once
```

RPCs used for it: call-manager (confbridge get, groupcall get/hangup, call get/hangup), flow-manager (activeflow get, forward action id, `service_exit`), agent-manager (reserve, release).

## Matching Backstop (VOIP-1539 §5.2)

Since the event-driven match() entry points (§3.5 above) replaced the old
polling scheduler entirely, a missed or lost trigger (a subscribehandler
restart window, a dropped RabbitMQ delivery, a dial that crashed mid-flight)
has no other safety net unless something actively re-checks. `Reconcile`
(`pkg/queuecallhandler/reconcile.go`) is that safety net: every replica ticks
every `reconcileTickInterval` (30s, `cmd/queue-manager/main.go`), and a Redis
`SETNX`-based lease (`cachehandler.ReconcileLockAcquire`, key
`queue:reconcile:match`, TTL 35s) ensures only one replica's pass actually
runs a given tick — the rest skip silently.

A successful pass runs these idempotent recovery sweeps (the two queuecall scans
are bounded to `reconcileScanLimit` = 100 rows each):

| Recovery | Scope | Action |
|---|---|---|
| A: connecting | Every queuecall in `connecting` | `evaluate` it against the real groupcall, confbridge and call state, so a live ring of any length is left alone. Only a queuecall without a matching attempt record (assigned by an older version) is rolled back after `connectingStaleAfter` (150s) |
| B: waiting sweep | Every queuecall in `waiting`, across all queues | Re-run `matchWaitingQueuecall` (the assignment used at enqueue) |
| C: pending exits | `queue:queuecall:exit` | Retry the flow-manager `service_exit` of ended queuecalls whose caller has not left the queue |
| D: failed releases | `queue:agent:release` | Retry the agent reservation release |

There is no drain on shutdown: an in-flight pass dying with the process is
fine, the next tick (on this or another replica) picks up the same rows
again, and every recovery step above is independently idempotent.

## Event Publishing

All three NotifyHandler construction sites — `cmd/queue-manager`, and both instances in `cmd/queue-control` — are built with `notifyhandler.WithGlobalTopicPublish()`. **As of VOIP-1407, this is the sole publish path** — the previous per-service fanout exchange `bin-manager.queue-manager.event` is no longer published to, and (per the operational runbook in `docs/reference/rabbitmq-queues-reference.md`) will eventually be deleted from the broker. Events publish to the global topic exchange `bin-manager.event` with the routing key `queue-manager.<resource>.<queue-id>.<action>`. This service's publish-side behavior change comes entirely from `bin-common-handler/pkg/notifyhandler`'s shared library update (its own consumer-side subscribehandler code also changed separately for VOIP-1407, see the Event Subscriptions section above). The three sites must stay in lockstep on this option — enabling it in only some would leave consumers with gaps depending on which process published. A topic publish failure is logged (`Could not publish the call event`); the caller gets no error, because `PublishEvent` returns nothing. See [docs/domain.md](domain.md) for the per-event routing keys and the monorepo `docs/plans/2026-08-27-voip-1404-global-topic-exchange-design.md` for the schema.

## Request Routing

Requests arrive via RabbitMQ queue `bin-manager.queue-manager.request`. The `listenhandler` matches each request's URI against regex patterns and dispatches to the appropriate handler function.

| Route Pattern | Method | Description |
|---------------|--------|-------------|
| `/v1/queues/count_by_customer$` | GET | Count queues by customer ID |
| `/v1/queues$` | POST | Create a new queue |
| `/v1/queues\?{{UUID}}$` | GET | List queues with filters/pagination |
| `/v1/queues/{{UUID}}$` | GET/PUT/DELETE | Get, update, or delete a queue |
| `/v1/queues/{{UUID}}/tag_ids$` | PUT | Update queue tag IDs (agent filter) |
| `/v1/queues/{{UUID}}/routing_method$` | PUT | Update queue routing method |
| `/v1/queues/{{UUID}}/agents(\\?.*)$` | GET | List agents eligible for this queue |
| `/v1/queues/{{UUID}}/direct-hash-regenerate$` | POST | Regenerate direct-access hash |
| `/v1/queuecalls\?{{UUID}}$` | GET | List queuecalls with filters/pagination |
| `/v1/queuecalls/{{UUID}}$` | GET/DELETE | Get or delete a queuecall |
| `/v1/queuecalls/{{UUID}}/timeout_wait$` | POST | Trigger wait timeout for a queuecall |
| `/v1/queuecalls/{{UUID}}/timeout_service$` | POST | Trigger service timeout for a queuecall |
| `/v1/queuecalls/{{UUID}}/execute$` | POST | Execute routing for a specific queuecall |
| `/v1/queuecalls/{{UUID}}/health-check$` | POST | Health check for a queuecall |
| `/v1/queuecalls/{{UUID}}/status_waiting$` | POST | Set queuecall back to waiting status |
| `/v1/queuecalls/{{UUID}}/kick$` | POST | Remove a queuecall from the queue |
| `/v1/queuecalls/reference_id/{{UUID}}$` | GET | Look up a queuecall by reference call ID |
| `/v1/queuecalls/reference_id/{{UUID}}/kick$` | POST | Kick a queuecall by reference call ID |
| `/v1/services/type/queuecall$` | POST | Create a queuecall via service type routing |
