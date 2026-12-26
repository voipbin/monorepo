# VOIP-1848 implementation plan

Design: `2026-12-26-voip-1848-refusals-and-lost-calls-design.md`.

## 1. bin-campaign-manager

### 1.1 `pkg/dbhandler` (conditional writes; each returns `changed bool`, then refreshes the cache)

| Function | WHERE (besides `id`) | SET |
|---|---|---|
| `CampaigncallClaimResult(id, result)` | `status<>'done'`, `result=''` | `result`, `tm_update` |
| `CampaigncallMarkDone(id, result)` | `status<>'done'`, `result=?` | `status=done`, `tm_update` |
| `CampaigncallCorrectResult(id, done)` | `result='fail'`, `status='done'` or `status<>'done'` | `result=success`, `tm_update` |
| `CampaigncallReclaim(id, before)` | `status<>'done'`, `result<>''`, `tm_update<before` | `tm_update` |
| `CampaignUpdateStatusFrom(id, status, from, executeStopOnly)` | `status IN from`, optionally `execute='stop'` | `status`, `tm_update` |
| `CampaignUpdateExecuteStopIfNotRun(id)` (shared with the execution loop) | `status!='run'` | `execute=stop`, `tm_update` |

Reads:

- `CampaigncallListOpen(afterCreate *time.Time, afterID, createdBefore, limit)`: `status IN (dialing, progressing)`, `tm_create<createdBefore`, `(tm_create, id)` after the cursor, ordered ascending.
- `CampaigncallExistsNewer(outdialTargetID, tmCreate)`: a campaigncall of the target with `tm_create` later.

`CampaigncallUpdateStatusAndResult` and `CampaignUpdateStatus` lose their last caller and are removed.

### 1.2 `pkg/campaigncallhandler`

- `DoneIfOpen(cc, result) (changed bool, error)`: claim; lost claim: `false`, no side effects; won: `finish`. `Done(id, result)` is get, `DoneIfOpen`, get.
- `finish(cc, result, checkNewer)`: target update (skipped when `checkNewer` and a newer campaigncall exists; a failed lookup returns and leaves the claim for a later resume), mark done with `result`; on no change and `result<>success`, mark done with `success` and, unless the target update was skipped for a newer campaigncall, write the target as done; if neither changed, return the row. Winner: get, publish `campaigncall_updated`, count `campaigncall_done_total`. A failed target update is returned as an error after the row is marked done, as today.
- `EventHandleReferenceCallHungup`: the early skip for done rows stays. Call `Done`. When the result is `success`, then always try the correction: first the open row (target done), then the done row (target done, webhook, metric). Nothing has to know who won the claim: a row finished with `success` does not match `result='fail'`, and a row only moves from open to done, so this order misses none.
- `calcCampaigncallResultByCallHangupReason`: an unknown reason is `fail`.
- `ListOpen(...)` and `Reconcile(cc, before) (ReconcileOutcome, error)`:
  - `result` set: reclaim with `before`; won: `finish(cc, cc.Result, true)`; else skipped.
  - reference `call`: `CallV1CallGet`. Typed `NOT_FOUND` of `call-manager`: fail. `status=hangup`: result from the hangup reason. Otherwise skipped. Other error: failed.
  - reference `flow`: `FlowV1ActiveflowGet`. Typed `NOT_FOUND` of `flow-manager`: fail. `ended` or `tm_delete` set: success. Otherwise skipped. Other error: failed.
  - other reference types: skipped.
  - finishing = claim, then `finish(..., true)`, on a context without the pass's cancellation.

### 1.3 `pkg/campaignhandler`

- `execute.go`: `isTargetRefusal(err)` = `errDestinationTypeNotSupported`, or `VoipbinError` with domain `call-manager` and reason `ReasonDestinationNotWhitelisted` or `ReasonNoRouteAvailable`. A refusal falls through to the 500 ms next execute. `executeCall` checks the destination type after creating the campaigncall, and fails it without calling call-manager.
- `status_stop.go`: `campaignStopping` uses `CampaignUpdateStatusFrom(stopping, [run], false)`; `campaignStopNow(ctx, id, from...)` (default `run`, `stopping`) uses `CampaignUpdateStatusFrom(stop, from, true)`. When nothing changed both return the current campaign without webhook or metric.
- `status_run.go`: the failure path of the first execute sets `execute=stop` before `campaignStopNow`.
- `reconcile_campaigncall.go`: `ReconcileCampaigncalls(ctx)`. Own time budgets, 60 s for the rows and 30 s for the sweep, so slow lookups cannot starve the sweep; rows older than 10 minutes, pages of 100, at most 500 rows, cursor kept in the handler (mutex), reset at the end of the list. Then the sweep over `status=stopping`, `deleted=false` campaigns (pages of 100, at most 500, own cursor): open calls lookup; error counts as failed; none and `execute=stop`: stop; none, `execute=run` and `tm_update` older than 10 minutes: set execute stop (conditional), stop. `err` is returned only when the first list fails.

### 1.4 Other

- `models/campaigncall/reconcile.go`: `ReconcileResult{checked, finished, skipped, failed, stopped, partial}`.
- `pkg/listenhandler`: `POST /v1/campaigncalls/reconcile`.
- Metrics: `campaigncall_reconcile_finished_total`, `campaigncall_reconcile_failed_total`.
- `migrations/000002_campaign_campaigncalls_add_index_status_tm_create.{up,down}.sql`; the sqlite schema gets the same index.

## 2. bin-schedule-manager

`migrations/000003_schedule_schedules_seed_campaigncall_reconcile.{up,down}.sql`: name `campaigncall-reconcile`, `*/5 * * * *`, `bin-manager.campaign-manager.request`, `POST /v1/campaigncalls/reconcile`, timeout 120000, retry 0, enabled, inserted only when no platform row has that name (`SELECT ... FROM DUAL WHERE NOT EXISTS`). Down does nothing. `migrations_test.go`, `CLAUDE.md`, `docs/`.

## 3. bin-outdial-manager

`outdialTargetSelectAvailable` requires `exists (select 1 from outdial_outdials ... tm_delete is null)`. The sqlite tests create the parent outdial; new cases for a deleted and a missing parent.

## 4. API and documents

- `bin-openapi-manager/openapi/openapi.yaml`: `type: object` + `nullable` + `allOf` on `destination_0..4`; regenerate `bin-openapi-manager`, `bin-api-manager` server code and redoc files.
- RST: `campaign_overview`, `campaign_struct_campaigncall`, `outdial_overview`; clean rebuild of the HTML.
- `docs/` of campaign-manager and outdial-manager.

## 5. Tests

Written with the code; the refusal tests are run against the unchanged code first and must fail.

- Refusals: each reason, wrong address type, and each other error (balance, identity, customer state, source, billing, outbound config, timeout, untyped, same reason from another domain).
- DB: each conditional write has one winner; correction of open and done rows; reclaim only after the age; open list order and cursor.
- Finishing: every row of the design table, concurrent correction, newer campaigncall, unknown reason.
- Stop: one webhook for two callers, run request not overwritten, run failure path, sweep cases.
- Existing tests that change with the behaviour: the two "unknown hangup reason returns an error" cases now expect `fail`; expectations of the unconditional writes (`CampaigncallUpdateStatusAndResult`, `CampaignUpdateStatus`) move to the conditional ones. Both unconditional functions and `updateStatusDone` lose their last production caller and are removed.
- MariaDB: available query, migrations up/down/up with existing data.
- Container run of campaign-manager and outdial-manager with a fake call-manager.

## 6. VOIP-1845 (changes the same files)

VOIP-1845 subscribes to the activeflow ended event and adds its own "finish once" write (`DoneIfOpen`, a conditional `status=done` write), a success correction for the ended event, and a conditional `stopping` write. There must be one implementation of "finish once". Whichever merges second rebases on the first. If VOIP-1845 is on main first, this change rebases and:

- keeps its names (`DoneIfOpen`, `CampaignUpdateStatusStopping`, the conditional update helper) and its event handlers, including the rule that an activeflow that ran no action does not correct a failure;
- makes `DoneIfOpen` claim-then-mark-done, and its ended-event correction use the two-step correction above (open row, then done row);
- keeps one conditional writer per statement, so no unconditional or claim-blind finish remains.
