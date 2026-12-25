# Fix create and edit mismatches (VOIP-1830)

## Goal

Server behavior matches what create and edit requests say, for contact addresses, AI voice activity detection, resource ID validation, conference timeout, agent update, RAG update, WhatsApp account update and the contact address list filters.

## 1. Contact addresses (bin-contact-manager, bin-common-handler, bin-api-manager)

### 1.1 Name and detail

`ContactV1AddressUpdate` and `ContactV1ContactAddressUpdate` copy `name` and `detail` into the request when the key is present. An empty string clears the value; an omitted key keeps it.

### 1.2 Value checks (contacthandler, every write path)

- `target`, `name`, `detail` longer than 255 characters: `INVALID_ARGUMENT` (400), reason `ADDRESS_FIELD_TOO_LONG`. Applies to contact create, address add, unresolved create and update. Contact create checks before it writes anything.
- An update that sets `target` to an empty string (after normalization): 400, `ADDRESS_TARGET_INVALID`.
- `CreateUnresolvedAddress` normalizes tel and email targets like the linked paths do. An unresolved update normalizes by the stored type, like a linked update.
- Addresses with an unsupported type in a contact create are still skipped, and so are addresses whose target is empty after normalization (an empty row would make a later create answer a misleading 409).

### 1.3 Primary

The reset of the previous primary moves into the transaction that writes the row: `AddressCreateTx` resets before it inserts a primary row that has a contact. `AddressUpdate` already resets inside its transaction. `AddAddress`, `UpdateAddress` and `Create` no longer call `AddressResetPrimary` themselves. A failed write keeps the previous primary.

A contact create is one transaction, so concurrent creates of neighbouring targets can deadlock on gap locks. It retries up to 10 times with a random, growing wait, unlike the 3 immediate retries of a single address write.

### 1.4 Atomic contact create

New `dbhandler.ContactCreateWithRelations(ctx, contact, addresses, tagIDs)` writes the contact, its addresses (with ownership periods) and its tag assignments in one transaction. Duplicate tag IDs are written once.

- The retry unit is the whole transaction. Deadlocks retry up to `addressMaxDeadlockRetries`.
- A duplicate target rolls the transaction back, then runs the existing stale-row repair (row of a deleted contact) in its own transaction, once per address, and retries. Repairs do not use the deadlock budget.
- A live owner (`ErrConflict` from the ownership resolution, or `ErrDuplicateTarget` that repair cannot resolve: live contact, unresolved address, or the same address twice in one request) fails the create with 409 `ADDRESS_ALREADY_EXISTS`. No contact, address, tag or ownership row of the new contact stays and no event is published. A repair committed earlier can stay.
- Two primary addresses in one request still succeed; the last one is primary.

`AddAddress` and `UpdateAddress` map both `ErrConflict` and `ErrDuplicateTarget` to the same 409.

### 1.5 409 means the new target only

`closeOwnOpenPeriodTx` returns `ErrConflict` when the period of the old target belongs to someone else. `AddressUpdateTx` and `AddressDeleteTx` turn that into an untyped error (500), so a delete or an update never reports "already exists" for the old target.

### 1.6 Unresolved addresses

The independent routes `PUT|DELETE /v1/contact_addresses/{id}` decide from the stored row, not from the `contact_id` query value. `customer_id` stays required and scopes the row (other customer: 404).

- `contacthandler.UpdateAddressByID` and `RemoveAddressByID`. A linked row goes through `UpdateAddress` / `RemoveAddress` with the stored contact; responses are unchanged (DELETE still answers the parent contact).
- An unresolved row: no ownership period is read or written, no event is published, `is_primary=true` is 400. Update is `UPDATE ... WHERE id AND customer_id AND contact_id IS NULL` (it always sets `tm_update`, so an unchanged value still counts as a row); delete is `DELETE` with the same condition. Zero rows means the row moved: read again and take the matching branch. A duplicate target runs the same stale-row repair once, else 409. DELETE answers the deleted address.

### 1.7 Claim against concurrent update and delete

- `AddressClaim` reads the address inside its retry loop.
- `AddressClaimTx` updates `WHERE id AND target = <read> AND contact_id = <read owner> (or IS NULL)`. Zero rows returns `ErrStaleTarget`, which rolls back the period written in the same transaction and retries. The read owner is the owner after the in-transaction handling: when the stale-row repair of a deleted owner has reset the row, the expected owner is NULL; with `force` it stays the live owner that was read.

Both orders are safe: a claim that commits first makes the `contact_id IS NULL` write match nothing; an update or delete that commits first makes the claim's write match nothing.

### 1.8 Nested routes

`/contacts/{contact}/addresses/{address}` answers 404 when the address does not belong to `{contact}` (another contact or unresolved).

### 1.9 Status codes

The four PUT and DELETE routes use `errorResponse`: duplicate 409, missing 404, value 400, internal 500. The unresolved create branch of `POST /v1/contact_addresses` and `POST /v1/contacts` use it too, so typed 400 and 409 reach the caller. A duplicate unresolved create stays 500 (tracked separately).

## 2. AI VAD (bin-api-manager, bin-common-handler, bin-ai-manager, bin-openapi-manager)

`vad_config` and `smart_turn_enabled` go from the public request through `AIV1AICreate` / `AIV1AIUpdate` to ai-manager, which already stores and copies them. OpenAPI requests get `smart_turn_enabled`. An omitted field clears the value, like most other fields of `PUT /ais/{id}`. `VADConfig.Validate` failures become `INVALID_ARGUMENT` (400). Tests cover request to store, AI to aicall copy and aicall to the pipecat start request.

## 3. Resource IDs (bin-api-manager)

- Campaign create and resource update, the four resource IDs: empty string and nil UUID mean "none"; any other unparsable value is 400.
- Route create `customer_id`, `provider_id` and route update `provider_id`: empty, nil UUID and unparsable are 400. The default route customer `00000000-0000-0000-0000-000000000001` is a normal UUID and passes.

## 4. Conference timeout (bin-conference-manager)

### Storage

Additive migration `000002`: `conference_conferences.tm_timeout datetime(6) NULL`, the time at which the timeout removes the conference. It is not part of the public webhook message.

- Create with `timeout > 0`: `tm_timeout = now + timeout`, one delayed request.
- Update that changes the stored `timeout` (after the 1-59 to 86400 rule): `tm_timeout = now + timeout` and one delayed request, or `NULL` for 0. An update with the same value or without `timeout` changes neither.

### Delayed request

The delayed request is a `DELETE /v1/conferences/{id}` published by conference-manager. Its body carries `tm_timeout`, the deadline it was made for. The listen handler separates it from a user delete by the publisher name and calls `TimeoutDelete`; a user delete keeps calling `Delete` and acts at once.

`TimeoutDelete` reads the row from the database, not the cache:

| row and request | action |
|---|---|
| deleted | nothing (no event, no new request) |
| `timeout <= 0` | nothing |
| request deadline differs from stored `tm_timeout` (superseded, or an older request without a body while `tm_timeout` is set) | nothing |
| `tm_timeout` in the future | schedule one request with the same deadline for the remaining time (at least 1 s) |
| `tm_timeout` passed | `Delete` |
| request without a body and `tm_timeout` NULL (row created before this change) | `Delete`, as before |

A change of the timeout ends the old chain at its next arrival, so one chain per deadline exists and the deletion runs once.

One delay is capped at 24 days, below the 32-bit millisecond limit of the broker header; longer timeouts re-schedule on arrival.

### Restart and mixed versions

Delayed requests stay in the broker across service restarts; broker persistence is unchanged. During a rolling update:

- A new instance handles reservations of old instances with the rules above.
- An old instance handles a reservation as a plain delete, as today.
- A timeout changed by an old instance leaves `tm_timeout` as it was (or `NULL`): the conference can be removed at the earlier stored time, or at the arrival of the old reservation. The guarantee holds from the end of the rollout.

An older image starts on the newer schema (the migration helper skips a database that is ahead) and ignores the column. After a rollback, a conference with a timeout longer than 24 days that already has a capped request is removed when that request arrives.

## 5. Agent (bin-agent-manager)

- The "only admin" check of a permission update runs only when the new permission loses admin rights, by the same test `isAdminAgent` uses.
- Update accepts `ring_method` `ringall`, `linear`, or the stored value; anything else is 400 `INVALID_RING_METHOD`. Create is unchanged. The update route forwards the `INVALID_RING_METHOD` error; other errors keep the current 400.

## 6. RAG and WhatsApp

- `RagUpdate` returns what `RagGet` returns (with `sources` and `status`).
- WhatsApp `provider_data` checks return `INVALID_ARGUMENT` with a reason, without the values in the message or the log. External call and database failures stay 500 on update. On create the same typed error gives the reason to the 400 it already answers; other create errors are unchanged.

## 7. Address list filters (bin-api-manager, bin-common-handler)

`GET /contact_addresses` and `GET /service_agents/contact_addresses` pass `unresolved` and `target`; contact-manager already applies them, with `unresolved=true` before `contact_id`. The RPC client query-escapes `type` and `target`, so `+` arrives as `+`. The response shape is unchanged.

## 8. Documents

OpenAPI: the `target` parameter of `GET /service_agents/contact_addresses`, one primary per contact, 409 responses, meaning of omitted AI fields and the fields that are kept, route 400. Customer RST pages for contact, AI, route and conference where they describe these behaviors. Generated files are rebuilt.

## Deployment order

The `bin-common-handler` changes rebuild several services; any order works.

- api-manager first: new request fields are already accepted by ai-manager and contact-manager; address fixes appear when contact-manager follows.
- Services first: the old api-manager sends the same routes and `customer_id`; it does not send the new fields, as today.

## Not changed

DELETE response of a linked address, duplicate unresolved create (500), unsupported address types in contact create, stored old ring method values, list page size and target normalization of the address list.
