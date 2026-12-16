# Expose Go runtime scheduler metrics from bin-*-manager services

## 1. Ticket review (issue analysis)

Verified against origin/main 6d295fd39.

- Claim: the managers do not export `go_sched_latencies_seconds`. Valid. Every metrics endpoint uses `promhttp.Handler()` (default registry) and nothing registers a Go collector (`grep -rn GoCollector` outside vendor is empty), so the client_golang default collector is what is served. Its default runtime-metrics set is `/gc/gogc:percent`, `/gc/gomemlimit:bytes`, `/sched/gomaxprocs:threads`.
- Claim: where the metrics are served. 35 `bin-*` services call `promhttp.Handler()` once each: 32 in `cmd/<svc>/main.go` and 3 in `internal/config/main.go` (bin-ai `InitPrometheus`, bin-billing `InitPrometheus`, bin-api `initProm`). The 3 `voip-*` proxies also serve metrics but are not `bin-*-manager` and are out of scope. The per-service `cmd/<svc>-control` CLIs (for example `bin-call-manager/cmd/call-control`) have no metrics server. The other `bin-*` directories have no metrics endpoint and are not touched: bin-common-handler (library), bin-openapi-manager (generated types, no runtime), bin-dbscheme-manager (Alembic, no Go) and bin-trigger-sender.
- Claim: every service can import the helper. The 35 services have `replace monorepo/bin-common-handler => ../bin-common-handler`. (bin-openapi-manager and bin-trigger-sender have no replace and are not targets.)
- Claim: one go.mod says go 1.25.3. True for bin-trigger-sender only; irrelevant to this change (the other modules are go 1.27.1, and `runtime/metrics` exists since Go 1.16).
- Claim: only some of the 35 services may be scraped by a given monitoring setup. That is not visible in this repository. The change covers all 35; a service that is not scraped just serves a few more lines.
- Not refuted: M6 is still needed; scheduler metrics are the direct signal for goroutine run-queue wait and GC pause.
- Series cost, reproducible: a Go program using client_golang v1.23.2 that registers `collectors.NewGoCollector()` (35 series) versus `collectors.NewGoCollector(collectors.WithGoCollectorRuntimeMetrics(collectors.MetricsScheduler))` (92 series) on an empty registry. The difference is about 57 series per target (12 new metric names; the 5 histograms have 10 series each).
- Concurrent changes: the change is one added line per service at a fixed place (right before the metrics handler registration), so a merge conflict with unrelated work is limited to a context-line conflict in the same function.
- Other users of the default registry: call-manager registers `collectors.NewDBStatsCollector` on it (`main.go:110` passes `prometheus.DefaultRegisterer`). `Unregister` removes only the collector whose descriptors match the default Go collector, so other collectors are untouched.

## 2. Design

Add `bin-common-handler/pkg/runtimemetrics` (used by 35 services, passes the 3-service admission rule) with one function `Register()`. On the registry (default registry in production) it does, in order:

1. `Unregister(collectors.NewGoCollector())` removes the default Go collector registered by the library `init()` (matched by descriptor ids).
2. `Unregister` of a scheduler collector, so a repeated call removes what the previous call registered.
3. `Register(collectors.NewGoCollector(collectors.WithGoCollectorRuntimeMetrics(collectors.MetricsScheduler)))`. An error is logged and the service continues (no panic): a missing diagnostic metric must not stop a service from starting.

There is no `sync.Once` and no package state. Reason: many service tests replace `prometheus.DefaultRegisterer` with a fresh registry and run `run()`/`initProm`, which would reach `Register()`. A once-guard would pin the first registry and later tests would see a different one. With the unregister-then-register sequence every call is correct on whatever registry is current, and repeated calls cannot hit a duplicate-descriptor error. This holds for sequential calls. Concurrent calls on one registry can log a duplicate-registration error (unregister and register are not atomic) while the final state is correct; production calls it once at start, so no mutex is added.

Failure modes: if step 1 finds nothing (library changed, or a swapped empty registry) it returns false and step 3 registers alone. If step 1 fails to match while the default collector is still registered (descriptor set differs between the two `NewGoCollector()` configurations after a client_golang upgrade), step 3 returns an AlreadyRegistered error, which is logged; the service runs with the default metrics only. The unit tests pin the current behavior so an upgrade is noticed.

Existing metric names and labels are unchanged (the new collector is the default collector plus `^/sched/.*`). Wider rules (MetricsAll, MetricsGC) are out of scope.

Call placement: in each service, `runtimemetrics.Register()` goes after the "endpoint or listen address is empty" early return (where one exists) and immediately before `http.Handle(endpoint, promhttp.Handler())`, so a service that serves no metrics does not change its registry. One line plus the import at the 35 sites. Because of the CI path filter a change in bin-common-handler alone does not rebuild services, so each service directory is touched on purpose.

Rejected: call-manager only (alternative B, pending a decision; the helper makes extending it a one-line change per service); a custom registry (would change what existing scrapes see); `sync.Once` (see above).

Risks: an error occurs only when a Go collector with different options is already registered, so step 1 cannot match it (logged, service continues with the default metrics). An equal scheduler collector registered elsewhere is removed by step 2 and replaced. Nothing else in the repository registers one (before this change `grep -rn GoCollector` outside vendor is empty; afterwards only `runtimemetrics` matches).

## 3. Detail design and verification plan

Files: `bin-common-handler/pkg/runtimemetrics/main.go`, `main_test.go`; one import and one call line in the 35 call sites; one row in `bin-common-handler/docs/architecture.md` and `CLAUDE.md` package table.

Tests in bin-common-handler (all on private registries unless stated):
- Names and labels: on a registry holding the default collector, every previous metric family is kept with the same label keys (for example `quantile` of `go_gc_duration_seconds`), and exactly these 12 names are added: go_sched_goroutines_created_goroutines_total, go_sched_goroutines_goroutines, go_sched_goroutines_not_in_go_goroutines, go_sched_goroutines_runnable_goroutines, go_sched_goroutines_running_goroutines, go_sched_goroutines_waiting_goroutines, go_sched_latencies_seconds, go_sched_pauses_stopping_gc_seconds, go_sched_pauses_stopping_other_seconds, go_sched_pauses_total_gc_seconds, go_sched_pauses_total_other_seconds, go_sched_threads_total_threads. The series count is recorded in the test log (35 before, 92 after with client_golang v1.23.2) but not asserted, because it can change with an upgrade.
- Other collectors survive: a registry that also holds an unrelated collector (stand-in for the DB stats collector) still exposes it after `register`.
- `register` called twice and three times on the same registry: no panic, same name set, no error logged.
- `register` on an empty registry (a swapped test registry) works.
- Concurrent calls (50 goroutines on one registry): the final name set is correct; the test does not assert on logged errors.
- Failure paths: (1) a stub Registerer whose `Register` returns an error: `register` logs and returns without panic; (2) a registry already holding a Go collector with different options (for example `WithGoCollectorRuntimeMetrics(MetricsGC)`), which step 1 cannot match: the call returns without panic, the error is logged and the previous collector stays.
- `Register()` on `prometheus.DefaultRegisterer`: the test saves the default registerer and gatherer, swaps both to a fresh registry that holds the default collector, calls `Register()` twice, asserts `go_sched_latencies_seconds`, and restores both with `t.Cleanup`.

Verification workflow (`go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m`) runs in bin-common-handler and in every one of the 35 services (36 modules). In bin-common-handler the new package is also run with `go test -race -count=2 -shuffle=on ./pkg/runtimemetrics/` (the concurrent-call test is meaningful under `-race`).

Test selection: because many service tests call `initProm`/`run` on the real default registry (for example tts, tag, transcribe, number, pipecat, agent, campaign, queue, rag, schedule, talk, timeline, flow, hook) and 13 swap `DefaultRegisterer`/`DefaultGatherer` (email, sentinel, message, hook, registrar, transfer, storage, route, webhook, conference, direct, conversation, outdial; including the comma assignment form), the selection is not narrowed: `go test -count=2 -shuffle=on ./...` is run in all 35 services and the result per service is kept as evidence. If a test fails, the same command is rerun on a scratch copy of origin/main (git worktree of origin/main in the scratch directory, not the implementation worktree) to separate an existing order or global-state failure from one caused by this change; only a failure that is absent on origin/main is a defect of this change. `-control` test packages are included by `./...` and are not changed. bin-api-manager has no unit test that reaches `initProm` (its `internal/config` tests cover bootstrap only), so for bin-api and the other uncovered call sites the static check below is the evidence of placement.

Static check (scratch script, output kept as evidence, not committed). Over the 35 `bin-*` call sites it asserts: (1) exactly one `runtimemetrics.Register()` per file; (2) for every file it appears immediately before the `http.Handle(<endpoint>, promhttp.Handler())` line (no statement in between except comments), and that line comes before the `ListenAndServe` of the same function; (3) where a metrics guard exists, the call is after the guard's `return`. A metrics guard is an `if` in the same function as `promhttp.Handler()` whose condition compares the Prometheus endpoint or listen address (`endpoint`, `listen`, `PrometheusEndpoint`, `PrometheusListenAddress`) with `""` and whose body returns; the script restricts to that function, so unrelated `== ""` checks (pipecat, rag, api `data == ""`) are not matched. The script prints the set of services with a guard, expected to be exactly: ai, billing, email, flow, message, timeline, transcribe, transfer, tts, webhook, so a difference is visible; (4) the 3 `voip-*` proxies are not changed.

Real run: build `bin-tag-manager` (its `initProm` runs before the DB and RabbitMQ connections), start it with fake environment values that point at nothing, and poll `curl :2112/metrics` every 100 ms for up to 5 s, because the process exits after the connection fails. The evidence is the curl output filtered for the 12 names plus `go_goroutines`, with the series count. If the process exits before the first successful curl, a scratch harness that calls the service's own `initProm` through a test in the service package is used and the evidence says so.

Docs: add the package to the table in `bin-common-handler/CLAUDE.md` and to `bin-common-handler/docs/architecture.md`. No RST update (no user-visible API).

After deploy (not part of this PR): the growth of the scraped series count is expected to be about 57 per scraped service instance.
