# bin-timeline-manager Dependencies

## Upstream Service Dependencies

The shared module, and the services this service calls over RPC for the activeflow analysis:

| Service | Purpose |
|---------|---------|
| `bin-common-handler` | Shared models and handlers (sockhandler, requesthandler) |
| `bin-flow-manager` | Activeflow and flow of the analysis |
| `bin-call-manager` | Calls and recordings |
| `bin-conversation-manager` | Conversations and messages |
| `bin-transcribe-manager` | Transcribes and transcripts |
| `bin-ai-manager` | AI calls, and the LLM run of the analysis |

## Event Queue Subscriptions

This service consumes one durable queue, `bin-manager.timeline-manager.subscribe`, bound to these exchanges:

| Exchange | Binding | Events |
|----------|---------|--------|
| `bin-manager.event` | `#` | Every event of the services |
| `bin-manager.webhook-manager.event.topic` | `#` | Every event of webhook-manager |
| `asterisk.all.event` | fanout | Asterisk events |

## Infrastructure Dependencies

| Component | Purpose |
|-----------|---------|
| ClickHouse | Primary event storage (time-series, high-throughput inserts) |
| MySQL | Activeflow analysis store. Optional: without `DATABASE_DSN` the analysis endpoints are disabled |
| RabbitMQ | RPC transport (request queue) and event fan-in (one subscribe queue) |
| Homer API | SIP analysis and PCAP retrieval (external service). The SIP PCAP export searches the call table (`1_call`) and, when it has no packet, the default table (`1_default`, where OPTIONS is kept) |
| GCS | Google Cloud Storage bucket (for PCAP/capture archival) |

## Downstream Consumers

This service publishes no events. Its RPC API only reads the event store; the subscribe handler only writes it.
