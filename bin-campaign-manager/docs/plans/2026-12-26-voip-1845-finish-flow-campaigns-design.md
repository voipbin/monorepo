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

## 3. Behaviour

| Event | Condition | Effect |
|---|---|---|
| `activeflow_updated` | `status != ended` or `reference_type != campaign` | dropped before any database query or RPC |
| `activeflow_updated` | no campaigncall with this activeflow id | dropped (on-complete activeflows) |
| `activeflow_updated` | campaigncall of reference type `flow` | finish as `success`, then check whether the campaign can stop |
| `activeflow_deleted` | campaigncall of reference type `flow` | finish as `success` if still open, then check whether the campaign can stop |
| either | campaigncall of reference type `call` | nothing, the call hangup handles it |

`success` means that the flow ended. It does not mean that every action succeeded: a finished flow and a failed one publish the same event.

A flow with actions left, or waiting in a `block` action, is not ended, so its campaigncall stays `progressing`.

## 4. Finishing exactly once

The check "is it already done?" followed by a write is not safe: the ended and deleted events, or two ended events, can both read `progressing`. A process local lock does not help with several replicas. The database decides instead, with a conditional update; only the caller whose update changed the row updates the outdial target, publishes the webhook and counts the metric.

- Finish an open campaigncall: `WHERE id=? AND status<>'done'`.
- Correct a recorded failure to success: `WHERE id=? AND status='done' AND result='fail'`, only when the ended event has `execute_count > 0`.

The correction covers an execute request that timed out although the flow ran later, like the late success of a call. `execute_count = 0` means that the flow never ran (for example a user stops or deletes an activeflow whose execution failed), so the failure stays. The deleted event never corrects.

The failure paths of `executeFlow` (activeflow create and execute) use the same conditional finish. An unconditional write there could overwrite a success that the event recorded while the failure path was still updating the outdial target.

For these flow paths the campaigncall is marked `done` first and the outdial target is updated after it. The opposite order of `Done()` matters only to the wait-or-stop step of call campaigns. `Done()` and the call paths do not change.

## 5. Stop decision race

`updateExecuteStop` sets `execute=stop` and calls `campaignStop`. With a campaigncall still open, `campaignStopping` reads `status=run` and then writes `stopping`. If the ended event finishes the campaigncall and writes `stop` between that read and that write, the write puts the campaign back to `stopping`, and no further event moves it. A short flow opens this window.

`campaignStopping` writes `stopping` only `WHERE status='run'`. When nothing changed, it refreshes the cached campaign and returns it without a webhook.

| Order | Result |
|---|---|
| `stop` written first | the conditional write changes nothing, stays `stop` |
| `stopping` written first | the later unconditional `stop` write wins |
| the event read `execute` before it was `stop` | the campaigncall is already `done` when `campaignStop` looks for open ones, so it stops at once |

This changes the behaviour of call campaigns only when the same race happens.

## 6. Out of scope and limits

- flow-manager, the OpenAPI contract and the database schema do not change.
- `activeflow_deleted` stays as the path for a missed ended event.
- During a rolling update an old replica can consume and drop an `activeflow_updated` event. Such a campaigncall is finished when its activeflow is deleted.
- Cache writes are "read the database, then set". If two writers of one row interleave, the cache can keep the older value. This is the existing behaviour of every update; a repeated stop request fixes a campaign.
- A failure recorded and corrected at almost the same time sends two outdial target updates whose order is not guaranteed.
- Two concurrent stop checks can each publish `campaign_status_stop`, as with call hangups today.
