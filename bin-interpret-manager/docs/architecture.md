# bin-interpret-manager Architecture

## Component Overview

`bin-interpret-manager` runs real-time voice interpretation of two party (connect) calls, one session per speaking call. It owns the session and the utterance store, and the orchestration speech to text -> translation -> text to speech, the events and the usage counters. The session state is kept in MySQL as a compare-and-set state machine; Redis only holds helper keys.

```
cmd/interpret-manager/   - Daemon entry point (cobra/Viper)
cmd/interpret-control/   - Migration CLI (database only)
internal/config/         - Flags and environment variables
models/interpret/        - Session model, options, statuses, end reasons, events, webhook message
models/utterance/        - Utterance model, events, webhook message
models/language/         - Supported languages
pkg/dbhandler/           - MySQL access, compare-and-set transitions, rotation and reaper queries
pkg/cachehandler/        - Redis helper keys (call reservation, confbridge session set, transcribe, echo)
pkg/interprethandler/    - Orchestration (start, end, rotation, reaper, utterances)
pkg/listenhandler/       - RPC router
pkg/subscribehandler/    - Event consumer
pkg/translatehandler/    - Translation API client
migrations/              - Embedded golang-migrate SQL files
```

## Request Routing

Requests arrive on the RabbitMQ queue `bin-manager.interpret-manager.request`. Routes: `/v1/interprets` (POST, GET), `/v1/interprets/confbridge` (POST), `/v1/interprets/stop` (POST), `/v1/interprets/<id>` (GET, DELETE), `/v1/interprets/<id>/stop` (POST) and `/v1/interprets/<id>/utterances` (GET).

### Events Subscribed

The queue `bin-manager.interpret-manager.subscribe` is bound to `bin-manager.event` with one pattern per event type of call-manager (`confbridge_joined`, `confbridge_leaved`, `confbridge_terminated`, `call_progressing`, `call_hangup`), transcribe-manager (`transcript_created`, `transcribe_speech_started`, `transcribe_speech_ended`, `transcribe_done`, `streaming_stopped`) and customer-manager (`customer_deleted`).

### Events Published

Published on `bin-manager.event`: `interpret_created`, `interpret_ended`, `interpret_deleted`, `interpret_utterance_created`, `interpret_utterance_failed`. The subscription address of every one of them is the session id (`Interpret.EventSubscriptionID`, `Utterance.EventSubscriptionID`).

## State machine

`initiating -> starting -> progressing -> ending -> ended|failed`; `initiating|starting|progressing -> ending` on any end trigger. `failed` is terminal when the end reason is `failure` or `start_failed`, `ended` otherwise. Every transition goes through `dbhandler.InterpretStatusCAS`, which returns true for the one caller that moved the row. The transcribe rotation uses `InterpretRotateLease` (claim) and `InterpretRotateCommit` (generation compare-and-set), the reaper uses `InterpretReapCandidates` and `InterpretClaimStuck`.

## Per call sessions and the unbound peer row

A session is one call (`call_id`). A connect creates the origin row (its `call_id` known) and, when a peer side exists, a peer row in `initiating` with `call_id` NULL and `peer_call_id` set to the origin call. The answering call is not known at creation, so the peer row is bound later: right after the insert, on `call_progressing` and `confbridge_joined` of its confbridge, and on every reaper pass. The bind is `dbhandler.InterpretBindCall`, a compare-and-set that a single caller wins; the loser releases the call key it reserved unless it is the same row.

Cache keys (helpers only, rebuilt from the database):
- `interpret:call:<call id>` - the session of the call. Reserved first, the holder equal to the session id is allowed, released with `CallSessionRelease`.
- `interpret:flow:<speaker call id>:<listener call id>` - the voice flow (the double interpretation check). The value is the session id only. See "Leg scoped direction".
- `interpret:confbridge_set:<confbridge id>` - the set of the session ids of the out sessions of the confbridge, so an event costs one cache read. `ConfbridgeSetAdd` adds a member and renews the lifetime together, `ConfbridgeSetRemove` removes one member, `ConfbridgeSetMembers` lists them. The old string key `interpret:confbridge:<id>` is no longer written or read.
- `interpret:confbridge_set_dir:<confbridge id>` - the same set for the `in` and `both` sessions (`ConfbridgeSetDirAdd`, `ConfbridgeSetDirRemove`, `ConfbridgeSetDirMembers`). The event handlers read the union of the two sets. A replica of the previous image reads only the first set, so it never handles an in or both session through an event.
- `interpret:transcribe:<transcribe id>` - the transcribe of an out flow. `interpret:transcribe_in:<transcribe id>` (`TranscribeInSet`, `TranscribeInGet`, `TranscribeInDelete`) is the transcribe of an in flow. The lookup of a transcribe tries the first key, then the in key, and returns the flow of the key that held the value.
- `interpret:echo:<call id>` - recent translated texts, always the key of the listener call. The flow reads the key of its speaker call and writes the key of its listener call, so it spans both flows of one session.

## Leg scoped direction

A session is one requested leg (`call_id`). `direction` is relative to that leg: `out` (default, the first behavior) the peer hears the leg interpreted, `in` the leg hears the peer interpreted, `both` both. The code works on flows (`pkg/interprethandler/flow.go`): `flowsOf(row)` returns the out flow, the in flow or both, `flowOf(row, kind)` the speaker and listener call, the languages, the voice, the transcribe ids, the generation, the speaking and the database field names of one flow. A row without a direction (a row of the previous image) is the out flow.

| flow | speech to text | text to speech | original voice attenuation |
|------|----------------|----------------|----------------------------|
| out | `call` of the requested call, `in` | `call_join` of the requested call, `outgoing` | `VOLUME(RX)` of the call channel (`CallV1CallVolumeSet`) |
| in | `call_join` of the requested call, `in` | `call` of the requested call, `outgoing` | `VOLUME(RX)` of the join channel (`CallV1CallJoinVolumeSet`) |

Every media request and volume request names the requested call only. The peer call is data: the other end of the flow key, the key of the echo cache and a field of the utterance.

Start (`start`): for every flow save the transcribe id, set the transcribe key, start the speech to text, create the speaking and save its ids; then the fence (the status is still `starting`); then the volume of every flow (fail closed); then one compare-and-set to `progressing` that sets `tm_rotate` for the out flow and `in_tm_rotate` for the in flow only. A failure of any flow fails the whole row. Cleanup (`cleanupMedia`) tries the volume restore of every flow, returns the first error before it stops anything (the reaper retries), then stops the transcribes and the speaking of every flow and releases the keys. A missing join channel or call is a success at the restore (a gain of 0).

Rotation: `rotate` renews every flow that is due (`InterpretRotateLease` and `InterpretRotateCommit` take the flow and use `tm_rotate` and `transcribe_generation`, or the `in_` columns). A superseded or failed flow does not stop the other. The successor of the in flow is `call_join` with direction `in`, the owner alternates per flow. `InterpretReapCandidates` marks a progressing row rotate due when either column is due.

Flow keys (the double interpretation check): a flow is `(speaker call, listener call)`. The out flow of call C with peer P is `(C, P)`, the in flow is `(P, C)`. A row on C with out and a row on P with in cover the same flow and conflict; `both` conflicts with any row on the other call. The keys are taken in one canonical order (sorted by the key string) with `SET NX` and the session id as value, so two rows that need the same pair contend on the same first key and a loser holds nothing. They are taken in `reserve` for a row that knows its peer, in `tryPromote` after the transition to `starting` for a row that learns its peer at the promotion, and in `tryBind` for the unbound peer row of an old flow-manager. A holder whose row is terminal or deleted is stale and taken over; a holder without a row is taken over only when the key is older than 60 seconds (`FlowSessionAge`, `TTLSession` minus the remaining lifetime); a failure to read the holder is a conflict. The legacy fallback lists the progressing rows of the peer call from the database and rejects the row when a row that does not hold all its keys covers one of its flows. `release` removes the flow keys and the session from both event sets; `reconcile` takes the keys again after a cache flush.

Database lists used for routing: `InterpretListActiveByConfbridge` (reaper, bind retry), `InterpretListUnboundByPeerCall` (call hangup), `InterpretListUnbound` (reaper bind retry). The rotation (`InterpretRotateLease`, `InterpretRotateCommit`) works on the one `transcribe_id` of the session, with `prev_transcribe_id` as the old one.
