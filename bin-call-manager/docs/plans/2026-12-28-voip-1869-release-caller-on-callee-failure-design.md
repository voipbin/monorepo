# VOIP-1869: release the caller when every callee leg fails

Status: design

## 1. Problem

A `connect` action puts the caller into a confbridge of type `connect` and dials the callee legs. When every leg ends without an answer (busy, declined, no answer, failure, or nothing to ring), nothing tells the caller side. The caller waits until the 60 second dial timeout of its join channel ends.

- `groupcallhandler` ends the groupcall and publishes `groupcall_hangup`, but does not tell the master call or the confbridge.
- A direct `tel`/`sip` leg only ends itself.
- The `connect` flag of the create calls request (`execute_next_master_on_hangup`) is stored and never read, and it is not passed to the legs of an `agent` or `extension` destination at all.

## 2. Required behavior

| # | Behavior |
|---|---|
| B1 | When every leg of a connect ended without an answer, the wait of the caller ends at once. |
| B2 | While any leg can still answer, the caller keeps waiting. |
| B3 | A direct extension or agent call (server made connect flow without early media) ends the caller with one of: busy (486), declined (603), otherwise no answer (480). |
| B4 | An open push ring window keeps its 60 seconds. A window whose pushes all failed does not. |
| B5 | A connect in a customer flow (and the AI `connect_call` tool) continues with its next action, exactly once. The push ring session keeps its own two endings (see 3.7). |
| B6 | Queue, transfer, added participant, chained call, campaign and answered calls do not change. |
| B7 | A lost signal or a failed lookup never ends a call; the 60 second limit stays the fallback. |

The 60 second limit itself does not change. No database schema, shared library or feature flag change.

## 3. Design

### 3.1 Where the decision lives

`bin-call-manager` decides. It owns the legs, the channel hangup causes, the confbridge and the push ring session, and it sees every end of a leg synchronously. A new small package `pkg/connecthandler` holds the whole decision.

`bin-flow-manager` changes in one line: a connect action always sends `connect=true` in the create calls request. That request field already means "the master call waits for these legs". It is the only caller that sends `true`.

### 3.2 The record of a connect

`CreateCallsOutgoing`, after it has created all destinations of a `connect=true` request with a master call, writes one cache record keyed by the flow id (each connect makes its own temporary flow):

- master call id
- confbridge id (read from the `confbridge_join` action of the flow)
- the ids of the direct calls and of the top level groupcalls that were created

The record is written after the creation loop over the destinations is over, with the legs that were created (a destination that could not be created is simply not in it). A leg that fails fast therefore cannot end the wait before the next destination exists. The record also keeps the id of the action the caller is executing at that moment, which is the action before the connect.

### 3.3 When it is judged

The record is judged:

1. right after it is written (a groupcall with nothing to ring has already ended by then),
2. when a direct leg ends,
3. when a groupcall with a master call ends,
4. when every push of a session failed.

Writer and reader order is "write own state, then judge", so whichever of two concurrent ends is judged last sees both. Judging twice is harmless.

### 3.4 The judgement

The wait ends only when all of these are true. Any lookup error means "do nothing".

1. Every recorded groupcall and direct call has ended (database read). A tel leg that is being retried on the next route has not ended.
2. No call of the flow was ever answered and no groupcall of the flow has an answer.
3. The push ring session of this connect, if any, is in `push_failed` and has no winner. A ringing window, a closed window and a won window are left to the push ring logic. This is read after the legs, because the winner and the closing are written before the legs are hung up.
4. The caller is still active and still waiting for this connect: its current action is the `confbridge_join` of this confbridge, or it is still the recorded action (the join has not been reached yet, which is possible because the first judgement can run before `bin-flow-manager` returns the join action). A caller that was moved elsewhere is left alone.
5. The confbridge is a call confbridge that is not ending, does not carry the no auto leave flag (blind transfer) and holds no call other than the caller and the legs of this flow.
6. No groupcall of an attended transfer to this confbridge is still ringing. A groupcall has no confbridge field, so the progressing groupcalls of the customer with the `master_call_id` of the caller (which may be empty) are read, and the flow of each one that is not a leg and dials with the source target of the caller (a transfer dials with the source of the transferer) is checked: a transfer flow that joins this confbridge stops the judgement.

Then:

- Direct extension or agent call: hang up the caller with the cause of the legs, then terminate the confbridge. The order matters: terminating first would move the caller to the end of its flow and end it with a normal clearing.
- Otherwise: terminate the confbridge. The join channel of the caller leaves, `bridgeLeftJoin` runs the next action, which is the existing path and runs once. If the caller has not joined yet, its join finds the confbridge ending, fails, and the failed action moves to the next one.
- A push session in `push_failed` is closed last, after the caller was hung up, because closing it terminates the confbridge.

### 3.5 Which calls get the SIP response

The four places in `callhandler` that build a connect flow without early media for an incoming call (registrar extension, registrar agent, SIP direct extension, SIP direct agent) mark the caller call in its internal `data` map. `data` is not part of any API or webhook message.

The cause is chosen from the channel hangup causes of the legs (`hangup_reason` cannot tell a decline from no answer):

| Legs | Caller channel cause | SIP response |
|---|---|---|
| any busy (17, from 486/600) | 17 | 486 |
| else any rejected (21, from 603, also 401/403/407) | 16 | 603 |
| else, including when nothing rang (an agent with nothing to dial) | 19 | 480 |

Checked against the Asterisk 24.0.0 sources: `ast_sip_hangup_sip2cause` maps 486/600 to 17, 603 to 21, 480 to 19; `hangup_cause2sip` maps 17 to 486, 19 to 480, 21 to 403 and has no entry for 16, and `ast_sip_session_terminate` then sends 603.

The recorded `hangup_reason` of such a caller call does not change: the call is already `terminating` when its channel ends, so it stays `normal`. Only the SIP response differs.

### 3.6 A join that is already on its way

A join channel that reaches the conference side while the confbridge is being destroyed fails to be added to the bridge. The ARI event handler already hangs up a channel whose context handler returns an error, so the join of the caller ends and its flow moves on. Nothing changes here.

### 3.7 What the push ring session still does itself

Two endings of a session hang up the caller today, in every kind of flow, and are not changed: a window that expires without a winner, and pushes that all fail while no SIP contact is registered. Neither waits longer than the window. In the second case no leg exists either (the create request fails with "extension not registered" and `bin-flow-manager` continues with the push only), so no record is written. Only the case that had no ending of its own is added: all pushes failed, SIP contacts exist and every SIP leg ended. There the record is judged and a customer flow runs its next action.

## 4. Alternatives not taken

| Alternative | Why not |
|---|---|
| Restore the old per call "run the next action of the master" on hangup | Never covered groupcall legs, and cannot tell when several destinations are all done. |
| `bin-flow-manager` subscribes to hangup events | It would need the leg causes, push state and confbridge of call-manager over RPC, and event loss and ordering add failure modes. |
| Store the expected legs on the confbridge row | Needs a schema change for data that lives for a minute. |
| Kick the caller from the confbridge instead of terminating it | Does nothing when the caller has not joined yet. |
| Recognize the direct call flows by their temporary flow name | Customer flows can have the same name. |
| Shorter dial timeout | Cuts ringing legs; not a fix. |

## 5. Rollout

Services deploy independently and each has several replicas. A record is written only when a new call-manager handles the create request, and a new flow-manager sends `connect=true` for every connect. Any mix with old versions either keeps the old behavior (wait up to 60 seconds) or releases only the single destination connect without early media. No mix ends a call that should stay.

## 6. Known limits

- Push only app: declining in the app is not reported to the server, so the window runs to its end.
- A window that expires answers 480 as before, even if a SIP leg was busy.
- A client that declines with 480 is seen as no answer.
- A callee that answers 401/403/407 counts as a decline.
- A leg end that is never processed keeps the 60 second limit.
- A direct extension call whose extension has no registered contact and no push session does not reach a connect wait: the connect itself fails, as before, and the response of that case is not changed here.
- A call ended by the channel health check is judged like any other leg end.
- A transfer requested in the instant before its groupcall is stored is not seen.
- When an attended transfer is pending at the time the last leg fails and then fails itself, nothing judges again; the 60 second limit applies.

## 7. Detailed design

### 7.1 Data

- `models/connectwait.Wait`: `CustomerID`, `FlowID`, `MasterCallID`, `MasterActionID`, `ConfbridgeID`, `CallIDs`, `GroupcallIDs`.
- `cachehandler`: `ConnectWaitSet(ctx, *connectwait.Wait)` and `ConnectWaitGet(ctx, flowID)`, key `call:connect:<flow id>`, stored like the other serialized records (24 h TTL). A missing key returns `nil, nil`.
- `models/call`: `DataTypeConnectFailureResponse DataType = "connect_failure_response"`, value `"true"`.

### 7.2 `pkg/connecthandler`

```go
type HangupFunc func(ctx context.Context, id uuid.UUID, cause ari.ChannelCause) error

type ConnectHandler interface {
	SetHangup(f HangupFunc)
	// Start records the wait of a connect and judges it in the background.
	Start(ctx context.Context, masterCallID, flowID uuid.UUID, callIDs, groupcallIDs []uuid.UUID)
	// LegEnded judges the wait of the flow in the background.
	LegEnded(ctx context.Context, flowID uuid.UUID)
	// Judge runs one judgement.
	Judge(ctx context.Context, flowID uuid.UUID) error
}
```

Dependencies: `reqHandler`, `db`, `cache`, `channelHandler`, `confbridgeHandler`, `pushRingHandler`. Background runs use `context.WithoutCancel` and are tracked by a wait group.

`Start` reads the flow (`FlowV1FlowGet`) for the `confbridge_join` action and the caller from the database for `MasterActionID`. Without either, or when the confbridge id is empty, nothing is recorded.

`Judge` reads in this order; every error returns without acting:

1. the record;
2. `db.CallList` and `db.GroupcallList` filtered by the customer of the flow (the groupcall table has no index on `flow_id`), `flow_id` and not deleted (100 rows each). Every recorded id must be present and `hangup`, and no listed call may be `ringing`. No listed call has `TMProgressing`, no listed groupcall has `AnswerCallID` or `AnswerGroupcallID`;
3. the push session: the flow index of `PushRingSessionIDsGet(master, flow)`; when it is set, `PushRingSessionGet` (`ErrSessionNotFound` counts as no session) must show `push_failed` and an empty winner;
4. the caller (`CallGetFromDB`): status `dialing`, `ringing` or `progressing`; current action is a `confbridge_join` of the recorded confbridge or has `MasterActionID`;
5. the confbridge (`ConfbridgeGetFromDB`): reference type `call`, not terminating, terminated or deleted, no `no_auto_leave` flag, every call in `ChannelCallIDs` is the caller or a listed call;
6. progressing groupcalls with the customer and `master_call_id` of the caller. Those of this flow, and those without a source or with another source target than the caller, are skipped before any flow is read. For the rest, a `transfer` flow with a `confbridge_join` of this confbridge stops the judgement;
7. for a marked caller, the cause: `db.ChannelGet` of every listed `hangup` call (`ErrNotFound` is skipped); 17 gives 17, else 21 gives 16, else 19. The hangup function is called; on error the judgement stops;
8. `confbridgeHandler.Terminating`;
9. `pushRingHandler.Close` for the `push_failed` session of step 3.

### 7.3 Hooks

| Place | Call |
|---|---|
| `callhandler.CreateCallsOutgoing`, after the loop, `connect` and master set and at least one leg | `Start` |
| `callhandler.Hangup`, after the hangup was written, outgoing call without a groupcall | `LegEnded` (the record is keyed by the flow, so a leg whose master id could not be stored is still judged) |
| `callhandler.hangupFailedCall`, same condition | `LegEnded` |
| `groupcallhandler.Hangup`, after the publish, master call set | `LegEnded` |
| `pushringhandler.pushFailed`, SIP contacts exist | a function set with `SetPushFailed(f func(ctx, flowID))`, wired to `LegEnded` |

`callHandler.SetConnectHandler` and `groupcallHandler.SetConnectHandler` inject the handler (a nil handler does nothing, as in the existing tests and in `call-control`). `callHandler.SetConnectHandler` also sets the hangup function to a closure over its `hangingUpWithCause`. A push ring handler without a `SetPushFailed` function does nothing. `cmd/call-manager` wires all of them before the listeners start.

### 7.4 Marking the direct calls

`startCallTypeFlowWithOwner` takes the initial `data` map. A helper `startDirectConnectFlow` passes the mark; the four direct paths use it.

### 7.5 `bin-flow-manager`

`actionHandleConnect` drops the `executeNext` computation and sends `true`. Existing tests that expect `false` for early media or several destinations change their expected argument; this is the intended change of the request.

### 7.6 Documents

`bin-call-manager/docs` (architecture: new package; domain: connect wait), `bin-flow-manager/docs` where the connect action is described, the comment of `DataTypeExecuteNextMasterOnHangup`, and `bin-api-manager/docsdev/source/flow_struct_action.rst` with its build output.

### 7.7 Tests

- Scenario tests with a real database (sqlite), a real Redis protocol server (miniredis) and the real call, groupcall, confbridge, channel and connect handlers. The test decides the order of the events; no sleeps.
  - one extension, rejected: response and confbridge; several devices, one rejects while another rings; all reject; busy and rejected mixed; agent with nested groupcall; agent with nothing to dial; a dialing row of a failed channel creation; single `sip` and `tel`; several destinations; a `tel` retry in progress.
  - order: rejection before the caller joined; two legs ending together; rejection while another leg answers; the same end processed twice and by two replicas; the caller hung up with the cause before an activeflow stop.
- `Judge` unit tests for each stop condition (push ringing, won, closed, lookup errors; transfer; blind flag; moved caller; foreign confbridge member).
- Push ring (with the real push ring handler or its cache): all pushes failed before and after the last SIP leg ended; a ringing window waits; in a customer flow the close of the judgement is not followed by a hang up of the caller by a later expiry; in a direct call the caller is hung up with the cause before the session is closed.
- The next action of a customer flow runs exactly once when the legs end before the join of the caller, while it is joining and after it joined: the join fails when the release came first, and a join channel which leaves moves the flow once. `relay_reason` is not read by call-manager.
- The four direct paths mark the caller; the tel and trunk paths do not.
- Existing package tests and new ones for the hooks: queue and other `connect=false` requests record nothing; an answered call, a chained call and an added participant are not affected.
- `bin-flow-manager`: `connect=true` for every connect.
