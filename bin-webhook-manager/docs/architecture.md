# bin-webhook-manager Architecture

## Component Overview

`bin-webhook-manager` dispatches outbound HTTP notifications to customer-configured endpoints. It is the outbound delivery side of the webhook system; `bin-hook-manager` is the inbound receive side.

```
cmd/webhook-manager/main.go
    ├── pkg/dbhandler          (Redis cache; MySQL is connected, not used)
    ├── pkg/cachehandler       (Redis operations; incl. per-activeflow webhook cache)
    ├── pkg/listenhandler      (RabbitMQ RPC router)
    ├── pkg/subscribehandler   (event consumer from customer-manager + flow-manager)
    ├── pkg/webhookhandler     (core webhook delivery logic)
    ├── pkg/accounthandler     (customer webhook config: URI, method, signing key)
    ├── pkg/activeflowhandler  (per-activeflow webhook resolver: cache + fallback RPC)
    └── models/                (webhook, account, activeflow, event data structures)
```

**Supporting binaries:**
- `cmd/webhook-control/` — CLI for triggering webhook deliveries

## Layer Responsibilities

| Layer | Package | Responsibility |
|-------|---------|----------------|
| Transport | `pkg/listenhandler` | Receives RPC requests; routes by URI regex |
| Transport | `pkg/subscribehandler` | Consumes customer-manager events (cache invalidation) and flow-manager activeflow events (per-activeflow webhook cache) |
| Transport | notifyhandler (bin-common-handler) | Publishes each webhook event (a `type` like `call_hangup`, and `data` with a `customer_id` or `owner_id`), with its own type, to `bin-manager.webhook-manager.event.topic` |
| Domain | `pkg/webhookhandler` | Webhook delivery — resolves destination, dispatches HTTP, publishes event |
| Domain | `pkg/accounthandler` | Retrieves and caches customer webhook config (URI, method, signing key) from customer-manager |
| Domain | `pkg/activeflowhandler` | Resolves the optional per-activeflow webhook destination: Redis cache lookup, single-flight `FlowV1ActiveflowGet` fallback on miss, monotonic cache backfill |
| Data | `pkg/dbhandler` | Customer webhook config in Redis (MySQL is connected, but no record is stored) |
| Data | `pkg/cachehandler` | Redis cache for account webhook config and per-activeflow webhook (positive/negative tombstone, atomic monotonic writes) |

## Request Routing

ListenHandler routes over `bin-manager.webhook-manager.request`:

| Pattern | Purpose |
|---------|---------|
| `POST /v1/webhooks` | Resolve customer's saved URI/method config and dispatch webhook |
| `POST /v1/webhook_destinations` | Dispatch to a caller-specified URI/method override |

The request queue is consumed by `listenhandler.ConsumerWorkers` workers per instance.

## Event Subscriptions

SubscribeHandler consumes from the global topic exchange `bin-manager.event` (VOIP-1406):
the subscribe queue is bound with one pattern per handled event pair
(`pkg/subscribehandler` `topicPatterns`, pinned byte-for-byte by
`pkg/subscribehandler/binding_golden_test.go`):

| Binding pattern | Event | Action |
|-----------------|-------|--------|
| `customer-manager.customer.*.created` | `customer_created` | Delete the customer's `pkg/accounthandler` Redis cache entry, so the next dispatch reads the current URI, method and signing key from `bin-customer-manager`. Only the customer id is read from the event |
| `customer-manager.customer.*.updated` | `customer_updated` | Delete the customer's `pkg/accounthandler` Redis cache entry, so the next dispatch reads the current URI, method and signing key from `bin-customer-manager`. Only the customer id is read from the event |
| `flow-manager.activeflow.*.created` | `activeflow_created` | Pre-populate the per-activeflow webhook cache from the event payload (Option A: the event carries `webhook_uri` / `webhook_method`): a POSITIVE entry when `webhook_uri` is set, a NEGATIVE entry when empty, using the event timestamp as the monotonic Tm. The fallback path remains the lazy/miss safety net |
| `flow-manager.activeflow.*.updated` | `activeflow_updated` | Same per-activeflow cache pre-population as `activeflow_created` |
| `flow-manager.activeflow.*.deleted` | `activeflow_deleted` | Write a negative tombstone (carrying `tm_delete`) to the per-activeflow webhook cache so a deleted destination is not resurrected |

As of VOIP-1407, this topic-pattern binding is the **sole intake mechanism** — the old
per-service fanout `QueueSubscribe` calls (to `bin-manager.customer-manager.event` and
`bin-manager.flow-manager.event`) and the fanout-unbind step that used to follow a
successful topic bind have both been removed. A declare or bind failure is now fatal;
there is no fanout fallback left to degrade to.

## Events Published

Exchange: `bin-manager.webhook-manager.event.topic`

| Event | Trigger |
|-------|---------|
| The type of the webhook event (for example `call_hangup`) | A webhook whose data is such an event, with a `customer_id` or `owner_id` in its `data`, is sent (both send modes) |

### Conversation message routing keys

`conversation_message_created/updated/deleted` payloads carry no owner. For these events `publishRoutingKeyedEvent` looks up the conversation (`ConversationV1ConversationGet`, bounded by the RPC timeout) and, when the conversation belongs to the same customer and is owned by an agent, also publishes the `agent_id.<owner>.conversation.<event>.<message id>` key and injects `owner_type` and `owner_id` into the payload sent on the topic exchange (the same payload for every key of the event). Otherwise (lookup failure, other customer, no owner, owner not an agent) only the customer key is published with the original payload. The customer HTTP webhook body is never changed.

### Event id

When an event is published under two or more routing keys (customer, owner, chat participants), `publishRoutingKeyedEvent` generates one id and publishes every message with it through `PublishEventWithRoutingKeyAndEventID`. The id is on the `sock.Event` envelope only; the payload and the customer HTTP body are unchanged. A single-key event has no id. api-manager uses the id to deliver the event once per WebSocket connection.

## Request Flow

```
RabbitMQ RPC request
    → listenhandler (regex route)
    → webhookhandler.SendWebhookToCustomer() or SendWebhookToURI()
        → accounthandler.Get()  (Redis cache → customer-manager)
        → HTTP delivery to customer endpoint
        → publish the event to bin-manager.webhook-manager.event.topic
          (only a `type` like `call_hangup` and `data` with a `customer_id` or `owner_id`)
```
