# VOIP-1831 PR 3: remove Poppy from webchat-manager and move its tables

Design: [split design](2026-12-24-poppy-manager-split-design.md), section 4.

## 1. Analysis (base: origin/main after PR 2)

- bin-webchat-manager still holds the whole Poppy code: `models/poppy`, `models/signin`, `pkg/poppyhandler`,
  `pkg/signinhandler`, `pkg/keyhandler`, `pkg/domaincheckhandler`, the Poppy parts of the db, cache and listen
  handlers and of the config (`POPPY_ENCRYPTION_KEYS`, `POPPY_PUBLIC_BASE_URL`, and `API_PUBLIC_BASE_URL`, which only
  Poppy uses), the two periodic jobs and `webchat-control poppy-key`.
- The only users of the old `WebchatV1Poppy*` methods are the methods themselves in bin-common-handler, their tests,
  and the comparison tests of `bin-api-manager/pkg/poppyintegration`. No service and no other active repository calls
  them.
- The only production reader and writer of the six `webchat_popp*` tables besides webchat-manager is
  bin-poppy-manager. Widgets, sessions and messages do not reference them.
- bin-poppy-manager has no `migrations` directory and no `migrate` command. Its database account is the one of
  webchat-manager (same compose variable), which already creates tables at startup. Adding the directory starts the
  `service-migration-collation` job, which builds `poppy-control` and runs `migrate` up, down to zero and up: the
  command, a down file for every up file, the structure test and the golang-migrate dependency are needed.
- The comparison tests of `poppyintegration` read files of the old service too (its sqlite test schema and its compose
  environment), so they go with those files.
- The sign-in test filter in `.circleci/config.yml` still lists `bin-webchat-manager/.*` and a step name in
  `config_work.yml` still names webchat-manager. Both are harmless (an extra test run, a label).
- Documents that become wrong: the README, CLAUDE.md, `docs/` and compose comment of bin-poppy-manager (old table
  names, "no migrations", shared with webchat-manager), the CLAUDE.md and `docs/` of bin-webchat-manager,
  `docs/workflows/service-owned-migrations.md`, and the
  queries of `bin-api-manager/docs/plans/2026-12-23-poppy-metrics-design.md`, which `bin-api-manager/docs/operations.md`
  links as current guidance (on the old tables they would return frozen values without an error).
- `poppy-control` opens the database itself, so the 503 gate of the daemon does not cover it. `poppy-key reencrypt`
  before the import would report success on an empty table.
- The database backup of bin-schedule-manager dumps the whole database, so it includes the new tables.
- A 503 answer of a service is not a transport error, so it does not count against the circuit breaker of a caller
  (`requesthandler/send_request.go`).
- A change below `bin-common-handler` starts only the workflow of bin-common-handler itself; the services redeployed by
  this pull request are the ones whose files change: bin-poppy-manager, bin-webchat-manager and bin-api-manager (tests
  only).
- The replicas of bin-poppy-manager are recreated together on a deploy, so Poppy calls can fail for the length of that
  restart, as on every deploy of the service. The one-time import does not add planned downtime.
- The self-hosted install repository names the webchat-manager Poppy settings and needs the new service: the separate
  change of design section 6.

## 2. Design

Section 4 of the split design applies as written. This section fixes what it leaves open.

### Migration

`bin-poppy-manager/migrations` (`000001_baseline`, version table `poppy_schema_migrations`) holds the six `poppy_*`
tables with the final columns, types and keys of the old ones (index names `idx_poppy_*`) and `poppy_data_imports`.
The daemon runs it right after the database connection; `poppy-control migrate` is added.

### Import and gate

- `dbhandler.DataImport` performs one attempt: marker present means done; then the source check
  (`webchat_schema_migrations`, version 11 or higher, not dirty); then one transaction: insert the marker, check that the
  new tables are empty, copy the six tables with explicit column lists, commit. A duplicate key of the marker insert,
  and only of it, means another instance finished. It reports whether this call copied the data and the row count per
  table. `dbhandler.DataImportDone` reads the marker.
- The daemon repeats the attempt every 5 seconds until it succeeds, while it already consumes its queue. Until then no
  periodic job runs.
- A gate in front of the routes keeps an atomic ready flag. While it is not set, every request reads the marker: an
  instance serves as soon as any instance committed the import, not only after its own next attempt. Otherwise the
  second instance would answer 503 for up to 5 seconds while the first one already serves, and checks the domains,
  whose document requests come back to this queue. While there is no marker, or it can not be read, the answer is
  503 (`UNAVAILABLE`, reason `POPPY_DATA_NOT_READY`).
- The instance that copied the data then runs one domain check (`DomainCheckRunAfterImport`): the active
  configurations that the periodic job would take (no result, or one older than an hour), and in addition every one
  whose status is not `verified`, whatever its age. The old instances and the time before the import can have left a
  fresh `failed` result, which the periodic job would not look at for an hour. A fresh `verified` result is left alone:
  the check runs right after a deploy, and a passing error would take a working configuration off line. Rows that are
  not `verified` come first, so the batch limit of the periodic job cuts off verified ones. A restart with the marker
  present starts the jobs as before.
- Each instance runs the signing key check after it saw the import.
- `poppy-control poppy-key reencrypt` refuses to run while the marker is missing.
- A baseline that stopped half way is dirty. It is repaired with `migrate force -- -1` and `migrate up` (every
  statement is `CREATE TABLE IF NOT EXISTS`), not with `force 1`, which would record missing tables as created. The down
  file is `SELECT 1`.

### Names

Tables `poppy_*`, Redis key `poppy:poppy:<id>`. The secret variable keeps its name
(`BIN_MANAGER__WEBCHAT_MANAGER_POPPY_ENCRYPTION_KEYS`); a comment in the compose file says that it is in use.

### Removal

webchat-manager loses every Poppy package, file, job, setting, compose variable and `poppy-key`; its migration files
stay. bin-common-handler loses the `WebchatV1Poppy*` methods. The comparison tests of `poppyintegration` are removed;
the sign-in scenarios stay. `.circleci` is not changed.

### Rollback and drop

`bin-poppy-manager/docs/operations.md` gets the procedures of design sections 4.5: the two branches by the marker,
the SQL script of the data rollback, the partial revert, and the preconditions of dropping the old tables.

## 3. Implementation plan

Order (tests are written with each step):

1. bin-poppy-manager
   - `migrations/`: `000001_baseline.up.sql` (seven `CREATE TABLE IF NOT EXISTS`), `.down.sql` (`SELECT 1;`),
     `embed.go`, `migrations_test.go` (`migrationcheck` and no stray files).
   - `pkg/dbhandler`: table constants `poppy_*`; `data_import.go` with `DataImport`, `DataImportDone` and the column
     lists; `PoppyListDomainCheckAfterImport`. sqlite test schema renamed to `poppy_*` plus the marker; the source
     tables and `webchat_schema_migrations` only in the import test.
   - `pkg/cachehandler`: key prefix.
   - `pkg/poppyhandler`: `DomainCheckRunAfterImport`, sharing the loop of `DomainCheckRun`.
   - `pkg/listenhandler`: the gate (`ready func(context.Context) bool` given to `NewListenHandler`).
   - `pkg/datagate` (new, small): the atomic flag, `Ready(ctx)`, and `Run(ctx, interval)` that repeats the import and
     reports whether this instance copied.
   - The job start is one function in `cmd/poppy-manager` (`startJobs`): wait for the import, check the signing keys,
     the check after the import only when this instance copied, then the two tickers (after the check, so passes do not
     overlap). Its test with mocks replaces the string match of `Test_run_startsTheJobs`: no job call before the import,
     no check after the import when nothing was copied.
   - Signature changes reach `run_test.go`, `pkg/listenhandler/main_test.go` (builds the handler struct itself),
     `poppy_key.go` and its test (the opener also returns the marker read), and the harness of `poppyintegration`,
     whose two-backend abstraction shrinks to one. Mocks of `dbhandler` and `poppyhandler` are regenerated.
   - The import tests use their own in-memory database (`file:<uuid>?mode=memory&cache=shared`): the package database
     is shared and holds rows of other tests.
   - `cmd/poppy-manager`: migration run, gate, job start after the import. `cmd/poppy-control`: `migrate`, the
     `reencrypt` refusal.
2. bin-webchat-manager: removal as in section 2; `go mod tidy`.
3. bin-common-handler: remove the `WebchatV1Poppy*` methods, their tests and the pair test; regenerate the mock.
4. bin-api-manager: remove the comparison tests of `poppyintegration`, keep the scenarios on the new storage.
5. Documents (section 1 list, ownership document, operations with the detection queries of design 4.4 and the
   rollback of 4.5 with its SQL).
6. Schema equality: on MariaDB and MySQL 8.0, the `information_schema` columns, defaults, indexes and table options
   of the six `poppy_*` tables equal those of the `webchat_popp*` tables after webchat migrations 1 to 11, with only the
   table and index names normalized. The column lists of the import are compared with the same database (not only with
   the hand-written sqlite schema).
7. Verification: full workflow of every changed module, `.golangci-errorlint.yml`, `scripts/check-*.sh`,
   `verify-service-migrations.sh bin-poppy-manager`, the collation script, and a run of the built binaries on MariaDB
   12.3 and MySQL 8.0 with Redis and RabbitMQ containers: every database state of the design, two instances, an
   interrupted copy, a revoked key after a restart, dropped old tables, keys and tokens issued before the import, the
   rollback SQL twice.

Tests of the behavior fixed in section 2: a second gate serves as soon as the marker exists; 503 when the marker read
fails; the selection and order of the check after the import; `reencrypt` without the marker; every column of every
table arrives (compared with the column list of the schema, so a forgotten column fails); a duplicate key in a data
table is an error, not "done"; a source below version 11, dirty or missing records nothing.
