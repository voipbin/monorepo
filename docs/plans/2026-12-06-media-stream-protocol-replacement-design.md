# Media Stream protocol replacement and push connection (VOIP-1750)

## 1. Ticket review (first section, see also the card comment)

Verdict: partially valid. Everything in the request is implementable. Corrections found while reading `origin/main` (f19f5ca42):

- Pull today is AudioSocket/TCP: Asterisk dials api-manager (`bin-api-manager/pkg/streamhandler/start.go:37-50`, `process.go:12-32`), the customer side is binary only (`handle.go:39`), `encapsulation` is optional in the OpenAPI of calls (`bin-openapi-manager/openapi/paths/calls/id_media_stream.yaml:13-18`, with a misplaced `- encapsulation:` key) and required in the OpenAPI of conferences with an example value (`mediasocket`) that the code does not know (`conferences/id_media_stream.yaml:13-19`, `convert.go:27-39`), and an empty `encapsulation` leaves the connection open without audio (unsupported error at `convert.go:39`, skipped by `continue` in `handle.go:49-52`). The documentation says the connection fails (`mediastream_overview.rst:83`).
- The documented "uni-directional streaming to a `wss://` URL" does not exist: `OptionExternalMediaStart` has no URL field (`bin-flow-manager/models/action/option.go`).
- The recording of injected audio needs `external_host=INCOMING` (Asterisk websocket channel), a progressing single call with a bridge, `speak=out` and `listen` none or in (`isCallBridgeEligible` in `bin-call-manager/pkg/externalmediahandler/start.go`).
- No service imports another service's `pkg/` today (api-manager imports `bin-call-manager/models` and the `bin-common-handler/pkg/requesthandler` client); pull (api-manager) and push (call-manager) need the same message handling.

## 2. Scope

Replace the Media Stream wire protocol without a version split (breaking change; nobody depends on the old one) and add a push connection.

Removed: the `encapsulation` query option of both `media_stream` endpoints and the three conversion formats of `streamhandler` (rtp, sln, audiosocket), the AudioSocket listener and the packet conversion code of api-manager. Kept unchanged: the `external_media_start` action (`external_host` mode), the `external_media` model and its `encapsulation` field (used by internal services), `call_join`, and the internal services' external media behavior.

Out of scope: 16 kHz, per-speaker separation inside one connection, recording of connect and conference calls, blocking push, reconnect, distributed stream state, DTMF, dead code cleanup.

## 3. Decisions

### 3.1 Transport: Asterisk websocket channel for pull and push

Both paths use the external media websocket channel (`external_host=INCOMING`, transport `websocket`, encapsulation `none`, connection type `server`, format `slin`), the same as the platform services. The relay dials `media_uri` of the created external media (subprotocol `media`) and waits for the `MEDIA_START` text frame (5 s). This makes the injected audio eligible for the `out` recording (condition list in section 6), gives `FLUSH_MEDIA` for `clear` and `MARK_MEDIA` for `mark` (`chan_websocket` since 22.8.0/23.2.0, already present in the production 23.5.0 image per the VOIP-1579 design doc; plain text control format, `MARK_MEDIA <id>` answered by `MEDIA_MARK_PROCESSED <id>` in queue order).

The eligibility condition of `isCallBridgeEligible` is not changed (it keeps the call_join path and the internal services untouched).

`FLUSH_MEDIA` works only in buffered mode (`chan_websocket.c` rejects it with an `ERROR` event in passthrough or unbuffered mode). Passthrough is forced for codecs whose `minimum_bytes` is 10 or less; `slin` (8 kHz) has `minimum_bytes` 160 per 10 ms (Asterisk `main/codec_builtin.c`; the value is not in `chan_websocket.c`), so the channel is buffered, and bin-pipecat-manager already uses `FLUSH_MEDIA` on this channel with `slin16`. 8 kHz `slin` with `FLUSH_MEDIA` is not used anywhere in this repository yet; if Asterisk answers `clear` with an `ERROR` event, the relay logs it and counts it (no fallback is added; it would show up in the post-deploy check). The relay logs and counts any `ERROR` event from Asterisk, and the post-deploy check verifies that `clear` does not produce one.

`api-manager` now has to reach the Asterisk websocket port (`ws://<internal address>:<port>/media/<id>`), a direction that does not exist today for this service (before, Asterisk dialed api-manager). The platform services already reach the same address from their containers. If the production network does not allow it, the fix is a network rule, not a code change (the relay is the same); the check is part of the post-deploy scenario and the report.

### 3.2 Where push runs

Push runs in bin-call-manager, which executes Flow actions. api-manager has no request queue listener and keeps stream state in process (VOIP-1442). One process holds both connections of a stream, so no state is shared between replicas. The stream ends when the Asterisk channel ends: the `external_media_stop` action and the end of the call both hang up the channel, which closes the Asterisk websocket, so a stop issued on another replica works without any shared state. A restart of the process drops its streams (documented limitation). Known race of push: `external_media_stop` reads the call's `ExternalMediaIDs` at the time of the action, so a stop that runs while the push setup (at most 15 s) has not registered the stream yet does not stop it, and a call that ends during the setup is only noticed when the Asterisk channel is created or dialed (the setup fails). This is documented. `external_media_stop` stops every external media of the call, including the ones started by internal services, and all of them share the limit of 5.

### 3.3 Shared relay package

`bin-call-manager/pkg/streamrelay` holds the message types, the relay loop, the customer URL validator and the two dialers. api-manager imports it. Alternatives: (a) `bin-common-handler`: not allowed, two consumers (admission rule); (b) a copy in each service: about 600 lines of protocol code that must stay identical for pull and push, a drift risk on a wire contract; (c) push in api-manager: impossible without a request queue listener (section 3.2). The import is the first service-to-service `pkg/` import (api-manager already imports `bin-call-manager/models`, and `bin-common-handler/pkg/requesthandler` is the sanctioned cross-service client). The package is a leaf that depends only on `gorilla/websocket`, `gofrs/uuid` and `logrus`, so it adds no call-manager runtime dependency to api-manager. If the maintainers reject the import, the fallback is (b) with a shared test vector file.

### 3.4 Option names and defaults

| Item | Name | Values / default |
|---|---|---|
| voice mode | `media_mode` | `json` (default), `binary` |
| listen direction (call only) | `direction_listen` | `none`, `in`, `out`, `both`; default `in` |
| speak direction (call only) | `direction_speak` | `none`, `in`, `out`, `both`; default `out` |
| custom value (push only) | `custom` | string, at most 256 bytes, echoed in `start` |
| push target (push only) | `url` | `wss://` URL, at most 2048 bytes |

Both directions `none` is rejected. Conference: `media_mode` only, directions fixed to `both`. The names `direction_listen` and `direction_speak` match the existing `external_media_start` options. Default `in`/`out` makes the injected audio recorded by default on an eligible call.

### 3.5 Push as a new action

New action `media_stream_start` (options `url`, `media_mode`, `direction_listen`, `direction_speak`, `custom`) instead of new options on `external_media_start`: that action has the raw `external_host` meaning and its fields (`encapsulation`, `transport`) would be mostly invalid together with `url`. Stop is the existing `external_media_stop` action (it stops all external media of the call, as documented today). The push stream is registered in `call.ExternalMediaIDs` through `callHandler.ExternalMediaStart`, so it counts toward the existing limit of 5 and is a target of `external_media_stop`. Non-blocking: the action validates the options synchronously and returns to the Flow immediately; the connection setup (customer dial 5 s, external media start, Asterisk dial) runs in a goroutine with a 15 s overall limit. A failure in the setup is logged with a reason (the per-call source of the reason is the call-manager log) and counted (`call_media_stream_push_total{result}`, an aggregate); the call and the Flow are not affected. An invalid option is a failed action: `ActionExecute` moves to the next action when the executor returns an error (`bin-call-manager/pkg/callhandler/action.go:145-149`). The goroutine uses a context detached from the request (`context.WithoutCancel`) with the 15 s limit. The per-call limit of 5 external media is checked synchronously before the goroutine starts (fast failure) and again in the goroutine right before the external media is created. The goroutine creates the external media with `externalMediaHandler.Start` and registers it with `AddExternalMediaID`; when the stream ends (or a setup step fails) it stops the external media on a detached context with a 5 s budget, which also removes the id from the call.

### 3.6 Message protocol (identical for pull and push)

Control messages are JSON text frames with an `event` field.

- VoIPBin to customer, once, first: `{"event":"start","stream_id":"<uuid>","reference_type":"call|conference","reference_id":"<uuid>","media_mode":"json|binary","format":{"encoding":"slin","sample_rate":8000,"channels":1},"direction":{"listen":"in","speak":"out"},"custom":"..."}`. `format` is linear PCM, 16-bit little endian, 8 kHz, mono.
- `json` mode, both ways: `{"event":"media","payload":"<base64 PCM>"}`. All frames are text. Binary frames from the customer are ignored.
- `binary` mode, both ways: raw PCM in binary frames. Text frames carry the control messages. Payload-bearing text `media` messages from the customer are ignored.
- Customer to VoIPBin: `{"event":"clear"}`: the audio that was sent and not yet played is discarded; audio sent after it is played.
- Customer to VoIPBin: `{"event":"mark","name":"<1-64 chars of A-Za-z0-9_.:->"}`; VoIPBin answers `{"event":"mark","name":"<same>"}` when the audio sent before the mark has been handed to the telephony core (not the same as audible at the far end). On `clear`, the marks that were not answered are answered immediately after the flush.
- VoIPBin to customer, once, last: `{"event":"stop","reason":"ended|error"}` and then a close frame and the connection is closed (2 s write deadline for each). `ended`: the media channel ended (call end, `external_media_stop`, conference end). `error`: a write failure to Asterisk or a queue overflow. If the customer closes first, the stream ends and nothing is sent.
- Unknown events and invalid messages are ignored and counted in the log. `speak=none` ignores customer audio; `listen=none` sends no audio to the customer.

### 3.7 Relay behavior

State and order. `start` is sent after both connections are up (push: customer and Asterisk dialed and `MEDIA_START` read; pull: Asterisk dialed and `MEDIA_START` read, then the relay sends `start`). Customer messages that arrive earlier wait in the socket and are read after `start`. When Asterisk closes first, the relay tries to send `stop` (reason `ended`) with a 2 s write deadline and a failed write is treated as a normal end. When the customer closes first, nothing is sent. A customer message above 64 KiB is closed by the library (`ErrReadLimit`) without `stop`.

Customer to Asterisk (one ordered path, one lock `astMu` that guards the queue, the carry, the play clock and the writes to the Asterisk socket):
- Writes to the Asterisk socket happen while holding `astMu`, one frame (or one control text) per lock turn, each with a 2 s write deadline. A `clear` takes the same lock, so it waits for at most the one write in flight, and nothing older can be written after the `FLUSH_MEDIA`.
- Reframing. In buffered mode Asterisk queues only whole frames of `optimal_frame_size` and drops the rest of a message (`chan_websocket.c:1104-1126`, a remainder is kept only in bulk mode). The frame size is the constant 320 bytes (`slin` 8 kHz, fixed by this protocol). The dialer checks the `MEDIA_START` text and logs a warning when it reports another `optimal_frame_size` or an unbuffered or passthrough channel; the relay keeps a carry buffer under `astMu` (it is dropped by `clear` in the same lock turn) and queues only whole frames. A `mark` pads the carry with silence to a whole frame (under 20 ms) so the tail of an utterance plays; otherwise a trailing partial frame waits for the next audio or mark.
- Pacing instead of Asterisk flow control. The writer sends frames in real time with a lead of 100 ms (5 frames): it keeps a play clock (the time the audio already written will finish) and sleeps, outside the lock, while the clock is more than 100 ms ahead. Order of one turn: sleep, take `astMu`, pop the head of the queue (a frame is never taken out before the sleep, so a `clear` that ran during the sleep leaves nothing to write), set `clock = max(clock, now)` (so a pause in the customer's audio, an underrun or a new utterance restarts at `now` and the first 5 frames go out at once, then one frame per 20 ms), write, `clock += 20 ms`. Asterisk's own queue therefore holds about 100 ms, never reaches its 1000 frame limit (a message above the limit is dropped silently, `chan_websocket.c:1028`), and the `MEDIA_XOFF` and `MEDIA_XON` events (`chan_websocket.c:144-146`) are ignored. The relay's queue is the playback buffer. It holds at most 30 s of audio; an overflow ends the stream with reason `error` (a customer that sends a long prompt in one burst must send it in pieces; this is documented, and it is the same order of limit as Asterisk's own 20 s queue). The reader never blocks on the queue, so `clear` is always read at once.
- `clear`: under `astMu`, discard the queue and the carry, reset the play clock to `now`, write `FLUSH_MEDIA`; release the lock; then answer, in order, the marks that were queued or sent and not answered (Asterisk drops its own pending mark frames on flush). With `speak=none` a `clear` is ignored.
- `mark`: name `[A-Za-z0-9_.:-]{1,64}`, duplicates allowed (answered in order), at most 64 unanswered marks (more are ignored and logged), invalid names ignored and logged. The relay sends Asterisk an internal id (`m<sequence>`), not the customer's name, and keeps the id-to-name map in a list guarded by `markMu`. An answer (from the event path or from `clear`) takes `custMu` first, pops the entry under `markMu` while holding it, writes the answer and releases both, so two answer paths cannot reorder the answers; an event for an id that is not in the list (for instance a late answer after a `clear`) is ignored, so no mark is answered twice and a new mark with a reused name is never answered by an old event. Lock order: `astMu` then `markMu`, or `custMu` then `markMu`; `astMu` and `custMu` are never held together. With `speak=none` a mark is answered at once. A mark is queued in the same ordered queue as the audio and is written to Asterisk by the writer after every frame sent before it (so the answer never precedes the audio). A mark whose padding frame would overflow the queue ends the stream.
- Invalid base64, odd or unknown messages are ignored and logged; the `media` fields beyond `payload` are not interpreted.

Asterisk to customer: no buffering. The reader goroutine writes each frame to the customer with a 5 s write deadline under the customer mutex. A customer that does not read stops this goroutine on the deadline (stream ends with `error`); until then the reader (which also handles the mark events) is delayed by at most that deadline, so a mark answer can be late by up to 5 s on a stalled customer; memory is bounded because nothing is buffered in this direction. Control frames (`start`, `mark`, `stop`, ping) use the same mutex. Text events from Asterisk (`MEDIA_MARK_PROCESSED <id>`, `ERROR ...`; `MEDIA_XOFF`, `MEDIA_XON` and the rest are ignored) are handled in the same reader.

Targets. `clear`: `FLUSH_MEDIA` is written to Asterisk as soon as the relay reads the message and the in-flight write (one frame, bounded by the 2 s write deadline, normally microseconds) completes. The up to 100 ms that Asterisk holds is discarded by the flush; only the frame already in the core (20 ms) still plays. A unit test with a fake Asterisk checks that no frame sent before `clear` is written after the `FLUSH_MEDIA`.

Liveness. Both sockets: ping every 20 s, read deadline 60 s renewed by any frame or pong. Customer message limit 64 KiB (a media message of 1 s of audio is about 21 KiB in `json` mode). Every end path (customer close, Asterisk close, error, context cancel) closes both sockets and ends all goroutines of the stream; a test counts goroutines before and after. The caller also calls external media stop (best effort) so the record is removed; a call that ends hangs up the external media channel (`bin-call-manager/pkg/callhandler/bridge.go` `hangupExternalMembers`), which closes the Asterisk socket.

Setup budget (push): customer dial 5 s (TCP, TLS and upgrade together, `HandshakeTimeout`), external media start 3 s, Asterisk dial and `MEDIA_START` 5 s, overall 15 s. The log line of a failed setup names the step. A setup that fails after the external media was created stops it and closes the customer socket. The setup goroutine is started before the Flow moves on; if moving on fails, the action fails but the stream stays up and ends with the call or `external_media_stop`. A stalled customer can delay the end of the stream by up to the data write deadline plus the stop and close frame deadlines (about 9 s); the Asterisk side is closed first, so audio stops at once. Concurrent setups of the same call can exceed the limit of 5 by the number of concurrent setups (the check and the registration are not atomic; the actions of one call run one after another, so this needs several pushes started within the same setup window; accepted).

Memory. At most 30 s of queued audio per stream (480 KB) and only when a customer sends faster than real time; the worst case is bounded by the number of streams (5 per call). No per-process limit is added (no measured signal; trigger: memory growth observed with streams in use).

### 3.8 Customer URL validation (push)

Synchronous, before the goroutine starts: `wss` scheme only, non-empty host, no userinfo, length limit, port 1 to 65535, and a literal IP host is checked against the blocked ranges (no DNS lookup in this step).

At connection time the dialer checks the actual address in the `Control` hook of `net.Dialer` (called for every resolved address, so it covers DNS rebinding and several A records): loopback, private (RFC 1918), link-local, CGN, IETF and documentation ranges, benchmarking, reserved (240/4), broadcast, multicast (224/4 and ff00::/8), unspecified, unique local and link-local IPv6, 0.0.0.0/8 as a whole, IPv4-mapped IPv6 (Go matches it with the IPv4 ranges), and the IPv6 transition ranges (NAT64 64:ff9b::/96 and 64:ff9b:1::/48, 6to4 2002::/16, Teredo 2001::/32), where an embedded IPv4 address is also checked as IPv4. A string that does not parse as `ip:port` in the hook is rejected (fail closed). The webhook validator has a smaller list (no multicast and no transition ranges); this one is the superset. Dialer settings: `Proxy` nil (an environment proxy would make the hook check the proxy address), TLS minimum 1.2 with certificate and host name verification, `HandshakeTimeout` 5 s, redirects are not followed. Failure is reported as a setup failure with a reason, in the call-manager log only (a customer cannot see it; this is a documented limitation). The check is a third copy of the webhook and MCP validators (different purpose: connection address check on a websocket dialer); promoting a shared validator to `bin-common-handler` is a separate change and is not done here.

### 3.9 Pull validation

`media_mode`, `direction_listen`, `direction_speak` are validated before the websocket upgrade and a bad value is answered with HTTP 400 (today validation happens after the upgrade). Permission and direct-access rules are unchanged.

## 4. Open measurements (cannot be measured before the change is deployed)

The platform has no staging environment and the new endpoint does not exist before the merge, so these are verification items for the post-deploy QA scenario and the VOIP review:

- U2: whether snoop `both` is one mixed channel (Asterisk behavior; documented as mixed).
- U3: recording of injected audio on the call bridge path (same mechanism as the existing call bridge path that internal services use; the test is a post-deploy check).
- `MARK_MEDIA`/`MEDIA_MARK_PROCESSED`: unlike `FLUSH_MEDIA` (measured in production in the VOIP-1579 design doc), this feature has no production measurement anywhere in this repository; the post-deploy scenario must send a `mark` and confirm the answer and its ordering relative to `clear`.
- U6: `call_bridge` listen handling: only the call channel is a bridge member in an eligible call, so the external media hears the remote party (`in`). Two streams with `speak=out` on the same call bridge hear each other, and the same applies when a push stream and an internal injector (AI builder's `ai_talk`/speechgather, pipecat, tts) are both `speak=out` on the same call bridge at once; this was already an accepted, unobserved limitation in the VOIP-1579 design, and push makes it reachable by a customer Flow rather than only by internal services, so it is more likely to surface (documented limitation, not a new mechanism).
- Network reachability from api-manager to the Asterisk websocket port (the platform services already do this from their containers).

## 5. Files

- `bin-call-manager/pkg/streamrelay/` (new): `message.go`, `relay.go`, `dial.go`, `urlvalidator.go` and tests.
- `bin-call-manager/pkg/callhandler/`: action `media_stream_start`, push setup, metric.
- `bin-flow-manager/models/action/`: type, option, registry, meta, media-type map, validation.
- `bin-api-manager/pkg/streamhandler/`: rewritten on the relay (convert, handle, process, stream and the AudioSocket listener removed); `pkg/websockhandler/media_stream.go`, `pkg/servicehandler/call.go` and `conference.go`, `server/calls.go` and `conferences.go`, `cmd/api-manager`.
- `bin-openapi-manager/openapi/`: both `id_media_stream.yaml`, the Flow action type and option schema; regenerated types.
- `bin-api-manager/docsdev/source/`: mediastream*.rst, flow_struct_action.rst, call_overview.rst, conference_overview.rst, recording_overview.rst and the rebuilt HTML.
- Service docs (`docs/`) of call-manager and api-manager where the source drives them.
- Checked and updated only if they mention the removed behavior: `architecture_deployment.rst`, `ai_overview.rst`.
- Reported, not changed (other repositories): OpenAPI copy and `llms.txt` links in monorepo-javascript, the `external_media_start` editor node and type copy in square-admin, the action list fixture and the path lists in monorepo-monitoring.

## 6. Recording condition (to document)

Injected audio is in the `out` recording when all hold: external media on the websocket channel (always true now), `direction_speak=out`, `direction_listen` is `none` or `in`, the call is progressing at the time the stream starts, the call has a bridge, and the call is a single call (not in a conference, not a connect leg, not a groupcall leg). Otherwise the stream works but injected audio is not in the recording. Push started before the call is answered is not recorded.

## 7. Verification

Unit tests with fake Asterisk and fake customer websocket servers for both modes, clear ordering, marks, backpressure, overflow, validator, push setup failure paths (invalid option, SSRF target, customer dial failure), pull option validation (4xx before upgrade), action registry coverage. Verification workflow for call-manager, flow-manager, api-manager, openapi-manager. Not verified here: real Asterisk behavior and recording content (no staging; post-deploy scenario).
