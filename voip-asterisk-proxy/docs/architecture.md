# voip-asterisk-proxy — Architecture

Service class: **A+sub** (Go RPC manager + co-located Asterisk PBX daemon).

## Component Overview

`voip-asterisk-proxy` is a bidirectional proxy that bridges the Asterisk PBX subsystem (via ARI WebSocket and AMI TCP) with the VoIPbin RabbitMQ message bus. It runs next to an Asterisk daemon, sharing its network namespace, and acts as its control interface to the rest of the platform.

```
                    ┌──────────────────────────────────────┐
                    │         voip-asterisk-proxy           │
                    │                                       │
  RabbitMQ ────────►│  ListenHandler                        │
  (requests)        │  • permanent queue (asterisk.*.request)│
                    │  • volatile queue (asterisk.<id>.request)│
                    │         │                             │
                    │         ▼                             │
                    │    processRequest()                   │──► Asterisk ARI  (HTTP)
                    │    /ari/* → ARI HTTP proxy            │──► Asterisk AMI  (TCP)
                    │    /ami/* → AMI action                │──► GCS upload
                    │    /proxy/recording_file_move → GCS   │
                    │                                       │
  RabbitMQ ◄────────│  EventHandler                         │◄── Asterisk ARI  (WebSocket)
  (events)          │  • ARI WebSocket reader               │
                    │                                       │
                    │                                       │
                    │  ServiceHandler (GCS recordings)      │
                    │  Annotation updater (Kubernetes)      │
                    │  Redis address registration           │
                    └──────────────────────────────────────┘
                              │
                              ▼
                         Asterisk PBX
                        (co-located)
```

## Layer Responsibilities

| Layer | Package / file | Responsibility |
|-------|---------------|----------------|
| Entry point | `cmd/asterisk-proxy/main.go` | Wire all handlers, connect to RabbitMQ + AMI, identify instance via MAC address, update Redis key `asterisk.<id>.address-internal` every 5 min, start goroutines |
| Configuration | `cmd/asterisk-proxy/init.go` | Bind all Viper flags + env vars; initialize Prometheus |
| Kubernetes annotation | `cmd/asterisk-proxy/annotation.go` | Patch pod annotation `asterisk-id` with MAC once at startup; skipped with `--kubernetes_disabled=true` |
| Event handler | `pkg/eventhandler/` | Maintain the ARI WebSocket connection; forward ARI events to RabbitMQ; auto-reconnect |
| Listen handler | `pkg/listenhandler/` | Consume RabbitMQ request queues; route to ARI/AMI/proxy; return RPC replies |
| Service handler | `pkg/servicehandler/` | Upload Asterisk recording files to Google Cloud Storage (GCS) |

## Request Routing

The listen handler matches incoming RabbitMQ RPC requests by URI pattern:

| Pattern (regex) | Handler | Action |
|-----------------|---------|--------|
| `^/ari/` | `ariSendRequestToAsterisk` | HTTP-proxy the request to Asterisk ARI at `http://<ari_address>/<path>` |
| `^/ami/` | AMI action sender | Serialize the request body as an AMI action and send over the TCP AMI socket |
| `^/proxy/recording_file_move$` | `serviceHandler.RecordingFileMove` | Read recording from Asterisk directory, upload to GCS bucket |

Unmatched URIs return status 404. The pattern match runs in `processRequest()` in `pkg/listenhandler/main.go`.

### Queue naming convention

| Queue type | Name format | Purpose |
|------------|------------|---------|
| Permanent | `asterisk.<type>.request` (e.g., `asterisk.call.request`) | Shared across all proxy instances of this Asterisk type |
| Volatile | `asterisk.<mac-address>.request` | Instance-specific; routes requests to one specific Asterisk instance |

Both queues are consumed concurrently. The volatile queue enables targeted control (e.g., hang up a specific call on a specific instance).

### Startup behavior (fail-fast)

`ListenHandler.Run()` (`pkg/listenhandler/main.go`) declares all listen queues (permanent + volatile) **synchronously** before starting any consumer, with no retry:

1. Builds the combined permanent + volatile queue-name list and validates it: rejects if any element is an empty string (e.g. a trailing comma in `--rabbitmq_queue_listen`), and rejects if any two elements are equal — including the case where a permanent queue name collides with the derived volatile queue name `asterisk.<id>.request`. Validation failures return an error immediately with no broker call.
2. Declares each queue via `QueueCreate` (permanent as `"normal"`, volatile as `"volatile"`). The first declaration failure returns an error immediately — no further declarations are attempted and no consumer is started.
3. Only once every queue is declared does `Run()` start one consumer goroutine per queue (`ConsumeRPC`) and return a buffered error channel (sized to the number of listen queues) alongside a `nil` error.

Each consumer goroutine sends its own `ConsumeRPC` error (if non-nil) on that channel; `cmd/asterisk-proxy/main.go` treats any error returned by `Run()` or delivered on this channel as fatal (`log.Fatalf`), so the process exits non-zero and relies on the container runtime's restart policy to recover — see `docs/operations.md` and `docs/subsystems.md` for the operational and deployment implications.

### Event publishing

`EventHandler` forwards each ARI websocket message with `notifyhandler.PublishEventRaw`, synchronously in the receive goroutine (`pkg/eventhandler/ari_handler.go`). The publish uses a long lived publisher-only AMQP channel owned by `bin-common-handler` (`rabbitmqhandler`), so there is no channel open and close round trip per event. Events keep the websocket receive order because the loop is a single goroutine and the publish is synchronous. A failed publish is logged and the event is dropped (no retry). The channel is reopened by the next publish after a server side close or a reconnect. The loop adds `asterisk_proxy_ari_loop_busy_seconds_total` and `asterisk_proxy_ari_loop_read_wait_seconds_total` (see `docs/operations.md`). Each published event carries the message header `x-published-at-ns` (publish time in unix nanoseconds), set by the `bin-common-handler` publish path and used by consumers to observe the queue sojourn (see `docs/operations.md`, Publish timestamp header). The proxy source does not set it. AMI events are not published by the proxy.
