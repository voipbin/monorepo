# bin-talk-manager Dependencies

## Upstream Service Dependencies

Modules that the code imports directly. The handlers of this service make no RPC call; only the shared notifyhandler sends webhooks to `bin-webhook-manager`:

| Service | Purpose |
|---------|---------|
| `bin-common-handler` | Shared models (identity, sock, outline), sockhandler, requesthandler, notifyhandler, databasehandler, utilhandler |

The other modules in `go.mod` (`replace` lines and `// indirect` requires) are there because packages of `bin-common-handler` import their types.

## Infrastructure Dependencies

| Component | Purpose |
|-----------|---------|
| MySQL | Primary persistence (`talk_chats`, `talk_participants`, `talk_messages`, `talk_pins`, `talk_mentions`) |
| Redis | Client created at startup, not used |
| RabbitMQ | RPC transport (request queue), events (global topic exchange) |

## Downstream Consumers

Services that consume events published by this service:

| Queue | Consumers |
|-------|-----------|
| `bin-manager.event` | `bin-timeline-manager` (stores all events for audit), `bin-push-manager` (message events) |
