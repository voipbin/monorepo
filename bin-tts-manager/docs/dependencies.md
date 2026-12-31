# bin-tts-manager Dependencies

## Upstream Service Dependencies

Modules from the `go.mod` replace directives (see `go.mod` for the complete list). RPC calls go only to `bin-call-manager`, `bin-flow-manager` and the per-pod queue of another replica:

| Service | Purpose |
|---------|---------|
| `bin-common-handler` | Shared models (identity, outline), sockhandler, requesthandler, notifyhandler |
| `bin-call-manager` | External media models for streaming setup (WebSocket `MediaURI` of Asterisk) |
| `bin-agent-manager` | Agent identity |
| `bin-billing-manager` | Billing event reporting |
| `bin-campaign-manager` | Campaign context |
| `bin-ai-manager` | AI integration |
| `bin-conference-manager` | Conference context |
| `bin-conversation-manager` | Conversation context |
| `bin-contact-manager` | Contact identity |
| `bin-customer-manager` | Tenant/customer lookups |
| `bin-direct-manager` | Direct channel context |
| `bin-email-manager` | Email integration |
| `bin-flow-manager` | Flow context |
| `bin-hook-manager` | Webhook delivery |
| `bin-message-manager` | Messaging integration |
| `bin-number-manager` | Phone number context |
| `bin-outdial-manager` | Outbound dial context |
| `bin-pipecat-manager` | AI voice pipeline integration |
| `bin-queue-manager` | Queue context |
| `bin-rag-manager` | RAG/knowledge base |
| `bin-registrar-manager` | SIP registrar |
| `bin-route-manager` | Routing decisions |
| `bin-storage-manager` | File storage |
| `bin-tag-manager` | Tagging |
| `bin-talk-manager` | Chat integration |
| `bin-timeline-manager` | Event audit log |
| `bin-transcribe-manager` | Transcription |
| `bin-transfer-manager` | Call transfer |
| `bin-tts-manager` | Self-reference (shared models) |
| `bin-webhook-manager` | Webhook dispatch |

## External Service Dependencies

| Service | Purpose |
|---------|---------|
| Google Cloud TTS | Primary batch synthesis provider (ADC auth) |
| AWS Polly | Fallback batch synthesis provider (access key/secret auth) |
| ElevenLabs | Real-time streaming TTS via WebSocket |

## Infrastructure Dependencies

| Component | Purpose |
|-----------|---------|
| MySQL | TTS session persistence |
| Redis | Connected at startup; no cached value is used |
| RabbitMQ | RPC transport (shared + per-pod queues) |
| `/shared-data` volume | Audio file storage shared with Python HTTP sidecar |
| Python HTTP sidecar (port 80) | Serves generated audio files from `/shared-data` |
| Asterisk WebSocket (`chan_websocket`) | Media delivery of streaming sessions; this service dials out |

## Downstream Consumers

Consumed (queue `bin-manager.tts-manager.subscribe`): `call-manager` `call_hangup` and `confbridge_terminated`. The session end also reads the call or confbridge from `bin-call-manager` over RPC (`CallV1CallGet`, `CallV1ConfbridgeGet`). Published events are listed in [domain.md](domain.md).
