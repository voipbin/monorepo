# bin-talk-manager Operations

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|------------|
| 500 on message create | Parent message not found or in different chat | Check `parent_id` validity; verify chat IDs match |
| Reactions not updating | The stored `metadata` could not be parsed, or two concurrent writes overwrote each other (the last write wins) | Check the log for `Failed to unmarshal metadata`; send the reaction again |
| Participant `id` changed after an add | The owner was already in the chat; the existing row gets a new `id` and `tm_joined` (the service returns no 409) | Use the new `id` |
| RPC timeout | RabbitMQ queue backed up | Check queue depth on `bin-manager.talk-manager.request` |
| Redis unavailable | The Redis client is created at startup but no handler uses it | No effect on this service |
| `tm_create` MySQL error | Timestamp format mismatch | Ensure `utilHandler.TimeNow()` is used, not `time.Now().UTC().Format()` |

## Debugging Guide

**List active RPC queue depth:**
```bash
docker exec <rabbitmq-container> rabbitmqctl list_queues name messages | grep talk-manager
```

**Check recent errors in service logs:**
```bash
docker compose -p bin-talk-manager logs --tail=100 talk-manager | grep -E "ERROR|Failed to"
```

**Verify database tables:**
```bash
# Use `mysql` instead of `mariadb` on a MySQL image.
docker exec -it <db-container> mariadb -u root -p <database> -e "SELECT COUNT(*) FROM talk_chats; SELECT COUNT(*) FROM talk_messages;"
```

**Check the schema migration state (database only):**
```bash
./bin/talk-control migrate status
```
The service applies its schema migrations at startup (version table `talk_schema_migrations`); a dirty database refuses to start. Recovery steps are in `CLAUDE.md` (Database migrations) and `docs/workflows/service-owned-migrations.md` in the monorepo root.

**Check reaction JSON corruption:**
```sql
SELECT id, metadata FROM talk_messages WHERE JSON_VALID(metadata) = 0;
```

**Test RPC with talk-control CLI:**
```bash
./bin/talk-control chat list --customer-id <uuid>
./bin/talk-control message list --chat-id <uuid>
```

## Deployment

bin-talk-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern) instead of the older SSH +
`versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-talk-manager/komodo/docker-compose.yml` (git is
  the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-talk-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md)
  (in the monorepo root, not this service's own `docs/`).

## Configuration

| Flag / Env Var | Description | Default |
|----------------|-------------|---------|
| `database_dsn` / `DATABASE_DSN` | MySQL connection string | required |
| `rabbitmq_address` / `RABBITMQ_ADDRESS` | RabbitMQ server URL | required |
| `redis_address` / `REDIS_ADDRESS` | Redis server address | optional |
| `redis_password` / `REDIS_PASSWORD` | Redis authentication | optional |
| `redis_database` / `REDIS_DATABASE` | Redis DB index | `0` |
| `prometheus_endpoint` / `PROMETHEUS_ENDPOINT` | Metrics HTTP path | `/metrics` |
| `prometheus_listen_address` / `PROMETHEUS_LISTEN_ADDRESS` | Metrics listen address | `:2112` |

## Prometheus Metrics

Metrics exposed at `PROMETHEUS_LISTEN_ADDRESS` (default `:2112/metrics`):

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `talk_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request processing duration |
