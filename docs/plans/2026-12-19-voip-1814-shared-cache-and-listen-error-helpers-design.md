# Shared cache serialization helpers and listenhandler error response

## 1. Problem

Two blocks of code are copied into many `bin-*` services and have drifted only in comments and blank lines.

A. `pkg/cachehandler`: `getSerialize`, `setSerialize`, `delSerialize` and `Connect` (Ping). Measured on origin/main by AST hash of the function bodies:

| Function | Services | Variants |
|---|---|---|
| getSerialize | 28 | 1 |
| setSerialize | 28 | 4: fixed 24h (25), duration argument (conference), constant 24h (contact), delegate to `setSerializeWithExpiration` (registrar) |
| setSerializeWithExpiration | registrar | 1 |
| delSerialize | 6 | 2 (`.Err()` form in flow, schedule, storage; `.Result()` form in message, number, transcribe) |
| Connect | 28 | 1 (interpret and sentinel have their own, sentinel wraps the error) |

All 30 cache handlers hold `Cache *redis.Client`. go-redis is v8 in 24 modules and v9 in email, flow, pipecat, schedule, storage, tts.

B. `pkg/listenhandler.errorResponse`: 32 services, mapping an error to a `sock.Response` (typed `*cerrors.VoipbinError` through `cerrors.ToResponse`, the service `dbhandler.ErrNotFound` to 404, anything else 500). Variants: billing (falls through to the not found check when `ToResponse` fails), number (extra `provider.ErrInvalidArgument` to 400), talk (its `simpleResponse` carries `DataType: application/json` and `Data: {}`), interpret and push (log wording).

## 2. Decisions

### 2.1 No new third party dependency in bin-common-handler

`bin-common-handler/go.mod` has no go-redis. Adding it (v8 and v9) would change `go.mod`/`go.sum` of all 38 modules that replace bin-common-handler, including the ones that are not migrated, and would widen the deploy set.

Instead the helpers are generic over the command result types, so the package imports only the standard library. Verified with a scratch module that a `*redis.Client` of v8 and of v9 both satisfy the generic interface and that the type arguments are inferred at the call site (re-verified for the per function form in the implementation).

```go
package cachehelper

type StringResult interface{ Result() (string, error) }
type ErrResult interface{ Err() error }

// each function takes the smallest interface it needs, with one type argument
func GetSerialize[G StringResult](ctx context.Context, c interface {
	Get(ctx context.Context, key string) G
}, key string, data interface{}) error

func SetSerialize[S ErrResult](ctx context.Context, c interface {
	Set(ctx context.Context, key string, value interface{}, expiration time.Duration) S
}, key string, data interface{}, ttl time.Duration) error

func DelSerialize[D ErrResult](ctx context.Context, c interface {
	Del(ctx context.Context, keys ...string) D
}, key string) error

func Ping[P StringResult](ctx context.Context, c interface {
	Ping(ctx context.Context) P
}) error
```

`SetSerialize` passes the `[]byte` result of `json.Marshal` to `Set` (not a string), like the copies. The service `Connect` wrapper calls `cachehelper.Ping(context.Background(), h.Cache)` and returns the error unwrapped.

Consequences:

- Client creation (`redis.NewClient(&redis.Options{...})`) stays in each service. It needs the go-redis option type, which is the dependency that is being avoided. The value moved out of it is small (one call), so it is reported, not forced.
- `redis.Nil` is returned by the client and passed through unchanged (`GetSerialize` returns the client error as is, no wrapping), so each module keeps the `redis.Nil` of its own go-redis major version and every caller comparison stays valid.
- `GetSerialize` keeps `json.Unmarshal([]byte(tmp), &data)` on the interface parameter exactly like the copies. `SetSerialize` keeps `json.Marshal(data)` then `Set(..., ttl)`. Key, JSON bytes and TTL are therefore unchanged.

### 2.2 Services keep thin private wrappers

Each service keeps the private method names (`h.getSerialize`, `h.setSerialize`, `h.delSerialize`, `Connect`) as one line delegates, so the resource methods, the existing unit tests and the mocks do not change. The TTL is passed at the wrapper, which preserves the per service variants:

- fixed services: `SetSerialize(ctx, h.Cache, key, data, time.Hour*24)`
- conference: the wrapper keeps its `duration` parameter
- contact: `cacheTTL` constant
- registrar: `setSerialize` calls `setSerializeWithExpiration` as before, which delegates with its argument (3 minute callers unchanged)
- `delSerialize` uses the one shared form. The `.Err()` and `.Result()` forms are equivalent (both return only the command error).

Locker (`redsync`) and `mapMutex` fields of email, flow, pipecat, storage, tts, the schedule locker and the call `metricsHook` (`AddHook`) are in `NewHandler` and the struct, which are not touched.

### 2.3 Scope: interpret and sentinel are not migrated

They have no `getSerialize`/`setSerialize`. Only their `Connect` is similar (sentinel wraps the error with the address, which is a different message). Migrating a three line method would add a dependency edge for no removed duplication. The 28 services with get/set serialization are migrated.

### 2.4 errorResponse

New package `bin-common-handler/pkg/listenerror` (standard library, logrus, `models/errors`, `models/sock`, all already in the module):

```go
func Response(err error, notFound error, opts ...Option) *sock.Response
func WithStatusFor(target error, status int) Option   // appended after the not found check, in order
func WithJSONBody() Option                            // simple responses carry DataType application/json and Data {}
```

Order is preserved: nil error (warning log, 500), typed `VoipbinError` (`ToResponse`; on failure error log and 500), `notFound` to 404, extra mappings in argument order, then 500. A typed error whose `ToResponse` fails returns 500 (billing now matches the other 31 services; this is the single intended behavior change and is reachable only when `json.Marshal` of the typed error fails). Log only differences: interpret logs a warning for a nil error like the others, and the log wording for nil and conversion failure of push and interpret becomes the common wording (the responses are unchanged).

Each service keeps `func errorResponse(err error) *sock.Response` as a one line wrapper that binds its own `dbhandler.ErrNotFound` (each service has a separate sentinel value, so it is injected), so the 404 non test call sites and the existing tests that call `errorResponse` directly (209 lines in 32 services) are untouched:

- default: `listenerror.Response(err, dbhandler.ErrNotFound)`
- number: plus `listenerror.WithStatusFor(provider.ErrInvalidArgument, http.StatusBadRequest)`
- talk: plus `listenerror.WithJSONBody()`

The service `simpleResponse` functions stay when still used by handlers; `simpleResponse` is removed only when no non test code of the package calls it any more (section 3).

### 2.5 Package naming and admission

The names describe what the packages are: `cachehelper` is a set of stateless functions (there is no handler object to hold), and `listenerror` maps a listen side error to a response. The `*handler` suffix of the other packages names objects with state.

Both packages are used by 28 and 32 services, which satisfies the admission rule of bin-common-handler. No existing function of bin-common-handler is modified.

## 3. Detailed plan

1. Add `pkg/cachehelper` and `pkg/listenerror` with the table tests of section 4. Docs: `bin-common-handler/CLAUDE.md` package table gets two rows, and `bin-common-handler/docs/architecture.md` gets both the entries in the package tree and one `### pkg/...` section per package. Nothing else in bin-common-handler changes (`git diff --stat -- bin-common-handler` lists only new files and those two docs).
2. Conversion script (kept in scratch, not committed), Go AST based (`go/parser`, `astutil`), selection by signature, not by directory glob:
   - cache: in `*/pkg/cachehandler/*.go` (non test, non mock) methods on receiver `*handler` named `getSerialize`, `setSerialize`, `setSerializeWithExpiration`, `delSerialize`, `Connect`. In all 28 services `getSerialize`, `setSerialize`, `delSerialize` are in `handler.go` and `Connect` is in `main.go`; the script locates them by name per file and fails if a name is missing or duplicated, with the expected service count per function (getSerialize 28, setSerialize 28, setSerializeWithExpiration 1, delSerialize 6, Connect 28). interpret and sentinel are skipped by name list.
   - errorResponse: `func errorResponse(err error)` in `*/pkg/listenhandler/main.go` returning `*sock.Response` or `*commonsock.Response` (talk). `voip-kamailio-proxy/pkg/listenhandler` has a different `errorResponse(detail string)` and is not matched.
   - Expected groups are fixed numbers and any mismatch is a non zero exit, not a printout: getSerialize 28; setSerialize fixed 24h 25, conference 1, contact 1, registrar 1; setSerializeWithExpiration 1; delSerialize 6; Connect 28; errorResponse default 28 (talk included), billing 1, number 1, interpret 1, push 1 (a group is the normalized AST of the original body without comments).
   - Per function replacement bodies:
     - `getSerialize`: `return cachehelper.GetSerialize(ctx, h.Cache, key, data)`
     - `setSerialize` fixed: `return cachehelper.SetSerialize(ctx, h.Cache, key, data, time.Hour*24)`; conference keeps its `duration` parameter and passes it; contact passes `cacheTTL`; registrar `setSerialize` is unchanged (delegates) and `setSerializeWithExpiration` passes its `expiration`
     - `delSerialize`: `return cachehelper.DelSerialize(ctx, h.Cache, key)`
     - `Connect`: `return cachehelper.Ping(context.Background(), h.Cache)`
     - `errorResponse`: `return listenerror.Response(err, dbhandler.ErrNotFound)` plus `listenerror.WithStatusFor(provider.ErrInvalidArgument, http.StatusBadRequest)` for number and `listenerror.WithJSONBody()` for talk; the doc comment becomes one line.
   - Rewrite method: the byte range of the target function (doc comment included) is replaced by text splice, so comments inside the old bodies cannot move. After the conversion a check confirms that outside the replaced functions only the import block differs from the original file.
   - Imports: the script adds `cachehelper` or `listenerror` with `astutil.AddNamedImport` (talk keeps its `commonsock` alias) and decides removals after the replacement, by the selectors that remain in the file including the new bodies (an import is removed only when no selector uses it any more). Expected in practice: `encoding/json` leaves `handler.go` of the cache handlers, `time` stays because of `time.Hour*24` or the TTL parameter, and `stderrors`, `cerrors`, `logrus` leave `listenhandler/main.go` where nothing else uses them, while `dbhandler`, `provider` and `http` stay. The final answer is the compiler and `goimports -l`, not this list. Before the conversion `goimports -l` over the target files printed nothing, so `goimports -w` on the changed files only adds no formatting noise (re-checked after the conversion).
   - `simpleResponse` is removed only if it has no call in a non test file of the package (golangci-lint `unused` counts test usage as usage, so the script counts non test callers itself); otherwise it stays.
3. Order of work: (i) bin-common-handler code, tests, docs; (ii) the conversion script; (iii) the test additions (billing fall-through, contact TTL, and the `redis.Nil` miss assertions of api, contact, customer, message, queue and webhook); (iv) `git fetch origin main`, then a local work commit of all of it (a normal commit with the branch name as title and the per service list in the body; the commits are squashed to one before the PR), so that every later check compares against a committed state (`check-test-conventions` only sees committed lines); (v) mutation runs, each applied to a file, tested, and restored with `git checkout -- <file>` and then `git diff HEAD` must be empty; (vi) the full module run below on the final commit. If main moved, or a survived mutation leads to an added assertion, the branch is rebased as needed and (v) and (vi) are run again. Per changed module (bin-common-handler itself and the 33 services, union of the 28 cache services and the 32 error response services): `go mod tidy && go mod vendor && go generate ./... && go build ./... && go test ./...` and `golangci-lint run -v --timeout 5m`. The same driver runs for the other modules that replace bin-common-handler with `go mod vendor && go build ./... && go test ./...` only. If `go mod tidy` changes a `go.mod` or `go.sum`, or `go generate` changes a `mock_*.go`, the work stops and the cause is examined (a hidden dependency or an interface change is a design defect, not something to commit). The driver:
   - runs modules in parallel (bounded, for example 8 at a time), one log file and one exit code per module under the scratch directory, and prints a table of module, steps, result,
   - checks `go version` inside a module shows go1.27.1 (toolchain from the local module cache with `GOTOOLCHAIN=auto`),
   - total: 39 modules replace bin-common-handler counting bin-common-handler itself (38 others); bin-openapi-manager and bin-trigger-sender do not replace it and are not part of the run.
   - after the run: `git status --porcelain` is empty (tidy and generate changed nothing), and against the merge base (`git diff --name-status $(git merge-base HEAD origin/main) HEAD`) the list is only: added (`A`) files in bin-common-handler (code, tests) and this plan document under `docs/plans/`, modified (`M`) `pkg/cachehandler/{handler,main}.go` and `pkg/listenhandler/main.go` files and the two bin-common-handler docs, and modified `_test.go` files that only gain test functions (billing, contact and the services of the next paragraph); no `go.mod`, `go.sum` or `mock_*.go` appears.
4. CI gate scripts run locally after `git fetch origin main`: `scripts/check-*.sh` (conventions, structure, service docs, test conventions). New tests follow `check-test-conventions`: function names `Test_...`, `reflect.DeepEqual` with `t.Errorf` (no testify), gomock controller named `mc`. `scripts/check-service-docs.sh` warns for each `pkg/listenhandler/main.go` change because it cannot tell that the routing is unchanged; routing did not change, so the warnings are not acted on and the PR body says so.
5. Mutation checks (apply, expect the named test to fail, restore, `git diff` empty afterwards; results recorded in the PR description):
   - helpers: TTL argument dropped, `Set` value as `string`, `Get` error wrapped, `Del` always nil, `Ping` swallows the error, JSON `Unmarshal` target changed, `ToResponse` failure falls through to not found, not found and extra mapping order swapped, number mapping removed, talk body removed, `Details` nil handling.
   - services: the mechanical mutations (a different TTL in the service `setSerialize` or `setSerializeWithExpiration`, `Del` result ignored, `Get` key altered) are applied to all 28 services with a driver and the result is recorded per service as CAUGHT or SURVIVED. A prior measurement on the unchanged code showed that 27 services' existing tests catch a TTL change and bin-contact-manager does not, so a TTL assertion (24h, from the `cacheTTL` constant) is added to the contact cache test in this change. The cache tests of api, contact, customer, message, queue and webhook have no `redis.Nil` assertion for a missing key, so the `Get` error mutation is expected to survive there and a miss assertion (`errors.Is`/`==` with the module's own `redis.Nil`) is added to each of those six. Any other SURVIVED service gets an assertion in the same way.

## 4. Verification plan

Common handler table tests (names `Test_...`, `reflect.DeepEqual`, `t.Errorf`):

- cachehelper: Get hit (value decoded), Get client error returned identical (sentinel stays `==` and `errors.Is`), Get invalid JSON error, non pointer or nil `data` decodes into nothing without an error (same as the copies), Set marshals and passes the TTL (24h, 3 minutes, custom, 0), the stored value has dynamic type `[]byte` and bytes equal to `json.Marshal`, Set marshal error does not call the client, Set client error passthrough, Del passthrough of the command error, Ping success and error passthrough. The fake client is a local test type whose methods return local result types that only have `Result()` or `Err()`; no redis import is needed.
- listenerror: nil error 500, typed error status/body equal to `cerrors.ToResponse` (also when wrapped), `ToResponse` failure (reproduced with a value in `Details` that `json.Marshal` rejects, such as a channel) returns 500 even when the error also wraps the not found sentinel, not found 404 (also wrapped), extra mapping 400 (number), order (not found beats an extra mapping, the first matching extra mapping wins), unknown error 500, JSON body variant (talk: `DataType` application/json and `{}` bytes for 404, 500 and nil) with the typed path unchanged, default variant has an empty body.

Service level: new service tests only where a mutation survived: billing (fall-through case), contact (TTL assertion), and the `redis.Nil` miss assertion for api, contact, customer, message, queue and webhook. The cache handler tests of the other 22 services already assert `redis.Nil` and the stored values with an in-memory Redis for the module's own go-redis version, and the `error_response` tests call `errorResponse` directly; they must pass unchanged, proven by the merge base name-status list of section 3 step 3 showing only those test files as modified, each only adding test functions. The billing test gets the fall-through case (`ToResponse` failure plus a wrapped not found sentinel gives 500). TTL preservation per variant is proved by the service mutation checks of section 3 step 5 (contact gets an added TTL assertion), and for `redis.Nil` by the `Get` error mutation (a wrapped error) of the same driver. `Connect` failure paths are covered by the `cachehelper.Ping` table.

Verification evidence recorded in the PR description: per module result table of section 3 step 3 for all 39 modules, mutation results, the `git status` and `git diff --stat` emptiness checks.

## 5. Risks

- Rollback: the change has no schema, key or wire format change, so a `git revert` of the single squashed commit restores the previous code in every service. Signals to watch after the first auto deployments: cache get/set error logs and `redis.Nil` handling in a service with a busy cache (call, registrar, flow), 5xx and 404 ratios of listen responses, and the billing typed error path (the only intended behavior change).

- Other redis users are out of scope and unchanged: the contact `delete` and registrar `delKey` helpers, the direct `redis.Nil` comparisons outside cachehandler (call-manager outbound config, tts-manager streaming) and talk-manager, which uses go-redis v8 in dbhandler without a cachehandler. The helpers return the client error unwrapped, so comparisons by `==` and by `errors.Is` both keep working.
- Generic type inference depends on the Go version of the module (go 1.21 or later); every migrated module is on go 1.27 or later.
- 33 services redeploy on merge (auto deploy). The change is mechanical and the wrappers keep the service surface identical.
- The v8/v9 `redis.Nil` identity is not testable inside bin-common-handler without the dependency; the service level test covers it.

## 6. Not done (one line proposals)

- Redis client creation and `Options` plumbing could be shared only if go-redis becomes a bin-common-handler dependency; deferred until that dependency is wanted for another reason.
- interpret and sentinel `Connect`.
