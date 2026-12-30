# bin-tag-manager Dependencies

## Upstream Services

This service makes no RPC call to another service.

| Service | Purpose |
|---------|---------|
| `bin-customer-manager` | Source of `customer_deleted` events |

## Events Subscribed

| Queue | Event | Handler |
|-------|-------|---------|
| `bin-manager.tag-manager.subscribe` (bound to exchange `bin-manager.event`) | `customer_deleted` | Delete all tags for the customer; emit `tag_deleted` per tag |

## Events Published

| Queue | Events |
|-------|--------|
| `bin-manager.event` | `tag_created`, `tag_updated`, `tag_deleted` |

## Infrastructure Dependencies

| Dependency | Use |
|-----------|-----|
| RabbitMQ | RPC request queue and event pub/sub |
| MySQL | Durable tag records with soft-delete |
| Redis | Tag cache; refreshed on every mutation |

## Monorepo Module Dependencies

Key local imports:
- `monorepo/bin-common-handler` — sockhandler, requesthandler, notifyhandler
- `monorepo/bin-customer-manager` — customer event model for SubscribeHandler

## Reverse Dependencies

Services that use tags to categorize their own resources:
- `bin-contact-manager` — tags applied to contacts
- `bin-queue-manager` — tags applied to queues
- `bin-agent-manager` — tags applied to agents
- Any service that calls `POST /v1/tags` or reads tags via the RPC API
