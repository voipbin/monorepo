# bin-common-handler

Shared Go library used by every Go service in the monorepo except `bin-openapi-manager` and `bin-trigger-sender`. Provides inter-service RPC, event publishing, RabbitMQ transport, circuit breaking, DB helpers, and shared identity types. **Not a deployable service** — no `cmd/`, no listen queue, no subscriptions.

> Cross-cutting rules (verification workflow, branch/commit format, worktrees, Alembic, RST sync) live in the root [CLAUDE.md](../CLAUDE.md). This file covers only what is specific to `bin-common-handler`.

## CRITICAL: Admission rule

**A package may only live in `bin-common-handler` if it is used by 3 or more services.**

- Single-consumer or dual-consumer packages belong in the consuming service(s).
- If a package's usage later grows to 3+ services, it can be promoted here.
- Internal plumbing packages (`rabbitmqhandler`, wrapped by `sockhandler`) are exempt.

**Why:** Every change here triggers verification across all consumer services. Keep the library lean.

## Package layout

| Package | Role |
|---------|------|
| `models/identity` | Common `Identity` struct (ID, CustomerID) embedded in all resources |
| `models/sock` | Wire types: `sock.Request`, `sock.Response`, `sock.Event` |
| `models/outline` | Canonical service names and queue name constants |
| `models/eventtopic` | Routing-key schema and binding-pattern builders of the global topic exchange `bin-manager.event` (internal plumbing of `notifyhandler`, admission-rule exempt) |
| `models/address` | Address-related models |
| `models/service` | Service definition types |
| `pkg/requesthandler` | Typed inter-service RPC client; all calls go through `sendRequest()` |
| `pkg/netguard` | Keeps connections to customer-supplied destinations on public addresses (HTTP client, dialer hook, resolver and URL checks) |
| `pkg/notifyhandler` | Event publishing (`PublishEvent`) and webhook requests to bin-webhook-manager (`PublishWebhook`) |
| `pkg/sockhandler` | Abstract message-broker interface (backed by RabbitMQ) |
| `pkg/rabbitmqhandler` | Low-level RabbitMQ connection/channel management (internal) |
| `pkg/circuitbreakerhandler` | Per-target CB; 5 failures → 30s open; integrated into every RPC |
| `pkg/cachehelper` | Stateless Redis cache helpers (`GetSerialize`, `SetSerialize` with a TTL argument, `DelSerialize`, `Ping`). Standard library only: the client is passed as the smallest interface a function needs and the command result types are type parameters, so a go-redis v8 or v9 `*redis.Client` fits and this module has no go-redis dependency. Errors of the client are returned unwrapped. Used by the `pkg/cachehandler` of the services |
| `pkg/listenerror` | `Response(err, notFound, opts...)`: the shared `errorResponse` of a `listenhandler` (typed error, service not found error 404, optional `WithStatusFor` and `WithJSONBody`, otherwise 500) |
| `pkg/controlcli` | Helpers of the admin CLIs (`cmd/*-control`): `ResolveUUID(value, label)`, `ResolveString(value, label)` (a required flag value passed as a string, so no flag library dependency), `PrintJSON(v)` and `PrintJSONTo(w, v)` (JSON indented by two spaces and a newline). Used by the control CLI of 31 services |
| `pkg/logtest` | Test helper that captures the standard logrus logger (`New(t)`, `AssertAbsent`, `AssertField`, `Count`, `HasLevel`, ...) to prove that a code path does not log a given text. Imports `testing`; use it from `_test.go` files only. Used by ai, api, billing, contact, customer, message, pipecat, timeline, transcribe, tts and webhook |
| `pkg/databasehandler` | SQL helpers: `PrepareFields`, `GetDBFields`, `ScanRow`; `Connect` (database/sql default pool) and opt-in `ConnectWithPool(dsn, PoolConfig)` |
| `pkg/migrationhandler` | Startup schema migrations for services that own their tables: `Run`, `Migrator`, `NewMigrateCommand` (recovery command) and `migrationcheck.Check` (structure check of the migration files). Public API is frozen: additions only; a behavior change needs the two engine run of `scripts/verify-service-migrations.sh` (see [docs/workflows/service-owned-migrations.md](../docs/workflows/service-owned-migrations.md)) |
| `pkg/secretcrypto` | AES-256-GCM envelope for secrets stored at rest (used by bin-ai-manager and bin-poppy-manager): versioned master key list, no associated data, adapters for the older ciphertext layouts. Errors never hold a key or a plaintext |
| `pkg/envsecret` | `Lookup(name)` of a platform secret variable: trimmed value and state (`Unset`, `Set`, `Placeholder`). A value that starts with `[[` is an unresolved deployment placeholder and counts as not configured. Used by ai, billing, email, message, number, poppy, transcribe and tts |
| `pkg/runtimemetrics` | `Register()` replaces the default Go collector of the default Prometheus registry with one that also exports the scheduler metrics (`go_sched_latencies_seconds`, `go_sched_pauses_*`, `go_sched_goroutines_*`). Call it once in the metrics initialization of a service, after any "metrics disabled" early return and right before `http.Handle(endpoint, promhttp.Handler())`. Used by every `bin-*-manager` that serves `/metrics` |
| `pkg/utilhandler` | UUID, hashing, timestamp, email validation, URL utilities |

## Key rules

- **`requesthandler` is the only correct RPC path.** All service-to-service calls must go through it. Bypassing it loses circuit breaker protection.
- **Do not import `rabbitmqhandler` in consumers.** Use `sockhandler` instead.
- **Do not register metrics with the same names that `requesthandler` already registers.** `prometheus.MustRegister` panics on duplicates.
- **In tests, call `requesthandler.NewRequestHandler` at most once per process** (or use `NewMockRequestHandler`). A second call with the same service name panics on duplicate metric registration, including repeated runs with `go test -count=N` when the call is inside a test function. See [docs/workflows/common-gotchas.md](../docs/workflows/common-gotchas.md).
- **UUID fields need `,uuid` db tag; JSON fields need `,json` db tag** on models.
- **Use `models/outline` queue name constants** — no hardcoded queue strings in consumer services.

## When changing a public API

1. Build `bin-common-handler` itself: `go build ./...`
2. Build every consumer (run CI, or manually: `go build ./...` in each `bin-*-manager`)
3. Use AST-aware tooling for bulk renames (`gopls rename`), not plain `sed`
4. Run the full verification workflow in each affected service before committing

See [docs/workflows/common-gotchas.md](../docs/workflows/common-gotchas.md) for the shared-library update gotcha.

## Common commands

```bash
go test ./...
go generate ./...
golangci-lint run -v --timeout 5m

# Single package test
go test ./pkg/utilhandler/...
```

## Further reading

- [docs/architecture.md](docs/architecture.md) — full package descriptions and metrics
- [docs/usage.md](docs/usage.md) — import patterns and common usage examples
- [docs/patterns/circuit-breaker.md](../docs/patterns/circuit-breaker.md)
- [docs/patterns/per-pod-queues.md](../docs/patterns/per-pod-queues.md)
