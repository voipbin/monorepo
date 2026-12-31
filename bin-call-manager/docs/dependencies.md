# Dependencies: bin-call-manager

> Dependencies extracted from source by `docs/reference/extractor.sh`. Inbound callers are manually maintained.
> Regenerate: `bash docs/reference/extractor.sh bin-call-manager`

## Inbound Callers

Services that send RPC requests to this service's queue:

- `bin-api-manager` (call creation, listing, hangup, media operations)
- `bin-flow-manager` (call actions: play, talk, hold, mute, recording, confbridge)
- `bin-conference-manager`, `bin-queue-manager`, `bin-transfer-manager`, `bin-campaign-manager` (calls, groupcalls and confbridges of their own resources)
- `bin-ai-manager`, `bin-pipecat-manager`, `bin-transcribe-manager`, `bin-tts-manager`, `bin-interpret-manager` (confbridge, media and call lookup)
- `bin-message-manager`, `bin-route-manager`, `bin-timeline-manager` (outbound config, provider diagnosis and call lookup)

## Outbound RPC Targets

Local modules from the `go.mod` replace directives (see `go.mod` for the complete list). This is not the list of services that this service calls:

- `monorepo/bin-agent-manager` (local: `../bin-agent-manager`)
- `monorepo/bin-ai-manager` (local: `../bin-ai-manager`)
- `monorepo/bin-billing-manager` (local: `../bin-billing-manager`)
- `monorepo/bin-common-handler` (local: `../bin-common-handler`)
- `monorepo/bin-conference-manager` (local: `../bin-conference-manager`)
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
- `monorepo/bin-sentinel-manager` (local: `../bin-sentinel-manager`)
- `monorepo/bin-storage-manager` (local: `../bin-storage-manager`)
- `monorepo/bin-tag-manager` (local: `../bin-tag-manager`)
- `monorepo/bin-timeline-manager` (local: `../bin-timeline-manager`)
- `monorepo/bin-transcribe-manager` (local: `../bin-transcribe-manager`)
- `monorepo/bin-transfer-manager` (local: `../bin-transfer-manager`)
- `monorepo/bin-tts-manager` (local: `../bin-tts-manager`)
- `monorepo/bin-webhook-manager` (local: `../bin-webhook-manager`)

## Events Subscribed

This service consumes the queue `bin-manager.call-manager.subscribe`, bound to these exchanges (`Run` in `pkg/subscribehandler/main.go`):

- `asterisk.all.event`: Asterisk events
- `bin-manager.event`: events of customer-manager, flow-manager and sentinel-manager

## Events Published

Webhook events this service publishes (from `PublishWebhookEvent` calls in source):

- `call.EventTypeCallCreated`
- `call.EventTypeCallDeleted`
- `call.EventTypeCallHangup`
- `call.EventTypeCallUpdated`
- `call.EventTypeCallDialing`, `call.EventTypeCallRinging`, `call.EventTypeCallProgressing`, `call.EventTypeCallTerminating`, `call.EventTypeCallCanceling`
- `groupcall.EventTypeGroupcallCreated`, `groupcall.EventTypeGroupcallProgressing`, `groupcall.EventTypeGroupcallHangup`, `groupcall.EventTypeGroupcallDeleted`
- `recording.EventTypeRecordingStarted`, `recording.EventTypeRecordingFinished`

## WebhookMessage Contracts

Field-level schemas for entities this service exposes are defined in the RST docs:
→ `bin-api-manager/docsdev/source/` — do not restate field lists here.
