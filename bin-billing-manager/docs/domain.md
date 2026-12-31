# bin-billing-manager — Domain

## Domain Entities

### Account

Represents the financial account for a customer. One account per customer.

| Field | Type | Description |
|-------|------|-------------|
| `id` | UUID | Primary key |
| `customer_id` | UUID | Owning customer |
| `status` | string | `active`, `frozen`, `deleted` |
| `plan_type` | string | `free`, `basic`, `professional`, `unlimited` (bypasses balance checks) |
| `balance_credit` | int64 | Credit balance in micros (1 USD = 1,000,000) |
| `balance_token` | int64 | Token balance |
| `payment_type` | string | `prepaid` or empty |
| `payment_method` | string | `credit card` or empty |
| `tm_delete` | timestamp | Soft-delete time (NULL = active) |

### Billing

A billing record created for each billable event. Immutable after finalization.

| Field | Type | Description |
|-------|------|-------------|
| `id` | UUID | Primary key |
| `customer_id` | UUID | Owning customer |
| `account_id` | UUID | Associated billing account |
| `reference_id` | UUID | ID of the resource billed (call, message, number) |
| `reference_type` | string | `call`, `call_extension`, `sms`, `mms`, `email`, `number`, `number_renew`, `speaking`, `recording` and the top-up, adjustment and Paddle types of `models/billing/billing.go` |
| `status` | string | `progressing`, `end` (`pending` and `finished` are declared but never set) |
| `rate_token_per_unit`, `rate_credit_per_unit` | int64 | Rate per unit in tokens and in credit micros |
| `billable_units` | int | Number of units billed (minutes for calls, speaking and recordings) |
| `amount_token`, `amount_credit` | int64 | Signed ledger change: usage and a Paddle refund are negative, a top-up is positive |
| `tm_delete` | timestamp | Soft-delete time (NULL = active) |

Default unit costs (defined in `models/billing/cost_type.go`):
- PSTN call: $0.01 per minute; virtual number call: 1 token or $0.001 per minute; extension call: free
- SMS: $0.01 per message; email: $0.01 per message
- MMS: $0.03 per message (provisional; `DefaultCreditPerUnitMMS`)
- Number: $5.00 per number purchase and per renewal
- TTS and recording: 3 tokens or $0.03 per minute

### FailedEvent

Persisted retry queue for billing operations that could not be applied downstream. Hard-deleted (not soft-deleted) after successful retry.

| Field | Type | Description |
|-------|------|-------------|
| `id` | UUID | Primary key |
| `status` | string | `pending`, `retrying`, `exhausted` |
| `event_data` | JSON | Serialized billing event payload |
| `retry_count` | int | Number of retry attempts |

## Key Business Rules

### Unlimited-Plan Bypass

Accounts with `plan_type = unlimited` pass every balance check unless the account is frozen or deleted:
```
if account.PlanType == unlimited → IsValidBalance = true (usage is still deducted)
```
No other plan type has this behavior.

### Balance Deduction Order

For every plan, the balance is deducted only after the billable event concludes. Normally:
1. `call_progressing` → create billing record with status `progressing` (no deduction yet)
2. `call_hangup` → update billing record with final duration → deduct from account balance

A call whose metadata carries `provider_diagnosis=true` (a provider diagnosis real call, an admin operation test, set only by bin-route-manager's diagnosis runner) is not billed: neither event creates a billing record.

For number purchases and renewals, SMS, MMS and email, deduction is immediate on event receipt.

### Event Order and Idempotency

Events of one call, recording or speaking session are processed by several workers and replicas, so they can arrive in any order, overlap or repeat.

- A resource has ended when its body says so: `tm_hangup` (call), `tm_end` (recording), `speaking_stopped` or a `speaking_started` with status `stopped` (speaking). Such an event creates the record if it does not exist yet, then ends it.
- A resource that never started (no `tm_progressing`, no `tm_start`) gets no record.
- `speaking_stopped` never creates a record. Without one it fails and is retried until `speaking_started` has been processed. A session that did not start is not billed.
- A `speaking_stopped` older than the `tm_update` of the `speaking_started` that created the record is ignored: the session was started after that stop request. Not when the event has `tm_end`: the call or confbridge ended (or the session was deleted) at that time, so the billing ends there, with no usage when it is before the billing start.
- One record per `(reference_type, reference_id)`. The loser of a concurrent create continues with the winner's record.
- The charge and the status change run in one transaction that locks the account row, then the billing row. A free call is ended by a single update conditioned on the record not being ended. Neither does anything for an ended record, and no event is published for it.
- A database error while looking a record up fails the event, so it is retried.

### Billing Event Processing

The `subscribehandler` handles these events:

| Publisher | Event | Action |
|-------------|-------|--------|
| `call-manager` | `call_progressing` | Create billing record (`progressing`) |
| `call-manager` | `call_hangup` | Finalize billing record (creating it first if needed), deduct balance |
| `message-manager` | `message_created` | Create billing record, deduct balance |
| `call-manager` | `recording_started` | Create billing record (`progressing`) |
| `call-manager` | `recording_finished` | Finalize billing record (creating it first if needed), deduct balance |
| `number-manager` | `number_created` | Create billing record, charge number cost (not for a virtual number) |
| `number-manager` | `number_renewed` | Create billing record, charge renewal cost (not for a virtual number) |
| `customer-manager` | `customer_created` | Create billing account |
| `customer-manager` | `customer_deleted` | Soft-delete billing account |
| `customer-manager` | `customer_frozen` | Set the billing accounts to `frozen` |
| `customer-manager` | `customer_recovered` | Set the frozen billing accounts to `active` |
| `tts-manager` | `speaking_started` | Create billing record (`progressing`) |
| `tts-manager` | `speaking_stopped` | Finalize billing record, deduct balance |
| `email-manager` | `email_created` | Create one billing record per destination, deduct balance |

### Paddle Integration

Paddle webhooks drive subscription lifecycle:
- Transaction completed → top up the credit balance, or renew the token allowance when it belongs to a subscription
- Subscription created/updated → set plan type on account
- Subscription canceled → set plan type to `free`

Paddle webhook handler logs follow the **External Event & Webhook Processing Logs** convention (Info level for receipt, processing start, and success; Error on failure) with fields: `event_id`, `transaction_id`, `subscription_id`, `customer_id`, `plan_type`, `amount_micros`, `token_allowance`.

### Access Control

Authorization is enforced by `bin-api-manager`, not by this service. `/billing_account` and `/billings` require `CustomerAdmin`; `/billing_accounts` requires `ProjectSuperAdmin`. Manager-level users do not have access.

### Soft Deletes

Both `billing_accounts` and `billing_billings` tables use `tm_delete` for soft deletes. It is NULL for active records.

### Cache Strategy

Redis caches account lookups. The database is the source of truth. The cached account is written again from the database after every mutation (balance changes, payment info updates).

Billing records are cached only when ended. A record that is not ended is always read from the database.
