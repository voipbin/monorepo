# VOIP-1752: Reduce interpret translation latency and add a translate timing metric

Service: `bin-interpret-manager`. Scope: the translation step only. One PR.

## 1. Issue analysis

### 1.1 Verification of the claims against origin/main (cb8b9f0cf)

| Claim | Result | Evidence |
|---|---|---|
| The translation is one non-streaming chat completions call, model `gemini-3.8-flash`, temperature 0, `reasoning_effort` `none`, timeout 6 s (set on the request context and on the HTTP client) | Confirmed | `pkg/translatehandler/main.go` (`requestTimeout`, `reasoningEffort`, `Translate`), `bin-interpret-manager/internal/config/config.go:19` (`DefaultTranslateModel`) |
| The HTTP client reuses connections | Partly confirmed (code only) | `NewTranslateHandler` builds one `http.Client` with the default transport (`translatehandler/main.go:149`), so keep-alive applies within a process. The default transport closes idle connections after 90 s and each process has its own connections, so a call after a long idle period pays a new connection. This is a per-call cost only after idle periods and was not measured |
| The model name is a default, and a deployment value overrides it | Confirmed, and the deployment file in this repository sets it | `internal/config/config.go:68` binds `translate_model` to `INTERPRET_TRANSLATE_MODEL`; `bin-interpret-manager/komodo/docker-compose.yml:34` sets `INTERPRET_TRANSLATE_MODEL=gemini-3.8-flash`. Changing only the default has no effect on that deployment, so the deployment file is part of the change |
| Other places that carry the default | Found | `internal/config/config.go:84` (flag default) and `:133` (empty value falls back to the default), `internal/config/config_test.go:47` asserts it, `docs/operations.md:15` documents it |
| There is no metric that measures the translation call alone | Confirmed | `pkg/interprethandler/main.go:145` `promLatency` is observed only with stage `stt_final_to_say` and `say_to_play_est` (`utterance.go:234,236`) |
| `stt_final_to_say` is "the translation time" | Not accurate | It runs from the transcript creation time (`t.TMCreate`, `utterance.go:233`) to the return of say. The steps before the translation call are serial with it (session lookup, duplicate mark, speech time lookup, echo lookup, `utterance.go:136-205`). It therefore also contains the delivery of the transcript event, the speaking lock and the say RPC; the lookups are cache or database calls. It is observed on the success path only and only when `TMCreate` is set, so failed utterances (translation failure, length limit, say failure) are not in it |
| The translation call is the largest segment | Plausible, not proven | The pre-translation steps are cache and database calls whose times were not measured, and the say RPC mean of about 0.016 s is a production figure taken from an external measurement that this repository cannot reproduce (this service has no say-only metric; `promLatency` has only the two stages above). That makes a segment larger than the translation likely but does not prove it. The development-machine translation measurement in section 2.1 (mean 2.37 s) is larger than the production whole-segment mean (about 1.6 s) because it was run by the author from a development machine with a different network path and key (procedure in section 2.1; the cause of the difference was not isolated), so it is used for the relative comparison only and its absolute values are not production values. The new stage metric closes this gap after the deploy |
| Nothing else already changes it | Confirmed for the repository history | `git log` of `bin-interpret-manager` shows three commits: the initial feature, the redesign (which wrote the current translation call, including `reasoning_effort` `none`, so the thinking time is already disabled and no further request-setting gain is expected) and an unrelated webhook fix. A search of the pull requests of this repository (`gh pr list --state all --search "interpret in:title,body"`, 2026-12-06, 6 results) returns only merged pull requests of the feature, its follow-up fixes and the webhook fix, and no open one |

Measurement facts that are not derivable from the repository and are taken from the issue: the end-to-end latency was measured on a production call with 100 utterances (speaker's last frame to the first interpreted frame at the listener, weighted 50:50 over the two directions): about p50 3.5 s and p95 4.5 s. The per-utterance mean of `stt_final_to_say` was about 1.6 s and the mean of the say RPC about 0.016 s over 155 successful utterances (production metrics, not reproducible from the repository).

Open points that this analysis cannot settle: the distribution (not only the mean) of the translation time in production, and whether a lighter model name is callable with the production key (the same endpoint rejected another model family earlier, so availability must be confirmed on the production key).

### 1.2 Problem

The end-to-end latency (about p50 3.5 s, p95 4.5 s) is above the target (p50 3 s, p95 4 s). The gap is about 0.5 s at p50 (3.5 to 3.0) and about 0.5 s at p95 (4.5 to 4.0); the target sets 0.6 s as the required shortening, which includes a margin.

### 1.3 Out of scope

Speech end detection and speech to text settings (`bin-transcribe-manager`), the speech synthesis and the playback queue (`bin-tts-manager`, `bin-call-manager`), translation from interim transcripts, API and webhook contracts.

## 2. Design

### 2.1 Candidates and measurements

Measured on a development machine (a different host and key from production, so the absolute values are larger than the production mean of 1.6 s for the whole `stt_final_to_say`) against the same OpenAI compatible endpoint that the service uses, with 24 test sentences (12 en-US to es-ES, 12 es-ES to en-US, short and long) and one warm-up call per variant. The absolute values depend on the host and the key; the comparison is relative. A single run (n = 24 per row) is a rough estimate, which is enough for the choice because the differences are far larger than the spread.

| Model / variant | p50 s | p95 s | mean s | note |
|---|---|---|---|---|
| gemini-3.8-flash, current request | 2.13 | 4.30 | 2.37 | |
| gemini-3.8-flash, no `reasoning_effort` | 3.51 | 5.35 | 3.69 | the field is needed |
| gemini-3.8-flash, `max_tokens` 128 | 2.15 | 4.67 | 2.42 | no effect |
| gemini-3.8-flash, streaming (first chunk) | 2.03 | 4.52 | 2.37 | no effect |
| gemini-3.1-flash-lite, current request | 0.98 | 1.29 | 0.88 | works with the unchanged request |
| gemini-3.1-flash-lite, streaming (first chunk) | 1.05 | 1.23 | 0.95 | no effect |
| gemini-3.5-flash-lite, `reasoning_effort` omitted | 0.48 | 0.59 | 0.48 | the current request (with `reasoning_effort` `none`) is rejected with HTTP 400 for all 24 |

Request settings and streaming do not shorten the call. Only a lighter model does. The endpoint and connection latency was not separated; the single-model comparison shows the model as the dominant factor, and a connection reuse change is not pursued without a measured signal.

### 2.2 Choice: `gemini-3.5-flash-lite`

The basis is the comparison of the current model, `gemini-3.1-flash-lite` and `gemini-3.5-flash-lite` on the 24 test sentences (response time and translation wording). This replaces the earlier proposal of `gemini-3.1-flash-lite` (the candidate table in 2.1 is unchanged).

- Shortening against the current model at p50: 1.65 s (2.13 to 0.48), more than the required 0.6 s. The ratio of the measured times is about 0.23 (0.48 / 2.13). If the same ratio held in production, a production translation time `T` would shrink by about `0.77 T`, and the required 0.6 s would be reached when `T` is at least about 0.8 s. This is an assumption (another host and key, n = 24, and the 1.6 s figure is the whole `stt_final_to_say` mean, not a proven translation time), so a 0.6 s gain in production is **not guaranteed**. It is read from the new `translate` stage after the deploy (the mean `_sum / _count`; the buckets are not changed, see 2.3).
- The p95 figures are indicative only (n = 24, the 95th percentile is the second largest value). The conclusion rests on p50 and the mean (2.37 s to 0.48 s).
- Request change: the model rejects `reasoning_effort: none` with HTTP 400 (24 of 24), while it answers without the field. The field is therefore omitted for this model (2.7).
- Translation quality: the meaning is the same as the current model in all 24 sentences, and 9 sentences differ in wording (side by side comparison kept outside the repository). The informal address for "Can you hear me?" (instead of the formal one of the current model) is accepted.

### 2.3 Metric and log

- Add the stage value `translate` to the existing histogram `interpret_latency_seconds{stage}`. No new metric and no new label key.
- Start time: taken immediately before `translateHandler.Translate` (not the existing `started`, which is set earlier). Observation: once, immediately after the call, only when the call succeeded. Early returns before the call (echo drop, length limit) are not observed. A failed call (including the 6 s timeout) is not observed in the histogram, so a timeout does not distort the p50 and p95 of successful calls; failures are counted by the existing `interpret_utterance_total{result="failed_translate"}` and carry their elapsed time in the Debug log only (at the default log level the elapsed time of a failure is not visible).
- Add a Debug log after the call with the elapsed milliseconds and, for a failure, the error class (the existing fixed vocabulary). The utterance text, the translation and the key are never logged.
- The existing buckets (`0.25, 0.5, 1, 1.5, 2, 3, 4, 6, 10`) are not changed because that would change the existing series. A 0.6 s shift can fall inside one bucket, so it is read with `_sum / _count` (the mean) and the Debug log.
- The utterance response, webhook and events are unchanged.
- `docs/operations.md` gets a sentence that lists the stages of `interpret_latency_seconds` (`stt_final_to_say`, `say_to_play_est`, `translate`) and states that `translate` is the time of one successful translation call.

### 2.4 Behavior that stays as it is

Order guarantee, echo removal, failure handling and the failure count, events and the 6 s translation timeout are unchanged. The timeout stays because the measured p95 of the new model is far below it and a lower value would only add failures.

### 2.5 Deployment and the rejected-model behavior

`bin-interpret-manager/komodo/docker-compose.yml` sets `INTERPRET_TRANSLATE_MODEL` explicitly, so the change updates that value to `gemini-3.5-flash-lite` together with the default (the file is the deployment source of this service; the change takes effect when the service is deployed). No other environment variable changes.

If the production key rejects the model name (an earlier model family was rejected by it), the existing behavior applies without a code path of its own: `Translate` returns a `TranslateError` (`http_<status>` class, for example `http_404_NOT_FOUND`), the utterance is recorded as `failed_translate`, `interpret_utterance_total{result="failed_translate"}` increases, the consecutive failure count of the session grows, and at `maxFailures` (5, `interprethandler/main.go`) consecutive failures the session is ended with `EndReasonFailure` (`utterance.go` `utteranceFailed`); only a success resets the count. A rejected model therefore ends every interpretation session after its first five utterances. This is the existing behavior and is not changed here. There is no fallback to the previous model, because a fallback would add a second model path that nobody asked for. The model must be confirmed with the production key right after the deploy: the check after the deploy reads `failed_translate` and the `translate` stage sample count (the count is about `success` plus the failures after the translation, `failed_queue` and `failed_tts`). The cost of a wrong model name is therefore high, and rolling back means redeploying with the value reverted, during which new utterances keep failing; for that reason the model name should be confirmed with the production key before the service is switched (a one-time check by whoever holds that key; this change does not call any external service). Rolling back is setting `INTERPRET_TRANSLATE_MODEL` back to `gemini-3.8-flash` (the request code then sends `reasoning_effort` again, see 2.7) or reverting the change.

### 2.6 Verification plan

- Unit tests in `pkg/interprethandler`: the `translate` stage sample count increases by one for a success; it does not increase for a translation failure, an echo drop and an input over the length limit. The count is read with `Write` into a `dto.Metric` before and after (`github.com/prometheus/client_model` is already an indirect dependency; `go mod tidy` makes it direct). The test clock is fixed in the existing fixture, so the `Translate` mock advances it and the observed sum is checked to be above 0.
- A test that sets the log level to Debug (see 2.7 item 4), captures the log output of a successful and of a failed translation, asserts that at least one line was captured, and asserts that neither the utterance nor the translation text appears in it.
- The existing tests of the utterance response, the stored utterance and the webhook event stay unchanged and pass, which covers the invariance of those contracts.
- A test of the rejected-model path: `Translate` returns a `TranslateError` (status 404) so that `failed_translate` increases by one, the failure count is incremented and no `translate` sample is added. A test that a translation that succeeded but is longer than the length limit still adds one `translate` sample (the call itself succeeded). The echo drop and the rejection of an input over the length limit return before the call and add none. The failed-translation log case uses a `Translate` mock that returns an error whose text carries a provider phrase, and asserts that only the class appears.
- A check that the default in `config.go` and the value in `komodo/docker-compose.yml` name the same model (`grep` of `bin-interpret-manager/internal/config/config.go` and `bin-interpret-manager/komodo/docker-compose.yml`, recorded in the PR).
- Update the unit test that asserts the default model (`internal/config/config_test.go`), the config table in `docs/operations.md` and `komodo/docker-compose.yml`.
- `go mod tidy`, `go mod vendor`, `go generate ./...`, `go test ./...`, `golangci-lint run` in `bin-interpret-manager`.
- After deploy (outside this change): re-measure the end-to-end latency with the existing test procedure and read the `translate` stage.

### 2.7 Detailed design (code)

1. `translatehandler/main.go`: add `func reasoningEffortFor(model string) string`, which returns `""` when `model == "gemini-3.5-flash-lite"` (the one model measured to reject the field) and `reasoningEffort` (`none`) otherwise. `Translate` sets `ReasoningEffort: reasoningEffortFor(h.model)`; the field is already `omitempty`, so an empty value omits it. An exact match is used on purpose: a substring match would silently change the request of unmeasured models (for example another lite model that may need the field). The match is exact on purpose: a provider prefix or a different case is not supported and sends the field (the deployed value is the one exact name). Every other model name, including `gemini-3.1-flash-lite` (measured to work with the field), keeps the current request. No setting and no flag is added.
2. `interprethandler/utterance.go`: take `translateStart := h.now()` immediately before `h.translateHandler.Translate`, and `elapsed := h.now().Sub(translateStart)` immediately after. On success `promLatency.WithLabelValues("translate").Observe(elapsed.Seconds())`. On failure the observation is skipped and the Debug log carries the elapsed time and the error class. A Debug line is written after the call: `Translated. elapsed_ms: %d` for a success and `Translation failed. elapsed_ms: %d, class: %s` for a failure. No utterance text, translation or key is logged.
3. Config default, config test, `docs/operations.md` (default and the stage list), compose value: `gemini-3.5-flash-lite`.
4. Tests (existing tests pass without a change of their mock expectations; `h.now` is a plain closure and the new calls do not touch `utilHandler.TimeNow`):
   - `translatehandler`: a table-driven test that `reasoning_effort` is `none` for `gemini-3.8-flash` and `gemini-3.1-flash-lite` and that the key is absent (checked as the absence of the JSON key) for `gemini-3.5-flash-lite`. The existing `Test_Translate_reasoningEffortOnTheWire` uses the name `test-model`, so it keeps passing unchanged.
   - `interprethandler`: the cases of 2.6, with the log test using the existing `captureLog` helper (`create_test.go`), `logrus.SetLevel(logrus.DebugLevel)` restored by `t.Cleanup`, no parallel run, and distinctive utterance and translation strings that are asserted absent from every captured line.
5. The Debug line repeats the error class that the existing `Errorf` already logs, on purpose: it carries the elapsed time next to the class on one line. Adjacent documents checked: `docs/dependencies.md` and `docs/architecture.md` carry no model name or stage list and need no change; dated plan documents of earlier work are records and are not edited. `go mod tidy` turns `github.com/prometheus/client_model` from indirect to direct in `go.mod`; this is intended.
