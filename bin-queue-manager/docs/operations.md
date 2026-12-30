# Operations: bin-queue-manager

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|--------------|------------|
| Queuecalls stuck in `waiting` with available agents | Agent tag mismatch (queue tags ≠ agent tags); the agent is in the 30 s cooldown or reserved; agent-manager events not reaching queue-manager | Verify queue `tag_ids` matches at least one agent's tags; check subscribehandler logs for `agent_status_updated` events; every waiting queuecall is retried by its health check (5s) and by the reconcile (30s) -- if it is not, check for a stuck Redis reconcile lease (`redis-cli GET queue:reconcile:match`) |
| Queuecall stays in `connecting` | The agent is still ringing (normal for the whole ring), or the groupcall/confbridge state cannot be read | Check the groupcall of the queuecall in call-manager and the `evaluate` logs; an ended groupcall is rolled back by the event, the health check or the reconcile |
| Wait timeout not firing | An agent is ringing (the timeout is applied after the ring); the delayed `timeout_wait` message and the health check chain were both lost | Check queuecall status directly; the reconcile also applies the timeout to waiting queuecalls; call `POST /v1.0/queuecalls/{id}/kick` if needed |
| Ended queuecall but the caller still hears the wait flow | `service_exit` failing (for example a flow-manager that does not have the route yet) | Check `tryExit` logs and `redis-cli SMEMBERS queue:queuecall:exit`; it is retried for 10 minutes |
| Agent gets no queue calls | A reservation release failed, or the agent is in cooldown | `redis-cli SMEMBERS queue:agent:release` (retried every 30s); `redis-cli TTL queue:agent:cooldown:<agent-id>` |
| Queuecall immediately abandoned after creation | Caller hung up before connecting; wait_timeout set very low | Check call-manager events for call hangup before queue entry; review queue `wait_timeout` configuration |
| Queuecall not created (`queue_join` fails) | call-manager did not create the confbridge of the queuecall (conference-manager is not used), or the queue does not exist or belongs to another customer | Check call-manager health and the `ServiceStart` logs |
| High queuecall abandon rate | Too few available agents; wait_timeout too short; routing method not finding matches | Check agent availability dashboard; review `queuecall_abandoned_total` vs `queuecall_waiting_duration_seconds`; consider increasing wait_timeout or adding agents |

## Debugging Guide

### Key Log Patterns

```bash
# Trace all operations for a specific queuecall UUID
docker compose -p bin-queue-manager logs --since 1h queue-manager | grep <queuecall-uuid>

# Find routing execution attempts
docker compose -p bin-queue-manager logs --since 1h queue-manager | grep -E '"func":"(Execute|evaluate|judge|assign|GetAgents)"'

# Find timeout events
docker compose -p bin-queue-manager logs --since 1h queue-manager | grep -E '"func":"Timeout(Wait|Service)"'

# Find abandon events
docker compose -p bin-queue-manager logs --since 1h queue-manager | grep '"func":"UpdateStatusAbandoned"'
```

### Tracing a Stuck Queuecall

1. **Get queuecall state via API**:
   ```bash
   curl -H "Authorization: Bearer <token>" https://api.voipbin.net/v1.0/queuecalls/<uuid>
   ```

2. **Check the queue's eligible agents** — GET `/v1.0/agents?status=available&tag_ids=<tag-ids of the queue>` to see which agents are currently available and match the queue's tags (leave `tag_ids` out for a queue without tags).

3. **Check the confbridge and the agent dial**: take `confbridge_id` and `groupcall_id` from `queue-control queuecall get --id <uuid>` (not in the API response) and check them in call-manager.

4. **Check wait duration** — `queuecall_waiting_duration_seconds` histogram shows how long the served callers waited (an abandoned queuecall is not observed). A high p99 indicates persistent routing failures.

5. **Manually kick a queuecall stuck in `waiting` or `connecting`** via `POST /v1.0/queuecalls/{id}/kick` if the caller has already hung up but the queuecall was not cleaned up.

### Metrics Checklist

```bash
# Abandon rate (<container>: see docker compose -p bin-queue-manager ps)
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' <container>):2112/metrics" | grep queuecall_abandoned_total

# Create vs done ratio (health indicator)
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' <container>):2112/metrics" | grep -E "queuecall_create_total|queuecall_done_total"

# Waiting duration distribution
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' <container>):2112/metrics" | grep queuecall_waiting_duration_seconds
```

## Redis Keys

State of the agent assignment (`pkg/queuecallhandler/store.go`). TTL 24 h unless noted.

| Key | Content |
|---|---|
| `queue:queuecall:attempt:<queuecall>` | agent id, temporary flow id and start time of the latest dial |
| `queue:queuecall:assign:<queuecall>` | assignment lock (15 s) |
| `queue:queuecall:forwarded:<queuecall>:<groupcall>` | time of the first request to move the caller |
| `queue:queuecall:forward:<queuecall>` | throttle of the move requests (3 s) |
| `queue:queuecall:entered:<queuecall>` | the caller was seen in the confbridge |
| `queue:queuecall:tried:<queuecall>` | hash of agent id to ring time, for the selection order |
| `queue:queuecall:desync:<queuecall>` | last observed difference between the call's and the flow's current action (30 s) |
| `queue:agent:cooldown:<agent>` | the agent is not rung (30 s) |
| `queue:groupcall:<groupcall>` | queuecall id of an agent dial |
| `queue:queuecall:exit` | set of ended queuecalls whose caller has not left the queue (no TTL) |
| `queue:agent:release` | set of `agent:queuecall` whose release failed (no TTL) |

## Database Migrations

The service applies the migrations of its three tables itself (`migrations/`, embedded) on every start, after the database connection and before the cache and RabbitMQ; version table `queue_schema_migrations`.

| Situation | Behavior | Action |
|-----------|----------|--------|
| No pending migration | log `no pending migrations`, normal start | none |
| Pending migration | applied under a MySQL named lock, then normal start; two instances serialize | none |
| Database version higher than the image | skipped with a warning, normal start | none |
| Database marked dirty (a migration failed half way) | the start is refused, the container restarts in a loop | stop the container, check whether the failed file was applied, then `queue-control migrate force <version>` against that database |
| Lock not obtained within 10 seconds | the start fails and the container restarts | none, a restart retries |

Check the state with `./bin/queue-control migrate status` (database only). The new database must be created with `CHARACTER SET utf8 COLLATE utf8_general_ci`. File rules and checks: [docs/workflows/service-owned-migrations.md](../../docs/workflows/service-owned-migrations.md).

## Deployment

bin-queue-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern) instead of the older SSH +
`versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-queue-manager/komodo/docker-compose.yml` (git is
  the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-queue-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md)
  (in the monorepo root, not this service's own `docs/`).

## Configuration

Set these values with the environment variables. The `queue-manager` flags are listed but have no effect: the configuration is read before the command line is parsed. The same flags work in `queue-control`.

| Flag | Env Var | Default | Description |
|------|---------|---------|-------------|
| `database_dsn` | `DATABASE_DSN` | `testid:testpassword@tcp(127.0.0.1:3306)/test` | MySQL DSN (`user:pass@tcp(host:port)/db`) |
| `prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | `/metrics` | HTTP path for Prometheus metrics scrape |
| `prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | `:2112` | Listen address for metrics HTTP server |
| `rabbitmq_address` | `RABBITMQ_ADDRESS` | `amqp://guest:guest@localhost:5672` | RabbitMQ server address (amqp URL) |
| `redis_address` | `REDIS_ADDRESS` | `127.0.0.1:6379` | Redis server address (`host:port`) |
| `redis_password` | `REDIS_PASSWORD` | _(empty)_ | Redis password (optional) |
| `redis_database` | `REDIS_DATABASE` | `1` | Redis logical database index |

## Prometheus Metrics

All metric names are prefixed with `queue_manager_` at runtime.

| Metric Name | Type | Description |
|-------------|------|-------------|
| `queuecall_abandoned_total` | Counter | Total queuecalls abandoned (wait timeout or caller hangup) |
| `queuecall_create_total` | Counter | Total queuecalls created |
| `queuecall_reconcile_rollback_cas_total` | Counter | `connecting -> waiting` rollback CAS (label `outcome`: `won`, `lost`). Counts only the backstop rollback of a connecting queuecall without an assignment record. A normal unanswered ring is not counted |
| `queuecall_done_total` | Counter | Total queuecalls successfully completed |
| `queuecall_waiting_duration_seconds` | Histogram | Time queuecalls spent in `waiting` state before the service started; an abandoned queuecall is not observed |
| `receive_request_process_time` | Histogram | RPC request processing time (labels: `type`, `method`) |
| `receive_subscribe_event_process_time` | Histogram | Event subscription processing time (labels: `publisher`, `type`) |
