# VOIP-1848: keep campaigns running past refused contacts and finish lost campaign calls

## 1. Problems

Verified on main at 1df044de8.

- R1. `campaignHandler.Execute` sends every dial error to `updateExecuteStop`. One refused contact stops the whole campaign.
- R2. A campaigncall leaves `dialing`/`progressing` only when an event arrives. A lost or failed event, a hangup reason that is not in the result table, or a flow that ends without its activeflow being deleted leaves the row open. `isStoppable` then stays false forever.
- R3. `Done` and `campaignStopNow` read and then write. Two handlers on the same row repeat the webhook, the metric and the outdial target update.
- R4. The outdial target "available" query does not look at the deleted state of the parent outdial.
- R5. `destination_0..4` of an outdial target are `null` on the wire when empty; the OpenAPI schema does not say so.

## 2. Approach

### 2.1 Refused contacts (R1)

A dial error fails only the target, and the campaign goes on, when it is one of:

- a `VoipbinError` with domain `call-manager` and reason `DESTINATION_NOT_WHITELISTED` or `NO_ROUTE_AVAILABLE`;
- a destination of a call campaign whose type is not `sip` or `tel`. campaign-manager checks this itself, before asking call-manager, because call-manager refuses it with an untyped error.

Every other error stops the execution as before (balance, identity verification, customer state, source number, configuration or billing lookup, RPC timeout, untyped errors, the same reason name from another domain).

The refused attempt still counts as a try. The target is retried with the outplan's interval and count.

### 2.2 Finishing a campaigncall once (R3)

All transitions are conditional updates; only the caller that changed the row runs the side effects. The `result` column is the claim, so no new column, lock or dependency is needed.

| Step | Condition | Side effects of the winner |
|---|---|---|
| claim: set `result` | open and `result` empty | update the outdial target |
| mark done: set `status=done` | open and `result` equals the value the caller holds | updated webhook, done metric |
| late success, row still open | open and `result=fail` | target to done (the finisher publishes) |
| late success, row done | done and `result=fail` | target to done, webhook, metric |
| resume a claim | open, `result` set, `tm_update` older than the minimum age | update the target, mark done |

- The target is still updated before the row is marked done. The end of campaign check depends on it.
- If mark done finds that the result was corrected to `success` in between, it marks done with `success` and writes the target as done again, so a late `idle` cannot be the last write.
- A resumed claim skips the target update when a newer campaigncall exists for the same outdial target: that target was already released and dialed again.
- This change adds no new correction path: the late success correction stays on the call hangup path (VOIP-1845 adds one for the activeflow ended event, on the same conditional write).
- The "newer campaigncall" guard applies to every row the pass finishes, not only to resumed claims. A process that dies between the campaigncall insert and setting the target `progressing` leaves an open row while the target is dialed again.

### 2.2a Campaign stop transitions (R3)

The campaign status writes become conditional, and only the caller that changed the row publishes the webhook and counts the metric.

| Transition | Condition |
|---|---|
| to `stopping` | status is `run` |
| to `stop` (every caller of `campaignStopNow`) | status is `run` or `stopping`, and `execute` is `stop` |
| to `stop` from the pass | status is `stopping`, and `execute` is `stop` |

The failure path of the run request (the first execute message could not be sent) sets `execute=stop` before it stops the campaign, so it meets the condition. A run request that arrives between the check and the write is not overwritten.

### 2.3 Lost ends (R2)

A new internal pass, `POST /v1/campaigncalls/reconcile`, looks at open campaigncalls older than 10 minutes and asks the owner of the reference:

| Case | Action |
|---|---|
| call is `hangup` | same handling as the hangup event |
| call not found (typed, call-manager) | fail |
| activeflow ended or deleted | success |
| activeflow not found (typed, flow-manager) | fail |
| still in progress | nothing |
| lookup error or timeout | nothing, next pass |

A hangup reason that is not in the result table counts as `fail`, both in the event path and in the pass.

After the rows, the pass looks at every `stopping` campaign with no open campaigncall. A failed lookup of the open calls does not count as "none". With `execute=stop` it is stopped at once. With `execute=run` the execute chain normally sets `stop` within seconds; if the campaign has not changed for 10 minutes the chain is lost, and the pass sets `execute=stop` (the same conditional release the execution loop uses, only while the campaign is not `run`) and stops it. Both stops go through `campaignStopNow`.

Bounds of one pass: at most 500 campaigncalls and 500 campaigns, its own timeouts of 60 seconds for the rows and 30 for the campaigns (the schedule timeout is 120 seconds). Rows are read oldest first. When a pass reaches a bound, the next pass of the same process continues after the last row it looked at, and starts over at the end, so calls that are still in progress cannot hide the rows behind them.

The first pass after the deploy finishes whatever is left open from before, with the usual webhooks. A target closed as `fail` this way can be dialed again when its campaign runs.

The pass is triggered by a new platform schedule (every 5 minutes, enabled) in bin-schedule-manager. A lost end is finished within about 15 minutes.

Alternatives:

- Reusing the existing flow reconcile schedule (every 6 hours): too slow.
- A ticker inside campaign-manager: no migration, but it runs in every replica, has no execution record, and differs from every other periodic job of the platform.

### 2.4 Deleted outdial (R4)

The available query requires a parent outdial that is not deleted. A target without a parent row is not returned. Calls in progress are not touched and target rows are not changed.

### 2.5 OpenAPI (R5)

`destination_0..4` become `type: object`, `nullable: true`, `allOf: [CommonAddress]` (in OpenAPI 3.0 `nullable` needs a `type` in the same schema object). The generated Go types do not change (verified with oapi-codegen: only field comments differ), and openapi-typescript yields `CommonAddress | null`. Response bodies do not change. A validator that applies `allOf` strictly still refuses `null` here; the only 3.0 form it accepts (`anyOf` with a null enum) would turn the generated Go types into unions, so it was not chosen.

### 2.6 Next campaign (VOIP-1846)

Only the normal end of the execution loop starts the next campaign. A campaign whose last target is refused reaches that end like any other. The stops in this document (account errors, the `stopping` sweep of the pass) go through `campaignStopNow` and start nothing. The pass never ends a `run` campaign: it finishes the campaigncall and the execution loop ends the campaign, so the next campaign is started once.

## 3. Schema and schedule changes (impact analysis)

Two migrations.

- `bin-campaign-manager`: index `(status, tm_create)` on `campaign_campaigncalls`, `ALGORITHM=INPLACE, LOCK=NONE`.
- `bin-schedule-manager`: one `INSERT ... SELECT ... WHERE NOT EXISTS` that adds the schedule row by name.

| Item | Assessment |
|---|---|
| Destructive operations | DROP, TRUNCATE, UPDATE, DELETE, type change, rename, new constraint: none. INSERT SELECT: yes (the schedule row), so the PR is marked `[DESTRUCTIVE]`. Existing rows are not touched; a row with the same name, disabled or soft deleted included, blocks the insert. |
| Rolling deploy compatibility | The index is invisible to old code. The schedule row targets a new route: if schedule-manager is deployed first, the request fails with 404 and is recorded as a failed execution until campaign-manager is up. Old and new campaign-manager replicas can run together; the old one keeps its unconditional writes until it is replaced. No column changes. |
| Lock and duration | Online index build on a table with one row per dial attempt. One row insert. |
| Rollback | Revert the code and ship a new image; migration files stay. Old code works with the index. The schedule row stays and records failures until disabled. |
| Data loss | None. The migrations do not touch existing rows. The first run of the pass closes campaigncalls that are already stuck (see 2.3). |

## 4. Not in scope

- `end_handle=continue` with a deleted list: no more dialing, the campaign stays `run`.
- `isStoppable` returns true when the lookup of open calls fails.
- A lost execute message of a `run` campaign; an outdial target left `progressing` without a campaigncall.
- Subscribing to the activeflow ended event (VOIP-1845).

## 5. Remaining limits

A flow campaigncall whose activeflow was created but never executed (the process died between the two requests) stays open: the activeflow reports `running`.

No distributed lock is used. A process that dies inside a few milliseconds window can leave: a correction written but the target not updated; or a row marked done whose webhook and metric were not sent. These are not repeated.

## 6. Verification criteria

- Tests that fail before the change: a refusal by each of the two reasons and by the address type leads to the next execute, and the other errors stop.
- Conditional updates on the sqlite test database: one winner; correction on open and done rows; resume only after the minimum age.
- Each row of the table in 2.3, resumption after an interruption, and the stopping sweep.
- The available query on MariaDB: deleted outdial and orphan return nothing, a live outdial returns the same rows in the same order.
- Both services against local containers with a fake call-manager.
