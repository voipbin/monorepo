# VOIP-1831 PR 2: move the Poppy callers to bin-poppy-manager

Design: [split design](2026-12-24-poppy-manager-split-design.md), section 3.

## 1. Analysis (base: origin/main after PR 1)

- Callers of the old `WebchatV1Poppy*` methods outside tests: `bin-api-manager/pkg/servicehandler` (7 files) and
  `bin-conversation-manager/pkg/poppyhandler/authorization.go`. No other module and no other active repository calls
  them.
- Importers of the old Poppy models outside bin-webchat-manager and bin-common-handler: api-manager (servicehandler,
  server, poppyintegration) and conversation-manager (`poppyhandler`).
- The new models are identical copies, the new RPC methods send the same method, URI and body on another queue, and
  the new service answers with the same error statuses, reasons and messages. api-manager branches on the status and the reason,
  never on the error domain, and the domain is not part of an external response.
- The only places of the published API specification that name webchat-manager as the owner of Poppy are the schema
  component names `WebchatManagerPoppy*` and, in their `x-enum-varnames`, six constant names with the same prefix. The path descriptions under `openapi/paths/poppies` do not name a service,
  although section 3 of the design speaks of path descriptions.

## 2. Design

- api-manager and conversation-manager call `PoppyV1Poppy<name>` for every `WebchatV1Poppy<name>` they call, and import the
  models of bin-poppy-manager (aliases `pmpoppy`, `pmsignin`). No behavior change.
- The `ServiceHandler` methods `WebchatPoppy*` and the files `webchat_poppy*.go` of api-manager keep their names: they
  are internal to api-manager and renaming them is not part of moving the callers.
- OpenAPI: the schema components and `x-enum-varnames` entries `WebchatManagerPoppy*` become `PoppyManagerPoppy*`
  (schema prefix = owning service).
  Paths, fields, types, enum values and descriptions stay, so requests and responses do not change. Generated code and
  the ReDoc bundle are regenerated.
- bin-webchat-manager and the old methods of bin-common-handler are not touched.
- Service documents that name webchat-manager as the owner of Poppy are updated.
- `.circleci` is not changed: the path filter of the sign-in test stays (the comparison tests remain). Two texts there
  still name webchat-manager; changing them is outside the approved `.circleci` scope.

### Deployment order

The merge deploys api-manager and conversation-manager in no fixed order. Each redeploy has the short interruption
every redeploy of these services has today. bin-poppy-manager must not be redeployed by this change: its replicas are
recreated together, calls to its queue would time out meanwhile and the circuit breaker of a caller could stay open
for longer than that. So this pull request changes no file below `bin-poppy-manager` or `bin-common-handler`; the two
statements in the documents of bin-poppy-manager that become outdated are corrected by PR 3, which changes and deploys
that service anyway. Every mix of old and new callers works:

- bin-poppy-manager is deployed since PR 1; bin-webchat-manager keeps serving the old queue.
- Both services work on the same tables and the same Redis keys, so a write through one is read through the other:
  configurations (documents, management API), signing keys, grants, codes and refresh tokens (sign-in).
- conversation-manager only reads one configuration (`PoppyGet`) when it records a request for authorization.
- A rollback is a revert, without a data step.

At merge time the running instances of bin-poppy-manager have to consume `bin-manager.poppy-manager.request` and to
have passed the signing key check (design section 2.4).

### Published names

The rename changes type names of clients that are generated from the specification, not the data on the wire. The pull
request body says so.

## 3. Implementation plan

1. api-manager: imports, calls, comments and log texts in `pkg/servicehandler` and `server`; errors built by test
   mocks carry the domain `poppy-manager`; regenerate the mock.
2. conversation-manager: the same in `pkg/poppyhandler`; `go mod tidy` (bin-poppy-manager becomes a direct
   requirement).
3. `pkg/poppyintegration`: the scenarios and the setup of `harness_test.go` run once, against the new storage service
   on the new queue with `PoppyV1*` (design section 5.2). `onlyOnce` and the loop of `TestMain` are removed, so that
   the tests that compare the two services can not be skipped. They stay, including the comparison of all RPC operations through the old
   and new client methods. The shared storage tests (`shared_test.go`) keep creating their data with the old service
   (`WebchatV1*`, a helper of their own), because what they prove is that the new service reads and continues what
   the old one wrote.
4. Error parity test: the comparison records status, reason, HTTP status and message of every failing operation, and
   the script gets failing operations for the refusals a customer or an agent can cause (invalid configuration input,
   unknown domain, unknown scope, bad code and token, unknown user code, pending device code, sign-in off, unknown
   configuration).
5. OpenAPI schema names, then `go generate` in bin-openapi-manager and bin-api-manager.
   - `openapi.json` is built with the version CI uses, `npx @redocly/cli@2.76.0` (the generator only warns when it is
     skipped or fails). `api.html` is not compared by CI and is served to users: it is built with a current CLI, as
     before (2.98.0 here), so that the ReDoc viewer does not go back to an older version.
   - "Only the names differ": with the new prefix replaced back by the old one, the two generated Go files have the
     same sorted lines apart from alignment white space, and `openapi.json` and `api.html` are byte identical.
6. Documents: api-manager `docs/architecture.md`, `docs/routing.md`; the local dependency table of
   `bin-conversation-manager/docs/dependencies.md` gets bin-poppy-manager.

The whole api-manager test run is meaningful after step 3 only. The expected failing operations of the comparison test
grow with step 4; identifiers and times in compared messages are normalized.

Verify:
- the full verification workflow in bin-api-manager, bin-conversation-manager and bin-openapi-manager;
- `golangci-lint run -c ../.golangci-errorlint.yml --new-from-merge-base=origin/main` in the same modules;
- `go clean -testcache && go test -race -count=1 -v ./pkg/poppyintegration/` (the CI job), every comparison test PASS
  and none SKIP;
- `git grep WebchatV1Poppy -- ':!*docs/plans/*'` finds only bin-common-handler, the comparison tests,
  bin-webchat-manager and the one sentence of `bin-poppy-manager/docs/dependencies.md` that PR 3 corrects;
- `git grep WebchatManagerPoppy -- ':!*docs/plans/*'` finds nothing;
- an import of the old Poppy packages is left in api-manager and conversation-manager only in `poppyintegration`;
- `git diff --name-only origin/main...HEAD` shows nothing below `bin-poppy-manager`, `bin-common-handler` or
  `bin-webchat-manager`;
- after the commit, the root `scripts/check-*.sh` gates.

The pull request body lists the merge condition of section 2 and the changed type names.
