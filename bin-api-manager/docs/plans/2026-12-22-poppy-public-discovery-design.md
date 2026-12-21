# bin-api-manager: Poppy public discovery and document download

Status: DRAFT
Date: 2026-12-22

A Poppy configuration (`poppies`, owned by bin-webchat-manager) names the customer domains that publish two documents, and the stored configuration already has an issuer, `<api base>/poppies/<slug>`. This change makes that issuer answer: the RFC 8414 metadata of the issuer, a token endpoint and a revocation endpoint with fixed answers (sign-in is disabled), and a 404 for the RFC 9728 metadata path of the conversation endpoint. It also adds a management API call that returns the exact documents a customer publishes on one domain.

## 1. Ticket review (analysis)

Premises re-verified on origin/main b1b09b357 (after `git fetch`).

| Claim | Result |
|---|---|
| The RPCs this change needs are on main | Confirmed: `bin-common-handler/pkg/requesthandler/webchat_poppy.go` has `WebchatV1PoppyDocumentsGenerate(ctx, customerID, id, domain)`, `WebchatV1PoppyPublicState(ctx, slug)` and `WebchatV1PoppyGet(ctx, customerID, id)`; the served types are in `bin-webchat-manager/models/poppy` (`Documents`, `PublicState`). |
| `PublicState` is the only input the public routes need | Confirmed: `Serving`, `Reason`, `Poppy`, `Issuer`, `ConversationEndpoint`; the poppy, issuer and endpoint are filled only while serving, and an unknown, inactive or deleted slug is a 404 from the RPC. A serving state means the configuration has at least one domain, every domain passed the check, and the last check is not older than 3 hours (`pkg/poppyhandler/publicstate.go`, `main.go`: the check interval is 1 hour and the validity is 3 times that). The RPC answers 404 for a slug that does not match `IsSlugFormatValid` (`publicstate.go`) and the webchat-manager route regex is `^/v1/poppies/slug/([a-z0-9-]{1,63})/public-state$`, so a slug of another shape would not even route. |
| No public Poppy route exists | Confirmed: `git grep -n "well-known"` over `bin-api-manager`, `bin-openapi-manager` and `bin-common-handler` finds no route of this kind; `poppy` appears in `bin-api-manager` only in four RST files that mention the reserved variable prefix `voipbin.poppy.` (`variable_overview.rst:138-140`, `ai_struct_tool.rst:381`, `flow_struct_action.rst:1467` and `:1844`); none of them is a route. In the install repository, `API_PUBLIC_BASE_URL` is wired only for api-manager (`docker-compose.yml.dist`); the paths of this change need no install change. The open L4 change (PR 1861) adds the `/v1.0/poppies` management routes; the two route sets do not overlap. Other repositories: `monorepo-javascript` serves the voipbin.net site's own `poppy.json` (`square-main`, a different host and unrelated to the API host); `mcp`, `monorepo-voip`, `monorepo-etc` and the install repository have no consumer of the new paths. |
| The `mcp_oauth_public` group is the pattern for a public rate-limit group (`cmd/api-manager/main.go:289-299`) and its config | Confirmed. Adding a tier touches four places in `internal/config/main.go`: the flag with its default (lines 136-137), the struct field (66-67), the env binding (169-170) and the viper load (228-229), plus one `middleware.RateLimit(tier, rps, burst)` per group. A flag default needs no new required environment variable. `RateLimit` already answers 429 with `Retry-After` and the canonical error envelope (`lib/middleware/ratelimit.go`). |
| Public routes can sit at the root of the API host | Confirmed: `/provisioning/extension` and `/mcpservers/oauth/callback` are registered on `app` directly. The reverse proxies in front of the API host forward every path: the `api.voipbin.net` block of `monorepo-etc` `infra-caddy/config/Caddyfile` is one `reverse_proxy` with no path matcher, and the install nginx (`install/config/nginx/nginx.conf` of the install repository) forwards `location /` to api-manager. The generated OpenAPI server is mounted under `/v1.0`, so the root-level routes are not in OpenAPI. Rules of a CDN or load balancer in front of a deployment are configuration outside the repositories and outside this change; the new routes are ordinary HTTPS paths. |
| Access log and body | The Gin access logger records the method, the path and the (masked) query string, never a request body, and the `logmask` skip-path list exists to hide secret query parameters (`cmd/api-manager/main.go`). The new routes take no query parameter, so no skip entry is needed. The token endpoint reads a form body that can carry a client assertion or a refresh token; whether the handler keeps body values out of its own logs is a requirement of this change and is decided in 2.3. |
| The token endpoint and the revocation endpoint are fixed answers | Confirmed in the protocol text (3.2): a company with `auth.disabled` that never issued a refresh token answers every refresh with `invalid_grant` and every revocation with success, and may skip the client assertion check. This change never issues a refresh token, so the condition holds for the whole of this stage. Because the metadata lists only `refresh_token`, any other grant type is `unsupported_grant_type`. Status codes and bodies follow RFC 6749 section 5.2 and RFC 7009 section 2.2 (decided in 2.3). |
| Metadata fields | Confirmed in the protocol text (3.2): `issuer`, `protected_resources` (`https://{domain}` for every domain of the issuer, no path or trailing slash), `token_endpoint`, `revocation_endpoint`, `grant_types_supported` (must include `refresh_token`). `authorization_endpoint` and `device_authorization_endpoint` are required only if the matching grant type is listed, so both are left out. RFC 8414 section 2 itself also marks `response_types_supported` as required, which the protocol text does not list; this change includes it (an empty array, because no authorization endpoint exists in this stage). `token_endpoint_auth_methods_supported` and `token_endpoint_auth_signing_alg_values_supported` are optional and describe client assertion verification, which this stage does not perform, so they are left out until it does. |
| RFC 9728 path of the conversation endpoint | The endpoint `https://<host>/poppies/<slug>/conversations` has the RFC 9728 metadata URL `https://<host>/.well-known/oauth-protected-resource/poppies/<slug>/conversations`. A company whose default token works at the endpoint has no such metadata, so the route answers 404 (protocol text 3.2, "absent"). |
| The documents RPC checks ownership | Confirmed (`pkg/poppyhandler/document.go`): by `customer_id`, another customer's id and a missing id are the same 404; the domain must be one of the configuration's domains (`POPPY_DOMAIN_NOT_FOUND`); an unusable issuer is `POPPY_ISSUER_UNAVAILABLE`. An inactive configuration is allowed. |
| The api host in the documents and the host the routes answer on | `API_PUBLIC_BASE_URL` is read by bin-api-manager (`public_base_url`) and by bin-webchat-manager (`api_public_base_url`, default `https://api.voipbin.net`). The issuer in `PublicState` comes from the webchat-manager value. This change serves the metadata at the path of that issuer and never builds an absolute URL of its own, so the two values are not compared in api-manager. Passing the variable to the webchat-manager container of a deployment is deployment configuration and is not part of this change. |
| An unknown, inactive, unverified and stale slug must be indistinguishable | Decided in 2.4. The RPC separates "no such slug" (404) from "not serving" (200 with a reason); the public routes answer both with the same 404. |

Open points are decided in section 2: the path of the revocation endpoint, status codes and bodies, method and content-type rules, RPC failure handling, the slug pre-check, the cache headers for 200 and 404 answers, the default of the rate limit tier (Personal Agents often reach the API from the shared egress addresses of a hosting service, so the per-IP default is chosen with that in mind), the shape of the download endpoints and the layer of each handler.

Impact scope. Search: `well-known|poppies|poppy` over the active repositories (monorepo, monorepo-javascript, monorepo-voip, monorepo-etc, monorepo-monitoring, mcp, the install repository) on origin/main. Hits outside this change: the webchat-manager and requesthandler code listed above, the L4 change, the reserved-variable RST note, and the voipbin.net site's own `poppy.json` (separate host). No consumer reads the new paths; the change only adds.

Changed shared surfaces:

* `ServiceHandler` interface and its mock: three methods (the public state check used by the three public routes, the metadata of a serving poppy, and the document download of the management API; 3.1). No signature changes.
* `internal/config`: one tier (four places, defaults in the flag).
* Generated OpenAPI server and models: two new management paths.
* docs: `docs/operations.md` (config table, tier list and metric label list), `docs/routing.md` (public and management rows), `docs/architecture.md` (the public route list), docsdev (one new page and one index entry).

Overlap with the open L4 change. L4 adds `poppy.rst`, `poppy_overview.rst`, `poppy_struct_poppy.rst`, an `index.rst` entry, the `Poppy` tag and `paths/poppies/*` in `bin-openapi-manager`, five `ServiceHandler` methods with their mock, and regenerated `gens` and docsdev build files. This change touches the same generated files and the same interface file: `bin-openapi-manager/openapi/openapi.yaml`, `bin-openapi-manager/gens/models/gen.go`, `bin-api-manager/gens/openapi_server/gen.go`, `gens/openapi_redoc/*`, `pkg/servicehandler/main.go`, `mock_main.go`, `docsdev/source/index.rst` and `docsdev/build/`. The documentation of this change is a separate page (`poppy_publishing.rst`) so that no L4 page is edited; whichever change merges second is rebased and its generated files are rebuilt, never merged by hand.

## 2. Design (public contract)

### 2.1 Routes

Public routes are registered on the engine directly (no `/v1.0` prefix, no authentication), in two Gin groups (`/.well-known` and `/poppies`) that use one rate-limit middleware instance, so a client address has one budget across both (2.5). `{slug}` is the slug of the configuration.

| Method and path | Meaning | Success |
|---|---|---|
| `GET /.well-known/oauth-authorization-server/poppies/{slug}` | RFC 8414 metadata of the issuer `<api base>/poppies/{slug}` (RFC 8414 section 3.1, path insertion) | 200 |
| `POST /poppies/{slug}/token` | token endpoint | always an error answer (2.3) |
| `POST /poppies/{slug}/revoke` | revocation endpoint | 200, empty body |
| `GET /.well-known/oauth-protected-resource/poppies/{slug}/conversations` | RFC 9728 metadata of the conversation endpoint | never; always 404 |

Any other method or path keeps the existing behavior (`ROUTE_NOT_FOUND`, 404; Gin's trailing-slash redirect is unchanged and does not depend on the slug). The revocation endpoint path is `<issuer>/revoke`.

The management API gets two read routes (2.6).

### 2.2 Metadata document

```json
{
  "issuer": "https://api.example.net/poppies/acme-support",
  "token_endpoint": "https://api.example.net/poppies/acme-support/token",
  "revocation_endpoint": "https://api.example.net/poppies/acme-support/revoke",
  "grant_types_supported": ["refresh_token"],
  "response_types_supported": [],
  "protected_resources": ["https://example.com", "https://shop.example.com"]
}
```

* `issuer` is `PublicState.Issuer` unchanged; the two endpoints are `issuer + "/token"` and `issuer + "/revoke"`. No host or scheme is built from the request or from a constant.
* `protected_resources` lists `https://<domain>` for every domain of the configuration in stored order, no path, no trailing slash. A serving state means every domain passed the check, so the list is the set of verified domains.
* `response_types_supported` is the empty array (RFC 8414 section 2 requires the member; no authorization endpoint exists in this stage). `authorization_endpoint`, `device_authorization_endpoint`, `token_endpoint_auth_methods_supported` and `token_endpoint_auth_signing_alg_values_supported` are absent.
* `Content-Type: application/json`. The body is produced by a struct with a fixed field order; a test pins the exact bytes.
* The answer is built only from the fields above. Nothing else of `PublicState.Poppy` (customer id, flow ids, blocked client ids, name) reaches the response; a test marshals a poppy whose every field is set and asserts the body carries none of them.
* Defense: the answer is served only when `PublicState.Serving` is true, `Issuer` starts with `https://` and ends with `/poppies/<slug>`, and the poppy has at least one domain. Anything else is the same 404 as a configuration that does not serve (2.4).

### 2.3 Token and revocation endpoints

Order of checks: rate limit, slug gate (2.4, a 404 before anything else is read), then the request.

Token endpoint (`POST /poppies/{slug}/token`):

| Request | Answer |
|---|---|
| `Content-Type` is not `application/x-www-form-urlencoded` (media type compared, parameters ignored), the body is larger than 8 KiB (a `MaxBytesReader` is set before the body is read), or the form does not parse (`ParseForm` also parses the URL query, so a malformed query string alone, such as `?%zz`, is this case) | 400 `{"error":"invalid_request"}` |
| `grant_type` missing, empty or given more than once | 400 `invalid_request` |
| `grant_type=refresh_token` | 400 `invalid_grant` |
| any other `grant_type` (including `authorization_code` and the device code grant, which the metadata does not list) | 400 `unsupported_grant_type` |

Only the answers of the token handler itself use the RFC 6749 form; the 404 of the gate, the 429 of the rate limiter and the 5xx mapped errors keep the API error envelope of every other route. Only the request body is read: the handler parses the form and then reads `Request.PostForm`, never `Request.Form` or `c.Query`, so a `grant_type` given in the URL query is ignored (a request with the value only in the query is the missing-parameter case). Error answers carry `Content-Type: application/json;charset=UTF-8`, `Cache-Control: no-store` and `Pragma: no-cache` (RFC 6749 section 5.2). No client authentication exists in this stage, so `invalid_client` is never returned. The handler never logs a body value; the log line holds the result code and the client address only, and a test posts a refresh token and a client assertion and asserts neither appears in the log output.

Revocation endpoint (`POST /poppies/{slug}/revoke`): 200 with an empty body and `Cache-Control: no-store` for every request that passes the slug gate, whatever the body holds; the body is not read. This follows the protocol text for an issuer that has never issued a refresh token and is the one deliberate difference from RFC 7009 section 2.2.1, which allows `invalid_request` for a missing `token` parameter.

### 2.4 One answer for "does not exist" and "does not serve"

The slug gate is the single place that decides whether a slug may be answered. It answers its own `RESOURCE_NOT_FOUND` error envelope (404, built by the gate; an error of the RPC is never passed through as it is) in each of these cases:

* the slug does not match the slug format, judged by `IsSlugFormatValid` of bin-webchat-manager's `models/poppy` (imported, the expression is not copied; no RPC is sent);
* the public state RPC answers 404, whether as a typed `NotFound` error or as the bare not-found sentinel (unknown, inactive or deleted slug);
* the public state is `serving=false`, whatever the reason (`not_verified`, `verification_failed`, `verification_stale`, `no_domains`, `issuer_unavailable`);
* the public state is serving but fails the defense checks of 2.2.

All of these produce the same status, body and headers (apart from the request id of the envelope). The reason of a non-serving state is written to the server log only. A failure of the RPC itself (timeout, broker error) is not a statement about the slug: it is returned as the existing mapped error (`INTERNAL` or `UNAVAILABLE`, the same for every slug). Every response that the four handlers produce, the 404 included (a 404 may be stored by a cache without an explicit header), carries `Cache-Control: no-store`, so a changing serving state is never held by a cache. The 429 of the rate-limit middleware and the 5xx answers keep their existing form.

The RFC 9728 route needs no state: it answers the same `RESOURCE_NOT_FOUND` 404 as the gate (not `ROUTE_NOT_FOUND`) for every slug.

### 2.5 Rate limit

One tier `poppy_public`, per client IP (`CF-Connecting-IP` as for the other public tiers), shared by the two route groups. Flags `rate_limit_poppy_public_rps` (default 10) and `rate_limit_poppy_public_burst` (default 20), env names `RATE_LIMIT_POPPY_PUBLIC_RPS` and `RATE_LIMIT_POPPY_PUBLIC_BURST`, both optional; a value of 0 or less disables the tier as for the other tiers. The default is twice the `mcp_oauth_public` default because Personal Agents often reach a company from the shared egress addresses of a hosting service, and every answer is a cheap RPC. Over the limit the existing middleware answers 429 with `Retry-After` and `RATE_LIMIT_EXCEEDED`.

### 2.6 Management API: document download

Both routes sit under `/v1.0`, take the caller's customer from the authentication, and are customer admin or customer manager only. A direct (anonymous, hash-based) identity is refused: the direct-scope middleware of the `/v1.0` group answers `DIRECT_SCOPE_VIOLATION` before the handler, because the path id can never equal the resource the token is bound to; the servicehandler refuses it again with `DIRECT_ACCESS_NOT_SUPPORTED` as a second line.

| Method and path | Meaning | Success |
|---|---|---|
| `GET /poppies/{id}/domains/{domain}/documents` | both documents of one domain as JSON: `{"domain","poppy_json","oauth_protected_resource"}`, each document as the exact string to publish | 200 |
| `GET /poppies/{id}/domains/{domain}/documents/{name}` | one document as a file; `name` is `poppy.json` or `oauth-protected-resource`; the body is the exact bytes, `Content-Type: application/json; charset=utf-8`, `Content-Disposition: attachment; filename="<name>"`, `Cache-Control: no-store`, `X-Content-Type-Options: nosniff` | 200 |

* The domain must be one of the configuration's domains (the RPC normalizes it, so case does not matter); an inactive configuration is allowed.
* Ownership: the role check (`PermissionCustomerAdmin|PermissionCustomerManager` on the caller's customer) runs first, then one RPC, `WebchatV1PoppyDocumentsGenerate(ctx, a.CustomerID, id, domain)`. The stored resource judges ownership and deletion on a fresh read by `customer_id` and answers another customer's poppy, a deleted poppy and an unknown id with the same 404, so no second read is sent. A project super admin acts on a customer's poppy with that customer's identity.
* Errors of the RPC pass through as typed errors: `POPPY_DOMAIN_NOT_FOUND` (400), `POPPY_ISSUER_UNAVAILABLE` (409). API layer errors: `INVALID_REQUEST_PARAMETER` (a path id that is not a UUID: the `id` parameter is declared `format: uuid`, so the generated wrapper rejects it; also `name` outside the two values and a `domain` longer than 253 characters, which the server handler checks itself because the generated wrapper binds `name` as an enum type and `domain` as a string without checking either value, and the API has no request validation middleware), `INVALID_ID` (nil id), `AUTHENTICATION_REQUIRED`, `PERMISSION_DENIED`, `DIRECT_SCOPE_VIOLATION` (direct identity, from the middleware), `RESOURCE_NOT_FOUND`.
* The JSON response is the `Documents` type of the stored configuration marshaled as it is (it holds the domain and the two documents only). The documents are what the customer publishes; they contain the issuer and the organization name, nothing private.
* OpenAPI: operation tag `Poppy`; schema `WebchatManagerPoppyDocuments` with the three string members, each with an example; the path parameters `id` (`format: uuid`), `domain` (max length 253) and `name` (enum of the two names) with descriptions that name where the values come from. The two paths are new files `paths/poppies/id_documents.yaml` and `id_documents_name.yaml`.

### 2.7 Documentation

A new docsdev page `poppy_publishing.rst` (registered in the index next to the Poppy pages of the management API change): what a customer publishes and where, the two download routes with examples, the verification states and when they change, the public routes of the issuer with their answers (a table of 2.1 to 2.4), the rate limit, and the requirement that the API host is reachable on public TLS port 443. No existing page of the management API change is edited. Built HTML is rebuilt from a clean state and committed with the sources. `docs/operations.md`, `docs/routing.md` and `docs/architecture.md` get the matching rows.

### 2.8 Not in this change

Authorization and device authorization endpoints, client assertion verification, signing keys and JWKS, the conversation routes, any change of the install files or of the deployment variables, the domain check itself, any on/off flag.

### 2.9 Alternatives rejected

* Answer 200 with `serving=false` or 403 for a configuration that is not serving: it shows that the slug exists; rejected for one 404.
* Put the public routes in OpenAPI under `/v1.0`: the protocol fixes the paths at the host root; rejected.
* Return the stored poppy from the public state as it is: it holds the customer id, flow ids and blocked client ids; rejected for a fixed response struct.
* A cache lifetime on the 200 answer: a change of the serving state would stay visible for the lifetime; rejected for `no-store`.
* Treat a malformed token request as `unsupported_grant_type`: RFC 6749 section 5.2 keeps `invalid_request` for a missing or repeated parameter; rejected.

## 3. Detailed design

### 3.1 Files

| Area | File | Change |
|---|---|---|
| bin-api-manager | `models/poppy/metadata.go`, `metadata_test.go` | new: `AuthorizationServerMetadata` (2.2), constants for the endpoint suffixes and the grant type |
| bin-api-manager | `pkg/servicehandler/poppy_public.go`, `poppy_public_test.go` | new: the slug gate and the metadata builder |
| bin-api-manager | `pkg/servicehandler/poppy_documents.go`, `poppy_documents_test.go` | new: the document download call |
| bin-api-manager | `pkg/servicehandler/main.go`, `mock_main.go` | three interface methods; mock regenerated |
| bin-api-manager | `server/poppy_public.go`, `poppy_public_test.go` | new: the four public handlers and the route registration |
| bin-api-manager | `server/poppy_documents.go`, `poppy_documents_test.go` | new: the two management handlers |
| bin-api-manager | `cmd/api-manager/main.go` | create the server object and the rate-limit middleware once, register the routes |
| bin-api-manager | `internal/config/main.go`, `main_test.go` | tier `poppy_public`: two flags, two fields, two bindings, two loads |
| bin-api-manager | `gens/openapi_server/gen.go`, `gens/openapi_redoc/*` | regenerated |
| bin-openapi-manager | `openapi/openapi.yaml`, `openapi/paths/poppies/id_documents.yaml`, `id_documents_name.yaml`, `gens/models/gen.go` | two path entries, one schema, the `Poppy` tag entry if absent; regenerated |
| bin-api-manager | `docsdev/source/poppy_publishing.rst`, `index.rst`, `docsdev/build/` | new page, index entry, rebuilt HTML |
| bin-api-manager | `docs/operations.md`, `docs/routing.md`, `docs/architecture.md` | config rows, tier list and metric label list, route rows, public route list |
| bin-api-manager | `docs/plans/2026-12-22-poppy-public-discovery-design.md` | this document |

`go mod tidy` may touch `go.mod` and `go.sum` (committed if it does). The change adds `models/poppy` to a service that has no `docs/domain.md`; the docs-sync hook only warns about it and no such file is created. Overlap with the management API change: whichever change merges first adds the `Poppy` tag entry in `openapi.yaml`; the second does not add it again. `docs/routing.md` gets the two management routes and four public routes of this change only; the `/poppies` management routes of the other change are listed by that change. No new environment variable is required; the two optional ones have defaults in the flags. No migration, no new RPC, no new service.

### 3.2 Servicehandler

Interface additions (`pkg/servicehandler/main.go`):

```go
PoppyPublicServe(ctx context.Context, slug string) error
PoppyPublicMetadataGet(ctx context.Context, slug string) (*poppy.AuthorizationServerMetadata, error)
PoppyDocumentsGet(ctx context.Context, a *auth.AuthIdentity, id uuid.UUID, domain string) (*wcpoppy.Documents, error)
```

`poppy` is `monorepo/bin-api-manager/models/poppy`, `wcpoppy` is `monorepo/bin-webchat-manager/models/poppy`.

`poppyPublicState(ctx, slug)` is the gate used by the first two methods:

1. `!wcpoppy.IsSlugFormatValid(slug)` returns `serviceerrors.ErrNotFound` and sends no RPC.
2. `reqHandler.WebchatV1PoppyPublicState(ctx, slug)`. An error is classified by `isPoppyNotFound(err)`: true for a `*cerrors.VoipbinError` with `StatusNotFound` (found with `errors.As`), for `requesthandler.ErrNotFound` and for `serviceerrors.ErrNotFound` (`errors.Is`); that case returns `serviceerrors.ErrNotFound`. Any other error is returned as it is.
3. The state is usable only when it is not nil, `Serving` is true, `Poppy` is not nil, `Poppy.Slug == slug`, `Poppy.Domains` is not empty, and `Issuer` starts with `https://` and ends with `/poppies/<slug>`. Otherwise the gate returns `serviceerrors.ErrNotFound`. The reason of a state that does not serve, and the shape failure of a serving state, are logged at debug (the first) and error (the second, because the stored data and the issuer disagree) level; the slug is written to the service log only after step 1, so a slug that fails the format check never appears in a service log line. The access log of the engine records the request path as it does for every route and is unchanged.

`PoppyPublicServe` returns the gate's error. `PoppyPublicMetadataGet` returns `AuthorizationServerMetadata{Issuer, TokenEndpoint: Issuer + "/token", RevocationEndpoint: Issuer + "/revoke", GrantTypesSupported: ["refresh_token"], ResponseTypesSupported: [], ProtectedResources: ["https://" + domain ...]}` with non-nil slices.

`PoppyDocumentsGet`: `a.IsDirect()` returns `ErrDirectAccessNotSupported`; `hasPermission(ctx, a, a.CustomerID, PermissionCustomerAdmin|PermissionCustomerManager)` false returns `ErrPermissionDenied`; then one `WebchatV1PoppyDocumentsGenerate(ctx, a.CustomerID, id, domain)`; its error (typed) is returned unchanged.

### 3.3 Server handlers

`server.NewPoppyPublicServer(serviceHandler) *PoppyPublicServer` with methods `GetDiscovery`, `PostToken`, `PostRevoke`, `GetProtectedResource` (gin handlers) and `RegisterRoutes(app gin.IRouter, limit gin.HandlerFunc)`, which creates the two groups, applies the same `limit` value to both and registers the four routes of 2.1. `main.go` calls `middleware.RateLimit("poppy_public", cfg.RateLimitPoppyPublicRPS, cfg.RateLimitPoppyPublicBurst)` once and passes the result in, so both groups share one store.

Every handler sets `Cache-Control: no-store` first. Discovery: `PoppyPublicMetadataGet`, error to `abortWithServiceError`, success `c.JSON(200, md)`. Token: `PoppyPublicServe`, then the table of 2.3 (media type by `mime.ParseMediaType`, `http.MaxBytesReader` 8 KiB, `ParseForm`, `Request.PostForm["grant_type"]`); an error answer is `c.Data(400, "application/json;charset=UTF-8", {"error":"<code>"})` plus `Pragma: no-cache`; the handler logs the result code and `c.ClientIP()` only. Revocation: `PoppyPublicServe`, then status 200 with no body. RFC 9728 route: `abortWithServiceError(c, serviceerrors.ErrNotFound)`.

The two management handlers are methods of `*server` (so that `NewServer` still returns an `openapi_server.ServerInterface`). The operations have no `operationId`, so the generator names them from the path: `GetPoppiesIdDomainsDomainDocuments(c, id openapi_types.UUID, domain string)` and `GetPoppiesIdDomainsDomainDocumentsName(c, id openapi_types.UUID, domain string, name <generated enum type>)`; the names are confirmed after generation. Each takes the auth identity as the other handlers do, refuses a nil id (`INVALID_ID`), validates `name` (two values) and `domain` (1 to 253 characters) and answers `INVALID_REQUEST_PARAMETER` (400) for a bad value, then calls `PoppyDocumentsGet`; a nil result with a nil error is answered as `RESOURCE_NOT_FOUND` (no nil dereference), and the answer of 2.6 is written (`c.JSON(200, documents)` or `c.Data` with the headers of 2.6).

### 3.4 Order of work and generated code

Order: (1) `models/poppy` and the three interface methods (the mock generation reads the interface and needs the model type); (2) the OpenAPI files, then `go generate ./...` in `bin-openapi-manager`, then in `bin-api-manager`; (3) the server handlers, which compile only after the generation (the `server` package does not build in between); (4) the verification workflow of both modules. After generation `git diff --stat` must list `gens/openapi_redoc/*`: its generator prints a message and succeeds without writing when `npx` is missing, so a missing entry means it was skipped and is run again where `npx` exists. After a rebase on a change that touches the same generated files, the generated files are produced again, never merged by hand.

### 3.5 Tests

Names follow the repository rules (`Test_` prefix, `mc` for the gomock controller, `reflect.DeepEqual`, no assertion libraries).

* `models/poppy`: exact JSON bytes of the metadata; empty arrays marshal as `[]`.
* Servicehandler gate: an invalid slug (2 and 64 characters, uppercase, a dot) sends no RPC; typed `NotFound`, bare `requesthandler.ErrNotFound` and `serviceerrors.ErrNotFound` each give `ErrNotFound`; another error passes through unchanged; `serving=false` for each reason; serving with a nil poppy, a different slug, no domains, an issuer without `https://`, an issuer with another path; success. Metadata: domain order kept, a poppy whose every field is set leaks none of the customer id, flow ids, blocked client ids or name (marshal the answer and search the bytes).
* Servicehandler documents: a direct identity and a caller without the role send no RPC; success passes the caller's customer id; a typed error comes back unchanged.
* Server public handlers (gin test engine, mock servicehandler, the real `RegisterRoutes`): exact discovery body and headers; the 404 body of an unknown slug equals the 404 body of a non-serving slug and of the RFC 9728 route; token table (missing, empty and repeated `grant_type`, `refresh_token`, `authorization_code`, wrong media type with and without parameters, body over 8 KiB (an otherwise valid body such as `grant_type=refresh_token&pad=<9 KiB>`, so removing the size limit changes the answer from `invalid_request` to `invalid_grant`), no `Content-Type` header at all, malformed form, `grant_type` only in the URL query, `grant_type` in the query and a different one in the body); token error headers; revocation with an empty body, a body and a bad media type is 200 with an empty body, and a request body reader that records its reads shows that the body is never read; `Cache-Control: no-store` on every answer produced by the handlers (a preflight `OPTIONS` answer comes from the CORS middleware, not from a handler, and is outside this rule); the log test posts a refresh token and a client assertion (fake values) and asserts through `bin-common-handler/pkg/logtest` (`New(t)`, `AssertAbsent`) that neither appears; the token handler always writes one result line, so the capture is never empty; a malformed query string alone is `invalid_request`.
* Route set: a gin engine built like `runListenHTTP` (request id, `NoRoute`, the same CORS configuration, the injection middleware) gets `RegisterRoutes` and the generated `/v1.0` handlers (`NewServer` with a mock) registered together: registration does not panic on a route conflict, the public answers carry the CORS headers (the 429 answer too), and an unregistered method or path still answers `ROUTE_NOT_FOUND`. `cmd/api-manager/main.go` itself only creates the middleware once and calls `RegisterRoutes` after the engine-level middleware, as the other public groups do; it has no test file and gets none.
* Shared budget: `RegisterRoutes` with a limiter of burst 1: one request to a discovery route passes and the next request from the same address to a token route is 429 with `Retry-After`; with the tier disabled (0) nothing is limited.
* Server management handlers: `name` selects the matching field (`poppy.json` the poppy document, `oauth-protected-resource` the protected resource document), checked with two documents of different content; a nil document with a nil error is 404; nil id, bad `name`, domain of 254 characters, both success shapes with their headers, the typed error mapping (`POPPY_DOMAIN_NOT_FOUND` 400, `POPPY_ISSUER_UNAVAILABLE` 409), `AUTHENTICATION_REQUIRED` without an identity. The direct-scope refusal is covered where the middleware is tested and by the servicehandler unit test; the server tests run without that middleware.
* Config: defaults 10 and 20, override by `RATE_LIMIT_POPPY_PUBLIC_RPS` and `RATE_LIMIT_POPPY_PUBLIC_BURST`.
* Mutation check by the author: removing the `IsSlugFormatValid` call, the `Serving` check, the `PostForm` use (replaced by `Form`), the shared limiter (one per group) and the body-size limit each makes a test fail.

### 3.6 Verification

`go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m` in `bin-api-manager` and `bin-openapi-manager`; `go test -race` for the new packages; with the new files staged (`check-structure-conventions.sh` reads `git ls-files`) and `origin/main` fetched (`check-test-conventions.sh` needs the merge base), the repository scripts `check-docs.sh`, `check-error-envelope.sh`, `check-structure-conventions.sh` and `check-test-conventions.sh`; `check-error-envelope.sh` rejects any `"domain":` literal in a non-test file of `bin-api-manager`, so the new server and servicehandler files carry no such literal or comment (the document JSON is marshaled from the stored type); `docsdev` clean rebuild; the RST docs sync rule (the page is checked against the generated types).
