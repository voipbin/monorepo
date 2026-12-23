# ETC-195: Poppy sign-in integration test in CI

## 1. Problem

The Poppy sign-in spans two services: bin-api-manager (pages, token, revocation and
conversation routes) and bin-webchat-manager (grants, codes, refresh tokens, signing
keys). Each side is tested against a mock of the other, so a change can break the
sign-in while both test suites stay green. A pull request that changes only
bin-webchat-manager or bin-common-handler does not run the bin-api-manager tests.

Goal: such a break fails CI before merge. No production code changes.

## 2. Test design

A test-only package, `bin-api-manager/pkg/poppyintegration`, joins the real code of
both services in one process.

```
HTTP (gin ServeHTTP, no socket)
  -> server.PoppyPublicServer  (sign-in pages, device_authorization, token, revoke, jwks)
  -> servicehandler            (NewServiceHandler, exported methods only)
  -> requesthandler            (real RPC client)
  -> in-memory sock handler    (JSON copy of request and response)
  -> webchat listenhandler     -> poppyhandler, signinhandler, keyhandler
                               -> dbhandler (sqlite), cachehandler (miniredis)
```

Only these are not real:

| Replaced | With | Why |
|---|---|---|
| message broker | in-memory `sockhandler.SockHandler` | no RabbitMQ |
| message-manager queue | capture of the redacted send, answers 200 | no text message is sent; the test reads the code |
| any other queue | recorded, fails the test | no hidden dependency |
| domain check fetch | webchat mock that answers "verified" | no network |
| agent documents | records seeded in the api-manager cache, local ES256 key | no network; signatures are verified for real |
| MySQL, Redis | sqlite with the service test schema, miniredis | no servers |
| storage client | `STORAGE_EMULATOR_HOST` | no credentials; never called |
| rate limit middleware of the routes | pass-through | it belongs to the daemon setup, not to the sign-in |

The agent client id is on `localhost`: if the cache ever missed, the address guard of
the production HTTP client refuses the connection, so no request leaves the process.

Management operations (key rotation, grants revoke) use the exported ServiceHandler
methods with a customer admin identity.

Setup: the configuration (poppy, sign-in settings, scopes, source number, domain check)
is created with the real webchat poppyhandler, which also creates the signing key. It
does not go through the management API, whose number ownership check would need a fake
number-manager and is covered by its own tests.

The sock handler gets the webchat consumer callback from `listenhandler.Run`, which
registers it in a goroutine; the test waits for it on a channel.

## 3. Scenarios

"Accepted" means: `PoppyConversationAccess`, called with a signed Poppy-Session header,
delegation and the access token, returns a non-nil sign-in with the expected phone
number, scopes and grant id. (Without that check a request that ignores the token would
pass.) "Refused" means the error code `invalid_token`; for the token endpoint it means
`invalid_grant`.

| Scenario | Checks |
|---|---|
| Direct sign-in | authorize, phone, code (sent from the configured number), approve, code exchange with PKCE; access token accepted, its key id is in the key set; a second use of the authorization code is refused and ends the sign-in |
| Wrong inputs | wrong text code keeps the code page and yields no authorization code, the right code then works; wrong PKCE verifier and wrong redirect_uri are `invalid_grant`, then the same authorization code is exchanged with the right values |
| Device decline | a declined request polls as `access_denied` |
| Device sign-in | device_authorization; `authorization_pending` before approval; user code, review, phone; a wrong text code approves nothing; right code; tokens after the advertised interval |
| Refresh | new tokens; a narrowed scope is returned and signed; the refresh token of another agent is `invalid_grant`; a repeat of R1 before R2 is used returns R2 again (lost answer); R1 -> R2 -> R3, then R1 is refused, R3 too, and the access token of that grant |
| Revocation | two grants A and B; revoke A: refresh and access token of A refused, B still accepted and refreshes |
| Key rotation | key set holds old and new key id; old access token accepted; a new token uses the new key id and is accepted. After `revoke_previous`: key set holds only the newest id, older tokens refused, a token of the newest key accepted, refresh works |
| Sign out everyone | token accepted before; after grants revoke, refresh and access token refused |

Every refusal of a token is preceded by a positive control with the same token.

## 4. Isolation

- The RPC client registers metrics once per process: one client, one sock handler; each
  test swaps the backend behind it (`-count=N` safe).
- Each test has its own sqlite database name and its own two miniredis instances.
- Tests do not run in parallel.
- One real wait of the device poll interval (5 s).

## 5. CI

A verify-only workflow `poppy-sign-in-test` with one job of the same name runs
`go test -race ./pkg/poppyintegration/` on the default resource class (the race build
of the API packages is heavy). It follows the existing single-job workflow
`service-migration-collation`: no context, no build, no push, no deploy, no filter.

Path mapping to `run-poppy-sign-in-test`:

- `bin-webchat-manager/.*`
- `bin-common-handler/.*` (the RPC client lives there)
- `bin-conversation-manager/models/poppy/.*` (the owner check of the conversation access)
- `.circleci/config_work.yml`

A change in bin-api-manager runs the test through the existing `go test ./...` of its
own workflow. That workflow is not changed.

## 6. Limits

- The request and response structs are shared by both services, so a renamed JSON tag
  changes both sides and is not a mismatch. For the fields the scenarios use, the test catches a
  side that stops sending, swaps or ignores one. It does not cover two different versions running together.
- The HTTP fetch of agent documents and the real domain check are covered by their own
  package tests.
- MySQL specific behavior is not covered: the database is sqlite with the hand-written
  test schema of bin-webchat-manager, so a mismatch between that schema and the
  migrations is not caught.
- The test browser does not enforce cookie attributes or the content security policy of
  the pages; the server package tests check them.

## 7. Affected files and impact

- `bin-api-manager/pkg/poppyintegration/*_test.go` (new)
- `bin-api-manager/go.mod`, `go.sum` (test dependency: go-sqlite3)
- `.circleci/config.yml`, `.circleci/config_work.yml`

No runtime behavior changes. Because `go.mod` of bin-api-manager changes, the merge
rebuilds and redeploys bin-api-manager once.

## 8. Verification criteria

1. All scenarios pass, repeated (`-count=20`) and with `-race`.
2. Each of these mutations in a scratch copy fails the test:
   - revocation ignored;
   - reuse of a rotated refresh token allowed;
   - text code comparison skipped;
   - PKCE verifier check skipped;
   - `revoke_previous` keeps the old keys;
   - grants revoke does nothing;
   - access token accepted without reading its grant;
   - a pending device code gets tokens;
   - RPC field broken on the client side only (`revoke_previous` or `code_verifier` not
     sent).
3. `check-auto-deploy-config.rb` and the `.circleci/tests` bats suites pass.
4. The new workflow runs and passes in the pipeline of the pull request.
