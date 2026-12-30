# Domain: bin-queue-manager

## Domain Entities

### Queue

A named call queue configuration that holds the routing rules and policies for directing callers to available agents. A queue does not hold calls directly — it holds queuecalls (individual call instances waiting for service).

Key fields: `customer_id`, `name`, `routing_method`, `tag_ids` (agent filter), `wait_flow_id` (flow played while waiting), `wait_timeout` (milliseconds, 0 is no limit), `service_timeout` (milliseconds; stops the queue service of the flow, does not disconnect the call), `direct_hash`.

Routing methods: `random` (pick a random available agent matching tag IDs).

### Queuecall

A single call instance that is waiting in or being serviced by a queue. Created when a call enters the queue (via the `queue_join` flow action) and lives until the call is serviced, abandoned, or times out.

Key fields: `queue_id`, `reference_id` (the call UUID), `reference_type`, `status`, `service_agent_id` (the agent being rung or connected; cleared when the queuecall returns to `waiting`), `groupcall_id` (the current agent dial), `confbridge_id` (the confbridge used for the agent-caller connection).

Statuses: `initiating` → `waiting` → `connecting` → `service` → `done` | `abandoned`.

## Key Business Rules

1. **Queue routing is tag-based**: Queues filter available agents by matching `tag_ids`. An agent is eligible for a queue if their tags overlap with the queue's required tags. A queue without tags accepts every available agent. Updating either the queue's tags or an agent's tags takes effect immediately.

2. **Assignment (`waiting` to `connecting`)**: one dial per queuecall at a time (`queue:queuecall:assign:<id>`). `Execute` creates a temporary flow for the agent leg, records the attempt, reserves the agent, dials a groupcall and wins the `waiting -> connecting` CAS. The caller is **not** moved: it stays on the wait flow while the agent rings. An assignment is started when the call is enqueued, when an agent becomes `available` (offered to the oldest of up to 10 waiting queuecalls per queue that is not being assigned), right after a rollback, on each health check of a waiting queuecall (every 5 s) and on the 30 s reconcile.

3. **Evaluation of a `connecting` queuecall**: events (confbridge joined/leaved, groupcall hangup), the health check and the reconcile only trigger `evaluate`, which reads the real groupcall, confbridge and call state.
   - Agent in the confbridge: the caller is moved to `confbridge_join` (at most once per 3 s). Caller and assigned agent both present: `service`.
   - Groupcall ended before the caller was asked to move (no answer, rejected, unreachable, or the agent left): rollback to `waiting` and reassign at once. The agent gets a cooldown only if the groupcall was never answered.
   - Agent left after the caller was asked to move, confbridge ended before the caller joined, caller no longer in the queue stack, or the caller did not join within 20 s: `abandoned`, the caller continues with the action after `queue_join`.
   - Confbridge ended after the caller was seen in it: `service`, then `done`.
   - A call in the queue confbridge that is not the assigned agent's dial is hung up (only while `waiting` or `connecting`).

4. **Agent selection order**: agents in cooldown (30 s, shared by all queuecalls) are skipped. Agents not yet rung for this queuecall come first (shuffled for `random`), then the others by the oldest ring. An agent that another queuecall has reserved is passed over for the next candidate. A failed or empty dial puts the agent in cooldown. `GET /v1/queues/{id}/agents` does not apply the cooldown.

5. **Wait timeout**: measured from the queuecall's `tm_create`, across all assignments. It is checked on the delayed `timeout_wait` RPC, before every assignment and on each health check of a waiting queuecall. It is not applied while an agent is ringing, so the wait can exceed it by one ring. The queuecall becomes `abandoned` and the caller continues with the action after `queue_join`.

6. **Leaving the queue (wait timeout, kick of a `waiting` or `connecting` queuecall)**: the queuecall id is put in the pending-exit set, the `abandoned` CAS is won, the agent groupcall and reservation are cleaned up, then flow-manager `service_exit` moves the caller out of the queue stack. The exit is retried by the health check and the reconcile until the caller has left (dropped at least 10 s after the end, or after 10 minutes).

7. **Service timeout and kick in `service`**: `timeout_service` and kick of a queuecall in `service` call flow-manager `service_stop`. This path does not remove the caller from the confbridge or force its next action.

8. **Wait flow loop**: the queue stack is `fetch_flow(wait flow)`, `sleep` 1 s (its id is the queuecall id), `empty` (back to the start), `confbridge_join`. flow-manager recognizes the queue stack by that sleep and does not count call-internal actions toward the activeflow execution limit inside it.

9. **Confbridge is the connection mechanism**: each queuecall has its own call-manager confbridge (`reference_type` queue). The agent joins it when answering; the caller joins it afterwards.

10. **Health checks**: the service schedules `health-check` for each queuecall (every 5 s). It recovers missed events, applies the wait timeout, brings a waiting caller that lost a next-action response back to the wait flow, releases the reservation of an assignment that died before `connecting`, and kicks a queuecall whose call is gone.

11. **Kick removes a `waiting` or `connecting` queuecall from the queue**: either by UUID or by reference call ID. A queuecall in `service` stays in `service`.

## Published Events

Every event below is published only to the global topic exchange `bin-manager.event`, with the routing key `queue-manager.<resource>.<queue-id>.<action>`. The third key segment is the *subscription address*: it is always the queue-id, across both resource namespaces, so one queue (including every queuecall's events) is followed with `queue-manager.queue.<id>.#` and `queue-manager.queuecall.<id>.#`.

| Event | Data | Topic routing key |
|---|---|---|
| `queue_updated` | `queue.Queue` | `queue-manager.queue.<queue-id>.updated` |
| `queue_deleted` | `queue.Queue` | `queue-manager.queue.<queue-id>.deleted` |
| `queuecall_created` | `queuecall.Queuecall` | `queue-manager.queuecall.<queue-id>.created` |
| `queuecall_waiting` | `queuecall.Queuecall` | `queue-manager.queuecall.<queue-id>.waiting` |
| `queuecall_connecting` | `queuecall.Queuecall` | `queue-manager.queuecall.<queue-id>.connecting` |
| `queuecall_serviced` | `queuecall.Queuecall` | `queue-manager.queuecall.<queue-id>.serviced` |
| `queuecall_abandoned` | `queuecall.Queuecall` | `queue-manager.queuecall.<queue-id>.abandoned` |
| `queuecall_done` | `queuecall.Queuecall` | `queue-manager.queuecall.<queue-id>.done` |
| `queuecall_deleted` | `queuecall.Queuecall` | `queue-manager.queuecall.<queue-id>.deleted` |

`queuecall_connecting` and `queuecall_waiting` can be published several times for one queuecall, once per agent ring. `queuecall_serviced`, `tm_service` and `duration_waiting` mark the real answer; `duration_service` is measured from `tm_service`.

`Queuecall` implements `eventtopic.SubscriptionIdentifier` (pointer receiver) returning `QueueID`: its own id is stable but is not a subscription axis — it first becomes known inside its own `queuecall_created` event, and every real consumption pattern follows a queue rather than an individual call in it. `Queue` needs no override — its own id already is the subscription address. The `queue_created` constant in `models/queue` has no publish site (queue creation does not notify) and is therefore not part of either stream.

## State Machines

### Queuecall Lifecycle

```mermaid
stateDiagram-v2
    [*] --> initiating : queuecall created (call enters queue)
    initiating --> waiting : confirmed in queue
    waiting --> connecting : agent dialed (caller stays on the wait flow)
    connecting --> service : caller and assigned agent in the confbridge
    connecting --> waiting : agent did not answer (next agent at once)
    waiting --> abandoned : wait_timeout OR caller hangs up OR kick
    connecting --> abandoned : caller hangs up OR kick OR connection failed
    service --> done : call ended (either party leaves)
    done --> [*]
    abandoned --> [*]
```
