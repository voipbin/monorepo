# ETC-195: implementation plan

Design: `2026-12-23-ETC-195-poppy-sign-in-integration-test-design.md`.

## Files

`bin-api-manager/pkg/poppyintegration/` (package `poppyintegration`, test files only):

| File | Content |
|---|---|
| `harness_test.go` | the bus (`sockhandler.SockHandler`), the RPC client created once, the fixture: sqlite schema, two miniredis, webchat handlers, listen handler, api service handler, gin router, poppy setup |
| `agent_test.go` | the personal agent: ES256 key, seeded agent record and client document, client assertion, delegation and Poppy-Session JWT, token/revoke/device/jwks calls |
| `browser_test.go` | the user: cookie, page requests, form submit, reading flow id, csrf, screen, field error and return link from the HTML |
| `signin_test.go` | the scenarios |

Also: `bin-api-manager/go.mod` and `go.sum` (`go mod tidy`), `.circleci/config.yml`,
`.circleci/config_work.yml`.

## Harness

- `bus` embeds `sockhandler.SockHandler` (unused methods panic) and implements
  `QueueCreate`, `ConsumeRPC` (sends the callback to a channel) and `RequestPublish`.
  `RequestPublish` marshals and unmarshals request and response, routes the webchat queue
  to the callback, the message queue to the text message capture
  (`POST /v1/messages/redacted` only), and records every other request as unexpected.
  Cleanup fails the test when anything unexpected was recorded. The capture decodes the
  message body into a local struct: the transport DTOs of message-manager are not imported.
- Setup: `secretcrypto.New` with a fixed test key for the key handler (without it no
  signing key can be made), then poppyhandler Create, Update (sign-in on, source number,
  scopes) and DomainCheck.
- Agent seeding: the client document is cached under `hex(sha256(clientID))`; the agent
  record has `FetchedAt` and `RefreshedAt` set to now.
- `requesthandler.NewRequestHandler(theBus, ServiceNameAPIManager)` in a `sync.Once`.
- sqlite: `file:<uuid>?mode=memory&cache=shared`, one connection, closed in cleanup;
  schema from `../../../bin-webchat-manager/scripts/database_scripts_test`.
- `gin.TestMode`, `RegisterRoutes` and `RegisterSignInRoutes` with a pass-through limit.
- Every login uses its own phone number (the resend limit is per number).

## Tests

Each scenario of the design is one `Test_` function with its own fixture, except that
wrong inputs are asserted inside the Direct and Device flows they belong to. A shared
helper `signInDirect(phone)` runs the Direct flow and returns the tokens.

The Device test submits a wrong code, polls (`authorization_pending`), submits the right
code, waits the advertised interval and asks for tokens.

## CI

`config.yml` mapping:

```
bin-webchat-manager/.*                      run-poppy-sign-in-test true
bin-common-handler/.*                       run-poppy-sign-in-test true
bin-conversation-manager/models/poppy/.*    run-poppy-sign-in-test true
\.circleci/config_work\.yml                 run-poppy-sign-in-test true
```

`config_work.yml`: parameter `run-poppy-sign-in-test` (boolean, false), workflow
`poppy-sign-in-test` with job `poppy-sign-in-test`; job on `cimg/go:1.27.1`:
`checkout`, `go mod download` and `go test -race -count=1 -v ./pkg/poppyintegration/`
in `bin-api-manager`.

A second line for the same pattern is how the path filtering maps one path to two
parameters (the file already does it for `config_work.yml`). The new lines go above the
`bin-*` service lines: the config check keeps the last parameter of a pattern, and it must
keep seeing `run-bin-<service>` there.

## Steps and checks

1. Harness, agent, browser, scenarios. Check: `go test ./pkg/poppyintegration/`.
2. `go test -race`, `-count=20`.
3. Mutations of the design, in a scratch copy.
4. CI config. Check: `check-auto-deploy-config.rb`, `bats .circleci/tests`, local
   expansion of the mapping.
5. Service verification, then the repository check scripts after commit (they read the diff): `go mod tidy`, `go mod vendor`, `go generate`, `go test ./...`,
   `golangci-lint run`.
