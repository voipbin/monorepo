# bin-ai-manager Dependencies

## Local Monorepo Dependencies

Local modules that the code imports directly. This is not the list of services that this service calls:

| Module | Purpose |
|--------|---------|
| `bin-common-handler` | Shared transport (sockhandler, requesthandler, notifyhandler, databasehandler, utilhandler) |
| `bin-call-manager` | Call models and RPC client for telephony operations |
| `bin-pipecat-manager` | Pipecat session models; target of per-pod routing for real-time audio |
| `bin-conversation-manager` | Conversation models for chat-type AIcall references |
| `bin-flow-manager` | Flow models; AI call sessions are triggered and managed via flow-manager actions |
| `bin-conference-manager` | Conference bridge models used by AIcall |
| `bin-contact-manager` | Contact models |
| `bin-customer-manager` | System customer IDs that ai-manager uses for its own resources (`IDAIManager`, `IDAIManagerListen`) |
| `bin-direct-manager` | Direct channel models |
| `bin-email-manager` | Email sending (via `send_email` tool) |
| `bin-message-manager` | SMS/MMS sending (via `send_message` tool) |
| `bin-queue-manager` | Queue models |
| `bin-rag-manager` | RAG (Retrieval-Augmented Generation) knowledge base |
| `bin-timeline-manager` | Timeline event models |
| `bin-transcribe-manager` | Speech transcription models |

`bin-email-manager` and `bin-rag-manager` are called through `requesthandler`; only test files import their types. The other modules in `go.mod` (`replace` lines and `// indirect` requires) are there because packages of `bin-common-handler` import their types.

## External Dependencies

| Dependency | Purpose |
|-----------|---------|
| MySQL | Persistent storage (AI configs, AIcalls, messages, summaries) |
| Redis | Cache for AI/AIcall lookups; session state |
| RabbitMQ | RPC transport and event pub/sub |
| OpenAI API | LLM calls of ai-manager itself (summaries, analysis, Builder) |
| Google Gemini API | AI audits and prompt proposals |
| Google Dialogflow API | Linked in, but no code calls it |

## RabbitMQ Queue Names

| Queue | Direction | Purpose |
|-------|-----------|---------|
| `bin-manager.ai-manager.request` | Inbound | RPC requests from other services |
| `bin-manager.event` | Outbound | AI lifecycle events |
| `bin-manager.ai-manager.subscribe` | Subscribed | Bound to exchange `bin-manager.event` for events of call, conference, conversation, pipecat and transcribe managers |
