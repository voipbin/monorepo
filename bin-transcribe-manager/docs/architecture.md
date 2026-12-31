# bin-transcribe-manager Architecture

## Component Overview

`bin-transcribe-manager` provides real-time speech-to-text transcription for VoIP calls and conferences. It integrates with Google Cloud Speech-to-Text and AWS Transcribe, maintains per-pod in-memory streaming sessions, and uses per-pod RabbitMQ queue routing to direct session-specific RPCs to the owning replica.

```
cmd/transcribe-manager/main.go
    ├── MySQL connection (pkg/dbhandler)
    ├── Redis cache connection
    ├── RabbitMQ connection (sockhandler)
    ├── runListen()            → pkg/listenhandler (shared + per-pod queues)
    ├── runSubscribe()         → pkg/subscribehandler
    ├── runStreaming()         → pkg/streaminghandler (no-op; Start dials the WebSocket)
    └── Prometheus metrics endpoint (:2112)
```

Key packages:

| Package | Role |
|---------|------|
| `pkg/listenhandler` | RabbitMQ RPC routing (shared queue + per-pod queue) |
| `pkg/subscribehandler` | Consumes call-manager and customer-manager events for cleanup via pattern bindings on the global topic exchange `bin-manager.event` — the sole intake mechanism since VOIP-1407 removed the old per-service fanout subscriptions |
| `pkg/streaminghandler` | WebSocket connections to Asterisk; in-memory session map |
| `pkg/transcribehandler` | Core business logic — session creation, status transitions |
| `pkg/dbhandler` | MySQL + Redis persistence |
| `bin-common-handler/pkg/notifyhandler` | Publishes events to the global topic exchange `bin-manager.event`; as of VOIP-1407 this is the sole publish path (the fanout exchange `bin-manager.transcribe-manager.event` is no longer published to) |
| `models/transcribe` | Transcribe session struct, status enum |
| `internal/config` | Cobra + Viper configuration (singleton pattern) |
| `internal/transcribeconfig` | Resolves the AWS credential for each streaming start from `AWS_ACCESS_KEY` and `AWS_SECRET_KEY` (environment only, via `bin-common-handler/pkg/envsecret`); the two variables are used only together; `LogStates` logs their states at start. Nothing is stored in the database |
| `internal/configkeys` | The declared config keys (`aws.access_key`, `aws.secret_key`) |

## Layer Responsibilities

```
listenhandler        — deserializes RPC, routes by URI+method regex
subscribehandler     — call_hangup, confbridge_terminated → finalize session; customer_deleted → cascade cleanup
    │
    └─ transcribehandler — creates sessions, drives status transitions
            │
            ├─ dbhandler       — MySQL (sessions, transcripts) + Redis cache
            ├─ streaminghandler — in-memory session map (mutex-protected)
            └─ notifyhandler   — publishes events on state changes
```

Both `cmd/transcribe-manager` and `cmd/transcribe-control` construct their NotifyHandler with `notifyhandler.WithGlobalTopicPublish()`. **As of VOIP-1407, this is the sole publish path** — the previous per-service fanout exchange `bin-manager.transcribe-manager.event` is no longer published to, and (per the operational runbook in `docs/reference/rabbitmq-queues-reference.md`) will eventually be deleted from the broker. Events publish to the global topic exchange `bin-manager.event` with the routing key `transcribe-manager.<resource>.<transcribe-id>.<action>`. This service's publish-side behavior change comes entirely from `bin-common-handler/pkg/notifyhandler`'s shared library update (its own consumer-side subscribehandler code also changed separately for VOIP-1407, see the Event Subscriptions section below). The two cmds must stay in lockstep on this option — enabling it in only one would leave consumers with gaps depending on which process published. `PublishEvent` returns no error: a topic publish failure is only logged. See [docs/domain.md](domain.md) for the per-event routing keys and `docs/plans/` (monorepo `docs/plans/2026-08-27-voip-1404-global-topic-exchange-design.md`) for the schema.

## Event Subscriptions

SubscribeHandler (`pkg/subscribehandler/`) consumes from the queue `bin-manager.transcribe-manager.subscribe`. Since VOIP-1406 the queue is bound to the **global topic exchange `bin-manager.event`** with one pattern per dispatched (publisher, event-type) pair — 3 patterns total, pinned byte-for-byte by the binding golden test (`pkg/subscribehandler/binding_golden_test.go`):

| Pattern | Purpose |
|---------|---------|
| `call-manager.call.*.hangup` | Call hangup — finalize the transcription session |
| `call-manager.confbridge.*.terminated` | Confbridge terminated — finalize the conference transcription session |
| `customer-manager.customer.*.deleted` | Customer deleted — cascade cleanup of the customer's transcribes |

As of VOIP-1407, this topic-pattern binding is the **sole intake mechanism** — the old per-service fanout `QueueSubscribe` calls (to `bin-manager.call-manager.event` and `bin-manager.customer-manager.event`) and the fanout-unbind step that used to follow a successful topic bind have both been removed. A declare or bind failure is now fatal; there is no fanout fallback left to degrade to.

## Request Routing

This service uses two queues simultaneously:

**Shared queue** `bin-manager.transcribe-manager.request` — requests that any replica can handle:

| Method | URI Pattern | Handler |
|--------|-------------|---------|
| POST | `/v1/transcribes` | `processV1TranscribesPost` — start a transcription session |
| GET | `/v1/transcribes?` | `processV1TranscribesGet` — list transcription sessions |
| GET | `/v1/transcribes/{uuid}` | `processV1TranscribesIDGet` — get session by ID |
| DELETE | `/v1/transcribes/{uuid}` | `processV1TranscribesIDDelete`: delete a session |
| GET | `/v1/transcripts?` | `processV1TranscriptsGet` — list transcript segments |

**Per-pod queue** `bin-manager.transcribe-manager-<host_id>.request` — must reach the replica owning the session:

| Method | URI Pattern | Handler |
|--------|-------------|---------|
| POST | `/v1/transcribes/{uuid}/health-check` | Session liveness check |
| POST | `/v1/transcribes/{uuid}/stop` | Stop active streaming session |

**Reference types:** `Start` accepts `recording`, `call`, `confbridge` and `call_join`; any other value is `unsupported reference type`. `call_join` is internal (started by interpret-manager for the in direction of an interpretation, not reachable from the public API). Its `reference_id` is a call id and it is handled like `call` for the validity check (the call must be alive), `Stop` and `health-check`. It accepts the direction `in` only: any other value (including an empty or invalid one, which is not normalized to `both`) is rejected before a streaming is started. The streaming handler passes the reference type to call-manager as the external media reference type, which spies on the join channel of the call.

The `host_id` is a random UUID (`uuid.Must(uuid.NewV4())`) generated fresh in `cmd/transcribe-manager/main.go` each time the process starts — it is not `POD_IP` or the container hostname. It is stored on the session record so callers can route per-pod RPCs using this value, but it changes on every process restart.

See [docs/patterns/per-pod-queues.md](../../docs/patterns/per-pod-queues.md) for the general per-pod queue pattern (naming convention, volatile queue declaration). That doc's example identity source is `POD_IP`; this service instead uses a process-lifetime random UUID as its identity source.
