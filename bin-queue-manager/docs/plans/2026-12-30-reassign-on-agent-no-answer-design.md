# Reassign the caller when the queue agent does not answer (VOIP-1891): design

Baseline for code references: main 6086f7f5d9.

## 1. Problem

`queuecallhandler.Execute` dials the agent and immediately forwards the caller to `confbridge_join`. The caller entering the confbridge alone marks the queuecall `service`, so a ring that is not answered ends the caller's call and no other agent is tried.

Two further defects on the way out of the queue:

- **While waiting** (wait timeout, kick): the wait flow runs in a nested stack, `service_stop` only pops the current stack and fails, so the queuecall is not ended. When it does succeed it only stores a forward; the caller moves at its next action boundary, not at once.
- **While in service** (service timeout, kick): the caller sits in the queue stack's `confbridge_join`, `service_stop` succeeds, but nothing forces the next action or removes the caller from the confbridge, so the call goes on. This one is **not changed here** (section 3).

The wait loop also consumes the 100 action limit of the activeflow.

Additions found while checking the issue against the code:

- **A forced move can overshoot.** `SetForwardActionID` stores the forward and sends the forced `action-next` from a goroutine. If the wait audio finishes first, the natural request consumes the forward, the caller's action becomes `confbridge_join`, and the late force asks for the action after it. In the new structure every answered call moves the caller at an arbitrary point of the wait loop, so this is on the main path.
- **A failed next-action request leaves `ActionNextHold` set** (`callhandler/action.go` `ActionNext`), after which natural requests are ignored.

## 2. Target behavior

    waiting -> connecting            agent rings, caller stays on the wait flow
      agent joins the confbridge  -> caller is moved to confbridge_join -> caller joins -> service
      groupcall ends unanswered   -> waiting -> next agent immediately

The wait timeout is measured from the queuecall's creation. An agent who did not answer is not rung again for 30 seconds by any queuecall.

## 3. Decisions

1. **Event before the store.** After the entry CAS, `Execute` reads the real state (groupcall, confbridge, caller call) and acts on it. Events only trigger the same evaluation, so a dropped or early event is harmless.
2. **Incoming count.** Rollback no longer calls `AddWaitQueueCallID`. The id is added once at enqueue and stays until the queuecall ends.
3. **Search right after rollback.** The rollback starts a match for the same queuecall at once.
4. **Wait timeout and leaving the queue.** A queuecall past `tm_create + timeout_wait` (0 = none) is ended instead of being assigned. Checked on the timeout RPC, after a rollback, before every assignment and on each health check of a waiting queuecall. It is not applied while ringing; the kick API is. Ending a waiting or connecting queuecall: write a pending-exit record, win the abandoned CAS, clean up (groupcall, reservation, confbridge, variables; variables only when `voipbin.queuecall.id` is still this queuecall), then ask flow-manager to move the caller out of the queue stack (new `service_exit`).
   - Retriers: the queuecall health check (every 5 s, now kept alive while an exit is pending) and the 30 s reconcile pass over the pending-exit set (covers an instance that died and a health chain ended by an old instance).
   - A retry acts only when the queuecall status is `abandoned`. If the CAS was lost (serviced), the record is dropped and the caller is never moved.
   - `service_exit` answers `exited=true` only when the activeflow ended, or the queue stack is not reachable from the current stack or the forward stack **and** no forward is pending. A pending forward is forced again. The record is dropped on `exited=true` at least 10 s after the end (a late stack write by the wait flow fetch can restore the stack), or after 10 minutes.
5. **Agent selection.** One function serves all three entry points. It drops agents in the 30 second cooldown, orders agents not yet rung for this queuecall first (random), then the rest by oldest ring. A failed reservation continues with the next agent. A failed dial puts the agent in cooldown and ends this attempt (a timed out dial may still ring; the next health check tries the next agent). The ring record and the cooldown are in Redis; the cooldown is written **before** the reservation is released. `EventAMAgentAvailable` offers the oldest waiting queuecalls that are not being assigned. A per-queuecall assignment lock stops two instances dialing for the same queuecall.
6. **Agent leaves right after answering.** Before the caller was asked to move: rollback and reassign, without cooldown. After: abandoned, the caller continues with the queue's next action.
7. **Caller move.** The evaluation reads the real state first (confbridge, caller call, groupcall).
   - Caller entered and confbridge ended (the confbridge is a `connect` type and only ends when a participant leaves two): the two talked; `service`, then `done`. "Entered" is proven by the caller's joined or leaved event or by presence.
   - Caller and assigned agent present: `service`. Caller alone in a live confbridge: abandoned (the confbridge delete moves the caller on).
   - Confbridge ended and the caller never entered: abandoned, caller leaves the queue.
   - Caller's action already `confbridge_join`: wait. Caller still on the wait flow: repeat the move, at most every 3 seconds. Caller no longer in the queue stack or call ended: end the queuecall, hang up the agent, do not move the caller. 20 seconds after the first request: give up as in decision 6. The limit is below the 60 second limit of the agent's join.

   Making the move safe:
   - The forced `action-next` carries the **target** action id. call-manager ignores the force when the call's current action already is the target (the natural request got there first). A call-manager that is behind sends its request and follows the pending forward. `SetForwardActionID` always stores the forward.
   - flow-manager, inside a queue stack: a pending forward that points at the current action, requested by a caller that is up to date, is discarded and the normal next action is taken (no second `confbridge_join`). A lagging caller follows it.
   - call-manager releases `ActionNextHold` when a next-action request fails (nothing is in flight any more). This applies to every call: after a failed request a later trigger now sends a request instead of being ignored; where flow-manager had already advanced, such a call that would have stayed silent is ended.
   - flow-manager, on a current-action-id mismatch of a call activeflow: with a forward pending, follow the forward; without one, inside a queue stack, return the error but do not end the activeflow (the loser of a duplicate request); otherwise end the activeflow as today.
   - After the caller left the queue, a stale request carrying an action id of that queue stack (an overlapping or lost request) never ends the activeflow; the pending-exit retrier brings a caller that is behind up to the activeflow's current action.
   - Resynchronizing a waiting caller that stays behind: the health check moves it onto the queue stack's `sleep` action when either the call has been on that sleep for more than 5 seconds (`tm_execute`; it lasts 1 second) or the same pair of differing call action and flow action is seen twice. A move onto the queue sleep is the one forced `action-next` that carries **no** target id (the call may already show the sleep id), so call-manager always sends its request; the flow-manager rules above make that harmless when the caller was not behind.
8. **150 second backstop.** It no longer times out an assignment made by this code while its groupcall is alive. The attempt record (agent, attempt flow id) is written before the entry CAS; it belongs to the current assignment when its flow id equals the stored groupcall's flow id. Assignments without a matching record (made by the previous version) keep the old rule.
9. **Reservation release failure.** A failed release is recorded in Redis and retried by the reconcile pass. An assignment that died between reserve and the entry CAS is released by the health check after 30 seconds. agent-manager is unchanged.
10. **Mixed versions.** See section 5.
11. **Execution limit.** The queue stack gets a 1 second `sleep` between wait flow rounds, so every round returns to call-manager and an empty or instantly ending wait flow cannot spin. The sleep action's id is the service (queuecall) id, which is also the stack id: that is how flow-manager recognizes a queue stack (the main stack is never one). No new stack field, so instances of the previous version cannot drop the mark, and a flow author cannot create one (other stacks get random ids). Inside a queue stack or its sub-stacks, only these actions are exempt from the 100 limit: `answer`, `beep`, `branch`, `condition_*`, `digits_receive`, `empty`, `fetch_flow`, `goto`, `play`, `sleep`, `talk`, `variable_set`. Actions with external effects (messages, mail, outbound calls, webhooks, fetch, AI) still count, so an unlimited wait cannot repeat them without bound. A wait flow which nests sub-stacks more than 100 deep (it fetches itself) loses the exemption, so it ends at the limit as before. The executed action history stops growing at 100 entries while inside the queue stack.
12. **Is the joined call the assigned agent.** Each attempt has its own temporary flow, recorded before the dial. A call is the assigned agent when it runs that flow, or its groupcall (or a master of it) is the stored groupcall (push answered legs run a ticket flow). While the queuecall is `waiting` or `connecting`, any other non-caller call in the confbridge is hung up (a queuecall in `service` is never touched: transfers join the same confbridge); while the groupcall id is not stored yet, only calls of another attempt's flow that can be told apart are judged, the rest are judged by the evaluation right after the store. If a CAS error or a lost CAS follows the dial, the groupcall is hung up. An ended confbridge cannot be reused and ends the queuecall (decision 7). Residual: a timed out dial whose agent answers after the next agent already joined ends the confbridge when the stray is hung up; the caller then continues with the queue's next action.
13. **Cleanup order.** Groupcall hangup and reservation release run before and independently of the queue list removal.
14. **Cooldown scope.** Only the assignment path applies it. `GetAgents` is unchanged.

`duration_service` is measured from `tm_service`.

The service timeout and the kick of a queuecall in `service` are **not** changed: that branch keeps calling `service_stop` as today. Extending the exit mechanism to it later only changes that branch.

## 4. Services

| Service | Change |
|---|---|
| bin-queue-manager | assignment, evaluation, exit, recovery, groupcall_hangup subscription, Redis records, wait loop sleep |
| bin-flow-manager | `service_exit`, queue stack recognition, forward and mismatch handling |
| bin-call-manager | target action id on a forced next, hold release on failure (required by the two additions in section 1) |
| bin-common-handler | two new request functions |
| bin-api-manager | docsdev RST sources and rebuilt HTML (needs an api-manager deploy) |
| bin-agent-manager | none |

No database schema, configuration, public field or status value changes.

## 5. Deployment order

One PR, any order, including two instances of different versions of one service.

| Mix | Effect |
|---|---|
| new queue, old flow | `service_exit` answers 404 and is retried (up to 10 minutes); the caller waits until flow-manager is updated. The wait is still bounded by the old 100 limit, which the added sleep reaches somewhat earlier (one more action per round). Resynchronizing an already stuck caller can end its activeflow there. |
| new flow, old queue | no sleep in the queue stack, so it is not recognized: behavior as today |
| new flow, old call | the target action id is ignored: behavior as today |
| new call, old flow | no target action id is sent: behavior as today |
| old queue instance handles an event of a new assignment | the health check of a new instance reads the same state within seconds |
| new queue instance sees an old assignment | no attempt record: old rules (service on caller join, 150 second rollback) |

## 6. Side effects

The caller hears the wait flow while the agent rings. `connecting` lasts as long as the ring, and `queuecall_connecting` / `queuecall_waiting` can occur several times per call. `queuecall_serviced`, `tm_service` and `duration_waiting` now mean an actual answer. Stored wait timeouts start to apply.

## 7. Verification

One test per completion condition; the defective ones must fail on the old code first. Cross-handler tests for the move race run the real flow-manager and call-manager handlers.

## 8. Not in scope

Sequential ringing of one agent's phones, app text, deleting a queue with waiting calls, queues without a wait flow, new settings.
