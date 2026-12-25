# VOIP-1846: implementation plan

Design: `2026-12-26-voip-1846-start-next-campaign-design.md`. All paths are under `bin-campaign-manager/pkg`.

## dbhandler

New and changed methods. Every conditional write goes through one helper, `campaignUpdateIf(id, fields, condition) (bool, error)`: `UPDATE ... WHERE id AND condition`, rows affected, then the cache is refreshed whether a row changed or not. `tm_update` is always set, so a matched row counts as changed.

| Method | Sets | Condition |
|---|---|---|
| `CampaignUpdateEnd(id, outdialID)` | status=stop, execute=stop | status=run, execute=run, end_handle=stop, outdial_id |
| `CampaignUpdateExecuteStopIfNotRun(id)` | execute=stop | status<>run |
| `CampaignUpdateStart(id, from)` | status=run, execute=run | status in from, execute<>run or null, tm_delete null |
| `CampaignUpdateResume(id)` | status=run | execute=run, status<>run, tm_delete null |
| `CampaignUpdateStatusStop(id, from)` | status=stop | status in from, execute=stop |
| `CampaignDelete(id) (bool, error)` | tm_delete | status=stop |
| `CampaignGetFromDB(id)` | (read) | |

`CampaignUpdateStatus` and `CampaignUpdateStatusAndExecute` lose their last caller and are removed with their tests.

## campaignhandler

- `getFromDB(id)`: `CampaignGetFromDB` with the same typed not-found error as `Get`.
- `status_stop.go`: `isStoppable`, `campaignStopping` and `campaignStopNow` use `getFromDB` for every read, before and after the write. `campaignStopNow(id, from ...Status)` (default run and stopping) writes with `CampaignUpdateStatusStop(id, from)` and publishes the webhook and metric only when a row changed. `campaignStop`: when stop now returns a campaign that is still `run`, go on with `campaignStopping`. Call events call `campaignStopNow` directly and so never move a running campaign to stopping.
- `campaign.go`: `Delete` returns `CAMPAIGN_NOT_STOPPED` when the delete changes no row. `updateExecuteStop` is unchanged.
- `execute.go`:
  - the campaign is read with `getFromDB`.
  - status not `run`: `leaveExecution(id)` instead of `updateExecuteStop`.
  - no target: `end_handle=stop` goes to `executeWaitOrStop` for both types.
  - `executeWaitOrStop`: a failed second lookup stops as before. No target: `executeEnd(c)`.
- `next.go` (new):
  - `executeEnd(c)`: contacts set, readable and not deleted, else `updateExecuteStop`. `CampaignUpdateEnd`; error: `updateExecuteStop`; no row: `leaveExecution`. Row: metric, read from the database, stop webhook, `startNextCampaign(ended)`. If that read fails, publish the stop webhook from the row that was checked and start nothing: the end is recorded, and the execution is no longer this loop's to stop. The webhook carries status and execute `stop`.
  - `leaveExecution(id)`: `CampaignUpdateExecuteStopIfNotRun`. Error: the row is unknown, so go on as for a failed read below (the next `Execute` retries the leave, or continues a resumed campaign). Row: `isStoppable` (it treats a failed ongoing lookup as none, as the stop path does today), then `campaignStopNow(id, stopping)`. No row: read from the database. A campaign that is `run`/`run`, or a failed read, sends the next `Execute` with 5 s delay (an `Execute` of a campaign that is not `run` only leaves again). If that send fails, `updateExecuteStop`, so the campaign can be started again.
  - `startNextCampaign(prev)`: nil next returns. `validateCampaignChain`, read next from the database, check customer, deletion, `stop`/`stop`, `validateResources`, then `startExecution(next, {stop})`. Every skip logs its reason.
  - `validateCampaignChain(id, customerID, nextID) error`: walk of the design, `errCampaignChainLoop` for a loop, another error for a failed read or more than 1000 campaigns.
- `status_run.go`:
  - `campaignRun`: the decision loop of the design (database reads, at most 3 rounds, `validateResources` on the row of the round). A resume publishes the run webhook and counts the metric, as today.
  - `startExecution(id, from) (*Campaign, bool, error)`: `CampaignUpdateStart`; on a change read from the database, publish run, send `Execute` (1 s). A failed read or send: `CampaignUpdateExecute(stop)`, `campaignStop`, return the error.
- Save validation: `validateNextCampaignSave(id, customerID, nextID)`:
  1. nil next: ok. 2. next is id: `CAMPAIGN_CHAIN_LOOP`. 3. existing `isValidNextCampaignID`, else the existing untyped error. 4. `validateCampaignChain`: a loop is `CAMPAIGN_CHAIN_LOOP`, other errors are returned.
  `Create` and `UpdateResourceInfo` call it before `validateResources`; `UpdateNextCampaignID` reads the campaign (404) and calls it, and its refusal is a new untyped error (400). Every read of the chain walk is a database read.

## Other

`bin-openapi-manager` description and generated files, `bin-api-manager` generated files and docsdev source and build, service documents listed in the design.

## Tests (written with the code)

- `campaignhandler/chain_scenario_test.go`: real handlers over SQLite (the list in the design's Verification).
- The cache of the scenario tests keeps what was set and can be told to stop accepting writes, so a stale row is real.
- Besides the design's list: a failing end write; a failing leave write; `end_handle` or contacts changed during the check; a failed second target lookup; a failed read after winning a start; a failed send or read when leaving the loop; stop now refused for a running campaign going to stopping; a call event while the execution runs; the 400 mapping of the three save paths.
- `dbhandler/campaign_start_test.go`: every conditional method, both the matching and each non-matching condition.
- Existing mock tests are updated to the new calls.

## Rebase with VOIP-1848

Whichever is merged second keeps one `campaignUpdateIf`, one `CampaignUpdateStatusStop` and one `campaignStopNow(id, from ...)` (same signatures), merges the send failure handling of `campaignRun` into `startExecution`, and renames or merges test files.

Verify: `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run` in `bin-campaign-manager`, `bin-openapi-manager` and `bin-api-manager`; `scripts/check-*.sh`.
