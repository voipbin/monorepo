# End speaking sessions when the call or conference ends

## Problem

A session created with `POST /speakings` ends only when the client stops it. tts-manager subscribes to no
events, so after the call or confbridge ends the session stays `active` and its billing record stays
`progressing`. A stop sent later bills up to the time of the stop. A session whose tts-manager instance
is gone cannot be stopped at all, because `stop` goes only to that instance's queue, and `DELETE` then
removes the record without ever publishing `speaking_stopped`.

## Goals

1. The end of a call or confbridge ends its sessions, publishes `speaking_stopped` and ends the billing.
2. Billed time never goes past the end of the call or confbridge, also for a late `stop` or `DELETE`
   (one exception for a confbridge whose end event was lost, see Limitations).
3. A call that ends while a session is being created leaves no `active` session.
4. Ending a session does not need the instance that created it.
5. A `stop` during the call bills and answers as today. Overlapping ends charge once. The one difference:
   when the call or confbridge cannot be read, the request fails instead of ending a session without
   knowing whether the resource had ended.
6. Deploying or starting a version ends and charges nothing by itself.

## Non-goals

No schema migration, no new setting, no periodic sweep, no repair of sessions whose call ended before this
change, no customer webhook for speaking events (they are internal events today), no change to rates or
rounding, no change to how external media or Asterisk channels work.

## Design

### End time

The `speaking_stopped` event tells the end of the use in `tm_update`, which billing already reads as the
billing end. When the referenced resource ended, or the session was deleted, before the state change is
processed, the published `tm_update` is that earlier time. The stored record keeps the time of the state
change.

`speaking.Speaking` also gets `TMEnd *time.Time` (`json:"tm_end,omitempty" db:"-"`), set on the event in
exactly that case. It is not stored and not part of `WebhookMessage`. It tells billing-manager that the
use has ended for good, so the event must not be taken for a stale one even when its `tm_update` is older
than the start event.

Moving `tm_update` itself (and not only adding a field) also gives a billing-manager of the earlier version
the right end time.

The end of the resource is:

| reference | ended when | end time |
|---|---|---|
| `call`, `call_join` | `tm_hangup` set | `tm_hangup` |
| `confbridge` | status `terminated`, or `tm_delete` set | the earlier of `tm_update` (only when `terminated`) and `tm_delete` |
| any | the resource is not found | the session's `tm_create` (no use) |

A confbridge in `terminating` has no end time yet. For a deleted session the end time is not later than
its `tm_delete`.

A confbridge has no column of its own for the termination time. The `confbridge_terminated` body carries
it exactly. A later read can return a later `tm_update`, so for a `stop` that arrives after a lost event
the value is an upper bound.

### State changes (tts-manager)

`SpeakingUpdateStatus(id, from, to)` updates only a row whose status is in `from` and reports whether it
changed one. Every change to `stopped` or `active` outside the create failure paths uses it.

`end(session, tmEnd)`: change `initiating|active` to `stopped`; only the caller whose update changed the
row publishes `speaking_stopped`.

`release(session)`: frees the media of a stopped session. On the owning instance it calls the new
`streamingHandler.Release(id)`. On another instance it sends the existing `stop` request to the owning
instance's queue in the background; that instance sees a stopped session and releases it. If the owner is
gone, its connections are gone with it.

`streamingHandler.Release(id)` does nothing when there is no streaming or its websocket is not connected
yet (the create request is still starting it and releases it itself, below). Otherwise it stops the
external media, closes the websocket and removes the streaming from the in-memory map. A failed external
media stop does not keep the websocket open: it is the normal case for a confbridge, where call-manager
stops the external media before the confbridge is terminated. These are the same calls a `stop` makes
today; nothing changes on the Asterisk side.

- **Events.** A new `subscribehandler` consumes `call_hangup` and `confbridge_terminated` on the durable
  queue `bin-manager.tts-manager.subscribe` (bound before consuming). It lists the not stopped sessions of
  the reference (`call_hangup`: reference types `call` and `call_join`), including deleted ones, and runs `end` and `release` for each. An error is returned, so
  the shared consumer retries the event.
- **Stop.** A stopped session is returned as it is (the owner also releases it). Otherwise the end time of
  the resource is read first; if it cannot be read, the request fails and nothing changes, so billing can
  never pass an end that was not checked. Then release, `end`.
- **Delete.** A session that is not stopped is ended the same way before the soft delete.
- **Create.** After the streaming has started and before the session becomes `active`, the resource is read.
  Ended (or `terminating`): the session is stopped and released, no event, and the stopped record is
  returned. Unreadable: the same, and the request fails. Then `initiating` changes to `active`; if that
  changes no row, something else ended the session, so the streaming is released and the stopped record is
  returned without `speaking_started`. The record is inserted before the read, and call-manager commits the
  end before it publishes it, so an end is seen by the read or its event finds the record.
- A stop can land between activation and the read of the record for `speaking_started`. The event is then
  published with status `active` and `tm_update` set to `tm_create`, so billing opens the record, never
  treats the `speaking_stopped` event as older than it, and that event, which carries the end time, closes
  it.

### api-manager and requesthandler

A new internal request `TTSV1SpeakingEnd` sends `POST /v1/speakings/{id}/end` to the shared request queue.
tts-manager serves it with the same code as `stop`. `SpeakingStop` in api-manager uses it when the request
to the owning instance fails (and returns the first error when it fails too). An instance of the earlier
version does not know the URI and answers 404 without changing anything; its `stop` would end a session on
the shared queue without knowing the end of the call, so `stop` is never sent there. `SpeakingDelete` needs
no change.

### billing-manager

`EventTTSSpeakingStopped` keeps using `tm_update` as the billing end. The rule that ignores a `stop` older
than the start event does not apply to an event with `tm_end`. A usage duration below zero is already
stored as zero.

## Rollout

No ordering is required for correct charges; billing-manager first is preferred.

- Old billing-manager, new tts-manager: it bills up to `tm_update`, which is already the end time. An event
  whose end is older than the start event (the call ended while the session was being activated) is ignored
  by it and the record stays `progressing`, so nothing is charged.
- New billing-manager, old tts-manager: events have no `tm_end`, behaviour is unchanged.
- New api-manager, old tts-manager: `end` is answered 404, `stop` fails as today.
- While old and new tts-manager instances run together, a request or create handled by an old one behaves
  as today.

The queue is new, so events of calls that ended before the first start of this version are never
delivered. After a rollback the queue stays bound and collects every hangup event. Delete the queue after
a rollback: a newer version that finds the backlog would end and charge the sessions of the calls that
ended meanwhile (each up to its end time).

## Limitations

- If the `confbridge_terminated` event is lost, a later `stop` or `DELETE` reads the end from the
  confbridge record. Any write to that record after the termination (for example a later delete of the
  confbridge) can make this time later than the real end.
- call-manager reads calls and confbridges through a cache. A read that started before the end and writes
  the cache after it can hide the end from a create for a short time, which then leaves the session
  `active`. The same short window applies to the end time read by a late `stop` or `DELETE`, which then
  bills up to the request.
- A process that stops, or a publish that fails, between the state change and the event leaves the billing
  `progressing`, as a stop does today.
- An event that still fails after its retries, or a lost `call_hangup`, leaves the session `active`; a
  later `stop` or `DELETE` ends it at the end time of the resource.
- A stop of a session that is still `initiating` publishes `speaking_stopped` as today; billing has no
  record for it and drops the event after its retries.

## Verification

Unit tests per goal (tts speakinghandler, subscribehandler, dbhandler; billing event handlers; api-manager
stop fallback; requesthandler queue choice). The tests of goals 1 to 4 are first shown failing against the
code before this change.

## Documentation

In the same change: in `bin-api-manager/docsdev/source/` the speaking overview, struct and tutorial pages,
the voice agent integration overview and tutorial, and the quickstart where they describe how a session
ends or how long it is charged (automatic end with the call or confbridge; `stop` to end earlier; a session
created while the call ends is returned `stopped`; speaking events are not customer webhooks), then a clean
HTML rebuild. The OpenAPI descriptions of the speaking endpoints are checked. In bin-tts-manager
`CLAUDE.md`, `docs/architecture.md`, `docs/domain.md`; in bin-billing-manager `docs/domain.md` and
`docs/operations.md`.
