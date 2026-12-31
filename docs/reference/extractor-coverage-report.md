# Extractor Coverage Report

**Snapshot of 2026-05-11, not updated since.** The counts and the service list do not match the current code. Run `docs/reference/extractor.sh` for current values.

**Column legend:** `routing` = inbound RPC routes; `events_sub/pub` = RabbitMQ event subscriptions/publications; `deps` = local monorepo replace directives; `config` = CLI flags; `metrics` = Prometheus metric names; `missing` = required fields the extractor could not populate (0 = fully extracted).

**Note:** Low `deps` counts for `voip-*` proxy services (1) are expected — they are tightly scoped wrappers that depend only on `bin-common-handler`. Low counts are not extractor failures.

| Service | Class | routing | events_sub | events_pub | deps | config | metrics | missing |
|---------|-------|---------|------------|------------|------|--------|---------|---------|
| bin-agent-manager | A | 15 | 3 | 4 | 29 | 8 | 9 |  |
| bin-ai-manager | A | 23 | 4 | 5 | 30 | 9 | 17 |  |
| bin-api-manager | B | 0 | 3 | 0 | 30 | 13 | 1 |  |
| bin-billing-manager | A | 13 | 6 | 0 | 30 | 10 | 10 |  |
| bin-call-manager | A | 52 | 4 | 4 | 30 | 11 | 26 |  |
| bin-campaign-manager | A | 15 | 2 | 6 | 30 | 7 | 8 |  |
| bin-common-handler | C | 0 | 0 | 0 | 30 | 0 | 7 |  |
| bin-conference-manager | A | 15 | 1 | 3 | 30 | 14 | 6 |  |
| bin-contact-manager | A | 10 | 1 | 0 | 29 | 7 | 2 |  |
| bin-conversation-manager | A | 10 | 1 | 5 | 30 | 7 | 3 |  |
| bin-customer-manager | A | 13 | 0 | 0 | 30 | 8 | 8 |  |
| bin-dbscheme-manager | D | 0 | 0 | 0 | 0 | 0 | 0 |  |
| bin-direct-manager | A | 5 | 1 | 0 | 30 | 7 | 2 |  |
| bin-email-manager | A | 4 | 0 | 3 | 29 | 9 | 1 |  |
| bin-flow-manager | A | 22 | 1 | 0 | 30 | 7 | 12 |  |
| bin-hook-manager | A2 | 0 | 0 | 0 | 30 | 7 | 0 |  |
| bin-message-manager | A | 4 | 0 | 3 | 30 | 9 | 4 |  |
| bin-number-manager | A | 8 | 2 | 2 | 30 | 12 | 6 |  |
| bin-openapi-manager | E | 0 | 0 | 0 | 0 | 0 | 0 |  |
| bin-outdial-manager | A | 11 | 0 | 3 | 30 | 7 | 1 |  |
| bin-pipecat-manager | A | 5 | 0 | 0 | 30 | 7 | 4 |  |
| bin-queue-manager | A | 21 | 3 | 0 | 30 | 7 | 6 |  |
| bin-rag-manager | A | 5 | 0 | 0 | 29 | 9 | 1 |  |
| bin-registrar-manager | A | 13 | 1 | 0 | 30 | 10 | 6 |  |
| bin-route-manager | A | 11 | 0 | 0 | 30 | 8 | 1 |  |
| bin-sentinel-manager | A2 | 0 | 0 | 0 | 30 | 3 | 1 |  |
| bin-storage-manager | A | 9 | 1 | 0 | 30 | 10 | 2 |  |
| bin-tag-manager | A | 3 | 1 | 0 | 30 | 7 | 2 |  |
| bin-talk-manager | A | 8 | 0 | 3 | 30 | 7 | 0 |  |
| bin-timeline-manager | A | 4 | 27 | 0 | 4 | 10 | 3 |  |
| bin-transcribe-manager | A | 6 | 2 | 3 | 30 | 11 | 6 |  |
| bin-transfer-manager | A | 1 | 1 | 0 | 30 | 7 | 2 |  |
| bin-tts-manager | A | 12 | 0 | 0 | 30 | 11 | 16 |  |
| bin-webhook-manager | A | 2 | 1 | 0 | 30 | 7 | 2 |  |
| voip-asterisk-proxy | A+sub | 3 | 0 | 0 | 29 | 21 | 0 |  |
| voip-kamailio-proxy | A+sub | 1 | 0 | 0 | 31 | 6 | 0 |  |
| voip-rtpengine-proxy | A+sub | 1 | 0 | 0 | 1 | 12 | 0 |  |
