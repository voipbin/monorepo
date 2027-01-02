# Move the AI features of ai-manager to gemini-helium (VOIP-1937)

## Problem

ai-manager sends `reasoning_effort: "none"` to `gemini-3.8-flash`. The provider now rejects this request with HTTP 400 (`Thinking level MINIMAL is not supported for this model`), so summaries and the analysis gateway fail. The Builder features, the audit and the prompt proposal send the same pair of values.

The failure is also slow: `engine_openai_handler.Send` retries every error, including a 400, for up to one minute. The summary API therefore answers with an RPC timeout instead of the error.

## Decisions

1. Every default that is `gemini-3.8-flash` becomes `gemini-helium`, and every default that is `none` becomes `minimal`. `minimal` is a documented level of `gemini-helium`. The field is not omitted, because the documented default level of the model is `high`.
2. Environment variable and flag names do not change, and no setting is added.
3. `temperature` stays in the summary request. `gemini-helium` ignores it, and it is still used by another provider after a roll back.
4. Output token caps and time limits do not change.
5. `Send` does not retry an HTTP 4xx other than 408 and 429. It returns the original error of the client library. 408, 429, 5xx and errors without an HTTP status (network) keep the current backoff.
6. bin-interpret-manager keeps its behaviour. Its default model is `gemini-3.5-flash-lite`, and it omits the field for that model; any other model gets `none`. `gemini-helium` accepts `none` on the OpenAI compatible endpoint (measured), `gemini-3.8-flash` rejects it. Only a stale comment changes, and its operations document gets this note for a model switch.

## Places that hold the values

| Place | Values |
|---|---|
| `internal/config/main.go` flags | `analysis_default_model`, `analysis_allowed_models`, `analysis_reasoning_effort`, `summary_model`, `summary_reasoning_effort`, `ai_builder_model`, `ai_builder_reasoning_effort` |
| `pkg/builderhandler/config.go` | `defaultModel`, `defaultReasoningEffort` (Assistant Builder, Flow Builder, provider helper) |
| `pkg/geminiaudithandler`, `pkg/geminiproposalhandler` | `geminiModel`, `geminiReasoningEffort` |
| `pkg/builderhandler/eval` | `DefaultSimConfig`, the `-effort` flag default |

## Documents and comments that describe the old values

| File | What changes |
|---|---|
| `bin-ai-manager/docs/operations.md` | Builder model and reasoning effort rows, the audit model note, new rows for the summary and analysis model, reasoning effort and base URL settings, and the note that the model and the reasoning effort must be changed together |
| `bin-ai-manager/docs/domain.md` | Prompt proposal model |
| `bin-timeline-manager/docs/operations.md` | Fallback default of the stage models |
| `bin-interpret-manager/docs/operations.md` | Model switch note (decision 6) |
| `pkg/builderhandler/eval/README.md` | `-effort` values. Recorded runs stay as they are |
| Go comments and flag help | `internal/config/main.go`, `pkg/analysishandler`, `pkg/summaryhandler/main.go`, both Gemini handlers, the eval package, `pkg/translatehandler` of bin-interpret-manager |

## Retry classification

go-openai returns `*APIError` when the error object of the body can be read, and `*RequestError` otherwise (for example the array body of the Gemini OpenAI compatible endpoint). A `*RequestError` can wrap an `*APIError` that has no status code, so the status is taken from `*RequestError` first and from `*APIError` only when there is no `*RequestError`. A permanent status is wrapped with `backoff.Permanent`, which makes `backoff.Retry` return the wrapped error unchanged.

## Effects

- A summary request that runs while the caller waits (transcribe, recording, regenerate) now gets an internal error (500) at once instead of a timeout (503) after 50 seconds, when the provider answers 4xx. Summaries of a call or a conference answer `progressing` first and are not affected. A recording summary that waits for a new transcription can still time out.
- The unused `MessageSend` of the engine goes through the same `send` and gets the same rule.
- 401, 403 and 404 are not retried either. The key is read once per `Send` call, so a retry used the same key.
- An installation that pins only a model environment variable to `gemini-3.8-flash` still gets 400, because that model does not support `minimal`. The model and the reasoning effort must be changed together.
- An installation rolled back to OpenAI without a reasoning effort setting now sends `minimal` instead of `none`. It must set a value its model accepts. An empty environment variable is ignored by the configuration loader, so the field can only be omitted with an empty command line flag.
- The price per token of the two Gemini models is the same.
- `minimal` does not promise that no thinking happens, unlike what `none` used to do. The analysis gateway (16384 tokens) and the Builder features (4096 and 8192 tokens) keep their output caps, so a cut answer is possible. It shows as `finish_reason=length` in the analysis response and as a `truncated` outcome in the Flow Builder logs. The Assistant Builder and the provider helper record a cut answer only as `invalid_response`, together with other unusable answers. The evaluation tool's simulator (300 tokens, a model chosen by the operator of the tool) was not measured with `minimal`.

## Not changed

bin-common-handler, API contracts, OpenAPI and public documentation, output limits, time limits, and bin-pipecat-manager (its library chooses the values of the conversation models).

## Verification

- A unit test per feature pins `model` and `reasoning_effort` of the request body that is sent.
- Tests against a fake server count the calls of `Send`:
  - one call for a 400 with an object body, a 400 with an array body, a 400 whose error object cannot be read (the `*RequestError` then wraps an `*APIError` without status) and a 401. These fail on the code before this change.
  - a second call after 408, 429, 500 and a network error (the fake server succeeds on it, so the test does not wait for the whole backoff). These pin the behaviour that stays.
- After the deployment: no `Thinking level` error in the logs, no `finish_reason=length` on the analysis gateway, no `truncated` Flow Builder outcome and no rise of `invalid_response` in the Assistant Builder and the provider helper (which also has causes other than a cut answer).
