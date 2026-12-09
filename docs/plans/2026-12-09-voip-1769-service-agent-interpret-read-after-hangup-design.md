# VOIP-1769: service agent interpretation reads after the call ends

## Problem

`GET /service_agents/interprets?call_id=`, `GET /service_agents/interprets/{id}` and
`GET /service_agents/interprets/{id}/utterances` require the call to be `progressing`
(`serviceAgentInterpretLegOwned`, `serviceagent_interpret.go`). After hangup the agent can no longer read the
interpretation of its own leg, so the call history cannot show what was interpreted. Interpretations are not
deleted when the call ends (a row is soft deleted by an explicit delete request or by the customer deleted event;
a later read of a deleted row stays 403), so the data exists.

## Decision

Reads use a check that keeps every ownership rule and drops only the `progressing` requirement. Start and stop
keep the `progressing` requirement. Scope stays the own leg of the agent (no customer-wide read).

## Check split (`bin-api-manager/pkg/servicehandler/serviceagent_interpret.go`)

One private function does the ownership rules and takes a status predicate. Two thin wrappers:

| Function | Status rule | Call sites |
|---|---|---|
| `serviceAgentInterpretLegOwned` (write) | `progressing` only (as today) | `ServiceAgentInterpretCreate` (call id), via `serviceAgentInterpretOwned` for `ServiceAgentInterpretStop` |
| `serviceAgentInterpretLegReadable` (read) | any of the six known statuses | `ServiceAgentInterpretList` (call id), via `serviceAgentInterpretReadable` for `ServiceAgentInterpretGet` and `ServiceAgentInterpretUtteranceList` |

`serviceAgentInterpretOwned` (write, Stop) and `serviceAgentInterpretReadable` (read, Get, UtteranceList) share the
row checks (row readable, same customer, call id set) and differ only in the leg function they call.

## Read status set

All six call statuses (`dialing`, `ringing`, `progressing`, `terminating`, `canceling`, `hangup`) are readable;
an empty or unknown status is denied (fail closed). Reason: ownership, source and groupcall rules do not depend on
the status, and an interpretation is started on a progressing call, so a call in `dialing`, `ringing` or `canceling` normally has an
empty list and no row (a call can reach `canceling` or `terminating` from `progressing`; reading then is intended). A narrower set would only make the end of a call (`terminating`, the
short window before `hangup`) flaky for the history view.

## Unchanged and checked

- Every refusal is the same `ErrPermissionDenied` (no existence or state oracle). Identity errors stay
  `ErrAuthenticationRequired`.
- Deleted call: `callGet` rejects `TMDelete` before any other check, so it is 403 for reads and writes.
- Incoming source rule (extension or agent only) and the outgoing groupcall rule do not depend on the status.
  A groupcall row stays after hangup. It is soft deleted by an explicit `DELETE /groupcalls/{id}` or by the
  customer deleted event, and both hang the group call up first. A soft deleted groupcall is treated as not owned (403): the ownership evidence was
  removed on purpose, and this matches the deleted call rule. The check lives in the shared groupcall function, so
  it also applies to start and stop; a deleted groupcall implies the group call was hung up, so those were already
  refused by the `progressing` rule except in a short race.
- The agent permission (`PermissionAll`) and the customer match are checked on every read, so a revoked or
  removed agent cannot read old interpretations. A retention limit for old interpretations is out of scope.
- Trade-off, documented (also in the user docs): when the agent deletes the group call of an outgoing leg, the history of that leg is 403 again.
- Stop and start on a call that ended stay 403.

## Detailed design

```go
// ownership rules shared by both; the status predicate is the only difference
func (h *serviceHandler) serviceAgentInterpretLeg(ctx, a, callID, statusOK func(cmcall.Status) bool) (*cmcall.Call, error)
func (h *serviceHandler) serviceAgentInterpretLegOwned(ctx, a, callID)    { return h.serviceAgentInterpretLeg(ctx, a, callID, interpretStatusWritable) }
func (h *serviceHandler) serviceAgentInterpretLegReadable(ctx, a, callID) { return h.serviceAgentInterpretLeg(ctx, a, callID, interpretStatusReadable) }
// by-id: one shared row function, two thin wrappers
func (h *serviceHandler) serviceAgentInterpretByID(ctx, a, id, legFn) (*interpret.Interpret, error)
func (h *serviceHandler) serviceAgentInterpretOwned(ctx, a, id)    { return h.serviceAgentInterpretByID(ctx, a, id, h.serviceAgentInterpretLegOwned) }
func (h *serviceHandler) serviceAgentInterpretReadable(ctx, a, id) { return h.serviceAgentInterpretByID(ctx, a, id, h.serviceAgentInterpretLegReadable) }
```

- `interpretStatusWritable`: `s == progressing`. `interpretStatusReadable`: switch over the six known statuses,
  default false (empty and unknown values denied).
- The common function keeps the order identity, ids, permission, call, customer, owner, status, direction, so the rpc
  calls and their order stay (`InterpretGet`, `CallGet`, `GroupcallGet`). The log field `func` is the fixed name of the
  common function.
- `serviceAgentInterpretGroupcallOwned` gets `gc.TMDelete != nil` returning false, directly after the `gc == nil`
  check and before the customer comparison.
- Comment changes: the doc comments of `serviceAgentInterpretLegOwned` (no longer lists "not progressing" as the
  general rule, says writes) and the new readable function.
- Call sites: Create -> `LegOwned`; List -> `LegReadable`; Get -> `serviceAgentInterpretReadable`; Stop ->
  `serviceAgentInterpretOwned`; UtteranceList -> `serviceAgentInterpretReadable`.

### Test plan (`serviceagent_interpret_test.go`)

- Leg test: the table gets a `write` flag semantic through two runs (`LegOwned` and `LegReadable`) over the same
  rows. Status rows: all six statuses, `""` and `"unknown"`. Expectations: write accepts only `progressing`; read
  accepts the six and denies `""` and `"unknown"`. For outgoing legs the groupcall rows at `hangup` (read accept) and at
  `progressing` (both accept). Deleted groupcall row (everything else valid) for read and for write: deny. At `hangup`
  and read, deny rows: leg of another agent, customer leg, tel source, sip source, groupcall not owned (other agent),
  other customer, deleted call.
- By-id test: the table gets the status in the call; the expected error becomes per operation
  (`expectErrRead`, `expectErrWrite`). Operations `get` and `utterances` use read, `stop` uses write. Status rows
  `hangup`, `terminating` and `progressing` run on all three operations; the existing deny rows keep the same
  expectation for all. The existing rows 'call is ringing' and 'call is hung up' (leg test) and 'not progressing'
  (by-id test) become write-only expectations, since read accepts those statuses.
- Create: a denied test for `hangup` and `terminating` asserts 403 and that `InterpretV1InterpretCreate` is not
  called. List: accept at `hangup`.
- Mutation checks on a scratch copy (each must fail at least one test): remove the `TMDelete` line; readable
  predicate always false; readable predicate default true; remove each of the six statuses from the readable set one at a time; writable predicate accepts `hangup`; remove the owner check from the common function; swap call sites
  (Create -> Readable, Stop -> Readable, List, Get, UtteranceList -> Writable).

## API surface

OpenAPI descriptions of the four service agent interpret files (`interprets.yaml`, `interprets_id.yaml`,
`interprets_id_stop.yaml`, `interprets_id_utterances.yaml`) and the docsdev text (`interpret_overview.rst` lines
about the own leg rule, `service_agent_overview.rst` interprets row, `interpret_tutorial.rst` agent section) are split
into read and write wording, and the group call delete trade-off is stated. No field, path or status code changes.
Generated files: the oapi-codegen outputs (`bin-openapi-manager/gens/models/gen.go`,
`bin-api-manager/gens/openapi_server/gen.go`) do not embed descriptions and stay unchanged. The redoc files
`bin-api-manager/gens/openapi_redoc/openapi.json` and `api.html` embed them; only the embedded definition line of
`api.html` is taken from the regeneration (the unpinned redoc cli version differs from the committed one and would
rewrite the whole page). The docsdev HTML is rebuilt clean; only the pages of the three changed sources, the search
index and the environment pickle are kept (other pages differ only by the local docutils version) and added with
`git add -f`.

## Verification

- Generation: edit the yaml in `bin-openapi-manager`, run `go generate ./...` there and then in `bin-api-manager`
  (`bin-api-manager` generates from the yaml in `bin-openapi-manager`, so edit it first). `npx` is present; if the redoc step prints a skip
  message the files would be stale, so check `git diff --stat` shows `gen.go`, `api.html` and `openapi.json` changed.
- docsdev: `rm -rf build && python3 -m sphinx -M html source build`, then `git add -f bin-api-manager/docsdev/build/`.

- Unit tests (see the test plan): read and write over all six statuses plus an empty and an unknown status, for incoming and outgoing legs and for
  by-interpret-id calls; deleted groupcall; every existing deny case stays for reads.
- `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run` in `bin-api-manager`
  and `bin-openapi-manager`.
- Not verified: production groupcall row retention and the length of the `terminating` window. Neither changes the
  decision: a missing or deleted groupcall is 403 (fail closed) and the read status set does not depend on the window.
