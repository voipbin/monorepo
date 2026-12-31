# bin-contact-manager — Dependencies

## Runtime Dependencies

### Infrastructure

| Component | Purpose |
|-----------|---------|
| MySQL | Persistent storage for contacts, phone numbers, emails, tag assignments |
| Redis | Contact cache by contact id; rewritten on mutation, removed on delete |
| RabbitMQ | RPC transport for incoming requests and outgoing events |

### Upstream Services (RabbitMQ RPC clients)

The following services send RPC requests to this service's request queue:

- `bin-api-manager` — exposes the Contact API to external callers
- `bin-ai-manager`: reads contacts, cases and interactions, creates cases and notes
- `bin-flow-manager`: creates cases and notes
- `bin-push-manager`: reads cases

### Downstream Services (called via RabbitMQ RPC)

This service calls the following services:

| Service | Purpose |
|---------|---------|
| `bin-tag-manager` | Tag definition lookup when assigning tags to cases (contact tags make no RPC) |
| `bin-timeline-manager` | Peer event list for the interactions |
| `bin-conversation-manager` | Conversation get and owner update when a Case is assigned, unassigned or closed (keeps the Flow/agent decision of inbound messages in line with the Case owner) |

### Event Subscriptions (consumed)

| Queue | Event | Action |
|-------|-------|--------|
| `bin-manager.contact-manager.subscribe` (bound to exchange `bin-manager.event`) | `customer_deleted` | Cascade-delete all contacts for the removed customer |

### Events Published

| Event | Trigger |
|-------|---------|
| `contact_created` | New contact record created |
| `contact_updated` | Contact fields or child records modified |
| `contact_deleted` | Contact soft-deleted |
| `case_*` | See the "Case event payloads" table in [domain.md](domain.md) |

## Go Module Dependencies

Direct monorepo dependencies (via `replace` directives in `go.mod`):

| Module | Usage |
|--------|-------|
| `monorepo/bin-common-handler` | sockhandler, requesthandler, notifyhandler, databasehandler, utilhandler |
| `monorepo/bin-customer-manager` | Customer event model structs (for subscription deserialization) |
| `monorepo/bin-tag-manager` | Tag model structs (for tag assignment validation) |
| `monorepo/bin-conversation-manager` | Conversation model (owner field) for the owner sync |
| `monorepo/bin-timeline-manager` | Peer event models for the interaction list |

Notable third-party dependencies:

| Library | Purpose |
|---------|---------|
| `github.com/gofrs/uuid` | UUID generation and parsing |
| `github.com/Masterminds/squirrel` | SQL query builder |
| `go.uber.org/mock` | Interface mock generation for tests |
| `github.com/prometheus/client_golang` | Metrics exposure |
| `github.com/spf13/viper` + `pflag` | Configuration management |
