# Dependencies: bin-flow-manager

> Dependencies extracted from source by `docs/reference/extractor.sh`. Inbound callers are manually maintained.
> Regenerate: `bash docs/reference/extractor.sh bin-flow-manager`

## Inbound Callers

Services that send RPC requests to this service's queue:

- `bin-api-manager` (flow CRUD, activeflow management)
- `bin-call-manager` (creating and stopping activeflows during call lifecycle)
- `bin-queue-manager` (forward action id, `service_stop`, `service_exit`)
- `bin-ai-manager`, `bin-billing-manager`, `bin-campaign-manager`, `bin-conversation-manager`, `bin-route-manager`, `bin-timeline-manager`, `bin-transcribe-manager`, `bin-transfer-manager`, `bin-tts-manager`, `bin-webhook-manager` (flows, activeflows or variables)

## Outbound RPC Targets

Local modules from the `go.mod` replace directives (see `go.mod` for the complete list). This is not the list of services that this service calls:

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

The `go.mod` replace of `monorepo/bin-sentinel-manager` is for tests only: `pkg/activeflowhandler/queue_cross_test.go` runs the real call-manager call handler, which imports it. flow-manager's own code does not call sentinel-manager.

## Events Subscribed

This service consumes the queue `bin-manager.flow-manager.subscribe`, bound to these exchanges (`Run` in `pkg/subscribehandler/main.go`):

- `bin-manager.event`: events of customer-manager

## Events Published

Webhook events this service publishes: `activeflow_created`, `activeflow_updated`, `activeflow_deleted`. Internal events: `flow_created`, `flow_updated`, `flow_deleted`.

## WebhookMessage Contracts

Field-level schemas for entities this service exposes are defined in the RST docs:
→ `bin-api-manager/docsdev/source/` — do not restate field lists here.
