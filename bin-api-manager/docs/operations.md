# bin-api-manager Operations

## Configuration

Runtime configuration is provided via environment variables, defined in `internal/config/main.go`. **Flags have no effect in `api-manager`**: `internal/config.LoadGlobalConfig()` runs before Cobra parses `argv`. The flags below work only in `api-control`.

| Flag | Env Var | Required | Default | Description |
|------|---------|----------|---------|-------------|
| `--database_dsn` | `DATABASE_DSN` | Yes | — | MySQL connection string |
| `--rabbitmq_address` | `RABBITMQ_ADDRESS` | Yes | — | RabbitMQ address |
| `--redis_address` | `REDIS_ADDRESS` | Yes | — | Redis address |
| `--redis_password` | `REDIS_PASSWORD` | No | `""` | Redis password |
| `--redis_database` | `REDIS_DATABASE` | No | `1` | Redis database index |
| `--jwt_key` | `JWT_KEY` | Yes | — | JWT signing key (HMAC secret) |
| `--gcp_project_id` | `GCP_PROJECT_ID` | No | — | GCP project for storage |
| `--gcp_bucket_name` | `GCP_BUCKET_NAME` | No | — | GCS bucket for media/recordings |
| `--ssl_cert_base64` | `SSL_CERT_BASE64` | Yes | — | Base64-encoded SSL certificate |
| `--ssl_privkey_base64` | `SSL_PRIVKEY_BASE64` | Yes | — | Base64-encoded SSL private key |
| `--prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | No | `/metrics` | Prometheus metrics path |
| `--prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | No | `:2112` | Prometheus listen address |
| — (env var only) | `RATE_LIMIT_AUTH_PUBLIC_RPS` | No | `10` | Rate limit, requests/second per IP, for unauthenticated `/auth/*` routes. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_AUTH_PUBLIC_BURST` | No | `20` | Burst size for `RATE_LIMIT_AUTH_PUBLIC_RPS`. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_AUTH_PROTECTED_RPS` | No | `10` | Rate limit, requests/second per IP, for `/auth/unregister`, `/auth/delegate` and `/auth/boot/refresh`. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_AUTH_PROTECTED_BURST` | No | `20` | Burst size for `RATE_LIMIT_AUTH_PROTECTED_RPS`. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_V1_RPS` | No | `200` | Rate limit, requests/second per IP, for the full authenticated `v1.0` API surface. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_V1_BURST` | No | `400` | Burst size for `RATE_LIMIT_V1_RPS`. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_PROVISIONING_PUBLIC_RPS` | No | `5` | Rate limit, requests/second per IP, for unauthenticated `/provisioning/*` routes (extension QR provisioning). `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_PROVISIONING_PUBLIC_BURST` | No | `10` | Burst size for `RATE_LIMIT_PROVISIONING_PUBLIC_RPS`. `<=0` disables the tier. |
| (env var only) | `RATE_LIMIT_MCP_OAUTH_PUBLIC_RPS` | No | `5` | Rate limit, requests/second per IP, for the unauthenticated `GET /mcpservers/oauth/callback` route. `<=0` disables the tier. |
| (env var only) | `RATE_LIMIT_MCP_OAUTH_PUBLIC_BURST` | No | `10` | Burst size for `RATE_LIMIT_MCP_OAUTH_PUBLIC_RPS`. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_POPPY_PUBLIC_RPS` | No | `10` | Rate limit, requests/second per IP, for the unauthenticated Poppy issuer routes (`/poppies/{poppy_id}/jwks.json`, `/poppies/{poppy_id}/token`, `/poppies/{poppy_id}/revoke`, `/.well-known/oauth-authorization-server/poppies/{poppy_id}`, `/.well-known/oauth-protected-resource/poppies/{poppy_id}/conversations`), one budget across all of them. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_POPPY_PUBLIC_BURST` | No | `20` | Burst size for `RATE_LIMIT_POPPY_PUBLIC_RPS`. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_POPPY_DOCUMENTS_RPS` | No | `30` | Rate limit, requests/second per IP, for the public Poppy document route (`/poppies/{id}/domains/{domain}/documents/{name}`). `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_POPPY_DOCUMENTS_BURST` | No | `60` | Burst size for `RATE_LIMIT_POPPY_DOCUMENTS_RPS`. `<=0` disables the tier. |
| — | (Poppy agent lookup) | — | — | The Poppy conversation routes fetch the client metadata and key set of a personal agent from the agent's own host (outbound `https`, port 443 only, no redirects, 100 KiB per document) and cache them in Redis under `api-manager.poppy_agent.*` for 10 minutes (30 seconds after a failed lookup). Outbound traffic to those hosts must be allowed. At most 6 lookups of agents without a record, 2 refreshes, and 2 lookups per host run at the same time; a lookup that finds no free slot within 2 seconds is answered with `503` and `Retry-After`. |
| — (env var only) | `RATE_LIMIT_POPPY_CONVERSATION_RPS` | No | `30` | Rate limit, requests/second per IP, for the six Poppy conversation routes (`/poppies/{poppy_id}/conversations*`), one budget across all of them. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_POPPY_CONVERSATION_BURST` | No | `60` | Burst size for `RATE_LIMIT_POPPY_CONVERSATION_RPS`. `<=0` disables the tier. |
| — (env var only) | `API_PUBLIC_BASE_URL` | No | `https://api.voipbin.net` | Public base URL of this API, used to build absolute URLs handed to external clients (e.g. the extension provisioning URL). Override for self-hosted deployments. |
| — (env var only) | `RATE_LIMIT_CUSTOMER_V1_RPS` | No | `16.7` | Redis-backed rate limit, requests/second per customer, shared by agent and accesskey identities (tier `v1_customer`, `v1` route group only). `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_CUSTOMER_V1_BURST` | No | `33` | Burst size for `RATE_LIMIT_CUSTOMER_V1_RPS`. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_CUSTOMER_V1_DIRECT_RPS` | No | `50` | Redis-backed rate limit, requests/second per customer, for direct (resource-scoped) identities (tier `v1_customer_direct`). `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_CUSTOMER_V1_DIRECT_BURST` | No | `100` | Burst size for `RATE_LIMIT_CUSTOMER_V1_DIRECT_RPS`. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_CUSTOMER_V1_DELEGATE_RPS` | No | `8.3` | Redis-backed rate limit, requests/second per customer, for delegate identities (tier `v1_customer_delegate`). `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_CUSTOMER_V1_DELEGATE_BURST` | No | `16` | Burst size for `RATE_LIMIT_CUSTOMER_V1_DELEGATE_RPS`. `<=0` disables the tier. |
| — (env var only) | `RATE_LIMIT_CUSTOMER_REDIS_TIMEOUT_MS` | No | `50` | Timeout budget, in milliseconds, for the customer rate limiter's Redis round trip. On timeout the request fails open (proceeds). This is a jitter-tolerant starting value, not a measured p99 — tune after observing production latency. |

SSL certificates are passed as base64-encoded values to allow injection via environment variables without multi-line PEM issues.

### Media stream (pull)

`GET /calls/{id}/media_stream` and `GET /conferences/{id}/media_stream` create an external media on the Asterisk websocket channel (via `bin-call-manager`), then this service dials the returned `media_uri` as a WebSocket client and relays it with the customer connection. There is no listening port and no advertise address. The service must be able to reach the Asterisk websocket port; if it cannot, the pull stream ends with a dial error in the log. Stream state is held in the process of the replica that serves the connection.

The per-customer rate limiter uses a dedicated `*redis.Client` (`cmd/api-manager/main.go`, `runDaemon`), constructed from the same `REDIS_ADDRESS`/`REDIS_PASSWORD`/`REDIS_DATABASE` values as the cache client but connected separately — `pkg/cachehandler` is intentionally not reused for this (see `pkg/ratelimithandler`). Ensure the Redis instance's `maxmemory-policy` is `noeviction` or `volatile-*`; an `allkeys-lru` policy can cause rate-limit keys to be evicted under memory pressure, which degrades to the same fail-open behavior as a Redis timeout.

---

## Prometheus Metrics

Metrics are exposed on the configured listen address (default `:2112/metrics`).

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `api_manager_receive_subscribe_event_process_time` | Histogram | `publisher`, `type` | RabbitMQ event processing latency |
| `auth_delegate_token_issued_total` | Counter | - | Delegate tokens issued (no `api_manager_` prefix) |
| `api_manager_pubsub_dropped_message_total` | Counter | — | In-process pub/sub messages dropped because a subscriber buffer was full |
| `api_manager_rate_limit_allowed_total` | Counter | `tier` | Requests allowed by the rate limiter, by tier (`auth_public`, `auth_protected`, `v1`, `provisioning_public`, `mcp_oauth_public`, `poppy_public`, `poppy_sign_in`, `poppy_documents`, `poppy_conversation`, and per customer `v1_customer`, `v1_customer_direct`, `v1_customer_delegate`) |
| `api_manager_rate_limit_rejected_total` | Counter | `tier` | Requests rejected (429) by the rate limiter, by tier |
| `api_manager_builder_timeout_total` | Counter | - | Assistant builder requests that ended with a deadline. Measured against the 55 second RPC wait, and it also counts the caller's own request context running out; a cancel is not counted. Does not match ai-manager's `llm_error` count, which is measured against `ai_builder_llm_timeout_seconds` |
| `api_manager_builder_circuit_open_total` | Counter | - | Assistant builder chat requests refused because the circuit to ai-manager was open (chat only; a refused status check is shown as available=false and is not counted here) |
| `api_manager_flow_builder_timeout_total` | Counter | - | Flow builder requests that ended with a deadline. Same measurement as `api_manager_builder_timeout_total` (the 55 second RPC wait; a cancel is not counted), kept as a separate series so the two builders can be told apart |
| `api_manager_flow_builder_circuit_open_total` | Counter | - | Flow builder chat requests refused because the circuit to ai-manager was open. The circuit is per RPC queue, so it is shared with every other ai-manager RPC, the Assistant builder included |
| `api_manager_poppy_sms_send_total` | Counter | `result` | Attempts to send a Poppy sign-in code: `sent` (accepted by the message service), `refused_number`, `failed`, `limit_unavailable` |
| `api_manager_poppy_sms_limit_total` | Counter | `limit` | Sends a limit refused: `resend`, `phone_hour`, `phone_day`, `address_hour`, `address_day`, `config_day`, `flow` |
| `api_manager_poppy_email_send_total` | Counter | `result` | Attempts to send a Poppy sign-in code by email: `sent` (accepted by the email service; delivery is not confirmed), `refused_destination`, `failed`, `limit_unavailable` |
| `api_manager_poppy_email_limit_total` | Counter | `limit` | Email sends a limit refused: `resend`, `email_hour`, `email_day`, `address_hour`, `address_day`, `config_day`, `flow` |
| `api_manager_poppy_sign_in_page_total` | Counter | `mode`, `screen`, `error`, `note` | Sign-in pages served, reloads included |
| `api_manager_poppy_sign_in_flow_total` | Counter | `mode` | Sign-in flows started |
| `api_manager_poppy_sign_in_total` | Counter | `mode`, `result` | `approved`, `declined`, `failed` (the storage did not answer the decision, or refused it for no known reason) |
| `api_manager_poppy_token_total` | Counter | `grant_type`, `result` | Answers of the token endpoint: `issued`, an OAuth error code or `error` |
| `api_manager_poppy_device_authorization_total` | Counter | `result` | Answers of the device authorization endpoint |
| `api_manager_poppy_request_auth_total` | Counter | `result` | Checks of the personal agent of conversation requests |
| `api_manager_poppy_event_streams_open` | Gauge | - | Open Poppy event streams of the process |
| `api_manager_poppy_event_stream_rejected_total` | Counter | `reason` | Requests for an event stream that got none: `limit`, `stopping` |

The Poppy metrics and the logs that give numbers per configuration or agent are described in [plans/2026-12-23-poppy-metrics-design.md](plans/2026-12-23-poppy-metrics-design.md).

Note: an HTTP request-latency histogram and a WebSocket-connection-count gauge were previously (incorrectly) documented here; neither is registered anywhere in `bin-api-manager` and both have been removed from this table.

Circuit-breaker metrics for each RabbitMQ RPC target are also registered under the `api_manager_*` namespace by `bin-common-handler/pkg/requesthandler`. See [docs/patterns/circuit-breaker.md](../../docs/patterns/circuit-breaker.md).

---

## Common Failure Modes

### Backend Service Unavailable

**Symptom:** `503 REQUEST_TIMEOUT` responses for specific resource groups (e.g., all `/calls/*` fail but `/agents/*` succeed). After the circuit breaker opens, most routes return `500 INTERNAL` at once instead.

**Cause:** The corresponding backend manager is down or not consuming from RabbitMQ.

**Diagnosis:**
1. Check RabbitMQ queue depth for the affected service: `bin-manager.<service>.request` queue filling up indicates the consumer is down.
2. Check the backend service logs: `docker compose -p bin-call-manager logs --since 1h call-manager`.
3. Check circuit-breaker metrics — if `api_manager_circuitbreaker_state{target="bin-manager.<service>.request"}` is `1` (open), RPC calls are failing fast.

**Resolution:** Restart the affected backend service container. The circuit breaker lets one probe request through 30 seconds after it opened and closes when the probe succeeds.

### Authentication Failures

**Symptom:** `401 AUTHENTICATION_REQUIRED` or `401 INVALID_CREDENTIALS` for requests that should be valid.

**Cause options:**
- JWT token expired (fixed lifetimes: 7 days for a login token, 4 hours for a direct token, 8 hours for a delegate token)
- JWT signing key mismatch (JWT_KEY environment variable changed)
- Accesskey expired or deleted
- Cookie/header not set correctly

**Diagnosis:**
- Check that `JWT_KEY` matches the key used to issue the token.
- Decode the JWT (e.g., jwt.io) and verify that the `expire` claim (a UTC time string) is in the future.
- For accesskeys: query the database for the key and check `tm_expire`, `tm_delete`.

### Account Frozen (403 ACCOUNT_FROZEN)

**Symptom:** Authenticated requests return `403 ACCOUNT_FROZEN` across all endpoints.

**Cause:** The customer account has been frozen (the customer scheduled the account deletion with `POST /auth/unregister`, or a platform admin froze it).

**Resolution:** The response body includes `deletion_scheduled_at` and `recovery_endpoint`. The customer cancels the deletion with `DELETE /auth/unregister`, or contacts support.

### RabbitMQ Backpressure

**Symptom:** Requests succeed but with high latency (1-5s+); eventually timeout.

**Cause:** RabbitMQ is overloaded or backend service is processing slowly.

**Diagnosis:**
- Check RabbitMQ management UI for queue depths and consumer counts.
- Check circuit-breaker state metrics.

### Rate Limiting

**Symptom:** Requests return `429 RATE_LIMIT_EXCEEDED` (with a `Retry-After` header in seconds; `details[].limited_by` is `ip` or `customer`).

**Cause:** The customer exceeded a per-customer tier (`RATE_LIMIT_CUSTOMER_*`, `lib/middleware/customer_ratelimit.go`), or the client IP exceeded one of these per-IP, in-memory token-bucket tiers enforced by `lib/middleware/ratelimit.go`:

| Tier | Routes | Default | Runs before |
|------|--------|---------|-------------|
| `auth_public` | Unauthenticated `/auth/*` (login, signup, password reset, email-verify, email-verify-resend, boot) | 10 req/s, burst 20 | (no auth) |
| `auth_protected` | `/auth/unregister`, `/auth/delegate`, `/auth/boot/refresh` | 10 req/s, burst 20 | `Authenticate()` |
| `v1` | Entire authenticated `v1.0` API surface | 200 req/s, burst 400 | `Authenticate()` |
| `provisioning_public` | Unauthenticated `/provisioning/*` (extension QR provisioning) | 5 req/s, burst 10 | (no auth) |
| `mcp_oauth_public` | Unauthenticated `GET /mcpservers/oauth/callback` | 5 req/s, burst 10 | (no auth) |
| `poppy_public` | Unauthenticated Poppy issuer routes (`/poppies/{poppy_id}/jwks.json`, `/poppies/{poppy_id}/token`, `/poppies/{poppy_id}/revoke`, `/.well-known/*/poppies/*`), one shared budget | 10 req/s, burst 20 | (no auth) |
| `poppy_sign_in` | Poppy sign-in pages and device authorization (`/poppies/{poppy_id}/authorize`, `/device_authorization`, `/device`), values of `poppy_public` | 10 req/s, burst 20 | (no auth) |
| `poppy_documents` | Public Poppy document route (`/poppies/{id}/domains/{domain}/documents/{name}`) | 30 req/s, burst 60 | (no auth) |
| `poppy_conversation` | Poppy conversation routes (`/poppies/{poppy_id}/conversations*`), one shared budget; the Session check runs after it | 30 req/s, burst 60 | (`Poppy-Session` header) |

`POST /auth/email-verify-resend` additionally carries a per-account 60s cooldown and a 5-per-day cap enforced in bin-customer-manager (keyed on `customer_id`), because the per-IP tier alone cannot stop a distributed mailbomb against one address.

Both per-account limits live in Redis under `email_verify_resend_cd:<customer_id>` (the 60s cooldown) and `email_verify_resend_n:<customer_id>` (the 24h counter), defined in `bin-customer-manager/pkg/cachehandler/handler.go`. Deleting those two keys immediately unblocks an account — that is the manual lever when a user legitimately cannot get a verification email through. Note that the cap is keyed on the account, not on the requester, so it is externally exhaustible: anyone who knows an address can burn that account's 24h resend budget with five unauthenticated requests. That is the deliberate tradeoff which stops a distributed mailbomb, and this key deletion is the documented recovery for the victim.

Resend outcomes are observable via `customer_manager_email_verify_resend_total{status=...}` with statuses `no_target`, `lookup_error`, `cooldown`, `cap`, `send_error` and `success`. A rising `cooldown`/`cap` ratio against a flat `success` is the signature of an address being hammered.

Each tier is independently tunable via the `RATE_LIMIT_*` environment variables in the Configuration section above; setting a tier's RPS or burst to `<=0` disables it (unlimited pass-through) — this is the safe rollback lever if a limit turns out to be too aggressive. The variables are not in `komodo/docker-compose.yml`, so a change takes a compose change and a deploy.

**Important caveats:**
- **Per replica, not global.** The per-IP limiter is in-memory per replica, not Redis-backed. A single client IP's effective ceiling scales with replica count and load-balancer hashing — it is not a hard global ceiling. Do not treat the documented defaults as an exact contractual number.
- **Client IP depends on the Cloudflare header.** `c.ClientIP()` trusts `CF-Connecting-IP` (see `cmd/api-manager/main.go`). If a request reaches a replica without that header (e.g. direct access bypassing Cloudflare), the IP falls back to the raw connection IP, which could be a shared LB/node address — collapsing many distinct clients into one bucket. This is the most likely real-world trigger for an unexpected rate-limit incident from this change.
- **This is a blast-radius safety valve, not a per-customer anti-abuse quota.** Per-IP bucketing cannot distinguish customers behind a shared NAT/proxy, and a determined abuser can rotate IPs. The Redis-backed `RATE_LIMIT_CUSTOMER_*` tiers limit per customer on the `v1.0` routes.
- **A disabled tier's allowed/rejected ratio reads as 0/0, not "0 = healthy."** Both `api_manager_rate_limit_allowed_total{tier}` and `api_manager_rate_limit_rejected_total{tier}` are pre-initialized to 0 at startup for every per-IP tier (including disabled ones), so a disabled tier shows no allowed traffic either — don't read that as "no traffic is flowing."

**Diagnosis:**
- Check `api_manager_rate_limit_rejected_total{tier=...}` and `api_manager_rate_limit_allowed_total{tier=...}` to see which tier is rejecting and how it compares to allowed volume.
- If legitimate traffic is being rejected, raise (or temporarily disable) the affected tier's `RATE_LIMIT_*_RPS`/`RATE_LIMIT_*_BURST` env vars in `komodo/docker-compose.yml` and deploy.

### OpenAPI Schema Drift

**Symptom:** Requests succeed but response fields are missing or have wrong types; API validator tests fail.

**Cause:** Backend service `WebhookMessage` struct changed but `bin-openapi-manager/openapi/openapi.yaml` was not updated.

**Resolution:** Compare the backend service's `models/<entity>/webhook.go` against the OpenAPI schema. Update the schema and regenerate. See `bin-openapi-manager/CLAUDE.md` for the full procedure.

---

### Poppy event streams

`GET /poppies/{poppy_id}/conversations/{id}/events` with `Accept: text/event-stream` holds a request open for up to 5 minutes. Per process: 256 streams, 64 per agent `client_id`, 4 per conversation; a request over a limit gets the JSON answer. Each stream reads the events from bin-conversation-manager once a second. The values are code defaults.

* A proxy in front of the service must not buffer `text/event-stream` answers, and its idle timeout has to be well above the keep-alive interval (15 seconds).
* A write of a stream that does not return within 60 seconds closes the TCP connection of the request, with every request on that connection.
* On a termination signal the process ends the open streams (at most 2 seconds) before it exits.

## Debugging Guide

### Check service health

```bash
# Health check via api-control CLI
docker exec bin-api-manager-api-manager-1 ./api-control health

# Check metrics endpoint
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' bin-api-manager-api-manager-1):2112/metrics" | grep api_manager
```

### Trace a specific request

All error responses include a `request_id` field in the JSON envelope, and every response carries it in the `X-Request-Id` header. The ID is not written to the service logs and is not sent to the backend services, so search the logs by the resource ID.

```bash
# Grep logs by resource ID
docker compose -p bin-api-manager logs --since 1h api-manager | grep <resource-uuid>
```

### Check RabbitMQ queue status

```bash
# In the RabbitMQ container
docker exec <rabbitmq-container> rabbitmqctl list_queues name messages consumers

# Key queues to watch:
# bin-manager.call-manager.request
# bin-manager.flow-manager.request
# bin-manager.agent-manager.request
# (etc for each backend service)
```

### Check circuit breaker state

```bash
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' bin-api-manager-api-manager-1):2112/metrics" | grep circuitbreaker_state
```

States: `0` = closed (healthy), `1` = open (failing fast), `2` = half-open (probing).

### Reproduce auth issues locally

```bash
# Decode JWT claims (without verification)
echo "<jwt_token>" | cut -d. -f2 | base64 -d | jq .

# Key claims to check:
# expire: expiry time (UTC string)
# type: "agent", "direct" or "delegate"
# agent.customer_id: customer UUID
# agent.permission: permission bitmask
```

---

## Key Dependencies

| Dependency | Purpose |
|-----------|---------|
| `gin-gonic/gin` | HTTP router and middleware |
| `golang-jwt/jwt` | JWT parsing and validation |
| `go-redis/redis` | Redis client (via cachehandler) |
| `amqp091-go` | RabbitMQ client (via bin-common-handler) |
| `cloud.google.com/go/storage` | GCS for recordings and media files |
| `oapi-codegen` (build tool) | Generates `gens/openapi_server/gen.go` from OpenAPI spec |

### System prerequisites

None. The service is pure Go (no cgo); the internal pub/sub is the in-process `pkg/pubsubhandler` package.

---

## Deployment (Komodo)

Komodo-managed (VOIP-1362, Tier 5 — final service in the install/→Komodo
rollout, migrated last per plan given this service's blast radius: the
sole public HTTP/WebSocket entry point, JWT auth). Deployed via
`.circleci/scripts/render-image-tag.sh` + `.circleci/scripts/komodo-api-deploy.sh`
from `komodo/docker-compose.yml`.

**Fundamentally different cutover from every other `bin-*-manager`
service in this rollout**: every other service communicates purely over
RabbitMQ RPC, so a new Komodo container and the old `install/` container
could both run as competing consumers on the same queue simultaneously —
zero-downtime overlap. `bin-api-manager` instead serves public HTTPS
traffic directly; `install/`'s `docker-compose.yml.dist` publishes it to
the host at `0.0.0.0:8443:443`. Two containers cannot both bind the same
host port, so the RabbitMQ-style overlap trick does not apply here.

**Resolution — route through Caddy instead of publishing a host port**:
`monorepo-etc`'s `infra-caddy` already reverse-proxies `api.voipbin.net`
to this service over the `production` network. `infra-caddy/config/Caddyfile`
finds the replicas by the Compose service name `api-manager` (dynamic A-record
lookup, port 443). The Komodo compose file therefore:
- Has **no `ports:` block at all** — reachable only via Caddy inside
  `production`, never a host-published port.
- Still self-terminates TLS (`SSL_CERT_BASE64`/`SSL_PRIVKEY_BASE64` from
  the already-existing `[[BIN_MANAGER__SSL_CERT_API_BASE64]]`/
  `[[BIN_MANAGER__SSL_PRIVKEY_API_BASE64]]` secrets) — Caddy connects to
  it over HTTPS, same as it does for `hook-manager`.
- Has **no `container_name`**: Compose rejects a fixed name together with
  `deploy.replicas > 1`. The containers are named
  `bin-api-manager-api-manager-<n>`.

**Cutover sequence (short downtime, by design — see VOIP-1362)**:
This cutover is done; the steps are kept as a record. The container had the
fixed name `voipbin-api-manager` at that time.

1. Deploy this Stack via CI. The new `voipbin-api-manager` container
   starts and can be fully verified (DB/Redis/RabbitMQ connectivity, TLS
   cert load, GCP credential load) **with zero live-traffic impact** —
   Caddy is still pointed at the old `voipbin-api-mgr` the whole time.
2. Once verified, get explicit go-ahead for the actual cutover window,
   then: stop/remove the old `voipbin-api-mgr` container → merge/deploy
   the companion `monorepo-etc` Caddyfile PR (new target
   `voipbin-api-manager`) → confirm `api.voipbin.net` responds again.
   The downtime window is exactly the gap between those two steps, not
   the whole migration.
3. Comment out (not delete) the `api-manager` block in the live
   `install/docker-compose.yml` on <prod-host>, same as every other
   migrated service, to prevent a `container_name`/host-port collision on
   a future host rebuild.

**GCP credential file**: same Docker Compose environment-sourced
`secrets:` block as `bin-storage-manager` — see that service's
`docs/operations.md` for the full mechanism. `GCP_SA_JSON` comes from
`komodo/environment.env`, passed as `komodo-api-deploy.sh`'s 3rd
argument.

**`SSL_PRIVKEY_BASE64` env var name note**: `internal/config/main.go`
binds `SSL_PRIVKEY_BASE64`, and the Komodo compose file uses the same
name.

No healthcheck block: distroless (`gcr.io/distroless/static-debian12`),
same as every other distroless `bin-*-manager` service (VOIP-1342 pilot
established the fleet-standard `wget` healthcheck can never pass on this
image).
