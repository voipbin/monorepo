# bin-message-manager — Architecture

## Component Overview

`bin-message-manager` is a Class A Standard Go RPC Manager that handles SMS messaging through external providers (Telnyx, MessageBird, Twilio). It manages message creation, asynchronous delivery, per-target status tracking, and inbound provider webhooks for delivery updates.

```
cmd/message-manager/main.go
    ├── pkg/cachehandler      (Redis — message lookups)
    ├── pkg/dbhandler         (MySQL via Squirrel query builder)
    ├── pkg/requestexternal   (HTTP clients for Telnyx/MessageBird/Twilio APIs)
    ├── pkg/messagehandler    (Business logic — send, get, delete, hook)
    └── pkg/listenhandler     (RabbitMQ RPC — messages & hooks API)
```

Supporting binary:
- `cmd/message-control/` — CLI for direct DB/cache operations, bypasses RabbitMQ RPC. Its `migrate` command (status, up, down, force) opens only the database.
- `migrations/` — embedded schema migration files; `cmd/message-manager` applies them right after the database connection, before the cache and RabbitMQ.

**No SubscribeHandler.** Provider delivery status is received via inbound `POST /v1/hooks` webhooks forwarded through `bin-hook-manager`.

## Layer Responsibilities

| Layer | Package | Responsibility |
|-------|---------|---------------|
| Entry | `cmd/message-manager` | Cobra + Viper config, dependency wiring, daemon start |
| Listen | `pkg/listenhandler` | RabbitMQ RPC routing; dispatches to messagehandler |
| Business | `pkg/messagehandler` | Message CRUD, billing validation, provider dispatch, webhook processing |
| Provider | `pkg/messagehandler/provider_telnyx.go` | Telnyx SMS API send per target |
| Provider | `pkg/messagehandler/provider_messagebird.go` | MessageBird SMS API send, one request for all targets |
| Provider | `pkg/messagehandler/provider_twilio.go` | Twilio SMS and MMS API send per target (used only when the credentials are set) |
| Order | `pkg/messagehandler/order.go` | The order of the providers of one message (the provider that owns the source number first) and the MMS rule of each provider |
| External | `pkg/requestexternal` | HTTP client wrapper for provider APIs. The provider tokens are supplied by a function that is called for every request (nothing is cached) |
| Config | `internal/messageconfig`, `internal/configkeys` | Provider tokens read from `MESSAGEBIRD_API_KEY`, `TELNYX_API_KEY`, `TWILIO_ACCOUNT_SID` and `TWILIO_AUTH_TOKEN`, and the Twilio callback URL from `TWILIO_STATUS_CALLBACK_URL` (environment only, via `bin-common-handler/pkg/envsecret`); `messageconfig.MessagebirdToken`, `TelnyxToken` and `Twilio` return the supplier functions, `LogStates` logs the variable states at start. |
| Data | `pkg/dbhandler` | Squirrel SQL builder queries for messages and targets |
| Cache | `pkg/cachehandler` | Redis caching for message lookups |
| Models | `models/message` | Message, Type, Direction, ProviderName, Status |
| Models | `models/target` | Target (recipient) with delivery status |
| Models | `models/telnyx` | Telnyx webhook payload models |
| Models | `models/twilio` | Twilio message response model |
| Models | `models/messagebird` | MessageBird API response models |

## Event Publishing

Both `cmd/message-manager` and `cmd/message-control` construct their NotifyHandler with `notifyhandler.WithGlobalTopicPublish()`, so every event is published to the global topic exchange `bin-manager.event` with the routing key `message-manager.message.<message-id>.<action>`. **As of VOIP-1407, this is the sole publish path** — the previous per-service fanout exchange `bin-manager.message-manager.event` is no longer published to, and (per the operational runbook in `docs/reference/rabbitmq-queues-reference.md`) will eventually be deleted from the broker. No code in this service changed for VOIP-1407; the behavior change (dual publish → topic-only) comes entirely from `bin-common-handler/pkg/notifyhandler`'s shared library update. The two cmds must stay in lockstep on this option — enabling it in only one would leave consumers with gaps depending on which process published. A topic publish failure is logged (`Could not publish the call event`); the caller gets no error, because `PublishEvent` returns nothing.

The third routing-key segment is the *subscription address* — the id consumers bind to. `message.Message` uses the `EventSubscriptionID` of the embedded `commonidentity.Identity`: unlike the same-named stream-fragment types in ai/conversation/talk/webchat/tts, this service's `Message` is the SMS resource itself, so its own id is the address. `models/message/routingkey_golden_test.go` pins the exact key of every published event type (`message_created`, `message_updated`, `message_deleted`). See the monorepo `docs/plans/2026-08-27-voip-1404-global-topic-exchange-design.md` for the schema and `docs/plans/2026-08-27-voip-1405-topic-publisher-rollout-design.md` §2.4 for the address mapping.

## Request Routing

The `listenhandler` consumes from queue `bin-manager.message-manager.request` and dispatches by regex-matching the request URI:

| Method | URI Pattern | Handler |
|--------|------------|---------|
| POST | `/v1/messages` | Send a text as an SMS, or as an MMS when it is longer than one segment (balance check → create → async dispatch to provider) |
| POST | `/v1/messages/mms` | Send a message with medias (media check → balance check → signed URL refresh → create → async dispatch, the provider that owns the source number first and the other providers for the targets that it refused) |
| POST | `/v1/messages/redacted` | Internal send with a redacted text: the same flow as `POST /v1/messages`, but the stored, published and returned text is the placeholder `[redacted]` and the request is never logged (the provider receives the real text) |
| GET | `/v1/messages?` | List messages (pagination) |
| GET | `/v1/messages/{uuid}` | Get message details |
| DELETE | `/v1/messages/{uuid}` | Delete message |
| POST | `/v1/hooks` | Process provider webhook (a Telnyx `message.sent` or `message.finalized` receipt updates the target found by the provider reference id and is answered with 500 only when it must be delivered again; `message.received` creates an inbound message; a Twilio status callback (URI ending in `/twilio`) is verified with the Twilio signature first and answered with 401 when it is refused; for an inbound MMS the attachments are stored by a background ingest after the message is created) |
