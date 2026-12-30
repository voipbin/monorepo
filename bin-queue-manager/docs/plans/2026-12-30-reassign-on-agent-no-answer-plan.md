# Reassign on agent no-answer (VOIP-1891): implementation plan

Design: 2026-12-30-reassign-on-agent-no-answer-design.md. Baseline 6086f7f5d9.

## 1. bin-common-handler (pkg/requesthandler)

- `CallV1CallActionNextIfNotAt(ctx, callID, targetActionID uuid.UUID) error`: POST `/v1/calls/<id>/action-next` with `{"force":true,"target_action_id":<id>}`. `CallV1CallActionNext` unchanged.
- `FlowV1ActiveflowServiceExit(ctx, activeflowID, serviceID uuid.UUID) (bool, error)`: POST `/v1/activeflows/<id>/service_exit` `{"service_id":<id>}`, response `{"exited":bool}`. Response type `activeflow.ServiceExitResult{Exited bool json:"exited"}` in bin-flow-manager/models/activeflow.

## 2. bin-call-manager

- `request.V1DataCallsIDActionNextPost` gains `TargetActionID uuid.UUID json:"target_action_id,omitempty"`.
- `listenhandler.processV1CallsIDActionNextPost` passes it to `ActionNextForce(ctx, c, targetActionID)`.
- `ActionNextForce`: `if targetActionID != uuid.Nil && c.Action.ID == targetActionID { return nil }` before anything else. Internal callers (digit.go uses the RPC, not the method) are unaffected.
- `ActionNext`: when `FlowV1ActiveflowGetNextAction` fails, `updateActionNextHold(ctx, c.ID, false)` (log on error) and return nil.

## 3. bin-flow-manager

- Beyond 100 nested stacks a queue wait flow counts toward the execution limit again, so a flow fetching itself ends.
- `activeflowhandler`: `queueStackID(stackMap, stackID) (uuid.UUID, bool)`: walk `stackID` and its `ReturnStackID` ancestors (each stack visited once); a stack other than `stack.IDMain` whose actions include a `sleep` with `ID == stack.ID` is the queue stack.
- `updateCurrentAction`: when the new current stack is in a queue stack: increment `ExecuteCount` only if the action type is not in the exempt set; append to `ExecutedActions` only while `len < 100`; and, in `PushStack` (the next `fetch_flow`), delete the queue stack's earlier sub-stacks that are not on the new return chain (today `updateCurrentAction` re-reads the map and loses every release, which the 100 limit kept bounded). The last released sub-stack stays until then, so its action ids are still recognized after an exit. Test: the stack count does not grow over many rounds. Outside: unchanged.
- `updateNextAction`:
  - validate the current action id; on mismatch: if reference type is call and a forward is pending, continue; else if the current stack is in a queue stack, or the requested action id belongs to a stack of the map that is in a queue stack (a stale request of a caller that already left the queue), return `errCurrentActionMismatch` (wrapped); else return the plain error as today.
  - on a matching id: if a forward is pending, `ForwardActionID == CurrentAction.ID` and `ForwardStackID` is in a queue stack, ignore the forward (take the natural next).
  - `ExecuteNextAction`: `errors.Is(err, errCurrentActionMismatch)` returns without `stopWithoutReturn`.
- `SetForwardActionID`: forced call: if the target is in a queue stack and is not the queue sleep use `CallV1CallActionNextIfNotAt(ref, targetAction.ID)`; else `CallV1CallActionNext(ref, true)` as today (general flows unchanged).
- `ServiceExit(ctx, id, serviceID) (bool, error)` under `GetWithLock`: ended -> true. `serviceID` reachable from `CurrentStackID` or `ForwardStackID` by the return chain (including being that stack) -> forward to the action after `serviceID`'s return point (`GetNextAction(return stack, return action)`), store; the queue stack and its sub-stacks stay in the map so that stale requests are recognized, force (`IfNotAt` with that action id; for reference type call only), return false. Not reachable: forward pending and reference call -> force again, false; else true. The finish action is forwarded like `PopStackWithStackID` does (the flow ends, as today). Activeflow not found -> true.
- listenhandler route `/v1/activeflows/<uuid>/service_exit` POST.
- `actionHandleQueueJoin`: unchanged.

## 4. bin-queue-manager

### cachehandler (Redis, TTL 24 h unless noted)
| key | content |
|---|---|
| `queue:queuecall:attempt:<qc>` | JSON `{agent_id, flow_id, started_at}` |
| `queue:queuecall:assign:<qc>` | assignment lock, SETNX, 15 s |
| `queue:queuecall:forwarded:<qc>:<groupcall>` | SETNX unix ms of the first move request |
| `queue:queuecall:forward:<qc>` | throttle, SETNX 3 s |
| `queue:queuecall:entered:<qc>` | the caller was seen in the confbridge |
| `queue:queuecall:tried:<qc>` | hash agent id -> unix ms |
| `queue:agent:cooldown:<agent>` | 30 s |
| `queue:groupcall:<groupcall>` | queuecall id |
| `queue:queuecall:exit` | set of queuecall ids with a pending exit |
| `queue:agent:release` | set of `agent:queuecall` whose release failed |
| `queue:queuecall:desync:<qc>` | observed `call_action:flow_action`, 30 s |

### queue stack
`createActions`: `[fetch_flow(target), sleep(id = queuecall id, 1000 ms), empty(next = target), confbridge_join]`. `createActions` takes the queuecall id.

### assignment (assign.go)
`assign(ctx, qc)` returns whether a dial started:
1. re-read; status must be `waiting`.
2. wait limit passed -> `end(qc)`.
3. candidates = `GetAgents(available)`; none -> return.
4. confbridge `progressing` else `end(qc)`.
5. drop cooled-down agents; order: not tried (shuffled for random routing), then tried by oldest.
6. for each: `Execute`; `errAgentNotReservable` -> next; anything else -> return.

`Execute(ctx, id, agentID)`: assign lock (busy -> error); create the temporary flow; write attempt; reserve (fail -> `errAgentNotReservable`); record tried; dial (fail or empty groupcalls: cooldown, then release, return); CAS connecting (error or lost: hang up groupcall, release); write `queue:groupcall`; release the lock; then `evaluate(qc)` (so a rollback found there can assign again at once). No forward here.

### evaluate (evaluate.go)
`evaluate(ctx, qc, customerEntered bool, periodic bool)`; acts only on `connecting` with a matching attempt (`attempt.flow_id == groupcall.flow_id`); RPC errors return (next tick retries). `customerEntered` (or presence) is stored in `queue:queuecall:entered` before the RPCs, so a later tick still knows it. Follows design decision 7 and 12. The groupcall is ended when not found or status `hangup`. A call of the confbridge is the agent when `call.flow_id == attempt.flow_id` or its groupcall chain (`groupcall_id`, then `master_groupcall_id`, depth 10) reaches `qc.groupcall_id`. Missed = rollback with `groupcall.answer_call_id == nil` -> cooldown before release.

### terminate and rollback
- `UpdateStatusAbandoned`: after the CAS: hang up groupcall and release first, then remove from the queue list (log only on error), confbridge delete, variables, clear attempt keys.
- `end(qc)` (timeout, kick of waiting/connecting, evaluate give-up, confbridge ended): add to exit set; `UpdateStatusAbandoned`; if the result is not `abandoned`, remove from the set; else `tryExit`.
- `tryExit(qc)`: `done` or `service` removes the record; other live statuses keep it (an end may be in progress); for `abandoned`: `ServiceExit`; then, when exited, the resync check below (without the queue sleep rule, forwarding to the activeflow's current action) brings a caller that lost the response up to date. Remove from the set when exited, `call.action.id == af.current_action.id` (or the call ended) and `now - tm_end >= 10s`, or `now - tm_end > 10 min`.
- `Kick`: status `service` keeps the current code path (service_stop, return). Other live statuses use `end`. If the CAS lost to `service`, return the fresh queuecall. `kickForce`: `service` unchanged; otherwise `end`. `TimeoutWait`: unchanged guard, calls `Kick`.
- `UpdateStatusWaitingRollback(ctx, qc)`: CAS; cooldown (when missed) then release; hang up groupcall; event; `assign`. The attempt record is not deleted here (a newer assignment may already have written its own; the flow id check ignores a stale one). It is deleted only when the queuecall is serviced or ended. No `AddWaitQueueCallID`. The backstop metric is counted only by periodic callers.
- `UpdateStatusService`: `duration_waiting` unchanged; also delete attempt keys. `UpdateStatusDone`: `duration_service` from `tm_service` (0 when nil).
- `deleteVariables`: skip when `voipbin.queuecall.id` of the activeflow is another queuecall.
- release helper: on error add to the release set.

### events
- `EventCallConfbridgeJoined(ctx, callID, confbridge)`: if the confbridge is a queue confbridge, load the queuecall by `confbridge.ReferenceID`. Caller call (`reference_id`): no matching attempt -> current behavior (`UpdateStatusService`); else `evaluate(customerEntered=true)`. Other call: `waiting` -> hang up unless an assignment holds the lock; `connecting` -> `evaluate`.
- `EventCallConfbridgeLeaved(ctx, callID, confbridge)` (same lookup as Joined: by `confbridge.ReferenceID` for a queue confbridge; interface, mock and `subscribehandler` change with it): caller on `connecting` with attempt -> `evaluate(customerEntered=true)`; caller otherwise -> current behavior; non-caller on `connecting` -> `evaluate`.
- new `EventCallGroupcallHangup(ctx, groupcallID)`: look up `queue:groupcall`; `evaluate`. New subscription pattern `groupcall_hangup`.
- `EventAMAgentAvailable`: per queue, list the 10 oldest waiting; `assign` until one dials.
- `matchWaitingQueuecall` = `assign`.

### health and reconcile
- `HealthCheck`: ended: if in exit set -> `tryExit`, reschedule; else stop. `connecting`: `evaluate(periodic)`. `waiting`: wait limit -> `end`; resync check (design decision 7, last item); stale attempt of a dead `Execute` (attempt older than 30 s, status waiting, lock free) -> release and delete. Then the existing call check. `waiting` ends with `assign` (next agent within 5 s after a failed dial).
- resync check: `call = CallGet`, `af = FlowV1ActiveflowGet`; behind if (`call.action` is the queue sleep and `now - tm_execute > 5s`) or (`call.action.id != af.current_action.id` with the same pair stored by the previous check) -> `FlowV1ActiveflowUpdateForwardActionID(af, qc.ID, true)` (after an exit: `af.current_action.id` instead of `qc.ID`).
- `Reconcile`: connecting list (all, cutoff now): with matching attempt -> `evaluate(periodic)`; without -> rollback when older than 150 s (current rule). waiting: `assign`. exit set: `tryExit`. release set: retry release.

## 5. Docs
docsdev RST files of queue, flow and agent behaviour, rebuilt HTML; service docs of queue, flow, call (`docs/*.md`); openapi descriptions only if wrong.

## 6. Tests
One test per completion condition 1-14 in the owning package; defects shown failing on the old code. cross test for the move race (condition 14) in bin-flow-manager running the real flow-manager activeflow handler and the real call-manager call handler (mocked transport only), including a second request with the same stale id after `service_exit` was consumed, and a lost response across the exit (also with the last wait flow action id).
