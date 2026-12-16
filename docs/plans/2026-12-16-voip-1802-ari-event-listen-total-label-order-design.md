# VOIP-1802 ari_event_listen_total label value order (bin-call-manager)

## 1. Ticket review (issue analysis)

| Claim | Verdict | Evidence |
|---|---|---|
| Declared labels are `{"type","asterisk_id"}` | Confirmed | `bin-call-manager/pkg/subscribehandler/main.go:80-86` |
| The call passes `(AsteriskID, Type)`, so values land in the wrong labels | Confirmed | `bin-call-manager/pkg/subscribehandler/asterisk_proxy.go:27` |
| The two `*_process_*` histograms are in the right order | Confirmed | declared `{"asterisk_id","type"}` (main.go), called `(AsteriskID, Type)` (asterisk_proxy.go:62-63) |
| The dashboard does not use the labels | Confirmed | `monitoring/grafana/dashboards/call-manager.json:268` uses `sum(rate(...))`. Line 1345 uses `sum by (le, type)` of the `process_time` histogram, which is correct. |
| Other consumers | None found | repo grep of `ari_event_listen_total` (excluding vendor): only `bin-call-manager/docs/operations.md:70,159`, two design plans (VOIP-1794 `docs/plans/...voip-1794...:17,76` records this bug as out of scope, `bin-call-manager/docs/plans/...voip-1788...:217` names only `ari_event_listen_process_time`), `docs/.docs-gen/*.extracted.json` (metric name only, no labels) and the same-named metric of bin-transcribe-manager (its own file, out of scope) |
| `promARIEventTotal` is used only at one call site | Confirmed | grep of `promARIEventTotal` in bin-call-manager |
| Already fixed or open PR | No | `git log` of the subscribehandler path and `gh pr list` show no such change |

Scale: the source change is 1 line (under 10 lines), so this design is kept short.

## 2. Design

Fix the call, not the declaration. The declaration order `{type, asterisk_id}` and the label names stay as is, so the metric name, the label name set and `docs/operations.md` stay valid. Change line 27 to
`promARIEventTotal.WithLabelValues(string(event.Type), event.AsteriskID).Inc()`.

Alternative: reorder the declaration to `{asterisk_id, type}` and keep the call. It is equally correct (the call order would then match) and also 1 line. The call fix is chosen because `docs/operations.md:159` documents the declared order `type`, `asterisk_id`, the VOIP-1794 record names the call as the wrong side, and the call site is the only user, so the declaration, the docs and the metric definition stay untouched. Label order has no effect on the exposition or on queries (labels are matched by name).

Impact: after deploy the `type` label holds the ARI event type and `asterisk_id` holds the Asterisk id. Series written before the deploy go stale and new series appear. They have the values the other way round, so a before/after comparison split by these labels is not continuous. Split such history at the deploy time. Queries without these labels (the dashboard) are unaffected. No alert rule uses this metric. The cardinality does not change.

## 3. Detailed design and verification

- Code: the one-line call fix above.
- Test `bin-call-manager/pkg/subscribehandler/ari_event_total_test.go`: `Test_processEventAsteriskProxy_ariEventTotalLabels` (no `t.Parallel()`, the counter is process global and each case reads a delta). Table cases: (1) BridgeCreated with a handler (mock `EventHandlerBridgeCreated` returns nil), (2) ChannelHangupRequest without a handler (the counter is incremented before the handler lookup, which this case pins). Each case uses its own asterisk id with the prefix `ast-1802-`, which never equals an ARI event type name (otherwise the swap check is meaningless). The call is `h.processEventAsteriskProxy(ctx, &sock.Event{Publisher: "asterisk-proxy", Data: ...})` with `h := &subscribeHandler{ariEventHandler: mockARI}`. A helper `counterValue` (distinct from the existing `histogramSampleCount`) reads the counter by name through `promARIEventTotal.GetMetricWith(prometheus.Labels{"type": ..., "asterisk_id": ...})` and `dto.Metric.Write`, with no `testutil` import. Asserts: delta 1 for `{type=<event type>, asterisk_id=<id>}` and delta 0 for the swapped pair `{type=<id>, asterisk_id=<event type>}`. A third case feeds unparsable data (`{invalid`) and asserts the delta stays 0 for both pairs of the other cases' ids; it passes before and after the fix and is only a regression guard (stated in a comment).
- RED: in a scratch copy of the worktree (with the local module replace and vendor) the call order is reverted and `go test -run Test_processEventAsteriskProxy_ariEventTotalLabels -count=1 ./pkg/subscribehandler/` must FAIL on the assertion (the test's own assertion message, not a gomock failure), not on compilation; record it in a card comment. Then the same command in the real worktree must PASS.
- Verification: `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m` in `bin-call-manager`.
- Docs: `docs/operations.md:70` is correct after the fix. No docs sync needed (no routing, event, config, model or dependency change).
