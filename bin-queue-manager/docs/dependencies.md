# Dependencies: bin-queue-manager

> Dependencies extracted from source by `docs/reference/extractor.sh`. Inbound callers are manually maintained.
> Regenerate: `bash docs/reference/extractor.sh bin-queue-manager`

## Inbound Callers

Services that send RPC requests to this service's queue:

- `bin-api-manager` (queue CRUD, queuecall management)
- `bin-flow-manager` (queue action dispatch from call flows)
- `bin-call-manager` (health-check and kick via service type routing)

## Outbound RPC Targets

Services this service calls directly (from `go.mod` replace directives):

- `monorepo/bin-agent-manager` (local: `../bin-agent-manager`)
- `monorepo/bin-ai-manager` (local: `../bin-ai-manager`)
- `monorepo/bin-billing-manager` (local: `../bin-billing-manager`)
- `monorepo/bin-call-manager` (local: `../bin-call-manager`)
- `monorepo/bin-campaign-manager` (local: `../bin-campaign-manager`)
- `monorepo/bin-common-handler` (local: `../bin-common-handler`)
- `monorepo/bin-conference-manager` (local: `../bin-conference-manager`)
- `monorepo/bin-contact-manager` (local: `../bin-contact-manager`)
- `monorepo/bin-conversation-manager` (local: `../bin-conversation-manager`)
- `monorepo/bin-customer-manager` (local: `../bin-customer-manager`)
- `monorepo/bin-direct-manager` (local: `../bin-direct-manager`)
- `monorepo/bin-email-manager` (local: `../bin-email-manager`)
- `monorepo/bin-flow-manager` (local: `../bin-flow-manager`)
- `monorepo/bin-hook-manager` (local: `../bin-hook-manager`)
- `monorepo/bin-message-manager` (local: `../bin-message-manager`)
- `monorepo/bin-number-manager` (local: `../bin-number-manager`)
- `monorepo/bin-outdial-manager` (local: `../bin-outdial-manager`)
- `monorepo/bin-pipecat-manager` (local: `../bin-pipecat-manager`)
- `monorepo/bin-push-manager` (local: `../bin-push-manager`)
- `monorepo/bin-queue-manager` (local: `../bin-queue-manager`)
- `monorepo/bin-rag-manager` (local: `../bin-rag-manager`)
- `monorepo/bin-registrar-manager` (local: `../bin-registrar-manager`)
- `monorepo/bin-route-manager` (local: `../bin-route-manager`)
- `monorepo/bin-storage-manager` (local: `../bin-storage-manager`)
- `monorepo/bin-tag-manager` (local: `../bin-tag-manager`)
- `monorepo/bin-talk-manager` (local: `../bin-talk-manager`)
- `monorepo/bin-timeline-manager` (local: `../bin-timeline-manager`)
- `monorepo/bin-transcribe-manager` (local: `../bin-transcribe-manager`)
- `monorepo/bin-transfer-manager` (local: `../bin-transfer-manager`)
- `monorepo/bin-tts-manager` (local: `../bin-tts-manager`)
- `monorepo/bin-webhook-manager` (local: `../bin-webhook-manager`)

## RPCs Used by the Agent Assignment

- `bin-call-manager`: confbridge get/delete, groupcall get/hangup, call get/hangup, call create
- `bin-flow-manager`: activeflow get, forward action id, `service_exit`, `service_stop`
- `bin-agent-manager`: agent list, reserve, release

## Events Subscribed

As of VOIP-1407 this service consumes via pattern bindings on the global topic exchange
`bin-manager.event`, not per-service fanout queues (see `pkg/subscribehandler/main.go`'s
`topicPatterns` and `docs/architecture.md`'s Event Subscriptions section for the exact,
byte-for-byte-pinned bind set):

- `call-manager.call.*.hangup`
- `call-manager.confbridge.*.joined` / `call-manager.confbridge.*.leaved`
- `call-manager.groupcall.*.hangup`
- `agent-manager.agent.*.status_updated`
- `customer-manager.customer.*.deleted` (VOIP-1422)

## Events Published

Webhook events this service publishes: none (queue-manager does not publish domain events; state changes are communicated via RPC responses and agent/call event subscriptions).

## WebhookMessage Contracts

Field-level schemas for entities this service exposes are defined in the RST docs:
→ `bin-api-manager/docsdev/source/` — do not restate field lists here.
