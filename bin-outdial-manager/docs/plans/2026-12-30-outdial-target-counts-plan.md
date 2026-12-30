# Outdial target counts: implementation plan

Design: [2026-12-30-outdial-target-counts-design.md](2026-12-30-outdial-target-counts-design.md)

## bin-outdial-manager

| File | Change |
|---|---|
| `models/outdial/target_counts.go` | `TargetCounts{Total, Idle, Progressing, Done int}` with json `total`, `idle`, `progressing`, `done` |
| `pkg/dbhandler/outdialtarget.go`, `main.go` | `OutdialTargetCountByOutdialIDs(ctx, ids) (map[uuid.UUID]*outdial.TargetCounts, error)`. Fills zeros for every id, then one squirrel query (`IN`, `tm_delete IS NULL`, `GROUP BY outdial_id, status`). `status` is read as `sql.NullString`; unknown and NULL are skipped. Returns the row iteration error |
| `pkg/outdialtargethandler/target_counts.go`, `main.go` | `CountByOutdialIDs(ctx, ids)`: non blocking take of one of 4 places (none: `cerrors.Unavailable`, reason `OUTDIAL_TARGET_COUNT_BUSY`); the query runs in a goroutine on its own 30s context and frees the place when it returns; the caller waits 2s (then `Unavailable`, reason `OUTDIAL_TARGET_COUNT_TIMEOUT`). Both are logged. A database error is returned as is. The two durations are handler fields set by the constructor so tests can shorten them |
| `pkg/listenhandler/models/request/outdials.go` | `V1DataOutdialsTargetCountsGet{OutdialIDs []uuid.UUID}` (`outdial_ids`) |
| `pkg/listenhandler/main.go`, `v1_outdials.go` | route `/v1/outdials/target_counts$` GET; unreadable body, 0 ids, more than 100 ids or a nil id: 400; the result map is marshaled as is |
| `docs/architecture.md`, `docs/domain.md` | route and the meaning of the counts. `domain.md` also says today that `done` includes used up attempts and names a `processing` status: `done` is only a successful end, a target with used up retries stays `idle`, the status is `progressing` |

## bin-common-handler

`pkg/requesthandler/outdial_outdials.go`: `OutdialV1OutdialTargetCounts(ctx, outdialIDs)
(map[uuid.UUID]*omoutdial.TargetCounts, error)`, 3s timeout, interface in `main.go`, mock
regenerated.

## bin-api-manager

- `pkg/servicehandler/outdials.go`: `outdialSetTargetCounts(ctx, []*omoutdial.WebhookMessage)`:
  no items, no request; `context.WithoutCancel(ctx)`; on error log and return; set the field
  only for ids in the answer (a nil entry leaves it absent). Called by `OutdialGet` after the
  permission check and by `OutdialGetsByCustomerID`.
- `gens/openapi_server` regenerated.
- docsdev: `outdial_struct_outdial.rst` (field and meaning), `outdial_overview.rst` (state
  table, lifecycle and retry diagrams where they say used up retries end in done),
  `outdial_struct_outdialtarget.rst` (status table), `campaign_overview.rst` (same claim),
  `outplan_overview.rst` (the diagrams that end used up destinations in done or FAILED), and the `Mark as failed`
  step of `campaign_overview.rst`, which names a status targets do not have.
  Clean HTML rebuild, committed with `git add -f`.

## bin-outdial-manager WebhookMessage

`models/outdial/webhook.go`: `TargetCounts *TargetCounts json:"target_counts,omitempty"`.
`ConvertWebhookMessage` does not set it.

## bin-openapi-manager

Schema `OutdialManagerOutdialTargetCounts` (four required integers with examples) and the
optional property `target_counts` of `OutdialManagerOutdial`, described as present only on
the get and list responses. Types regenerated.

## Tests (written with the code; each fails without it)

| Test | Proves |
|---|---|
| dbhandler, sqlite schema | mixed statuses, deleted target, NULL and unknown status, outdial without targets, several outdials in one call, an outdial not asked for is absent, counts change after create / status update / set progressing / delete while the outdial is cached, query and row errors |
| outdialtargethandler | success, database error, 5th concurrent call refused, timeout answer keeps the place until the query returns, place free again afterwards, a query that blocks until its context ends is ended by the (shortened) query limit and frees the place, the query context is not the request context |
| listenhandler | route and answer, each 400 case, busy answered 503, the outdial get and list routes unchanged |
| webhook model | the field is absent from the event and from `ConvertWebhookMessage` |
| requesthandler | request URI, method, body, parsed answer, error answer |
| api-manager | get and list carry the counts; a failing count returns the outdials without the field; a missing id has no field; an empty page sends no request; a caller of another customer gets permission denied and no count request is sent; the count context is not canceled; update and delete responses have no field |

## Verification

The five step verification in bin-common-handler, bin-outdial-manager, bin-openapi-manager,
bin-api-manager and every other module that depends on bin-common-handler;
`scripts/check-*.sh`; `python3 scripts/go-coverage.py`; the dbhandler statement and the whole
RPC path against MariaDB 12.3 and MySQL 8.0 containers with generated rows.
