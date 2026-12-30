# voip-kamailio-proxy

Service class: **A+sub** - standalone Go RPC service. Exposes provider health check and diagnostic endpoints (SIP OPTIONS, INVITE probe, allow list lookup) over RabbitMQ. It sends no SIP itself: Kamailio sends it, through its probe API.

The `+sub` is a filesystem heuristic in `docs/reference/service-taxonomy-gen.sh` (a `voip-*` name with a `pkg/listenhandler/`), not a fact about this service: it has no embedded native daemon and is not deployed alongside one. The label is kept so this file agrees with the generated `docs/reference/service-taxonomy.md`; reconciling the two is VOIP-1488.

> Cross-cutting rules (verification workflow, branch/commit format, worktree usage, Alembic, RST sync) live in the root [CLAUDE.md](../CLAUDE.md).

## Detailed documentation

- [docs/architecture.md](docs/architecture.md) — component overview, layer responsibilities, request routing
- [docs/domain.md](docs/domain.md) — domain entities, key business rules
- [docs/dependencies.md](docs/dependencies.md) — monorepo and external dependencies
- [docs/probe-rpc.md](docs/probe-rpc.md) — the RPC contract (paths, inputs, outputs, errors, result codes, time budgets)
- [docs/operations.md](docs/operations.md) — failure modes, debugging guide, configuration, Prometheus metrics
- [docs/subsystems.md](docs/subsystems.md) — relationship to the Kamailio daemon (client of its probe API), deployment notes
- [komodo/README.md](komodo/README.md) — how the service is deployed: stack definition, queue contract, environment variables, post-deploy verification

## Common commands

```bash
# Build
go build -o bin/kamailio-proxy ./cmd/kamailio-proxy

# Test
go test ./...

# Full verification (required before every commit)
go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m
```

## Key implementation facts

- Entry point: `cmd/kamailio-proxy/main.go`; configuration in `cmd/kamailio-proxy/init.go`
- Instance identity: MAC address of `--interface_name` (default `eth0`); names a volatile queue `voip.kamailio.<mac>.request` that is declared and consumed but never addressed. The real route is the shared permanent queue `voip.kamailio.request`
- RPC endpoints (all `POST`): `/v1/providers/health`, `/v1/providers/options-diagnose`, `/v1/providers/invite-probe`, `/v1/providers/pstn-allowed`; contract in `docs/probe-rpc.md`
- Probe logic: `pkg/siphandler/probe.go` (client of Kamailio's probe API) and `pkg/siphandler/result.go` (`Classify`). `Prober.Health` never returns a Go error
- 401, 403, 407 and 500-599 = unhealthy; no answer = unhealthy `no-response`; unresolvable name = unhealthy `dns-failure`; every other response = healthy; a probe that could not run = `unknown`/`check-failed`
- No direct UDP fallback: without a valid `KAMAILIO_PROBE_URL` and `KAMAILIO_PROBE_TOKEN` health is `unknown` and the diagnostic RPCs answer 503
- Logs never hold destination numbers, SDP or the token (a health check logs the hostname at debug level)
- No Redis, no database, no Kubernetes annotations — RabbitMQ in, HTTP to Kamailio out
- SIP timeout configurable via `SIP_TIMEOUT` env var (Go duration string, default `5s`, clamped 1s..5s)
- Logging: `sirupsen/logrus` + `joonix` formatter, debug level by default

## Adding a new RPC endpoint

1. Define request/response structs in `pkg/listenhandler/request/`
2. Add regex pattern in `pkg/listenhandler/main.go`
3. Implement handler method on `listenHandler`
4. Add case to `processRequest()` switch
5. Write tests alongside the handler file
