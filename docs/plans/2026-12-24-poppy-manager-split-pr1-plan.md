# VOIP-1831 PR 1: implementation plan

Design: `2026-12-24-poppy-manager-split-design.md`. No behavior change in existing services; no migration.

## 1. `bin-poppy-manager`

Copied from `bin-webchat-manager` with the import paths changed. Differences are listed; everything else is identical.

| Path | Difference |
|------|------------|
| `models/poppy`, `models/signin` | none |
| `pkg/poppyhandler`, `pkg/signinhandler` | error domain `poppy-manager`, metrics namespace `poppy_manager` |
| `pkg/domaincheckhandler` | none |
| `pkg/keyhandler` | new `Check(ctx) (checked int, failed int, err error)`: lists all keys, decrypts and parses each private key; no key material in logs or errors; `ErrNotUsable` without encryption keys |
| `pkg/dbhandler` | only the Poppy, signing key and sign-in methods; `ErrNotFound`, `IsErrDuplicate` |
| `pkg/cachehandler` | only `Connect`, `PoppyGet`, `PoppySet`; keys unchanged (`webchat:poppy:<id>`) |
| `pkg/listenhandler` | only the Poppy routes and request models; consumer name `poppy-manager`; metrics namespace `poppy_manager`; request bodies are never logged |
| `internal/config` | same settings as webchat-manager |
| `cmd/poppy-manager` | no migration run; starts the domain check job, the cleanup job, and one signing key check in a goroutine that logs `checked`/`failed` |
| `cmd/poppy-control` | only `poppy-key reencrypt` (no `migrate` before PR 3) |
| `scripts/database_scripts_test` | `poppies.sql`, `poppy_sign_in.sql` |

Also: tests of the copied packages (copied and adapted; new tests for `Check` and the startup log), `Dockerfile`,
`komodo/docker-compose.yml` (no stack level environment file, like webchat-manager; no `k8s/`, which is not a
deployment path), `.gitignore`, `README.md`, `CLAUDE.md`, `docs/{architecture,domain,
operations,dependencies}.md`, `go.mod` (with its own `replace` of `monorepo/bin-webchat-manager`, which
`bin-common-handler` imports), `go.sum`.

`//nolint:gocyclo` with a reason on the copied functions that exceed the limit of the new-line lint configuration,
instead of restructuring them (the two copies have to stay the same).

## 2. `bin-common-handler`

- `models/outline`: `ServiceNamePoppyManager`, `QueueNamePoppyRequest`, entry in `QueueNameRequestAll` and its test.
- `pkg/requesthandler`: `sendRequestPoppy`; `poppy.go` and `poppy_signin.go` with `PoppyV1*` (24 methods: one per
  `WebchatV1Poppy*`, same method, URI, body, timeout); interface and regenerated mock; resource label `poppy/...`.
- Tests: copies of the two webchat Poppy test files for the new methods, and a table test that calls both methods of
  each pair with the same arguments and compares queue (must differ), method, URI, data type, data, delay and timeout
  (context deadline), and that fails
  when a `WebchatV1Poppy*` method has no `PoppyV1*` pair.

## 3. Module files

Every `go.mod` with `replace monorepo/bin-common-handler` gets `replace` (and `require` after tidy) of
`monorepo/bin-poppy-manager`; `go mod tidy` in each.

## 4. CircleCI

- `config.yml`: `bin-poppy-manager/.*` sets `run-bin-poppy-manager` and `run-poppy-sign-in-test`.
- `config_work.yml`: parameter, workflow (test, test-auto, build, deploy; the shape of `bin-push-manager`) and the
  three jobs. No other workflow changes.
- `auto-deploy-services.txt`: `bin-poppy-manager`.

## 5. Tests in `bin-api-manager/pkg/poppyintegration`

- `harness_test.go`: a storage backend (webchat or poppy) builds the handlers, the listen handler and the schema;
  `TestMain` runs the scenarios once per backend and prints the backend name. The bus delivers the webchat request
  queue to the current backend.
- `contract_test.go`: both storage services side by side on two databases, with the bus routing the webchat queue to
  the webchat listen handler and the poppy queue to the poppy listen handler; each of the 24 operations through
  `PoppyV1*` and `WebchatV1Poppy*`, comparing error status and reason and the shape of the response (JSON with ids,
  times, codes and tokens normalized).
- `shared_test.go`: key created by webchat signs through poppy and verifies with the webchat public key; byte-identical
  documents; compose environment parity; sqlite schema parity; both jobs' passes on one database.

## 6. Repository documents

`README.md` service table, the two service counts of `CLAUDE.md`, `docs/architecture/service-dependency-graph.md`,
`docs/reference/rabbitmq-queues-reference.md`, `docs/reference/service-taxonomy.md`,
`monitoring/grafana/dashboards/poppy-manager.json`.

## 7. Verification

In every changed module, also the ones where only the module files change: `go mod tidy && go mod vendor && go
generate ./... && go test ./... && golangci-lint run -v --timeout 5m` after `go clean -testcache`, plus `golangci-lint
run -c ../.golangci-errorlint.yml --new-from-merge-base=origin/main`. `scripts/check-*.sh`,
`check-auto-deploy-config.rb` (the check scripts read committed changes, so they run after the commit), `go test -race
-count=1 ./pkg/poppyintegration/`, the `.circleci/tests` bats suites, `docker build` of the new Dockerfile. In modules where only the module files change, nothing but `go.mod` and
`go.sum` is committed.
