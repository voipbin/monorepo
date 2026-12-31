# bin-tag-manager Architecture

## Component Overview

`bin-tag-manager` is a lightweight CRUD microservice for managing customer-scoped tags. Tags are labels that other services (contacts, queues, agents) attach to resources for categorization and filtering. The service handles tag lifecycle operations and event-driven cascading deletes when customers are removed.

```
cmd/tag-manager/        — Daemon entry point (pflag/Viper)
cmd/tag-control/        — Admin CLI (JSON output, no RPC to the service; connects to RabbitMQ at start)
pkg/listenhandler/      — RabbitMQ RPC request router (regex URI dispatch)
pkg/subscribehandler/   — Event subscriber (customer_deleted cascading delete)
pkg/taghandler/         — Core business logic and event publishing
pkg/dbhandler/          — MySQL + Redis cache coordination
pkg/cachehandler/       — Redis cache operations for tag lookups
models/tag/             — Data structures (Tag, event types, WebhookMessage)
migrations/             — Embedded golang-migrate SQL files (service-owned schema of tag_tags)
```

## Layer Responsibilities

| Layer | Package | Responsibility |
|-------|---------|---------------|
| Entry | `cmd/tag-manager` | Configuration; applies the embedded schema migrations (`bin-common-handler/pkg/migrationhandler`) right after the database connection (before the cache and RabbitMQ), then starts ListenHandler and SubscribeHandler |
| Transport | `pkg/listenhandler` | Consumes `bin-manager.tag-manager.request`; regex-routes to taghandler |
| Events | `pkg/subscribehandler` | Consumes customer events via a pattern binding on the global topic exchange `bin-manager.event` (sole intake mechanism since VOIP-1407); cascades customer deletes |
| Business logic | `pkg/taghandler` | CRUD operations; publishes `tag_created`, `tag_updated`, `tag_deleted` events |
| Persistence | `pkg/dbhandler` | MySQL writes with soft-delete (`tm_delete`); refreshes the Redis cache |
| Cache | `pkg/cachehandler` | Redis reads for fast tag lookups |

### Soft Deletes

Active records have `tm_delete` NULL. A delete operation sets `tm_delete` to the current timestamp. List queries with the `deleted = false` filter return only the NULL rows.

## Request Routing

Requests arrive on the RabbitMQ queue `bin-manager.tag-manager.request`. The `listenhandler` dispatches by matching the URI against compiled regexes.

| Pattern | Operations |
|---------|-----------|
| `/v1/tags$` | POST (create) |
| `/v1/tags\?(.*)$` | GET (list with filters/pagination) |
| `/v1/tags/<uuid>$` | GET, PUT (update), DELETE |

Request flow:

```
RabbitMQ → listenhandler (regex dispatch)
               |
               v
           taghandler
           |         |
       dbhandler   notifyhandler
       (MySQL/     (RabbitMQ event
        Redis)      publish)

Event flow:
RabbitMQ → subscribehandler → taghandler → bulk delete
```

### Events Subscribed

SubscribeHandler (`pkg/subscribehandler/`) consumes from the queue `bin-manager.tag-manager.subscribe`. Since VOIP-1406 the queue is bound to the **global topic exchange `bin-manager.event`** with one pattern per dispatched (publisher, event-type) pair — 1 pattern total, pinned byte-for-byte by the binding golden test (`pkg/subscribehandler/binding_golden_test.go`):

| Pattern | Purpose |
|---------|---------|
| `customer-manager.customer.*.deleted` | Customer deletion — cascading bulk tag delete |

As of VOIP-1407 this topic-pattern binding is the **sole intake mechanism**; the old per-service fanout subscription (`QueueSubscribe` to `bin-manager.customer-manager.event`) has been removed from `Run()` entirely, along with the fanout-unbind step that used to follow a successful topic bind.

### Events Published

Tag state changes emit events on the global topic exchange `bin-manager.event` (see "Global topic exchange" below):

| Event | Trigger |
|-------|---------|
| `tag_created` | Successful POST |
| `tag_updated` | Successful PUT |
| `tag_deleted` | Successful DELETE or cascading customer delete |

All three carry a `*tag.Tag` payload.

### Global topic exchange (VOIP-1404 / VOIP-1405 / VOIP-1407)

Both NotifyHandler construction sites — `cmd/tag-manager/main.go` and `cmd/tag-control/main.go` —
construct their NotifyHandler with `notifyhandler.WithGlobalTopicPublish()`. **As of VOIP-1407,
this is the sole publish path** — the previous per-service fanout exchange
`bin-manager.tag-manager.event` is no longer published to, and (per the operational runbook in
`docs/reference/rabbitmq-queues-reference.md`) will eventually be deleted from the broker. Events
publish to the global topic exchange `bin-manager.event` with the routing key
`tag-manager.tag.<tag-id>.<action>`. This service's publish-side behavior change comes entirely
from `bin-common-handler/pkg/notifyhandler`'s shared library update (its own consumer-side
subscribehandler code also changed separately for VOIP-1407, see the Events Subscribed section
above). The two cmds must stay in lockstep on this option — enabling it in only one would leave
consumers with gaps depending on which process published. `PublishEvent` returns no
error: a topic publish failure is only logged.

`*tag.Tag` inherits `EventSubscriptionID()` from the embedded `commonidentity.Identity`; it returns the tag's own `id`
(VOIP-1419): a tag is an independent persistent resource addressed by its own `id`.
The golden table pinning every key is
`models/tag/routingkey_golden_test.go`; the schema is defined in monorepo
`docs/plans/2026-08-27-voip-1404-global-topic-exchange-design.md`.
