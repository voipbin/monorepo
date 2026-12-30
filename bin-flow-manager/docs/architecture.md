# Architecture: bin-flow-manager

## Component Overview

```mermaid
graph TD
    CMD["cmd/flow-manager"] --> LH["pkg/listenhandler\n(RabbitMQ RPC server)"]
    CMD --> SH["pkg/subscribehandler\n(Event consumer)"]

    LH --> AFH["pkg/activeflowhandler\n(Activeflow execution engine)"]
    LH --> FH["pkg/flowhandler\n(Flow CRUD)"]
    LH --> VH["pkg/variablehandler\n(Variable substitution)"]

    AFH --> AH["pkg/actionhandler\n(Action validation)"]
    AFH --> SMH["pkg/stackmaphandler\n(Execution stack)"]
    AFH --> DBH["pkg/dbhandler\n(MySQL)"]
    AFH --> Cache["pkg/cachehandler\n(Redis)"]

    FH --> DBH
    VH --> DBH
```

## Layer Responsibilities

| Package | Role | Key Types |
|---------|------|-----------|
| `pkg/activeflowhandler` | Core execution engine: create, execute, advance, stop activeflows; runs each action, with RPC calls to the target services (ai-manager, queue-manager, etc.); manages stack and variables | `activeflow.Activeflow`, `activeflow.Status` |
| `pkg/flowhandler` | Flow CRUD: create, update, delete, list flow templates; manages action sequences | `flow.Flow`, `flow.Action` |
| `pkg/actionhandler` | Action validation (`ValidateActions`), and the remote fetch of the `fetch` action | `action.Action`, `action.Type` |
| `pkg/stackmaphandler` | Stack management: push/pop nested flow stacks for sub-flow execution | `stack.Stack` |
| `pkg/variablehandler` | Variable resolution and substitution: replaces `${variable}` tokens in action parameters | `variable.Variable` |
| `pkg/listenhandler` | RabbitMQ RPC request router (regex pattern matching) | `sock.Request`, `sock.Response` |
| `pkg/subscribehandler` | Consumes customer-manager events via a pattern binding on the global topic exchange `bin-manager.event`, the sole intake mechanism since VOIP-1407 | queue event structs |
| `migrations` | Embedded golang-migrate SQL files (service-owned schema of `flow_flows` and `flow_activeflows`); applied by `cmd/flow-manager` through `bin-common-handler/pkg/migrationhandler` right after the database connection, before the cache and RabbitMQ; `flow-control migrate` is the recovery tool | `migrations.FS` |
| `pkg/dbhandler` | MySQL CRUD using Squirrel query builder | all model structs |
| `pkg/cachehandler` | Redis fast-path lookups for activeflows, and the store of the SMS and email verification of a webchat conversation (Lua scripts: reserve, attempt, fail, cancel) used by `visitor_verification`, `sms_verification`, `email_verification`, `verification_check` and the atomic SMS code actions | `activeflow.Activeflow`, `verification.Progress` |
| `models/flow` | Flow and Action data model, action types | `flow.Flow`, `flow.Action` |
| `models/activeflow` | Activeflow execution state, status constants | `activeflow.Activeflow`, `activeflow.Status` |
| `models/action` | Action type definitions | `action.Action`, `action.Type` |
| `models/stack` | Execution stack model for nested flows | `stack.Stack` |
| `models/variable` | Variable substitution model | `variable.Variable` |

## Channel Reuse

`cmd/flow-manager` wraps the sock handler with `sockhandler.WithChannelReuse` (VOIP-1783), so its RPC requests, event and delayed publishes and RPC responses use long-lived AMQP channels and the RabbitMQ direct reply-to, instead of a channel and a response queue for each message. The wire format is the same, so callers and servers that are not changed keep working. `cmd/flow-control` is not changed. See [bin-common-handler/docs/architecture.md](../../bin-common-handler/docs/architecture.md). Removing the one line in `cmd/flow-manager/main.go` goes back to the previous behavior.

## Event Publishing

Both `cmd/flow-manager` and `cmd/flow-control` construct their NotifyHandler with `notifyhandler.WithGlobalTopicPublish()`. **As of VOIP-1407, this is the sole publish path** — the previous per-service fanout exchange `bin-manager.flow-manager.event` is no longer published to, and (per the operational runbook in `docs/reference/rabbitmq-queues-reference.md`) will eventually be deleted from the broker. Events publish to the global topic exchange `bin-manager.event` with the routing key `flow-manager.<resource>.<id>.<action>` — `flow-manager.flow.<flow-id>.*` for `flow_created/updated/deleted` and `flow-manager.activeflow.<activeflow-id>.*` for `activeflow_created/updated/deleted`. This service's publish-side behavior change comes entirely from `bin-common-handler/pkg/notifyhandler`'s shared library update (its own consumer-side subscribehandler code also changed separately for VOIP-1407, see the Event Subscriptions section below). The two cmds must stay in lockstep on this option — enabling it in only one would leave consumers with gaps depending on which process published. A topic publish failure is logged (`Could not publish the call event`); the caller gets no error, because `PublishEvent` returns nothing.

The third routing-key segment is the *subscription address* — the id consumers bind to. Both `flow.Flow` and `activeflow.Activeflow` use the `EventSubscriptionID` of the embedded `commonidentity.Identity` (their own id), and for Activeflow that is a deliberate decision rather than an oversight: `ReferenceID` resembles a parent axis, but it can be `uuid.Nil`, which would collapse the key to the `-` placeholder and inflate the placeholder rate for every reference-less activeflow. The activeflow's own id is the address. `models/flow/routingkey_golden_test.go` pins the exact key of all six published event types plus that Activeflow decision. See the monorepo `docs/plans/2026-08-27-voip-1404-global-topic-exchange-design.md` for the schema and `docs/plans/2026-08-27-voip-1405-topic-publisher-rollout-design.md` §2.4 for the address mapping.

## Event Subscriptions

SubscribeHandler (`pkg/subscribehandler/`) consumes from the queue `bin-manager.flow-manager.subscribe`. Since VOIP-1406 the queue is bound to the **global topic exchange `bin-manager.event`** with one pattern per dispatched (publisher, event-type) pair — 1 pattern total, pinned byte-for-byte by the binding golden test (`pkg/subscribehandler/binding_golden_test.go`):

| Pattern | Purpose |
|---------|---------|
| `customer-manager.customer.*.deleted` | Customer deletion — cascades cleanup to the customer's flows and activeflows |

VOIP-1422 resolved the `call-manager.call.*.hangup` case (`EventCallHangup` → activeflow stop), which had been present in source but never bound to a topic pattern since VOIP-1406, by deleting it rather than activating it: `bin-call-manager`'s `Hangup()` already makes a direct, synchronous, unconditional RPC (`FlowV1ActiveflowStop`) into this service on every call hangup, and `Stop()` is idempotent, so the event-based path was fully redundant. Activating it instead would have introduced a real concurrency risk — `Stop()` reads status without a lock, so two near-simultaneous callers (the RPC and the event) could both pass the not-yet-ended check and both trigger `startOnCompleteFlow`, running the on-complete flow twice.

As of VOIP-1407 this topic-pattern binding is the **sole intake mechanism**; the old per-service fanout subscription (`QueueSubscribe` to `bin-manager.customer-manager.event`) has been removed from `Run()` entirely, along with the fanout-unbind step that used to follow a successful topic bind. A topic bind failure is now fatal to `Run()` — there is no fanout fallback left to degrade to.

## Request Routing

Requests arrive via RabbitMQ queue `bin-manager.flow-manager.request`. The `listenhandler` matches each request's URI against regex patterns and dispatches to the appropriate handler function. The request queue is consumed by `listenhandler.ConsumerWorkers` workers per instance, and the queue prefetch follows the same value.

| Route Pattern | Method | Description |
|---------------|--------|-------------|
| `/v1/activeflows\?` | GET | List activeflows with filters/pagination |
| `/v1/activeflows$` | POST | Create a new activeflow |
| `/v1/activeflows/{{UUID}}$` | GET/DELETE | Get or delete an activeflow |
| `/v1/activeflows/{{UUID}}/continue$` | POST | Continue an activeflow from a paused state |
| `/v1/activeflows/{{UUID}}/execute$` | POST | Execute the current action of an activeflow |
| `/v1/activeflows/{{UUID}}/next$` | GET | Advance activeflow to next action |
| `/v1/activeflows/{{UUID}}/forward_action_id$` | PUT | Set forward action ID for branching |
| `/v1/activeflows/{{UUID}}/stop$` | POST | Stop an activeflow |
| `/v1/activeflows/{{UUID}}/add_actions$` | POST | Append actions to an activeflow |
| `/v1/activeflows/{{UUID}}/push_actions$` | POST | Push a new action set onto the stack |
| `/v1/activeflows/{{UUID}}/service_exit$` | POST | Move the activeflow to the action after a service's stack, from anywhere in that stack or its sub stacks. Body `{"service_id"}`, response `{"exited"}`; the caller repeats until `true` (used by queue-manager) |
| `/v1/activeflows/{{UUID}}/service_stop$` | POST | Pop the service's stack (only when it is the current stack) |
| `/v1/flows/count_by_customer$` | GET | Count flows by customer ID |
| `/v1/flows\?` | GET | List flows with filters/pagination |
| `/v1/flows$` | POST | Create a new flow |
| `/v1/flows/{{UUID}}$` | GET/PUT/DELETE | Get, update, or delete a flow |
| `/v1/flows/{{UUID}}/actions$` | PUT | Replace the actions of a flow |
| `/v1/flows/{{UUID}}/actions/{{UUID}}$` | GET | Get a specific action |
| `/v1/flows/{{UUID}}/direct-hash-regenerate$` | POST | Regenerate the direct-access hash for a flow |
| `/v1/variables/{{UUID}}$` | GET | Get variables for an activeflow |
| `/v1/variables/{{UUID}}/substitute$` | POST | Perform variable substitution in a template string |
| `/v1/variables/{{UUID}}/variables$` | POST | Set variables on an activeflow. Keys under `voipbin.poppy.` and `verify.` are rejected |
| `/v1/verifications/start$` | POST | Start the verification that an AI asked for |
| `/v1/verifications/input$` | POST | Read the webchat message of a run for the verification |
| `/v1/verifications/digit$` | POST | Take a key that the other party of a call pressed |
| `/v1/verifications/status$` | POST | Whether the call or conversation is verified, with the verified values |
| `/v1/variables/{{UUID}}/poppy_variables$` | POST | Trusted write of the `voipbin.poppy.*` variables (only canonical keys under that prefix are accepted) |
| `/v1/variables/{{UUID}}/variables/<key>$` | DELETE | Delete a specific variable. A key under `voipbin.poppy.` is rejected |
