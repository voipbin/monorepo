# bin-outdial-manager

Outbound dialing target management service for VoIPbin. Stores outdial containers and individual call targets (up to 5 destinations per target with independent retry counters). Primary consumer is `bin-campaign-manager`.

## Key Concepts

- **Outdial**: Container grouping a set of dial targets for a campaign
- **OutdialTarget**: Single dial target with up to 5 destination slots (`destination_0`–`destination_4`); statuses: `idle` → `progressing` → `done` (back to `idle` after a failed attempt)
- **OutdialTargetCall**: Per-attempt call record linking a target to a specific call UUID (not written at present: no handler creates it)
- **Available query**: Filters targets by per-destination try-count thresholds; used by campaign-manager for retry scheduling

## Public RPC Entrypoints

| Pattern | Operations |
|---------|-----------|
| `POST /v1/outdials` | Create outdial |
| `GET /v1/outdials` | List outdials |
| `GET /v1/outdials/<id>` | Get outdial |
| `PUT /v1/outdials/<id>` | Update outdial |
| `DELETE /v1/outdials/<id>` | Delete outdial |
| `POST /v1/outdials/<id>/targets` | Add target |
| `GET /v1/outdials/<id>/targets` | List targets |
| `GET /v1/outdialtargets/<target-id>` | Get target |
| `POST /v1/outdialtargets/<target-id>/progressing` | Mark target as in-progress |
| `PUT /v1/outdialtargets/<target-id>/status` | Update target status |
| `DELETE /v1/outdialtargets/<target-id>` | Delete target |
| `GET /v1/outdials/<id>/available` | Get next available targets |

## Dependencies

- **MySQL** — outdials and targets (the call record table exists but is not written)
- **Redis** — outdial and target cache
- **RabbitMQ** — listen queue `bin-manager.outdial-manager.request`; publishes `outdial_created`, `outdial_updated`, `outdial_deleted`

## Local Development

```bash
# Build
cd bin-outdial-manager
go build -o ./bin/ ./cmd/...

# Run all tests
go test ./...

# Verify before commit (mandatory)
go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m

# CLI tool (no RPC to the service; connects to RabbitMQ at start)
./bin/outdial-control outdial list --customer-id <uuid>
./bin/outdial-control outdial get --id <uuid>
```

## Further Reading

- [docs/architecture.md](docs/architecture.md)
- [docs/domain.md](docs/domain.md)
- [docs/dependencies.md](docs/dependencies.md)
- [docs/operations.md](docs/operations.md)

# Deploy

bin-outdial-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern). See
[docs/operations.md](docs/operations.md#deployment) for the Stack
definition, CI path, and full design/cutover procedure.
