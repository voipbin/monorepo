# bin-interpret-manager Architecture

## Component Overview

`bin-interpret-manager` runs real-time voice interpretation of two party (connect) calls, one session per speaking call. It owns the session and the utterance store, and (in a later step) the orchestration speech to text -> translation -> text to speech, the events and the usage counters. The session state is kept in MySQL as a compare-and-set state machine; Redis only holds helper keys.

```
cmd/interpret-manager/   - Daemon entry point (cobra/Viper)
cmd/interpret-control/   - Migration CLI (database only)
internal/config/         - Flags and environment variables
models/interpret/        - Session model, options, statuses, end reasons, events, webhook message
models/utterance/        - Utterance model, events, webhook message
models/language/         - Supported languages
pkg/dbhandler/           - MySQL access, compare-and-set transitions, rotation and reaper queries
pkg/cachehandler/        - Redis helper keys (call reservation, confbridge session set, transcribe, echo)
migrations/              - Embedded golang-migrate SQL files
```

Not written yet: `pkg/interprethandler` (orchestration), `pkg/listenhandler` (RPC router), `pkg/subscribehandler` (event consumer).

## Request Routing

Requests arrive on the RabbitMQ queue `bin-manager.interpret-manager.request`. The router is added in the next step; the contract is in "Appendix A" of the design document.

### Events Subscribed

The queue `bin-manager.interpret-manager.subscribe` is added with the subscribe handler. The design subscribes by event type to call-manager (`confbridge_joined`, `confbridge_leaved`, `confbridge_terminated`, `call_progressing`, `call_hangup`), transcribe-manager (`transcript_created`, `transcribe_speech_started`, `transcribe_speech_ended`, `transcribe_done`, `streaming_stopped`) and customer-manager (`customer_deleted`).

### Events Published

Published on `bin-manager.interpret-manager.event` (added with the orchestration): `interpret_created`, `interpret_ended`, `interpret_deleted`, `interpret_utterance_created`, `interpret_utterance_failed`. The subscription address of every one of them is the session id (`Interpret.EventSubscriptionID`, `Utterance.EventSubscriptionID`).

## State machine

`initiating -> starting -> progressing -> ending -> ended|failed`; `initiating|starting|progressing -> ending` on any end trigger. `failed` is terminal when the end reason is `failure` or `start_failed`, `ended` otherwise. Every transition goes through `dbhandler.InterpretStatusCAS`, which returns true for the one caller that moved the row. The transcribe rotation uses `InterpretRotateLease` (claim) and `InterpretRotateCommit` (generation compare-and-set), the reaper uses `InterpretReapCandidates` and `InterpretClaimStuck`.

## Per call sessions and the unbound peer row

A session is one call (`call_id`). A connect creates the origin row (its `call_id` known) and, when a peer side exists, a peer row in `initiating` with `call_id` NULL and `peer_call_id` set to the origin call. The answering call is not known at creation, so the peer row is bound later: right after the insert, on `call_progressing` and `confbridge_joined` of its confbridge, and on every reaper pass. The bind is `dbhandler.InterpretBindCall`, a compare-and-set that a single caller wins; the loser releases the call key it reserved unless it is the same row.

Cache keys (helpers only, rebuilt from the database):
- `interpret:call:<call id>` - the session of the call. Reserved first, the holder equal to the session id is allowed, released with `CallSessionRelease`.
- `interpret:confbridge_set:<confbridge id>` - the set of the session ids of the confbridge, so an event costs one cache read. `ConfbridgeSetAdd` adds a member and renews the lifetime together, `ConfbridgeSetRemove` removes one member, `ConfbridgeSetMembers` lists them. The old string key `interpret:confbridge:<id>` is no longer written or read.
- `interpret:echo:<call id>` - recent translated texts, always the key of the listener call.

Database lists used for routing: `InterpretListActiveByConfbridge` (reaper, bind retry), `InterpretListUnboundByPeerCall` (call hangup), `InterpretListUnbound` (reaper bind retry). The rotation (`InterpretRotateLease`, `InterpretRotateCommit`) works on the one `transcribe_id` of the session, with `prev_transcribe_id` as the old one.
