# bin-message-manager — Dependencies

## Events Subscribed

This service has **no SubscribeHandler** and subscribes to no external events. Provider delivery status is received via inbound `POST /v1/hooks` webhooks.

## Events Published

| Exchange | Event Type | Trigger |
|----------|-----------|---------|
| `bin-manager.event` | `message.EventTypeMessageCreated` | Message created |
| `bin-manager.event` | `message.EventTypeMessageDeleted` | Message soft-deleted |
| `bin-manager.event` | `message.EventTypeMessageUpdated` | Message or target status updated |

## Outbound RPC Calls (made during request processing)

| Target Service | When | Purpose |
|----------------|------|---------|
| `bin-customer-manager` | Before SMS or MMS send | Read the identity verification status of the customer |
| `bin-billing-manager` | Before SMS or MMS send | Validate customer has sufficient balance |
| `bin-number-manager` | Before SMS or MMS send | List the customer's numbers to check that the source (or the default outgoing source number) is a normal, active number of the customer |
| `bin-call-manager` | Before SMS or MMS send, once per request (skipped only for an internal system customer that gives a source) | Read the customer's outbound config: `destination_whitelist` for the destination check and `default_outgoing_source_number_id` for a request without a source |
| `bin-storage-manager` | Before MMS send | Read the media files (owner, type, size) and request a fresh signed download URL for each |
| `bin-storage-manager` | After an inbound MMS is created | Create a storage file from the downloaded bytes (`POST /v1/files/content`) for each attachment |

## Local Monorepo Dependencies

Local modules from the `go.mod` replace directives (see `go.mod` for the complete list). This is not the list of services that this service calls:

| Module | Purpose |
|--------|---------|
| `monorepo/bin-common-handler` | sockhandler, requesthandler, notifyhandler, databasehandler |
| `monorepo/bin-billing-manager` | Billing RPC for balance validation before send |
| `monorepo/bin-storage-manager` | File model (media validation) |
| `monorepo/bin-number-manager` | Phone number models (source ownership check) |
| `monorepo/bin-hook-manager` | Webhook models; hooks proxied through bin-hook-manager |
| `monorepo/bin-agent-manager` | Agent models (indirect dependency) |
| `monorepo/bin-call-manager` | Outbound config model (default outgoing source number) |
| `monorepo/bin-direct-manager` | Direct models (indirect dependency) |
| `monorepo/bin-contact-manager` | Contact models (indirect dependency) |
| `monorepo/bin-talk-manager` | Talk models (indirect dependency) |
| `monorepo/bin-campaign-manager` | Campaign models (indirect dependency) |
| `monorepo/bin-ai-manager` | AI models (indirect dependency) |
| `monorepo/bin-conference-manager` | Conference models (indirect dependency) |
| `monorepo/bin-conversation-manager` | Conversation models (indirect dependency) |
| `monorepo/bin-customer-manager` | Customer model (identity verification status) and the internal system customer ids |
| `monorepo/bin-email-manager` | Email models (indirect dependency) |
| `monorepo/bin-flow-manager` | Flow models (indirect dependency) |
| `monorepo/bin-message-manager` | Self-reference for shared message models |
| `monorepo/bin-outdial-manager` | Outdial models (indirect dependency) |
| `monorepo/bin-pipecat-manager` | Pipecat models (indirect dependency) |
| `monorepo/bin-queue-manager` | Queue models (indirect dependency) |
| `monorepo/bin-rag-manager` | RAG models (indirect dependency) |
| `monorepo/bin-registrar-manager` | Registrar models (indirect dependency) |
| `monorepo/bin-route-manager` | Route models (indirect dependency) |
| `monorepo/bin-tag-manager` | Tag models (indirect dependency) |
| `monorepo/bin-timeline-manager` | Timeline models (indirect dependency) |
| `monorepo/bin-transcribe-manager` | Transcribe models (indirect dependency) |
| `monorepo/bin-transfer-manager` | Transfer models (indirect dependency) |
| `monorepo/bin-tts-manager` | TTS models (indirect dependency) |
| `monorepo/bin-webhook-manager` | Webhook models (indirect dependency) |

## External Dependencies

| Service | Purpose |
|---------|---------|
| MySQL | Persistent storage for messages and targets |
| Redis | Message lookup cache |
| RabbitMQ | RPC request queue + event publishing |
| MessageBird API | SMS and MMS gateway |
| Telnyx API | SMS and MMS gateway |
| Twilio API | SMS and MMS gateway (used for the numbers that Twilio owns, when its credentials are set) |
| `github.com/dongri/phonenumber` (library) | Country of a destination number for the whitelist check, the same call as bin-call-manager |

## Services That Depend on This Service

- `bin-billing-manager` — subscribes to `message.EventTypeMessageCreated` to charge accounts for SMS
- `bin-api-manager` — routes message API calls
- `bin-hook-manager` — forwards provider delivery webhook events to `POST /v1/hooks`
