# bin-common-handler Architecture

This is a **Class C** service: a shared Go library. It has no `cmd/` entrypoint, no RabbitMQ listener, and is never deployed independently. Every Go service in the monorepo except `bin-openapi-manager` and `bin-trigger-sender` imports it.

## Package Overview

```
bin-common-handler/
├── models/
│   ├── identity/       — common resource identity (ID, CustomerID)
│   ├── sock/           — message broker types (Request, Response, Event)
│   ├── address/        — address-related models
│   ├── service/        — service definitions
│   ├── eventtopic/     — global topic exchange routing-key schema and pattern builders
│   └── outline/        — service names and canonical queue names
└── pkg/
    ├── requesthandler/         — typed inter-service RPC client
    ├── netguard/               — public-address-only connections to customer-supplied destinations
    ├── notifyhandler/          — event publishing and webhook notification
    ├── sockhandler/            — abstract message-broker interface (RabbitMQ)
    ├── rabbitmqhandler/        — RabbitMQ connection and queue management
    ├── circuitbreakerhandler/  — per-target circuit breaker
    ├── cachehelper/            — Redis cache helpers (JSON get, set with TTL, delete, ping) for a client of any go-redis major version
    ├── controlcli/             — helpers of the admin CLIs (cmd/*-control): required UUID and string input, JSON output
    ├── databasehandler/        — DB utilities (PrepareFields, GetDBFields, ScanRow)
    ├── envsecret/              : platform secret environment variables (value and state)
    ├── secretcrypto/           : AES-256-GCM envelope of secrets stored at rest
    ├── listenerror/            — maps a business handler error to the listenhandler sock.Response
    ├── logtest/                — test helper that captures the standard logrus logger to prove a code path does not log a given text
    ├── migrationhandler/       — startup schema migrations of services that own their tables (golang-migrate), migrate recovery command, migration file structure check
    ├── runtimemetrics/         — Go runtime scheduler metrics (go_sched_*) on the default Prometheus registry
    └── utilhandler/            — general utilities (UUID, hashing, time, email, URL)
```

## Package Responsibilities

### models/identity
Defines the common `Identity` struct embedded in every resource:
- `ID` — resource UUID
- `CustomerID` — owning customer UUID

All resources in the monorepo follow this identity pattern.

### models/sock
Wire types for the RabbitMQ RPC transport:
- `sock.Request` — URI, Method (GET/POST/PUT/DELETE), Publisher, Data
- `sock.Response` — StatusCode, DataType, Data
- `sock.Event` — Type, Publisher, Data, and an optional EventID (one id on every message of a logical event that a publisher splits over several routing keys)

### models/outline
Canonical constants for service names and queue names. Services look up their request queue and event queue names from this package — no hardcoded queue strings in individual services.

### models/eventtopic
Routing-key schema of the global topic exchange `bin-manager.event` (VOIP-1404):
- `RoutingKey(publisher, eventType, subscriptionID)` — builds `<publisher>.<resource>.<subscription-id>.<action>`
- `PatternAll` / `PatternResource` / `PatternInstance` / `PatternAction` — binding patterns for `sockhandler.QueueBind`
- `PatternForEventType(publisher, eventType)` — derives a `PatternAction` binding directly from the publisher's own canonical `EventType*` constant, using the same normalize+split as `RoutingKey`; the preferred call form for consumer `topicPatterns` (VOIP-1406) so the binding pattern can never drift from a hand-typed resource/action literal
- `SubscriptionIdentifier` — interface every published event type must implement (pointer receiver); it returns the third segment: the own id, or the parent stream id for a stream-child resource

Pure functions only. Admitted to `bin-common-handler` despite the 3+-services rule because it is internal plumbing of `notifyhandler` itself — see the package doc comment.

### pkg/requesthandler
The canonical inter-service RPC client. Provides typed methods for every manager service:
- Example: `BillingV1BillingGets`, `CallV1CallCreate`, `FlowV1ActiveflowGet`
- Each method builds a `sock.Request` and dispatches via `sockhandler`
- All paths go through `sendRequest()`, which wraps the circuit breaker transparently
- Responses are unmarshaled into typed structs from the target service's `models/` package

This is the only correct way for one service to call another. Adding side-channel RPC bypasses the circuit breaker.

### pkg/notifyhandler
Event publishing and webhook requests:
- `PublishEvent` — publishes to whichever path this handler instance is configured for: the global topic exchange (topic-only, when `WithGlobalTopicPublish()` was passed at construction) or this service's own per-service fanout exchange (fanout-only, the default when the option is omitted). Never both.
- `PublishEventWithRoutingKey` — publishes with an explicit routing key to the exchange given at construction; `WithGlobalTopicPublish()` does not change this
- `PublishEventWithRoutingKeyAndEventID` — the same, with an event id on the envelope; `bin-webhook-manager` uses it for the scope-first topic exchange
- `PublishWebhook` — asks bin-webhook-manager (RPC) to deliver the webhook to the customer endpoint
- `publishDelayedEvent` (internal, unexported) can publish through the `bin-manager.delay` exchange for delayed delivery, but is unreachable from any exported `NotifyHandler` method today — every real caller of the internal `publishEvent` hardcodes `delay=0`. VOIP-1407 design §7 item 3 left this dead code path as a deliberate, deferred, optional follow-up rather than removing or wiring it up.
- **Topic-only publish (VOIP-1404; cut over from dual-publish to topic-only by VOIP-1407)** — the `WithGlobalTopicPublish()` constructor option makes `PublishEvent` and `PublishEventRaw` publish **exclusively** to the global topic exchange `bin-manager.event`, with a `models/eventtopic` routing key. No per-service fanout exchange is declared when this option is enabled, and these two do not publish to one. **Meaning change from VOIP-1404-1406**: before VOIP-1407 this option added a topic publish *on top of* the existing fanout publish (dual publish); it no longer does — enabling it now removes the fanout leg entirely rather than adding to it. The option-omitted default is unchanged: fanout-only, publishing to this service's own per-service fanout exchange (`bin-manager.<service>.event`). `voip-asterisk-proxy` is the sole remaining fanout-only construction in the monorepo after VOIP-1407 — every other real publisher passes the option and is topic-only, except the topic notify handler of `bin-webhook-manager`, which does not pass it and publishes with an explicit routing key to a topic exchange. **Failure semantics are now fatal, not degrading**: a declare failure on either path — the fanout exchange inside `NewNotifyHandler` (the `!topicEnabled` branch), or the global topic exchange inside `initGlobalTopicExchange` (the `topicEnabled` branch) — calls `logrus.Fatalf` and halts the process at startup, instead of the pre-VOIP-1407 behavior of logging and continuing with topic publish silently suppressed (`topicDisabled`). That field and its associated "suppressed publish" metric counting no longer exist: with only one active publish path per instance, there is nothing left to degrade to once a declare fails.

### pkg/sockhandler
Abstract message-broker interface. Currently backed by RabbitMQ. Consumer services receive this as a dependency injection and should not depend on `rabbitmqhandler` directly.
- `SetRabbitFactory(f)` — test seam of `NewSockHandler`: replaces the RabbitMQ handler factory and returns a restore function (nil installs the default)
- `PublisherChannelPublisher` — optional capability (asserted with a type assertion, not a method of `SockHandler`, so existing implementations and mocks are unchanged): `EventPublishOnPublisherChannel(topic, key, evt)` publishes on one long-lived publish-only channel. `notifyhandler.PublishEventRaw` (the voip-asterisk-proxy ARI passthrough) uses it on the fanout path and falls back to `EventPublish` when the handler lacks it (VOIP-1782)

### pkg/rabbitmqhandler
Low-level RabbitMQ connection management, channel lifecycle, queue declarations. Used internally by `sockhandler`. Not intended for direct use by consumer services.

**Publisher channel (VOIP-1782).** `EventPublishOnPublisherChannel` reuses one publish-only channel per connection instead of opening and closing a channel for each publish (`publishExchange`, unchanged, still does that for every other publish). The channel is opened on the first call and reopened by the next call when it was closed, the connection was replaced (reconnect or forced health check close), or a publish failed; a failed publish is not retried. Publishes are serialized by one lock, so order is the call order. Only `Publish` is ever called on this channel. The call returns when the message is written to the socket, so a server side channel error (for example a missing exchange) is not seen by the caller; it is counted in `rabbitmqhandler_publisher_channel_error_total` and logged (Warn at most once per second per process). Metrics (fixed names, registered once per process; they only have series after the first publish on this channel): `rabbitmqhandler_publisher_publish_duration_seconds{result}`, `rabbitmqhandler_publisher_channel_open_duration_seconds{reason}`, `rabbitmqhandler_publisher_channel_opened_total{reason}`, `rabbitmqhandler_publisher_channel_error_total{code}` (includes connection level closes such as a forced reconnect), `rabbitmqhandler_publisher_publish_error_total{stage}`. The publish duration includes a channel open when one was needed, so read the steady state from intervals where `channel_opened_total` does not grow. Design: [plans/2026-12-14-voip-1782-publish-channel-reuse-design.md](plans/2026-12-14-voip-1782-publish-channel-reuse-design.md).

**Channel reuse for RPC, events and responses (VOIP-1783).** `sockhandler.WithChannelReuse(h)` switches a service to long-lived channels with one line after `NewSockHandler`. Without it nothing changes: the existing methods (`RequestPublish`, `publishExchange`, `ConsumeRPC`) keep their code and still open and close a channel for each call. With it, `RequestPublish` becomes `RequestPublishOnRPCChannel`: one channel per connection, the RabbitMQ direct reply-to (`amq.rabbitmq.reply-to`) as `ReplyTo` instead of a response queue declared for each RPC, and the response is matched by `CorrelationId`. The only synchronous AMQP call on that channel is the `Consume` that opens it; after that it only publishes (amqp091 does not lock a synchronous call, so a shared channel never gets a second one). A response with no waiting RPC (a late response after a timeout) is dropped and counted. When the channel closes, the waiting RPCs end at once with `ErrRPCChannelClosed` instead of waiting for their timeout. The call that publishes, registers its waiting entry and acquires the channel runs under one lock that a waiting caller leaves when its ctx ends. `EventPublish`, `EventPublishWithDelay` and `RequestPublishWithDelay` publish on the publisher channel of VOIP-1782. `ConsumeRPC` answers on a separate `replier` channel (same code, own metrics), so that a channel exception caused by an event does not close the channel of the responses. `rabbitmqhandler_rpc_*` (including `rabbitmqhandler_rpc_channel_error_total{code}`), `rabbitmqhandler_replier_*` (the five `publisher` metrics under the replier name) and `rabbitmqhandler_publisher_publish_at_risk_total` / `rabbitmqhandler_replier_publish_at_risk_total` are the new metrics. They have series only after the first use. A publish is a socket write, so a channel closed by the broker with an error can have discarded the messages written just before it; the close notification increments `*_channel_error_total{code}`, adds the messages of the last one to two seconds (an upper bound) to `*_publish_at_risk_total` and writes an error log with the count (the error log is not rate limited). A direct reply-to token that the broker rejects may close the replier channel (`rabbitmqhandler_replier_channel_error_total`). `rabbitmqhandler_rpc_channel_error_total{code}` counts the closes with an error of the RPC channel. Design: [plans/2026-12-15-voip-1783-rpc-channel-reuse-design.md](plans/2026-12-15-voip-1783-rpc-channel-reuse-design.md).

### pkg/circuitbreakerhandler
Per-target circuit breaker. Default tuning: 5 consecutive failures → 30-second open window.
- States: closed → open → half-open → closed
- Integrated into every `requesthandler.sendRequest()` call
- Consumer services get CB protection for free; do not add a second CB on top

See [docs/patterns/circuit-breaker.md](../../docs/patterns/circuit-breaker.md) for state machine and tuning guidance.

### pkg/databasehandler
DB helper utilities:
- `PrepareFields` — converts a struct or a field map to the values of a squirrel INSERT/UPDATE (`SetMap`), with the UUID and JSON conversion of the db tags
- `GetDBFields` — reflects struct db tags into column name lists
- `ScanRow` — scans sql.Row/sql.Rows results into structs
- `SetConnectFunc(f)` — test seam of `Connect`: replaces the connection function and returns a restore function (nil installs the default)

### pkg/cachehelper
Stateless Redis cache helpers used by the `pkg/cachehandler` of the services:
- `GetSerialize`, `SetSerialize` (the TTL is an argument), `DelSerialize`, `Ping`
- Standard library only: a client is passed as the smallest interface a function needs and the command result types are type parameters, so a `*redis.Client` of go-redis v8 and of v9 both fit and bin-common-handler does not import go-redis
- Client errors, including the not found error of the client, are returned unwrapped, so a service keeps comparing with the `redis.Nil` of its own go-redis version

### pkg/controlcli
Helpers shared by the admin CLIs of the services (`cmd/*-control`). The value of a flag is passed as a string, so the package has no dependency on a flag library:
- `ResolveUUID(value, label)` and `ResolveString(value, label)` — a required input; the error is `<label> is required` for an empty value and `invalid format for <label>: '<value>' is not a valid UUID` for a text that is not a UUID (the nil UUID text included); `ResolveUUID` returns `uuid.Nil` with an error
- `PrintJSON(v)` and `PrintJSONTo(w, v)` — the value as JSON indented by two spaces and a newline, to the standard output (read at call time) or to a writer; an encoding failure is `failed to marshal JSON: <cause>` and nothing is written

### pkg/listenerror
`Response(err, notFound, opts...)` maps an error to a `sock.Response` for a `listenhandler`: nil error 500, typed `*cerrors.VoipbinError` through `cerrors.ToResponse` (500 if the encoding fails), the service not found error 404, `WithStatusFor` mappings in order, otherwise 500. `WithJSONBody` makes the status only responses carry the JSON content type and `{}`.

### pkg/logtest
Test helper (imports `testing`, used from `_test.go` files only). `New(t)` attaches a hook to the standard logrus logger, sets the Debug level and restores the level and the hooks when the test ends. `Capture` offers `Dump`, `Len`, `Entries`, `Count(level)`, `HasLevel`, `HasField`, `AssertAbsent(t, texts...)` (plain, JSON and base64 forms, fails on an empty capture) and `AssertField`. Used by the log policy tests of ai, api, billing, contact, customer, message, pipecat, timeline, transcribe, tts and webhook.

### pkg/migrationhandler
Schema migrations for a service that owns its tables (see [docs/workflows/service-owned-migrations.md](../../docs/workflows/service-owned-migrations.md)):
- `Run(dsn, fsys, versionTable)` — applies the pending migrations of the embedded files (`New`, `Up`, `Close`)
- `Migrator` — `New`, `Up`, `Down`, `Status`, `MaxVersion`, `Force`, `Close`; a dedicated connection with `lock_wait_timeout=10`, serialized by a MySQL named lock; a database version ahead of the image is skipped with a warning, a dirty database is refused
- `SetEngineFunc(f)` / `Engine` — test seam of `New` (and so of `Run` and the `open` of the recovery command): replaces the factory of the migration engine and returns a restore function (nil installs the default)
- `NewMigrateCommand(use, open)` — cobra command `status`, `up`, `down`, `force <version>` for the service control binary
- `migrationcheck.Check(fsys, opt)` — structure check of the migration files (pairs, contiguous numbers, one statement per file, baseline rules, table option allow list, declared column charsets)

### pkg/runtimemetrics
`Register()` swaps the default Go collector of `prometheus.DefaultRegisterer` for one that also exports the scheduler metrics (`^/sched/.*` of `runtime/metrics`): `go_sched_latencies_seconds`, `go_sched_pauses_{stopping,total}_{gc,other}_seconds`, `go_sched_goroutines_*` and `go_sched_threads_total_threads`. The names and labels of the metrics the default collector already exported do not change. It can be called more than once and on a replaced registry; an error is logged, not fatal. Each service calls it right before its `promhttp.Handler()` registration.

### pkg/utilhandler
General-purpose utilities:
- UUID generation and parsing
- SHA-1/SHA-256 hashing helpers
- Timestamp formatting
- Email address validation
- URL manipulation helpers

## Admission Rule

**A package may only live in `bin-common-handler` if it is used by 3 or more services.**

- Single-consumer or dual-consumer packages belong in the consuming service(s).
- `rabbitmqhandler` is exempt — it is internal plumbing used only by `sockhandler`, which itself serves the whole library.
- If a package's usage later grows to 3+ services, it can be promoted here.

Every change to `bin-common-handler` triggers verification across all consumer services. Keep the library lean.

## Prometheus Metrics

`bin-common-handler` registers most metrics scoped to the consumer service, through constructors; the exceptions are the fixed-name, process-wide metrics of `rabbitmqhandler` (`rabbitmqhandler_event_*` of the ack-after-process retry and `rabbitmqhandler_publisher_*` of the publisher channel, `rabbitmqhandler_replier_*` and `rabbitmqhandler_rpc_*` of VOIP-1783), which are registered once in `init()`. The constructors register: `requesthandler.NewRequestHandler` registers the request/circuit-breaker counters, and `notifyhandler.initPrometheus` (called from both NotifyHandler constructors) registers the notify and topic counters. `<ns>` is the consumer's metric namespace (`commonoutline.GetMetricNameSpace(publisher)`, e.g. `transcribe_manager`):

| Metric pattern | Type | Description |
|---------------|------|-------------|
| `<ns>_request_process_time` | Histogram | RPC request duration |
| `<ns>_event_publish_total{type}` | Counter | Events published |
| `<ns>_notify_total{type}` / `<ns>_notify_process_time{type}` | Counter/Histogram | Events published by `notifyhandler` (count and duration). Shared across both the fanout-only and topic-only publish paths since VOIP-1407 — only one path is ever active per instance, so there is no double-counting to worry about |
| `<ns>_topic_publish_total{type,result}` | Counter | Events published to the global topic exchange `bin-manager.event`; `result` is `ok` or `error` (VOIP-1404) |
| `<ns>_topic_placeholder_total{type}` | Counter | Topic publishes whose subscription id fell back to the `-` placeholder (VOIP-1404) |
| `<ns>_circuitbreaker_state{target}` | Gauge | 0=closed, 1=open, 2=half-open |
| `<ns>_circuitbreaker_state_transitions_total{target,from,to}` | Counter | CB state transitions |
| `<ns>_circuitbreaker_rejected_total{target}` | Counter | Open-state rejections |

**Consume worker and queue sojourn metrics (VOIP-1794).** The event workers (`ConsumeMessage`) observe each message with `rabbitmqhandler_consume_deliver_to_start_seconds{queue}` (worker takes the delivery until the callback starts), `rabbitmqhandler_consume_unmarshal_seconds{queue}`, `rabbitmqhandler_consume_ack_or_retry_seconds{queue,kind}` (`kind` = `ack`, `retry`, `drop`, `requeue`; once per message on every path of `ackOrRetry`), `rabbitmqhandler_consume_total_seconds{queue}` (the time a worker is occupied by the message) and the gauge `rabbitmqhandler_consume_inflight{queue}`. An unmarshal error does not start the callback (no `deliver_to_start`) and goes through `ackOrRetry` like a callback error. Event and RPC workers observe `rabbitmqhandler_consume_queue_sojourn_seconds{queue}`: the time from the publish to the moment a worker takes the delivery (broker residence, network and the wait in the client delivery buffer), from the message header `x-published-at-ns` (int64 unix nanoseconds; the AMQP timestamp property has a resolution of one second and is not used). The header is put on the publishes that do not wait on purpose (`EventPublish`, `EventPublishOnPublisherChannel`, `RequestPublish`, `RequestPublishOnRPCChannel`), taken at the entry of the publish call, and not on the delayed publishes or on the retry copy of `ackOrRetry` (the copy of a failed message has the header removed). A delivery without a valid header, with a publish time in the future of the consumer clock, or a redelivery is not observed and is counted in `rabbitmqhandler_consume_sojourn_skipped_total{queue,reason}` (`missing`, `invalid`, `future`, `redelivered`). The value is the difference of two wall clocks and is exact only if the publisher host and the consumer host are synchronized. A publisher takes the header with the common handler it is built with, so a consumer sees no sojourn of the messages of a service that is not rebuilt yet. Design: [../../docs/plans/2026-12-16-voip-1794-subscribe-event-instrumentation-design.md](../../docs/plans/2026-12-16-voip-1794-subscribe-event-instrumentation-design.md).

Consumer services must not register metrics with the same names, including the fixed `rabbitmqhandler_*` names — `prometheus.MustRegister` panics on duplicates. See [docs/workflows/common-gotchas.md](../../docs/workflows/common-gotchas.md).
