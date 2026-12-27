# VOIP-1860: keep the answer when the Ringing and Up events overlap

Status: design and detailed design

## 1. Problem

The `ChannelStateChange` events of one channel are consumed by several workers and replicas at once. When a callee sends 180 and 200 back to back, the Ringing and Up events are processed at the same time and the answer can be lost: the channel stays `Ringing`, the call never becomes `progressing`, and none of the post answer actions run.

Causes (all in `bin-call-manager`):

1. The channel handler writes the state, then reads the channel back through a cache first read, and every later branch uses the state it read back, not the state of the event. Ringing can overwrite Up between the write and the read. The SIP info update of an outgoing Up reads the channel back a second time.
2. Channel and call status writes are filtered by id only. The call handler checks `IsUpdatableStatus` on a row it read earlier, then writes without a condition.
3. `UpdateStatus` picks the event type from a cache first read after the write.
4. The cache refresh is a DB read followed by a cache write, so an older value can be written last.
5. A call with early execution starts its flow only from the Ringing processing. If Up is processed first, or no 180 arrives, nothing starts the flow.

## 2. Required behavior

Unless a hangup or cancel overlaps, and while the processing instance stays alive:

- Any order of Ringing and Up ends with channel `Up` and call `progressing`. Branches and published event types do not depend on cached values.
- The body of `call_progressing` and the post answer actions use the DB row read after the transition succeeded.
- `call_progressing`, groupcall answer, confbridge answer, RTP debug start, flow progress and the call bridge peer answer happen once, also for a redelivered or duplicated Up. A redelivered Up still finishes the work when the channel is already `Up` and the call is not yet `progressing`.
- An early execution call starts its flow once, whatever the order, and also without any Ringing.
- A late Ringing (one that fails to move the call to `ringing`) changes no call state, publishes nothing, starts no flow and logs no ERROR.
- Recovery and join channels act on the Up event itself.
- The normal order behaves as before.

## 3. Approach

No new structure (no per channel serialization, no schema or shared library change, no flag). Five rules:

1. **Branch on the event state.** `ARIChannelStateChange` of the channel handler returns the channel read from the DB, with `State` set to the state of the event. The call and confbridge handlers keep their signatures.
2. **A channel that is `Up` does not go back.** The Ringing write of the channel is conditional on `state <> 'Up'`. A refused write is not an error and writes nothing, including `tm_ringing`.
3. **Call transitions are single conditional statements** used by the ARI event path only: `ringing` from `dialing`, `progressing` from `dialing` or `ringing`. Only the writer that changed the row publishes the event and runs the actions. A Ringing that does not change the row, whether refused by the existing status check or by the conditional write, returns no error: it publishes nothing, starts no flow and logs below ERROR. This also covers the normal Ring of an incoming call that was already created as `ringing`. The unconditional writes behind `UpdateStatus` stay as they are, because the operator CLI forces states through it.
4. **Read from the DB after a write** that a decision depends on. The event type is the transition that was performed.
5. **The Ringing processing re-checks the DB after it filled the cache.** This holds for the channel and for the call. The cache is refreshed, the DB is read again, and the cache is rewritten until the row it holds is the row in the DB (bounded). The whole row is compared, so these extra cache writes also take in a field which another writer wrote meanwhile. Whatever Up commits after the last read refreshes the cache after this writer, and whatever committed before it is picked up. The channel does this inside its Ringing write. The call does it in the conditional `ringing` write and once more after the early execution flow start, because the action writes of that flow refresh the call cache too and could leave the row read before the `progressing` commit. A stale `ringing` in the call cache would matter: hang up and the confbridge join read the call status from the cache.

Post answer confbridge join: with early media off, a `connect` call joins the confbridge after the answer. The Up processing then sees no `confbridge_id`, and `joinedTypeConnect` answers the confbridge. It reads the call status from the cache, which is correct because the `confbridge_id` write refreshes the cache of that call from the DB before the statuses are read. The design keeps this order, and a test covers it.

### 3.1 Early execution

The `ringing` transition can only succeed while the call is `dialing`, so it cannot succeed after the `progressing` commit. Therefore, after a successful `progressing` transition, `tm_ringing` of the row is final: set means the Ringing processing moved the call and started the flow, unset means nothing started it and the Up processing does.

This holds for outgoing calls only, which are the only ones with early execution. Incoming calls can be created as `ringing` without `tm_ringing`; the incoming Up path returns before any flow decision, and the `progressing` condition does not look at `tm_ringing`.

### 3.2 Late Ringing

A late Ringing never writes `tm_ringing` of the call. The channel keeps it unset only when the Ringing write comes after the channel is `Up`; a Ringing that reached the channel first has already set it, and a repeated Ringing or a second failover channel finds the call `tm_ringing` already set. For the call, `tm_ringing` means "the call entered ringing"; a late value would be later than `tm_progressing` and give a negative ring time to the clients that subtract the two. The result is the same shape as an answer without any 180, which clients already handle.

If the channel is already `Up` but the call is still `dialing` (the Up processing is in flight), the Ringing transition may still succeed. That is not a late Ringing: the call goes `ringing`, then `progressing`.

### 3.3 Duplicated Up

The loser of the conditional `progressing` write returns the same "status change is not possible" error the existing check returns, so the call bridge peers are not answered a second time.

## 4. Alternatives rejected

- **Per channel serialization of events**: needs a change of the shared message consumer or a distributed lock. Much larger, and not needed.
- **Conditional writes only**: the cache first read back can still return `Ringing`, and a late Ringing that reads `Up` would run the Up processing.
- **Versioned cache writes (compare and set in Redis)**: changes every write of the cache handler. The writes of the Ringing processing are covered by rule 5; rare reorders by other writers are accepted (section 5).
- **Transaction with row lock around check and write**: the single conditional statement gives the same guarantee.
- **Start the early execution flow in the Up processing based on the status read before the write**: a Ringing that succeeds after that read starts the flow a second time.

## 5. Residual risks

- The instance dies after the call was written and before the actions run: the actions are lost, as today. The same holds when the DB read after a transition fails: for `ringing` of an early execution call the flow is then not started, because the answer sees `tm_ringing`.
- Publish order is not guaranteed. When Up overtakes a successful Ringing, `call_ringing` can be published after `call_progressing`, and its body (the DB row) can already show `progressing`.
- Cache refreshes of other field writes (not made by the Ringing processing) are not ordered, as today. A refresh that read the row before the `progressing` commit and writes it last leaves an older status in the cache until the next write of that row. Hang up, confbridge join, recording and media start read the status from the cache and would act on it. The same applies if the instance handling Ringing dies before its last cache check.
- Hangup and cancel overlapping with Ringing or Up are not handled by this change. One effect differs: when `canceling` or `terminating` is committed between the status check and the write, the event path now leaves it instead of writing `ringing` or `progressing` over it.
- During a rolling update, the old instances still write without conditions, so the old behavior can occur while both versions consume events. An old Ringing processing that overlaps a new Up processing of an early execution call can start the flow twice.

## 6. Documentation

`docs/domain.md` (state transition rules) and the public documentation in `bin-api-manager/docsdev` with its rebuilt HTML: the flow action reference (with `early_execution`, a call answered without ringing runs the flow at answer) and the troubleshooting page, which says the actions start on INVITE although they start at ringing.

## 7. Detailed design

All paths are under `bin-call-manager`.

### 7.1 `pkg/dbhandler`

| Function | Change |
|---|---|
| `ChannelSetStateRinging` | `UPDATE ... SET state, tm_update, tm_ringing WHERE id = ? AND state <> 'Up'`. No row changed: return nil, no cache write. Row changed: `channelSettleCache`. The signature stays. |
| `ChannelGetFromDB` (new) | The existing cache bypassing read, exported. |
| `CallSetStatusRingingIfDialing` (new) `(bool, error)` | Same columns as `CallSetStatusRinging`, `WHERE id = ? AND status = 'dialing'` through `callUpdateWhere`; then `CallSettleCache` when a row changed. |
| `CallSetStatusProgressingIfUnanswered` (new) `(bool, error)` | Same columns as `CallSetStatusProgressing`, `WHERE id = ? AND status IN ('dialing','ringing')` through `callUpdateWhere`. |
| `CallSettleCache` (new) | Rule 5 for a call. |

`channelSettleCache` and `CallSettleCache`: read the row from the DB and write it to the cache, then read again; stop when the row equals the cached one, otherwise write and repeat. At most 3 reads. Errors end the loop and are not returned: the DB write already happened, and the caller must go on.

`tm_update` changes on every write, so MariaDB and MySQL report a matched row as changed.

`CallSetStatusRinging` and `CallSetStatusProgressing` are unchanged and remain the path of `UpdateStatus` (operator CLI, hang up).

### 7.2 `pkg/channelhandler`

- `UpdateState` and `UpdateSIPInfoByChannelVariable` read the channel with `ChannelGetFromDB`.
- `ARIChannelStateChange` decides the SIP info update on `e.Channel.State` and returns the channel with `State = e.Channel.State`.

### 7.3 `pkg/callhandler/status.go`

`updateStatusRinging`:

1. Status check fails: log, return nil.
2. `CallSetStatusRingingIfDialing`; error: return it; no row changed: return nil.
3. `CallGetFromDB`; publish `call_ringing`.
4. Early execution: `ActionNext`, with `CallSettleCache` deferred so that it runs on every return.

`updateStatusProgressing`:

1. Status check as today.
2. `CallSetStatusProgressingIfUnanswered`; error: return it; no row changed: return the same "status change is not possible" error as the check.
3. `CallGetFromDB`; publish `call_progressing`.
4. RTP debug, groupcall answer, confbridge answer as today, from that row and the channel.
5. Early execution (the flag of `c.Data`, as today) and `tm_ringing` of the row read in step 3 set: done. Otherwise `ActionNext`.

### 7.4 Tests

`pkg/subscribehandler`: the ARI event JSON enters `processEventAsteriskProxy` and runs through the real event, channel, call, confbridge, DB (sqlite) and cache (miniredis) handlers. The external requests, the event publisher, the groupcall handler and the bridge handler are mocked; confbridge answers are observed on the channel answer requests. The call requests that the confbridge handler makes (`CallV1CallUpdateConfbridgeID`, `CallV1CallGet`) are delegated to the real call handler, so the cache refresh and the status read run as in production. The DB and cache handlers are wrapped with hooks, so the test itself places the second event at an exact point; no delays or repetition.

The hooks sit on calls that exist before and after the fix, so the same test file runs on both: `CallGetByChannelID`, `ChannelSetStateAnswer`, `ChannelSetStateRinging`, the cache `ChannelSet`/`CallSet` (matched by the state or status written; "Ringing changed the call" is the `CallSet` with status `ringing`) and the request mock. "Red" cases must fail on the unfixed code. "Guard" cases pass before and after and are checked by mutating the fix. Every race case also checks the final channel state and call status.

| # | Case | Kind |
|---|---|---|
| 1 | Ringing runs between the Up state write and the read back | red |
| 2 | Ringing runs during the SIP info update of an outgoing Up | red |
| 3 | Stale `Ringing` channel and `ringing` call rows are put in the cache after the Up writes. Checks channel `bridge_id`, `sip_data`, `sip_call_id` use (peer answer, RTP debug) and the event body `status`, `tm_progressing`, `confbridge_id`, `groupcall_id`, `metadata` | red |
| 4 | The whole Up runs between the call check and the call write of Ringing | red |
| 5 | Ringing changes the call between the check and the write of Up (early execution): one flow start | red |
| 6 | Up runs right after Ringing changed the call: one `call_progressing`, one flow start | guard |
| 7 | A duplicated Up runs between the check and the write of the first: `call_progressing`, groupcall answer, confbridge answer, RTP debug start, flow progress and peer answer each once | red |
| 8 | A confbridge join is written between the read and the transition: confbridge answered | guard |
| 9 | The whole Up runs before the late cache write of Ringing, for the channel and for the call: cache not left `ringing` | red |
| 10 | The same for the last cache write of the early execution flow started by Ringing (the next action request fails, so the action hold write is the last one) | red |
| 11 | Ringing after the answer: no state change, no event, no flow, no ERROR | red |
| 12 | Repeated Ringing, Ringing of a second (failover) channel, Ring of an incoming call created as `ringing`: no change, no event, no flow, no ERROR | red |
| 13 | Redelivered Up with channel `Up` and call `dialing`: the work is finished | guard |
| 14 | Early execution, Up without any Ringing: one flow start | red |
| 15 | Normal order (Ringing, then Up), with and without early execution: events, actions, `tm_ringing` and `tm_progressing` | guard |
| 16 | Join channel Up with a Ringing between write and read: peers answered | red |
| 17 | Recovery channel Up with a Ringing between write and read: the call is switched | red |
| 18 | Post answer confbridge join (early media off): the Up processing ends without `confbridge_id`, then the join arrives: the confbridge is answered | guard |

`pkg/dbhandler`: the conditional writes (changed and refused) and the settle loop. The row counts are also checked once on MariaDB outside the unit tests.

Existing tests keep their behavior assertions. Their mock expectations follow the new calls (`CallGetFromDB`, `ChannelGetFromDB`, the conditional writes). `Test_UpdateStatusRingingFail` expects nil instead of an error (section 2, late Ringing). Fixtures that stand for an early execution call already started by Ringing get `tm_ringing` on the returned row.

`docs/domain.md` gets the transition rules; the public documentation changes are in section 6.
