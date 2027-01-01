# Domain: bin-call-manager

## Domain Entities

### Call

The core telephony resource. Represents one SIP leg or WebRTC connection tracked from dial to hangup.

Key fields: `channel_id`, `bridge_id`, `confbridge_id`, `status`, `type`, `direction`, `source`, `destination`, `recording_id`, `groupcall_id`, `chained_call_ids`, `action` (current flow action), `mute_direction`, `hangup_by`, `hangup_reason`.

Types: `flow` (executing a call-flow), `conference` (joined a conference), `sip-service` (pre-defined SIP service destination).

Directions: `incoming`, `outgoing`.

### Chained calls and transfer

A call hangs up its `chained_call_ids` when it ends. A transferer is the exception. `bin-transfer-manager` records a transfer mark on the transferer call (`Data`: `transfer_type`, `transfer_confbridge_id`, `transfer_flow_id`; internal, not in the webhook) before the call can end. When a call with a mark ends, the chained calls which are answered participants of the marked confbridge stay. For an `attended` transfer they stay only when an answered participant runs the flow of the transfer, that is, the transfer target has joined. The confbridge must be of type `connect`. The decision reads the database, and any failed read hangs up every chained call. `master_call_id` and `chained_call_ids` are not changed, so a participant add whose master call has ended uses the other party of the confbridge as the master of the new leg.

A transferer which entered a queue directly is not covered: queue-manager removes the confbridge when that call leaves.

### Confbridge

An Asterisk conference bridge joining one or more calls. Each confbridge owns the `ChannelCallIDs` map (asterisk channel → call UUID), its own `RecordingID`, and a list of `ExternalMediaIDs`.

Types: `connect` (auto-terminates when only 1 leg remains), `conference` (persists until explicit terminate).

Statuses: `progressing`, `terminating`, `terminated`.

Flags: `no_auto_leave` (blocks auto-leave for connect type), `push_ring` (the confbridge belongs to a push ring session).

A confbridge has at most one recorded Asterisk bridge (`bridge_id`). A join creates it when there is none or it is gone. Joins that overlap, also on different replicas, may each create a bridge; only one is recorded, with an update that requires `bridge_id` to still hold the value the join judged and the confbridge not to be `terminating`, `terminated` or deleted. The other joins discard their bridge (row ended first, then deleted in Asterisk) and join the recorded one. One join creates at most 3 bridges and starts no new attempt after 10 seconds. A join that would need a new bridge for an ending confbridge fails. The bridge and status decisions of join, the arrival of the join channel, termination and `BridgeDestroyed` read the database, not the cache. A destroyed bridge that is not the recorded one does not end the confbridge. See [the design](plans/2026-12-28-confbridge-single-bridge-design.md) for the remaining limits.

### Channel

An Asterisk channel: a single media endpoint (SIP leg or WebRTC). Managed by `pkg/channelhandler`. Channels map to Calls; their lifecycle events (`StasisStart`, `StasisEnd`, `ChannelStateChange`, `ChannelDestroyed`) drive call status updates.

### Bridge

An Asterisk bridge that connects channels for media mixing. Managed by `pkg/bridgehandler`. Bridges are created for confbridges; `ChannelEnteredBridge` / `ChannelLeftBridge` ARI events trigger confbridge participant updates.

### Recording

A recording session attached to either a Call or a Confbridge (`reference_type`: `call` | `confbridge`).

Statuses: `initiating`, `recording`, `stopping`, `ended`.

Format: `wav`. Filenames tracked in the `filenames` slice for multi-segment recordings.

### ExternalMedia

A WebRTC or RTP stream injected into a call or confbridge. Carries transport/encapsulation configuration and tracks the Asterisk `channel_id` and `bridge_id` used to splice it in.

Reference types: `call`, `confbridge`, `call_join`.

`call_join` is internal (RPC from tts-manager and, through the streaming handler, transcribe-manager for the interpretation feature only; no public API creates it). `reference_id` is the call id. The call must be `progressing`, have a bridge and a confbridge, and own exactly one non-deleted join channel (type `join`) in its call bridge; otherwise the start fails. A snoop is created on that join channel in its own mixing bridge and the external media is started there. Exactly two direction pairs are accepted: (listen `none`, speak `out`), a whisper-only snoop that injects audio towards the confbridge side, and (listen `in`, speak `none`), a spy-in-only snoop that reads the audio the join channel receives (the speech recognition tap of the in direction of an interpretation). Every other pair (in and out, none and none, both) is rejected before anything is created, and the snoop and the stored record always carry the requested directions. A call can have several `call_join` external media at once (one per direction); each is cleaned by its own id. The join channel lookup is exposed as `FindJoinChannel` and is also used by the `join_volume` route, which sets `VOLUME(RX)` on the join channel (the audiohook order of Asterisk is spy, then whisper, then manipulate, so the spy reads the original audio before the volume change). A missing join channel is a success for the restore (gain 0) and an error otherwise; a hung up call is a success. The join channel is found from the channel ids of the call bridge (primary key reads, no list query on the channel table). A start that finishes after its budget (2.8 seconds, shorter than the 3 second request timeout of the callers) is dropped: the external media, the snoop channel and the snoop bridge are removed and the start fails. The log line `The call_join start finished` carries the result and the duration of every step. Nothing belonging to any other call is read or changed. The `call.ExternalMediaIDs` list is not used for `call_join`; stop and cleanup go through the external media id and the existing snoop cleanup.

### GroupCall

Coordinates simultaneous outbound calls to multiple destinations, implementing ring strategies.

Ring methods: `ring_all` (dial all at once), `linear` (dial one at a time through the list).

The groupcall of an agent is `ring_all` with the agent as its destination. A `ringall` agent gets one chained call or groupcall per address. A `linear` agent with two or more addresses gets one chained `linear` groupcall with all of them (at most 10), owned by the agent. A linear groupcall with a master call dials no further destination once a leg of the same connect has answered.

Answer methods: `hangup_others` (when one answers, hang up the rest), `none` (do nothing).

Statuses: `progressing`, `hangingup`, `hangup`. `hangup` is final.

Nested groupcalls (agent and extension destinations among several) talk to each other with three RPCs:

| Message | Direction | Effect |
|---|---|---|
| `answer_groupcall_id` | child to master | The master writes `answer_groupcall_id` and the child's `answer_call_id` in one conditional write, so every level holds the call that really answered. The first answer wins; a late call or branch is hung up. |
| `hangup_others` | master to the answered child | Hang up everything which did not answer. Children which did not answer get a full `hangup`. |
| `hangup_groupcall` | child to master | Counts the master's `groupcall_count` down. |

The answer and the next linear dialing are conditional writes (`dbhandler.ErrGroupcallNotUpdated` when refused), and a groupcall get always reads the database, not the cache.

### Caller ID privacy (`anonymous`)
An incoming call whose SIP `Privacy` header contains `id` or `user` is created with `Data["caller_id_privacy_requested"]="true"` (internal, not in the webhook). When an outgoing `tel` call with the option `auto` (or empty) has a master call, `CreateCallOutgoing` reads it and hides the caller ID if `Call.IsCallerIDPrivacyRequested()`. A master call that does not exist means nothing is inherited; any other lookup failure creates no call. `bin-flow-manager` does the same for a `call` action that is not chained, passing `yes_tel` (internal: hide on `tel` destinations only; `yes` would also show "Anonymous" in the agent app notification).

### Dial timeout override
`POST /v1/calls`, `POST /v1/calls/<id>` and `POST /v1/groupcalls` accept `dial_timeout` in milliseconds: `0` or absent is the default (60 s), otherwise 5000 to 120000 (rounded up to whole seconds), anything else is refused with `INVALID_DIAL_TIMEOUT` before anything is created. A call keeps it in `Data` and passes it to the channel as a stasis argument, so a route failover uses the same value. A groupcall stores it (`call_groupcalls.dial_timeout`) and passes it to every leg, nested groupcall and linear destination. It is a request only field: it is in no API response or webhook. Flow actions, transfers, queues, AI tools and participant adds use the default. The recovery dial is not affected, and the join dial only for the caller of a `connect` to a linear agent (see below).

### DialRouteStats (derived, not stored)
`dialroutestat.Stats` (`models/dialroutestat`) is the answer of `POST /v1/calls/dialroute-stats`: `total` (calls that ended on the routes, `cancel` hangups and calls with the `provider_diagnosis` metadata excluded), `answered` (calls with `tm_progressing`) and `hangup_reasons` (count per reason, a missing reason is `none`). A call is counted for the route in its `dialroute_id` at the end, which is the last route tried after a failover. Only outgoing tel calls have a `dialroute_id`. A failure on an earlier route of a call that failed over is not counted for that route, so the failed share can read low. `dialroute_id` has no index: the query is bounded by the `tm_create` window, the id limit and the per replica concurrency limit.

### DialSpec (derived, not stored)
What an outgoing call to a provider puts on the wire, built by the pure function `callhandler.BuildDialSpec(provider, target)`: `request_uri` (`sip:<tech_prefix><target><tech_postfix>@<hostname>;transport=udp`), `dial_string` (`pjsip/<endpoint>/<request_uri>`), `headers` (applied provider tech headers, sorted by name), `skipped_headers` (names of refused tech headers), `codecs` and `codec_header` (the internal `VBOUT-CODECS` header, absent when codecs are empty or contain CR/LF). The real dial (`createChannelOutgoing`) and `POST /v1/dial-previews` both use it, so the provider derived part of the preview (request URI, tech headers, codec header) can not differ from the real call. What the call adds on its own (caller id and PAI, the call metadata codecs, transport variable) is not part of the preview.

### RTP Stats (derived, not stored)
Packet counters read from RTPEngine for a live call (`GET /v1/calls/<id>/rtp-stats`): `available`, `inbound_packets` (from the provider), `outbound_packets` (from Asterisk), `codec`. `available` is false for an incoming call (the `from_tag` side is then the provider, so the directions could not be told apart), when the channel has no RTPEngine address or RTPEngine returns no statistics. RTCP streams are not summed; how RTPEngine marks them is not verified against a live instance.

### PushRing (cache only)

A push ring session owns the ring window of an incoming extension call that the mobile app of the agent can answer through a push notification while the registered SIP legs ring. The session lives only in Redis (`call:pushring:*`, `call:pushticket:*`), every state change is a single Lua script, and the keys expire after the window plus the redundant expire delay. Each device gets a one-time join ticket (`direct.` plus 32 hex characters) that is stored as a sha256 hash and claimed on the incoming direct INVITE. The first path to enter the confbridge wins; the others are cancelled when the window ends.

The call created from a join ticket records the session id in its metadata under `push_ring_session_id`. The value is the `cancel_key` of the push notification, so the app finds its own call in `GET /v1.0/service_agents/calls` by an exact match; a call without the key is not a push ticket join call. The key is an identifier only and is set only when the call is created.

### Group ring (cache only)

A group ring rings the mobile app of one agent by push for one groupcall with an `agent` or `extension` destination (queue, call to an agent, transfer, add participant, API). It lives in Redis (`call:groupring:*`) with the states open, claimed (an app answer is being turned into a call) and closed, each change one Lua script. While it is not closed, the groupcall does not end or advance, even with no leg; a group ring never hangs up a master call or a confbridge. An agent has at most one open ring. The call the app answers is a normal leg of the groupcall (direction outgoing, metadata `push_ring_session_id` = ring id) which wins the groupcall before its channel is answered. The ring ends at the window end (up to 60 s), when every push fails, when the groupcall is answered or hung up, when the master call hangs up, or when a SIP contact is busy or declines and no other is left. Sessions of a single extension `connect` keep their own logic above; the groupcall layer skips them.

See [the design](../../docs/plans/2026-12-29-groupcall-push-ring-design.md).

### Connect wait (cache only)

A create calls request with `connect=true` and a master call records, after every destination was tried, what the master call waits for: the direct calls and top level groupcalls of the temporary flow of the connect (`call:connect:<flow id>`). Whenever a leg or groupcall ends, and when every push of a session fails, `pkg/connecthandler` judges the record. The master call is released only when every recorded leg has ended, nothing was answered, no push ring window can still be answered, the caller is still waiting for this connect, nobody else is in the confbridge and no attended transfer is ringing into it. A failed lookup releases nothing, so the dial timeout of the join channel stays the upper limit. It is 60 seconds, except when a destination is an agent with `ring_method` `linear` and two or more addresses: then it is the longest `addresses (at most 10) * ring seconds` of those agents plus 30, when above 60, stored under `call:connect:join:<confbridge id>:<call id>`.

The release terminates the confbridge, so the flow of the caller continues with its next action. An incoming call whose connect flow was made by the server to reach an extension or an agent (marked in the internal `data` of the call) is first ended with a response which tells why: 486 when a leg was busy, else 603 when a leg declined, else 480.

See [the design](plans/2026-12-28-voip-1869-release-caller-on-callee-failure-design.md) for the known limits.

### OutboundConfig

Per-customer configuration for outbound dialing: source number override, permitted codec list, and SIP-provider constraints. Looked up at call creation time.

An outgoing call that is refused before it is placed returns a typed error of the domain `call-manager` (`models/call/reason.go`), so that the API answers a 4xx or 503 with a reason and not a 500: `DESTINATION_NOT_WHITELISTED`, `IDENTITY_VERIFICATION_REQUIRED`, `CUSTOMER_NOT_ACTIVE`, `INSUFFICIENT_BALANCE`, `NO_ROUTE_AVAILABLE`, `SOURCE_NOT_OWNED`, `SOURCE_REQUIRED`, `DEFAULT_SOURCE_INVALID`, `SOURCE_LOOKUP_FAILED`, `OUTBOUND_CONFIG_UNAVAILABLE` and `BILLING_UNAVAILABLE`. `CreateCallOutgoing` never returns a nil call without an error; `CreateCallsOutgoing` keeps the first such error of a tel or sip destination (and the groupcall `EXTENSION_NOT_REGISTERED`) when every destination fails. The destination whitelist is stored in lowercase.

### SIP Domains (incoming call classification)

Incoming calls all hit the same Asterisk context; the requested SIP domain (Kamailio's `VB-Domain`, delivered via Stasis data) determines the incoming call type. Domain values derive from `PROJECT_BASE_DOMAIN` (`pkg/projectconfig`, exposed through `models/common`):

| Domain pattern | Incoming call type |
|----------------|--------------------|
| `conference.{base}` (exact) | conference |
| `pstn.{base}` (exact) | pstn |
| `sip.{base}` (exact) | sip |
| `*.trunk.{base}` (suffix) | trunk |
| `*.reg.{base}` (suffix) | registrar |

The old `*.registrar.{base}` suffix is NOT accepted: the VOIP-1385 cutover removed legacy acceptance deliberately (downtime during the cutover window was accepted), so such domains classify as none and are rejected.

`common.ParseSIPURI` is a pure `<extension>@<domain>` textual split; it carries no uuid parsing and no suffix knowledge. Callers resolve the domain (realm) to a customer via registrar-manager.

## Key Business Rules

1. **Call status transitions are one-directional**: calls progress through `dialing → ringing → progressing → terminating/canceling → hangup`. `ringing` is optional: an answer can move a `dialing` call to `progressing`. The `IsUpdatableStatus` function enforces valid transitions; backwards or lateral jumps are rejected. Hang up and the operator CLI check it (or force the status) before an unconditional write.
   The Ringing and Up events of one channel are processed concurrently (VOIP-1860), so the event path does not rely on that check alone:
   - The handlers branch on the state of the event, not on the state read back from the channel. An `Up` channel is never written back to ringing.
   - `ringing` is written only while the call is `dialing`, `progressing` only while it is `dialing` or `ringing`, each as one conditional statement. Only the writer which changed the row publishes the event and runs the actions of the transition. A Ringing which cannot move the call (late, repeated, second failover channel) does nothing and is not an error.
   - Values used after a write are read from the DB. The Ringing processing checks the cache against the DB after filling it, so it does not leave `ringing` cached over an answer.
   - A call with `early_execution` starts its flow once: at ringing, or at answer when the call never entered ringing (`tm_ringing` unset).

2. **ARI events are the source of truth for channel state**: the service does NOT poll Asterisk. All state changes originate from `asterisk.all.event` queue messages processed by `pkg/arieventhandler`. The database and Redis cache are updated reactively.

3. **Confbridge auto-termination**: a `connect`-type confbridge is automatically terminated when only one channel remains (the last participant left). A `conference`-type confbridge persists until an explicit `/terminate` request is received. The `no_auto_leave` flag overrides auto-termination for connect type.

4. **Recording exclusivity per resource**: each call or confbridge may have at most one active `recording_id` at a time. A second `recording_start` on the same resource is rejected while the first recording is active. Multiple completed recordings are accumulated in `recording_ids`.
   A call recording that ends on its own (end of silence, duration, end key) releases the call's `recording_id` when its Finished event is handled, only if the call still holds that recording's id. A recording that is already `ended` is never moved back to `stopping`. `recording_start` on a call that is not yet progressing answers it and waits a bounded time (2 seconds) for the progressing status before starting; it fails if the call does not get there.

5. **ExternalMedia splicing**: when external media is added to a call or confbridge, a dedicated snoop channel and bridge are created in Asterisk to route media to the external endpoint. The `bridge_id` and `channel_id` fields on `ExternalMedia` track these Asterisk objects. Exception: a platform-internal external media (host `INCOMING`, speak `out`, listen `none` or `in`) on a plain progressing call (not a conference, connect or groupcall leg) joins the call's own bridge directly with no snoop channel, so injected audio is recorded in the `out` recording; its `bridge_id` is then the call bridge, which is owned by the call and is never destroyed when the external media leaves.

6. **GroupCall answer semantics**: when `answer_method = hangup_others`, the first call to answer causes all other in-progress calls in the group to be hung up. The `answer_call_id` is set to the answering call, and `answer_groupcall_id` identifies the nested group that answered (for linear/nested strategies).

7. **Cache is write-through**: every write to MySQL (call create, update, delete) is also mirrored to Redis. ARI event processing uses Redis for low-latency lookups before falling back to MySQL.

8. **Hangup reason is computed, not stored at creation**: `HangupReason` is derived from `direction`, `lastStatus`, and the Asterisk `ChannelCause` code via `CalculateHangupReason()`. This ensures the reason accurately reflects what happened in the media layer, not what the caller requested.

9. **Outbound calls use dial routes with failover**: outgoing calls carry a `dialroutes` list ordered by preference. The `dialroute_id` field tracks which route is currently active. If a route fails, the next route is tried until the list is exhausted.

10. **Recovery from Homer**: `RecoveryStart` (automatic on an Asterisk container death, or the manual `/v1/recovery` endpoint) re-INVITEs a call's SIP dialog from a live Asterisk, using the dialog reconstructed from the Homer SIP capture. It runs unconditionally for every qualifying call, on both entry points, with the VOIP-1556 selection and skip rules as the only gating logic. Since VOIP-1556 it recovers answered single-leg calls only: live, answered channels with a SIP Call-ID whose call is `progressing` and has no confbridge, chained, master, groupcall or external media relation; a Redis claim (`call:recovery:<call id>`, 180 s) allows one recovery leg per call. The recovery channel (context `call-recovery`, type `call`) only dials; when the remote answers, the call is switched to it with a conditional update (still `progressing` and owned by the old channel), then bridged and its current action runs again. A `progressing` call's hangup is recorded only by the destroy of the channel that owns it at that moment.

11. **Registrar/trunk customer resolution is lookup-based and fail-closed**: an incoming registrar-domain call resolves its customer via registrar-manager (`RegistrarV1CustomerDomainGetByRealm` with the full realm); trunk-domain calls resolve via `RegistrarV1TrunkGetByDomainName`. No customer uuid is ever parsed out of the domain string. An unknown realm or a lookup failure rejects the call (hangup with no-route-destination). The `ContactStatusChange` ARI handler resolves the customer through the same realm lookup; an unknown realm there logs a warning and skips the contact refresh instead of failing the event loop.

12. **Add participant**: `POST /v1/calls/{id}/participants` turns a two-party call into a three-party call. The call must be `progressing` and in a `progressing` `connect` confbridge with exactly two channels. The checks run in this order: the address (type `extension`, with the extension id as the target and the number as the target name), the call, the confbridge, then a Redis claim (`confbridge:participant_add:<confbridge id>`, 90 s: the 60 s dial timeout plus 30 s for the join) that is taken fail-closed after every validation and before the first side effect. A temp flow with a single `confbridge_join` action and a ring-all groupcall to the extension create the new leg, which gets the master call of the original call (never the original call, so the new leg survives the agent leg). The claim and the temp flow are removed when the flow or the groupcall could not be created; after the dial started, the claim stays until its ttl. Existing legs are never put on hold or muted. The response is the groupcall: its call rows are created after the response, one leg per registered contact of the extension. When the call ends: if the customer leg is the master (queue inbound), the customer leaving ends the call and the agent leaving keeps the customer and the new party; if the agent placed the call (no master), the agent leaving ends the other leg and then the confbridge, so the new party is ended too. In both cases a `connect` confbridge ends when one channel is left.
13. **Action next**: a natural request sets `ActionNextHold` while flow-manager is asked for the next action. If that request fails, the hold is released (nothing is in flight), so a later trigger can send a new request. A forced request (`POST /v1/calls/{id}/action-next` with `force`) may carry `target_action_id`: it is ignored when the call's current action already is that action, so a move the call made by itself is not repeated.

## Published Events

Every event below is published only to the global topic exchange `bin-manager.event`, with the routing key `call-manager.<resource>.<subscription-id>.<action>`. The third key segment is the *subscription address*: the id by which subscribers address the stream, which is not always the payload's own id.

| Event | Data type | Subscription address |
|---|---|---|
| `call_created` / `call_updated` / `call_deleted` / `call_hangup` | `*call.Call` | own id |
| `call_dialing` / `call_ringing` / `call_progressing` / `call_terminating` / `call_canceling` | `*call.Call` | own id |
| `call.outbound_whitelist_rejected` | `*call.OutboundWhitelistRejectedEvent` | `call_id` (override) |
| `dtmf_received` | `*dtmf.DTMF` | `call_id` (override) |
| `confbridge_created` / `confbridge_deleted` / `confbridge_terminating` / `confbridge_terminated` | `*confbridge.Confbridge` | own id |
| `confbridge_joined` / `confbridge_leaved` | `*confbridge.EventConfbridgeJoined` / `*confbridge.EventConfbridgeLeaved` | confbridge id (promoted from the anonymous embed) |
| `groupcall_created` / `groupcall_progressing` / `groupcall_hangup` / `groupcall_deleted` | `*groupcall.Groupcall` | own id |
| `recording_started` / `recording_finished` | `*recording.Recording` | own id |

The `call_dialing` … `call_canceling` group is emitted from the `mapEvt` status→event table in `pkg/callhandler/db.go`; the event type is chosen at runtime from the updated call status, so all five branches share one payload type and differ only in the key's action segment.

`call.outbound_whitelist_rejected` is the one dot-separated event type. `eventtopic.RoutingKey` rewrites every `.` to `_` before splitting, so it normalizes to resource `call` + action `outbound_whitelist_rejected` and lands in the same namespace as the call lifecycle events — it does not leak an extra key segment.

A key that is pressed during an AI talk (the current action joins a confbridge of the AI) is passed to the verification of flow-manager first. A consumed key is not written to the call digit variables and no action uses it; the `dtmf_received` event carries a `verification` field. When flow-manager or the confbridge cannot be read, the key is consumed without an outcome; a flow-manager without the verification route (404, during a deploy) leaves it a normal key. The key is not logged.

### Subscription-address overrides

`DTMF` and `OutboundWhitelistRejectedEvent` implement `eventtopic.SubscriptionIdentifier` (pointer receiver) returning `CallID`:

- **`dtmf.DTMF`** — `pkg/callhandler.digitNotifyDTMFEvent` mints a fresh uuid for every digit event, so the own id is a well-formed but unbindable address. Falling back to it would produce keys no instance binding ever matches, with no runtime metric able to detect it.
- **`call.OutboundWhitelistRejectedEvent`** — carries no top-level `id` at all. It replaced an inline `map[string]interface{}` in VOIP-1405 with an identical JSON key set; `PublishEvent` requires the interface, which a plain map does not implement, so a map does not compile there.

Everything else keeps its own id as the address deliberately. `Recording` in particular: the download/stop APIs are recording-id keyed and the id returns from the start RPC, so it is pre-bindable; call-axis followers use the type-level pattern instead. Confbridge, groupcall and recording are independently addressable resources, so `call-manager` does not collapse its namespaces onto a single address the way `transcribe-manager` does.

The exact key for every event type above is pinned by `models/call/routingkey_golden_test.go`.

## State Machines

### Call Lifecycle

```mermaid
stateDiagram-v2
    [*] --> dialing : call created (outgoing)
    [*] --> ringing : SIP 180 received (incoming)
    dialing --> ringing : SIP 180 Ringing
    ringing --> progressing : call answered (StasisStart / SIP 200)
    dialing --> progressing : answered without (or ahead of) ringing
    dialing --> canceling : caller hangs up before answer
    ringing --> canceling : caller hangs up before answer
    dialing --> terminating : network error / all routes failed
    ringing --> terminating : callee rejects
    progressing --> terminating : either party hangs up
    canceling --> hangup : cancel complete
    terminating --> hangup : termination complete
    hangup --> [*]
```

### Confbridge Lifecycle

```mermaid
stateDiagram-v2
    [*] --> progressing : confbridge created
    progressing --> terminating : terminate request OR (connect type + 1 channel left)
    terminating --> terminated : all channels removed
    terminated --> [*]
```

### Recording Lifecycle

```mermaid
stateDiagram-v2
    [*] --> initiating : recording_start received
    initiating --> recording : RecordingStarted ARI event
    recording --> stopping : recording_stop request OR call/confbridge hangup
    stopping --> ended : RecordingFinished ARI event
    initiating --> ended : RecordingFailed ARI event
    recording --> ended : RecordingFailed ARI event
    ended --> [*]
```

## Destinations given by a flow

- `play`: before a URL is handed to Asterisk, `Play` requests it and every URL it redirects to (at most 8), with public addresses only, 3 seconds for the whole action and no proxy. Asterisk gets the URL as the customer wrote it. A URL whose first server refuses the connection is still handed over, so that a cached file keeps playing while the server is down. TTS playback (`talk`) does not go through this check. The check makes the play action slower by the response time of the URL.
- `external_media_start`: `external_host` is resolved once and Asterisk gets the checked IP address and port. With the `websocket` transport only `INCOMING` is accepted (or an empty value with `connection_type` `server`). Calls from other services are not affected.
