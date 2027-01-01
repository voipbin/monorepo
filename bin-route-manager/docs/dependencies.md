# bin-route-manager — Dependencies

## Runtime Dependencies

### Infrastructure

| Component | Purpose |
|-----------|---------|
| MySQL | Persistent storage for providers and routes |
| Redis | Cache of single providers and routes by id; diagnosis reports, locks and counters |
| RabbitMQ | RPC transport for incoming requests |

### Upstream Services (RabbitMQ RPC clients)

The following services send RPC requests to this service:

- `bin-api-manager` — exposes Provider and Route APIs to external callers
- `bin-call-manager` — queries `GET /v1/dialroutes` during outbound call setup to select the carrier

### Downstream Services (called via RabbitMQ RPC)

The diagnosis (`pkg/diagnosishandler`) and the health check call, through `bin-common-handler/pkg/requesthandler`:

- `voip-kamailio-proxy`: health check, OPTIONS diagnose, INVITE probe, allow list read (`pstn-allowed`)
- `bin-call-manager`: dial preview, call get / list / hangup, digits, RTP statistics, dial route statistics (`POST /v1/calls/dialroute-stats`, used by the `history` scenario), channel get (source address of an inbound leg); calls are created through `bin-call-manager` by `providercallhandler`
- `bin-number-manager`: inbound number get (ownership check)
- `bin-flow-manager`: temporary flow create / delete (real call scenario)
- `bin-timeline-manager`: SIP analysis (RTCP quality of the real call, best effort)

### Event Subscriptions (consumed)

None. This service has no subscribe handler.

### Events Published

`route_*`, `provider_*` and `providercall_*` events on the global topic exchange `bin-manager.event` (see [architecture.md](architecture.md#event-publishing)).

## Go Module Dependencies

Direct monorepo dependencies (via `replace` directives in `go.mod`):

| Module | Usage |
|--------|-------|
| `monorepo/bin-common-handler` | sockhandler, requesthandler, notifyhandler, databasehandler, utilhandler |
| `monorepo/bin-call-manager` | Models only: `dialspec`, `rtpstat`, `call` (call fields, metadata key `provider_diagnosis`), `channel` |
| `monorepo/bin-number-manager` | Model only: `number` |
| `monorepo/bin-timeline-manager` | Model only: `sipmessage` (RTCP quality) |
| `monorepo/bin-flow-manager` | Models only: `action`, `flow` (temporary flow of a provider call) |
| `monorepo/bin-customer-manager` | Model only: `customer` (id of the basic route customer) |

Notable third-party dependencies:

| Library | Purpose |
|---------|---------|
| `github.com/gofrs/uuid` | UUID generation and parsing |
| `github.com/ttacon/libphonenumber` | E.164 parsing of the destination and the source of a diagnosis (the library call-manager uses) |
| `github.com/go-redis/redis/v8` | Diagnosis reports, lock and counter scripts (Lua) |
| `github.com/Masterminds/squirrel` | SQL query builder |
| `go.uber.org/mock` | Interface mock generation for tests |
| `github.com/prometheus/client_golang` | Metrics exposure |
| `github.com/spf13/viper` + `pflag` | Configuration management |
