# bin-number-manager — Domain

## Domain Entities

### Number

A purchased phone number owned by a customer, with routing configuration for inbound calls and messages.

| Field | Type | Description |
|-------|------|-------------|
| `id` | UUID | Primary key |
| `customer_id` | UUID | Owning customer |
| `number` | string | E.164 formatted phone number (e.g. `+12025551234`) |
| `name` | string | Human-readable label |
| `detail` | string | Description |
| `status` | string | `active`, `deleted` |
| `type` | string | `normal` or `virtual` |
| `call_flow_id` | UUID | Flow to invoke when an inbound call arrives on this number |
| `message_flow_id` | UUID | Flow to run for each inbound SMS on this number, except while the conversation is assigned to an agent |
| `provider_name` | string | `telnyx` or `twilio`; empty for a virtual or a registered number |
| `tm_delete` | timestamp | Soft-delete time (NULL = active) |

### AvailableNumber

A phone number available for purchase from a provider. Returned by search queries; not persisted.

| Field | Type | Description |
|-------|------|-------------|
| `number` | string | E.164 phone number |
| `country` | string | ISO country code (e.g. `US`, `GB`) |
| `provider_name` | string | Source provider |

### ProviderNumber

In-memory result of a purchase; it is not stored. The number row keeps the provider's own reference in `provider_reference_id`, which the release uses.

| Field | Type | Description |
|-------|------|-------------|
| `ID` | string | Provider's internal ID for the number |
| `Status` | string | Status of the number |
| `T38Enabled`, `EmergencyEnabled` | bool | Provider features |

## Key Business Rules

### Provider Strategy

The code knows a fixed set of providers (`providerhandler` registry: `telnyx`, `twilio`). A provider has a row in `number_providers` only after an admin changed it; without a row it uses the registry defaults (telnyx: enabled, priority 10; twilio: disabled, priority 20) and its credential from the environment (a provider is usable only when its secret variable holds a value). Adding a provider means adding a registry entry and an implementation of the provider interface (search, purchase, release, tag update); no migration is needed.

Provider capabilities:

| | Telnyx | Twilio |
|---|---|---|
| Search | yes (the only provider used for the customer search) | implemented (local numbers that need no address) but not used by the search |
| Purchase | order, then a lookup of the number | one `POST` that answers with the number sid; needs `sid` and `trunk_sid` in the config |
| Release | by the provider reference id | by the number sid (`PN...`) |
| Tag update | tags | none (a no-op; Twilio has no tags) |

Twilio is disabled by default. Twilio numbers carry the account `sid` in the API path, so release and search need a well formed `sid` too (`AC` and 32 hex digits).

Purchase (`POST /v1/numbers`) after the balance check:
1. The usable providers that can purchase are tried in ascending `priority` (ties by name). A provider is usable when it is enabled and has its secret variable (`TELNYX_API_KEY`, `TWILIO_AUTH_TOKEN`) set and the required `config` keys exist, in the row or in the config variable (Telnyx: `connection_id`; Twilio: `sid` and `trunk_sid`).
2. Fallback to the next provider happens only when the provider definitively refused the order (`ErrPurchaseRejected`: for Telnyx and Twilio HTTP 400, 401, 403, 404, 422; for Telnyx also an order whose status is `failure`; for Twilio also a request that was not sent because the number or the `trunk_sid` is malformed). Any other failure (network error, timeout, 408, 409, 429, 5xx, a redirect, a success answer that cannot be read or has no valid number sid, a failed lookup after the order) may have created an order, so the purchase stops with `ErrPurchaseUnconfirmed` and the log carries `PURCHASE_UNCONFIRMED`. An operator checks the provider, and may disable the provider to route around it.
3. A fallback only helps when the next provider holds the same number; the available number search is Telnyx only. The number a customer picked is a Telnyx stock, so an enabled Twilio with priority 1 usually refuses (Twilio error 21422, HTTP 400) and the purchase falls back to Telnyx at the cost of one more request. A Twilio number needing an address or a bundle (errors 21631, 21649) is refused the same way.
4. The number is recorded with the provider that sold it. If the registration fails, the number is released at that provider (`ROLLBACK_RELEASE_FAILED` in the log when the release fails too).

Release (`DELETE /v1/numbers/{uuid}`, renewal without balance, customer deletion) uses the number's own `provider_name`, whether or not that provider is enabled. A provider that has no usable credential makes the release fail and keeps the record. During a renewal run, a number that could not be released is left out of the rest of that run.

### Provider Settings (`number_providers`)

One row per provider that an admin changed: `provider_name` (key), `enabled`, `priority` (lower is tried first), `config` (non-secret values such as the Telnyx `connection_id` and `profile_id`), and the audit columns `updated_by` and `tm_update`. The table still has the legacy secret columns (`secret_ciphertext`, `key_version`, `secret_updated_by`, `tm_secret_update`); the code neither reads nor writes them. The admin view adds `has_secret`, `credential_source` (`env` or `none`) and `usable`. `has_secret` and `credential_source` follow the effective secret (the secret variable); `config` is the row config only. A config key the row does not have is filled from its variable when the credentials are used (`TELNYX_CONNECTION_ID`, `TELNYX_PROFILE_ID`, `TWILIO_ACCOUNT_SID`), the row value wins.

The public admin API (`/number_providers`) returns `provider.WebhookMessage` (`models/provider/webhook.go`), produced by `Info.ConvertWebhookMessage()`: the same fields as the admin view, never a secret or a ciphertext.

### Number Lifecycle

```
[available at provider]
        ↓ POST /v1/numbers
    active (stored in DB)
        ↓ DELETE /v1/numbers/{uuid}
    [released to provider] (soft-deleted in DB)
```

### Billing Integration

Before purchasing a number, `numberhandler` validates that the customer has sufficient balance via RPC to `bin-billing-manager`. After successful purchase, it publishes a `number.EventTypeNumberCreated` event so billing-manager can charge the account.

On renewal (`POST /v1/numbers/renew`), the same balance check and charge cycle repeats.

### Flow Routing

- `call_flow_id`: when an inbound call arrives on this number (via Kamailio/SIP), the call-manager uses this flow ID to route the call.
- `message_flow_id`: when an inbound SMS arrives, conversation-manager runs this flow, except while the conversation is assigned to an agent.
- Both can be updated independently via `PUT /v1/numbers/{uuid}/flow_ids`.

### Cascading Deletions (SubscribeHandler)

The `subscribehandler` consumes events to maintain referential integrity:

| Publisher | Event | Action |
|-------|-------|--------|
| `customer-manager` | `customer_deleted` | Release all numbers owned by the customer |
| `flow-manager` | `flow_deleted` | Clear `call_flow_id` / `message_flow_id` on affected numbers |

### Soft Deletes

Numbers use `tm_delete` for soft deletes. It is NULL for active records. Released numbers are soft-deleted; the provider's own number is released via API before the soft-delete.

### Cache Strategy

Redis caches number lookups by UUID. Mutations rewrite the cached number. Cache-first for reads; MySQL is source of truth.

### Event Publishing

| Event | Trigger |
|-------|---------|
| `number.EventTypeNumberCreated` | Number purchased successfully |
| `number.EventTypeNumberUpdated` | Flow ids, name, detail or metadata changed |
| `number.EventTypeNumberRenewed` | Number renewed (internal event, no webhook) |
| `number.EventTypeNumberDeleted` | Number released/deleted |

`bin-billing-manager` consumes the created and the renewed event to apply charges.
