# bin-transfer-manager

Call transfer orchestration service for VoIPbin. Handles attended and blind transfer operations, coordinating confbridge state and groupcall lifecycles with `bin-call-manager`.

## Key Concepts

- **Attended transfer**: Transferer consults transferee before completing handoff; supports rollback if consultation fails
- **Blind transfer**: Immediate handoff without consultation; confbridge uses `NoAutoLeave` flag to survive the transferer hangup
- **Transfer state**: Entirely event-driven — advances only when `subscribehandler` receives call-manager events (`groupcall_progressing`, `groupcall_hangup`, `call_hangup`)

## Public RPC Entrypoints

| Pattern | Operations |
|---------|-----------|
| `POST /v1/transfers` | Initiate transfer |

## Dependencies

- **MySQL** — connected at startup; no transfer record is stored in it
- **Redis** — transfer records (24 hours)
- **RabbitMQ** — listen queue `bin-manager.transfer-manager.request`; subscribe queue `bin-manager.transfer-manager.subscribe` (bound to exchange `bin-manager.event`)
- **bin-call-manager** — confbridge mute/unmute/flag manipulation, groupcall management
- **bin-flow-manager**: temporary flow that joins the transferee to the confbridge

## Local Development

```bash
# Build
cd bin-transfer-manager
go build -o ./bin/ ./cmd/...

# Run all tests
go test ./...

# Verify before commit (mandatory)
go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m

# CLI tool (no RPC to the service; connects to RabbitMQ at start)
./bin/transfer-control transfer get-by-call --call-id <uuid>
./bin/transfer-control transfer get-by-groupcall --groupcall-id <uuid>
```

## Further Reading

- [docs/architecture.md](docs/architecture.md)
- [docs/domain.md](docs/domain.md)
- [docs/dependencies.md](docs/dependencies.md)
- [docs/operations.md](docs/operations.md)

# Deploy

bin-transfer-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern). See
[docs/operations.md](docs/operations.md#deployment) for the Stack
definition, CI path, and full design/cutover procedure.
