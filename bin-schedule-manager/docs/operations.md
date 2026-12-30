# bin-schedule-manager Operations

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|-----------|
| Schedule not firing | Disabled (`enabled=0`), soft-deleted, `tm_next_run` stuck NULL, or cron expression never matches | `schedule-control schedule get <name>` — check `enabled`, `tm_delete`, `tm_next_run`, `cron`; `schedule_lag_seconds` gauge shows overdue schedules; re-enable or fix cron via API/CLI |
| Suspected double-fire | Almost always a false alarm: both replicas scanned the slot and one skipped | Check `dispatch_total{result="skipped_cas"}` / `skipped_lock` — skips there mean the claim machinery worked. A real double-fire would need two execution rows with the same `(schedule_id, trigger_type, tm_scheduled)`, which the unique key rejects; query `schedule_executions` for the slot to confirm |
| Backup job failing | `SCHEDULE_BACKUP_DIR` unset (it has NO default — deliberate), or the directory is not a mounted shared volume / not writable | Set `SCHEDULE_BACKUP_DIR` and bind-mount one host directory shared by all replicas (any replica may run the job). Check the execution row's `error` and `backup_last_bytes` (0 or stale = investigate) |
| `execution_rows` gauge growing without bound | `execution-retention` schedule disabled/deleted, or `/v1/executions/prune` failing | `schedule-control schedule get execution-retention` — confirm it exists, is enabled, and its last executions succeeded (`execution list --schedule-id <id>`); re-enable or fire manually via `/v1/schedules/<id>/execute` |
| High `skipped_lock` rate / lock contention | Normal with 2 replicas scanning the same due set; abnormal spikes suggest Redis latency or a very short tick interval | Expected in steady state (one replica wins, one skips). If both replicas report failures acquiring locks (errors, not skips), check Redis health and `REDIS_ADDRESS` |
| No schedules firing at all (no skips, no claims) | Redis unavailable — a non-busy lock error fails the claim closed, by design: at-most-once must not degrade to lockless firing | **Redis is a hard availability dependency of dispatch.** Restore Redis; firing resumes on the next tick with no catch-up backfill (single-fire catch-up per design §5.4) |
| Runs ending `abandoned` | Replica killed mid-run (kill -9 / OOM / node loss), or job genuinely exceeded its deadline | Expected recovery path: the reaper records the loss and the next cron slot fires normally. Repeated abandonment of the same schedule ⇒ raise `timeout_ms` or investigate the target service |

## Schema Migration Failures

Migrations run at startup, before the service listens. A failure exits the process with a non-zero code.

| Symptom | Likely Cause | Resolution |
|---------|-------------|-----------|
| `Dirty database version N. Fix and force version.` | A previous run stopped inside migration N (failure, kill) | Stop the crash-looping container. Check whether migration N's statement was applied. `schedule-control migrate force <N-1>` if not (for N=1 use `force -- -1`), `force <N>` if so, then start again. See the migration section of `CLAUDE.md` |
| `can't acquire lock` | Another instance is migrating for longer than 10 seconds | Restart policy retries; no action unless it persists |
| `CREATE command denied ... schedule_schema_migrations` | The database account cannot create tables | Grant CREATE to the service account |
| `db version N is ahead of this image (max M); skipping migrations` (warning) | An older image started after a newer one migrated | Expected during rollback; no action |

`schedule-control migrate status` shows the applied version, the image version and the dirty flag (it creates the version table if missing).

## Order on a New Database

On a new database the service creates its tables at startup (the baseline is `CREATE TABLE IF NOT EXISTS`); no other schema tool runs first. The seed file `000002` inserts the nine platform schedules only when `schedule_schedules` has no row. The seed file `000003` adds the enabled `campaigncall-reconcile` schedule (every 5 minutes, `POST /v1/campaigncalls/reconcile` of campaign-manager) only when no platform schedule has that name. The service account also needs permission to create tables (for the version table).

## Debugging Guide

```bash
# Service logs (dispatch decisions log the schedule name and execution UUID at
# dispatch start/end — that UUID is the correlation handle to downstream logs)
docker compose -p bin-schedule-manager logs --tail=200 schedule-manager

# Grep patterns
docker compose -p bin-schedule-manager logs schedule-manager | grep -i "claimAndDispatch"
docker compose -p bin-schedule-manager logs schedule-manager | grep -i "reapAbandoned"

# Admin CLI (direct DB/cache — works even when RabbitMQ is down)
./bin/schedule-control schedule list
./bin/schedule-control schedule get number-renew
./bin/schedule-control schedule disable number-renew   # emergency stop for one schedule
./bin/schedule-control execution list --schedule-id <uuid>

# Emergency stop for ALL firing: stop both replicas (resume with `start`; a redeploy or a Docker restart also starts them)
docker compose -p bin-schedule-manager stop schedule-manager

# Build / test / lint
cd bin-schedule-manager && go build -o ./bin/ ./cmd/...
go test ./...
golangci-lint run -v --timeout 5m
go generate ./...
```

Tracing a run: find the execution row (`execution list` or `GET /v1/executions?page_size=10` with the body `{"schedule_id": "<id>"}`) → `status`, `status_code`, `error`, `attempt_count`, `duration_ms` tell the story; the execution UUID appears in the scheduler's dispatch start/end log lines (RequestID is not propagated on this path — the UUID log correlation is the design).

## Configuration

| Flag | Env Var | Default | Description |
|------|---------|---------|-------------|
| `rabbitmq_address` | `RABBITMQ_ADDRESS` | (required) | RabbitMQ server address |
| `prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | `/metrics` | Prometheus metrics endpoint path |
| `prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | `:2112` | Prometheus metrics listen address |
| `database_dsn` | `DATABASE_DSN` | (required) | MySQL connection DSN (also the mariadb-dump target) |
| `redis_address` | `REDIS_ADDRESS` | (required) | Redis server address |
| `redis_password` | `REDIS_PASSWORD` | empty | Redis password |
| `redis_database` | `REDIS_DATABASE` | `1` | Redis logical database index |
| `schedule_tick_interval_sec` | `SCHEDULE_TICK_INTERVAL_SEC` | `10` | Dispatch loop scan cadence in seconds |
| `schedule_dispatch_concurrency` | `SCHEDULE_DISPATCH_CONCURRENCY` | `10` | Max in-flight dispatches per replica |
| `schedule_execution_retention_days` | `SCHEDULE_EXECUTION_RETENTION_DAYS` | `90` | Age in days after which `/v1/executions/prune` deletes execution rows |
| `schedule_backup_dir` | `SCHEDULE_BACKUP_DIR` | (none — must be set explicitly) | Backup dump directory. No default by design: a default would let a surface that forgot to mount the shared volume "succeed" into ephemeral disk. Unset ⇒ backup fails loudly with an actionable error. Must be one directory shared by all replicas |
| `schedule_backup_retention_count` | `SCHEDULE_BACKUP_RETENTION_COUNT` | `7` | Number of newest backup files to keep |

## Prometheus Metrics

Namespace: `schedule_manager` (design §5.7).

| Metric Name | Type | Labels | Description |
|-------------|------|--------|-------------|
| `schedule_manager_dispatch_total` | Counter | `schedule_name`, `result` | Dispatch outcomes: `success`, `failed`, `abandoned` (counted from the bulk reap with an empty `schedule_name` label), `skipped_lock`, `skipped_cas`, `skipped_overlap` (incremented once per skipped slot, not per tick) |
| `schedule_manager_dispatch_duration_ms` | Histogram | `schedule_name` | Dispatch wall time in milliseconds |
| `schedule_manager_schedule_last_success_timestamp` | Gauge | `schedule_name` | Unix timestamp of the last successful dispatch (the doctor/alerting hook) |
| `schedule_manager_schedule_lag_seconds` | Gauge | `schedule_name` | Seconds overdue (now − `tm_next_run`) at scan time |
| `schedule_manager_execution_rows` | Gauge | — | Total `schedule_executions` row count, refreshed once per tick (never per scrape); alarms if `execution-retention` stops working |
| `schedule_manager_backup_last_bytes` | Gauge | — | Size in bytes of the most recent successful backup dump; a doctor check flags 0/missing |
| `schedule_manager_receive_request_process_time` | Histogram | `type`, `method` | Standard listenhandler RPC processing time |
| `schedule_manager_receive_subscribe_event_process_time` | Histogram | `publisher`, `type` | Subscribe event processing time |

**Per-replica gauge semantics — aggregate with `max by (schedule_name)`.** Each replica reports its own gauge values; the replica that did not perform a dispatch reports stale or absent values. Alert rules on `schedule_last_success_timestamp` and `schedule_lag_seconds` MUST aggregate with `max by (schedule_name)` across replicas — never `min` or a single series — or a healthy schedule will look stale from the losing replica's series. (Recorded here so the first VOIP-1280 alert rule is not written wrong.)

Label-cardinality note: `schedule_name` labels are acceptable while all schedules are platform-owned (ten default schedules). Phase 3 customer schedules will NOT be per-schedule labeled.

## Backup Runbook — dump-and-restore smoke test

Verifies that a dump produced by the backup job actually restores. Run against a scratch MariaDB 12.3 (never production) — matches the platform DB engine since VOIP-1386, and the client since VOIP-1397. Automated as part of VOIP-1281's sandbox onboarding; manual procedure:

```bash
# 0. Fire the backup now (or take the newest existing dump)
#    via RPC: POST /v1/backups on bin-manager.schedule-manager.request,
#    or manual-execute the database-backup schedule:
#    POST /v1/schedules/<database-backup-id>/execute
DUMP=$(ls -t <backup-dir>/voipbin-*.sql.gz | head -1)   # host side of the /backups mount
echo "testing: $DUMP"

# 1. Scratch MariaDB 12.3
docker run -d --name backup-smoke -e MARIADB_ROOT_PASSWORD=smoke -e MARIADB_DATABASE=voipbin \
  -p 33061:3306 mariadb:12.3
# Wait over TCP: the temporary server of the first start answers a ping before the password and the database exist.
until docker exec backup-smoke mariadb -h127.0.0.1 -uroot -psmoke -e 'SELECT 1' >/dev/null 2>&1; do sleep 2; done

# 2. Restore
gunzip -c "$DUMP" | docker exec -i backup-smoke mariadb -uroot -psmoke voipbin

# 3. Diff table counts against the source (spot-check the schedule tables
#    plus a few high-traffic tables)
docker exec backup-smoke mariadb -uroot -psmoke -e \
  "SELECT table_schema, COUNT(*) AS tables FROM information_schema.tables
   WHERE table_schema NOT IN ('mysql','sys','information_schema','performance_schema')
   GROUP BY table_schema;"
docker exec backup-smoke mariadb -uroot -psmoke -e \
  "SELECT COUNT(*) FROM voipbin.schedule_schedules; SELECT COUNT(*) FROM voipbin.schedule_executions;"
# Compare with the same queries on the source DB — counts must match the dump time.

# 4. Cleanup
docker rm -f backup-smoke
```

Pass criteria: restore completes without error; table sets and row counts match the source at dump time; the execution row for the backup run recorded `{"path", "bytes"}` in `result` and `backup_last_bytes` equals the file size.

Credential hygiene reminder: the backup passes the DB password via a 0600 `--defaults-extra-file` temp file (never argv, never `MYSQL_PWD`); error logs are redacted. Do not "simplify" this when touching `pkg/backuphandler`.

## Deployment (Komodo)

Komodo-managed (VOIP-1350), same mechanism as the other `bin-*-manager` services
(see bin-call-manager for the original pattern). Deployed via
`.circleci/scripts/render-image-tag.sh` + `.circleci/scripts/komodo-api-deploy.sh`
from `komodo/docker-compose.yml`.

Three deviations from the Tier 1/2 template, all intentional:
- **Non-distroless runtime** (`debian:bookworm-slim` + `default-mysql-client`
  (→ mariadb-client, VOIP-1397), see the CRITICAL note in
  [../CLAUDE.md](../CLAUDE.md)) — but `debian:bookworm-slim` ships with
  neither `wget` nor `curl` by default, so the fleet-standard `wget`
  healthcheck silently fails on this image (confirmed live: the pre-Komodo
  `install/` container had been reporting Docker-unhealthy for 5 days with
  `exec: "wget": executable file not found`). The Dockerfile keeps `curl`
  in the runtime stage instead of purging it, and the Komodo compose
  healthcheck uses `curl -fsS` against `/metrics` instead of `wget`.
- **Bind-mounted backup volume**: `SCHEDULE_BACKUP_DIR=/backups` is mounted from
  the host path `/opt/voipbin/install/backups/scheduled-db` on <prod-host>
  (confirmed via `docker inspect` against the pre-cutover container), so
  existing backup history is preserved across the cutover rather than starting
  a new directory under Komodo's stack working dir.
- **`deploy: replicas: 2`, no `container_name`** (NOJIRA-Schedule-manager-scale-poc):
  this service is the fleet's pilot for the bin-*-manager 1→2 replica
  rollout. Compose rejects a fixed `container_name` together with
  `deploy.replicas > 1` ("container name must be unique"), so
  `container_name: voipbin-schedule-manager` was removed; Komodo names
  the containers from the compose project/service —
  **confirmed live 2026-08-27** (`bin-schedule-manager-schedule-manager-1`/`-2`,
  both replicas healthy, Prometheus DNS SD picked up both with no
  scrape-config change).
  - **Backup path is the one genuinely new surface** (dispatch-loop replica
    safety already ran on GKE; the bind-mounted backup path did not). It
    remains safe: the mount is a host bind mount on a single bare-metal
    node, which is exactly the shared directory this doc already
    requires ("any replica may run the job"), and double-execution is
    prevented at two layers — `bin-manager.schedule-manager.request` is a
    shared competing-consumer queue (only one replica receives the RPC),
    and the design §5.3 claim (Redis lock + DB CAS + unique execution row)
    prevents double-dispatch. `pkg/backuphandler` itself has no file-level
    lock (writes straight to `outPath`, prunes by directory listing) — this
    is fine only as long as the claim machinery above keeps two replicas
    from running the backup job concurrently; do not weaken that guarantee
    without revisiting this note.
  - **Fleet-wide replica caveats live in the shared docs, not here**: the
    CI deploy gate's 1-of-2 blind spot and the mandatory post-deploy
    manual verification (`docker ps` + PromQL), the alerting blind spot
    for a 1-of-2 degraded state, and the runbook naming drift versus the
    `voipbin-<service>` convention all apply to every scaled service and
    are documented once in
    [docs/workflows/manager-replica-scaling.md](../../docs/workflows/manager-replica-scaling.md)
    (recipe + verification) and
    [docs/plans/2026-08-28-bin-manager-two-replica-rollout-design.md](../../docs/plans/2026-08-28-bin-manager-two-replica-rollout-design.md)
    (gating + tracker). Follow the workflows doc's section 4 after every
    deploy of this service.
