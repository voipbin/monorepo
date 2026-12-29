# Ring the Talk app by push on group calls

VOIP-1874

## 1. Problem

The Talk app drops its SIP registration in the background and is then reachable only by push. The push ring is
started by one place only: the flow `connect` action with a single extension destination. Queue calls, calls to an
agent, transfers, add-participant and API calls all dial through `bin-call-manager` `groupcallhandler` and never push.

The existing push ring session cannot be reused as is: it hangs up the master call and terminates the confbridge
when the window ends or every push fails, it accepts a ticket only after the caller joined the confbridge, and its
ticket call is a standalone incoming call that does not belong to any groupcall.

## 2. Model: a group ring

A **group ring** is a push ring that belongs to one groupcall with a single `agent` or `extension` destination (the
"ring groupcall"). It lives in Redis only (no schema change, no new setting), under keys separate from the existing
session keys, so an older call-manager never reads one as a session.

The push answered call is a **normal leg of the ring groupcall**: it is added to `call_ids` and `call_count` when the
app is accepted, and from then on it lives exactly like a SIP leg (answer, winner claim, flow, events, hangup).

A ring has three states: **open** (waiting), **claimed** (an app answer is being turned into a leg) and **closed**.
While it is not closed, the ring groupcall does not end and does not advance, even with no leg left. The ring is not
counted in `call_count`, so nothing can be decremented twice. Both sides re-read after writing: a leg hangup
decrements first and then reads the ring; a ring end closes first and then reads the groupcall. At least one of them
sees both, and the groupcall status update is conditional, so it ends once.

Invariants:

* at most one open group ring per agent (same rule as a busy phone);
* at most one ticket of a ring is accepted (atomic open -> claimed);
* a group ring never hangs up a master call or a confbridge. Ending a ring only re-evaluates its own groupcall with
  the same code a leg hangup uses.

### 2.1 Where a ring starts

`groupcallhandler.startWithDestination`, for an `agent` or `extension` destination. No ring is started when:

* the flow already has a `connect` push session (single extension connect keeps its current behaviour, one push);
* a master groupcall in the chain already owns a ring (the group call is a leg of that ring);
* the agent of the destination has no device, or already has an open group ring;
* any lookup fails or the lookups take longer than 1 s.

The lookups run concurrently with the lookups the dial already does, so a healthy system adds little latency to the
group call creation (its RPC callers wait 3 s); the worst case is 1 s more per agent or extension destination.

For a linear groupcall, the second and later destinations are dialled by address, not through
`startWithDestination`. When such a destination can be pushed, the master creates one intermediate groupcall with
that destination (owner: the agent) which owns the ring, and dials today's addresses as its child (same ring method
and addresses as today; no child when nothing resolves, for example an unregistered extension). Without a push the
linear step is unchanged. This keeps the invariant "a ring groupcall has one agent/extension destination", so agent
status and ownership work the same as on the first step.

An extension destination with no registered contact fails today with `EXTENSION_NOT_REGISTERED`. When the agent can
be pushed, it starts instead with no SIP leg. When the agent has no device, the error is unchanged.

The same point covers the flow `call` action, the AI `create_call` tool and `connect` with several destinations.

### 2.2 The push

The data keeps the current contract (the released app needs no change): `call_id` and `cancel_key` are the ring id
(unique per ring, so a second ring of the same master is not dropped as a duplicate), `join_address` holds a one time
ticket per device, `expires_at`, `caller_display` (the groupcall source, `Anonymous` for an anonymous call).

The window is `min(dial_timeout, 60 s)` (60 s when `dial_timeout` is 0): the app notification disappears after 60 s.
Short timeouts still push.

### 2.3 Answering

The app calls `sip:direct.<ticket>`. After the existing session lookup misses, the group ticket is claimed atomically
(ring open and before the window end; the ring becomes claimed). While a ring is claimed, window end, push failure and
contact refusal do nothing; an explicit stop of the groupcall is seen by step 2 and a master hangup by step 3. Then:

1. the same checks a SIP leg passes before it is dialled (customer status and balance); failure rejects the app and
   ends the ring;
2. the leg is added to the ring groupcall with one conditional update (groupcall progressing and, for
   `hangup_others`, unanswered) that increments `call_count` in the database (`call_count + 1`, never a value read
   before), so a concurrent leg hangup is not lost. `call_ids` has no other writer while a ring exists (a ring
   groupcall never advances a linear step). Refusal rejects the app. Any later failure hangs up this leg of the
   groupcall exactly once: before the call row exists the accept closes the ring and then decrements the count (the
   id stays listed, as for a SIP leg whose creation failed); after it
   exists it only hangs the call up, and the normal call hangup decrements. After the row is created the groupcall is
   read again: if it is hanging up or hung up (an explicit stop that found no row), the call is hung up. **Every
   failure after the claim closes the ring and re-evaluates the groupcall**;
3. the call is created like a SIP leg: direction `outgoing`, source = groupcall source, destination = ring
   destination, owner = the agent, `groupcall_id`, flow = the groupcall flow with the API variables, metadata
   `push_ring_session_id` = ring id; it is chained to the groupcall master call, and hung up if the master is
   already ending. The API variables are kept in the ring state (a groupcall does not store them);
4. the winner is claimed with the normal `AnswerCall` (hang up the others, report to the master groupcall); a
   refused claim hangs the call up. `AnswerCall` returns nil for a refused claim and an error for some accepted
   ones (no master, answer method other than `hangup_others`), so the result is decided by reading the groupcall
   again, never by the return value;
5. the ring is closed and the other devices are told to stop;
6. the channel is answered. The normal "channel up" path then publishes `call_progressing` and runs the flow.

`outgoing` is what a SIP leg records, and clients already show it to the agent as a received call.

### 2.4 Ending

A ring ends once (atomic close) by: window end (delayed request, sent twice), every push failed (at once), the ring
groupcall being hung up or cancelled, another leg or branch winning, the master call hanging up, or the only ringing
SIP contact refusing. A master may have several rings, so it has a set of them; after a ring is registered the master
status is read again, so a master that hung up in between ends it. Each end deletes the tickets, sends `call_cancelled` and re-evaluates the ring groupcall
(no leg left: hang up, or advance the linear master through its normal chain). "Winning" covers a SIP leg answering
under any answer method. The ring is registered before any child is created or push sent. A push-only start skips
the "nothing to dial" hangup of `startWithDestination`, which does not pass the common hangup path. If the ring state
cannot be read during a leg hangup, the groupcall is treated as having no ring (today's behaviour; a ring-less
groupcall must never be held open). If the cancel may have overtaken the
incoming push, the cancel is sent again after the sends finish.

## 3. Decisions (analysis items 1 to 15)

1. **Single winner.** A top level groupcall with `hangup_others` now accepts only the first answer
   (`GroupcallSetAnswerCallID` requires an unanswered, progressing groupcall); the late leg is hung up by the existing
   refused-answer path. Nested groupcalls are already first-wins at the master. Other answer methods keep today's
   behaviour (the app leg is added while the groupcall is progressing).
2. **Order.** Winner first, then answer, then the flow (2.3).
3. **Records.** Master call, chained calls, source, destination, owner and variables as for a SIP leg. Direction
   `outgoing`: billing uses the call extension reference and cost type as for a SIP leg; the confbridge join sees a
   progressing call, so it answers; call recovery skips groupcall legs; the interpretation permission follows the
   groupcall ownership rule that already applies to SIP legs (no change in api-manager).
4. **Ending.** Exactly once by the atomic close; see 2.4. All pushes failing ends at once. The master-hangup trigger
   is needed because without a leg there is nothing chained to hang up (queue caller).
5. **603 / 486.** By channel cause (17, 21) of a remotely refused SIP contact leg (dialing or ringing, not hung up
   by the server). The ring ends only when no other SIP contact leg of the ring is still dialing or ringing (the
   groupcall counts are zero; legs being created are counted). Cause 21
   also covers 401/403/407; those are final refusals of that contact too. Unreachable and timeouts do not end the
   ring. The single extension `connect` session is unchanged.
6. **One push per device.** One open ring per agent, so a destination listed twice, or two calls at once, push once;
   the second behaves as with a busy phone (SIP legs only, or the current error). A later linear step is a new ring.
7. **Linear agent ring method** is not changed.
8. **Ticket acceptance** only while the ring is open and the groupcall is still waiting; no master needed.
9. **Add participant claim** is not released when all pushes fail; a retry is possible after the claim ttl (90 s),
   documented (this is already the behaviour for an unanswered SIP leg).
10. **No call id while only ringing.** `call_ids` gets the app leg only when it is accepted, listed just before its
    row is created as SIP leg ids are.
11. **Billing and customer checks** as for a SIP leg (2.3 step 1; direction outgoing).
12. **Restart and rollback.** State in Redis (ttl window + 90 s), end scheduled with delayed requests on the existing push ring
    expire route. The first request (window end) leaves a claimed ring alone. The second one (30 s later) closes a
    ring still claimed by an interrupted accept: if the leg was added but its call does not exist, that leg is hung up
    in the groupcall; then the groupcall is re-evaluated. A rollback to an older image during an open
    push-only ring loses it: the old image acknowledges the expire requests without acting, so that groupcall stays
    progressing until it is stopped or (connect) the caller hangs up. Only rings open at that moment are affected.
13. **Short dial timeout**: push anyway; a ticket after the window is refused.
14. **Transfer, add participant, recording** on a push answered call: it is a normal call with owner, confbridge and
    master, so nothing differs.
15. **Connect pushes once** (flow session check). Mixed versions during a rollout: an old replica does not know group
    ring keys or tickets (the app answer fails on it, SIP keeps ringing), an expire request it consumes is covered by
    the second one if a new replica takes that one (if old replicas take both, the groupcall stays as in 12), and a
    leg hangup it processes ends or advances the groupcall without looking at the ring (the app
    answer is then refused).

## 4. Early media exception in flow-manager

Group call legs are always created with early execution false, so an early media connect with a single extension
cannot join the confbridge before the answer. The `opt.EarlyMedia` exception in `connectPushRingStart` is removed,
with a test that fixes the leg creation arguments.

## 5. Behaviour changes

* A registered-less extension whose agent has a push device starts the call instead of `409`.
* A push-only ring that nobody answers, or that is declined in the app, ends after up to 60 s.
* Flow `call`, AI `create_call` and multi-destination `connect` can push.
* A top level `hangup_others` groupcall no longer lets a second answer overwrite the first.

## 6. Known limits

* The app does not report a declined or ignored push.
* MCP phone calls (`bin-openapi` `POST /calls` client) treat "every listed leg ended" as failure. When a stale SIP
  contact fails while only the push is ringing, that client cancels the groupcall. The server cannot report an ended
  leg as not ended; a client change would be needed. Frequency unknown.
* Queue: an unanswered agent ring does not requeue the caller (unchanged).
* A busy (486) answer of the only SIP contact ends the ring for the agent's push devices too, as analysis item 5
  asks: a busy agent is not rung elsewhere.
* The one-open-ring rule covers group rings. A `connect` push session and a group ring for the same agent can
  overlap; the app then handles the two pushes as it does two connect pushes today.
* A push-only ring whose pushes all fail ends asynchronously, shortly after creation, where an unregistered
  extension used to fail synchronously. A caller that stores its record after creating the groupcall sees the same
  ordering as with a SIP leg that fails at once.
* An app which hangs up within milliseconds of its accept can be handled twice (its destroy event and the accept
  both end the ringing call), which counts its leg down twice; the hangup write of a call which is not answered yet
  is not conditional. A database which fails both the call creation and the read after it leaves the leg in the count.
* A restart between closing a ring and removing a failed leg leaves that leg in the count.
* An app which hangs up between the liveness check and the answer of the groupcall still wins it.
* Losing the Redis data of an open push only ring leaves the groupcall progressing (same store dependency as the
  existing push session).

## 7. Documents in the same change

`bin-api-manager/docsdev/source` (call, groupcall, agent, extension, queue, transfer, push notification pages),
`bin-openapi-manager` descriptions (`POST /calls`, `POST /groupcalls`, `POST /calls/{id}/participants`) and the
`bin-call-manager/docs` pages. They state that a push ring declined in the app ends after up to 60 seconds.

## 8. Implementation design

### 8.1 Cache (`models/pushring`, `cachehandler/groupring.go`)

`GroupRing{ID, CustomerID, GroupcallID, AgentID, FlowID, MasterCallID, Source, Destination, Anonymous, Variables,
ExpiresAt, State(open|claimed|closed), Refused, ClaimDeviceID, ClaimCallID, Tickets map[hash]deviceID}`.

Keys (ttl = `KeyTTL`): `call:groupring:<id>` (hash: data json, state, claim fields), `:gc:<groupcall id>`,
`:agent:<agent id>` (SET NX), `:master:<call id>` (set), `:ticket:<hash>` (ring id, device id).

Lua: create (fails when the agent key exists), claim (open and before expiry -> claimed + device + call id),
close (from open; from claimed only with `force`; returns the ring once; releases the agent key).

### 8.2 `pushringhandler/groupring.go`

* `GroupPrepare(ctx, customerID, destination)` -> agent and devices, or nothing (1 s budget, agent/extension only,
  agent free). Read only.
* `GroupStart(ctx, ring, devices)` -> creates the ring (closed again when no expire request can be scheduled), tickets, two expire requests (window, window + 30 s, through
  the existing expire route), sends the pushes asynchronously. All failed -> `GroupEnd`. After the sends a ring that
  is closed gets the cancel again.
* `GroupGet(ctx, groupcallID)`, `GroupEnd(ctx, groupcallID) bool` (close open), `GroupClaim(ctx, ticket)`,
  `GroupFinish(ctx, ringID)` (close claimed or open, cancel the other devices), `GroupExpire(ctx, ringID)` (force when
  `now >= expires_at + 20 s`), `GroupMasterRings(ctx, masterCallID)`.
* The re-evaluation is a function injected from `main` (`SetGroupRingEnded(func(ctx, ring, forced))`), implemented by
  groupcallhandler.

### 8.3 `groupcallhandler/pushring.go`

`SetPushRingHandler` injects the handler (nil: no push, existing tests unchanged).

* start: in `startWithDestination`, `GroupPrepare` runs concurrently with the dial address lookup. Skipped when the
  flow has a connect session, or a master groupcall in the chain has a ring. With a candidate,
  `EXTENSION_NOT_REGISTERED` is tolerated (no dial addresses). After `Create` and before any child,
  `GroupStart`. When it fails and there is nothing to dial, the groupcall is hung up; a top level one returns the
  original error, a chained one returns success so that its master is told once (by `Hangup`), not twice.
* after registration the master call, the groupcall itself and its master chain are read again; if any is ending, ended
  or (masters) answered, the ring is closed.
* hold: `ringHolds(gc)` = single agent/extension destination and the ring is not closed (an open ring marked
  `refused` is closed instead). Checked in `hangupCommon` after the answered and hanging-up cases, before the ring
  method switch. A ring groupcall has one destination, so a linear one never has a further step to dial.
* `Hangup` and a successful `AnswerCall` / `AnswerGroupcall` close an open ring (`GroupEnd`). `Hangingup` closes it
  and, when a ring existed and no leg is left, hangs the groupcall up.
* `PushRingEnded(ctx, ring)`: read the groupcall, `hangupCommon` (for a forced close of a claim whose call row does not
  exist and whose call id was added to `call_ids`, `HangupCall` first). The accept path decrements only when its own
  close succeeded.
* `PushRingMasterHangup(ctx, callID)`: close each open ring of the master and re-evaluate.
* contact refusal: `pushringhandler.ContactRefused(ctx, groupcallID)` walks up the masters to the ring groupcall and
  only marks the ring `refused`. Only a refused SIP contact counts. It is called before the groupcall count is
  decreased. At the hold point (the counts are
  zero there, so no SIP contact is dialing or ringing; counts include legs still being created and exclude failed
  ones) a ring that is open and `refused` is closed and the groupcall ends or advances.
* linear 2nd+ destination: when `GroupPrepare` finds a candidate, `dialNextDestinationGroupcall` itself creates the
  intermediate groupcall (destination = the agent/extension, owner the agent, `hangup_others`, master = the linear
  groupcall), registers its ring, and only then creates below it the child with today's addresses and ring method
  (skipped when nothing resolves). If `GroupStart` fails and nothing resolves, the intermediate groupcall is hung up so
  that the linear master goes to its next step.
* `PushRingAccept(ctx, ring, callID)`: conditional add of the call id (`GroupcallAddCallID`, retried once after a
  re-read).

### 8.4 `dbhandler`

* `GroupcallAddCallID(id, callIDs, dialIndex, requireUnanswered)`: sets `call_ids`, `call_count = call_count + 1`,
  where progressing, `dial_index` unchanged and (when required) unanswered.
* `GroupcallSetAnswerCallID`: a top level `hangup_others` groupcall needs unanswered and progressing; any other top
  level one refuses the same call reporting its answer again.

### 8.5 `callhandler`

* `startIncomingDomainTypeSIPDirect`: after the session claim returns nil, `GroupClaim`; refused -> 404 cause.
* `startIncomingGroupRing(ctx, cn, ring)`: the steps of 2.3 (balance as outgoing, add leg, bridge, activeflow of
  `ring.FlowID` with the variables, `Create` with direction outgoing, status ringing, metadata, chain to the master,
  re-read groupcall, `AnswerCall`, re-read, `GroupFinish`, channel answer). The "up" state change then runs the flow.
* `Hangup`: the existing `CallHangup` hook of the push ring handler also ends the rings of a master call; for a
  groupcall leg that was dialing or ringing with cause 17 or 21, `ContactRefused` follows, before the groupcall learns
  of the hangup.

### 8.6 Others

The expire route calls `Expire`, which also handles group ring ids. `cmd/call-manager/main.go` wires the two injections.
`bin-flow-manager` drops the `EarlyMedia` condition. No RPC, model or schema change outside call-manager.

### 8.7 Tests (fail before the change)

Handler tests in groupcallhandler and callhandler for the five entry shapes (single agent destination = queue,
agent transfer, API; extension = add participant and API; linear later step), each: rings with no contact, accept,
window end, every push failed; races: SIP first / app first, double accept, hangup during claim, master hangup,
486 / 603 (including a second address that failed to be created); two destinations of the same agent at once; a
linear later step of an agent with the linear ring method; dbhandler sqlite tests for the three conditional writes; cache tests with miniredis for the Lua scripts if
the package already uses it, otherwise against the mock.
