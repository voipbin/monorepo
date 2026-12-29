# VOIP-1876 plan: `all` includes `request_verification`

Design: `2026-12-30-voip-1876-all-includes-request-verification-design.md`. Order: tests first, see them fail, then code, documents, generated files.

## 1. Tests (bin-ai-manager unless noted)

| File | Assertion |
|---|---|
| `models/ai/tool_optin_test.go` (rename to `tool_all_test.go`) | `ExpandAllToolNames(normal)` has the tool and is deep-equal to `AllowedToolNames(normal)`; Insight has it in neither; `["all"]` and `["all", name]` are valid for normal; the name is refused for Insight |
| `pkg/toolhandler/verification_test.go` | `GetByNames(normal, all)` returns it; insight does not; the names returned for `(normal, all)` are exactly `AllToolNames`; every definition of `GetAll()` is returned by `all` for a normal or an Insight AI |
| `pkg/toolhandler/main_test.go` | `TestAllToolNames` list gets the tool |
| `pkg/aicallhandler/verification_test.go` | execution: `all` starts the verification; Insight with `all` and with the name is refused. Conversation (single AI): normal `all` calls `FlowV1VerificationInput` before the variables; Insight `all`, Insight with the name, and a normal AI with neither do not call it |
| `bin-pipecat-manager/pkg/toolhandler/verification_test.go` | `all` returns it for a normal AI, not for Insight |

Red run: the new tests against the unchanged code of the same tree must fail for the `all` cases.

## 2. Code (bin-ai-manager)

1. `models/tool/main.go`: append `ToolNameRequestVerification` to `AllToolNames`, delete `OptInToolNames`, fix the constant comment.
2. `models/ai/tool_validation.go`: `AllowedToolNames(normal)` returns `toSet(tool.AllToolNames)`; fix the comment of `ExpandAllToolNames`.
3. `pkg/aicallhandler/verification.go`:
   `hasVerificationTool(a)`: false for nil or Insight; true when the list names the tool; else true when it holds `all` and `ai.ExpandAllToolNames(a.Type)` holds the tool. Callers: `conversationUsesVerification`, `toolHandleRequestVerification`.
4. `pkg/builderhandler/parse.go`: range over `tool.AllToolNames` only (drop the `slices` import if unused).
5. `pkg/teamhandler/validation.go`: drop the second loop.

## 3. Documents

- `bin-ai-manager/docs/domain.md`: tool table row; the verification paragraph says "conversation" (the step is not limited to webchat) and "has the tool".
- RST: `ai_struct_tool.rst` (tool list hint and the `request_verification` section), `ai_overview.rst` (tool table row, the `all` hint with the billing sentence), `ai_struct_ai.rst` (`all` of the tool_names table gets the billing sentence), `variable_overview.rst` (reserved `verify.` keys).
- OpenAPI `AIManagerToolName` description.

## 4. Generated files and verification

`go generate` in `bin-openapi-manager` then `bin-api-manager`; clean Sphinx build of `docsdev`. Full verification workflow and `go test -race` in the changed services, `scripts/go-coverage.py`, the repository check scripts.
