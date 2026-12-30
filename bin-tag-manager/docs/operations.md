# bin-tag-manager Operations

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|-----------|
| Two tags of a customer have the same name | Tag names are not checked for uniqueness | Rename one with `tag-control tag update --id <uuid> --name <name> --detail <current detail>` (without `--detail` the stored detail is cleared) |
| Cascading delete incomplete | Handling of the `customer_deleted` event failed; the event is acknowledged before it is handled, so it is not retried | Check the service log for the error, then delete the remaining tags with `tag-control tag delete` |
| Stale tag data after update | Redis cache not updated | Delete the key `tag:<uuid>` in Redis or wait for its 24 hour expiry; a restart does not clear it |
| Tag list returns 0 items | The tags are deleted (`tm_delete` is set) or belong to another customer | Check `customer_id` and `tm_delete` in `tag_tags`; an active tag has `tm_delete` NULL |
| RabbitMQ connection refused | `RABBITMQ_ADDRESS` misconfigured | Verify the value in the Komodo stack and that the container is on the `production` network |

## Schema Migration Failures

Migrations run at startup, before the service listens. A failure exits the process with a non-zero code.

| Symptom (log) | Meaning | Action |
|---|---|---|
| `Dirty database version N. Fix and force version.` | A previous run stopped inside migration N (failure, kill) | Stop the crash-looping container. Check whether migration N's statement was applied. `tag-control migrate force <N-1>` if not (for N=1 use `force -- -1`), `force <N>` if so (`force -- -1` resets to unversioned), then start again. See the migration section of `CLAUDE.md` |
| `can't acquire lock` | Another instance is migrating for longer than 10 seconds | Restart policy retries; no action unless it persists |
| `Error 1205 ... Lock wait timeout` | Only for ALTER style migrations after the baseline (the baseline does not block on an existing table): a long transaction holds the table; the migration left the database dirty | Find the long transaction, then force `N-1` and restart |
| `CREATE command denied ... tag_schema_migrations` | The database account cannot create tables | Grant CREATE to the service account |
| `db version N is ahead of this image (max M); skipping migrations` (warning) | An older image started after a newer one migrated | Expected during rollback; no action |

A failed first migration shows as version 1 dirty; only a failed down of the first migration is shown as version 0 not dirty (the library hides the marker for an unversioned database), in which case `up` still refuses with `Dirty database version` and the table above applies. `tag-control migrate status` shows the applied version, the image version and the dirty flag (it creates the version table if missing).

## Order on a New Database

On a new database the service creates its tables at startup (the baseline is `CREATE TABLE IF NOT EXISTS`); no other schema tool runs first. The service account also needs permission to create tables (for the version table).

## Debugging Guide

```bash
# Service logs
docker compose -p bin-tag-manager logs --tail=100 tag-manager

# Admin CLI — list tags for a customer
./bin/tag-control tag list --customer-id <uuid> --limit 50

# Get a specific tag
./bin/tag-control tag get --id <uuid>

# Create a tag directly
./bin/tag-control tag create --customer-id <uuid> --name "my-tag"

# Delete a tag
./bin/tag-control tag delete --id <uuid>

# Build
cd bin-tag-manager && go build -o ./bin/ ./cmd/...

# Run tests
go test ./...

# Run tests with coverage
go test -coverprofile cp.out -v $(go list ./...)
go tool cover -html=cp.out -o cp.html

# Lint
golangci-lint run -v --timeout 5m

# Generate mocks
go generate ./...
```

## Deployment

bin-tag-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern) instead of the older SSH +
`versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-tag-manager/komodo/docker-compose.yml` (git is
  the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-tag-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md)
  (in the monorepo root, not this service's own `docs/`).

## Configuration

| Flag / Env | Description | Default |
|-----------|-------------|---------|
| `DATABASE_DSN` | MySQL connection string | `testid:testpassword@tcp(127.0.0.1:3306)/test` |
| `RABBITMQ_ADDRESS` | RabbitMQ server | `amqp://guest:guest@localhost:5672` |
| `REDIS_ADDRESS` | Redis server | `127.0.0.1:6379` |
| `REDIS_PASSWORD` | Redis auth | empty |
| `REDIS_DATABASE` | Redis DB index | `1` |
| `PROMETHEUS_ENDPOINT` | Metrics path | `/metrics` |
| `PROMETHEUS_LISTEN_ADDRESS` | Metrics listen address | `:2112` |

## Prometheus Metrics

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `agent_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request processing duration |
| `tag_manager_receive_subscribe_event_process_time` | Histogram | `publisher`, `type` | Event processing duration |
