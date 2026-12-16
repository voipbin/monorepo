# VOIP-1801: rebuild voip-asterisk-proxy so its ARI events carry the publish timestamp header

Date: 2026-12-16. Ticket: VOIP-1801. Branch: `VOIP-1801-Rebuild-asterisk-proxy-with-publish-timestamp`.
Related: VOIP-1794 (queue sojourn instrumentation, design `2026-12-16-voip-1794-subscribe-event-instrumentation-design.md`), VOIP-1782 (the previous proxy digest bump, `2026-12-14-voip-1782-bump-asterisk-proxy-digest-design.md` in monorepo-voip).

## 1. Background

VOIP-1794 added the message header `x-published-at-ns` (publish time as int64 unix nanoseconds). Publishers put it on every publish that does not wait on purpose, and a consumer worker observes `rabbitmqhandler_consume_queue_sojourn_seconds{queue}` from it. A delivery without a valid header is counted in `rabbitmqhandler_consume_sojourn_skipped_total{queue,reason}` instead.

The change lives in `bin-common-handler`. The CI path mapping (`.circleci/config.yml`) builds only the service whose directory changed: a `bin-common-handler/.*` change enables `run-bin-common-handler` and nothing else, and `voip-asterisk-proxy/.*` enables `run-voip-asterisk-proxy`. `voip-asterisk-proxy` has no change since the VOIP-1782 merge (012476868), so the image pinned by the production compose files is still the VOIP-1782 build, whose events carry no header (the digest that is actually running is recorded by the operation card before the rollout). On the call-manager subscribe queue, the events published by the proxy are therefore almost all counted as `reason="missing"` (section 4.2), and the M3 metric (queue sojourn) of VOIP-1794 is blind for ARI events, which were the large majority of that queue in a load-test window.

## 2. Goal

Make the production proxy publish `x-published-at-ns` on every ARI event, so that the sojourn of the ARI events on the subscribe queue becomes observable, with no behavior change of the proxy.

## 3. Non-goals

- No change to the proxy source, `go.mod`, `go.sum` or `Dockerfile` in this PR. The PR changes documentation files only: this document and the proxy documents under `voip-asterisk-proxy/docs/`.
- No load re-measurement. The effect is checked at no load (section 8).
- No change to the delayed publish or the retry copy of `ackOrRetry`. They carry no header by design and stay `missing`.
- No change to `bin-common-handler`.

## 4. Findings of the analysis (checked on origin/main at the time of writing)

### 4.1 The publish path already carries the header (no source change is needed)

`eventHandler.eventARIReceive` calls `notifyhandler.PublishEventRaw`. With the proxy's handler (no topic option, no delay) the call reaches `publishDirectEventRaw`, which publishes with `EventPublishOnPublisherChannel` when the sock handler has a publisher channel and with `EventPublish` otherwise. Both functions set `x-published-at-ns` (publish time taken at the entry of `EventPublish`, and in `EventPublishOnPublisherChannel` after the JSON marshal and before the channel lock and open). The only returns before the header is set are the JSON marshal error of the event. A failed publish is logged and the event is dropped, as before. The proxy source has no other publish call (the RPC responses of its consumers are published inside `rabbitmqhandler` on the original reply path). The headerless paths (`EventPublishWithDelay`, the retry copy of `ackOrRetry`) are not used by the proxy.

### 4.2 Who publishes the `missing` deliveries

Counter deltas of one load-test window were compared on the call-manager subscribe queue (both instances summed): the number of consumed messages, the `missing` skips, the sojourn observations and the number of ARI events call-manager received (`call_manager_ari_event_listen_total`, which is counted for events published by the proxy). The `missing` skips equal the ARI events received to within well under 0.1%, and the observed deliveries equal the consumed messages that are not ARI events (events of services that are already rebuilt with the header). No `invalid`, `future` or `redelivered` skips occurred. The match is numeric (no per-publisher label exists), so the final confirmation is the change of `missing` after the rollout (section 8). A small difference in the other direction (more ARI events received than `missing` skips, well under 0.1%) has no known cause and does not change the conclusion.

### 4.3 The proxy build closure and what changed in it

Closure = `go list -deps ./cmd/...` in `voip-asterisk-proxy` on main: 159 monorepo packages (the `models` packages of other services that `requesthandler` imports, `bin-common-handler` packages and the proxy itself). Between the VOIP-1782 merge (012476868) and main, these non-test files changed inside the closure:

| Package | Change | Effect on the proxy |
|---|---|---|
| `rabbitmqhandler` (`publish.go`, `publisher_channel.go`) | VOIP-1794 header on `EventPublish` and `EventPublishOnPublisherChannel`; VOIP-1783 refactor of the publisher channel into a shared type (`publishTimed`, `publishOn`) with per-channel metrics and an at-risk publish window counter | The goal of this rebuild. Same exchange, key, body and delivery mode. Adds one small header table per event, one `time.Now()` and a few atomic operations under the publisher lock. On a channel close error it also adds `rabbitmqhandler_publisher_publish_at_risk_total` and one error log |
| `rabbitmqhandler` (`consume.go`, `main.go`, `metrics.go`) | VOIP-1794 consume metrics; VOIP-1783 `replyOnReplier` flag of the RPC consumer, state fields | The proxy's RPC consumer calls the sojourn observation per request, so the proxy `/metrics` gains `rabbitmqhandler_consume_*` series for its RPC queues. The reply path stays the original one (`replyOnReplier=false`) |
| `rabbitmqhandler` (`channel_reuse.go`, `rpc_channel.go`), `sockhandler` (`channel_reuse.go`) | VOIP-1783 new channel-reuse code, selected by `sockhandler.WithChannelReuse` | Compiled in, not active. The proxy does not call `WithChannelReuse` (its `ConsumeRPC` call and publishes use the original channel code and the publisher channel of VOIP-1782) |
| `databasehandler` (`main.go`) | VOIP-1785 opt-in `ConnectWithPool` | Compiled in. The proxy opens no database connection |

Not in the closure: `bin-common-handler/pkg/runtimemetrics` (VOIP-1795 Go scheduler metrics), because the proxy does not import it and does not call `Register`. The proxy `go.mod`, `go.sum` and `Dockerfile` have no diff against 012476868, and neither do the `bin-common-handler` `go.mod` and `go.sum`, so no third-party module changes. `notifyhandler` and `requesthandler` have no change in the closure. The final list is recomputed on the merge commit (section 5, step 3).

Build inputs that are not under version control: the Dockerfile uses the tag `public.ecr.aws/docker/library/golang:1.27.1-alpine` and `gcr.io/distroless/static-debian12`, which is pinned by neither tag nor digest. A rebuild takes the base images as they are at build time. The binary is static, so the effect is expected to be small, and it is not verified.

This list is derived from diffs and `go list`, not from running the image.

## 5. Change and order

1. This PR (monorepo): this design document and the proxy operations and architecture documents (`voip-asterisk-proxy/docs/operations.md`, `architecture.md`) describe the header and the consumer side metrics. No source change. The proxy document changes must be real content (the header and the consumer side metrics), not whitespace. Because the PR touches `voip-asterisk-proxy/`, the path mapping enables the `voip-asterisk-proxy` workflow, whose jobs are `build-approval` (approval) and `voip-asterisk-proxy-build`. Making that workflow run is part of the purpose of this PR, and the proxy documents under `voip-asterisk-proxy/` are the only files of this PR that map to it (a document under `docs/plans/` does not), so the PR must contain them.
2. Right after the merge, confirm that the main pipeline of the merge commit contains the `voip-asterisk-proxy` workflow (the path filter compares against main, as it did for the VOIP-1782 merge that produced the current image). If it is missing, stop and report; do not create the build by another route. Then the `build-approval` of the `voip-asterisk-proxy` workflow in the main pipeline of the merge commit is approved by the approver named in the repository workflow documents (root `CLAUDE.md`, merge responsibility). Until the approval is clicked no image exists. The build pushes the tag `<merge commit sha>` always and `latest` on main only. A build approved on the PR branch is built from the branch HEAD (the closure of the branch base) and does not update `latest`; only the main build of the merge commit is used for production.
3. Before the approval, recompute the closure diff on the merge commit (`git diff 012476868 <merge commit> -- <closure packages>`, non-test files, plus `voip-asterisk-proxy/go.mod`, `go.sum` and `Dockerfile` and the `go.mod` and `go.sum` of the monorepo modules in the closure; an open dependency update PR of the proxy that merges before this one enters the build through `go.mod`) and compare it with section 4.3. A new change inside the closure is evaluated before the digest is used.
4. A second PR (monorepo-voip, separate card): change the pinned image digest of the proxy sidecar in every Asterisk stack compose file that pins it (the same one value in each file) to the digest of the tag `<merge commit sha>` (read from the Docker Hub tag API; record the time and the method of the read in that PR, and do not rerun the build job of that commit after the digest is read, because a rebuild of the same tag can push a different digest). The digest value is the only change. Its merge and the release approval follow the rules of that repository.
5. Before the digest PR, confirm read-only in monorepo-voip that nothing else consumes the `latest` tag of the proxy image. The production compose files pin by digest. The other references seen in this analysis (the kustomize image injection of the legacy GKE path and the per-service CI file) use a fixed version value, not `latest`. Rollback procedures and hosts outside the repository have not been checked, so the `latest` update is expected, not proven, to be harmless.

The order is fixed: this PR, the main build approval and its image, then the digest PR. The digest PR must not be opened with a digest that is not the main build of the merge commit of this PR.

## 6. Rollout (executed by the monorepo-voip card, summarized here for risk)

- Each Asterisk stack that pins the proxy is recreated by the stack deployment of the new compose pin. The proxy sidecar shares the network of its Asterisk container, so the deployment recreates the stack containers, not only the sidecar. Active calls on a recreated instance are dropped.
- The Asterisk base image is rebuilt or pulled on the recreate as the stack defines it. Whether the Asterisk version of a stack changes is checked in the digest PR (the compose diff must be the digest value only).
- One stack and one instance at a time, instance 1 healthy before instance 2, outside of traffic when possible. The exact procedure, the approval record and the in-flight call check belong to the operation card, not to this document.
- While a proxy restarts, the ARI websocket is down. Events during the reconnect gap are not published (the proxy retries the connection every second, with no replay), so call-manager can miss state changes of calls on that instance.

## 7. Risks

| Risk | Handling |
|---|---|
| Clock difference between the Asterisk hosts and the call-manager hosts shifts sojourn values (a publisher clock ahead gives a negative value, which is skipped as `future`, and the lower tail of the distribution is cut; a clock behind inflates values) | The sojourn is trusted only when the `future` share is low and the minimum of the distribution is not pinned near zero. Clock synchronization is checked read-only (for example the node time metrics) by the verification card |
| Closure changes compiled into the proxy that no production proxy has run before (VOIP-1783 and VOIP-1794 code in the publish path and the RPC consumer) | Section 4.3 shows the proxy-active changes are small; the dormant code is not called. The rollout is one instance at a time with the checks of section 8 and the rollback of section 9 |
| Hot path overhead in the single-goroutine ARI receive loop | Compare `asterisk_proxy_ari_loop_busy_seconds_total` against `read_wait` before and after at no load and at the first traffic; an unexpected rise is a rollback trigger |
| Active calls dropped and events lost during the recreate | Section 6. Done in the operation card with its own approval and in-flight call check |
| New proxy series (RPC queue sojourn, labelled by the proxy's queues) mix into dashboards or alerts that select queues by wildcard | The verification card lists the `queue` label values on the proxy and checks the existing panels and alerts |
| A closure change merged between this analysis and the main build (including a dependency update of the proxy `go.mod`) | Section 5, step 3: recompute on the merge commit before the approval |
| Rolling back removes the header again, so `missing` rises back to the pre-rollout level. Any alert or dashboard built on `missing` would read it as a regression | Expected behavior of a rollback. Say so in the rollback record |
| Base image drift on rebuild | Section 4.3. Accepted, not verified |
| `latest` consumers | Section 5, step 5 |

## 8. Verification after the rollout (no load, read-only)

Same-length windows before and after the rollout, on the call-manager subscribe queue:

- `missing / (observed + skipped)` falls to the structural remainder (delayed publishes and retry copies, which carry no header). The sojourn observation count rises accordingly.
- `future / (observed + skipped)` is low. A high share means a clock difference (see section 7) and the sojourn distribution is not used.
- No `invalid` skips (the header is int64).
- Publisher health on each proxy: `rabbitmqhandler_publisher_publish_error_total`, `rabbitmqhandler_publisher_channel_error_total` and `rabbitmqhandler_publisher_publish_at_risk_total` stay flat; `rabbitmqhandler_publisher_channel_opened_total` stays flat in steady state.
- The proxy loop busy ratio is not above the pre-rollout ratio.
- Sample size: the windows must be long enough that the observed plus skipped count of each window is in the thousands at no load. If it is not, extend the window instead of reading the ratio.
- The proxy `/metrics` shows the `rabbitmqhandler_consume_*` series (proof that the image carries the new closure).

## 9. Rollback

Pin the compose files back to the digest that the rollout card records as running before the change (expected: the digest of the VOIP-1782 build, tag `012476868e880eb07fc18c6ee391f76bb93f9c2f` of the proxy image) with the same one-value change, through the same stack deployment path and the same instance order. The rolled-back image has no header, so the sojourn of ARI events returns to `missing` and nothing else changes. Rolling back recreates the stacks again (active calls dropped again), so it is done only for a defect of the new image, not for an unexpected metric value. Whether the old tag is still pullable is checked before the rollout.

## 10. Not done here

- Operation steps, approval records and the post-deploy check belong to the monorepo-voip and verification cards.
- Reducing the `missing` share of delayed publishes and retry copies (it would need a header on `x-delay` publishes, which wait on purpose) is not proposed.
