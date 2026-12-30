# Architecture: bin-call-manager

## Component Overview

```mermaid
graph TD
    CMD["cmd/call-manager"] --> LH["pkg/listenhandler\n(RabbitMQ RPC server)"]
    CMD --> SH["pkg/subscribehandler\n(Event consumer)"]
    CMD --> ARI["pkg/arieventhandler\n(Asterisk ARI events)"]

    LH --> CH["pkg/callhandler\n(Call business logic)"]
    LH --> CBH["pkg/confbridgehandler\n(Conference management)"]
    LH --> RH["pkg/recordinghandler\n(Recording ops)"]
    LH --> EMH["pkg/externalmediahandler\n(External media)"]
    LH --> GCH["pkg/groupcallhandler\n(Group calls)"]
    LH --> OCH["pkg/outboundconfighandler\n(Outbound config)"]

    CH --> BRH["pkg/bridgehandler\n(Asterisk bridge)"]
    CH --> ChanH["pkg/channelhandler\n(Asterisk channel)"]
    CH --> DBH["pkg/dbhandler\n(MySQL)"]
    CH --> Cache["pkg/cachehandler\n(Redis)"]

    ARI --> CH
    ARI --> CBH
    ARI --> ChanH
    ARI --> BRH
    ARI --> RH
    ARI --> EMH
```

## Layer Responsibilities

| Package | Role | Key Types |
|---------|------|-----------|
| `cmd/call-manager` | Daemon entry point; applies the embedded schema migrations right after the DB connection (before the cache and RabbitMQ). `cmd/call-control` is the DB/cache CLI and has a `migrate` command for the schema migrations | `migrations.FS`, `migrations.VersionTable` |
| `migrations` | Embedded golang-migrate SQL files (service-owned schema of the seven call tables) | `migrations.FS` |
| `pkg/callhandler` | Core call business logic: create, hangup, hold, mute, play, talk, actions | `call.Call`, `call.Status`, `call.Type` |
| `pkg/confbridgehandler` | Conference bridge management: join/leave calls, recording, flags | `confbridge.Confbridge`, `confbridge.Status`, `confbridge.Flag` |
| `pkg/channelhandler` | Asterisk channel tracking; channel state transitions | `channel.Channel`, `ari.ChannelState` |
| `pkg/bridgehandler` | Asterisk bridge tracking; channel mixing. `Start` inserts the row before the create request and cleans up on failure; `IsAlive` checks a bridge without changing its row and `Discard` removes an unused one; `BridgeCreated` reconciles the row (update of the reported fields, never reopens an ended row) | `bridge.Bridge` |
| `pkg/recordinghandler` | Recording lifecycle: start, stop, storage | `recording.Recording`, `recording.Status` |
| `pkg/externalmediahandler` | WebRTC / external media stream management | `externalmedia.ExternalMedia`, `externalmedia.Status` |
| `pkg/groupcallhandler` | Multi-call group: ring, answer, hangup coordination | `groupcall.Groupcall`, `groupcall.Status` |
| `pkg/connecthandler` | Releases the caller of a `connect` action as soon as no callee leg can answer anymore. Told by the call, groupcall and push ring handlers; the record lives in Redis (`call:connect:<flow id>`) | `connectwait.Wait` |
| `pkg/outboundconfighandler` | Outbound dialing configuration (codecs, source) | `outboundconfig.OutboundConfig` |
| `pkg/arieventhandler` | Consumes Asterisk ARI events from RabbitMQ; routes to domain handlers | `ari.*Event` types |
| `pkg/listenhandler` | RabbitMQ RPC request router (regex pattern matching) | `sock.Request`, `sock.Response` |
| `pkg/subscribehandler` | Consumes events from customer-manager, flow-manager, sentinel-manager | queue event structs |
| `pkg/dbhandler` | MySQL CRUD operations with the Squirrel query builder | all model structs |
| `pkg/cachehandler` | Redis fast-path lookups for calls, channels, bridges, confbridges | all model structs |
| `models/call` | Call data model, status constants, hangup reason logic | `call.Call`, `call.Status` |
| `models/confbridge` | Confbridge data model, flags, reference types | `confbridge.Confbridge` |
| `models/channel` | Asterisk channel model | `channel.Channel` |
| `models/bridge` | Asterisk bridge model | `bridge.Bridge` |
| `models/recording` | Recording model, status lifecycle | `recording.Recording` |
| `models/externalmedia` | External media model, transport/encapsulation types | `externalmedia.ExternalMedia` |
| `models/groupcall` | Group call model, ring/answer methods | `groupcall.Groupcall` |
| `models/outboundconfig` | Outbound config model (codecs, source number) | `outboundconfig.OutboundConfig` |
| `models/ari` | Asterisk ARI event types and channel state definitions | `ari.ChannelState`, `ari.ChannelCause` |

## Request Routing

Requests arrive via RabbitMQ queue `bin-manager.call-manager.request`. The `listenhandler` matches each request's URI against regex patterns and dispatches to the appropriate handler function. The queue is consumed by `listenhandler.ConsumerWorkers` workers per instance (the prefetch follows this value); each worker can hold a database transaction, so the connection pool in `cmd/call-manager` is sized from it.

| Route Pattern | Method | Description |
|---------------|--------|-------------|
| `/v1/calls$` | POST | Create a new call |
| `/v1/calls\?` | GET | List calls with filters/pagination |
| `/v1/calls/{{UUID}}$` | GET/POST/DELETE | Get, update, or delete a call |
| `/v1/calls/{{UUID}}/health-check$` | POST | Health check for a call |
| `/v1/calls/{{UUID}}/rtp-stats$` | GET | Packet counters of the live media of a call (RTPEngine NG query) |
| `/v1/calls/dialroute-stats$` | POST | Read only counts of the outgoing calls that ended on given dial routes in a window (at most 500 route ids, 25 hours), by hangup reason. Calls of the provider diagnosis and `cancel` hangups are not counted. At most 2 run at once per replica (429 `DIALROUTE_STATS_BUSY` otherwise) |
| `/v1/dial-previews$` | POST | Dial spec (request URI, tech headers, codec header) of a provider and destination, no call is created |
| `/v1/calls/{{UUID}}/digits$` | GET/POST | Get the received digits or send DTMF digits to a call |
| `/v1/calls/{{UUID}}/action-next$` | POST | Advance call to next flow action (`force`; a forced request with `target_action_id` is ignored if the call already executes it) |
| `/v1/calls/{{UUID}}/action-timeout$` | POST | Trigger call action timeout |
| `/v1/calls/{{UUID}}/chained-call-ids$` | POST | Add a chained call ID |
| `/v1/calls/{{UUID}}/chained-call-ids/{{UUID}}$` | DELETE | Remove a chained call ID |
| `/v1/calls/{{UUID}}/external-media$` | POST/DELETE | Add or remove external media |
| `/v1/calls/{{UUID}}/hangup$` | POST | Hang up a call |
| `/v1/calls/{{UUID}}/hold$` | POST/DELETE | Hold or unhold a call |
| `/v1/calls/{{UUID}}/mute$` | POST/DELETE | Mute or unmute a call |
| `/v1/calls/{{UUID}}/volume$` | POST | Set the receive gain of the call channel (used by interpret-manager) |
| `/v1/calls/{{UUID}}/join_volume$` | POST | Set the receive gain (`VOLUME(RX)`) of the join channel of the call (used by interpret-manager for the in direction); 0 restores, a missing join channel is a success only for 0 |
| `/v1/calls/{{UUID}}/moh$` | POST/DELETE | Enable or disable music on hold |
| `/v1/calls/{{UUID}}/silence$` | POST/DELETE | Enable or disable silence |
| `/v1/calls/{{UUID}}/confbridge_id$` | PUT | Associate a confbridge with a call |
| `/v1/calls/{{UUID}}/recording_id$` | PUT | Associate a recording with a call |
| `/v1/calls/{{UUID}}/participants$` | POST | Add an extension to a two-party call as the third party |
| `/v1/calls/{{UUID}}/transfer$` | PUT | Record (or, with an empty type, remove) the call as the transferer of a confbridge. Used by transfer-manager |
| `/v1/calls/{{UUID}}/recording_start$` | POST | Start recording a call |
| `/v1/calls/{{UUID}}/recording_stop$` | POST | Stop recording a call |
| `/v1/calls/{{UUID}}/talk$` | POST | Play TTS audio on a call |
| `/v1/calls/{{UUID}}/play$` | POST | Play media file on a call |
| `/v1/calls/{{UUID}}/media_stop$` | POST | Stop active media playback |
| `/v1/channels/{{UUID}}/health-check$` | POST | Health check for a channel |
| `/v1/channels/{{UUID}}$` | GET | Get a channel |
| `/v1/confbridges$` | POST | Create a conference bridge |
| `/v1/confbridges/{{UUID}}$` | GET/DELETE | Get or delete a confbridge |
| `/v1/confbridges/{{UUID}}/answer$` | POST | Answer a confbridge |
| `/v1/confbridges/{{UUID}}/external-media$` | POST/DELETE | Add or remove external media |
| `/v1/confbridges/{{UUID}}/calls/{{UUID}}$` | POST/DELETE | Add or remove a call from confbridge |
| `/v1/confbridges/{{UUID}}/recording_start$` | POST | Start recording a confbridge |
| `/v1/confbridges/{{UUID}}/recording_stop$` | POST | Stop recording a confbridge |
| `/v1/confbridges/{{UUID}}/ring$` | POST | Ring all participants |
| `/v1/confbridges/{{UUID}}/flags$` | POST/DELETE | Add or remove a confbridge flag |
| `/v1/confbridges/{{UUID}}/terminate$` | POST | Terminate a confbridge |
| `/v1/external-medias$` | POST | Create an external media stream |
| `/v1/external-medias\?` | GET | List external media streams |
| `/v1/external-medias/{{UUID}}$` | GET/DELETE | Get or delete external media |
| `/v1/groupcalls$` | POST | Create a group call |
| `/v1/groupcalls\?` | GET | List group calls |
| `/v1/groupcalls/{{UUID}}$` | GET/DELETE | Get or delete a group call |
| `/v1/groupcalls/{{UUID}}/hangup$` | POST | Hang up calls in a group |
| `/v1/groupcalls/{{UUID}}/hangup_others$` | POST | Hang up everything in the group which did not answer |
| `/v1/groupcalls/{{UUID}}/hangup_groupcall$` | POST | Hang up the group call entity |
| `/v1/groupcalls/{{UUID}}/hangup_call$` | POST | Hang up a specific call in the group |
| `/v1/groupcalls/{{UUID}}/answer_groupcall_id$` | POST | Set which call answered the group call |
| `/v1/outbound_configs$` | POST | Create an outbound config |
| `/v1/outbound_configs\?` | GET | List outbound configs |
| `/v1/outbound_configs/{{UUID}}$` | GET/PUT/DELETE | Get, update, or delete outbound config |
| `/v1/push-rings$` | POST | Start a push ring session for a single extension destination |
| `/v1/push-rings/{{UUID}}/expire$` | POST | End the ring window of a push ring session or of a group ring |
| `/v1/push-rings/{{UUID}}/close$` | POST | Close a push ring session |
| `/v1/recovery$` | POST | Recover call state from Homer SIP capture. Runs unconditionally (subject to VOIP-1556's own selection and skip rules) |
| `/v1/recordings\?` | GET | List recordings |
| `/v1/recordings$` | POST | Create a recording |
| `/v1/recordings/{{UUID}}$` | GET/DELETE | Get or delete a recording |
| `/v1/recordings/{{UUID}}/stop$` | POST | Stop an active recording |

## Incoming Call Domain Classification

Incoming calls arrive in a single Asterisk context; `getDomainTypeIncomingCall` (`pkg/callhandler/start.go`) classifies them by the requested SIP domain: exact matches for `conference.{base}` / `pstn.{base}` / `sip.{base}`, suffix matches for `.trunk.{base}` (trunk) and `.reg.{base}` (registrar). The old `.registrar.{base}` suffix is NOT accepted: the VOIP-1385 cutover removed legacy acceptance deliberately (downtime during the cutover window was accepted), so a `.registrar.{base}` domain classifies as none and the call is rejected.

Customer resolution for registrar calls is a registrar-manager lookup (`RegistrarV1CustomerDomainGetByRealm` with the full realm) mirroring the trunk path (`RegistrarV1TrunkGetByDomainName`). Unknown realm or lookup error hangs the call up fail-closed (no-route-destination). The same realm lookup resolves the customer in `pkg/arieventhandler`'s `ContactStatusChange` handler; there an unknown realm logs a warning and skips the contact refresh without erroring the event loop.

## Event Subscriptions

`pkg/subscribehandler` declares the durable queue `bin-manager.call-manager.subscribe`. Since VOIP-1406, inter-service events arrive via pattern bindings on the global topic exchange `bin-manager.event` (`topicPatterns` in `pkg/subscribehandler/main.go`, pinned by `binding_golden_test.go`); since VOIP-1407 this topic-pattern binding is the **sole intake mechanism** for these events:

| Pattern | Publishing Service |
|---------|--------------------|
| `customer-manager.customer.*.deleted` | customer-manager |
| `customer-manager.customer.*.frozen` | customer-manager |
| `flow-manager.activeflow.*.updated` | flow-manager |
| `sentinel-manager.container.*.died` | sentinel-manager |

Separately, the `asterisk.all.event` fanout subscription is permanently retained and is NOT affected by the VOIP-1407 cutover: asterisk-proxy does not publish to the global topic exchange at all, so this standalone `QueueSubscribe` is call-manager's only remaining fanout leg (design §3.2).

| Retained fanout exchange | Publishing Service |
|--------------------------|--------------------|
| `asterisk.all.event` | Asterisk media server (via asterisk-proxy) |

Inside `Run()`, the asterisk fanout subscribe (above) runs first, as a standalone statement. Then the topic-exchange migration block runs synchronously, before `ConsumeMessage` (consumed by `subscribehandler.ConsumerWorkers` workers per instance; the prefetch of the queue follows this value, and the connection pool in `cmd/call-manager` is sized from it, see Operations): an idempotent declare of `bin-manager.event`, followed by an unconditional bind of every `topicPatterns` entry. The old fanout `QueueSubscribe` calls for `bin-manager.customer-manager.event`, `bin-manager.flow-manager.event`, and `bin-manager.sentinel-manager.event`, along with the fanout-unbind step that used to follow a successful topic bind, have been **removed from `Run()` entirely (VOIP-1407)**. A topic declare or bind failure now returns a fatal error from `Run()` immediately; there is no fanout fallback left to degrade to for these three publishers. (The now-obsolete `TopicCreate` guard that used to declare `bin-manager.sentinel-manager.event` ahead of a fanout `QueueSubscribe`, for non-Kubernetes deployments where sentinel-manager is never running, was removed along with that fanout loop — the topic exchange `bin-manager.event` is declared unconditionally by `Run()` regardless of which publishers are deployed, so no equivalent guard is needed for the topic-pattern bind.)

## Channel Reuse

`cmd/call-manager` wraps the sock handler with `sockhandler.WithChannelReuse` (VOIP-1783), so its RPC requests, event and delayed publishes and RPC responses use long-lived AMQP channels and the RabbitMQ direct reply-to, instead of a channel and a response queue for each message. The wire format is the same, so callers and servers that are not changed keep working. `cmd/call-control` is not changed. See [bin-common-handler/docs/architecture.md](../../bin-common-handler/docs/architecture.md). Removing the one line in `cmd/call-manager/main.go` goes back to the previous behavior.

## Event Publishing

Both `cmd/call-manager` and `cmd/call-control` construct their NotifyHandler with `notifyhandler.WithGlobalTopicPublish()`. **As of VOIP-1407, this is the sole publish path** — the previous per-service fanout exchange `bin-manager.call-manager.event` is no longer published to, and (per the operational runbook in `docs/reference/rabbitmq-queues-reference.md`) will eventually be deleted from the broker. Events publish to the global topic exchange `bin-manager.event` with the routing key `call-manager.<resource>.<subscription-id>.<action>`. This service's publish-side behavior change comes entirely from `bin-common-handler/pkg/notifyhandler`'s shared library update (its own consumer-side subscribehandler code also changed separately for VOIP-1407, see the Event Subscriptions section above). The two cmds must stay in lockstep on this option — enabling it in only one would leave consumers with gaps depending on which process published. A topic publish failure is logged (`Could not publish the call event`); the caller gets no error, because `PublishEvent` returns nothing.

See [docs/domain.md](domain.md) for the per-event routing keys and the subscription-address overrides, and the monorepo `docs/plans/2026-08-27-voip-1404-global-topic-exchange-design.md` for the schema.
