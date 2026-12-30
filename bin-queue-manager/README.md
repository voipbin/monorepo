# bin-queue-manager

Inbound call queue management service for VoIPbin. Holds callers in a waiting state, routes them to available agents using tag-based matching, and coordinates the confbridge used to connect agent and caller.

## Key Concepts

- **Queue**: Configuration entity — routing method, `tag_ids` (agent filter), `wait_timeout`, `service_timeout`
- **Queuecall**: Single call waiting in a queue; status: `initiating` → `waiting` → `connecting` → `service` → `done` / `abandoned`
- **Routing**: `random` method picks a random available agent whose tag IDs overlap with the queue's `tag_ids` (any available agent when the queue has no tags)
- **Confbridge**: Each queuecall has a confbridge in `bin-call-manager` that bridges caller and agent
- **Wait timeout**: Maximum time a caller waits before being abandoned; self-scheduled by a delayed RabbitMQ call to `timeout_wait` the moment the queuecall is created (no external scheduler involved — see CLAUDE.md)
- **Service timeout**: Time after the service starts; self-scheduled by a delayed RabbitMQ call to `timeout_service` the moment the call enters service, which stops the queue service in flow-manager (`service_stop`) and does not disconnect the call

## Public RPC Entrypoints

| Pattern | Operations |
|---------|-----------|
| `POST /v1/queues` | Create queue |
| `GET /v1/queues` | List queues |
| `GET /v1/queues/<id>` | Get queue |
| `PUT /v1/queues/<id>` | Update queue |
| `DELETE /v1/queues/<id>` | Delete queue |
| `POST /v1/services/type/queuecall` | Enqueue a call |
| `GET /v1/queuecalls` | List queuecalls |
| `GET /v1/queuecalls/<id>` | Get queuecall |
| `DELETE /v1/queuecalls/<id>` | Remove from queue |
| `POST /v1/queuecalls/<id>/timeout_wait` | Trigger wait timeout |
| `POST /v1/queuecalls/<id>/timeout_service` | Trigger service timeout |

## Dependencies

- **MySQL** — queue and queuecall records
- **Redis** — queue and queuecall cache
- **RabbitMQ** — listen queue `bin-manager.queue-manager.request`; subscribe queue `bin-manager.queue-manager.subscribe` (bound to exchange `bin-manager.event`)
- **bin-agent-manager** — fetch available agents for routing
- **bin-call-manager** — confbridge for the agent-caller connection, agent dial, call state tracking via events

## Local Development

```bash
# Build
cd bin-queue-manager
go build -o ./bin/ ./cmd/...

# Run all tests
go test ./...

# Verify before commit (mandatory)
go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m
```

## Further Reading

- [docs/architecture.md](docs/architecture.md)
- [docs/domain.md](docs/domain.md)
- [docs/dependencies.md](docs/dependencies.md)
- [docs/operations.md](docs/operations.md)

# Deploy

bin-queue-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern). See
[docs/operations.md](docs/operations.md#deployment) for the Stack
definition, CI path, and full design/cutover procedure.
