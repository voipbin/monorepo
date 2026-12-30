# bin-direct-manager — Operations

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|------------|
| SIP calls to direct URI failing | Hash not found in cache or DB | Verify direct record exists; check Redis connectivity; confirm hash is correct |
| Cache returning stale hash after regeneration | Redis invalidation missed | Redis key should be deleted on regeneration; manually flush the key: `DEL direct:hash:<hash>` (the hash includes its `direct.` prefix) |
| `customer_deleted` not cascading | Subscribe consumer stopped | Check `subscribehandler` logs; verify RabbitMQ queue binding for customer events |
| Hash collision on create | Hash space exhausted (unlikely) | Check for unusually high direct count; inspect creation error logs |
| Slow hash lookup | Redis miss falling through to MySQL | Check Redis availability; the first lookup of a hash always reads MySQL and then fills the cache (TTL 24 h) |

## Debugging Guide

**Check service health:**
```bash
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' <container>):2112/metrics" | grep direct_manager
```

**Inspect direct records (CLI tool, no service RPC; it still connects to the database, Redis and RabbitMQ):**
```bash
./bin/direct-control direct list --customer-id <uuid> --limit 10
./bin/direct-control direct get --id <direct-uuid>
```

**Check RabbitMQ queue depth:**
```bash
docker exec <rabbitmq-container> rabbitmqctl list_queues name messages consumers | grep direct
```

**Check Redis cache:**
```bash
docker exec <redis-container> redis-cli -n 1 keys "direct:*" | head -10
docker exec <redis-container> redis-cli -n 1 get "direct:hash:<hash>"
```

**Database queries:**
```sql
-- Directs of a customer (a deleted direct has no row)
SELECT HEX(id), resource_type, HEX(resource_id), hash FROM direct_directs
WHERE customer_id = UNHEX(REPLACE('<uuid>', '-', ''));

-- Look up by hash (with the `direct.` prefix)
SELECT HEX(id), HEX(customer_id), resource_type, HEX(resource_id) FROM direct_directs
WHERE hash = '<hash>';
```

## Database Migrations

The service applies the migrations of its table itself (`migrations/`, embedded) on every start, after the database connection and before the cache and RabbitMQ; version table `direct_schema_migrations`. The database account needs the CREATE privilege (the baseline is `CREATE TABLE IF NOT EXISTS` and the version table is created by the migrator).

| Situation | Behavior | Action |
|-----------|----------|--------|
| No pending migration | log `no pending migrations`, normal start | none |
| Pending migration | applied under a MySQL named lock, then normal start; instances that start together serialize | none |
| Database version higher than the image | skipped with a warning, normal start | none |
| Database marked dirty (a migration failed half way) | the start is refused, the container restarts in a loop | stop the container, check whether the failed file was applied, then `direct-control migrate force <version>` against that database |
| Lock not obtained within 10 seconds | the start fails and the container restarts | none, a restart retries |

Check the state with `./bin/direct-control migrate status` (database only). The new database must be created with `CHARACTER SET utf8 COLLATE utf8_general_ci`. File rules and checks: [docs/workflows/service-owned-migrations.md](../../docs/workflows/service-owned-migrations.md).

## Deployment

bin-direct-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern) instead of the older SSH +
`versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-direct-manager/komodo/docker-compose.yml` (git is
  the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-direct-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md)
  (in the monorepo root, not this service's own `docs/`).

## Configuration

| Flag | Environment Variable | Default | Description |
|------|---------------------|---------|-------------|
| `--database_dsn` | `DATABASE_DSN` | `testid:testpassword@tcp(127.0.0.1:3306)/test` | MySQL connection string |
| `--rabbitmq_address` | `RABBITMQ_ADDRESS` | `amqp://guest:guest@localhost:5672` | RabbitMQ server |
| `--redis_address` | `REDIS_ADDRESS` | `127.0.0.1:6379` | Redis server |
| `--redis_password` | `REDIS_PASSWORD` | `` | Redis auth password |
| `--redis_database` | `REDIS_DATABASE` | `1` | Redis DB index |
| `--prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | `/metrics` | Metrics path |
| `--prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | `:2112` | Metrics listen address |

## Prometheus Metrics

Metrics are served at `<prometheus_listen_address><prometheus_endpoint>` (default: `:2112/metrics`).

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `direct_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request processing latency |
| `direct_manager_receive_subscribe_event_process_time` | Histogram | `publisher`, `type` | Event subscription processing latency |

**Useful PromQL:**
```promql
# P99 RPC latency
histogram_quantile(0.99, rate(direct_manager_receive_request_process_time_bucket[5m]))

# Event processing latency
histogram_quantile(0.99, rate(direct_manager_receive_subscribe_event_process_time_bucket[5m]))
```
