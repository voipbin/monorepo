# End the dedicated activeflow when an API-created AI session ends

## Problem

`POST /aicalls` and `POST /service_agents/aicalls` create an activeflow only to hold the
variables of the session (`reference_type=api`, `flow_id` nil). That activeflow is never
executed, so it has no stack and no blocked action. When the session ends:

- `processTerminate` calls `FlowV1ActiveflowServiceStop` and, for non-call sessions,
  `FlowV1ActiveflowContinue`, as if a flow had started the session. Both fail, and nothing
  stops the activeflow.
- `Delete` only sets `tm_delete`.
- The idle expiry of a `contact_case` session only updates the status.

The activeflow stays `running`, so the timeline analysis of a finished conversation is refused
and the activeflow list shows it as running forever.

## Decisions

1. **Dedicated activeflow**: `reference_type=api` **and** `flow_id` nil. A flow started with
   `POST /activeflows` also has `reference_type=api` but always has a `flow_id`. It is read with
   `FlowV1ActiveflowGet`. `task` and `conversation` sessions are only created by flows, so they
   are not looked up (`POST /aicalls` accepts `conversation`, but its new activeflow has no
   message variable, so only a flow can create such a session). A failed lookup means "not dedicated": a customer flow is never stopped by
   mistake, and the session ends as before.
2. **Terminate**: for a dedicated activeflow, `ServiceStop` and `Continue` are skipped and
   `FlowV1ActiveflowStop` is called **after** the session is saved as `terminated`. A stop
   failure is logged and does not fail the termination. All other steps are unchanged.
3. **Idle expiry** (`contact_case`): after the status update succeeds, stop the expired
   session's own activeflow if it is dedicated.
4. **Delete**: a dedicated session that is not `terminated` is terminated first, with the same
   claim and steps as `ProcessTerminate`. A read failure, a claim held by another path or a
   termination error is logged and the delete still happens. A session started by a flow is only
   deleted, as before.
5. **Time budget of delete**: the client waits 3 seconds for the delete request, and the
   pipecatcall lookup and terminate may each take 3 seconds. The termination runs in a goroutine
   and `Delete` waits at most 2 seconds for it. Rejected: a longer RPC timeout (does not cover
   the worst case) and a deadline on the termination (would cut it off before the stop).
6. **`ai-control aicall delete`** passed no cache to the handler. It now passes the cache it
   already opens, so the termination claim and the listen clean up work there too.
   `clearListenState` also skips the Redis steps when no cache is set, so a handler without a
   cache does not panic.
7. **`bin-api-manager` `AIcallCreate`**: when an existing session is reused, delete the new
   activeflow, as `ServiceAgentAIcallCreate` already does.

## Implementation

`bin-ai-manager/pkg/aicallhandler`:

- `process.go`
  - `isDedicatedActiveflow(ctx, c) bool`, `stopDedicatedActiveflow(ctx, c)`. A nil
    `ActiveflowID` and the `task` and `conversation` reference types return false without a
    lookup.
  - `ProcessTerminate` keeps the status check and moves the claim handling to
    `terminateWithClaim(ctx, c, dedicated func(context.Context, *aicall.AIcall) bool)`.
    In `ProcessTerminate` the lookup runs only for the path that owns the claim.
  - `processTerminate(ctx, c, dedicated bool)`.
- `db.go`: `Delete` calls `terminateBeforeDelete(ctx, id)`, which runs
  `terminateDedicated(context.WithoutCancel(ctx), id)` in a goroutine and waits for it up to
  `deleteTerminateWait` (2s, overridable by a struct field for tests). `terminateDedicated`
  reads the aicall, returns if it is `terminated`, looks the activeflow up, returns if it is
  not dedicated, and only then calls `terminateWithClaim` with the result of that lookup.
- `start.go`: stop the dedicated activeflow of the idle-expired `contact_case` session
  (`existing.ActiveflowID`, not the activeflow of the new request).
- `listen.go`: `clearListenState` uses the cache only when it is set.

`bin-ai-manager/cmd/ai-control`: pass the cache to `NewAIcallHandler`.

`bin-api-manager/pkg/servicehandler/aicall.go`: delete the new activeflow when
`tmp.ActiveflowID != af.ID`.

Docs: `bin-ai-manager/docs/domain.md`, `bin-api-manager/docsdev/source/ai_overview.rst`.

## Behavior changes visible to users

- An API session that ends has an `ended` activeflow (one more `activeflow_updated` event).
- Deleting a running API session terminates it: one `terminated` event, and the automatic audit
  if it was enabled on the AI when the session was created.
- Reopening a deleted `contact_case` session creates a new one.
- Deleting a session started by a flow is unchanged (one more read for `call` sessions).

## Accepted limits

- If the termination of a delete fails, the session stays `progressing` and its activeflow
  `running`, as before this change. The same holds when the path that owns the claim dies.
- If the status write succeeds and reading the aicall back fails, the termination returns an
  error before the stop, a retry sees `terminated`, and the activeflow stays `running`.
- A failed stop request or a failed activeflow lookup during a termination leaves the
  activeflow `running`; there is no retry.
- When a delete waits more than 2 seconds, the response may not show `terminated` yet, the cache
  may lose `tm_delete` until its next refresh, a reopen of the case may return the session that is being
  terminated, and `ai-control` may exit before the termination ends.
- The idle expiry runs inside the start request.
- Events are published asynchronously, so `ai-control` may exit before the `terminated` event or
  the audit request is sent.
- No schema or RPC change: the two services can be deployed in any order. A rollback does not
  reopen activeflows that are already `ended`.
- Sessions that are never terminated, and rows already left behind, are not handled.

## Tests

- Terminate: dedicated `none`, `contact_case` and `call` sessions call `Stop` once, after the
  status update, and no `ServiceStop`/`Continue`. Flow `call`, `api` with a `flow_id`, `task` and
  `conversation` sessions keep their calls. Lookup, stop and status update failures.
- Delete: dedicated and not terminated (claim kept); terminated; flow session; `api` with a
  `flow_id`; nil activeflow; claim not owned; read, lookup and termination errors (claim
  released); wait exceeded (delete first, stop later, synchronized with channels).
- Idle expiry: dedicated, not dedicated, status update failure; the old session's activeflow and
  the new request's activeflow have different ids.
- The status update and the stop are ordered with `gomock.InOrder`. A canceled caller context
  still terminates and stops on delete.
- Delete of a listening `contact_case` session without a cache.
- `bin-api-manager`: reuse deletes the new activeflow, a new session does not.
