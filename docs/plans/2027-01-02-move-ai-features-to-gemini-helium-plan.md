# VOIP-1937 implementation plan

Design: `2027-01-02-move-ai-features-to-gemini-helium-design.md`. All paths are under `bin-ai-manager` unless stated.

## 1. Retry classification

`pkg/engine_openai_handler/send.go`:

```go
	operation := func() error {
		var errOp error
		resp, errOp = client.CreateChatCompletion(ctx, *req)
		if errOp != nil && isPermanentError(errOp) {
			return backoff.Permanent(errOp)
		}
		return errOp
	}
```

```go
// isPermanentError reports whether the provider answered with a status that a retry of the same
// request can not change: a 4xx other than 408 and 429. The status of a RequestError is read
// first, because it can wrap an APIError that carries no status. An error without a status (the
// network, a response that could not be read) is not permanent.
func isPermanentError(err error) bool {
	var status int
	var reqErr *openai.RequestError
	var apiErr *openai.APIError
	switch {
	case errors.As(err, &reqErr):
		status = reqErr.HTTPStatusCode
	case errors.As(err, &apiErr):
		status = apiErr.HTTPStatusCode
	}

	return status >= 400 && status < 500 && status != http.StatusRequestTimeout && status != http.StatusTooManyRequests
}
```

The comment on `send` gets one sentence: a 4xx other than 408 and 429 is returned at once.

## 2. Values

| File | Change |
|---|---|
| `internal/config/main.go` | 7 flag defaults; help texts of the two reasoning effort flags that say `none disables Gemini thinking` become `minimal is the lowest Gemini thinking level; empty omits the field`; field comments at the analysis, summary and Builder fields |
| `pkg/builderhandler/config.go` | `defaultModel = "gemini-helium"`, `defaultReasoningEffort = "minimal"` |
| `pkg/geminiaudithandler/main.go`, `pkg/geminiproposalhandler/main.go` | `geminiModel`, `geminiReasoningEffort` and its comment |
| `pkg/builderhandler/eval/sim.go`, `real_test.go` | `ReasoningEffort: "minimal"`, `-effort` default, the example model in the header comment |
| `pkg/analysishandler/main.go`, `run.go`, `pkg/summaryhandler/main.go` | comments only |
| `bin-interpret-manager/pkg/translatehandler/main.go` | comment of `reasoningEffort` only: it no longer says that ai-manager sends the same value |

The new comment on a reasoning effort value says: the lowest thinking level, so that the output budget is left for the answer; without the field the model uses its default level (`high`).

## 3. Tests

- `pkg/engine_openai_handler/send_test.go`: table test with a fake server that counts calls. One call, original error type kept: 400 object body (`*openai.APIError`), 400 array body (`*openai.RequestError`), 400 `{"error":{"message":123}}` (`*openai.RequestError` wrapping an `*openai.APIError` without status), 401. Two calls with success on the second: 408, 429, 500, a dropped connection.
- Request body on the wire, each through the real engine or handler against a fake server, asserting the raw `model` and `reasoning_effort`. The expected values are the literals `"gemini-helium"` and `"minimal"`, never a constant, a flag default or a config value, so that reverting a value fails the test; only the inputs come from the production defaults:
  - `pkg/summaryhandler`: one `contentGet` with a non English language sends a generate and a verify request; model and effort are the flag defaults of `internal/config`.
  - `pkg/analysishandler`: `Run` with the flag defaults.
  - `pkg/builderhandler`: `RunTurn` with `DefaultConfig()`, `RunFlowTurn` with `FlowConfig(DefaultConfig())`. The flag values that replace these in production are pinned by the literals in `internal/config/builder_test.go`.
  - `pkg/providerhelperhandler`: `Interpret` with `DefaultConfig()`.
  - `pkg/geminiaudithandler`, `pkg/geminiproposalhandler`: `Evaluate` against the fake server.
  - `pkg/builderhandler/eval`: `SimulateUser` with `DefaultSimConfig()` and the model set by the test (the default has none); only the effort is a default.
- Existing assertions that name the old values: `internal/config/main_test.go`, `builder_test.go`, `pkg/builderhandler/turn_test.go`, `pkg/summaryhandler/content_test.go` (`testModel`, `testReasoningEffort` and the literal checks), `pkg/summaryhandler/coverage_g4_test.go`, `pkg/analysishandler/run_test.go` (the injected value).

## 4. Documents

As listed in the design. The Builder note in `docs/operations.md` states that `ANALYSIS_*`, `SUMMARY_*` and `AI_BUILDER_*` model and reasoning effort settings are pairs.

## 5. Checks

In `bin-ai-manager` and `bin-interpret-manager`: `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m`. `go vet -tags builder_eval ./pkg/builderhandler/eval/` compiles the tagged evaluation file. In the repository root: `python3 scripts/go-coverage.py` and the `scripts/check-*.sh` gates. `git diff` must show no `go.mod`, `go.sum`, mock or OpenAPI change.
