# Ring the addresses of a linear agent in order (implementation plan)

Follows [the design](2026-12-30-voip-1886-ring-linear-agent-addresses-design.md). Tests are written first where the
change is a behaviour fix, and the order, owner and wait tests must fail before the code.

## bin-call-manager

1. `models/groupcall`: add `MaxLinearAddresses = 10`.
2. `pkg/groupcallhandler/dial.go`
   - `getDialDestinationsAddressAndRingMethodTypeAgent`: for a linear agent return at most `MaxLinearAddresses`
     addresses.
   - `dialNextDestinationGroupcall`, extension: keep resolving the contacts (skip rule), then pass
     `[]Address{*destination}` to the child.
3. `pkg/groupcallhandler/pushring.go` `dialNextDestinationPush`: for an extension with contacts pass the extension
   destination to the child.
4. `pkg/groupcallhandler/start.go`
   - `startWithDestination`: agent + linear + 2 or more addresses: one child ID in the groupcall ids, created with all
     the addresses and ring method linear (same RPC as today's chained groupcalls).
   - `startLinear`: owner of the new groupcall is the owner of the master groupcall when the master has exactly one
     destination of type `agent` and owner type agent; else none (today). A failed read of the master gives none.
5. `pkg/groupcallhandler/hangup.go` `hangupRingMethodLinear`: when the groupcall has a master call and a connect
   handler, and `connectHandler.Answered(flowID)` is true, hang up the groupcall instead of dialing. Checked only when
   a next destination exists.
6. `pkg/cachehandler/connectwait.go`: `ConnectJoinTimeoutSet(ctx, confbridgeID, callID, seconds)` and
   `ConnectJoinTimeoutGet(ctx, confbridgeID, callID) (int, error)` (0 without error when absent), key
   `call:connect:join:<confbridge>:<call>`, default cache TTL.
7. `pkg/connecthandler`
   - `Start(ctx, masterCallID, flowID, callIDs, groupcallIDs, joinTimeout int)`: after the wait record was stored, and
     when `joinTimeout > 0`, store it under the confbridge of the flow and the master call.
   - `JoinTimeout(ctx, confbridgeID, callID) int`: the stored value, 0 on absence or error.
   - `Answered(ctx, flowID) bool`: false without a record or on a failed lookup; true when a call of the flow has
     `TMProgressing`, or a groupcall of the flow has an answer call or answer groupcall.
8. `pkg/callhandler`
   - `connect.go` `startConnectWait(..., dialTimeout)`: compute the join timeout from the created groupcalls whose
     first destination is an agent (`AgentV1AgentGet`; linear and 2 or more addresses):
     `min(n, MaxLinearAddresses) * DialTimeoutSeconds(dialTimeout, 60) + 30`, the largest; 0 when not above 60 or the
     lookup fails.
   - `start.go` `startContextJoinCall`: dial with `max(defaultDialTimeout, JoinTimeout(confbridge, call))`; without a
     connect handler (nil) dial with `defaultDialTimeout`.

## bin-api-manager
`pkg/servicehandler/serviceagent_interpret.go`: keep the current checks for a groupcall whose destinations are all
agents and extensions. When the groupcall is owned by the agent, linear, has a master groupcall, and has another kind of
destination, read the master and require: not deleted, same customer, owned by the agent, destinations exactly
`agent:<agent id>`, and its chained groupcall ids contain this groupcall.

## bin-agent-manager
`pkg/agenthandler/db.go` `dbCreate`: use the same ring method check as the update (`ringall` or `linear`).

## bin-queue-manager
`pkg/queuecallhandler/db.go` `UpdateStatusDone`: after the winner of the status change read the queuecall (`res`) and
published the event, and before `RemoveQueuecallID`, call `CallV1GroupcallHangupOthers(res.GroupcallID)` when the id is
not empty. Log a failure and go on. No other production code of the service changes.

Changed assertions of existing tests (`pkg/queuecallhandler/db_errors_test.go`, the two `done` cases of
`Test_UpdateStatusAbandonedDone_removeFailure_errors` and `..._cleanup_errors`, whose queuecall has a groupcall id):
expect the `hangup_others` request.

New test `pkg/queuecallhandler/db_done_hangup_test.go`, written first:
- winner with a groupcall id: `hangup_others` is sent once with that id (fails on the code before).
- the request fails: the confbridge and the variables are still deleted and the queuecall is returned.
- the removal from the queue fails: the request was sent already.
- empty id, and loser of the status change: no request (strict mocks).
The call-manager side (an unanswered groupcall ends as a whole, push ring included; an answered call is kept) is the
behaviour of `HangupOthers`, which has its own tests; add none unless one of those cases is uncovered.

## Tests
- groupcallhandler: first dial of a linear agent creates one child with all addresses in order (fails before);
  ringall and one-address linear agents unchanged; unregistered first extension moves to the next; address cap; owner
  inheritance in `startLinear` (agent master, other master, read failure); extension passed to the child on both later
  paths (fails before); no next dial after an answer in the connect, dial when not answered or without a handler.
- connecthandler: join timeout stored and read; `Answered` for no record, ringing, answered call, answered groupcall,
  lookup errors. cachehandler: set and get with miniredis.
- callhandler: computed timeout for one and several linear agents, ringall, one address, lookup error, custom dial
  timeout, mixed with tel; join dial uses 60 or the stored value.
- api-manager: the master rule accepted and each condition refused.
- agent-manager: create with linear succeeds, unknown value refused.
- Changed assertions of existing tests: extension child destinations (contacts to extension); `Test_Start_linear` cases
  with a master groupcall expect the extra master read; `agenthandler/db_error_test.go` and
  `agent_error_wrap_test.go` no longer expect a linear create to fail; callers of `ConnectHandler.Start` pass the new
  argument; linear hangup tests with a connect handler mock expect `Answered`. Stated in the PR.

## Documents
`flow_struct_action.rst` (connect: the longer wait for a linear agent), `interpret_overview.rst` and
`service_agent_overview.rst` (interpretation condition of outgoing calls, if it no longer holds as written),
`bin-call-manager/docs/domain.md` (also the sentence saying join dials are not affected), `agent_struct_agent.rst` (order, per phone time and total, at most 10 phones, app rings with the first phone, variables
only to the first phone, later flow actions start later; in the Ring method section, for both methods: the phones
normally stop when a queue caller leaves before an answer) and the same sentence in `queue_overview.rst`, rebuilt HTML; `bin-call-manager/docs/domain.md` (connect wait,
group ring), `bin-agent-manager/docs/domain.md` and `CLAUDE.md`. Each file of the card's list is judged in the PR.

## Verification
Per service: `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run`, then
`scripts/check-*.sh` and `python3 scripts/go-coverage.py`.
