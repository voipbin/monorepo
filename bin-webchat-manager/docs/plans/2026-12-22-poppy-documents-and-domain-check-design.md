# bin-webchat-manager: Poppy documents and domain check

Date: 2026-12-22
Ticket: VOIP-1818

A Poppy configuration (`poppies`) names the customer domains that publish two documents: `/.well-known/poppy.json` and `/.well-known/oauth-protected-resource`. This change generates the expected content of both documents, checks that each domain really publishes it, keeps the result in the configuration, and tells the public routes (later changes) whether a configuration may be served.

## 1. Background and verified facts

Checked against origin/main d42fbceb0.

| Statement | Result |
|---|---|
| The `poppies` resource, `domain_status` and `tm_domain_check` exist | Confirmed: `models/poppy`, `migrations/000003`, `pkg/poppyhandler/db.go` (Update resets the status when the domain list changes) |
| No document generation or domain check exists | Confirmed: `git grep` for `DomainStatus` finds only the L1 code; no open or merged change adds it |
| The API host comes from the existing `API_PUBLIC_BASE_URL` | Partly wrong: only bin-api-manager reads that variable (`bin-api-manager/internal/config/main.go`), and the install compose passes it to api-manager only. webchat-manager gets the same optional variable (see 2.9) |
| Reuse the ai-manager SSRF client | Partly insufficient: `bin-ai-manager/pkg/mcpserverhandler/ssrf.go` checks no port, does not reject carrier-grade NAT, reserved, documentation or translation ranges, and its `.invalid` guard depends on an ai-manager package. The dial-time `Control` pattern is reused with a stricter address check (see 2.3) |
| Redirects are not followed | A decision of this change. The protocol lets agents follow redirects from a `poppy.json` URL, but the check requires each domain to serve the documents itself (see 2.10) |
| Every `agent.protocols[]` entry needs a `description` | Confirmed in the protocol text ("The Company MUST include a `description` in every entry"); an empty `agent_description` therefore needs a fixed fallback (2.1) |

Consumers of the changed surfaces (searched in all active repositories): `NewPoppyHandler` (one call, `cmd/webchat-manager/main.go`), `WebchatV1Poppy*` (bin-common-handler requesthandler and its mock only), `API_PUBLIC_BASE_URL` (bin-api-manager and the install compose). The `RequestHandler` interface gains three methods and the mock is regenerated; no existing signature changes.

## 2. Design

### 2.1 Documents (`models/poppy/document.go`)

Pure functions; no I/O. The bytes are deterministic: struct field order, two-space indent, no HTML escaping, one trailing newline.

`poppy.json`:

```json
{
  "protocol_version": "1.0",
  "organization": { "name": "<organization_name, or name when empty>", "domain": "<domain>" },
  "auth": { "disabled": true, "issuer": "<issuer>" },
  "agent": { "protocols": [ { "type": "poppy", "endpoint": "<issuer>/conversations", "description": "<agent_description, or the fallback>" } ] }
}
```

`oauth-protected-resource`:

```json
{ "resource": "https://<domain>", "authorization_servers": ["<issuer>"] }
```

The documents never contain `access`, `extensions`, `web`, `apis`, `tasks`, `auth.scopes`, `auth.scope_hints`, `supported_versions` or `logo_uri` (a test pins the exact key set). The fallback description is `Questions and requests about this company's products and services.`. The issuer is `<base>/poppies/<slug>`; the conversation endpoint is `<issuer>/conversations`.

Effective values (used for the documents and for the Update comparison in 2.7): organization name = `organization_name` when not empty, else `name`; description = `agent_description` when not empty, else the fallback.

### 2.2 Issuer base (`pkg/poppyhandler/issuer.go`)

`API_PUBLIC_BASE_URL` is parsed once. It is usable when the scheme is https, the host is a name (not an IP literal), the port is empty or 443, there is no user information, query or fragment, and the path is empty or `/`. The normalized base is `https://<lowercase host>` (no port, no trailing slash). Otherwise the issuer is unavailable. An unavailable issuer means: document generation and the on-demand check return FailedPrecondition `POPPY_ISSUER_UNAVAILABLE`, the periodic job does nothing, and the public state is `serving=false` with reason `issuer_unavailable`. A configuration can therefore never become verified or be served on an installation whose public API address does not use port 443. Create and Update are unchanged.

### 2.3 Domain checker (`pkg/domaincheckhandler`)

```go
type DomainCheckHandler interface {
    Check(ctx context.Context, domain string, expectedPoppyJSON, expectedResource []byte) *poppy.DomainCheck
}
```

Per document, the checker sends one GET to `https://<domain>/.well-known/...` and returns a reason: `ok`, `blocked` (address or domain syntax refused), `unreachable` (DNS, connect, TLS, timeout, read error), `redirect` (any 3xx), `not_found` (404), `status` (any other non-200), `too_large`, `mismatch`. A 404 on the protected resource document is `not_found`, not "no issuer": the configuration has an issuer, so a missing document does not verify. The two documents of one domain are fetched in sequence, and the domains of one configuration in parallel (at most 10, the domain limit); results are collected by index.

Guard (one client builder `newGuardedClient(timeout, dial, tlsConfig)` shared by production and tests):
- The URL is built only as `https://<domain>/.well-known/<name>`; the domain is re-validated with `poppy.NormalizeDomains` (so IP literals, ports and other syntax are `blocked`).
- `Transport`: no proxy, compression off, keep-alive off, HTTP/1.1 (a custom dialer and TLS config disable HTTP/2), TLS 1.2 or later with normal certificate verification, response header limit 16 KiB.
- `net.Dialer.Control` validates the resolved address of every connection attempt (every A/AAAA record; a refused address is skipped and never connected). An address is allowed only when it is a global unicast address, is not in the refused ranges, and the port is 443. IPv4-mapped IPv6 addresses are converted to IPv4 first. Refused ranges: `0.0.0.0/8`, private ranges, `100.64.0.0/10`, `192.0.0.0/24`, `192.0.2.0/24`, `192.88.99.0/24`, `198.18.0.0/15`, `198.51.100.0/24`, `203.0.113.0/24`, `240.0.0.0/4`, and for IPv6 `::/96`, `64:ff9b::/96`, `64:ff9b:1::/48`, `100::/64`, `2001::/32`, `2001:2::/48`, `2001:10::/28`, `2001:20::/28`, `2001:db8::/32`, `2002::/16`, `3fff::/20`, `5f00::/16`, `fec0::/10`. A host that resolves to both public and refused addresses is reached through its public addresses only.
- `CheckRedirect` returns `http.ErrUseLastResponse`, so a 3xx response is reported as `redirect` and its body is closed.
- `Client.Timeout` 5 seconds (covers reading the body); the body is read up to 64 KiB + 1 byte, and a longer body is `too_large`.

Comparison: only status 200 is compared. The body is parsed by a token walk that rejects duplicate keys at every depth (`encoding/json` alone cannot), a byte order mark, trailing data, and a top-level value that is not an object; numbers are decoded with `UseNumber`. The parsed body must be deeply equal to the parsed expected document. Key order and whitespace do not matter; an extra field or a different value (including a different string) is `mismatch`. A domain passes when both documents are `ok`.

### 2.4 State and concurrency

`domain_status` and `tm_domain_check` hold one result per configuration: `verified` only when the configuration has at least one domain and every domain passed; `failed` when any domain failed; `unverified` for a configuration without domains. Per-domain reasons are returned by the on-demand check and are not stored.

A check result is written only if the row did not change while it was checked:

```
UPDATE webchat_poppies SET domain_status=?, tm_domain_check=?, tm_update=?
WHERE id=? AND tm_delete IS NULL AND tm_update = <tm_update read before the check>
```

(`tm_update IS NULL` when the base is NULL; built with squirrel `Eq` in the dbhandler, which yields `IS NULL` for a nil value.) `tm_update` is always set to the new time, so exactly one writer matches. The method executes the statement through `ExecContext` and reads `RowsAffected` (the existing `PoppyUpdate` discards the result); 0 means the result is discarded (the row was edited, deleted or already written by another instance), and the cache is refreshed after a successful write. `tm_update` is therefore also set by every check; it is the time of the last write to the row. Binding: the value read from the database (`datetime(6)`, microseconds) is bound as a `time.Time`. The sqlite test schema declares `datetime(6)`; the first implementation step runs the round trip (read, bind, match, NULL base, changed base) on it, and if the equality does not match on sqlite, the binding that matches the stored text is chosen there and recorded in this section (the `ISO8601Layout` string that `PoppyList` binds for `tm_create` only serves ordering comparisons). The due query binds `before` the same way. `checkedAt` is written to `tm_domain_check` and the same instant to `tm_update`. Editing the domains or any other input of the documents (2.7) resets the status in the same write, so a result computed for older input can never be stored over newer input. Any other edit also changes `tm_update` and discards a running check; the next periodic pass checks again.

New dbhandler methods:
- `PoppyGetFresh(ctx, id)`: reads the row from the database and writes it to the cache. Used as the base of the on-demand check and as the "old" value of Update, so a stale cache entry cannot turn a check into a repeated discard or hide an input change.
- `PoppyListDomainCheckDue(ctx, before *time.Time, limit uint64)`: `status='active'`, `tm_delete IS NULL`, `tm_domain_check IS NULL OR tm_domain_check < before`, ordered by `tm_domain_check ASC` (NULL first), limited.
- `PoppyUpdateDomainCheck(ctx, id, baseTMUpdate *time.Time, status, checkedAt *time.Time) (bool, error)`: the statement above.

### 2.5 Periodic check

`poppyHandler.DomainCheckRun(ctx)`: nothing when the issuer is unavailable. Otherwise the due configurations (not checked for one hour; at most 100 per pass) are checked one by one with a 30 second limit each; an error is logged and the pass continues. In the worst case one pass takes 100 configurations x 30 seconds, longer than the tick, and the ticker then skips ticks. A configuration without domains is written as `unverified` with the current time so it does not stay at the head of the NULL-first order. `cmd/webchat-manager` starts one goroutine with a 5 minute ticker and cancels its context on shutdown. The write is conditional and idempotent, so the replicas need no lock; a replica that is slower than the tick skips ticks and passes never overlap in one process. Capacity under normal responses is about 1200 configurations per hour; responding-slowly domains lower it. A pass that cannot keep up turns serving off (2.8) rather than serving stale results. The due query has no index on `tm_domain_check` and scans the table once per tick; the table holds one row per customer configuration. Trigger to revisit: due-query latency or a backlog (add an index in a later migration, or check configurations in parallel).

A failure of any kind is written as `failed` at once, including a timeout or a 5xx response; the next scheduled check or an on-demand check re-evaluates it. Only active configurations are checked periodically; a configuration that becomes active again is checked in the next pass and is not served (`verification_stale`) until then.

### 2.6 RPCs (`listenhandler`, `requesthandler`)

Types live in `models/poppy` with json tags and are marshaled directly (no response DTO); request DTOs live in `pkg/listenhandler/models/request`. The responses combine the stored configuration with derived values but each has one fixed shape; the poppy inside is the same full shape that the L1 `Get` and `GetBySlug` RPCs return (callers decide what to expose).

| RPC | Request | Response |
|---|---|---|
| `GET /v1/poppies/<id>/documents` | `{"customer_id","domain"}` | `Documents{domain, poppy_json, oauth_protected_resource}` (two strings: the exact bytes to publish) |
| `POST /v1/poppies/<id>/domain-check` | `{"customer_id"}` | `DomainCheckResult{poppy, domains[]}`, each domain `{domain, verified, poppy_json_check{verified, reason}, oauth_protected_resource_check{verified, reason}}` in stored order |
| `GET /v1/poppies/slug/<slug>/public-state` | none | `PublicState{serving, reason, poppy, issuer, conversation_endpoint}`; 404 for an unknown, inactive or deleted slug |

Handler interface (unwrapped parameters, no transport DTO):

```go
DocumentsGenerate(ctx context.Context, customerID, id uuid.UUID, domain string) (*poppy.Documents, error)
DomainCheck(ctx context.Context, customerID, id uuid.UUID) (*poppy.DomainCheckResult, error)
PublicState(ctx context.Context, slug string) (*poppy.PublicState, error)
DomainCheckRun(ctx context.Context)
```

`NewPoppyHandler(dbHandler, domainCheckHandler, apiPublicBaseURL string)` parses the base URL once. The current time comes from the existing `utilHandler.TimeNow()` (the tests use `MockUtilHandler`, as the other poppyhandler tests do). Routes: `reqV1PoppiesIDDocuments` = `^/v1/poppies/<uuid>/documents$`, `reqV1PoppiesIDDomainCheck` = `^/v1/poppies/<uuid>/domain-check$`, `regV1PoppiesSlugPublicState` = `^/v1/poppies/slug/([a-z0-9-]{1,63})/public-state$`; request DTOs `V1DataPoppiesIDDocumentsGet{CustomerID, Domain}` and `V1DataPoppiesIDDomainCheckPost{CustomerID}`.

Ownership is by `customer_id` (another customer's id and a missing id are the same 404; an inactive configuration is allowed for `documents` and `domain-check`). A requested domain is normalized and must be one of the configuration's domains, else InvalidArgument `POPPY_DOMAIN_NOT_FOUND` (a syntactically invalid domain gets the same error). `domain-check` errors: `POPPY_ISSUER_UNAVAILABLE` (FailedPrecondition), `POPPY_DOMAIN_CHECK_TOO_FREQUENT` (ResourceExhausted; the last check is less than 30 seconds old; an auxiliary limit because editing the inputs clears `tm_domain_check`), `POPPY_DOMAIN_CHECK_BUSY` (ResourceExhausted; more than 3 on-demand checks are running in this instance, counted after ownership and input validation, so slow customer domains cannot take all RPC consumers), `POPPY_DOMAIN_CHECK_SUPERSEDED` (FailedPrecondition; the configuration changed while it was checked and the result was discarded). The server limit of one on-demand check is 25 seconds, below the client timeout `requestTimeoutLong` (30 seconds). The client methods return the `models/poppy` types and do not import the handler package. The response of the public state carries the full configuration for the calling service only; a public route must build its own response from it and must not return the stored configuration as is.

### 2.7 Update change (`pkg/poppyhandler/db.go`)

The document inputs are `name` (it is the organization name when `organization_name` is empty), `organization_name`, `agent_description` and `domains`. Update reads the old row with `PoppyGetFresh` (ownership and deletion are judged on that row, in a separate `getOwnedFresh`; `getOwned` of the other methods is unchanged), writes an input field only when it differs from the old value, and resets `domain_status` to `unverified` and `tm_domain_check` to NULL in the same write when the effective value of an input differs:

| Field | Written when | Resets the status when |
|---|---|---|
| domains | the normalized set differs (an order-only change is not written; the stored order stays) | the set differs |
| organization_name | the text differs | the effective organization name differs |
| name | the text differs | the effective organization name differs (only when `organization_name` is empty) |
| agent_description | the text differs | the effective description differs |

The other fields (`session_flow_id`, `message_flow_id` always; `status`, `blocked_client_ids` when given) are written as before. Resending an unchanged value therefore never overwrites a newer value written by another request. Update still reads the old row and writes in two steps; two simultaneous Updates are decided by the write that lands last, and every input change resets the status in its own write. Because the published documents must equal the generated ones, a customer who edits the description must publish the new documents and run the check again before the configuration is served.

### 2.8 Public state (`PublicState`)

Order of evaluation: the slug lookup (active and not deleted, else 404) → issuer unavailable (`issuer_unavailable`) → no domains (`no_domains`) → `domain_status` `unverified` (`not_verified`) / `failed` (`verification_failed`) → `verified` with `tm_domain_check` missing, in the future or older than 3 hours (`verification_stale`) → serving. The poppy, issuer and conversation endpoint are filled only when serving. The window of 3 hours is three times the check interval. The base URL is read at start-up; documents published for a different base URL no longer match the generated ones and fail the next check.

### 2.9 Configuration

`API_PUBLIC_BASE_URL` (optional, default `https://api.voipbin.net`, flag `api_public_base_url`). A deployment that serves Poppy on its own domain passes the same value to webchat-manager as to bin-api-manager; the port must be 443 or the configuration cannot be verified (2.2). No other new configuration; the interval, batch size and limits are constants.

### 2.10 Behavior notes

- The check does not follow redirects. A domain that redirects (for example `www.` to the bare domain) fails with `redirect`; each listed domain must serve both documents itself.
- Two configurations may list the same domain. The documents carry the issuer of one configuration, so only the configuration whose issuer the domain publishes can verify; slugs are never reused, so a deleted configuration's issuer cannot be taken over.
- The public routes (a later change) publish the issuer's RFC 8414 metadata, whose `protected_resources` must list `https://<domain>` for every domain of a serving configuration; this change provides the domains through `PublicState`. The metadata URL of an issuer with a path is `https://<host>/.well-known/oauth-authorization-server/poppies/<slug>` (path insertion, RFC 8414), and agents derive the protected-resource metadata URL of the conversation endpoint from its path as well; the public routes of the later change serve the first and answer 404 for the second.

## 3. Files

- `models/poppy/document.go`, `check.go` (types: `Documents`, `DomainCheck`, `DocumentCheck`, `CheckReason`, `DomainCheckResult`, `PublicState`, `PublicStateReason`, effective-value helpers), tests.
- `pkg/domaincheckhandler/main.go` (interface, `mockgen`, the check of one document), `guard.go` (client builder, address check), `compare.go` (token walk and comparison), tests, `mock_main.go`.
- `pkg/poppyhandler/issuer.go`, `document.go`, `domaincheck.go`, `publicstate.go`, `main.go` (interface and constructor), `db.go` (Update), tests, `mock_main.go`.
- `pkg/dbhandler/poppy.go` (3 methods), `main.go` (interface), tests, `mock_main.go`.
- `pkg/listenhandler/main.go`, `v1_poppies.go`, `models/request/v1_poppies.go`, tests (`Test_processRequest` routing table, `Test_NewListenHandler`). The `ListenHandler` interface is unchanged.
- `internal/config/config.go`, `config_test.go`; `cmd/webchat-manager/main.go` (wiring, ticker, shutdown), `run_test.go` and `main_test.go` for the new constructor arguments.
- `bin-common-handler/pkg/requesthandler/webchat_poppy.go`, `main.go`, `webchat_poppy_test.go`, `mock_main.go`.
- `docs/operations.md` (configuration), `docs/domain.md` (entity fields, the three RPCs, the check and state rules), `CLAUDE.md` (configuration and package tables, `pkg/domaincheckhandler`).
- No migration: the columns exist (`domain_status`, `tm_domain_check`, `tm_update`).

## 4. Tests

- Documents: exact expected bytes for a full and an empty-optional configuration, deterministic repeat, exact key set (forbidden keys absent), fallback organization name and description, resource equals `https://<domain>` exactly.
- Guard: address table (every refused range with boundary values, IPv4-mapped forms, allowed public IPv4 and IPv6, port other than 443); the production client refuses `https://localhost/...` through the guard error; refused IP literals and ports are `blocked` without a connection.
- Checker through an httptest TLS server (the dial is redirected to it and the TLS name is set, timeout shortened, everything else the production builder): ok; whitespace and key-order differences pass; extra field, different value, different issuer, string-internal difference, duplicate key at depth, BOM, trailing data, array body, 404 on either document, 3xx, 500, over-size body, slow response, non-JSON.
- Handler: documents (ownership, domain not listed, inactive allowed, issuer unavailable); on-demand check (all pass, one failing domain, no domains, too frequent, busy, superseded, issuer unavailable, inactive allowed); periodic run (due selection, no domains written as unverified, issuer unavailable does nothing, discarded write, per-poppy error continues); public state for every reason, the future-time and 3-hour boundaries, and serving; issuer parsing table; Update table of 2.7 (including the existing L1 cases that change).
- dbhandler (sqlite): `PoppyGetFresh` heals a stale cache; `PoppyUpdateDomainCheck` matches the read value, matches NULL, rejects a changed or deleted row, and sets the cache; the due query's order and filters.
- listenhandler and requesthandler: routes, request decoding, error mapping, response shapes.
- Guard behavior through the guarded client builder against local servers: an environment proxy variable is ignored, HTTP/2 is not negotiated even by a server that offers it, an address refusal is mapped to `blocked` by `Check` and a refused connection (nothing listening) to `unreachable`. A host name that resolves to refused and public addresses is reached through its public addresses only: the dial loop of the standard library offers every resolved address to the `Control` hook one by one, and the hook is covered by the address tests.
- Installation with a base URL on port 8443: `documents` and `domain-check` return `POPPY_ISSUER_UNAVAILABLE`, the periodic run writes nothing, the public state is `issuer_unavailable`.
- Config: default value, environment override.
- Tests follow the repository rules: `Test_` names, a `gomock` controller named `mc`, `reflect.DeepEqual` with `t.Errorf`, no assertion libraries.

## 5. Verification

`go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m` in `bin-webchat-manager` and `bin-common-handler`; build `bin-api-manager` and `bin-conversation-manager` against the regenerated mock; the repository scripts `scripts/check-*.sh` (including `check-test-conventions.sh` and `check-structure-conventions.sh`); `go test -race` for the new packages.
