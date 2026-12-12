# VOIP-1778 call-manager: bridge leak and event self-wait (design)


## Part 1. Issue analysis

### 1.1 Claim review (every claim assumed wrong, then checked against `origin/main`)

| Claim | Result | Evidence |
|---|---|---|
| `bridgehandler.Start` calls `AstBridgeCreate`, then waits for the DB row with a 3 s / 150 ms poll, and returns without cleanup on failure | holds | `bin-call-manager/pkg/bridgehandler/start.go:19-31`, `db.go:76-88` (`Get` = `getWithTimeout(defaultExistTimeout)`), `db.go:167-196`, `main.go:75-78` |
| The DB row is created only by the `BridgeCreated` ARI event | holds | `pkg/arieventhandler/ari_bridge.go:15-53` is the only caller of `bridgeHandler.Create` (grep over `pkg`, non-test) |
| `Destroy` needs the DB row | holds | `bridgehandler/destroy.go:13-30` |
| `AstBridgeCreate` is called only from `Start` | holds | grep over the monorepo, non-test: `bridgehandler/start.go:19` only |
| `Start` callers: `callhandler/start.go` (addCallBridge called at 300, 406, 654), `confbridgehandler/join.go:141`, `externalmediahandler/start.go:110, 335` | holds | grep `bridgeHandler.Start` |
| One event queue, consumed with 20 workers per instance (the code shows 20; the instance count of two comes from the deployment, not from code), handlers run synchronously in the worker | holds | `pkg/subscribehandler/main.go:169` (`ConsumeMessage(..., 20, ...)`), `processEventRun`/`processEvent` run inline; a handler error is only logged (`main.go:178-189`), so an event is never redelivered by the handler result |
| Post-`Start` caller failures that leak: incoming activeflow create (`start.go:676-677`), incoming call create (`start.go:737-738`), outgoing `CallSetBridgeID` (`start.go:307-311`), confbridge `UpdateBridgeID` (`join.go:149-152`) | holds | code read; incoming paths hang up only the channel and no call row exists, so `callhandler/hangup.go:26` ends at "record not found" before `Destroy` at `hangup.go:45`; outgoing `HangingUp` reaches `Destroy(c.BridgeID)` with an empty id |
| External media failures already destroy the bridge | holds | `externalmediahandler/start.go:129, 155, 356, 383`. `addCallBridge` also destroys it when `ChannelJoin` fails (`callhandler/start.go:473-475`); that works today only because the row exists |
| Recovery path records the bridge id before `Start` | holds | `callhandler/start.go:381-383` (`CallSetChannelIDAndBridgeIDIfOwned`) |
| Under a high call-setup rate the `Start` row wait timed out for hundreds of calls and the same number of empty bridges stayed in Asterisk; the event worker rate fell to about worker count / 3 s | consistent with the code | the measurements are not reproduced in this document |

Not disproved: all claims above. Wrong or imprecise: none that change the scope. Line numbers for the caller failure sites point at the error handling lines and match within a few lines.

Extra findings (read from code):

1. `Destroy("")` is reached by every hangup of an outgoing call whose channel is destroyed before the call bridge exists (busy, no answer, early failure): `hangup.go:45` calls `Destroy(c.BridgeID)` with an empty id, and `Get` polls the DB for 3 s. This holds an event worker for 3 s per such call and is the same self-wait family. It is cheap to remove (an empty id can never have a row).
2. Missing-row behaviour differs per consumer today: `ChannelJoin`, `ChannelKick`, `Play`, `Destroy` and `BridgeDestroyed` use `Get` and wait up to 3 s; `ChannelEnteredBridge` and `ChannelLeftBridge` use `AddChannelID` / `RemoveChannelID`, which read the row directly without waiting (`bridgehandler/db.go:119-161`) and fail at once if the row does not exist yet. Other `Get` callers outside bridgehandler (`callhandler/start.go:815`, `callhandler/arievent.go:152`, `confbridgehandler/ari_event.go:92`, `externalmediahandler/start.go:443, 508`, `recordinghandler/recording.go:175`, `arieventhandler/ari_playback.go:82`) also wait on a missing row. Part 3 classifies them.
3. `channelhandler.Get` has the same wait-for-an-event pattern for the channel row (`channelhandler/db.go:111-135`, written for StasisStart arriving before ChannelCreated). Not the observed collapse cause; reported in the pattern table only.
4. Row-less database behaviour (`dbhandler/bridge.go`): `BridgeEnd`, `BridgeAddChannelID` and `BridgeRemoveChannelID` are `UPDATE` statements, so on a missing row they succeed with zero rows changed and write nothing. A `ChannelEnteredBridge` that is processed before the row exists therefore loses the channel id for good (the event is not redelivered and the later `BridgeCreated` inserts `channel_ids = []`), and a `BridgeEnd` before the row exists ends nothing.
5. Recovery path: the call row holds the bridge id before `Start` runs (`callhandler/start.go:381-383`), so a failed `Start` leaves a non-empty id without a row; the later `Hangup` then waits 3 s in `Destroy` and cleans nothing. This is covered by the `Start` failure cleanup (D1), not by the empty id guard.
6. `call_bridges.id` is the primary key (`migrations/000001_baseline.up.sql`), so a second insert of the same id is rejected by the database.

### 1.2 Defect statement

D1. A bridge that was created in Asterisk by `Start` is leaked when `Start` returns an error after `AstBridgeCreate` was sent (Get timeout, or an `AstBridgeCreate` response timeout while Asterisk did create the bridge). No row, no `Destroy`.

D2. A bridge created by `Start` is leaked when the caller fails after `Start` succeeded (4 paths above).

D3. A late `BridgeCreated` creates an open row nobody ends when the bridge was already deleted or abandoned.

D4. `StasisStart` processing waits inside an event worker for a `BridgeCreated` event that sits in the same queue. When the queue is backed up, workers drain at worker/3 s and the backlog grows (positive feedback).

D5. Smaller worker holds of the same kind: the 150 ms poll granularity on every healthy `Start`, and `Destroy("")`.

### 1.3 Acceptance criteria

1. Every failure of `Start` after the bridge may exist deletes it in Asterisk (row or no row, a missing bridge is harmless, the result is logged). 2. The cleanup uses a separate bounded context and does not enlarge the worker hold beyond a stated bound. 3. Every failure of a caller after a successful `Start` leaves no bridge (file:line table in Part 3). 4. A late `BridgeCreated` leaves no open row, including the case that `BridgeDestroyed` is handled first. 5. A call setup path does not make an event worker wait for an event of the same queue. 6. `ChannelJoin`, `ChannelEnteredBridge`, `ChannelLeftBridge` and `BridgeDestroyed` handled before the row exists do not break (scenario table and tests in Part 3). 7. All `Start` callers are covered. 8. Unit tests: RED first, then GREEN, for the `Start` timeout, the create error, caller failures and the success path (no delete).

### 1.4 Scope

In scope: `bin-call-manager` only (`bridgehandler`, `arieventhandler/ari_bridge.go`, `dbhandler` bridge, the four caller failure sites, tests, service docs). Out of scope: `bin-common-handler` (no change needed), the worker count, asynchronous `StasisStart` handling, other self-wait sites (listed in Part 3 as proposals).

## Part 2. Design (approach)

### 2.1 Options

| Option | Idea | Verdict |
|---|---|---|
| O1 | Keep the wait in `Start`, add cleanup on failure only | Rejected. Fixes D1 but not D4: the worker still waits for `BridgeCreated` from the same queue, so the collapse remains. |
| O2 | Move the wait out of the event worker (hand `StasisStart` processing to a goroutine and ack at once) | Rejected. The ack-after-process contract (ack after process) and the per-channel event order depend on the handler finishing inside the worker; an unbounded goroutine pool also removes the back-pressure the prefetch gives. Larger blast radius than the defect. |
| O3 | Raise the worker count | Only moves the point of collapse and costs database connections and memory. Not used. |
| O4 | `Start` inserts the bridge row after `AstBridgeCreate` returns, `BridgeCreated` becomes idempotent | Works for D4, but between the Asterisk side effect and the insert an Asterisk event can still be processed first (same row-less window as today for any event not sent by the caller). |
| **O5 (chosen)** | `Start` inserts the bridge row **before** `AstBridgeCreate`, from the request data; the `BridgeCreated` handler becomes an idempotent upsert of the Asterisk-reported fields; `Start` failure cleans up Asterisk and ends the row | Closes D1 to D5 with the smallest surface: the invariant "a row exists before Asterisk can emit any event for the bridge" removes the wait, the row-less races and the late-row residue in one step. |

### 2.2 Chosen design (O5), behaviour

New database primitives (`dbhandler/bridge.go`, bridge table only). Decisions are always made from a row read from the database, never from the cache, because the cache write is best effort (`_ = bridgeUpdateToCache`), shared through Redis with a TTL and not atomic with the database write:

- `BridgeEndIfOpen(ctx, id) (ended bool, err error)`: `UPDATE ... SET tm_update, tm_delete WHERE id = ? AND tm_delete IS NULL`. The `WHERE` excludes ended rows, so every matched row really changes (`NULL` to a timestamp) and `RowsAffected` is reliable (MySQL and sqlite); `ended` is true only for the call that actually ended the row. A missing row gives `false, nil`. The cache is refreshed from the database after every call whether or not the row was ended (so a stale open cache entry of an ended row heals).
- `BridgeUpdateReported(ctx, id, type, tech, class, creator, video_mode, video_source_id) (*bridge.Bridge, error)`: `UPDATE ... WHERE id = ? AND tm_delete IS NULL`, then reads the row **from the database** and refreshes the cache. It never touches `channel_ids`, `tm_create`, `tm_delete`, `tm_update`, `reference_*`. Whether the update matched is not used (MySQL reports 0 rows for a no-op update); the returned database row is the decision input (`ErrNotFound`: no row; `TMDelete != nil`: ended).
- The existing unconditional `BridgeEnd` is no longer used by the bridge handler. `BridgeAddChannelID` / `BridgeRemoveChannelID` stay as they are (id only, no `tm_delete` filter, which lets a `ChannelLeftBridge` that arrives after the end still record the removal).

`bridgeHandler.Start(ctx, asteriskID, bridgeID, name, types)`:

1. Insert the open row and read it back from the database. Both the `Start` insert and the `Create` insert use one internal `insertBridge` function, so the counter label comes from the same name parsing. `channel_ids` is always a non-nil `[]string{}` (a nil slice is stored as SQL `NULL`, and a later JSON append on `NULL` would lose the channel id, `dbhandler/normalization.go`). `promBridgeCreateTotal` is incremented at an insert only (here and in the insert branch of `Create`), never on the update path or on a redelivery. If the insert itself fails, nothing is sent to Asterisk and the error is returned (bridge ids are fresh UUIDs; a duplicate must never reach Asterisk). An insert with an unknown outcome (client timeout after a commit) belongs to the residual class of 2.4.
2. `AstBridgeCreate`. On success return the row of step 1. No polling, no wait.
3. Every failure after the insert succeeded (the read-back, an `AstBridgeCreate` error including a response timeout where Asterisk may still create the bridge) runs the cleanup below and then returns the original error.

Cleanup, on a context detached from the caller (`context.WithoutCancel`), each step with its own bound so a slow database cannot starve the Asterisk delete (the values are fixed in Part 3; the sum bounds the extra worker hold on the failure path only):

1. `BridgeEndIfOpen`, 2 s in total including one retry (the second attempt gets what is left of the 2 s). An error is logged and the cleanup continues (criterion 1 does not depend on the database). After this point a later `BridgeCreated` can no longer be read as an open row.
2. `AstBridgeDelete(asteriskID, bridgeID)`. `requesthandler.ErrNotFound` means the bridge does not exist (yet) and is harmless; any other error is logged and not retried here (a second chance exists: a `BridgeCreated` that arrives later finds an ended row and sends another delete; if both fail, the bridge stays, see 2.4). No `bridge_destroy_total` increment (an end by failure is not an Asterisk destroy).

`EventHandlerBridgeCreated` calls `bridgeHandler.Create` (now reconcile-or-insert, no wait, no cache read):

- `BridgeUpdateReported` first. A returned open row: done (a duplicate delivery is harmless; no counter).
- A returned ended row (the cleanup, `BridgeDestroyed` or `Destroy` ended it first): best-effort `AstBridgeDelete` on a detached, bounded context, nothing is written, the row is returned. Because the decision is the database row read after the conditional update, the race with the cleanup closes on both sides: if the update ran first, the cleanup ends and deletes afterwards; if it ran later, it sees the ended row and deletes.
- `ErrNotFound`: insert (counter incremented). If the insert fails, run `BridgeUpdateReported` once more (the other instance may have inserted) and continue with the same two cases, otherwise return the error.

`bridgeHandler.End(ctx, id) (*bridge.Bridge, bool, error)` is the idempotent end (`BridgeEndIfOpen`, then a database read); `Delete` becomes a wrapper over it. `promBridgeDestroyedTotal` increases only when the row was actually ended. `EventHandlerBridgeDestroyed` keeps its first step (`bridgeHandler.Get`, which waits up to 3 s for a row that is missing, so a bridge that `Start` did not create and whose `BridgeDestroyed` overtook its `BridgeCreated` behaves as today) and then calls `End`: the row is ended and the confbridge handler is notified only if this event ended it. For a bridge whose row was already ended (a failed `Start` that was cleaned up, a duplicate event) it does nothing more. This matters because `confbridgehandler.ARIBridgeDestroyed` calls `Terminate(br.ReferenceID)` for any confbridge reference (`confbridgehandler/ari_event.go:54-62`), and `Terminate` moves a `terminating` confbridge to `terminated` (`terminate.go:81-84`); the destroy event of a bridge that never carried the confbridge must not do that. (Today a duplicate event repeats the notification; skipping it is the only behaviour change on that path and is covered by a test.)

`bridgeHandler.Destroy(id)`: an empty id returns an error at once (no 3 s poll). When `AstBridgeDelete` returns `ErrNotFound`, the row is ended through `BridgeEndIfOpen` (the `BridgeDestroyed` event will never come) and the error is still returned as today, so `confbridge Terminating` and the hangup log behave as before. This is also the closing path for the crash window of 2.4. A `Destroy`-ended row followed by a real `BridgeDestroyed` (the bridge existed after all) is not counted in `bridge_destroy_total` (under count by one, accepted).

Caller failure sites (bridge created by a successful `Start`) call `bridgeHandler.Destroy`, which finds the row at once: incoming activeflow create failure, incoming call create failure, outgoing `CallSetBridgeID` failure, confbridge `UpdateBridgeID` failure. The exhaustive table is in Part 3.

### 2.3 Why this meets the acceptance criteria

| Criterion | How |
|---|---|
| 1 any `Start` failure deletes the Asterisk bridge, row or not | Step 3, keyed by asterisk id and bridge id, independent of the row |
| 2 separate bounded context, no extra worker hold on success | `WithoutCancel` plus timeout in step 3; the success path has no extra call and loses the 150 ms poll |
| 3 caller failure paths | Part 3 table; four sites get `Destroy`; recovery is covered by `Start` itself |
| 4 late `BridgeCreated` leaves no open row, order inversion included | the row is pre-inserted; the cleanup ends the row before it deletes; the event handler only updates open rows (conditional update plus re-read) and deletes the bridge of an ended row; `BridgeDestroyed` can no longer precede the row for a bridge `Start` created |
| 5 no worker waits for a same-queue event in call setup (the `Start` path; `Get` keeps its wait for a bridge that `Start` did not create, which no call setup path does) | `Start` no longer waits; `ChannelJoin` and `Destroy` find the row that `Start` inserted |
| 6 events before the row | for `Start` bridges the row exists before any Asterisk event can exist. For a bridge without a row (crash window, bridges that `Start` did not create) behaviour stays as today: `ChannelEnteredBridge` fails at once and its channel id is lost, `BridgeDestroyed` waits 3 s and fails. These are listed in the race table with the reason they are accepted |
| 7 all `Start` callers | the change is inside `Start` |
| 8 tests | Part 3 test plan: RED against current code first |

### 2.4 Risks and trade-offs

- The confbridge path waits again (bounded 3 s) for the real asterisk id before publishing a new bridge, see 2.7; no other path waits. The wait reads the row from the database every 150 ms (up to about 20 reads, each also refreshes the cache), only while a conference bridge is being created; the net DB load of the change stays lower than the old poll for every other path.
- Extra write before the RPC: one `INSERT` plus a cache write per `Start` replaces up to N polled reads. Net DB load goes down under load.
- New residual (acknowledged, not hidden): a process crash or kill between the `INSERT` and the request leaves an open row for which Asterisk has no bridge. Before this change no row existed in that window, so this is a new, narrow failure class, not an existing one. Only the confbridge path self-heals (`IsExist` in `confbridgehandler` `Join` ends such a row); the call path has no such check, and `Destroy` only sends the delete, the row is ended by the `BridgeDestroyed` event that never comes. Mitigations in this change: (a) the window is two statements long and the row is written with `tm_create`, so it is identifiable; (b) `Destroy` ends the row itself when `AstBridgeDelete` reports that the bridge does not exist, so any later cleanup attempt of such a bridge closes it. A periodic sweep of open rows without an Asterisk bridge is not added (no measured signal, C-31); the trigger to add it is a measured count of such rows after rollout.
- `bridge_create_total` is now incremented at insert, and the failure end does not increment `bridge_destroy_total`; an event based `BridgeDestroyed` still does. The two counters were already per instance and event based; the difference exists only for a failed `Start` (create counted, destroy not) and is written into `docs/operations.md` of the service so alert rules are not surprised.
- The row's `type` before `BridgeCreated` is the requested list; the event overwrites it with what Asterisk reports. No code reads `type`, `tech`, `class` or `creator` of a bridge row for decisions (grep in Part 3).
- Shared library: no change in `bin-common-handler`. Nothing leaves `bin-call-manager`.
- No new flag, no worker count change, no async `StasisStart`.

### 2.5 Facts used by the design (checked in code)

- A missing Asterisk bridge reported by `AstBridgeDelete` surfaces as `requesthandler.ErrNotFound` (`bin-common-handler/pkg/requesthandler/common.go:24, 63-70, 113`), testable with `errors.Is`. No change in `bin-common-handler` is needed.
- Every `Start` caller creates a fresh UUID bridge id (`callhandler/start.go:300, 380, 654`, `confbridgehandler/join.go:136`, `externalmediahandler/start.go:108, 333`), so an ended row never receives the `BridgeCreated` of a different, wanted bridge.
- `confbridgehandler/join.go:141-152` does not store the id of a failed `Start`, so no other record points at the ended row.
- `dbhandler` bridge updates are by id only and have no `tm_delete` filter (`dbhandler/bridge.go:167-260`).
- Nothing reads a bridge row's `type`, `tech`, `class`, `creator` or `video_*` for decisions (grep in `bin-call-manager`, non-test: only `ari_bridge.go` writes them).

### 2.6 Notes on the design

- Decisions are read from the database, the cache is refreshed after every end or update; the cleanup steps have separate bounds and the end failure does not stop the Asterisk delete; a non-404 delete failure has a second chance through the late `BridgeCreated`, and when both fail the bridge stays (residual, same trigger rule as 2.4: measured count of old empty Asterisk bridges after rollout).
- `ARIBridgeDestroyed` notifies `Terminate` by `br.ReferenceID` (not by bridge id): the destroy event of a failed `Start` bridge is not forwarded, because the row was already ended.
- The `Destroy` after a confbridge `UpdateBridgeID` failure makes Asterisk send `BridgeDestroyed`, which reaches `Terminate(br.ReferenceID)`. `Terminate` acts only on a confbridge in the `terminating` status, so for the live confbridge of a join it is a no-op, as for any normal destroy of a confbridge bridge.
- `Destroy` keeps returning the `ErrNotFound` error (no change for `Terminate` of a confbridge) and only additionally ends the row.
- `IsExist` ends the row on any `AstBridgeGet` error today. After this change a transient error on a bridge younger than its `BridgeCreated` could end a live row and a later `BridgeCreated` would then delete the live bridge; `IsExist` is only called for the stored bridge of an existing confbridge (`join.go:61`), whose `BridgeCreated` was processed long before. Accepted, listed in the race table, not changed.
- A recovery caller records the bridge id before `Start`, so a `Destroy` that ends the row before `Start` returns can make `Start` return an already ended row as success; the later steps then fail at `ChannelJoin` and call `Destroy` (no-op), the channel is hung up. Accepted, listed in the race table.
- Part 3 tests use the real `parseResponse` path for the 404 (typed error first, `common.go:127-137`) where it is cheap, and list the existing tests that change (`bridgehandler/db_test.go` Create tests, `start_cov_test.go`, `destroy_test.go`, `arieventhandler` bridge tests, regenerated `mock_main.go`).


### 2.7 Amendment: asterisk id of the pre-inserted row, worker hold

Defect found after the first version: the pre-inserted row keeps the `asteriskID` argument of `Start`. The call, external media and incoming paths pass the id of the Asterisk that owns the channel (a real id: it comes from a channel row that an event created), but the confbridge path passes the routing alias `requesthandler.AsteriskIDConference` (`confbridgehandler` `createConfbridgeBridge`, the `Start` call). Before this change the row got the real id from the `BridgeCreated` event, because `Start` waited for it. After it, the alias would stay forever, and `Join` would fail: `createConfbridgeBridge` is followed at once by `createEndpointTarget` (`Join` calls it right after `createConfbridgeBridge`), which reads the row and looks up the cache key `asterisk.<real id>.address-internal` (written by the proxy, `voip-asterisk-proxy/cmd/asterisk-proxy/main.go:197`). The alias key does not exist. The later bridge requests (`ChannelJoin`, `Play`, `Destroy`, `IsExist`, `AstBridgeDelete`) would also go to the alias queue. The alias queue `asterisk.conference.request` is a shared durable queue that every conference Asterisk proxy consumes, so with more than one conference Asterisk a request that goes through the alias may reach an instance that does not hold the bridge, and a 404 from `IsExist` or `Destroy` would end a live row.

Decision, in three parts:

1. The `BridgeCreated` reconcile overwrites `asterisk_id` with the event value. `BridgeUpdateReported(ctx, id, asteriskID, type, tech, class, creator, videoMode, videoSourceID)` sets it, still only while the row is open, and never touches `channel_ids`, reference, name or timestamps. `deleteIfEnded` and the insert-race retry use the asterisk id of the event, not the one stored in the row (an ended row is not updated and may still hold the alias). A bridge without a row is inserted with the event value, as before.
2. The confbridge path (the only caller that passes the alias) does not publish the bridge before its real id is known. After `Start` succeeds, `createConfbridgeBridge` waits, bounded, until the row's `asterisk_id` is no longer the alias, and only then calls `UpdateBridgeID`. Everything that finds the bridge through the confbridge (`createEndpointTarget`, every later joiner, `IsExist`) therefore sees the real id. The wait is a new `bridgeHandler.WaitAsteriskID(ctx, id, alias)`; it reads the row from the database (`BridgeGetFromDB`, not the cache, because a best effort cache write could otherwise make a live bridge look unreported) every 150 ms for at most 3 s (the same constants as the old wait), returns the row when its `asterisk_id` differs from the alias, and returns an error at once when the row is ended (a `BridgeDestroyed` was handled first) or missing, and at the bound. On an error the bridge is destroyed with `Destroy` using a context that does not depend on the caller (`WithoutCancel` and a 3 s bound, like `startCleanup`) and the join fails with an error, as the old `Start` wait did, but without leaving the bridge. This is a same-queue wait again, accepted and limited: it exists only where a join creates a new conference bridge (a first join of a confbridge, which is part of call setup of a conference call, so it is not absent from call setup), it is bounded by 3 s, and `Join` is reached from the flow action path (`ActionNext`), which also runs inside event workers (for example after a playback finished, a channel state change, or the `StasisStart` of an incoming call), and from the `confbridge` join RPC. So both an event worker and an RPC worker can be held for up to 3 s. This is the self-wait of the title again, restricted to a conference bridge creation: the event workers (20 per instance) are a pool, so one held worker does not block the `BridgeCreated` that releases it, but a backlog that holds all of them makes every such join fail after 3 s (as the old wait did) and now destroys the bridge (see the trigger below). It is stated as an accepted residual risk of this change; the removal is the proxy reporting the real id in the create response (proposal, not in this change). The wait is released only when `BridgeCreated` has been handled by an event worker, so under an event backlog the join fails after 3 s as the old `Start` wait did, and now the bridge is destroyed. The trigger to revisit it is a measured worker occupation by conference bridge creation; the clean fix is for the proxy to report the real id in the `AstBridgeCreate` response, which would change `bin-common-handler` and the proxy and is not in this change (C-31).
3. `startCleanup` reads the current row (`BridgeGetFromDB`) after ending it and sends `AstBridgeDelete` to the `asterisk_id` of that row when it is not empty (a `BridgeCreated` that was handled before the failure has replaced the alias). When the read fails, the argument value is used. The extra database read exists on the failure path only.

Field survey (fields that the pre-insert fixes from the `Start` arguments): `asterisk_id` (now overwritten, this finding), `type` (overwritten), `tech`, `class`, `creator`, `video_mode`, `video_source_id` (overwritten, empty before), `name` (the event reports the requested name, not overwritten, identical), `reference_type` and `reference_id` (parsed from the same name by `Start` and by the event handler, identical, not overwritten), `channel_ids` (the event never writes it, by design), `tm_create` (the insert time, one request earlier than the creation, no reader), `tm_update` and `tm_delete` (managed by the database handler).

`Start` callers: the incoming call setup in `callhandler/start.go` passes `cn.AsteriskID`; `externalmediahandler/start.go:110, 335` pass `ch.AsteriskID` and `joinCh.AsteriskID` (channel rows created by events, real ids); `confbridgehandler` `createConfbridgeBridge` passes the alias. `AsteriskIDCall` is used only for channel creation, never for `Start`.

Accepted residual: after the wait times out or the process stops between `Start` and the wait, the row holds the alias until `BridgeCreated` is handled; the bridge was destroyed by the timeout path, and a crash leaves an open alias row with no `UpdateBridgeID` (the confbridge does not know it). With one conference Asterisk the alias and the real id name the same instance; with more than one the cleanup of a failed `Start` can still send its delete through the alias when the row has not been updated yet, and the late `BridgeCreated` then finds the ended row and deletes the bridge with the real id.

Worker hold of the failure path: at most 3 s (create response timeout) + 2 s (end, one retry included) + 3 s (delete) = 8 s per failed `Start`, plus one more read when the cleanup looks up the row; it runs only when a failure already happened (before the change the failure path held 3 s and left the bridge). `deleteIfEnded` runs for every `BridgeCreated` that finds an ended row, which happens once per failed `Start` and also for the ordering cases of rows 5, 6, 8, 12, 16 of the race table and for a duplicate delivery; each is one delete request bounded by 3 s inside the event worker. How to check in operation: the log lines "Deleted the bridge of the failed start", "Could not delete the bridge of the failed start" and "The row of the created bridge is ended already" (count per minute), the gap between `bridge_create_total` and `bridge_destroy_total` after rollout, and the event queue length of the service; the trigger to revisit is a sustained rate of failed `Start` that appears as queue growth. For the confbridge wait: the frequency of the log line of the timeout `Destroy` and the worker occupation of both the event queue and the RPC listen queue.

Pre-existing, not changed: two joiners that find no valid bridge at the same time each create a bridge and `ConfbridgeSetBridgeID` overwrites unconditionally (`dbhandler/confbridge.go`), so the loser's bridge is orphaned. The wait lengthens the window by up to 3 s; it is listed in the race table notes and accepted, as no measured signal exists (C-31).

## Part 3. Detailed design

### 3.1 Code changes (bin-call-manager only)

| File | Change |
|---|---|
| `pkg/dbhandler/bridge.go`, `main.go` (interface), regenerated `mock_main.go` | add `BridgeEndIfOpen`, `BridgeUpdateReported` (takes the event `asteriskID` and overwrites `asterisk_id` with it, see 2.7; returns the database row), and `BridgeGetFromDB(ctx, id)` (public wrapper of `bridgeGetFromDB`: reads the database directly and refreshes the cache), all with a cache refresh from the database after the write. The read-back of `Start`, the read of `End` and the `Create` decisions use only these, never `BridgeGet` (cache first). `BridgeEnd` stays (no `bridgehandler` caller after the change; kept to avoid dead-code churn, per the surgical-change rule) |
| `pkg/bridgehandler/start.go` | pre-insert, `AstBridgeCreate`, detached cleanup (end, read the row, delete to the row's `asterisk_id`) with fixed bounds |
| `pkg/bridgehandler/db.go` | `Create` becomes reconcile-or-insert (the event `asteriskID` goes to `BridgeUpdateReported` in both updates, and `deleteIfEnded(ctx, asteriskID, row)` deletes with it); new `End`; `Delete` wraps `End`; shared `insertBridge`; counters only at real insert and real end |
| `pkg/bridgehandler/etc.go` | none in code: `IsExist` calls `Delete`, which becomes the idempotent `End` wrapper; the semantics (end the row when Asterisk has no bridge) are unchanged, only the counter now counts a real end once |
| `pkg/externalmediahandler/*` | no change (its `Start` calls and its `Destroy` failure handling already cover L14, L15 through `Start`) |
| `pkg/bridgehandler/destroy.go` | empty id fails at once; `ErrNotFound` from `AstBridgeDelete` ends the row and still returns the error |
| `pkg/bridgehandler/main.go` (+ `mock_main.go`) | interface: add `End`; constants `startCleanupEndTimeout = 2s`, `startCleanupDeleteTimeout = 3s` |
| `pkg/arieventhandler/ari_bridge.go` | `BridgeDestroyed` uses `End` and notifies the confbridge handler only when this event ended the row |
| `pkg/callhandler/start.go` | `Destroy(callBridgeID)` on activeflow create failure and call create failure (incoming), on `CallSetBridgeID` failure (outgoing) |
| `pkg/confbridgehandler/join.go` | `Destroy(br.ID)` when `UpdateBridgeID` fails; after `Start`, bounded wait (150 ms poll, 3 s) until the row's `asterisk_id` is not the alias, else `Destroy` and fail (2.7) |
| sqlite test schema `scripts/database_scripts_test/table_bridges.sql` | no change (`channel_ids` json, `tm_delete` nullable already). sqlite cannot run the JSON append functions, so `BridgeAddChannelID` keeps its golden `ToSql` tests; the new statements contain no JSON function and run on sqlite |
| tests | see 3.5 |
| `docs/operations.md`, `docs/architecture.md` of the service | counters semantics, bridge row lifecycle (pre-insert, reconcile) |

Cleanup bound: the failure path of `Start` can hold the worker for at most `AstBridgeCreate` response timeout (3 s, `requestTimeoutDefault`) + 2 s (end) + 3 s (delete) = 8 s, and only when something already failed. The success path holds it for the insert, the read-back and the `AstBridgeCreate` RPC only (the 150 ms poll and the 3 s wait are gone). The insert and the read-back use the caller context and have no extra bound (the same as every database call in this service). The delete bound of 3 s equals the request timeout of `AstBridgeDelete` itself (`requestTimeoutDefault`, `ast_bridge.go:51`), so the RPC timeout fires first and the context is only the backstop. Compared with today's failure path (3 s wait, no cleanup) the extra hold is bounded, and it runs where the system is already in trouble, so it is capped by constants, not retried.

`Start` bridge `type` stored before the event: the requested types joined by `,` (for example `mixing,video_sfu`); the `BridgeCreated` update overwrites it with what Asterisk reports. A test pins this overwrite.

### 3.2 Leak path table (every route from "bridge created in Asterisk" to "failure")

Line numbers are of origin/main d975380e8 (before the change).

| # | Where | Failure | Today | After |
|---|---|---|---|---|
| L1 | `bridgehandler/start.go:19-23` | `AstBridgeCreate` error or response timeout | no cleanup, bridge may exist | cleanup: end row, `AstBridgeDelete` (404 ok) |
| L2 | `bridgehandler/start.go:25-29` | row wait timeout | leak | wait removed; read-back failure runs the cleanup |
| L3 | `callhandler/start.go:300-304` (outgoing `addCallBridge`) | `Start` error | see L1, L2 | covered by `Start` |
| L4 | `callhandler/start.go:307-311` (outgoing `CallSetBridgeID`) | db error | `HangingUp` then `Destroy("")` leak | `Destroy(bridgeID)` before `HangingUp`; `Destroy("")` fails at once |
| L5 | `callhandler/start.go:313-318` (outgoing `Dial`) | error | `Hangup` -> `Destroy(c.BridgeID)`, bridge id was stored | unchanged, row exists now so no wait |
| L6 | `callhandler/start.go:406-410` (recovery `addCallBridge`) | `Start` error | leak, id stored before `Start` | covered by `Start`; later `Hangup` `Destroy` finds the ended row, the delete is harmless |
| L7 | `callhandler/start.go:473-475` (`addCallBridge` `ChannelJoin`) | error | `Destroy` (worked only with a row) | works at once |
| L8 | `callhandler/start.go:654-659` (incoming `addCallBridge`) | `Start` error | see L1 | covered by `Start` |
| L9 | `callhandler/start.go:674-678` (incoming activeflow create) | error | channel hangup only, no call row, leak | `Destroy(callBridgeID)` then hangup |
| L10 | `callhandler/start.go:704-739` (incoming call `Create`) | error | same as L9 | `Destroy(callBridgeID)` then hangup |
| L11 | `callhandler/start.go:741-780` (`setVariablesCall`, `ActionNext`) | error | `hangingUpWithCause` -> `Hangup` -> `Destroy(c.BridgeID)`, call row has the bridge id | unchanged |
| L12 | `confbridgehandler/join.go:141-145` | `Start` error | see L1 | covered by `Start` |
| L13 | `confbridgehandler/join.go:149-152` (`UpdateBridgeID`) | error | leak | `Destroy(br.ID)` |
| L14 | `externalmediahandler/start.go:110-114`, `335-339` | `Start` error | see L1 | covered by `Start` |
| L15 | `externalmediahandler/start.go:127-131`, `153-157`, `354-358`, `381-385`, `cleanupLateCallJoin` | later failures | `Destroy(br.ID)` | unchanged, works at once |

Out of the list on purpose: success paths where the call later ends normally (`Hangup` -> `Destroy`, confbridge `Terminate`), and the snoop leak the analysis noticed (bridge older than the run, different cause).

### 3.3 Race table (rows are the order in which events or calls are processed)

`X` = `Start` cleanup, `C` = `BridgeCreated`, `D` = `BridgeDestroyed`, `J` = `ChannelJoin`, `E` / `L` = `ChannelEnteredBridge` / `ChannelLeftBridge`.

| # | Order | Row result | Asterisk bridge | Side effects |
|---|---|---|---|---|
| 1 | normal: insert, create, C, J, E | open, then channels added | live | none extra; C updates reported fields only |
| 2 | J or E processed before C (the case the removed wait used to hide) | row exists from the insert, join and channel add work | live | `channel_ids` kept: C never writes it |
| 3 | C, then X (end, delete) | ended | deleted | D arrives: `End` returns not-ended, no counter, no confbridge notification |
| 4 | X (end), C, then delete finishes | ended | deleted by X, C sends a second delete (404) | harmless |
| 5 | X completes, C arrives later (request was delayed) | ended | C deletes it | no leak |
| 6 | X, D, C | D: `End` not-ended; C sees ended and deletes | deleted | harmless |
| 7 | caller failure `Destroy` then D | ended by D (`End` ended, counter +1, confbridge notified) | deleted | same as today |
| 8 | `Destroy` gets 404 (bridge gone, event missed): `End` by `Destroy` | ended | none | the error is still returned; a later D, if any, is not counted (under count by one) |
| 9 | two instances: C processed twice | one insert (the loser re-runs the update path) | live | counter once |
| 10 | no row (crash window, bridge not made by `Start`): E before C | `E` fails, channel id lost (as today); C inserts the row with empty `channel_ids` | live | accepted: only bridges made by `Start` carry channels in call-manager; the crash window is 2.4 |
| 11 | no row: D before C (not made by `Start`) | D waits 3 s in `Get`, fails; C inserts an open row | gone | residual as today; no call-manager path creates such a bridge |
| 12 | recovery: row id stored before `Start`, `Destroy` ends the row before `Start` returns | ended row returned as success; `ChannelJoin` then fails and calls `Destroy` (no-op), channel hung up | deleted | accepted, self-heals |
| 13 | `IsExist` ends the row on a transient `AstBridgeGet` error of a live bridge | ended | live until C-like event; none arrives (C was long processed) | accepted, as today |
| 14 | cleanup `AstBridgeDelete` fails with non-404 and C arrives later | ended | second delete from C | no leak when C arrives; if both fail the bridge stays (residual) |
| 15 | cache says open, database says ended | every decision reads the database; the end and update refresh the cache | n/a | heals |
| 16 | Start bridge, D processed before C by another worker (no X) | D ends the row and notifies; C then reads an ended row and sends a delete (404) | gone | safe |
| 17 | X: `BridgeEndIfOpen` fails (database error), `AstBridgeDelete` returns 404 (request not yet at Asterisk), C arrives later | open row, live bridge (C updates an open row) | live, empty | accepted double fault (database down and a delayed request together). The retry inside the 2 s bound only shrinks it for a short blip and does not remove it; no test pins the residual outcome, `Test_Start_end_retry_once` pins the bound |

### 3.4 Same-pattern survey (handlers that wait on a row another queue event creates)

| Site | Pattern | Related to the collapse? | Action |
|---|---|---|---|
| `bridgehandler.Start` (`start.go:25`) | waits for `BridgeCreated` row | yes (measured) | removed in this PR |
| `bridgehandler.Destroy("")` from `callhandler/hangup.go:45` | polls 3 s for an id that cannot exist | yes, outgoing no-bridge hangups | fixed in this PR |
| `bridgehandler.Get` users, full list from grep: `bridgehandler/channel.go:19,42`, `playback.go:27`, `etc.go:16`, `destroy.go:18`, `arieventhandler/ari_bridge.go:64`, `ari_playback.go:82`, `callhandler/start.go:815`, `arievent.go:152`, `confbridgehandler/ari_event.go:92`, `terminate.go:134`, `join.go:168`, `externalmediahandler/start.go:443,508`, `recordinghandler/recording.go:175` | wait for a bridge row | no: rows of `Start` bridges exist before any caller can ask | none needed |
| `channelhandler.Get` (`channelhandler/db.go:111-135`) | waits for a channel row created by `ChannelCreated` | possible under any queue backlog (a `StasisStart` before its `ChannelCreated`), not seen in the run | proposal only |
| `bridgehandler.Get` for a bridge without a row (rows 10, 11) | wait | no call setup path | none |

Proposals (not in this PR, C-30): (1) the same pre-insert idea for channels created by call-manager itself (originate and snoop start), (2) a sweep of open bridge rows without an Asterisk bridge, only after a measured count after rollout, (3) the old snoop bridge residue noticed in the analysis.

### 3.5 Test plan

RED procedure (the new database and handler methods do not exist on origin/main, so tests that expect them cannot compile there). Stage A adds the interface methods, the regenerated mocks, and stubs that keep today's behaviour (the new dbhandler methods return a "not implemented" error; `Start`, `Create`, `Destroy`, `BridgeDestroyed` stay unchanged) together with all new tests. The full list runs on stage A and the output is saved as the RED evidence. The saved output distinguishes two kinds: (1) behaviour tests (cleanup, no wait, caller `Destroy`, notification suppression) fail because the behaviour differs, and the failure message is quoted; (2) new-method unit tests (`BridgeEndIfOpen`, `BridgeUpdateReported`, `BridgeGetFromDB`, `End`) fail on "not implemented" and are labelled as such, they are not claimed as behaviour evidence. Tests that compile on untouched origin/main (labels R1 to R4 in the table: `Test_Start_failure_cleanup` with the existing mock API only, `Test_Destroy_empty_id`, the three caller `Destroy` tests, the success path "no delete" test) are additionally run on an unmodified scratch copy of origin/main. Stage B implements and the same list is run again as GREEN.

| Test (package, name) | Verifies | Race row / criterion |
|---|---|---|
| R1 `bridgehandler` `Test_Start_failure_cleanup` (AstBridgeCreate error, response timeout; uses `BridgeEndIfOpen`, so on main only its delete assertion is run) | end then delete with 404 harmless; error returned; cleanup ctx not cancelled when the caller ctx is cancelled | L1, crit 1, 2 |
| `bridgehandler` `Test_Start_no_wait` | success path: one insert, one `AstBridgeCreate`, no repeated `BridgeGet` and no delete; returns without polling even if `BridgeCreated` never comes | crit 5, 8 |
| `bridgehandler` `Test_Start_insert_fail` | no `AstBridgeCreate` after a failed insert | design 2.2 |
| `bridgehandler` `Test_Start_readback_fail`, `Test_Start_end_fail_still_deletes`, `Test_Start_end_retry_once` | cleanup independence, retry once | L2, row 17 |
| `bridgehandler` `Test_Create_branches` | missing row inserts (counter once); open row updates reported fields only; ended row sends delete and writes nothing; update then ended re-read sends delete; insert race falls to update | rows 1, 4, 5, 6, 9 |
| `bridgehandler` `Test_End_idempotent` | second end changes nothing, no counter, no overwrite of `tm_delete`; cache-open/DB-ended heals | rows 3, 7, 15 |
| R2 `bridgehandler` `Test_Destroy_empty_id` and `Test_Destroy` (extended) | empty id fails with no database call; 404 (through the real `parseResponse`) ends the row and returns the error | L4, row 8 |
| `bridgehandler` `Test_Create_late_delete_fails_then_second_chance` | non-404 failure of the cleanup delete, later C deletes again | row 14 |
| `arieventhandler` `Test_BridgeDestroyed_notify_only_when_ended` | D of an already ended row: no confbridge notification, no counter; D of an open row: ended and notified | rows 3, 6, 16 |
| `arieventhandler` `Test_BridgeCreated_calls_create` | handler passes the event fields to `Create` | crit 4 |
| `dbhandler` `Test_BridgeUpdateReported_overwrites_asterisk_id` (row seeded with the alias, the event value replaces it), `bridgehandler` `Test_Create_passes_event_asterisk_id`, `Test_Create_ended_row_deletes_with_event_asterisk_id`, `Test_Create_insert_race_uses_event_asterisk_id`, `Test_Start_cleanup_deletes_to_row_asterisk_id` (BridgeCreated before the failure; read failure falls back to the argument), `confbridgehandler` `Test_createConfbridgeBridge_waits_for_real_asterisk_id` (alias, alias, real: `UpdateBridgeID` after the wait), `Test_createConfbridgeBridge_wait_timeout_destroys` (the wait fails: `Destroy` with a context that survives a cancelled caller, error, no `UpdateBridgeID`; the alias-to-the-end and ended-row outcomes are pinned by `Test_WaitAsteriskID`), `bridgehandler` `Test_WaitAsteriskID` (reads the database not the cache, ended row and missing row fail at once, bound), `Test_createConfbridgeBridge_real_id_no_wait` (2.7) | alias replaced; ended row deleted through the real id | 2.7 |
| `dbhandler` (sqlite) `Test_BridgeEndIfOpen`, `Test_BridgeUpdateReported`, `Test_BridgeGetFromDB`; `Test_buildBridgeUpdateReported_golden` | end once; update leaves `channel_ids`, `tm_delete`, reference untouched and ended rows untouched; database read bypasses a stale cache; SQL shape pinned | rows 2, 15 |
| `dbhandler` `Test_BridgeCreate_channel_ids_empty_array` | the pre-insert stores `[]`, not `NULL` | design 2.2 |
| R3 `callhandler` `Test_startCallTypeFlowWithOwner_failure_destroys_bridge` (activeflow create failure, call create failure), `Test_startContextOutgoingCall_set_bridge_failure_destroys_bridge`, success path variants assert no `Destroy` | L4, L9, L10 | crit 3 |
| R4 `confbridgehandler` `Test_createConfbridgeBridge_update_failure_destroys_bridge` | L13 | crit 3 |
| Ordering tests, mock based (sqlite cannot run the JSON append, so no real-database ordering test): `bridgehandler` `Test_ChannelJoin_after_Start_no_wait` (after `Start` returns, `ChannelJoin` and `Get` find the row on the first read with no wait), `Test_Create_event_never_writes_channel_ids` (the event path calls only `BridgeUpdateReported`, which has no `channel_ids` column), `dbhandler` `Test_BridgeUpdateReported` on a seeded row with `channel_ids` filled (unchanged after the update) | row 2 | crit 6 |
| existing-test updates: `bridgehandler/db_test.go`, `start_cov_test.go`, `destroy_test.go`, `etc_test.go`, `db_cov_test.go`, `dbhandler/bridge_test.go`, `bridge_cov2_test.go`, `arieventhandler/ari_bridge_test.go`, `ari_bridge_cov2_test.go`, `callhandler/start_test.go`, `recovery_switch_test.go`, `hangup_test.go`, `bridge_test.go`, `confbridgehandler` join tests, regenerated mocks | contract changes | all |

Rows 10, 11, 12, 13 of the race table are accepted behaviours with no code change; they are covered by the existing tests that stay green (no new test), and are written into the service docs.

### 3.6 Verification plan

Evidence limits: no automated test runs the MySQL JSON append against a real engine (sqlite cannot), so row 2 rests on the structural property that the event path never writes `channel_ids`. R1 and R2 are split at implementation into a delete-assertion-only test that compiles on origin/main and a stage A only test. If `BridgeEnd` is flagged as unused by lint it is removed. The monitoring trigger for the accepted double-fault residual (row 17) is written into the service `docs/operations.md`.

`go mod tidy`, `go mod vendor`, `go generate ./...`, `go test ./...`, `golangci-lint run` in `bin-call-manager`; `scripts/check-*.sh`; service docs sync; no change in `bin-common-handler`; no OpenAPI or RST change (internal only); no migration.
