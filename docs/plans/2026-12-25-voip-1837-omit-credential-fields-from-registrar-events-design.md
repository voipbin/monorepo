# Omit credential fields from registrar events (VOIP-1837)

## Goal

Extension and trunk events of bin-registrar-manager carry the `password` key with an empty value. RPC responses are unchanged.

## Decision

- `Extension` and `Trunk` each get `WithoutPassword()`, which returns a shallow copy of the same type with `Password` set to `""`.
- Every publish call passes that copy: extension and trunk created, updated, deleted, and the `extension_updated` event of `registrar-control domain-migrate` and `domain-migrate-rollback`.
- A test parses the non-test Go sources of the service (not `vendor/`). It fails when a `PublishEvent*` or `PublishWebhook*` selector is used other than as a direct call whose last argument is a `WithoutPassword()` call, and when it finds fewer than the 7 existing calls.
- `docs/domain.md` states the rule. `docs/dependencies.md` replaces its statement that the service publishes no events with the list of published events.

Unchanged: JSON tags, the other event fields, event types, routing keys (the copy keeps the type and the id), RPC responses (the handlers still return the original value), the database.

## Alternatives not taken

- `json:"-"` on the model: RPC responses use the same struct and need the password.
- A separate event struct: a second field list that can drift from the model.
- A wrapper around the notify handler in this service: it needs wiring at every construction site and the handler tests would bypass it.
- A change in the shared notify handler: it affects every service.

## Verification

- Tests marshal the published value at each of the 7 publish sites and check that `password` is empty, the rest of the JSON equals the original, and the source value still has its password.
- The full verification workflow of bin-registrar-manager.
