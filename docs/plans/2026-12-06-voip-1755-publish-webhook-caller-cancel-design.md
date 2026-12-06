# VOIP-1755 PublishWebhook detached from the caller context

## 1. Ticket review (result: valid)
- `notifyhandler/publish.go` `PublishWebhookEvent` starts `go h.PublishWebhook(ctx, ...)` and passes the caller ctx; the comment says cancellation is not propagated, the code does.
- `PublishWebhook` -> `requesthandler.WebhookV1WebhookSend` -> `sendRequest` (own `WithTimeout(ctx, 3000ms)`) -> `rabbitmqhandler.RequestPublish`: the publish uses `context.Background()`, then `select` on `ctx.Done()`. A canceled ctx returns `context canceled` after the publish, `sendRequest` calls `cb.RecordFailure(queue)` for any error.
- `PublishWebhook` has one caller (`publish.go`), no `ctx.Value` use on the path. Reproduced: new test `Test_PublishWebhook_callerContextCanceled` fails on main (`context canceled` reaches `WebhookV1WebhookSend`).

## 2. Design
- In `PublishWebhook` only: `h.reqHandler.WebhookV1WebhookSend(context.WithoutCancel(ctx), ...)`. Values are kept, caller cancel and deadline are dropped, the 3000 ms timeout of `sendRequest` stays the bound.
- Because the request ctx is never canceled by the caller, the only `context.Canceled` source on this path is gone, so no failure is recorded for it. A real timeout still counts as a failure (unchanged). `sendRequest` error classification is not touched.
- A webhook goroutine can now outlive a shutting-down caller by at most the 3000 ms request timeout (before, a cancel released it earlier). Accepted, bounded.
- Fix the comment of `PublishWebhookEvent` (it now matches the code). `PublishEvent`, payload, `WebhookV1WebhookSendToDestination` are unchanged.

## 3. Alternatives
- Fix every call site: rejected, the pattern stays in the other services (17 services other than bin-common-handler call `PublishWebhookEvent`, counted with `grep -rl "PublishWebhookEvent(" --include=*.go` outside tests and mocks).
- Skip `RecordFailure` on `context.Canceled` in `sendRequest`: out of scope, affects every queue breaker.

## 4. Roll-out (same PR, no `.circleci` change)
`bin-common-handler` alone builds no service. The path filter (`.circleci/config.yml`) maps `bin-<svc>/.*` to `run-bin-<svc>`, and interpret-manager and transcribe-manager are auto-deploy services. The PR also adds one accurate doc sentence (a new `Webhook Delivery` section at the end of each file) to `bin-interpret-manager/docs/dependencies.md` and `bin-transcribe-manager/docs/dependencies.md` (webhook publish is detached from the caller ctx, by `notifyhandler`). The sentence is written as an accurate fact about the call path, and its second purpose is to change a file under each service directory (the docs sync table of CLAUDE.md has no entry for it, so the PR body states the reason). Both services then build and deploy on main with the fixed common handler. Other services pick it up on their next build.

## 5. Verification
- RED/GREEN: the new test (ctx live, no deadline, value kept; the caller ctx is already canceled and expired) on main and after the fix. In `bin-common-handler`: `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m` (check that `contextcheck` is clean). In interpret-manager and transcribe-manager: `go mod vendor && go build ./...`.
- Mutation check: replacing `context.WithoutCancel(ctx)` with `ctx` or `context.Background()` must fail the test.
- Not verified here: production log check (done after deploy), the real rebuild and deploy of both services (depends on CI after merge), the number of errors the fix removes.
