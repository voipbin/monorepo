# bin-webhook-manager Operations

## Deployment

bin-webhook-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern) instead of the older SSH +
`versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-webhook-manager/komodo/docker-compose.yml` (git is
  the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-webhook-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md)
  (in the monorepo root, not this service's own `docs/`).

## Configuration

All flags support equivalent `UPPER_SNAKE_CASE` environment variables.

| Flag | Env | Description | Default |
|------|-----|-------------|---------|
| `rabbitmq_address` | `RABBITMQ_ADDRESS` | RabbitMQ connection URL | required |
| `database_dsn` | `DATABASE_DSN` | MySQL DSN | required |
| `redis_address` | `REDIS_ADDRESS` | Redis host:port | required |
| `redis_password` | `REDIS_PASSWORD` | Redis auth | optional |
| `redis_database` | `REDIS_DATABASE` | Redis DB index | optional |
| `prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | Metrics path | none, metrics are off when empty (Komodo sets `/metrics`) |
| `prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | Metrics listen address | none, metrics are off when empty (Komodo sets `:2112`) |

## Concurrency

The request queue (`bin-manager.webhook-manager.request`) is consumed by `listenhandler.ConsumerWorkers` workers in each instance. It is a constant, not a setting. A worker handles one request at a time and a request can wait for Redis commands and for RPCs to other services (the per-activeflow destination lookup, the customer lookup, and the participant and conversation lookups for routing keys), so the worker count bounds the concurrent requests, and with them the concurrent downstream calls, of one instance. The HTTP deliveries to customer endpoints run in goroutines that outlive the response and are not counted by the worker count.

The event subscription is consumed by a fixed number of workers that only hand each event to a goroutine, so its worker count is not a concurrency limit.

## Prometheus Metrics

Exposed at `PROMETHEUS_LISTEN_ADDRESS/PROMETHEUS_ENDPOINT` (`:2112/metrics` in the compose file).

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `webhook_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request latency |
| `webhook_manager_receive_subscribe_event_process_time` | Histogram | `publisher`, `type` | Event processing latency |

## CLI Tool: webhook-control

`cmd/webhook-control` — triggers webhook deliveries directly for testing.

```bash
# Send webhook using customer's saved config
./bin/webhook-control webhook send-to-customer \
  --customer-id <uuid> \
  --data '{"type":"event_type","data":{"key":"value"}}' \
  [--data-type application/json]

# Send webhook to a specific URI
./bin/webhook-control webhook send-to-uri \
  --customer-id <uuid> \
  --uri https://example.com/webhook \
  --data '{"type":"event_type","data":{"key":"value"}}' \
  [--method POST] \
  [--data-type application/json]
```

## Common Commands

```bash
# Build daemon
go build -o ./bin/webhook-manager ./cmd/webhook-manager

# Build CLI
go build -o ./bin/webhook-control ./cmd/webhook-control

# Test with coverage
go test -coverprofile cp.out -v $(go list ./...)
go tool cover -html=cp.out -o cp.html

# Regenerate mocks
go generate ./pkg/listenhandler/...
go generate ./pkg/webhookhandler/...
go generate ./pkg/dbhandler/...
go generate ./pkg/cachehandler/...
go generate ./pkg/accounthandler/...
go generate ./pkg/subscribehandler/...

# Full verification (mandatory before every commit)
go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m
```
