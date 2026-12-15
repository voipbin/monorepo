# VOIP-1786: fail-safe hangup for channels whose StasisStart handling fails in call-manager

Branch: `VOIP-1786-Add-call-manager-fail-safe-hangup-for-orphan-channels`
Scope: `bin-call-manager` only (`pkg/arieventhandler`). No change to `bin-common-handler`.

## 1. Problem

When `bin-call-manager` fails to process a `StasisStart` event for a new channel, the Asterisk channel can stay in the `Ring` state without ever being attached to a call or a bridge. Nothing in the service ends such a channel:

- The channel watcher (`channelhandler/health.go`) asks Asterisk whether the channel exists. A live `Ring` channel is reported as alive, so the watcher keeps it forever (this channel watcher also stops by itself if its database read fails).
- The call-duration hangup timer is armed inside the context handlers (`callhandler/start.go`, `startContextIncomingCall` and `startContextOutgoingCall`), which the failed event never reaches.

## 2. Findings that shape the design

1. **There is no retry for ARI events in call-manager.** `subscribehandler.processEventRun` and `processEventAsteriskProxy` log a handler error and return `nil`, so the shared consumer (`rabbitmqhandler.ackOrRetry`) acknowledges the message. The first failure is the final failure. The retry-then-drop behavior of the shared consumer never applies to this queue, so no retry count is available or needed, and the shared library does not have to change.
2. `EventHandlerStasisStart` has three failure exits (see the table). Only some of them end the channel.

| Exit | Location | Hangup today | Verdict |
|---|---|---|---|
| E1. channel row not found | `ari_stasis.go` first `Get` | Asterisk hangup by asterisk id and channel id, no database needed | covered, unchanged |
| E2. `channelHandler.ARIStasisStart` fails (stasis and SIP info writes, database) | `ari_stasis.go` | **none** | orphan, fix |
| E3. context handler fails | `ari_stasis.go` | `channelHandler.HangingUp`, which reads the channel first (cache first, database on a miss) and then sends the request | orphan only when that read fails (a cache miss while the database is failing) or the request itself fails; fix with a fallback request |

## 3. Options

| Option | Description | Verdict |
|---|---|---|
| A | Hang up on the last retry (use the retry count of the shared consumer). | Not applicable: call-manager has no retry (finding 1). Would also need a shared-library change. |
| B | Hang up on errors classified as permanent. | Rejected. Error classification does not exist; a wrong class hangs up healthy calls; the first failure is already final, so there is nothing to wait for. |
| C | Hang up at the point where `EventHandlerStasisStart` gives up (E2, E3), using only the asterisk id and channel id of the event. | **Chosen.** |
| D | Retry the failed step inside the handler, then hang up. | Rejected. No measured signal shows that a retry recovers, it holds a subscribe worker longer under load (the worker count is a separate concern), and the context handlers behind E2 use the same database (section 4). |
| E | Change the channel watcher policy (end a `Ring` channel that has no stasis information after some time). | Rejected. A reliable "never handed over" criterion does not exist outside the event handler, a wrong threshold ends healthy channels, and it acts later and farther from the failure than option C. |

## 4. Decision

Option C, in `EventHandlerStasisStart` only:

- E2: when `ARIStasisStart` returns an error, send the Asterisk hangup request with `HangingUpWithAsteriskID` (database independent) and return the original error.
- E3: keep `HangingUp`; when it returns an error, send the same database independent request.
- E1 and the normal path are unchanged.

### Why this is safe for healthy calls

- The hangup is sent only after the handler has decided to return an error. After E2 nothing continues the setup: the context handler is never run for the channel, and no code retries the event, so the channel can never become a working call leg. Hanging it up removes a channel that has no future, it does not interrupt a working call.
- At E2 the channel is not in any bridge: channel creation for outbound calls, external media, snoop, recording and join channels does not put the channel in a bridge; the join happens in the context handler (`bridgeHandler.ChannelJoin` in `callhandler/start.go`) on this same StasisStart. The first `Get` of the handler has already succeeded, so the ChannelCreated and StasisStart ordering (absorbed by `getWithTimeout`, exit E1) does not apply to E2.
- An outbound channel at E2 is already bound to a call row (`createChannelOutgoing` stores the channel id first); an incoming channel has no call row yet. Ending the outbound channel lets the existing paths finish the call: the ChannelDestroyed handler ends the channel row, and the call health check (`callhandler/health.go`) then sees an ended channel and finishes the call, whereas a live channel keeps the call "healthy" and the call stays dialing. If the stasis write failed, the channel type is still `none` and the ChannelDestroyed handler skips the call step (default branch of `EventHandlerChannelDestroyed`), so the health check is what finishes the call; if the write succeeded and a later step of `ARIStasisStart` failed, the type is `call` and the ChannelDestroyed handler finishes the call itself. These follow-ups need the database: while the failure lasts, ChannelDestroyed processing can fail too (it is not redelivered) and the call health chain can stop (its read fails and it does not reschedule), so an outbound call can still remain until the database recovers. That residual is unchanged by this change and is out of scope; the change does not make it worse.
- A recovery channel (`ContextCallRecovery`) is a replacement leg that takes over a call only after it answers; the call row still points at the old channel. Ending it at E2 does not affect the running call.
- Trade-off, stated explicitly: a transient database error at E2 now ends the channel at once instead of leaving it half set up. Because the event is never redelivered and the context handler is skipped, the half set up channel would not have become a call either; the caller gets a failure answer (cause "interworking", SIP 500) instead of silence.
- At E3 behavior changes only after the existing `HangingUp` has already returned an error; a duplicate request is harmless (see below).
- A hangup request for a channel Asterisk no longer has returns "not found", which `HangingUpWithAsteriskID` treats as success.
- No new flag, configuration key, worker, or retry is added.

### Error handling of the new request

The new request is best effort. Its error is logged and the original handler error is returned (E2) or the existing error is returned (E3), the same as the first exit E1 and the existing E3 call do today. Nothing waits for the result.

### Acceptance criteria mapping

1. The failure paths are listed in section 2.
2. Failure-injection tests send the Asterisk hangup request while the database is failing.
3. Normal path: tests assert zero hangup calls.
4. "Recovered by retry" cannot happen in call-manager (finding 1), so the criterion is read as "hang up only where the failure is final". This reading differs from the original wording of the criterion because call-manager has no retry. The negative tests assert that an E3 whose `HangingUp` succeeds sends exactly one request (no fallback), and a subscribe handler test pins that a handler error is final (acknowledged, not redelivered).
5. RED on the base commit, GREEN after the change.

## 5. Out of scope (suggestions only)

- Hangup sites inside `callhandler/start*.go` that discard errors and return `nil` (they use the channel hangup with the same cache-then-database read).
- Stale "redelivery" comments in `callhandler/start.go`.
- The hangup error of E1 is discarded.
- Cleanup of resources related to a channel that ended after E2 (for example an external media row, or an outbound call whose ChannelDestroyed processing or health chain failed because the database was still failing) follows the existing paths and is not changed or re-verified here.

# Detailed design

## 6. Change

Only `bin-call-manager/pkg/arieventhandler/ari_stasis.go`, in `EventHandlerStasisStart`. The channel handler interface already has `HangingUpWithAsteriskID(ctx, asteriskID, id, cause) error`; no interface, mock, or model change.

```go
cn, err := h.channelHandler.ARIStasisStart(ctx, e)
if err != nil {
	log.Errorf("The channel handler could not handle the event. err: %v", err)
	// nothing continues this channel after this point, and the database may be the reason of the failure,
	// so the request goes to the asterisk without reading the channel.
	h.hangupFailSafe(ctx, e, ari.ChannelCauseInterworking)
	return errors.Wrap(err, "the channel handler could not handle the event")
}
...
if err != nil {
	log.Errorf("Could not handle the event correctly. err: %v", err)
	if _, errHangup := h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNoRouteDestination); errHangup != nil {
		log.Errorf("Could not hang up the channel. Sending the request without the channel info. err: %v", errHangup)
		h.hangupFailSafe(ctx, e, ari.ChannelCauseNoRouteDestination)
	}
	return err
}

// hangupFailSafe asks the asterisk to hang up the channel of the event, without the database.
func (h *eventHandler) hangupFailSafe(ctx context.Context, e *ari.StasisStart, cause ari.ChannelCause) {
	if errHangup := h.channelHandler.HangingUpWithAsteriskID(ctx, e.AsteriskID, e.Channel.ID, cause); errHangup != nil {
		logrus.WithFields(logrus.Fields{"func": "hangupFailSafe", "channel_id": e.Channel.ID}).Errorf("Could not send the fail-safe hangup request. err: %v", errHangup)
	}
}
```

- Causes: E2 uses `ChannelCauseInterworking` like E1 (a failure of our side, SIP 500); E3 keeps the cause of the existing `HangingUp` call.
- The context passed in is the handler context (`context.Background()` from `processEvent`); no new timeout is introduced. In E3 with the database failing, `HangingUp` first waits for the channel read for up to the existing channel lookup timeout (3 seconds, `defaultExistTimeout`), so the fallback request leaves after that wait. This is accepted: reordering to send the fallback first would change the behavior of the normal `HangingUp` path. The worst case is the 3 second lookup plus two request attempts (the fallback repeats a request that already failed). The real context is `context.Background()` and the request handler applies its own per-request timeout, so a handler context that already expired is not a production case. The test uses a bounded context to avoid the wait; the mocked request handler does not check context expiry, which the test comment states.
- E1 is unchanged. The helper is used only for E2 and E3, so E1 keeps its inline call and silent error.

## 7. Cases (all exits of `EventHandlerStasisStart`)

| Case | Result | New hangup requests |
|---|---|---|
| E1 `Get` fails | unchanged: 1 request by asterisk id | 0 new |
| E2 `ARIStasisStart` fails | 1 request by asterisk id (cause interworking), original error returned | 1 |
| E2, request also fails | request error logged, original error returned | 1 attempted |
| E3 handler fails, `HangingUp` ok | unchanged: `HangingUp` sends the request | 0 new |
| E3 handler fails, `HangingUp` fails (read or request) | second request by asterisk id (same cause) | 1 |
| unknown context type | follows E3 | as E3 |
| normal call or confbridge | no hangup | 0 |

## 8. Tests

- Reproduction (RED on the base commit, `pkg/arieventhandler/ari_stasis_failsafe_test.go`): `..._realChannelHandler` uses the real channel handler with the database and the request handler mocked and a failure injected by a flag (the database "goes down" at the failing step); `..._fallback` uses the mocked channel handler for the exit table. Rows: E2 with database down; E2 with the request failing; E3 with `HangingUp` failing and database down; E3 with the database up (exactly one request); E3 with `HangingUp` ok (no fallback); normal path (no hangup).
- The existing table `Test_EventHandlerStasisStart_cov` row "channel handler failure" is updated to expect the new request (the old expectation encoded the orphan).
- `subscribehandler`: one added row (a `StasisStart` event whose handler returns an error, expecting nil) in the existing "handler error is swallowed" table of `asterisk_proxy_cov_test.go` (the table hard-codes the expected `BridgeCreated` handler call, so the row gets a per-row field that selects the handler mock to expect), pinning finding 1 of section 2: the error is not returned, so the message is acknowledged and not redelivered. No separate test function.
- Verification workflow of the repository root (`go mod tidy`, `go mod vendor`, `go generate`, `go test ./...`, `golangci-lint`) in `bin-call-manager`.
- Mutation check on a scratch copy, limited to the code this change adds or touches (E1 is unchanged and not covered): removing the E2 request, removing the E3 fallback, making the E3 fallback unconditional, and changing the E2 or E3 cause must each fail a test.

## 9. Docs

`docs/architecture.md`, `docs/operations.md`, `docs/domain.md` are not tied to this code (no routing, event subscription, config, or model change), so no service doc sync is needed. `docs/operations.md` already describes the call-level health check; this change adds no operator-facing behavior beyond the hangup itself, so no RST change is needed (no API field changes).

## 10. Rollback

Revert of the commit. There is no data, schema, flag, or configuration change.
