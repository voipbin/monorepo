# VOIP-1845: finish flow campaigns when the activeflow ends

Line references and behaviour statements in sections 1 and 2 describe `origin/main` at `1df044de8`, before this change.

## 1. Problem

A flow campaigncall starts an activeflow with `reference_type=campaign` and `reference_id=<campaigncall id>`. campaign-manager only subscribes to `activeflow_deleted`. A flow that finishes is not deleted: flow-manager sets `status=ended` and publishes `activeflow_updated` (`activeflowhandler/stop.go`, `db.go` `updateStatus`). The campaigncall stays `progressing`, so a `stopping` campaign never reaches `stop`.

## 2. Verified facts

- Normal finish, action error, loop limit and user stop all go through `Stop()`. `Delete()` calls `Stop()` first when the activeflow is not ended.
- The execute request is answered before the flow runs (`listenhandler/v1_activeflows.go`).
- An `on_complete_flow` activeflow inherits `reference_type` and `reference_id` and gets a new id (`activeflowhandler/start.go`).
- The event data is the whole `activeflow.Activeflow`, including `execute_count`, which grows by one for every action taken (the finish action included).
- Events are handled in one goroutine each, and the service can run more than one replica.

- `execute_count` is 0 only when the activeflow was ended before its first action was selected (the run failed early, or a user stopped or deleted it).
- An activeflow execute request that times out after 3 seconds can still be handled by flow-manager later. A create request that times out leaves at most an activeflow that is never executed.
- `campaignStopNow` and `campaignStopping` write the campaign status without a condition.

## 3. Behaviour

| Event | Condition | Effect |
|---|---|---|
| `activeflow_updated` | `status != ended` or `reference_type != campaign` | dropped before any database query or RPC |
| `activeflow_updated` | no campaigncall with this activeflow id | dropped (on-complete activeflows) |
| `activeflow_updated` | campaigncall of reference type `flow` | finish as `success`, then check whether the campaign can stop |
| `activeflow_deleted` | campaigncall of reference type `flow` | finish as `success` if still open, then check whether the campaign can stop |
| either | campaigncall of reference type `call` | nothing, the call hangup handles it |

A flow campaigncall that is already `done` still gets the stop check, so a caller whose update changed nothing checks too (today the deleted event returns at once). The stop check also runs when finishing the campaigncall returned an error, as the deleted event does today.

`success` means that the flow ended. It does not mean that every action succeeded: a finished flow and a failed one publish the same event. This includes a flow that was ended before its first action (`execute_count = 0`) while its campaigncall was still open, because it failed early or a user stopped it: the target is not tried again.

A flow with actions left, or waiting in a `block` action, is not ended, so its campaigncall stays `progressing`.

## 4. Finishing exactly once

The check "is it already done?" followed by a write is not safe: the ended and deleted events, or two ended events, can both read `progressing`. A process local lock does not help with several replicas. The database decides instead, with a conditional update; only the caller whose update changed the row updates the outdial target, publishes the webhook and counts the metric.

The winner takes the outdial target id from the campaigncall it was given and updates the target before anything that can fail, so a failed re-read cannot leave the target `progressing`.

- Finish an open campaigncall: `WHERE id=? AND status<>'done'`.
- Correct a recorded failure to success: `WHERE id=? AND status='done' AND result='fail'`, only when the ended event has `execute_count > 0`.

The correction covers an execute request that timed out although the flow ran later, like the late success of a call. It applies only to a campaigncall that is already recorded as failed: `execute_count = 0` means that the flow never ran (for example a user stops or deletes an activeflow whose execution failed), so that failure stays. The deleted event never corrects.

The failure paths of `executeFlow` (activeflow create and execute) use the same conditional finish. An unconditional write there could overwrite a success that the event recorded while the failure path was still updating the outdial target.

For these flow paths the campaigncall is marked `done` first and the outdial target is updated after it, because only the winner of the update may touch the target. If the target update fails, or the process stops in between, the target stays `progressing` and no later event retries it (`Done()` does not retry a failed target update either). The opposite order of `Done()` matters only to the wait-or-stop step of call campaigns. `Done()` and the call paths do not change.

## 5. Stop decision race

`updateExecuteStop` sets `execute=stop` and calls `campaignStop`. With a campaigncall still open, `campaignStopping` reads `status=run` and then writes `stopping`. If the ended event finishes the campaigncall and writes `stop` between that read and that write, the write puts the campaign back to `stopping`, and no further event moves it. A short flow opens this window.

`campaignStopping` writes `stopping` only `WHERE status='run'`. When nothing changed, it refreshes the cached campaign and returns it without a webhook.

| Order | Result |
|---|---|
| `stop` written first | the conditional write changes nothing, stays `stop` |
| `stopping` written first | the later unconditional `stop` write wins in the database (the cache limit of section 6 applies) |
| the event read `execute` before it was `stop` | the campaigncall is already `done` when `campaignStop` looks for open ones, so it stops at once |

This changes the behaviour of call campaigns only when the same race happens.

## 6. Out of scope and limits

Not changed:

- flow-manager, the OpenAPI contract and the database schema.
- `activeflow_deleted` stays as the path for a missed ended event.
- The campaign `stop` write. Two concurrent stop checks can each publish `campaign_status_stop` and count the stop metric. Concurrent call hangups can do this today. With this change, flow campaigns can do it too: two activeflows of one campaign ending together, an ended event meeting the execution loop's stop, or the deletion of a running activeflow, which publishes both events. The exactly-once rule of this change covers the campaigncall (webhook, metric, outdial target).

A flow campaigncall stays `progressing` until its activeflow is deleted when the ended event is not delivered or not usable:

- flow-manager stops or restarts while running the flow, or the status write or the event publish fails;
- the event still carries the old status because of a flow-manager cache update failure;
- the campaigncall lookup fails in campaign-manager (an error is treated like "not found", as for the other events);
- during a rolling update an old replica consumes and drops the event;
- the conditional finish itself fails with a database error (the ended event is not sent again, and the failure path of `executeFlow` then leaves the target `progressing` too);
- it was already left `progressing` before this change.

A campaigncall whose activeflow was never created or never executed (a process stop between the steps) also stays open.

Existing behaviour that the new path shares:

- `campaignStopNow` checks and then writes. A run request between the stop check and the write can be overwritten with `stop`.
- Cache writes are "read the database, then set". If two writers of one row interleave, the cache can keep the older value until the next write of the row or the cache expiry. A repeated stop request does not always repair this.
- `isStoppable` treats a failed lookup of ongoing campaigncalls as "none".
- A failed cache update is ignored, so the winner's webhook can carry the older state, as with `Done()`.
- A failure recorded and corrected at almost the same time sends two outdial target updates whose order is not guaranteed. If the `idle` update arrives last, the target can be tried again although its flow ran.

## 7. Implementation plan

### 7.1 Database (`pkg/dbhandler`)

Three conditional updates. Each returns whether its own update changed a row (`RowsAffected`). `tm_update` changes on every matched row, so counting matched or changed rows gives the same answer.

| Method | Condition | Cache refresh |
|---|---|---|
| `CampaigncallUpdateStatusDone(ctx, id, result)` | `status<>'done'` | when changed |
| `CampaigncallUpdateResultSuccess(ctx, id)` | `status='done' AND result='fail'` | when changed |
| `CampaignUpdateStatusStopping(ctx, id)` | `status='run'` | always |

### 7.2 Campaigncall (`pkg/campaigncallhandler`)

- `DoneIfOpen(ctx, cc, result) (changed bool, err error)`: conditional finish. `changed` stays true when the winner's later step fails, so a winner is never taken for a loser. The two event handlers return only an error. Used by the two event handlers and by the two activeflow failure paths of `executeFlow`.
- `EventHandleActiveflowDeleted(ctx, cc)`: `DoneIfOpen(success)`.
- `EventHandleActiveflowEnded(ctx, cc, executed)`: `DoneIfOpen(success)`; if that changed nothing and `executed` is true, try the fail to success correction. It does not look at the status it read before, so a failure recorded after the read is corrected too.
- The winner runs, in this order: outdial target update with `cc.OutdialTargetID`, done metric, re-read, webhook. A target update error does not skip the metric and the webhook; it is returned after them, as in `Done()`.
- A database error of a conditional update (including `RowsAffected`) returns `changed=false` with the error: no side effect and no correction. When both the target update and the re-read fail, both errors are returned.
- A campaigncall which was soft deleted in the meantime is corrected too: its flow ran, so its target must not be tried again.
- A correction publishes `campaigncall_updated` and counts the metric once more, like the late success of a call.

### 7.3 Campaign (`pkg/campaignhandler`)

- `campaignStopping` uses `CampaignUpdateStatusStopping`. When it changed nothing, it returns the current campaign without a webhook.
- `EventHandleActiveflowDeleted` is renamed to `EventHandleActiveflowFinished`; both activeflow events use it. Its body does not change.

### 7.4 Subscription (`pkg/subscribehandler`)

- Bind `flow-manager` `activeflow_updated` and dispatch it.
- The updated handler drops the event before any query unless `status=ended` and `reference_type=campaign`.
- Both activeflow handlers: look up by activeflow id, return for a non-`flow` campaigncall, finish it, then run the campaign stop check even if finishing failed.

Mocks of `dbhandler`, `campaigncallhandler` and `campaignhandler` are regenerated with `go generate`.

### 7.5 Tests

- RED on the code before this change, using only symbols that exist there: an ended `activeflow_updated` event given to `processEvent` must look up the campaigncall, and the binding golden list.
- Existing tests that change their expectations: subscribehandler (done campaigncall, method name, pattern count), campaignhandler (`stopping` write, `executeFlow` failure paths, method name), campaigncallhandler (deleted event order).
- dbhandler (sqlite): each condition, the second call, the cached row.
- campaigncallhandler: winner side effects, loser has none, target error still publishes, failed re-read still updates the target, correction only with `executed`.
- campaignhandler: no `stopping` webhook when nothing changed; failure paths of `executeFlow`.
- subscribehandler: filtered events touch nothing; call campaigncall untouched; unknown activeflow; done campaigncall still checks the stop; binding golden list.

### 7.6 Documentation

`bin-campaign-manager` `docs/architecture.md`, `docs/domain.md`, `docs/operations.md`, `CLAUDE.md`; `docs/architecture/service-dependency-graph.md`; RST `campaign_overview.rst`, `campaign_struct_campaign.rst`, `campaign_struct_campaigncall.rst` with the rebuilt HTML.
