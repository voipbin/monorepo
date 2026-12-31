# bin-billing-manager — Dependencies

## Upstream Services (RPC calls made by this service)

This service calls `bin-customer-manager` (customer lookup, setting the billing account of a new customer) and, to count resources for a plan limit, `bin-agent-manager`, `bin-conference-manager`, `bin-flow-manager`, `bin-number-manager`, `bin-queue-manager` and `bin-registrar-manager`.

## Events Subscribed

As of VOIP-1407, delivery is exclusively via 14 pattern bindings on the global topic exchange `bin-manager.event` (pinned by `pkg/subscribehandler/binding_golden_test.go`); the per-service fanout subscriptions that previously served as a rollback surface have been removed entirely. See `docs/architecture.md` — Events Subscribed.

| Binding pattern | Publisher | Purpose |
|-------|-----------|---------|
| `call-manager.call.*.progressing`, `call-manager.call.*.hangup` | bin-call-manager | Start and end the billing of a call |
| `call-manager.recording.*.started`, `call-manager.recording.*.finished` | bin-call-manager | Start and end the billing of a recording |
| `message-manager.message.*.created` | bin-message-manager | Bill SMS and MMS messages |
| `email-manager.email.*.created` | bin-email-manager | Bill email sends |
| `customer-manager.customer.*.created`, `customer-manager.customer.*.deleted` | bin-customer-manager | Create and delete the billing account of the customer |
| `customer-manager.customer.*.frozen`, `customer-manager.customer.*.recovered` | bin-customer-manager | Freeze the billing accounts of the customer and make them active again |
| `number-manager.number.*.created`, `number-manager.number.*.renewed` | bin-number-manager | Bill number purchases and renewals (virtual numbers are not billed) |
| `tts-manager.speaking.*.started`, `tts-manager.speaking.*.stopped` | bin-tts-manager | Start and end the billing of a speaking session |

## Events Published

`billing_created`, `billing_updated`, `account_created` and `account_updated`, on the global topic exchange `bin-manager.event`. They are internal events, not customer webhooks.

## Local Monorepo Dependencies

Local modules from the `go.mod` replace directives (see `go.mod` for the complete list). This is not the list of services that this service calls:

| Module | Purpose |
|--------|---------|
| `monorepo/bin-common-handler` | sockhandler, requesthandler, notifyhandler, databasehandler |
| `monorepo/bin-call-manager` | Call event models consumed by subscribehandler |
| `monorepo/bin-message-manager` | Message event models consumed by subscribehandler |
| `monorepo/bin-customer-manager` | Customer event models consumed by subscribehandler |
| `monorepo/bin-number-manager` | Number event models consumed by subscribehandler |
| `monorepo/bin-tts-manager` | TTS event models consumed by subscribehandler |
| `monorepo/bin-email-manager` | Email event models consumed by subscribehandler |
| `monorepo/bin-agent-manager` | Agent models (indirect dependency) |
| `monorepo/bin-contact-manager` | Contact models (indirect dependency) |
| `monorepo/bin-talk-manager` | Talk models (indirect dependency) |
| `monorepo/bin-campaign-manager` | Campaign models (indirect dependency) |
| `monorepo/bin-ai-manager` | AI models (indirect dependency) |
| `monorepo/bin-conference-manager` | Conference models (indirect dependency) |
| `monorepo/bin-conversation-manager` | Conversation models (indirect dependency) |
| `monorepo/bin-flow-manager` | Flow models (indirect dependency) |
| `monorepo/bin-hook-manager` | Hook model of the Paddle webhook request, used by listenhandler |
| `monorepo/bin-outdial-manager` | Outdial models (indirect dependency) |
| `monorepo/bin-pipecat-manager` | Pipecat models (indirect dependency) |
| `monorepo/bin-queue-manager` | Queue models (indirect dependency) |
| `monorepo/bin-rag-manager` | RAG models (indirect dependency) |
| `monorepo/bin-registrar-manager` | Registrar models (indirect dependency) |
| `monorepo/bin-route-manager` | Route models (indirect dependency) |
| `monorepo/bin-storage-manager` | Storage models (indirect dependency) |
| `monorepo/bin-tag-manager` | Tag models (indirect dependency) |
| `monorepo/bin-timeline-manager` | Timeline models (indirect dependency) |
| `monorepo/bin-transcribe-manager` | Transcribe models (indirect dependency) |
| `monorepo/bin-transfer-manager` | Transfer models (indirect dependency) |
| `monorepo/bin-webhook-manager` | Webhook models (indirect dependency) |
| `monorepo/bin-direct-manager` | Direct models (indirect dependency) |
| `monorepo/bin-billing-manager` | Self-reference for shared billing models |

## External Dependencies

| Service | Purpose |
|---------|---------|
| MySQL | Persistent storage for accounts, billings, failed_events |
| Redis | Account lookup cache |
| RabbitMQ | RPC request queue + event subscriptions |
| Paddle | Payment gateway for subscription management and balance top-ups |

## Services That Depend on This Service

These services call billing-manager:
- `bin-api-manager` — routes billing API calls
- `bin-hook-manager`: forwards the Paddle webhooks
- `bin-schedule-manager`: sends the monthly top-up and failed event retry requests
- `bin-agent-manager`, `bin-conference-manager`, `bin-queue-manager`, `bin-registrar-manager`: check the resource limit before creating a resource
- `bin-call-manager` — validates balance before call creation and recording start
- `bin-message-manager` — validates balance before SMS and MMS send
- `bin-email-manager` — validates balance before email send
- `bin-number-manager` — validates the balance before number purchase/renewal and the resource limit before creating a virtual number
