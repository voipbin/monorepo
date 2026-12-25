# Reload the webhook account after a customer event (VOIP-1839)

## Problem

On `customer_created` and `customer_updated`, the subscribe handler builds the cached account
(`webhook.account:<id>`, 24h) from the values in the event body, so the account depends on which
fields the event carries. `bin-customer-manager` is the source of truth for the webhook settings,
and the account should come from there. Customer event logging is also narrowed to identifiers and
sizes.

## Goals

1. The event supplies only the customer id. The webhook URI, method and signing key come from
   `bin-customer-manager`.
2. No customer event log line holds the event body, the account or a key, on success or failure.
3. A failure to process the event, including a failed cache delete, is logged as an error.

## Non-goals

Any change in `bin-customer-manager` or `bin-common-handler`, a `customer_deleted` subscription, a
new cache key name, locking or versioning of the cache, and a change to what `SendWebhookToURI` does
when the account lookup fails.

## Design

The handler deletes the cached account. The next send misses the cache and `accountHandler.Get`
reads the customer over RPC, the path that already exists for a cold cache.

```
customer event -> read id -> delete webhook.account:<id>
next webhook   -> cache miss -> CustomerV1CustomerGet -> cache set -> send
```

Rejected: reading the customer over RPC inside the event handler. Events are not retried, so a
failed read would leave the old URI and key cached for up to 24h.

The handler parses only the `id` field. A missing or nil id is an error, because deleting the nil
key would report success and leave the stale entry. Parse errors are replaced by a fixed message,
since a decoder error can quote the value it failed on.

The log fields of a received event are limited to publisher, type and data length. The customer id
is added after it is parsed.

## Accepted limits

- After a customer update, each send that arrives before the cache is filled again costs one RPC. If
  that RPC fails, both send paths behave as they already do on any cache miss. This change does not
  alter that.
- A lookup that is in progress during the delete can store the previous values again, until they
  expire or the customer changes again.
- Entries written before the rollout, or by an instance of the previous version during it, stay until
  they expire or the customer changes again.
- If `bin-customer-manager` failed to refresh its own cache, the reload returns the previous values.
- If the delete fails, the previous entry stays until it expires. The failure is logged.

## Implementation

| File | Change |
|---|---|
| `pkg/cachehandler/main.go`, `handler.go` | Add `AccountDelete(ctx, id uuid.UUID) error` using `cachehelper.DelSerialize` on the key `AccountSet` writes |
| `pkg/dbhandler/main.go`, `account.go` | Add `AccountDelete(ctx, id uuid.UUID) error`, forwarding to the cache |
| `pkg/accounthandler/main.go`, `account.go` | Replace `UpdateByCustomer` with `Delete(ctx, customerID uuid.UUID) error`, forwarding to the store and returning its error |
| `pkg/subscribehandler/main.go` | Add `eventLogFields(m)` (publisher, type, data_len) and use it in `processEvent` instead of the `message` field |
| `pkg/subscribehandler/customermanager.go` | Parse `id` only, reject a parse failure or nil id with a fixed message, call `accountHandler.Delete` |
| mocks | Regenerate with `go generate` |
| `CLAUDE.md`, `docs/architecture.md`, `docs/domain.md` | Describe the delete and reload behaviour, remove the `customer_deleted` invalidation claim and the names that do not exist in the request flow |

Handler shape:

```go
log := logrus.WithFields(eventLogFields(m)).WithField("func", "processEventCSCustomerCreatedUpdated")

e := struct {
    ID uuid.UUID `json:"id"`
}{}
if err := json.Unmarshal([]byte(m.Data), &e); err != nil {
    // the decoder error is dropped: it can quote a value of the event body
    log.Errorf("Could not parse the customer id of the event.")
    return fmt.Errorf("could not parse the customer id of the event")
}
if e.ID == uuid.Nil {
    log.Errorf("The event has no customer id.")
    return fmt.Errorf("the event has no customer id")
}
log = log.WithField("customer_id", e.ID)

if err := h.accountHandler.Delete(ctx, e.ID); err != nil {
    log.Errorf("Could not delete the cached account. err: %v", err)
    return fmt.Errorf("could not delete the cached account: %w", err)
}
```

A delete error
comes from the Redis client and holds no event value. A delete of a key that is not there succeeds.

## Tests

- `pkg/subscribehandler/customermanager_reload_test.go` (new file, uses only API that exists before
  the change, so adding this one file to the previous code compiles and fails on assertions): the
  real cache handler on miniredis, the real db and account handlers and a mock request handler.
  - Reload: seed an old entry, process a created or updated event whose URI, method and key all
    differ from the RPC response (with and without `webhook_secret`), then `Get` must return the RPC
    values, with exactly one RPC.
  - Logs: success, broken JSON, a value in `id` that is not a uuid, a missing id, and a failing
    cache command (miniredis error). `logtest.New` captures at debug level; `AssertAbsent` checks
    every entry for canaries from the event body, the seeded account and the key. Each failure path
    must log at error level. The field keys of every entry stay within an allowlist, because an event
    object in a field does not render its body in the capture.
- `customermanager_test.go`: rewritten to expect `Delete` from the mock account handler, including a
  delete that fails.
- Unit tests of the new delete methods in `cachehandler`, `dbhandler` and `accounthandler`. The
  `UpdateByCustomer` tests are removed.
