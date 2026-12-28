# End a billing whatever order the events are processed in

## Problem

Events of one call, recording or speaking session are consumed by several workers and replicas, so
their processing order is not guaranteed.

- The end handlers look the record up and acknowledge the event on any lookup error. An end event
  processed before the record exists is dropped and the record stays `progressing`.
- The end writes have no status condition, so the same end event processed twice charges twice.
- A lost race on the unique key `(reference_type, reference_id)` makes `BillingCreate` return nil, and
  the caller then fails to read a record that was never stored.

## Goal

One record per resource, ended, charged once, for any order, concurrency or redelivery. Rates, units,
cost types and free rules do not change. No schema, API or event format change, and no change outside
`bin-billing-manager`.

## Design

### 1. Charge and end once (dbhandler)

- `BillingConsumeAndRecord` locks the account row (as today), then the billing row
  (`SELECT status ... FOR UPDATE`). If the status is `end` it returns `ErrAlreadyEnded` and changes
  nothing. A missing row returns `ErrNotFound`.
- `BillingSetStatusEnd` (free calls) updates with `status <> 'end'`. When no row changes it returns
  `ErrAlreadyEnded` if the record exists and `ErrNotFound` if it does not.
- `BillingEnd` treats `ErrAlreadyEnded` as success: no event, no metric.
- After the commit the record is read from the database. If that read fails, the result is built from
  the values written by the transaction, so a committed charge is never reported as a failure. The free
  path does the same: if the read after its update fails, the event is published from the values written.

### 2. Concurrent create

`BillingCreate` returns `ErrDuplicateKey`. `BillingStart` and the finish path then read the winner from
the database by `(reference_type, reference_id)` and continue with it. Only the winner publishes
`billing_created` and counts the create metric. If the conflicting record is deleted, the read finds
nothing and the event fails as it does today.

### 3. An ended body finishes the billing

A resource has ended when:

| resource | ended when | start time | end time |
|---|---|---|---|
| call | `tm_hangup` is set | `tm_progressing` | `tm_hangup` |
| recording | `tm_end` is set | `tm_start` | `tm_end` |
| speaking | the event is `speaking_stopped`, or `speaking_started` with status `stopped` | `tm_create` | `tm_update` |

End events, and start events whose body says the resource has ended, use one path:

1. Provider diagnosis calls and the system customer are skipped.
2. An end event without an end time is an error (before, it was accepted when there was no record).
3. Look the record up by reference id. A database error is returned (the event is retried). A record of
   another reference type ends the event, as today.
4. With no record: if the body has no start time (never answered, never started) there is nothing to
   bill. Otherwise create the record.
5. `BillingEnd` with the record's start time.

A usage duration below zero is stored as zero.

### 4. Speaking

The presence of `tm_update` cannot mean "ended": a normal `speaking_started` body has it too.

`speaking_stopped` never creates a record. Without a record it returns an error and the retry waits for
`speaking_started`; a session that never started is therefore not charged, as today. When such a
session publishes `speaking_stopped` (stopped while initiating, then the start failed), the event now
ends as a failed event after its retries instead of being acknowledged.

A stop requested while the session is still initiating can be overwritten by the create request, which
sets the session active and publishes `speaking_started` afterwards. To not close such a session early,
the record stores the `tm_update` of the `speaking_started` event that created it. A `speaking_stopped`
whose `tm_update` is strictly earlier than that is ignored. Both times are written by the same
tts-manager instance (the stop request is routed to the instance that created the session) with
microsecond precision. A record without the value (created before this change) is ended as before.
Calls and recordings do not use this rule.

`BillingCreate` keeps the `tm_update` given by the caller (before, it cleared it). Only speaking sets
it, so a progressing speaking record now shows a `tm_update`.

### 5. Cache

Only ended records are cached, and a cached record that is not ended (written by an older replica) is
treated as a miss. A progressing record is therefore always read from the database, and a late cache
write cannot show an ended record as progressing.

## Alternatives rejected

- Return an error when the record is missing and rely on retries: very short calls would end more than a
  minute late and leave failed events, and a start event that runs out of retries is never billed.
- Delays, fewer workers or replicas, a cleanup job, an in-process lock: they do not remove the race.
- Asking tts-manager for the current session on each stop: a new dependency for the same result.

## Rollout

No migration. While old and new replicas run together, an event handled by an old replica behaves as
today: an end event without a record is dropped, a repeated end can charge twice, and a progressing
record can be cached for up to the cache lifetime. New replicas decide from the database inside the
transaction, so such a cache entry does not cause a second charge through them. Rollback is the previous
image.

## Limitations

- Recording events that overlap in call-manager can carry no `tm_end` in either body (the record stays
  progressing) or no `tm_start` in either body (no record).
- A call hangup body without `tm_hangup` cannot be ended from the event.
- Speaking, all within the initiating window of one session:
  - If the stop takes its time first but commits after the create request set the session active, the
    record may stay progressing (the stop is older than the start event).
  - If the stop reads the row after the create request overwrote it, both events carry the same time and
    the session is billed up to that time only.
  - If the media ends (stop or delete) but the create request then overwrites the row as active and no
    later stop follows, the record stays progressing. Today such a session is not ended either, unless a
    repeated stop event reaches the record.
- The monthly number renewal reference id uses the processing month, so a redelivery across a month
  boundary creates a second record.
- A process that stops between the commit and the publish, or a commit whose response is lost, loses
  `billing_updated` (the retry finds the record ended). The charge is not repeated.
- If the read right after the insert fails, `billing_created` is not published (as today). The retry
  finds the record and ends it.
- Records already left `progressing` are not repaired.

## Verification

- Deterministic tests that run a second event at a chosen point of the first one, on the real dbhandler
  with SQLite, miniredis and a test driver that removes `FOR UPDATE`. The SQLite schema gets the
  production unique key `(reference_type, reference_id)`.
- The same races against a local, temporary MariaDB, which executes the real locking statements.
