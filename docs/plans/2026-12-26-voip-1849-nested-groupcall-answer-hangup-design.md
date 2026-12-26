# VOIP-1849: nested groupcall answer and hangup

## 1. Problem

A nested groupcall is a parent groupcall with child groupcalls (created for `agent` and `extension` destinations). Three messages connect them:

| Direction | Request | Meaning |
|---|---|---|
| up | `answer_groupcall_id` | this child was answered |
| down | `hangup_others` | cancel everything that did not answer |
| up | `hangup_groupcall` | this child ended |

At the baseline these do not work:

- A. `hangup_others` is sent but has no listen route.
- B. The answer is sent to `master_call_id` instead of `master_groupcall_id`.
- C. The first child of a linear groupcall gets the grandparent id as master.
- D. A linear groupcall answered through a child dials the next destination when the call ends.
- E. Transfer reads `answer_call_id`, which a parent never gets.
- F. A leg or child that cannot be created leaves the groupcall running forever (failed call legs even decrement the wrong counter).
- G. Ends that happen together can end a parent twice or, through a stale cache read, never.
- Busy: the agent manager sets every agent destination of an answered groupcall to busy.

## 2. Goals and non-goals

Goals: fix the items above; only the answering agent becomes busy; the normal path of a groupcall without children (ring, answer, cancel, end) behaves and publishes as before.

Intended changes that also apply without children, all on failure or duplicate paths: a failed call leg is counted on the call counter, so the groupcall ends; `groupcall_hangup` is published once; a `hangup` status is never overwritten; a linear destination that fails is skipped or ends the groupcall; a groupcall whose destination resolves to nothing ends; groupcall reads come from the database.

Non-goals: the agent `ring_method=linear` being ignored on the first dial; old rows that never ended; any new schema, public API or event type; any change in `bin-common-handler`.

## 3. Design

### 3.1 Answer (up)

When a child is answered it tells its parent. The parent reads the child's row and records in one conditional write `answer_groupcall_id = child` and `answer_call_id = child.answer_call_id`, then publishes `groupcall_progressing`. Every ancestor therefore holds the id of the call that really answered, however deep it is. The top groupcall then cancels the rest.

**First answer wins.** The write succeeds only while the groupcall has no answer from another branch:

| Case | Result |
|---|---|
| no answer yet and the groupcall is `progressing` | recorded |
| the groupcall is `hangingup` or `hangup`, and the answer comes from a child, or the groupcall has a parent | nothing recorded or published; the late branch is hung up |
| the same child reports again | no change, nothing hung up |
| another child or a direct call already answered | the late branch is hung up (a child: hangup of that child; a direct call: hangup of that call) |
| a second direct call of a child groupcall | that call is hung up |
| two direct calls in a groupcall without a parent | unchanged (today's behaviour) |

The late branch is only hung up when `answer_method` is `hangup_others`. The state condition is part of the same conditional write as the answer. A groupcall without a parent records a direct call answer as before, whatever its status.

A child groupcall does not cancel its own legs on an answer; it waits for its master's `hangup_others`. A master whose `answer_method` is not `hangup_others` cancels nothing of its own, but it still sends `hangup_others` to the answered child (also to a late one), so that the child's other legs stop.

If a child cannot notify its parent, it still cancels its own other legs.

### 3.2 Cancel (down)

New listen route `POST /v1/groupcalls/<id>/hangup_others` (the client already exists):

- already `hangup`: nothing.
- no answer (`answer_call_id` and `answer_groupcall_id` empty): the same as a hangup request, so the status becomes `hangingup` and a linear child cannot dial its next destination.
- answered: hang up all other calls, send `hangup_others` only to the child that answered (`answer_groupcall_id`), and send a full hangup to every other child. When a direct call answered, every child gets the full hangup. The winner is known at this level, so a late child cannot keep its own answered leg by believing it won. The top groupcall applies the same rule when it cancels after an answer.

### 3.3 Ending (up)

- A status write never replaces `hangup`.
- The change to `hangup` is a conditional update. Only the writer that changed the row publishes `groupcall_hangup` and notifies the parent.
- A groupcall row is always read from the database. The cache is filled by "read the row, then write the cache", so concurrent writers can leave an old value in it; a decision, an event or a transfer made from an old value would be wrong. The read is by primary key.
- An answered groupcall (`answer_call_id` or `answer_groupcall_id`) ends when its legs are gone. It does not dial again.
- A linear groupcall does not dial its next destination when any ancestor is hanging up, hung up or answered. The record of the next step (ids, counter, `dial_index`) is a conditional write that succeeds only while the groupcall is `progressing` and unanswered, so a hangup that arrives in between stops the dial.
- The first child of a linear groupcall gets the groupcall itself as master.

### 3.4 Failures

| Failure | Result |
|---|---|
| call leg cannot be created | `call_count` is decremented |
| child groupcall cannot be created (local or RPC) | `groupcall_count` is decremented |
| next linear destination cannot be resolved (unregistered extension, unknown agent) | skipped, the one after it is tried |
| next linear destination cannot be recorded (database error), or the master call or an ancestor cannot be read | the groupcall ends |
| the record is refused because the groupcall is hanging up or answered | nothing is dialed; the groupcall ends |
| destination resolves to nothing (agent without address) | the groupcall ends right after it is created |

### 3.5 Busy

The agent manager, on `groupcall_progressing`:

- one destination: that agent (unchanged; covers a child groupcall made for an agent and a direct groupcall to one agent).
- several destinations, `ring_all`: nobody. Each agent has its own child groupcall that publishes its own event.
- several destinations, `linear`: only `destinations[dial_index]`, and only when answered by a child (`answer_groupcall_id`). A later linear step holds raw addresses in the child, so only the parent knows the agent.

### 3.6 Public meaning

`answer_call_id` of a groupcall now means "the call that answered this groupcall, directly or through a nested groupcall". It may not be listed in this groupcall's `call_ids`. `answer_groupcall_id` and the parent's `groupcall_progressing` webhook now appear as documented.

Transfer needs no code change: it reads `answer_call_id`.

## 4. Rollout

call-manager instances of both versions run at the same time for a short while. A request handled by an old instance behaves as today (no `hangup_others` route, answer not propagated, no duplicate guard). A new child with an old parent leaves the parent without `answer_call_id`. While the new call-manager runs with the old agent-manager, a `ring_all` parent answer marks all of its agent destinations busy; the two services are deployed by the same merge, so the window is short. No data migration.

## 5. Known limitations

- A leg or child that is still being created when the cancel arrives rings until its dial timeout, then it is counted down. If it is answered first and it is a child, the parent hangs it up; a late direct call of a groupcall without a parent stays as today.
- An ancestor can change between the check and the dial of a linear step. The new leg then rings until its dial timeout or its answer, which is refused.
- A groupcall that ends at once (no address) can publish `groupcall_hangup` before the transfer manager has stored the transfer. Today it never ends at all.
- A create request that times out but succeeds later is counted down twice. The groupcall can end early, and a linear groupcall can dial the next destination while the late leg rings.
- If two branches answer at almost the same moment, the agent of the late branch was already set busy and is hung up without returning to available.
- If a child cannot notify its parent of an answer (the request fails), the parent stays unanswered. A linear parent can then dial the next destination after that call ends.
- The answer travels up with nested synchronous requests, so each level holds a request worker while it waits for its master. Under load, or with deep nesting, a level can time out and cancel its own other legs although the master records the answer.
- A child of a `ring_all` groupcall, and of a linear step after the first, inherits the parent's `answer_method`; with `none` that child's own legs keep ringing until their dial timeout, as configured.
- The agent `ring_method=linear` is still ignored on the first dial.

## 6. Verification

- A scenario test that keeps parent and child rows in a database and passes every internal request through the real listen router: ring_all cancel at one and two levels of nesting, linear progress and no redial, failed child, concurrent ends, two answers.
- Unit tests per fix, each failing on the baseline.
- Transfer (blind and attended) with a child answer and with no answer.
- Agent busy: answering agent only, none for a `tel` answer, single agent unchanged.

## 7. Implementation

No schema, public API, event type or `bin-common-handler` change.

### 7.1 bin-call-manager/pkg/dbhandler

- `GroupcallGet` reads the database only; the cache read and `groupcallGetFromCache` are removed. Cache writes are unchanged.
- New sentinel `ErrGroupcallNotUpdated` and a helper that runs `UPDATE ... WHERE id = ? AND <condition>`, refreshes the cache and returns the sentinel when no row changed (`tm_update` is always written, so a matched row always counts as changed). "Empty" is `IS NULL OR = 16 zero bytes`.

| Method | Condition |
|---|---|
| `GroupcallSetStatus` | `status != 'hangup'` |
| `GroupcallSetAnswerCallID` | `answer_groupcall_id` empty AND (`master_groupcall_id` empty OR (`status = 'progressing'` AND `answer_call_id` empty)) |
| `GroupcallSetAnswerGroupcallID` (gains the call id, writes both columns) | `status = 'progressing'` AND both answer columns empty |
| `GroupcallSetCallIDsAndCallCountAndDialIndex`, `GroupcallSetGroupcallIDsAndGroupcallCountAndDialIndex` (linear next step only) | `status = 'progressing'` AND both answer columns empty |

### 7.2 bin-call-manager/pkg/groupcallhandler

- `AnswerCall`: on `ErrGroupcallNotUpdated`, re-read; same call id means a redelivery (return); otherwise hang the call up when `answer_method` is `hangup_others`.
- `AnswerGroupcall`: read the child, write child id and the child's `answer_call_id`. On `ErrGroupcallNotUpdated`, re-read; same child id means a repeat (return the row); otherwise request a hangup of that child (in a goroutine, the child is waiting for this reply) when `answer_method` is `hangup_others`.
- `answerCommon`: notify `MasterGroupcallID`; if that fails and the groupcall's own `answer_method` is `hangup_others`, run `HangingupOthers` on itself; return the error.
- `AnswerGroupcall` on a groupcall without a parent whose `answer_method` is not `hangup_others` returns success after recording (nothing to cancel). An error here would make the child treat a delivered notification as lost and cancel its legs.
- `HangingupOthers`: `hangup_others` to `AnswerGroupcallID` only, hangup to every other child.
- New `HangupOthers(ctx, id)` as in 3.2.
- `Hangup`: on `ErrGroupcallNotUpdated`, return the row without publishing or notifying. `Hangingup`: on the sentinel, keep the status and still send the leg hangups.
- `hangupCommon`: `AnswerGroupcallID` counts as answered.
- `hangupRingMethodLinear`: walk the ancestor chain (at most 10 levels); end when an ancestor is hanging up, hung up or answered, or cannot be read, or the master call cannot be read. Dial in a loop: every iteration first ends the groupcall when `dial_index >= len(destinations)-1`; an unresolvable destination (`errDestinationUnresolved`) advances a local `dial_index`; any other dial error ends the groupcall.
- `dialNextDestinationCall`: the call counter is `CallCount+1`.
- `startLinear`: the first child gets `id` as master.
- `startRingall`, `startLinear`: a failed call leg runs `HangupCall`. `startWithDestination`: a failed child request runs `HangupGroupcall`; no leg and no child runs `Hangup` after create.

### 7.3 bin-call-manager/pkg/listenhandler

Route `POST /v1/groupcalls/<id>/hangup_others` to `HangupOthers`, returning the row.

### 7.4 bin-agent-manager/pkg/agenthandler

`EventGroupcallProgressing` picks the destinations as in 3.5: one destination, that one; several with `linear`, `destinations[dial_index]` when `answer_groupcall_id` is set and `dial_index` is inside the list; several with any other or an empty `ring_method`, none.

### 7.5 Tests

- `pkg/listenhandler/groupcall_scenario_test.go`: the real request handler, a socket fake that routes groupcall requests into `processRequest` and keeps calls, agents and contacts in memory, the real database handler on sqlite. It uses only interfaces that exist at the baseline, so it can be run there to show the failures (A, B, C, D, F, G, two answers).
- Unit tests for the conditional writes (sqlite), the new handler method, the route, linear skip and refusal.
- Existing expectations that change:
  - `answer_test.go`: the parent id (B), the new argument of `GroupcallSetAnswerGroupcallID`, the child read.
  - `hangup_test.go`: the child requests of `HangingupOthers` (3.2).
  - `hangup_cov_test.go`: master call, master groupcall and next dial errors now end the groupcall; `Test_HangingupOthers_cov` has no `answer_groupcall_id`, so its children get a full hangup.
  - `db_test.go`, `db_cov_test.go`, `answer_cov2_test.go`: the new argument of `GroupcallSetAnswerGroupcallID`; in `answer_cov2_test.go` also the child read and success for a parent with no `answer_method`.
  - `start_cov_test.go`: a failed call leg decrements the call counter (ring_all and linear).
  - Any further expectation found while running the suite is listed in the pull request with its reason.
  - `dbhandler`: the cache read in the groupcall tests; fixtures of the answer and linear step writes need `status = progressing` (also two tests in `normalization_test.go`).
  - agent-manager `event_error_test.go`: several destinations need `ring_method` and `dial_index` to mark one of them.
- transfer-manager: blind and attended with a parent row answered through a child, and with no answer. agent-manager: the four busy cases.

### 7.6 Documents

`bin-call-manager/docs/{domain,architecture}.md`, `bin-agent-manager/docs/domain.md`, `call_groupcall.rst`, `call_struct_groupcall.rst` and the rebuilt HTML.
