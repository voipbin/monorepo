# bin-direct-manager — Dependencies

## Runtime Dependencies

### Infrastructure

| Component | Purpose |
|-----------|---------|
| MySQL | Persistent storage for direct hash records |
| Redis | Hash-to-record index for O(1) lookup by hash value |
| RabbitMQ | RPC transport for incoming requests |

### Upstream Services (RabbitMQ RPC clients)

The following services send RPC requests to this service:

- `bin-call-manager`: resolves incoming direct-dialed URIs via the hash lookup endpoint
- `bin-api-manager`: resolves a direct by hash or id for direct access
- `bin-agent-manager`, `bin-ai-manager`, `bin-conference-manager`, `bin-flow-manager`, `bin-queue-manager`, `bin-registrar-manager`, `bin-webchat-manager`: create, regenerate and delete the direct of their resources

### Downstream Services (called via RabbitMQ RPC)

This service does not make outbound RPC calls to other services.

### Event Subscriptions (consumed)

| Queue | Event | Action |
|-------|-------|--------|
| `bin-manager.direct-manager.subscribe` (bound to exchange `bin-manager.event`) | `customer_deleted` | Remove all direct records for the deleted customer |

### Events Published

`direct_created`, `direct_deleted` and `direct_regenerated`, on the global topic exchange `bin-manager.event`.

## Go Module Dependencies

Direct monorepo dependencies (via `replace` directives in `go.mod`):

| Module | Usage |
|--------|-------|
| `monorepo/bin-common-handler` | sockhandler, requesthandler, notifyhandler, databasehandler, utilhandler |
| `monorepo/bin-customer-manager` | Customer event model structs (for subscription deserialization) |

Notable third-party dependencies:

| Library | Purpose |
|---------|---------|
| `github.com/gofrs/uuid` | UUID generation and parsing |
| `github.com/Masterminds/squirrel` | SQL query builder |
| `go.uber.org/mock` | Interface mock generation for tests |
| `github.com/prometheus/client_golang` | Metrics exposure |
| `github.com/spf13/cobra` + `viper` | Configuration management |
