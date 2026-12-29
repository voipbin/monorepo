# VOIP-1881: keep the other party connected on transfer

## 1. Problem

A = the call of the person who transfers, B = the original other party, C = the call to the transfer target, K = the confbridge.

When A started the conversation (A dialed B from a phone or an app, or a flow connected B to A), bin-flow-manager's connect action creates B with master = A and bin-call-manager chains B to A. When A ends, `callhandler.Hangup` hangs up every chained call. Blind and attended transfer both end A, so B is disconnected and never reaches C. bin-transfer-manager does not handle the chain at all.

Related facts, checked in the code:

- The transfer record exists only in Redis and is written after the groupcall of C is created. bin-call-manager cannot depend on it.
- Every transfer creates its own temporary flow before any leg of C exists, and every leg of C (nested and linear groupcalls, the push group ring call) carries that flow id. Nothing else does.
- `call.Data` is an internal JSON column that is not part of the webhook message.
- A's `confbridge_id` can be cleared before the hangup of A is processed.
- The cached call can be older than the database row.

## 2. Requirements

1. Blind: B stays when A ends and talks to C. When C does not answer, K ends and B leaves.
2. Attended: when A's hangup is processed and C is in K, B stays and its hold and mute are removed. When C is not in K, B ends with A as today. The decision does not depend on the delivery of events.
3. When B hangs up while C rings or consults, C ends. After the transfer, when one of the two hangs up, the other ends.
4. When the ending call is not the transferer of that K, every chained call is hung up as today. Chained calls that are not in K are hung up even when it is.
5. Every answered call in K that is chained to the transferer stays. The master of C is the original other party.
6. When a blind transfer fails halfway, K ends if at most one party is left, and the failed transfer does not affect later hangups.
7. The `chained_call_ids` and `master_call_id` records of A and B are kept, so call histories do not change.
8. B or C can transfer again or add a participant, including a party that is rung by push only.
9. The result of transferring an inbound call does not change.
10. When a lookup needed for the decision fails, calls are hung up as today.

No schema change, no new setting, no public API field.

## 3. Alternatives

| | Remove B from A's chain | Clear B.master_call_id | Mark the transferer and decide at hangup (chosen) |
|---|---|---|---|
| Requirement 2 (no dependency on events) | no: the unchaining needs the answer event, which can come after A ends | no | yes |
| Unanswered or aborted consultation | needs re-chaining; the chain add does not deduplicate | needs a restore | nothing to restore |
| Requirement 7 (histories) | A's record changes | B's record changes | unchanged |

## 4. Chosen design

### 4.1 Transferer mark

Before anything that can end A or ring C, bin-transfer-manager records on A: the transfer type, the confbridge id of K and the flow id of this transfer. It is stored in `call.Data` of A through a new internal RPC of bin-call-manager. A new transfer overwrites the mark, so the latest transfer decides.

The mark is written for a blind transfer before A is asked to hang up, and for an attended transfer before C is created.

### 4.2 Decision when a call ends

In `callhandler.Hangup`, only when the call has chained calls:

1. Read the call from the database. No mark: hang up every chained call.
2. Read the confbridge of the mark from the database. It must be of type `connect`, the only type which ends itself when one channel is left; otherwise hang up every chained call. Read each of its participant calls other than the ending one from the database.
3. Attended: at least one answered (`progressing`) participant has the flow id of the mark (C is in K). Blind: no further condition.
4. Keep the chained calls that are participants and are answered (`progressing`). Hang up all others.

Any failed read: hang up every chained call.

A stale mark is harmless: an attended mark whose C is not in K keeps nothing. A connect confbridge ends by itself when one channel is left, so keeping a chained call never leaves a call alone in K.

### 4.3 Who is the master of C

Only for a confbridge of type `connect`; for a `conference` confbridge the master stays A's master as today. The master is chosen when the transfer starts, before A is asked to hang up.

Among the participants of K other than A that are not ending:

1. A's master, when it is one of them (an inbound call: same as today),
2. else the one with the earliest `tm_create` (the original other party exists before any added participant),
3. else A's master as today.

With the new master C is chained to it, which gives requirement 3.

### 4.4 Ended master after a transfer

B keeps `master_call_id` = A (requirement 7), and A has ended. Two places pass a call's master on to new legs:

- A transfer by B: covered by 4.3 (A is not in K).
- Add participant: when the master of the requesting call has ended, use the other participant of the two-party confbridge instead. Without this, the chaining fails, a push-only participant is refused and a linear dialing stops.

### 4.5 The transfer record is written first

Today the transfer record is written after the groupcall, so two things can happen before it exists:

- The groupcall answers or ends (a groupcall with nothing to dial ends inside the create request). The event is dropped, a blind transfer keeps `no_auto_leave` and B would stay alone in K.
- A's `call_hangup` is handled with the record of an earlier attended transfer of A, which stays for 24 hours. That record has no answer and ends K, which would now take B away.

bin-transfer-manager therefore chooses the groupcall id itself (the create request already accepts one), writes the record, and only then asks to hang up A (blind) and to create the groupcall. From then on every event of this transfer finds its record, and the newest record of A is the current transfer. A record whose groupcall was never created does nothing: the groupcall lookup of `TransfererHangup` fails and it returns.

### 4.6 A blind transfer after an attended one

When the previous record of A is attended, a blind transfer, once the hangup of A is accepted, hangs up its groupcall if that has no answer, and removes hold and mute from the other participants of K whether it answered or not. Before that nothing of the consultation changes, so a transferer who could not be hung up still has it. Nobody else would release them: A, who could, is gone.

### 4.7 Failures in bin-transfer-manager

- The mark request fails (for example an older bin-call-manager replica): log it and go on. The result is today's.
- Blind transfer with no other party in a `connect` confbridge: C would be connected to nobody. The request is refused (409) before anything changes. Today it hangs up A and leaves C alone. An inbound call always has its caller in K.
- A failed transfer restores what the transfer before it had left on A: the newest record of A (written again) and the mark. When there was no earlier record, the failed one stays; it does nothing unless its groupcall exists after all (a create request which timed out), and then its events are handled as for any transfer. A blind transfer whose A was already hung up keeps its own record, so that the hangup of A cannot be handled with an earlier attended record.
- Blind failure after the block (A could not be hung up, record or groupcall creation failed): when A was not hung up, restore the previous mark. Remove `no_auto_leave`, and end K when at most one participant is left (A not counted when its hangup was accepted).
- Attended failure after the mark was written (record or groupcall creation failed): restore the previous mark, then remove hold and mute. An earlier consultation which is still in K keeps its mark this way.
- A groupcall which has nothing to dial is created and ends inside the create request. It is a target which does not answer (requirement 1), not a failed request: its hangup event ends K of a blind transfer, as when nobody answers today. One path both sends that event and returns an error (a push ring which could not start); the event handling and the failure handling then both run, which is safe.
- "C" in requirement 2 is the target of the latest transfer of A: when A consults a second target and hangs up before it is in K, everything ends as today.
- Removing hold and mute when an attended transfer completes uses the confbridge id of the transfer record, not the one in A's hangup event.

`connecthandler.judge.isTransferPending` finds a transfer groupcall by the master of the transferer. It needs no change: the master of C differs from today's only when an answered B is in K, and the judge does not get that far while an answered leg exists.

## 5. Deployment order

The two services deploy separately and replicas mix.

| bin-transfer-manager | bin-call-manager that processes the request or the hangup | Result |
|---|---|---|
| old | old | today |
| old | new | today: there is no mark |
| new | old | the mark request fails and is ignored. B is hung up with A as today. C normally ends with B. A blind transfer asks to hang up A before C is created, so B can already be ending when C's leg is created: a pushed or sequential ring then stops, and a dialed leg stays unchained and rings alone as today |
| new | new | fixed |
| new | mark written by new, A's hangup processed by old | same as "new, old" |

The new data keys are ignored by older replicas. No state is left that needs cleanup.

## 6. Behaviour changes and limits

Changes: B hanging up during a consultation also ends C. In a call of three parties, C is chained to B only, so B leaving also ends C (the same as the chaining of an inbound call today), and the remaining party is then alone and K ends. A failed blind transfer no longer leaves a single party in K. B's `chained_call_ids` gains C, and C's `master_call_id` is B. A blind transfer of a call with no other party is refused with 409. The last two are changes of the public API behaviour and are described in the user documentation.

Limits:

- A blind transfer after an answered consultation, where the request to hang up A reports an error although it was accepted and A's hangup is processed before the previous record is restored: the consultation is not ended, so B can stay on hold until it hangs up.
- A blind transfer's C which answers and fails before it joins K: the flag is already removed and nobody leaves K afterwards, so B stays until it hangs up, as the caller does today.
- B hanging up between the request to hang up A and the creation of a blind transfer's C: C is not chained and can end up alone, as it can today.
- A second consultation which is started while the first still rings, in a call of three parties, and left by A in the instant before the second groupcall exists: K is not ended by bin-transfer-manager, and the original party and the added participant stay in K, on hold and muted, until they hang up.
- A create request for the groupcall which times out although the groupcall was created: the transfer is reported as failed and the mark is restored, so B ends with A even when C answers.

- A transferer that entered a queue directly: the queue deletes K when A leaves it, so B is disconnected. Documented.
- C answered but not yet in K when A ends: everything ends, as for inbound calls today.
- B hanging up in the instant between the creation of C's groupcall and of its leg can leave the leg unchained, as for inbound calls today.
- A push ring session whose master is A and which has no recorded winner can end K when A ends.

## 7. Implementation plan

### 7.1 bin-call-manager

- `models/call`: `TransferType` (`blind`, `attended`), `TransferMark{Type, ConfbridgeID, FlowID}`, the data keys `transfer_type`, `transfer_confbridge_id`, `transfer_flow_id`, and `(*Call).TransferMark()` which returns nil unless the type is known and both ids parse.
- `pkg/listenhandler`: `PUT /v1/calls/{id}/transfer` with `request.V1DataCallsIDTransferPut{type, confbridge_id, flow_id}`. An empty type removes the mark.
- `pkg/callhandler/transfer.go` (new):
  - `TransferMarkSet(ctx, id, mark)`, added to the `CallHandler` interface (mock regenerated): read the call from the database, copy its data into a new map (the source can be nil), set or delete the three keys, write the map.
  - `transferKeepCallIDs(ctx, call)`: the decision of 4.2. Returns the set of chained call ids to keep; nil on any failed read, on no mark, on a confbridge which is not `connect`, and for an attended mark without an answered participant of the mark's flow.
- `pkg/callhandler/hangup.go`: skip the ids of that set in the chained call loop. It is read only when the chain is not empty.
- `pkg/callhandler/participant.go`: when the master of the call has ended (status `terminating`, `canceling` or `hangup`, the states which refuse a chain), take the other participant of the two-party confbridge. The master is read from the database. A failed read keeps the current master.

### 7.2 bin-common-handler

`CallV1CallUpdateTransfer(ctx, callID, transferType, confbridgeID, flowID)` and its mock. A change of the common library is verified by building every service which imports it.

### 7.3 bin-transfer-manager

- `pkg/transferhandler/party.go` (new):
  - the master of C (4.3), from the confbridge and the participant calls;
  - whether a `connect` confbridge holds nobody but A;
  - setting and restoring the mark (failures are logged only).
- `blind.go`: read the confbridge; refuse with `TRANSFER_NO_PARTY` when nobody else is there; choose the master; read the previous record; add the flag; then mark, record with a new groupcall id, hang up A, supersede a previous attended record (4.6), ring, create the groupcall. The failure handling of 4.7.
- `attended.go`: read the previous record; block; choose the master; mark, record with a new groupcall id, create the groupcall. The failure handling of 4.7.
- `attendedUnblock` takes the confbridge id and the transferer call id; `TransfererHangup` and `TransfereeHangup` pass the ids of the record.
- `pkg/listenhandler/v1_transfers.go`: the `TRANSFER_NO_PARTY` error keeps its typed 409; every other error stays 500.
- The previous record is the one returned by `GetByTransfererCallID` before anything changes; a failed read means there is none. It is restored with `db.TransferUpdate`, which keeps its id and creation time. The previous mark is the one on the call read at the start of the request.
- A failed groupcall read or hangup in 4.6 is logged and the hold and mute are still removed. A failed confbridge read while counting the parties left after a failure leaves K as it is.

A failed confbridge read before a blind transfer keeps today's behaviour (no refusal, master of A). A failed read of any participant call gives the master of A: skipping it could chain C to a party added later.

### 7.4 Documents

docsdev `call_transfer.rst`, `call_struct_call.rst`, `call_overview.rst` and the built output; `bin-call-manager/docs/domain.md` and the routing table of `docs/architecture.md`, `bin-transfer-manager/docs/domain.md` (also correct that the record is kept in Redis).

### 7.5 Tests

Existing tests of hangup with a chain, of participant add and of the transfer flows gain the new reads and the new call order in their expectations.

The core cases are written first and fail on the current code: a transferer with a blind mark, and with an attended mark while C is in K, ends and B is not hung up.

- bin-call-manager: no mark (all chained calls hung up, the inbound case); attended with C not in K (unanswered, or C left first); confbridge read, participant read and call read failures; conference confbridge; a chained call outside K is hung up while the ones inside stay (three parties); second transfer in the same K (the transferer is the former B); mark set, removal and the listen route; participant add with an ended master, a live master and a failed read.
- bin-transfer-manager: order mark, record, hangup, create; master choice (inbound, outbound with a participant, push-only original party, after a first transfer, conference, failed read); refusal and its 409; each blind failure step, with one and with two parties left; attended failure restores record and mark; blind after an attended (ringing and answered); unblock uses the record's confbridge id; an old bin-call-manager (mark request fails) does not fail the transfer; the groupcall create request carries the id of the record and the chosen master; a groupcall which ends inside the create request, also when the request returns an error; a blind failure after A was hung up keeps its own record, also with no earlier one; any other error of the service stays 500.
- bin-call-manager also: a chained call which is in K but not answered is hung up; the decision reads the call and the confbridge from the database.
- bin-common-handler: the request of `CallV1CallUpdateTransfer`.
