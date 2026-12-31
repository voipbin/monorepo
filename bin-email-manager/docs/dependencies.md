# bin-email-manager — Dependencies

## Events Subscribed

This service has **no SubscribeHandler** and subscribes to no external events. Provider delivery status is received via inbound `POST /v1/hooks` webhooks.

## Events Published

| Exchange | Event Type | Trigger |
|----------|-----------|---------|
| `bin-manager.event` | `email.EventTypeCreated` | Email record created |
| `bin-manager.event` | `email.EventTypeDeleted` | Email soft-deleted |
| `bin-manager.event` | `email.EventTypeUpdated` | Email status updated |

## Outbound RPC Calls (made during request processing)

| Target Service | When | Purpose |
|----------------|------|---------|
| `bin-customer-manager` | Before email send | Read the identity verification status of the customer |
| `bin-billing-manager` | Before email send | Validate customer has sufficient balance |
| `bin-storage-manager` | In `Create` and when the email is sent (if attachments present) | Check the owner, state and size of each attachment (`StorageV1FileGet` for a file, `StorageV1FileList` with the customer id for a recording) and fetch the download URL (`StorageV1FileDownloadURIRefresh`, `StorageV1RecordingGet`) |

## Local Monorepo Dependencies

Local modules from the `go.mod` replace directives (see `go.mod` for the complete list). This is not the list of services that this service calls:

| Module | Purpose |
|--------|---------|
| `monorepo/bin-common-handler` | sockhandler, requesthandler, notifyhandler, databasehandler |
| `monorepo/bin-storage-manager` | File and BucketFile models for attachment checks and resolution |
| `monorepo/bin-billing-manager` | Billing reference type for the balance check |
| `monorepo/bin-agent-manager` | Agent models (indirect dependency) |
| `monorepo/bin-call-manager` | Call models (indirect dependency) |
| `monorepo/bin-direct-manager` | Direct models (indirect dependency) |
| `monorepo/bin-contact-manager` | Contact models (indirect dependency) |
| `monorepo/bin-talk-manager` | Talk models (indirect dependency) |
| `monorepo/bin-campaign-manager` | Campaign models (indirect dependency) |
| `monorepo/bin-ai-manager` | AI models (indirect dependency) |
| `monorepo/bin-conference-manager` | Conference models (indirect dependency) |
| `monorepo/bin-conversation-manager` | Conversation models (indirect dependency) |
| `monorepo/bin-customer-manager` | Customer model (identity verification status) and the internal system customer ids |
| `monorepo/bin-flow-manager` | Flow models (indirect dependency) |
| `monorepo/bin-hook-manager` | Hook models; hooks proxied through bin-hook-manager |
| `monorepo/bin-message-manager` | Message models (indirect dependency) |
| `monorepo/bin-number-manager` | Number models (indirect dependency) |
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
| MySQL | Persistent storage for email records |
| Redis | Email lookup cache |
| RabbitMQ | RPC request queue + event publishing |
| Mailgun API | Primary email delivery provider |
| SendGrid API | Secondary email delivery provider (failover) |

## Services That Depend on This Service

- `bin-billing-manager` — subscribes to `email.EventTypeCreated` to charge accounts for email sends
- `bin-api-manager` — routes email management API calls
- `bin-hook-manager` — forwards provider delivery webhook events to `POST /v1/hooks`
