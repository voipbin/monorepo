# Operations: bin-conference-manager

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|--------------|------------|
| Conference stuck in `progressing` with no participants | Normal: a conference stays `progressing` without participants until its `timeout` or a delete | Delete it with `DELETE /v1.0/conferences/{id}` when it is not needed anymore |
| `recording_start` fails | call-manager returned error (confbridge not found, or recording already active) | Verify `confbridge_id` on the conference; check call-manager logs; verify only one recording per conference at a time |
| Conferencecall stays in `joining` | Call-manager confbridge join event was not received; call failed to join before event was published | Check call-manager logs for confbridge join errors; check subscribehandler connectivity to RabbitMQ |
| Conference creation succeeds but no audio | The call has not joined the confbridge. A failed confbridge creation makes the conference creation fail, so `confbridge_id` is always set | Check that the conferencecall is `joined`; check the call-manager and Asterisk logs of the confbridge |
| `transcribe_start` returns error | Transcription service (bin-transcribe-manager) unavailable, or the conference is not `progressing` | Check transcribe-manager health; check the conference `status` |
| High latency on conference list requests | Large number of conferences per customer (`customer_id` is indexed) | Check `receive_request_process_time` metric; inspect slow query logs |

## Schema Migration Failures

Migrations run at startup, before the service listens. A failure exits the process with a non-zero code.

| Symptom (log) | Meaning | Action |
|---|---|---|
| `Dirty database version N. Fix and force version.` | A previous run stopped inside migration N (failure, kill) | Stop the crash-looping container. Check whether migration N's statement was applied. `conference-control migrate force <N-1>` if not (for N=1 use `force -- -1`), `force <N>` if so, then start again. See the migration section of `CLAUDE.md` |
| `can't acquire lock` | Another instance is migrating for longer than 10 seconds | The restart policy retries; no action unless it persists |
| `Error 1205 ... Lock wait timeout` | Only for ALTER style migrations after the baseline: a long transaction holds the table; the migration left the database dirty | Find the long transaction, then force `N-1` and restart |
| `CREATE command denied ... conference_schema_migrations` | The database account cannot create tables | Grant CREATE to the service account |
| `db version N is ahead of this image (max M); skipping migrations` (warning) | An older image started after a newer one migrated | Expected during rollback; no action |

Run the `conference-control migrate` commands with the DSN in the `DATABASE_DSN` environment variable (for example `DATABASE_DSN=<dsn> conference-control migrate force 1`); the `--database_dsn` flag is not accepted after `migrate`. `conference-control migrate status` shows the applied version, the image version and the dirty flag (it creates the version table if missing).

### Order on a New Database

On a new database the service creates its tables at startup (the baseline is `CREATE TABLE IF NOT EXISTS`); no other schema tool runs first. The new database must be created with the default character set `utf8` (collation `utf8_general_ci`), because the baseline gives no table options. The service account also needs permission to create tables (for the version table).

## Debugging Guide

### Key Log Patterns

```bash
# Trace all operations for a specific conference UUID
docker compose -p bin-conference-manager logs --since 1h conference-manager | grep <conference-uuid>

# Find participant join/leave events from call-manager
docker compose -p bin-conference-manager logs --since 1h conference-manager | grep -E '"func":"(Joined|Terminated|processEventCMConfbridge(Joined|Leaved))"'

# Find recording errors
docker compose -p bin-conference-manager logs --since 1h conference-manager | grep "recording" | grep -i "error\|fail"

# Find conference stop/termination events
docker compose -p bin-conference-manager logs --since 1h conference-manager | grep -E '"func":"(Terminating|Destroy)"'
```

### Tracing a Conference

1. **Get conference state via API**:
   ```bash
   curl -H "Authorization: Bearer <token>" https://api.voipbin.net/v1.0/conferences/<uuid>
   ```

2. **Check participant list** — GET `/v1.0/conferencecalls` and select the items with this `conference_id` to see all participants and their statuses.

3. **Correlate with call-manager** — the `confbridge_id` on the conference (not in the API response, see `conference-control conference get --id <uuid>`) corresponds to a confbridge in call-manager. Check that confbridge's `channel_call_ids` for the actual Asterisk channels.

4. **Check events** using `conference_create_total` and `conference_close_total` metrics — a growing gap indicates conferences not being cleaned up.

### Metrics Checklist

```bash
# Conference creation rate (<container>: see docker compose -p bin-conference-manager ps)
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' <container>):2112/metrics" | grep conference_create_total

# Conference close rate (should roughly track create rate)
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' <container>):2112/metrics" | grep conference_close_total

# Participant join rate
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' <container>):2112/metrics" | grep conferencecall_total | grep joined
```

## Deployment

bin-conference-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern) instead of the older SSH +
`versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-conference-manager/komodo/docker-compose.yml` (git is
  the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-conference-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md)
  (in the monorepo root, not this service's own `docs/`).

## Configuration

| Flag | Env Var | Default | Description |
|------|---------|---------|-------------|
| `rabbitmq_address` | `RABBITMQ_ADDRESS` | `amqp://guest:guest@localhost:5672` | RabbitMQ server address (amqp URL) |
| `prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | `/metrics` | HTTP path for Prometheus metrics scrape |
| `prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | `:2112` | Listen address for metrics HTTP server |
| `database_dsn` | `DATABASE_DSN` | `testid:testpassword@tcp(127.0.0.1:3306)/test` | MySQL DSN (`user:pass@tcp(host:port)/db`) |
| `redis_address` | `REDIS_ADDRESS` | `127.0.0.1:6379` | Redis server address (`host:port`) |
| `redis_password` | `REDIS_PASSWORD` | _(empty)_ | Redis password (optional) |
| `redis_database` | `REDIS_DATABASE` | `1` | Redis logical database index |

## Prometheus Metrics

All metric names are prefixed with `conference_manager_` at runtime.

| Metric Name | Type | Description |
|-------------|------|-------------|
| `conferencecall_total` | Counter | Total conferencecall status changes, including the creation (labels: `reference_type`, `status`) |
| `conference_close_total` | Counter | Total conferences closed (stopped) |
| `conference_create_total` | Counter | Total conferences created |
| `conference_join_total` | Counter | Registered but not incremented by the code; use `conferencecall_total` with `status="joined"` |
| `receive_request_process_time` | Histogram | RPC request processing time (labels: `type`, `method`) |
| `receive_subscribe_event_process_time` | Histogram | Event subscription processing time (labels: `publisher`, `type`) |
