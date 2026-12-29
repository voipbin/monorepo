# VOIP-1876 design: `all` includes `request_verification`

This replaces one rule of `2026-12-29-voip-1876-ai-verification-design.md` ("`all` does not expand to it"). Every other part of that design stays.

## 1. Problem

For a normal AI, `tool_names: ["all"]` did not include `request_verification`. `all` is documented as every tool, so it must mean every tool a normal AI may use.

## 2. Contract

- Normal AI: `["all"]` and `["all","request_verification"]` are the same tool set. Both are stored and returned as written. No data migration: `all` is expanded when it is read.
- Insight AI: naming the tool is refused (400), and `all` does not include it.
- Tool name, arguments, send limits, the MCP gate and `_meta` do not change.

One meaning in four places: the save-time validation, the tools shown to the LLM, the permission to execute, and the check of a visitor's message in a conversation.

## 3. Design

| File | Change |
|---|---|
| `models/tool/main.go` | move `request_verification` into `AllToolNames`; remove `OptInToolNames` |
| `models/ai/tool_validation.go` | `AllowedToolNames(normal)` is `AllToolNames`, the same set as `ExpandAllToolNames(normal)` |
| `pkg/aicallhandler/verification.go` | `namesVerificationTool` becomes `hasVerificationTool`: the name, or `all` when `ExpandAllToolNames(type)` holds it. False for an Insight AI |
| `pkg/builderhandler/parse.go`, `pkg/teamhandler/validation.go` | one loop over `AllToolNames` (same behaviour) |

`bin-pipecat-manager` compiles the two sets in. It has no code change; its test changes, which also makes its CI workflow build and deploy it.

The comments of these files and the tool table of `docs/domain.md` state the new rule.

Not changed: `toolhandler.FilterToolsForConversation` (no caller), the builder's allow-list of draft tools, the tool description (it already says to use the tool only when a request needs a verified identity).

## 4. Effects

- A normal AI that already stores `["all"]` gets the tool after the deploy. The codes it sends are billed; the send limits of flow-manager apply.
- Every message of a conversation with such an AI now goes through the verification input step of flow-manager. Without a waiting verification the message is passed on unchanged. When the step fails, the AI is not run (except "no such route"), as for an AI that names the tool.
- For a reference that cannot be verified (for example a task), the tool answers `not_supported`.
- When flow-manager does not answer, the step waits up to its request timeout (10 seconds) before the AI is not run.
- Deploy order: with only pipecat-manager new, the tool is shown and ai-manager refuses to execute it. With only ai-manager new, the tool is not shown yet and messages pass. While instances of both ai-manager versions run, they treat such an AI differently; this lasts only as long as the rolling deploy (or rollback).

## 5. Verification

- For a normal AI with `["all"]`: both `GetByNames` return the tool, the execution is allowed, and a conversation message passes the input step first. Each test fails on the previous code.
- Insight AI: not in `all`, naming it is refused; with `["all"]` or a stored name, the execution is refused and no message of a single-AI conversation (not a team) goes to the input step.
- `ExpandAllToolNames(normal)` equals `AllowedToolNames(normal)`, and every defined tool that is not Insight-only is in it, so a new tool cannot be left out unnoticed.
- An AI with neither the name nor `all` behaves as before.
- Existing tests that assert the old rule change with it: `models/ai/tool_optin_test.go`, the `verification_test.go` of `aicallhandler`, `toolhandler` and pipecat-manager `toolhandler`, and the list of `TestAllToolNames`.

## 6. Public documents

Remove "not included in `all`" from the RST pages and the OpenAPI description, say that the codes sent through the tool are billed where `all` is described, and add the reserved `verify.` prefix to the variable overview. For that prefix only the enforced behaviour is stated: a key given at creation is dropped, `variable_set` skips it and `set_variables` fails.

The generated files are built again: the models of `bin-openapi-manager`, the server and specification of `bin-api-manager`, and the HTML of `docsdev`.
