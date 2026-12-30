# bin-registrar-manager — Domain

## Domain Entities

### Extension

A SIP endpoint for an individual user within a customer account. Creating an extension provisions three Asterisk PJSIP records, one by one without a transaction.

| Field | Type | Notes |
|-------|------|-------|
| `id` | UUID | Primary key (bin-manager DB) |
| `customer_id` | UUID | Owning customer |
| `username` | string | SIP username |
| `password` | string | SIP auth password |
| `extension` | string | Dialable extension within the customer realm |
| `domain_name` | string | SIP domain (customer-specific subdomain of `domain_name_extension`) |
| `tm_create` | timestamp | |
| `tm_update` | timestamp | |
| `tm_delete` | timestamp | Soft-delete time; NULL while active |

**Asterisk tables provisioned per extension:**

| Table | Purpose |
|-------|---------|
| `ps_endpoints` | Endpoint config (codec, context, auth reference) |
| `ps_aors` | Address of Record — maps SIP URI to registration |
| `ps_auths` | Authentication credentials |

The three Asterisk records share the same identifier, `<extension>@<realm>`.

### Trunk

A SIP trunk for carrier or provider connections. Supports basic authentication (username/password), IP-based authentication, or both simultaneously.

| Field | Type | Notes |
|-------|------|-------|
| `id` | UUID | Primary key |
| `customer_id` | UUID | Owning customer |
| `name` | string | Human-readable label |
| `domain_name` | string | Carrier SIP domain (validated: `^([a-zA-Z]{1})([a-zA-Z0-9\-\.]{1,30})$`) |
| `username` | string | SIP username (basic auth; optional) |
| `password` | string | SIP password (basic auth; optional) |
| `allowed_ips` | []string | IP allowlist (IP-based auth; optional) |
| `tm_create` | timestamp | |
| `tm_update` | timestamp | |
| `tm_delete` | timestamp | Soft-delete sentinel |

### CustomerDomain

The customer's SIP domain mapping (VOIP-1385): one row per customer linking the customer to its domain label and full realm (`<label>.<domain_name_extension>`). Owned table: `registrar_customer_domains`. Internal-only entity — no WebhookMessage; users see the domain only through `Extension.domain_name`.

| Field | Type | Notes |
|-------|------|-------|
| `customer_id` | UUID | Primary key (bin-manager DB) |
| `domain_label` | string | Unique. Short form: 4-char base36 lowercase, crypto-random; reserved labels (`pstn`, `sip`, `echo`, `reg`, `www`, `api`) excluded. Legacy form: the 36-char customer uuid string (backfilled rows, and NEW rows while `domain_short_label_enabled` is `false`) until the migration batch rewrites them |
| `realm` | string | Unique. Full SIP realm, e.g. `ab12.reg.voipbin.net`. Redis-cached (realm -> row) for the incoming-call lookup |
| `tm_create` | timestamp | |
| `tm_update` | timestamp | |

No `tm_delete`: rows are hard-deleted on `customer_deleted` (deliberate deviation from sibling registrar tables — a pure mapping row has no soft-delete consumer).

**Lifecycle:** created on `customer_created` (idempotent ensure), lazily at the first extension create as a fallback, deleted on `customer_deleted`. New-row shape follows `domain_short_label_enabled` (default `false`: uuid label/realm; `true` — the production setting since the short-domain cutover — a fresh 4-char base36 label). Label collisions on the unique index are retried with a freshly generated label. The `domain-migrate` batch always writes short labels, independent of the flag.

### Contact (SIP Registration)

A read-only view of an active SIP registration. Read from Asterisk `ps_contacts` on every request.

| Field | Type | Notes |
|-------|------|-------|
| `id` | string | Asterisk contact key |
| `uri` | string | Registered contact URI (SIP URI with IP/port/transport) |
| `expiration_time` | int | When the registration expires (Unix time) |
| `endpoint` | string | References the `ps_endpoints` entry |
| `via_addr` | string | Client IP address (NAT traversal) |
| `via_port` | int | Client port |

## Key Business Rules

1. **Two-database writes**: Creating or deleting an extension touches the bin-manager DB and three Asterisk tables (`ps_endpoints`, `ps_aors`, `ps_auths`). The writes are not one transaction and a failure does not roll back the earlier ones, so a failed create can leave Asterisk rows behind (see [operations.md](operations.md)).

2. **Domain name assignment**: Extensions use the customer's CustomerDomain realm (`<label>.<domain_name_extension>`, table-backed via `customerdomainhandler`). Trunks use a custom domain validated by regex. Base domain names are set globally at startup via `common.SetBaseDomainNames()`.

2a. **Extension `domain_name` serving rule (VOIP-1385, post-cutover)**: the exposed `domain_name` is always the FULL realm. The read path serves `realm` when set, otherwise the stored `domain_name` column as-is. Every active row carries a realm since the short-domain cutover; NULL-realm rows belong to deleted/expired customers only, so there is no computed fallback. New creates store the full realm in the column.

3. **Trunk domain uniqueness**: Each trunk's `domain_name` must be unique within the platform (it forms the SIP realm of the trunk).

4. **Trunk auth modes**: A trunk may use basic auth, IP auth, or both. This service does not check that one is set.

5. **No contact caching**: Active SIP registrations are never cached. Asterisk writes `ps_contacts` directly and does not reliably notify this service of a change, so every lookup reads the table.

6. **Cascading delete**: When a `customer_deleted` event is received, all trunks and all extensions (with their Asterisk resources) of that customer are deleted, and the customer's CustomerDomain row is hard-deleted afterwards.

7. **Soft deletes on bin-manager tables**: The `extensions` and `trunks` tables use `tm_delete` sentinel. Asterisk tables do not use soft deletes — Asterisk records are hard-deleted.

8. **Extension number uniqueness**: Extension numbers must be unique within the customer's domain (enforced at DB level).

9. **Event payloads**: extension and trunk events carry the `password` key with an empty value (`WithoutPassword()` on both models). RPC responses keep the password.
