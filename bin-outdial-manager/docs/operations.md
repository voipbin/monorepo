# bin-outdial-manager — Operations

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|------------|
| Available targets query returns 0 when targets exist | Status filter mismatch or try-count thresholds too low | Check target statuses in DB; verify request includes correct `try_count_N` params |
| Targets stuck in `progressing` | Campaign manager crashed mid-dial without resetting status | The `campaigncall-reconcile` schedule resets it when its campaigncall is still open; otherwise see "Reset a stuck target" |
| Outdial created but campaign never dials | The campaign does not use this outdial: the campaign dials its own `outdial_id` | Set `outdial_id` with `PUT /v1.0/campaigns/{id}/resource_info` (send `outplan_id`, `queue_id` and `next_campaign_id` with their current values too, all four are overwritten; this also sets the `campaign_id` of the outdial) |
| RPC requests timing out | MySQL connection pool exhaustion | Monitor DB connections and slow queries; the pool has no setting (Go `database/sql` defaults) |
| Event publishing failing | RabbitMQ connectivity issue | Check RabbitMQ logs; verify exchange `bin-manager.event` exists |

## Debugging Guide

**Check service health:**
```bash
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' <container>):2112/metrics" | grep outdial_manager
```

**Inspect outdials (CLI tool, no service RPC; it still connects to the database, Redis and RabbitMQ):**
```bash
./bin/outdial-control outdial list --customer-id <uuid> --limit 10
./bin/outdial-control outdial get --id <outdial-uuid>
```

**Check RabbitMQ queue depth:**
```bash
docker exec <rabbitmq-container> rabbitmqctl list_queues name messages consumers | grep outdial
```

**Database queries:**
```sql
-- All outdials for a customer
SELECT HEX(id), name, HEX(campaign_id), tm_create FROM outdial_outdials
WHERE customer_id = UNHEX(REPLACE('<uuid>', '-', '')) AND tm_delete IS NULL;

-- Targets by status
SELECT HEX(id), status, try_count_0, destination_0 FROM outdial_outdialtargets
WHERE outdial_id = UNHEX(REPLACE('<uuid>', '-', '')) AND tm_delete IS NULL
ORDER BY tm_create;

-- Stuck progressing targets
SELECT HEX(id), tm_update FROM outdial_outdialtargets
WHERE status = 'progressing' AND tm_update < UTC_TIMESTAMP() - INTERVAL 30 MINUTE
  AND tm_delete IS NULL;
```

**Reset a stuck target:**
`bin-campaign-manager` finishes a campaigncall older than 10 minutes whose call or activeflow has ended, and updates its target (`campaigncall-reconcile` schedule). A target whose campaigncall is already `done` is not reset by it. No public API and no `outdial-control` command resets the status of a target. Use the query above to find one, then check whether a call of the target is still in progress.

## Database Migrations

The service applies the migrations of its three tables itself (`migrations/`, embedded) on every start, after the database connection and before the cache and RabbitMQ; version table `outdial_schema_migrations`.

| Situation | Behavior | Action |
|-----------|----------|--------|
| No pending migration | log `no pending migrations`, normal start | none |
| Pending migration | applied under a MySQL named lock, then normal start; two instances serialize | none |
| Database version higher than the image | skipped with a warning, normal start | none |
| Database marked dirty (a migration failed half way) | the start is refused, the container restarts in a loop | stop the container, check whether the failed file was applied, then `outdial-control migrate force <version>` against that database |
| Lock not obtained within 10 seconds | the start fails and the container restarts | none, a restart retries |

Check the state with `./bin/outdial-control migrate status` (database only). The new database must be created with `CHARACTER SET utf8 COLLATE utf8_general_ci`. File rules and checks: [docs/workflows/service-owned-migrations.md](../../docs/workflows/service-owned-migrations.md).

## Deployment

bin-outdial-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern) instead of the older SSH +
`versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-outdial-manager/komodo/docker-compose.yml` (git is
  the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-outdial-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md)
  (in the monorepo root, not this service's own `docs/`).

## Configuration

| Flag | Environment Variable | Default | Description |
|------|---------------------|---------|-------------|
| `--database_dsn` | `DATABASE_DSN` | required | MySQL connection string |
| `--rabbitmq_address` | `RABBITMQ_ADDRESS` | required | RabbitMQ server (`amqp://user:pass@host:port`) |
| `--redis_address` | `REDIS_ADDRESS` | required | Redis cache address |
| `--redis_password` | `REDIS_PASSWORD` | `` | Redis auth password |
| `--redis_database` | `REDIS_DATABASE` | `0` | Redis DB index |
| `--prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | `/metrics` | Metrics path |
| `--prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | `:2112` | Metrics listen address |

## Prometheus Metrics

Metrics are served at `<prometheus_listen_address><prometheus_endpoint>` (default: `:2112/metrics`).

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `outdial_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request processing latency |

**Useful PromQL:**
```promql
# P99 RPC latency
histogram_quantile(0.99, rate(outdial_manager_receive_request_process_time_bucket[5m]))

# Request rate
rate(outdial_manager_receive_request_process_time_count[5m])
```
