# bin-transfer-manager Dependencies

## Upstream Service Dependencies

Modules from the `go.mod` replace directives (see `go.mod` for the complete list). RPC calls go only to `bin-call-manager` and `bin-flow-manager`:

| Service | Purpose |
|---------|---------|
| `bin-common-handler` | Shared models (address, identity, outline), sockhandler, requesthandler |
| `bin-call-manager` | Confbridge flag management, call muting, MOH, groupcall creation and termination |
| `bin-agent-manager` | Agent identity resolution |
| `bin-billing-manager` | Billing event reporting |
| `bin-campaign-manager` | Campaign context |
| `bin-ai-manager` | AI integration |
| `bin-conference-manager` | Conference context |
| `bin-conversation-manager` | Conversation context |
| `bin-contact-manager` | Contact identity |
| `bin-customer-manager` | Tenant/customer lookups |
| `bin-direct-manager` | Direct channel context |
| `bin-email-manager` | Email integration |
| `bin-flow-manager` | Creates the temporary flow that joins the transferee to the confbridge |
| `bin-hook-manager` | Webhook delivery |
| `bin-message-manager` | Messaging integration |
| `bin-number-manager` | Phone number context |
| `bin-outdial-manager` | Outbound dial context |
| `bin-pipecat-manager` | AI voice pipeline |
| `bin-queue-manager` | Queue context |
| `bin-rag-manager` | RAG/knowledge base |
| `bin-registrar-manager` | SIP registrar |
| `bin-route-manager` | Routing decisions |
| `bin-storage-manager` | File storage |
| `bin-tag-manager` | Tagging |
| `bin-talk-manager` | Chat integration |
| `bin-timeline-manager` | Event audit log |
| `bin-transcribe-manager` | Transcription |
| `bin-transfer-manager` | Self-reference (shared models) |
| `bin-tts-manager` | TTS |
| `bin-webhook-manager` | Webhook dispatch |

## Event Queue Subscriptions

| Queue | Events Consumed |
|-------|----------------|
| `bin-manager.transfer-manager.subscribe` (bound to exchange `bin-manager.event`) | `groupcall_progressing`, `groupcall_hangup`, `call_hangup` |

## Infrastructure Dependencies

| Component | Purpose |
|-----------|---------|
| MySQL | Connected at startup; no transfer record is stored in it |
| Redis | Transfer records (24 hours), with lookups by `transferer_call_id` and `groupcall_id` |
| RabbitMQ | RPC transport + event subscription |

## Downstream Consumers

None. This service publishes no events.
