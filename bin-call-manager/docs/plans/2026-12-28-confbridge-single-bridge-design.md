# One bridge per confbridge when joins overlap (VOIP-1862)

## Problem

`confbridgeHandler.Join` creates a bridge when the confbridge has none (or its bridge is gone) and then writes
`bridge_id` with an update that is conditional on the id only. Joins that overlap, also on different replicas, each
create a bridge and the last write wins. The join channel of one side dials its own bridge address while the arriving
channel is put into the bridge of the last write, on another Asterisk. The join fails or the parties are split, and
the other bridge is never destroyed.

## Approach: create, then record conditionally

The database row decides the winner. A join creates its bridge as before and records it only when

- `bridge_id` still holds the value the join judged as "none" or "gone" (`NULL` and `''` are both "none"), and
- the confbridge is not ending: `status` is not `terminating` or `terminated` (`NULL` and `''` are accepted, old rows
  have them) and `tm_delete IS NULL`.

The number of changed rows tells the result. A join that lost discards its own bridge, reads the row again, and joins
the recorded bridge when that bridge is alive. No lock, no delay, no schema, API or event change.

Rejected: a Redis `SETNX` lock around the creation. It avoids the wasted bridge but needs an expiry and the handling of
an owner that died, and every join of an empty confbridge would depend on it.

## Rules

1. **Decisions use the database, not the cache.** New `ConfbridgeGetFromDB` (no cache read, no cache write) is used by
   the first read of `Join`, by every re-read while creating, by the arrival of the join channel
   (`StartContextIncoming`), by `ARIBridgeDestroyed`, by `Terminate`, and by `Terminating` after it wrote the status
   (the read inside `UpdateStatus` is cache first, so `Terminating` reads the row again). Bridge rows are read the same
   way: `createEndpointTarget` takes the Asterisk id of the dial address from `BridgeGetFromDB`, and so does `IsAlive`.
   A cached bridge can still hold the routing alias of the insert.
2. **Every read while creating a bridge checks the ending first.** (A join that finds its recorded bridge alive joins
   it as before, whatever the status.) A missing, terminating, terminated or deleted confbridge ends the join at
   once, also after a lost race; no further bridge is created.
3. **The compared value is the judged value.** When a later read shows another value, that value is judged instead
   (alive: join it; gone: it becomes the new compared value).
4. **New checks never change a row.** New `bridgehandler.IsAlive`: gone only when the row is missing or ended, or the
   Asterisk answers "not found". Any other Asterisk error keeps the bridge (it is used). A database error is returned.
   An expired or cancelled context is returned as an error and is never read as "alive".
   The existing first check (`IsExist`) is not changed.
5. **Bounded.** One join creates at most 3 bridges and starts no new attempt after 10 seconds from its start (the push
   ring join lease is 15 seconds). New checks and every attempt after the first use a context with that deadline. The
   first creation keeps the limits it has today. After the deadline the join fails, also when another join has recorded
   a bridge in the meantime (its own channel would miss the lease window).
6. **Discarding a bridge** ends the row first and then deletes the bridge in the Asterisk (`bridgehandler.Discard`), so
   the `BridgeDestroyed` handling skips it. The delete uses the Asterisk id of the database row (when the row cannot be ended, the ordinary destroy is used instead; the recorded-bridge comparison below then filters its event). It runs in the background for a lost race, with a context that is
   independent of the caller and its own time limit, and never fails the join; a failure is logged with the bridge id.
   `ARIBridgeDestroyed` additionally ignores a bridge that is not the recorded one.
7. **A failed write is verified.** When the conditional write returns an error, the row is read again with a context
   that is independent of the caller. Recorded: the join continues. Not recorded: the bridge is discarded and the join
   fails, as today. The read fails too: the bridge is kept and its id is logged.
8. **Ending side.** `Terminating` destroys the `bridge_id` read from the database after its status write. A write before
   the status write is seen by that read; a write after it is refused by the status condition.

`UpdateBridgeID` and `ConfbridgeSetBridgeID` (the unconditional write) are removed.

## Behavior change

A join that would create a bridge for a terminating, terminated or deleted confbridge now fails.

## Residual risks (not changed here)

- `IsExist` still treats any Asterisk error as "gone" and ends the row, which can replace a live bridge.
- A bridge is left behind when the write fails and the verification read fails too, or when the process stops before a
  background discard ran, or when the Asterisk delete of a discard fails (logged, not retried).
- `ChannelJoin` and `Destroy` still take the Asterisk id from the cached bridge row, which can hold the routing alias
  when a cache write failed (unchanged).
- When the re-read of `Terminating` after its status write fails, it continues with the cached value (the ids are
  logged); a bridge recorded after that value was cached is left behind.
- A write whose caller gave up can still commit after the verification read. The next join then finds a recorded
  bridge that is gone and creates a new one.
- Readers of `bridge_id` through the cache (recording, external media) can see an old value when a late cache refresh of
  another update overwrites a newer one.
- The same cache refresh pattern applies to `channel_call_ids`, which `Joined` and `Leaved` use for the ring, answer and
  termination decisions of `connect` confbridges.
- A confbridge whose recorded bridge already vanished can stay in `terminating` (unchanged).

## Rollout with old replicas

Old replicas still write unconditionally. When a new replica records first and an old one writes afterwards, two bridges
can exist as they do today. When the old one writes first, the new replica loses the race and joins the old one's
bridge. A bridge discarded by a new replica has an ended row, so old replicas ignore its destroy event. When an old
replica overwrites `bridge_id` while a new replica is terminating the confbridge, the new replica ignores the destroy
event of the bridge it deleted (it is no longer the recorded one) and the confbridge stays in `terminating`; today the
same overlap ends the confbridge and leaves the other bridge behind.

## Verification

Deterministic tests that fix the interleaving (both joins judge "none" before either records; the other join records
between the judgement and the creation), tests per rule, the conditional write on SQLite and MariaDB (`NULL`, `''`,
value, ending states), and an unchanged number of Asterisk requests for a single join.
