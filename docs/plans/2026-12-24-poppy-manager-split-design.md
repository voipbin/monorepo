# VOIP-1831: split Poppy out of bin-webchat-manager into bin-poppy-manager

## 1. Goal and scope

Poppy (settings, public documents, domain check, signing keys, sign-in grants, codes and refresh tokens) moves
from `bin-webchat-manager` to a new service `bin-poppy-manager`. Widgets, sessions and messages stay. The two parts
share no code and no data. Conversations (`bin-conversation-manager`), the public HTTP routes, sign-in pages and
session checks (`bin-api-manager`) and the flow actions (`bin-flow-manager`) stay where they are.

External behavior does not change: public addresses, issuers, API responses, issued tokens and sign-ins, and the
management screens. No new feature.

Three pull requests, each deployed before the next one is merged. A merge to main deploys the changed services, and
the deploy jobs of different services run in no fixed order, so a single change that adds the service, moves the
callers and removes the old code would break Poppy calls while the jobs run.

| PR | Content | Data |
|----|---------|------|
| 1 | New service and new RPC methods. Nothing calls them yet. webchat-manager is unchanged. | The new service reads and writes the old `webchat_popp*` tables and the old Redis keys |
| 2 | api-manager and conversation-manager call the new methods | Same tables and keys |
| 3 | Poppy code leaves webchat-manager; the new service creates `poppy_*` tables and imports the rows once | New tables, new Redis prefix |

From PR 1 until PR 3 the same Poppy code exists in two services. Poppy features and Poppy schema changes are frozen
in that time, or made in both services in one change.

## 2. PR 1: the new service

### 2.1 Content

`bin-poppy-manager` holds copies of `models/poppy`, `models/signin`, `pkg/poppyhandler`, `pkg/signinhandler`,
`pkg/keyhandler`, `pkg/domaincheckhandler`, the Poppy parts of the db, cache and listen handlers and of the config,
the two periodic jobs, and `poppy-control poppy-key reencrypt`. The behavior code is the same. What differs:

- service name `poppy-manager` (RPC consumer, error domain, logs). The error domain is not part of an external
  response (`bin-api-manager/lib/apierror/envelope.go`).
- queue `bin-manager.poppy-manager.request`.
- metrics namespace `poppy_manager`. No dashboard or alert uses the old Poppy metric names.
- no `migrations` directory and no migration run.

`bin-common-handler` gets `ServiceNamePoppyManager`, `QueueNamePoppyRequest` (also in `QueueNameRequestAll`) and one
`PoppyV1*` method for each `WebchatV1Poppy*` method, with the same method, URI and body. The old methods stay.
Every `go.mod` that replaces `bin-common-handler` gets the replace of `bin-poppy-manager` (39 modules).

### 2.2 Shared data

- Tables: the new service uses the `webchat_popp*` tables. It must not create them: webchat migrations 000004,
  000010 and 000011 are unconditional `ALTER`s, so a new install where the new service created a finished table
  first would leave webchat-manager failing on a duplicate column.
- Start without tables: nothing at startup reads a table. On a new install before webchat-manager has migrated, the
  requests and the periodic jobs fail and log, and work once the tables exist.
- Redis: the same keys (`webchat:poppy:<id>`) with the same JSON. A different prefix would let one service read a
  value up to 24 hours old after a write of the other.
- Encryption: the same `POPPY_ENCRYPTION_KEYS`. The stored private keys carry no associated data, so the other
  service decrypts them.

### 2.3 Periodic jobs run in both services from PR 1

Turning them on later would leave no domain check if the new service fails to start in PR 3; a verified state is
valid for three hours.

Two runs of the same job on the same tables do not corrupt data:

- Domain check: the result is written only when `tm_update` still has the value the run read. The second writer
  loses and drops its result. The effect of a second run is an extra fetch of the customer documents.
- Sign-in cleanup: it only deletes rows selected by age, by key. A second delete affects no row.

This holds only while both services compute the same result. A check compares the published documents with the
documents it generates, and writes `failed` when they differ, so a different public address or a different document
generator would take a working Poppy off line. Two tests guard it (section 5): the compose environments of the two
stacks give the same Poppy settings, and both services generate byte-identical documents.

### 2.4 Signing key check at startup

A wrong or missing `POPPY_ENCRYPTION_KEYS` does not stop a service: it starts and only signing fails later. The new
service therefore checks once after the start, read only, that every stored signing key decrypts, and logs
`checked` and `failed` counts (or that encryption is not configured, or that the table can not be read). It never logs
key material and never stops the service. It passes only when the line reports `failed` 0 and `checked` equal to the
number of stored keys; a missing or unreadable table and missing encryption keys do not pass. PR 2 is merged only
after it passed. From PR 3 the check runs after the import, not before it.

### 2.5 Deployment

Komodo stack with 2 replicas. Environment: `DATABASE_DSN`, `RABBITMQ_ADDRESS`, `REDIS_ADDRESS`, `REDIS_DATABASE=1`,
`POPPY_PUBLIC_BASE_URL` (the value of webchat-manager), `POPPY_ENCRYPTION_KEYS` referencing the existing variable of
webchat-manager, and the metrics settings. No new secret variable. `API_PUBLIC_BASE_URL` stays unset in both
stacks, so both use the same default. The deploy script creates a stack that does not exist yet. The service is in
the automatic deploy list, so the merge deploys it and starts its periodic jobs.

### 2.6 Rollback

Revert. No data step. A revert removes the code but not the running stack: stop the `bin-poppy-manager` stack by
hand, otherwise its jobs keep running.

## 3. PR 2: move the callers

api-manager and conversation-manager call `PoppyV1*` and use the models of `bin-poppy-manager`. The sign-in
integration test keeps only the new storage service. The OpenAPI path descriptions and service documents that name
webchat-manager as the owner of Poppy are updated. The old methods and the webchat listen handler stay until PR 3.

Both services use the same tables and Redis keys, so instances of api-manager on either version see the same data.
Preconditions for the merge: the deployed `bin-poppy-manager` consumes its queue and passed the signing key check of
section 2.4. Rollback is a revert, without data
loss.

## 4. PR 3: remove the old code and move the tables

### 4.1 webchat-manager

The Poppy code, its RPC methods in `bin-common-handler`, `webchat-control poppy-key`, the two jobs and the two
environment variables are removed. The migration files stay: merged files can not be changed or removed. The old
tables stay.

### 4.2 New tables

`bin-poppy-manager/migrations` with version table `poppy_schema_migrations`. The baseline creates, with
`CREATE TABLE IF NOT EXISTS`, the final shape of the six old tables as `poppy_poppies`, `poppy_keys`,
`poppy_grants`, `poppy_authorization_codes`, `poppy_device_codes` and `poppy_refresh_tokens` (same columns, types and
keys, index names with the new table name), and `poppy_data_imports (name varchar(32) primary key, tm_complete
datetime(6))`. The Redis prefix changes to `poppy:poppy:<id>`.

### 4.3 One-time import

PR 3 also marks the six old tables as moved in `docs/workflows/service-owned-migrations.md` and lists the new ones
under `bin-poppy-manager`.

The import is Go code, not a migration file: a SQL file can not skip a source that does not exist yet, and a failed
migration leaves a dirty state that stops the service.

It runs at startup and is retried every few seconds until it succeeds, without a restart:

1. If `poppy_data_imports` has the row `webchat`, the import is done.
2. Read `webchat_schema_migrations`. The source is ready only when the version is 11 or higher and `dirty` is 0.
   A missing table, an older version or a dirty state means: try again later, record nothing.
3. In one transaction: insert the row `webchat` (with the time) into `poppy_data_imports`, check that the six new
   tables are empty, then for each of the six pairs `INSERT INTO <new> (<columns>) SELECT <columns> FROM <old>` with
   explicit column lists. Commit. The number of rows per table is logged.

Once only and two instances: the first statement of the transaction is the insert of the marker's primary key. A
second instance blocks on it until the first commits and then gets a duplicate key error, or proceeds when the first
rolled back. The marker and the rows commit together, so there is no half import. A deadlock or any other error
rolls back and the loop tries again. New tables that hold rows while the marker is missing (only possible by manual
changes) fail the check, and the service stays unavailable and logs the error.

Before the import is done the instance answers every Poppy request with a 503 error and does not run the periodic
jobs. Nothing is therefore written to the new tables before the import, on an upgrade and on a new install. Right after
the import the instance runs one domain check before it waits for the first tick, so a long wait for the import does
not leave verified results expired.

Database states:

| State of the database | Result |
|---|---|
| Old tables complete (upgrade) | Imported on the first attempt |
| New install, webchat-manager has not migrated yet | 503 until webchat-manager finished its migrations, then an empty import |
| Old version number below 11, or dirty | 503, logged; done after webchat-manager is repaired or upgraded |
| Marker present | Old tables are not read again, whether they exist or not |

### 4.4 Old instances during the rollout

While the containers are replaced, instances of the PR 2 version still serve requests from the old tables and can
write there after a new instance imported. Such a write is not in the new tables:

- a new Poppy, settings change or delete is lost;
- a signing key added, or deleted with `revoke_previous`, in that time is missing or still present;
- a new grant or code is lost, and a grant revocation is lost;
- an authorization code, device code or refresh token used there can be used once more, and the client holding the
  token issued there has to sign in again.

The window is the time between the import of the first new instance and the stop of the last old one, which is
normally seconds. Two ways to run PR 3:

- **In place (recommended while sign-in has no active grants).** No planned downtime. Before the merge, and again just
  before the deploy job starts, check that there is no live grant or refresh token and that no configuration change is
  being made.
- **Stop first.** Stop the `bin-poppy-manager` stack before the merge. No write can be lost. Poppy is unavailable from
  the stop until the deploy job ends, which includes the test and build jobs. Use it when there are live sign-ins.

Detection after an in place rollout (read only queries): rows of the old tables whose `tm_create`, `tm_update`,
`tm_used` or `tm_revoke` is later than `tm_complete` of the marker, and signing keys that exist in the new table and
not in the old one. Not every hit is a lost write: the old webchat-manager jobs can still write check results and
remove ended items in that time, and a device code approval has no time column (device codes expire in minutes).
Nothing is copied back automatically; each hit is judged, because copying a row can restore a deleted key.

### 4.5 Failure and rollback

Every rollback starts the same way: hold merges that change `bin-poppy-manager` or `bin-common-handler` (their deploy
would start the new code again, and it would import again), remove the containers of the `bin-poppy-manager` stack
(a stopped container with `restart: always` comes back when the Docker daemon restarts), and only then read the
marker (`poppy_data_imports`, row `webchat`). The import is retried every few seconds, so a marker read while the
service runs can be out of date. The marker, not the earlier symptom, selects the procedure.

**Marker absent (the import never succeeded).** Poppy answered 503, the old tables are untouched and the new ones are
empty. Delete the `webchat:poppy:*` cache keys and deploy the partial revert below. No data is lost. The data
procedure must not be run: it would replace the old tables with empty ones.

**Marker present.** Changes made since the import exist only in the new tables. A plain revert would bring back deleted
signing keys and revoked grants.

1. Back up the six old and the six new tables.
2. Run one transaction that first deletes the `webchat` marker and goes on only if that removed exactly one row;
   otherwise roll back. It then replaces the content of the six old tables with the content of the new tables (delete
   all old rows, insert from the new tables; not a merge, so deleted keys and revoked grants stay deleted and revoked,
   and the domain check times come back too) and deletes all rows of the six new tables. With the marker gone, a later
   new attempt imports again. A second run of this step stops at its first statement. In plain SQL the guard is: delete
   the marker first, keep `SET @n := ROW_COUNT()`, and give every later statement `WHERE @n = 1`. PR 3 adds the full
   script, with the column lists, to `bin-poppy-manager/docs/operations.md`.
3. Delete the Redis keys `webchat:poppy:*` (entries from before the switch live up to 24 hours) and `poppy:poppy:*`.
4. Deploy the partial revert.

**Partial revert.** `bin-poppy-manager` gets the old table names and Redis prefix back, without the import, the gate and
the migration run at startup. The `migrations` directory stays, because merged files can not be removed; without the
startup run a dirty migration state does not stop the reverted service, and it is repaired
(`poppy-control migrate force`) before a later new attempt. webchat-manager does not have to get its Poppy code back,
because the callers stay on `bin-poppy-manager`. Going back further than PR 2 needs the revert of PR 3 in
webchat-manager first. After the deploy, confirm that the marker is still absent. A marker that is present then was written by a new attempt
in between: the data procedure must not be run again, because the old tables are already the newer copy; delete the
marker and the rows of the new tables only.

A failed or dirty migration stops the service at startup (it does not answer 503). The marker is then absent.

**End of the rollback path.** Dropping the old tables is not part of any migration: services migrate at their own
startup in no fixed order, so an installation that skips versions could drop them before the import. It is an
optional manual step after verification. Preconditions: the import marker exists, the row counts logged by the import
match the old tables or every difference is explained, the signing key check of section 2.4 passes on the new tables,
and a backup of the old tables exists. After the drop,
webchat migrations do not create the tables again (their version is recorded), so going back means creating them from
the new tables and copying the rows.

## 5. Verification

### 5.1 PR 1

Tests that need both services are in `bin-api-manager/pkg/poppyintegration`, so no production code of one service
imports the other. They run with the api-manager tests and in the `poppy-sign-in-test` workflow, whose path filter
gets `bin-poppy-manager/.*` in addition to `bin-webchat-manager/.*` and `bin-common-handler/.*`.

- Every sign-in scenario runs against the old and the new storage service (the listen handler of each).
- Every RPC operation is sent as `PoppyV1*` to the new listen handler and as `WebchatV1Poppy*` to the old one, and the
  results are compared. In `bin-common-handler` a test checks that the two methods of each pair build the same request
  apart from the queue.
- A signing key created by the webchat key handler is used by the poppy key handler to sign, and the signature
  verifies with the public key the old service returns.
- Both services generate byte-identical documents for one configuration.
- The two compose stacks give the same Poppy related environment.
- The sqlite test schema of the Poppy tables is the same in both services.
- The domain check and the cleanup of both services run on one database and leave a consistent state.
- Build, tests, `golangci-lint` and the new-line error lint configuration (`.golangci-errorlint.yml`) for every changed
  module.

### 5.2 PR 2

The sign-in scenarios of the integration test run against the new storage service only, and the api-manager and
conversation-manager tests pass with the new methods. The tests that compare the two services (documents, compose
environment, test schema, jobs, keys) stay until PR 3 removes the old code.

### 5.3 PR 3

- The columns, types and keys of the new baseline equal the final schema of webchat migrations 1 to 11 (compared on a
  database, apart from table and index names).
- A row with every column set in each of the six old tables is imported and compared column by column.
- The four database states of section 4.3, including no periodic job and a 503 answer before the import.
- Two instances import at the same time on MariaDB and MySQL 8.0 scratch databases; the rows exist once.
- `scripts/verify-service-migrations.sh bin-poppy-manager`.
- The data rollback SQL of section 4.5 on a scratch database, run twice: the second run changes nothing.

## 6. Self-hosted installations (separate change, after PR 3 is deployed)

The install repository is updated once, to images of the final state. Until then it keeps the api-manager,
conversation-manager and webchat-manager images from before PR 2 pinned (the lock file generator moves every pin by
default).

- Add `poppy-manager` to the compose files with `DATABASE_DSN`, `RABBITMQ_ADDRESS`, `REDIS_ADDRESS`, `REDIS_DATABASE`,
  `POPPY_ENCRYPTION_KEYS` and `API_PUBLIC_BASE_URL`, and to the image lock, the scripts, the environment template,
  the documentation and the tests.
- Add `poppy_schema_migrations:poppy-manager` to the schema table list. timeline-manager is left out of that list
  because installations without its DSN have to keep working; an installation has to merge the poppy-manager service
  into its compose file anyway, because the image list check of `update all` fails without it.
- Upgrade notes: merging the new service is required before the upgrade; going back to an older version means
  stopping the service, reading the marker, applying steps 1 to 3 of section 4.5 only when it is present, and removing
  the service from the compose file; after the old tables are dropped an older version can not be used.
- Restoring a backup taken before the split into an installation after it: with the service stopped, drop the
  `poppy_*` tables, including `poppy_schema_migrations`, and delete the `poppy:poppy:*` and `webchat:poppy:*` cache
  keys, so that the import runs on the restored data.
- The old tables stay after the upgrade; the documentation says how to drop them after checking.

## 7. Monitoring

The alert and scrape lists of the infrastructure repository get `poppy-manager` after PR 1 is deployed (before that,
the alert for a missing service would fire). Removing the stack for a rollback fires that alert.

## 8. Risks

- PR 1 changes the module files of most services, which are redeployed once without a code change.
- The two copies of the Poppy code can drift until PR 3 (section 1 freeze).
- The window of section 4.4.
- The old tables keep a copy of the encrypted signing keys until they are dropped.
