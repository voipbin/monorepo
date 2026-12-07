# Voice AI session drop and ai_talk duration (VOIP-1758)

## 1. Ticket review (summary)

Base: origin/main 98c907f3e. Both reported defects are confirmed by reading the code (no live reproduction):

- A voice `ai_talk` (aicall.ReferenceType=call, single AI and team) never ends when its pipecatcall ends abnormally. `messagehandler.EventPMPipecatcallTerminated` returns `skipped_voice`, and pipecat-manager `terminateReferenceTypeAICall` only stops the external media. Nothing terminates the aicall, so the caller stays in the AI confbridge and the activeflow does not move on.
- `ai_talk.duration` exists in the model, OpenAPI, docs and editor but nothing reads it (`actioncatalog` says "Not applied"; `actionHandleAITalk` does not pass it).

Confirmed cause of the drop: when the Python runner ends (LLM/STT/TTS error, pipeline idle cancel) it cleans up its transports, so the output and input websockets close. `RunnerWebsocketHandleOutput/Input` only return (the output handler also returns after more than 500 consecutive audio write errors; the input handler returns when its sender fails or the context ends); the session context is not cancelled (`RunnerStart` waits on `se.Ctx.Done()`), so the lifecycle monitor never runs, no `pipecatcall_terminated` is published. When the Asterisk websocket closes the monitor does run and publishes the event, but ai-manager ignores it for voice.

pipecat 1.12.0 `PipelineWorker`: `IDLE_TIMEOUT_SECS=300`, `cancel_on_idle_timeout=True`. `run.py` sets neither, so a call in which none of the default idle frames (bot speaking, user speaking or started, interim and final transcription) occurs for 300 s is cancelled by the library. After this change that call moves to the next action (before: the AI was silently gone and the call hung).

## 2. Design

### 2.1 Single idempotent termination (exactly-once effects)

Normal termination (`ProcessTerminate` from REST/service stop, caller hangup, confbridge leaved), abnormal termination (new `pipecatcall_terminated` handling) and the duration timer all end in `aicallHandler.ProcessTerminate`. The order of these paths is not guaranteed (hangup closes the Asterisk websocket, which publishes `pipecatcall_terminated`, while `EventCMCallHangup` runs in parallel; `ProcessTerminate` itself makes pipecat publish the event before it records `terminated`). Status and PipecatcallID guards cannot separate them, so `ProcessTerminate` takes a per-aicall claim that does not touch the aicall status:

- The claim is a Redis key `ai:terminate:claim:<aicall id>` taken with SET NX holding a random owner token and a lease (5 minutes, longer than the sum of the RPC timeouts of the steps). Release and extend compare the token first (Lua compare-and-delete / compare-and-expire, same pattern as `ListenStartLockAcquire/Release`), so a slow winner never touches the key of a later owner. New `CacheHandler` methods (`TerminateClaimAcquire`, `TerminateClaimRelease`, `TerminateClaimExtend`) and a regenerated mock; the existing ProcessTerminate tests get the matching expectations, and a nil cache is treated as fail-open. A status based claim (`terminating`) was rejected: it releases `uq_aicall_active_reference_key` before the effects ran (a new aicall for the same reference could appear and a restore would fail), it changes the paths that branch on `terminating`, it bumps `tm_update` (idle and rate-limit base) and a crash would leave `terminating` forever.
- `ProcessTerminate`: `Get`; `terminated` returns as today. Acquire the claim. Not acquired: another path owns the termination; return the current aicall without any effect (the returned status may still be `progressing` while the winner runs; REST and the service_stop tool treat this as success, which is acceptable because the winner completes the termination). The winner runs the existing steps unchanged (listen stop, ServiceStop, Continue for non-call, pipecat terminate, confbridge terminate), writes `terminated`, enqueues the auto-audit, and then extends the key (token checked; a failed extend only logs, the `terminated` check still guards) to 1 hour so late events of the other paths (including a late `progressing` write) cannot run the effects again.
- If the winner returns an error before `terminated` (pipecatcall get failure, final update failure) it releases the key (token checked) so a retry can claim. A retry may run `FlowV1ActiveflowContinue` again for non-call references (same as today's retry behavior). The timer and event paths run once (the delayed request is acked before processing and the event handler only logs), so a transient pipecat-manager RPC failure at that moment makes that one attempt best effort; hangup, confbridge leaved and REST remain as other triggers. If the winner process dies, the lease expires after 5 minutes and a later path (timer, hangup, REST) can claim; the effects up to the crash point are idempotent on the downstream services (ServiceStop and confbridge terminate on gone targets are already tolerated).
- If Redis is unavailable the acquire is skipped with a warning (fail-open: termination must still happen, as before). Exactly-once then degrades to today's behavior.
- A path that loses the claim returns before the winner finishes. If the winner then fails and releases the claim, the loser's trigger is not retried by itself; the remaining triggers (the other paths, the duration timer) cover it. Before this change such a case ran the effects twice, never zero times, so this is a deliberate trade for exactly-once.
- No status other than the final `terminated` is written, no `aicall_terminating` webhook is added, `tm_update` is not touched by the claim, so conversation, contact_case and Insight listen see the same state transitions as today.

### 2.2 Abnormal termination detection

pipecat-manager: for a voice session (`AsteriskStreamingID != uuid.Nil`) the output and input websocket handlers cancel the session context when they return. The existing lifecycle monitor then runs `terminate`, which publishes `pipecatcall_terminated` once (`markTerminatedOnce`). `AsteriskStreamingID != uuid.Nil` also matches a non-AI `reference_type=call` pipecatcall; ai-manager ignores those (non-AICall). Chat/task sessions (no Asterisk streaming id) are unchanged, so the conversation backstop and contact_case timeout notice keep their results.

ai-manager: `subscribehandler` also dispatches `pipecatcall_terminated` to the new `aicallHandler.EventPMPipecatcallTerminated`, which runs detached from the event delivery (`go`, like `EventPMPipecatcallInitialized`; it never changes the error returned to the broker by the existing handler) and ignores: non-AICall pipecatcalls, aicalls whose ReferenceType is not call, events whose pipecatcall id differs from `aicall.PipecatcallID`, and aicalls already terminating or terminated. Otherwise it calls `ProcessTerminate`. The existing messagehandler path stays as is.

Scope decisions:

- Included: runner self-exit, output/input websocket close, Asterisk websocket close, Python runner start failure (all end as a cancelled voice session).
- Excluded: Asterisk setup failure at pipecat start. `startPipecatcall` returns the error to `actionHandleAITalk`, so the activeflow gets the error synchronously.
- Excluded: pipecat-manager restart/crash. Detecting orphans would need a sweeper over progressing aicalls (a new measurement system, no signal that it is needed). Orphans are bounded, best effort, by the duration timer of 2.3 (default 6 hours). Trigger to revisit: orphan aicalls observed in practice.
- Residual: `ProcessStart` writes `progressing` without a status guard, so a `confbridge_joined` event handled after the whole termination chain finished could leave the aicall `progressing` while the claim is kept; the duration timer is then the remaining end. The window is the length of the termination chain and pre-exists the claim (the old code had the same overwrite). Not changed here.
- Residual: a session that fails within milliseconds of start can terminate the aicall before the flow has pushed the confbridge_join action. The join then fails on a terminated confbridge and the flow handles that as a normal action error.

### 2.3 ai_talk duration (voice only)

- Setting: the existing `ai_talk` option `duration` (seconds). No new field, no flag.
- Effective value: `duration <= 0` (absent, zero or negative) uses 21600; a value above 21600 is clamped to 21600. No save-time validation (stored flows keep working).
- Timeout action: same `ProcessTerminate` path as a normal end; the flow moves to the next action.
- Applies to voice aicalls started by the `ai_talk` action. An `ai_talk` without duration (for example the call-manager direct AI flow) gets the 6 hour default; the REST `Start` path has no timer. Every such call leaves one delayed message that cannot be cancelled; it is a no-op when it arrives after the aicall ended. Flows that already store a short duration begin to cut calls at that value after deploy.
- Where: flow-manager `actionHandleAITalk` passes `opt.Duration` unchanged to `AIV1ServiceTypeAIcallStart` (`durationSec int`, placed before `requestTimeout`, JSON field `duration,omitempty` in `V1DataServicesTypeAIcallPost`). ai-manager `ServiceStart` (interface, `v1_services.go` caller, mock regenerated) and `serviceStartReferenceTypeCall` (voice only) computes the effective value in seconds first (`<=0` gives 21600, above 21600 is clamped to 21600) and only then converts to milliseconds (21,600,000 fits the broker delay limit), and after the aicall started successfully enqueues the existing `AIV1AIcallTerminateWithDelay(aicallID, delay ms)` (same pattern as the task timeout). Conversation, contact_case and task paths are untouched. A flow-manager based timer was rejected: flow-manager has no timer facility, it would use the same delayed request, and it would need its own aicall cleanup ordering.
- Time base: the moment ai-manager has created the aicall and started the pipecatcall (start of the AI service), not the call answer.
- Durability: the delayed request is published transient (`RequestPublishWithDelay`), so it survives a restart of ai-manager or pipecat-manager but may be lost on a broker restart, and a request consumed right before an ai-manager crash is not redelivered (ack before process). The cap is therefore best effort. Making the delayed publish persistent changes a shared library path and is out of scope; trigger to revisit: a cap that did not fire in practice. If the enqueue fails it is logged and the call runs without the cap (same fail-open policy as the existing task timeout). The claim of 2.1 makes a late or duplicate timer harmless.
- `duration` stored as a string in a saved flow is rejected when flow-manager reads the option into an integer; that is unchanged by this work (the option has been read this way before). The stored `ai_talk` options of the flows that exist are all integers.
- Rolling deploy: a new ai-manager that receives a request from an old flow-manager sees no duration and applies 21600, so shorter configured values take effect only after flow-manager is deployed; deploy flow-manager together with or before ai-manager.
- Documentation: `bin-ai-manager/pkg/actioncatalog/main.go` description, OpenAPI description, `flow_struct_action.rst` (default and maximum 6 hours, next action on expiry), service docs; docsdev clean rebuild.

### 2.4 Unchanged

Normal termination, hangup, conversation backstop, contact_case timeout notice, Insight listen results. No global flag.

## 3. Verification plan (tests)

- ai-manager: ProcessTerminate claim (winner runs effects once, loser none; parallel hangup + event + service stop; error deletes the key; stale progressing write after termination; Redis failure fail-open); event handler guards (non-call, stale pipecatcall id, terminated); service start schedules the delayed terminate with clamped value (default, zero, negative, over cap, within range) for voice only.
- pipecat-manager: voice session cancel on output and input websocket exit; non-voice session not cancelled; a second terminate (cancel plus RPC) publishes one event (existing `markTerminatedOnce` tests).
- flow-manager: duration passed to the start request (argument order asserted). common-handler: the request body carries `duration` with the asserted value.
- Existing tests for conversation, contact_case, insight stay green.
