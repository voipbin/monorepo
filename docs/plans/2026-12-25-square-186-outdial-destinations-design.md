# Skip removed and empty outdial destinations when dialing (SQUARE-186)

## Problem

Defects in the dialing path.

1. A deleted outdial target can still be dialed. `OutdialTargetDelete` writes `tm_delete` only and keeps `status = idle`. The available-target query does not look at `tm_delete`, while the list API hides deleted targets.
2. A destination slot with no number counts as a slot. A create request without `destination_1..4` stores `{}` (or JSON `null`) in those columns. The query and `getTargetDestination` treat every non-NULL value as a number. After the real number used up its tries, the blank slot is selected, the call is rejected, and the campaign execution stops.
3. The available-target lookup never returns a row. The requester sends the try limits and `limit` in the URL query; the listener reads them from the request body, so `limit` is 0. Behind it, the lookup scans timestamps into `sql.NullTime`, which fails when the DSN has no `parseTime=true` (the self-hosted install has none).
4. When every remaining target is on a call, the lookup returns nothing and a campaign with `end_handle = stop` ends before the retry of the last target.

Running both services together showed two more on the same path, which this change makes reachable.

5. `NewCampaigncallHandler` does not set its `util` dependency, so creating the first campaigncall ends the process with a nil pointer dereference.
6. For a call campaign, an outplan stored without a source ends the process the same way: the call request dereferences the source.

## Goals

1. Deleted targets are never returned as available.
2. A slot whose `target` is missing, JSON `null` or an empty string is absent, both for candidacy and for destination selection. Already stored rows behave the same without any data change.
3. New targets store SQL `NULL` in blank slots and return `null`.
4. Targets with numbers keep the same order, try counts, per-slot limits and retry interval.
5. The available lookup returns rows, with or without `parseTime` in the DSN.
6. A call campaign retries a failed last target before it ends, and still ends when nothing is left.

## Non-goals

- No change to the shared database conversion in `bin-common-handler`, no migration, no data correction.
- No change to the public API request or response schema.
- Flow campaign behavior beyond the constructor fix, deleting a whole outdial and call creation error handling are not changed here.

## Design

### "Present slot" rule

A slot is present when its `target` value is a string of length one or more. This is the SQL form of the Go test `destination != nil && destination.Target != ""`. No trimming: a value of spaces or the text `"null"` is a value, as it is in Go.

SQL, identical for MariaDB and MySQL:

```sql
case
  when json_type(json_extract(destination_N, '$.target')) = 'STRING'
   and length(json_unquote(json_extract(destination_N, '$.target'))) > 0
   and try_count_N < ? then 1
  else 0
end as des_N
```

A SQL `NULL` column, a JSON `null` document, a missing key and `"target": null` all fail the first condition. A comparison such as `= ''` is not used (collation padding would also match spaces), and `json_value` is not used (MySQL returns NULL for values longer than its default return size). Spelling `= 'STRING'` instead of excluding `'NULL'` also keeps the three-valued NULL handling out of the expression.

### Available query (bin-outdial-manager)

The filters move from `having` on the base table to a derived table:

```sql
select <model columns> from (
  select <model columns>, <des_0..des_4>
  from outdial_outdialtargets
  where outdial_id = ? and tm_delete is null
) as t
where status = 'idle' and des_0 + des_1 + des_2 + des_3 + des_4 > 0
order by tm_update asc
limit ?
```

- Placeholder order (five try limits, outdial id, limit) is unchanged.
- The outer select returns only the model columns, so rows are read with the same `ScanRow` helper as every other outdial target read. It reads timestamps as text and works with any DSN. The dedicated scanner and its `parseDestination` helper are removed.
- `tm_delete is null` is the same rule the list API uses, so the candidates are a subset of the targets the user can see.
- The outer `where` replaces a `having` without `group by`, which the SQLite used by the unit tests cannot run. With it the tests execute the real query.
- `outdial_id` now filters inside the derived table and can use its index.

Alternative considered: filtering in Go after the query. Rejected, the query returns `limit 1`, so a filtered-out first row would hide every row behind it.

### Target creation (bin-outdial-manager)

`dbhandler.OutdialTargetCreate` sets the field to SQL `NULL` when the destination pointer is nil or its `Target` is empty. This is the single write path for destinations, so it covers every caller and needs no change in `bin-api-manager`. A slot with a `type` but no `target` is also stored as `NULL`. The "at least one target" 400 check stays in `bin-api-manager`.

### Destination selection (bin-campaign-manager)

`getTargetDestination` skips a slot when it is nil or `Target` is empty. This is needed even with the new query: a target can be a candidate because of a later slot while an earlier blank slot still looks usable to the loop. A stored JSON `null` is read as a nil pointer, but `{}` and type-only slots are read as an address with an empty `Target`, which this check covers.

### Request parameters of the available lookup (bin-outdial-manager)

`v1OutdialsIDAvailableGet` reads `try_count_0..4` and `limit` from the URL query, which is what the only sender (`requesthandler.OutdialV1OutdialtargetGetsAvailable`) sends and how other listeners read paging parameters. A missing or non-numeric value is 0, as before. The body parsing is removed. Fixing the listener changes one service; the sender lives in the shared library.

### Waiting for calls in progress (bin-campaign-manager)

In `Execute`, when no target is available, `end_handle` is `stop` and the campaign type is `call`:

1. List one ongoing campaign call (`dialing` or `progressing`) of the campaign. On error, schedule the next execution in 5 seconds. An error is never read as "none".
2. If there is one, schedule the next execution in 5 seconds.
3. If there is none, look up the target once more. If a target is found, schedule the next execution in 500 ms. If the lookup fails or finds nothing, stop the execution as today.

An execution that reaches dialing for a campaign whose type is neither `call` nor `flow` stops.

If scheduling fails, stop the execution, so the campaign is not left in `run` with no execution chain. `continue` campaigns and flow campaigns are unchanged.

`campaigncallHandler.Done` marks the campaign call `done` and then updates the target. An execution between the two writes sees neither an ongoing call nor an idle target. The order becomes: read the campaign call, try the target update, mark the campaign call `done` whether or not the update worked, then return the update error. With the check order above, "no ongoing call" means every finished call has already tried its target update. If reading the campaign call fails, `Done` returns the error before writing anything, as a failed `done` write does today.

The check reads campaign calls, not the target status, because a campaign call is what represents a call in progress.

A user stop during a call sets `stopping`; the next execution sees a status other than `run` and stops without dialing. This is existing behavior and gets a test.

### Process safety on the dialing path (bin-campaign-manager)

- `NewCampaigncallHandler` sets `util`. A test builds the handler through the constructor.
- `executeCall` returns an error when the outplan has no source, before it creates a campaigncall or touches the target. The execution stops, as for a missing destination. An empty source address is still passed to call-manager, which decides as before. Flow campaigns do not use the source in a request.

### Campaigncalls without a completion signal

Once the call request or the activeflow execution has succeeded, a campaigncall is finished only by an event: `call_hangup` for a call, `activeflow_deleted` for a flow. There is no time limit, and this change adds none.

- A flow that ends normally does not delete its activeflow, so a flow campaigncall stays `progressing` until the activeflow is deleted, and also if the delete event is not delivered or handling it fails before the campaigncall is marked done. A call campaigncall stays `dialing` if the hang up event is not delivered, its reason is unknown, or handling it fails before the campaigncall is marked done.
- The outdial target of such a campaigncall stays `progressing` and is not selected again. The same happens to the target alone when `Done` cannot update it.
- A call campaign with `end_handle = stop` and no other candidate stays `run` and checks every 5 seconds. A flow campaign with `end_handle = stop` and no other candidate becomes `stopping`. A `continue` campaign keeps dialing other targets; when the campaign has a queue, a `dialing` campaigncall counts against its service level.
- A user stop leaves the campaign `stopping`. It cannot be deleted in that state. Deleting an activeflow that is not yet deleted finishes a flow campaigncall; once a call has ended, no request finishes its campaigncall.
- If reading a new campaigncall back fails, the row stays `dialing` with no call and the target stays `idle`.

### Public API documents

The developer documentation already states that an unconfigured `destination_N` is `null`, with examples. No change. `docs/domain.md` of both services records the new rules.

## Deployment

The two services deploy separately, and one merge deploys both with no ordering between them. No migration.

- **No campaign may be in `run` from the merge until both services are deployed.** If they are deployed one at a time, deploy campaign-manager before outdial-manager.
- **A campaign that is already in `run` starts dialing as soon as the new outdial-manager is deployed**, without any user action.
- A new outdial-manager with an old campaign-manager ends the campaign-manager process at the first dial.

## Verification

- Real MariaDB and MySQL containers with fake values run the service code before and after, with and without `parseTime`. They are the authority for SQL semantics.
- Unit tests execute the query on SQLite with test-only `json_extract`, `json_type` and `json_unquote` functions (the SQLite build has no JSON extension). The driver limits their form: arguments are `interface{}` so that NULL columns are accepted, and `json_type` and `json_unquote` return text.
- Cases: deleted target excluded; blank slot shapes; blank slots stored as SQL `NULL` and returned as `null`; selection order for one, two and five numbers and an empty middle slot.
- A test feeds the request built by `requesthandler` into the outdial listener.
- Campaign execution: one target with three tries is redialed after two failures and ends when used up; no redial after a user stop during a call; `Done` call order; the second lookup finds a target; errors of the ongoing list and of scheduling.
- Constructor test for the first campaigncall; no campaigncall and no call request for an outplan without a source.
- Both services run together against local containers with fake call-manager and flow-manager: retry, empty slots, stop during a call, a retry interval, a flow campaign, an outplan without a source.
