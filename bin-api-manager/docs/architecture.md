# bin-api-manager Architecture

## Component Overview

`bin-api-manager` is the sole HTTP/REST API gateway for the entire VoIPbin platform. It receives all external REST requests and fans them out to ~30 backend services via RabbitMQ RPC. Business logic lives entirely in the backend services — this service owns authentication, authorization, and protocol translation.

```mermaid
graph TD
    Client["External Client (HTTPS)"] --> APIMgr["bin-api-manager\n(REST Gateway, port 443)"]
    APIMgr --> RMQ["RabbitMQ RPC Bus"]
    RMQ --> CallMgr["bin-call-manager"]
    RMQ --> FlowMgr["bin-flow-manager"]
    RMQ --> AgentMgr["bin-agent-manager"]
    RMQ --> ConferenceMgr["bin-conference-manager"]
    RMQ --> QueueMgr["bin-queue-manager"]
    RMQ --> BillingMgr["bin-billing-manager"]
    RMQ --> AIMgr["bin-ai-manager"]
    RMQ --> OtherMgrs["... ~24 other managers"]

    APIMgr --> WS["WebSocket clients\n(/ws, /service_agents/ws)"]
    APIMgr --> WebhookMgr["bin-webhook-manager\n(webhook delivery)"]
    APIMgr --> MediaStream["Media stream relay\n(Asterisk websocket channel to customer WebSocket)"]
    APIMgr --> Pubsub["in-process pub/sub\n(pkg/pubsubhandler)"]
```

### Main Structural Packages

| Package | Location | Purpose |
|---------|----------|---------|
| `server/` | HTTP handlers | Implements the generated `openapi_server.ServerInterface`; one file per resource group |
| `pkg/servicehandler/` | Business delegation | Auth check + RabbitMQ RPC fan-out; one file per resource type |
| `pkg/dbhandler/` | Data access | Holds the MySQL and Redis connections; the interface has no methods, so this service reads and writes no table |
| `pkg/cachehandler/` | Redis cache | Extension provisioning tokens, Poppy agent identities, client assertions and sign-in flows, send limits |
| `pkg/subscribehandler/` | Event consumption | Declares this replica's queue and consumes webhook-manager-published events dispatched to it; does not itself bind any exchange |
| `pkg/websockhandler/` | WebSocket fan-out | Pushes events to authenticated WebSocket clients |
| `pkg/streamhandler/` | Media stream (pull) | Creates the external media on the Asterisk websocket channel, dials it and relays it with the customer WebSocket through `bin-call-manager/pkg/streamrelay` (media modes json and binary, control messages start, stop, clear, mark) |
| `pkg/pubsubhandler/` | In-process pub/sub | Broker + per-WebSocket subscribers; prefix-matched event fan-out from subscribehandler to WebSocket connections |
| `lib/middleware/` | HTTP middleware | Per-IP rate limiting, JWT/accesskey authentication, customer frozen check |
| `lib/logmask/` | Log credential masking | Masks `accesskey`, `token`, the Poppy token parameters, `user_code`, `state` and the Poppy browser cookie (query and cookies) in the gin access log and panic recovery dump |
| `gens/openapi_server/` | Generated code | oapi-codegen output from `bin-openapi-manager/openapi/openapi.yaml` |

### Code Generation

Server code is generated from `bin-openapi-manager/openapi/openapi.yaml` using `oapi-codegen`. The OpenAPI spec is the single source of truth for the public API contract. To regenerate:

```bash
cd ../bin-openapi-manager && go generate ./...
cd ../bin-api-manager && go generate ./...
```

Never hand-edit `gens/openapi_server/gen.go`.

---

## Middleware Stack

Requests pass through the following middleware layers before reaching a handler:

1. **TLS termination** — SSL certificates loaded from base64-encoded environment variables at startup (`SSL_CERT_BASE64`, `SSL_PRIVKEY_BASE64`).

2. **CORS** — Configured in Gin to allow cross-origin requests from every origin.

3. **Request ID injection** — A unique request ID is attached to each request and returned in the `X-Request-Id` response header and in error envelopes. It is not written to the service logs.

4. **Rate limiting, per-IP** (`lib/middleware/ratelimit.go`) — Per-IP, in-memory token-bucket limiting, applied per route group before authentication (`auth_public`, `auth_protected`, `v1`, `provisioning_public`, `poppy_public`, `poppy_sign_in`, `poppy_documents`, `poppy_conversation` tiers). See [operations.md](operations.md#rate-limiting) for tier defaults, disable semantics, and caveats.

5. **JWT / Accesskey authentication** (`lib/middleware/authenticate.go`, `Authenticate()`) — Parses credentials and stores the resulting `*auth.AuthIdentity` in the gin context (`auth_identity`) before any protected handler runs. `Authenticate()` does **not** by itself enforce account status — see step 7. See [auth.md](auth.md) for details.

6. **Rate limiting, per-customer** (`lib/middleware/customer_ratelimit.go`, `CustomerRateLimit()`) — **`v1` route group only** (not `authProtected`). Redis-backed GCRA limiter (`pkg/ratelimithandler`, wrapping `redis_rate`), global across all server instances, keyed by `ratelimit:{tier}:{customer_id}` using the identity populated by step 5. Tiers: `v1_customer` (agent + accesskey, shared bucket), `v1_customer_direct`, `v1_customer_delegate`. Fails open on a Redis error/timeout (50ms budget) — abuse protection only, not billing/entitlement enforcement. Runs *before* the frozen-account check (step 7) so a rate-limited request never pays for the `CustomerRawSelfGet` RPC. See [operations.md](operations.md#rate-limiting) for tier defaults.

7. **Customer frozen check** (`lib/middleware/authenticate.go`, `EnforceAccountStatus()`) — After authentication (and, for the `v1` group, after per-customer rate limiting), if the customer account status is `frozen`, all requests except `DELETE` and `POST /auth/unregister` are rejected with `403 ACCOUNT_FROZEN` (`expired` and `deleted` accounts are rejected too, see [auth.md](auth.md#customer-frozen-check)). `authProtected` chains `Authenticate() → EnforceAccountStatus()` directly (unchanged order); `v1` chains `Authenticate() → CustomerRateLimit() → EnforceAccountStatus()`.

8. **Direct token resource scope** (`lib/middleware/direct_resource_scope.go`, `DirectResourceScope()`) — **`v1` route group only.** For direct tokens, compares the `:id` path parameter against the token's `AllowedResourceID` and rejects a mismatch with `403`. Non-direct identities pass through untouched; routes with no path parameter pass through to the handler-side overwrite. Fail-closed on any route that has parameters but no `:id`. Must be registered before `RegisterHandlersWithOptions`, since gin snapshots a group's handler chain at route-registration time. See [auth.md](auth.md#direct-token-auth).

9. **Handler dispatch** — Routes to the concrete `server/` handler, which calls `pkg/servicehandler/`.

Public endpoints (no authentication required):
- `POST /auth/signup`
- `POST /auth/boot`
- `POST /auth/email-verify`
- `POST /auth/email-verify-resend`
- `POST /auth/password-forgot`
- `GET/POST /auth/password-reset`
- `GET /provisioning/extension` — SIP softphone (Linphone) remote-provisioning XML, redeemed by a
  short-lived token issued from `POST /v1.0/extensions/:id/provisioning-token`. Registered on the
  same shared engine as every other route, but `gin.Default()` was replaced with `gin.New()` +
  `logmask.Middlewares(SkipPaths: [...])` (gin Logger + Recovery with `accesskey`/`token` value
  masking) so this path's `token` query parameter is excluded from the access log. The handler
  emits its own token-free structured log line instead.
  See [routing.md](routing.md#provisioning) and [operations.md](operations.md#rate-limiting)
  (`provisioning_public` tier).
- `GET /.well-known/oauth-authorization-server/poppies/:poppy_id`, `GET /poppies/:poppy_id/jwks.json`,
  `POST /poppies/:poppy_id/token`, `POST /poppies/:poppy_id/revoke`, `GET /.well-known/oauth-protected-resource/poppies/:poppy_id/conversations` —
  Poppy issuer routes, registered on the engine without the `/v1.0` prefix in `server/poppy_public.go`
  (`RegisterRoutes`) and covered by one `poppy_public` rate limit middleware. The public document route is registered in `server/poppy_public_documents.go` (`RegisterDocumentRoutes`) under the `poppy_documents` tier. The six conversation routes are registered in `server/poppy_conversation.go` (`RegisterConversationRoutes`) under the `poppy_conversation` tier; the `Poppy-Session` header is verified by `pkg/poppysession` and the agent's key set is cached in Redis. The events route also answers as a server-sent event stream (`server/poppy_stream.go`, `pkg/servicehandler/poppy_stream.go`), which polls the event read once a second; the server is built by `server.NewHTTPServer`, whose `ConnContext` keeps the connection for the streams. A Poppy that does not serve
  is answered with `404 RESOURCE_NOT_FOUND`. Token and revocation requests authenticate the agent with a client assertion (`pkg/poppysession`, the same guarded lookup and cache; the `jti` is kept in Redis); the sign-in storage and the signing are in bin-poppy-manager. The sign-in pages and the device authorization endpoint are registered in `server/poppy_pages.go` (`RegisterSignInRoutes`, `poppy_sign_in` tier, embedded templates in `server/poppypages/`); the flows are in `pkg/servicehandler/poppy_signin*.go`, their state and send limits in Redis (`pkg/cachehandler/poppy_signin.go`). See [routing.md](routing.md#poppy).

---

## Backend Services

Each resource group in the REST API maps to one (or occasionally two) backend services. `pkg/servicehandler/` holds the mapping. Requests are dispatched via `bin-common-handler/pkg/sockhandler` which wraps the RabbitMQ RPC protocol.

### How requests reach backend services

1. HTTP request arrives and passes middleware.
2. `server/<resource>.go` handler parses the request and calls `serviceHandler.<ResourceAction>(ctx, agent, ...)`.
3. `pkg/servicehandler/<resource>.go` performs permission checks (`hasPermission`), then calls `h.reqHandler.<ServiceV1ResourceAction>(ctx, ...)`.
4. `reqHandler` (from `bin-common-handler/pkg/requesthandler`) sends an RPC message to the target service's queue.
5. The backend service processes the request and replies; the reply is forwarded as the HTTP response.

### Backend service groups

| REST Domain | Backend Service | Notes |
|------------|----------------|-------|
| `/auth/*` | `bin-agent-manager`, `bin-customer-manager`, `bin-direct-manager` | Login and password reset, signup and unregister, direct tokens. The JWT is issued by api-manager itself |
| `/customer`, `/customers/*` | `bin-customer-manager` | Singular = self-service; plural = admin-only |
| `/agents/*` | `bin-agent-manager` | Agent CRUD, permissions, status |
| `/extensions/*`, `/trunks/*` | `bin-registrar-manager` | SIP extensions and trunks |
| `/calls/*`, `/groupcalls/*` | `bin-call-manager` | Call lifecycle, hold/mute/recording/TTS |
| `/campaigns/*`, `/campaigncalls/*`, `/outplans/*` | `bin-campaign-manager` | Outbound campaign management |
| `/conferences/*`, `/conferencecalls/*` | `bin-conference-manager` | Conference rooms |
| `/queues/*`, `/queuecalls/*` | `bin-queue-manager` | ACD queues |
| `/flows/*`, `/activeflows/*` | `bin-flow-manager` | IVR flow definition and execution |
| `/billings/*`, `/billing_account/*`, `/billing_accounts/*` | `bin-billing-manager` | Billing records and account balance |
| `/numbers/*`, `/available_numbers` | `bin-number-manager` | DID/phone number provisioning |
| `/messages/*` | `bin-message-manager` | SMS/messaging |
| `/emails/*` | `bin-email-manager` | Email channel |
| `/contacts/*` | `bin-contact-manager` | Contact directory |
| `/conversations/*`, `/conversation_accounts/*` | `bin-conversation-manager` | Omnichannel conversation threads |
| `/ais/*`, `/aicalls/*`, `/aisummaries/*`, `/aimessages/*` | `bin-ai-manager` | AI agents, AI call sessions, summaries |
| `/rags/*` | `bin-rag-manager` | Retrieval-augmented generation knowledge bases |
| `/transcribes/*`, `/transcripts` | `bin-transcribe-manager` | Speech-to-text transcription |
| `/speakings/*` | `bin-tts-manager` (pipecat) | Text-to-speech speaking sessions |
| `/storage_accounts/*`, `/storage_files/*` | `bin-storage-manager` | File/media storage (GCS) |
| `/service_agents/push_devices/*` | `bin-push-manager` | Agent push device tokens (register, delete); the token is never returned |
| `/service_agents/me/push_settings`, `/service_agents/me/push_mutes/*` | `bin-push-manager` | Agent push notification settings (kinds on or off, muted chats) |
| `/tags/*` | `bin-tag-manager` | Resource tagging |
| `/teams/*` | `bin-ai-manager` | AI teams |
| `/timelines/*` | `bin-timeline-manager` | Event timeline and SIP analysis |
| `/outdials/*` | `bin-outdial-manager` | Outbound dialing lists |
| `/providers/*`, `/providercalls/*` | `bin-route-manager` | SIP trunk providers |
| `/transfers` | `bin-transfer-manager` | Call transfer |
| `/routes/*` | `bin-route-manager` | Routing rules |
| `/recordings/*`, `/recordingfiles/*` | `bin-call-manager` + storage | Recording metadata and file retrieval |
| `/outbound_config`, `/outbound_configs/*` | `bin-call-manager` | Outbound call configuration |
| `/accesskeys/*` | `bin-customer-manager` | API access key CRUD |
| `/aggregated-events` | `bin-timeline-manager` | Event aggregation |
| `/service_agents/*` | various (agent-scoped proxy) | Agent-facing subset of resources with scoped auth |
| `/ws` | local (websockhandler) | WebSocket upgrade; real-time event push to clients |

Event re-emission: `pkg/subscribehandler/` only ever receives events published by `bin-webhook-manager` -- both the legacy fanout-envelope shape (`processEventWebhookManagerWebhookPublished`) and the VOIP-1258 topic-routing-keyed shape (`processEventWebhookManagerRoutingKeyedEvent`), gated on `m.Publisher == ServiceNameWebhookManager`; every other publisher is silently ignored (`default: return`). The actual topic-exchange binding is owned by `pkg/websockhandler/`'s `scopeRefCount` (VOIP-1258 §9), which dynamically `QueueBind`/`QueueUnbind`s this replica's queue against `bin-manager.webhook-manager.event.topic` per active client subscription scope -- not a static list of backend manager event queues.

Duplicate suppression: webhook-manager publishes one message per routing key of a logical event and puts the same `event_id` (on the `sock.Event` envelope, not in the payload) on every message when there are two or more keys. `processEventWebhookManagerRoutingKeyedEvent` passes the whole topic set and the id to `PubHandler.Publish` once; each WebSocket subscriber matches any of the topics and delivers once, and remembers the delivered ids (at most 1024, 30 seconds) to skip the other messages of the same event. A message without an id is always delivered.
