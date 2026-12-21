# VOIP-1818: Reserved `voipbin.poppy.*` variables

## 1. Background: how variables are written today

Activeflow variables are stored per activeflow and written through `variableHandler` in flow-manager. Four paths let flow content or AI output choose a variable key:

| Path | Code |
|---|---|
| `variable_set` action | `activeflowhandler.actionHandleVariableSet`, key from the action option |
| `branch` action reset | `activeflowhandler.actionHandleBranch`, key from the `variable` option |
| Internal RPC `POST /v1/variables/<id>/variables` and `DELETE /v1/variables/<id>/variables/<key>` | `listenhandler/v1_variables.go` |
| AI tool `set_variables` | `bin-ai-manager` `aicallhandler.toolHandleSetVariables`, forwarded through the same RPC |

The first three end in `variableHandler.SetVariable` / `DeleteVariable`; the AI tool reaches the same RPC from another service.

Already existing protections: `sanitizeInitialVariables` drops every `voipbin.` key from the initial variables of any activeflow creation, and the AI `draft_call` tool rejects `voipbin.` keys. Other services write `voipbin.conversation.*`, `voipbin.conversation_message.*`, `voipbin.aicall.*`, `voipbin.call.*`, `voipbin.queue.*` through the RPC with fixed keys, so blocking all of `voipbin.` is not possible.

| Other write or read path | Result |
|---|---|
| Activeflow creation, initial variables | Every `voipbin.` key is dropped for all creations, so no caller can seed `voipbin.poppy.*` at creation time |
| Activeflow creation, parent inheritance (`maps.Copy` of the parent variables) | Unchanged on purpose: a child activeflow continues the same conversation and sees the values the platform wrote. No user path can write the keys, so nothing user controlled is inherited |
| `variableHandler.Set` (whole map) | Called only from `SetVariable`, `DeleteVariable` and `SetPoppyVariables` |
| `variableHandler.Create` | Input is sanitized as above |
| Other `sms_code_*`, `verification_*`, `contact_case_id`, call, queue, transcribe, conversation, ai chat and summary writers | Fixed constant keys |
| `webhook_send` action | Writes no variables |
| Reading | Allowed (`${...}`, `get_variables`) |

## 2. Design

### 2.1 Reserved key rule

A key is reserved when `strings.HasPrefix(strings.ToLower(strings.TrimSpace(key)), "voipbin.poppy.")`, the same normalization as the initial-variable sanitize. The check runs on the final key (after substitution and URL decoding). The stored key and the `${...}` lookup are exact matches; variants are rejected so that no spelling of the prefix is accepted. Keys that only resemble the prefix (`voipbin.poppy` without the dot, other `voipbin.*` namespaces) are not reserved.

### 2.2 flow-manager `variablehandler`

- `ReservedPrefixPoppy`, `ErrReservedVariableKey`, `ErrInvalidPoppyVariableKey`, `IsReservedPoppyKey(key)`.
- `SetVariable`: if any key is reserved, return `ErrReservedVariableKey` before reading or writing (nothing is stored).
- `DeleteVariable`: a reserved key returns `ErrReservedVariableKey`. The RPC DELETE route decodes the key twice (`url.Parse` of the path, then `url.QueryUnescape`), so `voipbin.%2570oppy.x` ends as `voipbin.poppy.x`; the check on the final key covers it. An encoded slash cuts the key at the slash (existing behavior) and the cut key is the one that is checked.
- `SetPoppyVariables(ctx, id, variables)`: the trusted write. Every key must start with exactly `voipbin.poppy.` (no trimming, no case change) and have at least one more character, else `ErrInvalidPoppyVariableKey` and nothing is stored. An empty map is a no-op. Values are stored as they are, without `${...}` substitution, so a value that carries visitor text cannot expand other variables.

### 2.3 Trusted route

Internal RPC `POST /v1/variables/<id>/poppy_variables`, body `{"variables": {...}}` (the existing request type), response 200 with no body. It accepts only canonical `voipbin.poppy.*` keys, and the generic route rejects those keys, so the two key spaces are disjoint.

The route is separate from the generic route instead of a flag in the body, so the generic route has no way to select the trusted behavior. Callers of the trusted route build the URI only from the activeflow id and the keys only from constants.

`bin-common-handler/pkg/requesthandler`: `FlowV1VariableSetPoppyVariables(ctx, variableID, variables)` (interface, implementation, mock). No shared message type or consumer changes.

### 2.4 Rejection behavior

| Path | Behavior |
|---|---|
| `variable_set` | The action is skipped, a warning is logged, the flow goes on to the next action |
| `branch` | The reset of a reserved variable is skipped with a warning; the branch itself still runs (a failed reset was already non-fatal) |
| RPC POST and DELETE (generic route) | Whole request rejected, nothing stored, HTTP 400 through the default error mapping |
| AI `set_variables` | Checked in `bin-ai-manager` before the RPC. The whole call is rejected and the tool result is a failure that names a reserved key (quoted, at most 128 bytes) so the model can correct itself |

The warning log is written once, by the action layer; `variablehandler` only returns the sentinel. The key in logs and in the tool result is printed with `%q` and truncated to 128 bytes because it is user controlled. No new metric is added.

### 2.5 `bin-ai-manager`

`toolHandleSetVariables` checks every key with a package-local copy of the rule (`setVariablesReservedPrefix`; the same pattern as the existing `draftCallVariablesReserved`). A shared helper would have two users and does not meet the `bin-common-handler` admission rule.

### 2.6 Existing flows

The prefix is new, so a flow that never used `voipbin.poppy.` is unaffected. A stored flow that writes a `voipbin.poppy.*` key stops writing it: `variable_set` is skipped with a warning and the flow continues; an AI `set_variables` call that contains such a key returns a failure.

### 2.7 Rules for callers of the trusted route

- The trusted route only writes; a later write overwrites a key. There is no trusted delete.
- Poppy values are values that may be shown to the visitor (for example an enumerated allow or deny).
- A reader treats a missing or unexpected value as denied.

## 3. Change plan and files

| File | Change |
|---|---|
| `bin-flow-manager/pkg/variablehandler/main.go`, `variable.go`, `mock_main.go` | Constants, errors, `IsReservedPoppyKey`, guards in `SetVariable` and `DeleteVariable`, `SetPoppyVariables`, regenerated mock |
| `bin-flow-manager/pkg/activeflowhandler/actionhandle.go` | `variable_set` and `branch` handle the sentinel as in 2.4; the branch reset log uses the reset error |
| `bin-flow-manager/pkg/listenhandler/main.go`, `v1_variables.go` | Route `/v1/variables/<uuid>/poppy_variables` (POST only) in the existing regex style, handler `v1VariablesIDPoppyVariablesPost` |
| `bin-flow-manager/docs/architecture.md` | Routing table: new row, notes on the generic rows |
| `bin-common-handler/pkg/requesthandler/flow_variables.go`, `main.go`, `mock_main.go` | `FlowV1VariableSetPoppyVariables` (metric label `flow/variables`, as the other variable calls) |
| `bin-ai-manager/pkg/aicallhandler/tool.go` | Reserved key check in `toolHandleSetVariables` |
| `bin-api-manager/docsdev/source/variable_overview.rst`, `flow_struct_action.rst`, `ai_struct_tool.rst` and the built pages | Customer note on the reserved prefix. `ai_overview.rst` has only a table row for `set_variables` and is unchanged |

No `go.mod` change. No change to `docs/domain.md` or to the docs of `bin-ai-manager` and `bin-common-handler`.

## 4. Verification

Unit tests (new files next to the changed code):

- `variablehandler/reserved_test.go`: `IsReservedPoppyKey` table (exact, upper case, mixed case, spaces and tabs around, `voipbin.poppy` without the dot, other `voipbin.*` system keys, empty); `SetVariable` and `DeleteVariable` reject every variant and never touch the database (also for a map that mixes reserved and normal keys, repeated 50 times because map order is random); other system keys pass; exact key truncation (128 bytes) and quoting of the error; `SetPoppyVariables` stores canonical keys with literal values, rejects non-canonical, non-poppy and empty-suffix keys, and treats an empty map as a no-op, keeps the suffix case and the spaces of values, and returns the errors of the database handler; the two writes never accept the same key variant.
- `activeflowhandler/actionhandle_reserved_variable_test.go`: `variable_set` and the `branch` reset with the real `variablehandler` and a database mock without expectations (a write fails the test), for each key variant; other `voipbin.*` keys are written. An existing test already covers that other errors of `variable_set` are still returned.
- `listenhandler/v1_variables_poppy_test.go`: through `processRequest` with the real `variablehandler`: generic POST and DELETE return 400 for reserved keys (including double encoded, `+`, encoded space and encoded slash variants), other system keys pass; the trusted route returns 200 for canonical keys and 400 otherwise; the route regexes do not match each other's URIs, GET, PUT and DELETE on the trusted URI return 404, and a trusted URI with a suffix or a non-UUID id is not routed.
- `requesthandler/flow_variables_poppy_test.go`: URI, method and body of the new call, and an error response.
- `aicallhandler/tool_set_variables_reserved_test.go`: each key variant, alone and mixed with normal keys, returns a failed result without any RPC, the key in the result is quoted and cut at 128 bytes; other `voipbin.*` keys, and keys that only contain the prefix in the middle, are forwarded.
