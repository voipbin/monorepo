# Operations: bin-agent-manager

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|--------------|------------|
| Agent status stuck in `busy` after call ends | Expected: agent-manager sets `busy` when a groupcall to the agent is answered (`groupcall_progressing`), and nothing sets the status back when the call ends | The agent (or the client application) sets the status again; update it via PUT `/v1.0/agents/{id}/status` |
| Agent stuck reserved (never re-selected for routing) | reserve fields not released after a losing/failed match | queue-manager releases the reservation and retries a failed release in its reconcile; check the queue-manager logs for `Could not release the agent reservation`. A reservation can also be cleared via the reserve_release RPC with its reference ID |
| Login returns 401 despite correct credentials | Password hash mismatch after migration; agent account disabled | Verify agent exists and is active; check for bcrypt version compatibility; reset password via admin flow |
| Password reset email not sent | email service (bin-email-manager) unavailable. A wrong link in the email means a wrong `password_reset_base_url` | Check email-manager health; inspect logs for `Could not send password reset email`; verify `PASSWORD_RESET_BASE_URL` |
| Queue not routing to agent | Agent tags do not match queue tag filter; agent status not `available` | Verify agent `tag_ids` match the queue's required tags; check agent status is `available`; check `receive_request_process_time` for the agent list and reserve requests (it has no caller label) |
| `get_by_customer_id_address` returning not-found | Agent address was updated or deleted; the address type or target differs from the stored one | Verify that the type and target match what is stored (the target of an `extension` address is the extension ID); for a SIP address check for trailing parameters or port differences |
| High latency on agent list | Large number of agents per customer; the table is indexed on `customer_id` and `username` only | Check `db_operation_duration` metric; inspect slow queries |

## Schema Migration Failures

Migrations run at startup, before the service connects the cache and the message broker. A failure exits the process with a non-zero code and the container is restarted.

| Symptom | Likely Cause | Resolution |
|---------|-------------|------------|
| `Dirty database version N. Fix and force version.` | A previous run stopped inside migration N (failure, kill) | Stop the crash-looping container. Check whether migration N's statement was applied. Run `agent-control migrate force <N-1>` if not (for N=1 use `force -- -1`), `force <N>` if so, then start again. The image has no shell, so run the command in a one-off container of the same image: `docker run --rm --entrypoint ./agent-control -e DATABASE_DSN=<dsn> <image> migrate force <N>` (the container must reach the database; quote a DSN that holds special characters) |
| `can't acquire lock` | Another instance is migrating for longer than 10 seconds | The restart policy retries; no action unless it persists |
| `Error 1205 ... Lock wait timeout` | A long transaction holds a metadata lock on a table (even `CREATE TABLE IF NOT EXISTS` takes it briefly) | Find the long transaction, then restart. If the database is marked dirty, follow the dirty row |
| `CREATE command denied ... agent_schema_migrations` | The database account cannot create tables | Grant CREATE to the service account |
| `db version N is ahead of this image (max M); skipping migrations` (warning) | An older image started after a newer one migrated | Expected during a rollback; no action |

`agent-control migrate status` shows the applied version, the image version and the dirty flag (it creates the version table when it is missing).

On a new database the service creates its tables at startup (the baseline is `CREATE TABLE IF NOT EXISTS`); no other schema tool runs first. The service account also needs permission to create tables (for the version table). The database must be created with `CHARACTER SET utf8 COLLATE utf8_general_ci`, like the install scripts do.

## Debugging Guide

### Key Log Patterns

```bash
# Trace all operations for a specific agent UUID
docker compose -p bin-agent-manager logs --since 1h agent-manager | grep <agent-uuid>

# Find the busy updates and the event errors from call-manager
docker compose -p bin-agent-manager logs --since 1h agent-manager | grep -E "EventGroupcallProgressing|processEvent"

# Find login failures
docker compose -p bin-agent-manager logs --since 1h agent-manager | grep "Could not logged in"

# Find password reset operations
docker compose -p bin-agent-manager logs --since 1h agent-manager | grep "password" | grep -i "reset\|forgot"
```

### Tracing an Agent Status Issue

1. **Get agent state via API**:
   ```bash
   curl -H "Authorization: Bearer <token>" https://api.voipbin.net/v1.0/agents/<uuid>
   ```

2. **Check the agent's current status** — `busy` after the call ended is expected. It stays until the agent or the client application sets a new status.

3. **Check RabbitMQ event delivery** — `groupcall_progressing` events arrive on the queue `bin-manager.agent-manager.subscribe`; without them the status is not set to `busy`. Check `receive_subscribe_event_process_time` metric.

4. **Check the `login_total` metric** — a spike in failed logins may indicate a credential migration issue or brute-force attempts.

5. **Verify Redis cache consistency** — cache holds agent state for fast lookups; if cache is stale, reads from the API may return incorrect status.

### Metrics Checklist

```bash
# Login rate (success/failure)
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' bin-agent-manager-agent-manager-1):2112/metrics" | grep login_total

# RPC call errors (agent-manager calling other services)
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' bin-agent-manager-agent-manager-1):2112/metrics" | grep rpc_call_total

# Database operation duration (identify slow queries)
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' bin-agent-manager-agent-manager-1):2112/metrics" | grep db_operation_duration
```

## Deployment

bin-agent-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern) instead of the older SSH +
`versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-agent-manager/komodo/docker-compose.yml` (git is
  the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-agent-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md)
  (in the monorepo root, not this service's own `docs/`).

## Configuration

| Flag | Env Var | Default | Description |
|------|---------|---------|-------------|
| `rabbitmq_address` | `RABBITMQ_ADDRESS` | _(required)_ | RabbitMQ server address (amqp URL) |
| `prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | _(empty)_ | HTTP path for Prometheus metrics scrape |
| `prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | _(empty)_ | Listen address for metrics HTTP server |
| `database_dsn` | `DATABASE_DSN` | _(required)_ | MySQL DSN (`user:pass@tcp(host:port)/db`) |
| `redis_address` | `REDIS_ADDRESS` | _(required)_ | Redis server address (`host:port`) |
| `redis_password` | `REDIS_PASSWORD` | _(empty)_ | Redis password (optional) |
| `redis_database` | `REDIS_DATABASE` | `0` | Redis logical database index |
| `password_reset_base_url` | `PASSWORD_RESET_BASE_URL` | `https://api.voipbin.net` | Base URL for password reset links in emails |

## Prometheus Metrics

All metric names are prefixed with `agent_manager_` at runtime.

| Metric Name | Type | Description |
|-------------|------|-------------|
| `cache_operation_total` | Counter | Total Redis cache operations (labels: `operation`, `entity`, `result`) |
| `db_operation_duration` | Histogram | Database operation duration in milliseconds (labels: `operation`, `entity`) |
| `db_operation_total` | Counter | Total database operations (labels: `operation`, `entity`, `status`) |
| `login_total` | Counter | Total login attempts (labels: `status`) |
| `password_reset_total` | Counter | Total password resets with a token (labels: `status`) |
| `receive_request_process_time` | Histogram | RPC request processing time (labels: `type`, `method`) |
| `receive_subscribe_event_process_time` | Histogram | Event subscription processing time (labels: `publisher`, `type`) |
| `rpc_call_duration` | Histogram | Outbound RPC call duration in milliseconds (labels: `service`, `method`) |
| `rpc_call_total` | Counter | Total outbound RPC calls (labels: `service`, `method`, `status`) |
