# VOIP-1846: start the next campaign when a campaign finishes

## Problem

`next_campaign_id` is stored and validated, but nothing starts the next campaign. The API documents say it starts automatically.

Campaign state is written with `WHERE id` updates. Adding a start call alone is not enough: overlapping writers could leave the next campaign stopped, or give it two execution loops that dial the same contacts twice.

This change builds on VOIP-1845 (a flow campaigncall ends with its activeflow, and `running -> stopping` is a conditional update). It must be released after it: without it a flow campaign never reaches the normal end and stays `run`.

## Behavior

**Normal end.** A campaign ends normally when all of these hold, for `call` and `flow` campaigns:
`end_handle` is `stop`, no campaigncall is ongoing, a second target lookup succeeds and returns nothing, and its contact list is set, can be read and is not deleted. Exhausted attempts and an empty list count. Everything else (user stop, any error, deleted or missing contact list, `end_handle=continue`) stops or continues as before and starts nothing.

**Next campaign.** After a normal end is recorded, the next campaign is started once when it exists, belongs to the same customer, is not deleted, is `stop` with a stopped execution, passes the same resource validation as a manual start, and following `next_campaign_id` from the finished campaign does not come back to a visited campaign. Otherwise it is skipped with a log line. There is no retry.

**Saving.** Create, `resource_info` and `next_campaign_id` require the next campaign to exist, belong to the same customer and not be deleted (one indistinguishable 400). A chain that loops, including the campaign itself, is 400 `CAMPAIGN_CHAIN_LOOP`. The empty value clears the link.

## State rules

`execute` is the lock of the execution loop. Every transition below is a single conditional `UPDATE`; the number of changed rows decides the winner.

| Transition | Sets | Condition (besides the id) | Winner does | Loser does |
|---|---|---|---|---|
| normal end | status=stop, execute=stop | status=run, execute=run, end_handle=stop, outdial_id is the one that was checked | stop webhook and metric once, start next | leave the loop (next row), no next |
| leave the loop (the campaign is not to run, or the normal end changed no row) | execute=stop | status is not run | stop the campaign if stopping and no call is left | read again; if `run` with `execute=run`, schedule the next `Execute`, else end |
| start, manual | status=run, execute=run | execute is not run, not deleted, status in stop/stopping | send `Execute` | read again from the database and decide |
| start, automatic | status=run, execute=run | execute is not run, not deleted, status=stop | send `Execute` | skip |
| resume, manual | status=run | execute=run, status is not run, not deleted | run webhook, no message | read again and decide |
| stop now | status=stop | execute=stop, status in run/stopping | stop webhook and metric | a user or error stop that finds the campaign still `run` goes to stopping; a call event does nothing |
| stopping | status=stopping | status=run (VOIP-1845) | stopping webhook | nothing |
| delete | tm_delete | status=stop | delete | `CAMPAIGN_NOT_STOPPED` |

The paths that stop the loop because of an error are unchanged (`execute=stop`, then stop or stopping).

**Manual start decision.** Up to three times: read the row from the database; deleted is 404; `run` is returned as it is; `execute=run` tries the resume; anything else tries the start. A change of no row reads again. After the third time the request fails.

Why this meets the requirements:

- The normal end is one write, so the last call-ended event can not get between the two writes of the old stop path: while `execute=run` the event handlers do not stop the campaign.
- A user stop that lands before the normal end makes it change no row; the loop is then left, which finishes the campaign. One that lands after it changes no row (`status` is not `run`). Neither leaves the campaign `stopping`.
- Two predecessors, or an automatic and a manual start, compete for `execute`; one message is sent.
- A manual restart of a `stopping` campaign and the loop leaving compete on the row: either the resume comes first and the loop goes on, or the loop releases `execute` first and the request starts a new loop. Leaving only ever moves `stopping` to `stop`, so it can not cancel a later start.
- The contact list is checked after the second target lookup, so a list deleted during the lookup is seen.
- The contact list and `end_handle` are part of the normal end condition, so a change made while the check ran keeps the campaign running.
- A delete and a start compete on `status`/`tm_delete`; a deleted campaign can not be started.
- A late stop event can not stop a campaign that was just started, because it needs `execute=stop`.

**Failure after winning a start.** If the campaign can not be read back or the `Execute` message can not be sent, the winner sets `execute=stop` and stops the campaign through the normal stop path (`stop`, or `stopping` while calls remain), so it can be started again. The stop path stops the campaign only when `execute` is `stop`.

**Reads.** A start, a stop and leaving the loop decide from the database, not from the cache. A stale row must not drop a user stop, leave a resumed campaign without a loop, or keep a campaign `stopping`. Leaving the loop needs no read before its conditional stop (`from` = stopping), and reads the database when it changed no row. the campaign being started, the finished campaign (for `next_campaign_id`, read after the normal end is written) and every campaign of the chain.

**Chain walk.** Follow `next_campaign_id` from the saved or finished campaign, remembering visited ids. A visited id means a loop. The walk ends at an empty id, or at a campaign that is missing, deleted or of another customer (the chain can not continue there). It reads at most 1000 campaigns; a longer chain is refused at save and not continued at start. A failed read refuses the save, or starts nothing.

## Behavior changes

- A flow campaign stays `run` until its last flow ends, like a call campaign. While it runs, contacts added to the list are dialed too.
- A campaign the customer chose as next starts dialing without a request, with the normal call costs.
- A save that creates a loop is now 400.
- Starting a deleted campaign is 404.
- Deleting a campaign that was started between the read and the delete is refused.

No schema change, no new event, no flag.

## Known limits

- The process can die between the normal end and the start of the next campaign; the next campaign is then not started.
- The process can die right after a start, leaving `run` without a loop (same as a manual start). Recovery: see `docs/operations.md`.
- A row left as `run` + `execute=stop` (the second write of the error stop path failed) is recovered by stopping and starting it, not by a manual execute.
- A row left as `stop` + `execute=run` by an earlier failed start is only set to `run` by a manual start, as before; the automatic start skips it.
- Other single campaign reads, including the one that starts each `Execute`, still come from the cache, as before.

## Related change (VOIP-1848)

This change needs "stop now only with a stopped execution" and adds `CampaignUpdateStatusStop(id, from)` for it, with the same signature as the open VOIP-1848 change; the one merged second is rebased. VOIP-1848 also adds a reconcile pass that releases `execute` of a campaign left `stopping` for a long time, which fits the table above, and it lets an execution go on after a refused target. A campaign whose targets are all refused then ends normally and starts the next one.

## Documents

- `bin-campaign-manager`: `docs/domain.md`, `docs/architecture.md`, `docs/operations.md`, `CLAUDE.md`, `README.md`. Recovery in `operations.md`: check `execute` first; run a manual execute only for `run`/`run` and only after confirming the loop stopped; stop and start again for `run`/`stop`.
- OpenAPI description of `next_campaign_id` and the generated files.
- The MCP server's tool description says the field is not acted on; it is changed in its own repository, separately.
- `docsdev`: `campaign_struct_campaign.rst`, `campaign_overview.rst`, `restful_api_errors.rst`.

## Verification

Tests run the real handlers over a SQLite database, so the conditional writes execute:
call and flow normal end; each case that must not start; a chain loop at save and at start; two predecessors; concurrent manual starts; the last call event during the check; a user stop before and after the normal end; with a stale cache: a user stop, a resume while the loop leaves, and a stop while the loop leaves; a manual restart while the loop leaves; a failed send; delete against start.
