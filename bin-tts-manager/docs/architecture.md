# bin-tts-manager Architecture

## Component Overview

`bin-tts-manager` provides text-to-speech synthesis in two modes: batch (pre-recorded file generation) and real-time streaming (live audio sent to Asterisk over a WebSocket). The stack has two containers — a Go service and a Python HTTP sidecar share a `/shared-data` volume.

```
Stack: bin-tts-manager
├── Container: tts-manager (Go)
│   ├── RabbitMQ listener (pkg/listenhandler)
│   ├── Event consumer (pkg/subscribehandler)
│   ├── WebSocket client to Asterisk (pkg/streaminghandler)
│   └── Prometheus metrics :2112
└── Container: tts-manager-http (Python)
    └── HTTP file server :80  →  /shared-data
```

Key packages:

| Package | Role |
|---------|------|
| `pkg/listenhandler` | RabbitMQ RPC routing (batch + streaming control) |
| `pkg/subscribehandler` | Consumes `call_hangup` and `confbridge_terminated` and ends the speaking sessions of the reference |
| `pkg/speakinghandler` | Speaking session lifecycle |
| `pkg/ttshandler` | Batch TTS creation — synthesize and store |
| `pkg/streaminghandler` | Real-time session management: provider stream to Asterisk WebSocket |
| `pkg/audiohandler` | Multi-provider TTS synthesis (GCP Cloud TTS, AWS Polly) |
| `pkg/buckethandler` | Local file storage for generated audio in `/shared-data` |
| `pkg/cachehandler` | Redis client; its streaming cache is not used |
| `pkg/dbhandler` | MySQL persistence |
| `internal/configkeys`, `internal/ttsconfig` | The provider keys come from `AWS_ACCESS_KEY`, `AWS_SECRET_KEY` and `ELEVENLABS_API_KEY` (environment only, via `bin-common-handler/pkg/envsecret`). `ttsconfig.AWSCredentials()` and `ttsconfig.ElevenlabsKey()` return functions that read the variables when they are called (nothing is cached); `audiohandler` and `streaminghandler` call them per request; `LogStates` logs the variable states at start. Nothing is stored in the database. The Polly client built from the last key pair is reused while the pair is unchanged |
| `migrations` | Embedded golang-migrate SQL files (service-owned schema of `tts_manager_speaking` and of `tts_configs` and `tts_config_histories`, which the code no longer reads or writes); applied by `cmd/tts-manager` through `bin-common-handler/pkg/migrationhandler` right after the database connection, before the cache and RabbitMQ; `tts-control migrate` is the recovery tool |
| `models/tts` | Batch TTS structs |
| `models/streaming` | Streaming session structs |
| `pkg/notifyhandler` (shared) | Publishes events to the global topic exchange `bin-manager.event` — topic-only since VOIP-1407 removed fanout publishing |

`cmd/tts-manager` constructs its NotifyHandler with `notifyhandler.WithGlobalTopicPublish()` (unchanged code, in place since VOIP-1405). Through VOIP-1406 this dual-published every event (once to the per-service fanout exchange `bin-manager.tts-manager.event`, once to the global topic exchange `bin-manager.event`); as of VOIP-1407, `WithGlobalTopicPublish()` means topic-only — fanout publishing has been removed from `bin-common-handler/pkg/notifyhandler` entirely, so `cmd/tts-manager` now publishes solely to the global topic exchange `bin-manager.event` with the routing key `tts-manager.<resource>.<subscription-id>.<action>`. `PublishEvent` returns no error: a topic publish failure is only logged. (Separately, VOIP-1407 also drops the now-unused `notifyHandler` argument from `ttshandler.NewTTSHandler(...)` — `pkg/ttshandler` never called any publish method on it, so this is dead-parameter cleanup, not a publish-side behavior change.)

`cmd/tts-control` previously constructed a NotifyHandler (`notifyhandler.NewNotifyHandler(sockHandler, reqHandler, outline.QueueNameTTSEvent, serviceName)`, no `WithGlobalTopicPublish()` option) and passed it into `ttshandler.NewTTSHandler(...)`, even though `pkg/ttshandler` had zero publish sites for it — a dead dependency (VOIP-1405 §1.1). VOIP-1407 removes this NotifyHandler entirely: the import, the constructor argument in `cmd/tts-control/main.go`, and the struct field and constructor parameter in `pkg/ttshandler` are all deleted. See [docs/domain.md](domain.md) for the per-event routing keys and the monorepo `docs/plans/2026-08-27-voip-1404-global-topic-exchange-design.md` for the schema.

## Speaking session end

A session ends on `stop`, `DELETE`, or the end of its call or confbridge. Any instance can end it: the status change is conditional, so `speaking_stopped` is published once. The media is held by the instance that created the session (`pod_id`); another instance asks it with `stop` on its queue. A new session reads its call or confbridge after the streaming has started and is returned `stopped` when that has ended.

## Layer Responsibilities

```
listenhandler       — routes RPC by URI+method regex; batch, session create, read, end and delete on shared queue; say, flush and stop on per-pod queue
    │
    ├─ ttshandler   — batch: synthesize text → audiohandler → buckethandler → store file
    │       │
    │       └─ audiohandler — provider selection: GCP (primary) → AWS Polly (fallback)
    │
    └─ streaminghandler — per-session goroutines; TTS provider → Asterisk WebSocket frames
            │
            └─ in-memory session map (mutex-protected)
```

## Request Routing

This service uses two queues simultaneously:

**Shared queue** `bin-manager.tts-manager.request` — batch TTS and session requests (any replica can receive them):

| Method | URI Pattern | Handler |
|--------|-------------|---------|
| POST | `/v1/speeches` | `v1SpeechesPost` — synthesize speech (batch) |
| GET/POST | `/v1/speakings` | `v1SpeakingsGet/Post` — list or create speaking sessions |
| GET | `/v1/speakings/{uuid}` | `v1SpeakingsIDGet` — get TTS session |
| DELETE | `/v1/speakings/{uuid}` | `v1SpeakingsIDDelete`: stop and delete a session |
| POST | `/v1/streamings` | `v1StreamingsPost`: create a session on the replica that takes the request |
| DELETE | `/v1/streamings/{uuid}` | `v1StreamingsIDDelete`: stop a session |
| POST | `/v1/speakings/{uuid}/end` | `v1SpeakingsIDStopPost`: the stop on the shared queue, used when the instance of the session does not answer |

**Per-pod queue** `bin-manager.tts-manager.request.<HOSTNAME>` — streaming control (must reach the replica owning the session). It has no config server: a config-like request on it is answered with a fixed 404:

| Method | URI Pattern | Handler |
|--------|-------------|---------|
| POST | `/v1/speakings/{uuid}/say` | `v1SpeakingsIDSayPost` |
| POST | `/v1/speakings/{uuid}/flush` | `v1SpeakingsIDFlushPost` |
| POST | `/v1/speakings/{uuid}/stop` | `v1SpeakingsIDStopPost` |
| POST | `/v1/streamings/{uuid}/say_add` | Append text chunk to session |
| POST | `/v1/streamings/{uuid}/say_init` | Initialize streaming TTS |
| POST | `/v1/streamings/{uuid}/say_stop` | Stop streaming TTS |
| POST | `/v1/streamings/{uuid}/say_finish` | Finish streaming TTS |

The Go service dials out to the `MediaURI` of Asterisk (`chan_websocket`) for media delivery of each streaming session. It opens no media port.

See [docs/patterns/per-pod-queues.md](../../docs/patterns/per-pod-queues.md) for the canonical per-pod queue pattern. Note: `bin-tts-manager` uses `HOSTNAME` as `HostID`, while `bin-transcribe-manager` uses a random UUID generated fresh at each process start (not `POD_IP`).
