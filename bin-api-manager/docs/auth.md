# bin-api-manager Authentication & Authorization

## Authentication Flow

All authentication logic lives exclusively in `bin-api-manager`. Backend services never validate tokens or check ownership — they trust that api-manager has already done so.

### Credential Sources

The middleware (`lib/middleware/authenticate.go`) looks for a JWT first, then for an access key:

1. **JWT**: cookie `token`, then query parameter `?token=<jwt>`, then header `Authorization: Bearer <jwt>`
2. **Access key**: cookie `accesskey`, then query parameter `?accesskey=<key>`

An access key is never read from a header. If a request carries both, the JWT is used.

If no credential is found, the request is rejected with `401 AUTHENTICATION_REQUIRED`.

### Token Types

There are two credential types, handled by separate code paths:

#### JWT Tokens (Bearer tokens)

JWT tokens are issued by three endpoints: `POST /auth/login` (agent login with username and password, 7 days), `POST /auth/boot` (direct token from a direct hash, 4 hours) and `POST /auth/delegate` (delegate token for a platform superadmin, 8 hours). The token contains a `type` claim:

| JWT `type` | Issued by | Identity Type | Used by |
|-----------|-----------|--------------|---------|
| `"agent"` (or missing) | `POST /auth/login` | Agent token, contains an `amagent.Agent` struct | Human users via admin/talk UIs |
| `"direct"` | `POST /auth/boot`, `POST /auth/boot/refresh` | Direct token, contains a `DirectScope` struct | Visitors of a public direct link (AI, AI team, webchat widget) |
| `"delegate"` | `POST /auth/delegate` | Delegate token, contains `customer_id`, `sub`, `aud` and `jti` | Platform superadmin acting as customer admin of one customer |

After parsing:
1. If `type == "agent"` or the claim is missing: the embedded `amagent.Agent` is extracted and set as the auth identity.
2. If `type == "direct"`: the embedded `DirectScope` is extracted and set as the auth identity.
3. If `type == "delegate"`: `aud` must be `voipbin-api`, and a `DelegateScope` is built from `customer_id`, `sub` and `jti`.
4. Any other type is rejected.

#### Access Keys

Access keys are persistent API credentials stored by `bin-customer-manager`. They are validated by:
1. Hashing the key with SHA-256 and looking up the hash with an RPC to `bin-customer-manager` (`AccesskeyRawGetByToken`).
2. Checking `TMExpire`: reject if expired.
3. Checking `TMDelete`: reject if soft-deleted.

An access key acts with `PermissionCustomerAdmin` of its customer.

### Customer Frozen Check

After successful authentication, `EnforceAccountStatus` checks the customer account status:
- `frozen`: rejected with `403 PERMISSION_DENIED` / `ACCOUNT_FROZEN`. The error details include `deletion_scheduled_at`, `deletion_effective_at`, and `recovery_endpoint`.
- `expired`: rejected with `403 PERMISSION_DENIED` / `ACCOUNT_EXPIRED`. The error details include `recovery_endpoint`.
- `deleted`: rejected with `403 PERMISSION_DENIED` / `ACCOUNT_DELETED`.
- If the customer lookup fails, the request is allowed (fail open).
- **Exceptions** (the check is skipped):
  - `DELETE /auth/unregister`
  - `POST /auth/unregister`
  - Requests from agents with `PermissionProjectSuperAdmin`
  - Direct token requests

---

## Authorization Model

### Architecture

```
External Client → bin-api-manager (Auth Layer) → bin-<service>-manager (Business Logic)
```

bin-api-manager is the sole authorization enforcement point. Backend services receive RPC calls and return data without performing any customer_id checks or JWT validation.

### Two-Level Handler Pattern

Every resource follows this pattern in `pkg/servicehandler/`:

```go
// Private helper — fetch resource, no permission check
func (h *serviceHandler) resourceGet(ctx context.Context, resourceID uuid.UUID) (*Resource, error) {
    return h.reqHandler.ServiceV1ResourceGet(ctx, resourceID)
}

// Public method — permission check + WebhookMessage conversion
func (h *serviceHandler) ResourceGet(ctx context.Context, a *auth.AuthIdentity, resourceID uuid.UUID) (*ResourceWebhookMessage, error) {
    r, err := h.resourceGet(ctx, resourceID)
    if err != nil {
        return nil, err
    }
    if !h.hasPermission(ctx, a, r.CustomerID, amagent.PermissionCustomerAdmin) {
        return nil, serviceerrors.ErrPermissionDenied
    }
    return r.ConvertWebhookMessage(), nil
}
```

**Exception:** a handful of methods intentionally skip the `hasPermission` check because they are internal-only (no public HTTP route) and self-scoped (they always operate on the caller's own `a.CustomerID`, never a caller-supplied target), making a permission gate both unnecessary and counterproductive — e.g. `CustomerRawSelfGet`, used exclusively by the frozen-account auth middleware, which must be able to check ANY authenticated non-direct identity, not just permission-holding ones. Self-scoping (no target parameter) is what keeps these safe; do not add a target-ID parameter to a permission-free method.

### Permission Levels

Permissions are bit flags defined in `bin-agent-manager/models/agent/`. Key levels:

| Permission Constant | Meaning |
|--------------------|---------|
| `PermissionCustomerAgent` | Customer-level agent (uses the `/service_agents/*` endpoints) |
| `PermissionCustomerAdmin` | Customer-level admin (owns all customer resources) |
| `PermissionCustomerManager` | Can manage resources within the customer |
| `PermissionProjectSuperAdmin` | Platform-level superadmin (bypasses frozen check, can access all customers) |

Most endpoints allow `PermissionCustomerAdmin | PermissionCustomerManager`. Access key, `/billing_account` and `/billings` endpoints, and updates of the own customer, require `PermissionCustomerAdmin` only. `/customers` and `/billing_accounts` require `PermissionProjectSuperAdmin`.

### How `hasPermission` Works

```
hasPermission(ctx, identity, resourceCustomerID, requiredPermission)
```

- If the identity has `PermissionProjectSuperAdmin` → allowed regardless of customer ID.
- If `identity.CustomerID == resourceCustomerID` AND the identity has one of the required permission bits → allowed. An agent uses its own permission. Access keys and delegate tokens count as `PermissionCustomerAdmin`. Direct tokens have no permission.
- If `requiredPermission` is `PermissionAll`, any agent of the customer is allowed.
- Otherwise → denied.

This means agents can only access resources belonging to their own customer, unless they are a platform superadmin.

### Service Agent Auth (scoped tokens)

`/service_agents/*` endpoints use the same JWT validation but with a narrower scope. The agent identity is the authenticated agent; resources are automatically scoped to `agent.CustomerID`. These endpoints are intended for the agent-facing UI (talk.voipbin.net, square-talk).

**CRITICAL: `square-talk` (and any other Agent-facing frontend) MUST call ONLY `/service_agents/*` paths — never the top-level `/<resource>` path directly, even if the top-level path's permission bitmask happens to allow Agent-level access.** This is a deliberate API-surface separation, not an accident of history:

- **Top-level `/<resource>` endpoints** (e.g. `/transcribes`, `/contacts`) are the Admin/Manager-facing surface (`square-admin`). Their `hasPermission(...)` checks commonly hardcode `PermissionCustomerAdmin|PermissionCustomerManager` and are free to change that bitmask over time to fit admin-console needs.
- **`/service_agents/<resource>` endpoints** are the dedicated Agent-facing surface. They exist as their own path + servicehandler function (e.g. `ServiceAgentContactList`, `ServiceAgentTranscribeList`) specifically so their permission model (`amagent.PermissionAll`, i.e. "any authenticated agent of this customer") can evolve independently of the Admin/Manager surface's needs.

**Do NOT "fix" a missing Agent-facing capability by relaxing the top-level endpoint's permission bitmask instead of adding the missing `/service_agents/<resource>` endpoint.** That shortcut collapses the two intentionally-separate surfaces into one, makes future permission changes on the Admin surface risk silently breaking the Agent-facing app (and vice versa), and violates the frontend's own architectural contract (square-talk's CLAUDE.md/skill states it uses `service_agents/*` only). If a `service_agents/<resource>` endpoint doesn't exist yet for a capability an Agent-facing app needs, add it as a new resource (new OpenAPI path file, new `ServiceAgent*` servicehandler function reusing the existing private `resourceGet`/`resourceList` helpers, new `server/service_agents_<resource>.go` handler) — do not touch the top-level endpoint's permission check. See `bin-openapi-manager/CLAUDE.md`'s "Adding a Service Agent (Agent-facing) resource" section for the concrete checklist, and `pkg/servicehandler/serviceagent_transcribe.go` for a worked example (adds `ServiceAgentTranscribeList`/`ServiceAgentTranscribeStart` alongside the pre-existing Admin/Manager-gated `TranscribeList`/`TranscribeStart`, without changing the latter).

### Direct Token Auth

Direct tokens (`type == "direct"`) carry a `DirectScope` that specifies which resources the token may access. They are issued by `POST /auth/boot`, which is unauthenticated by design: the direct hash is embedded in a public page, so anyone who loads that page can obtain one.

Because every visitor of the same public link gets the same `ResourceType`/`ResourceID` (the parent AI or widget), those fields cannot separate one anonymous visitor from another. `AllowedResourceID` does: it is a fresh UUID minted at boot, before the resource exists, and the resource created with that token is forced to take it.

`DirectScope` fields:

| Field | Purpose |
|---|---|
| `CustomerID`, `ResourceType`, `ResourceID` | The parent resource the link points at. Shared by every visitor. |
| `AllowedResourceTypes` | Which kinds of resource this token may create or touch. |
| `AllowedResourceID` | The one resource instance this token may act on. Per visitor. |
| `DirectID`, `HashFingerprint` | Let `POST /auth/boot/refresh` re-check the direct record. Hash regeneration is how a leaked link is revoked, and it rotates only the hash, so a lookup keyed on customer or resource would not detect it. |
| `BootExpire` | Absolute ceiling on the boot session, copied verbatim across refreshes so refreshing cannot walk it forward. |
| `ScopeVersion` | Raising `servicehandler.DirectScopeVersionCurrent` invalidates every outstanding direct token at once. |

Enforcement is in three places:

1. `buildJWTIdentity` (`lib/middleware/authenticate.go`) rejects tokens with no binding or an outdated scope version. It is the single choke point for every direct entry path: the `v1.0` group, the `authProtected` group and the WebSocket upgrade.
2. `DirectResourceScope` (`lib/middleware/direct_resource_scope.go`) compares the `:id` path parameter against the binding, and is fail-closed on any route shape it does not recognise. It must be registered on the `v1.0` group **before** `RegisterHandlersWithOptions`, because gin snapshots the handler chain at route-registration time.
3. Handlers whose target is in the body or query overwrite the client's value with the binding rather than comparing it, so there is no check to forget and no per-route registry of which field is the target.

`DirectScope` deliberately carries no `omitempty`: the predicates above are on the value, not on key presence, so a token minted before resource binding is rejected rather than read as absent.

### External Response Policy

All handlers that return resource data MUST call `.ConvertWebhookMessage()` on the internal model before returning it. This strips internal-only fields (`PodID`, `PasswordHash`, etc.) that must not be exposed externally.

RST struct documentation (`docsdev/source/*_struct_*.rst`) MUST match the `WebhookMessage` fields, not the internal model struct. See `models/<entity>/webhook.go` in each backend service for the authoritative field list.
