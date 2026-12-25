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
- A timeout changed by an old instance leaves `tm_timeout` as it was (or `NULL`): the conference can be removed at the earlier stored time, or at the arrival of the old reservation. The guarantee holds from the end of the rollout, except for a timeout that an older image changed during a rollout or a rollback, and after a `down` run (section 9).

An older image starts on a clean newer schema (the migration helper skips a database that is ahead) and ignores the column. After a rollback it treats every pending request as a plain delete (section 9.4).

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

## 9. Schema impact analysis

Migration `000002` of bin-conference-manager, applied by the service at startup:

- up: `ALTER TABLE conference_conferences ADD COLUMN tm_timeout datetime(6) DEFAULT NULL, ALGORITHM=INPLACE, LOCK=NONE`
- down: `ALTER TABLE conference_conferences DROP COLUMN tm_timeout, ALGORITHM=INPLACE, LOCK=NONE`

### 9.1 Destructive operations

None in the upgrade: no DROP, TRUNCATE, data UPDATE, DELETE or INSERT SELECT, type change, default change or removal, rename, new NOT NULL, UNIQUE, FOREIGN KEY or CHECK constraint, enum value removal, or NOT NULL column without a default. The down migration drops the new column (`DOWN-LOSSY`).

### 9.2 Compatibility during a rolling deployment

- Old code on the new schema: the queries work, because the service reads and writes an explicit column list built from its model (`pkg/dbhandler/conference.go`), and only bin-conference-manager uses the table (a search of the repository for the table name finds no other reader or writer). The behavior differs while old and new instances run together (section 4): an old instance changes `timeout` without `tm_timeout` and treats every delayed request it receives as a plain delete. A conference whose timeout an old instance extended can still be removed at the previously stored deadline, and one it shortened can stay until that deadline.
- New code on the old schema: conference reads and inserts fail on the unknown column. A normal start cannot reach this state, because the daemon migrates before it connects to the broker. It needs a `down` run while the new image serves, or a new image that starts after a wrong `force 2`.

### 9.3 Lock and duration

The size of the table was checked separately. Measured on scratch containers with 262,144 rows (timings depend on hardware and row size):

| engine | add column | drop column |
|---|---|---|
| MariaDB 12.3 | under 1 s | under 1 s |
| MySQL 8.0 | 47 to 59 s (table rebuild) | 23 to 24 s (table rebuild) |

- Reads and writes continue while MySQL rebuilds the table (`LOCK=NONE`). The statement still needs an exclusive metadata lock. When a long transaction holds the table, it waits up to 10 seconds (`lock_wait_timeout`), new queries on the table queue behind it, and then it fails. The statement takes the exclusive lock again when it finishes, so a long transaction can also make it fail after the rebuild.
- The self-hosted install (voipbin/voipbin, `install/docker-compose.yml.dist`) uses `mysql:8.0`. With many rows, the first start of the new image takes correspondingly longer. The service takes no requests until the migration ends, so with a single instance conference requests are not served during that time.
- No startup limit that ends the statement was found in the service or the install: `restart: always` does not act on the health state, `/metrics` listens before the migration, no other service depends on conference-manager, the schema wait of `start.sh` warns after 300 seconds and continues, and neither the migration helper nor the install DSN sets a statement or read timeout.
- Do not stop, restart or redeploy the container while the statement runs. The process does not exit on SIGTERM during the migration. If the migration outlasts the stop timeout, the process is killed and the version stays dirty. MySQL can go on with the statement after the client is gone.
- When several instances start and the migration takes longer than 10 seconds, the others exit with `can't acquire lock` and the restart policy retries. This does not make the database dirty.

### 9.4 Rollback

- Roll back by deploying the previous image. On a clean version 2 it skips the migration and starts, and the column stays. `down` is not needed.
- The previous image treats every pending delayed request as a plain delete, including a request for a timeout that the new image has since removed (0) or extended. Such a conference is removed when that request arrives. A timeout longer than 24 days with a capped request is one case of this.
- After a later roll-forward, a timeout that the previous image changed still has the old `tm_timeout`: the conference can be removed at that stored deadline, or stay until it.
- `down` is manual only. Run it only with every instance of the new image stopped, and with the `conference-control` of the new image (the previous image has no file for version 2 and fails). When the new image starts again it adds the column with NULL in every row. Pending requests that carry a deadline are then ignored, so those conferences are not removed by their timeout until the timeout is changed or they are deleted.

A migration that fails or is killed leaves the version dirty (for the upgrade: version 2). Then neither the previous nor the new image starts (`Dirty database version 2. Fix and force version.`). To recover:

1. Stop the restarting container, and make sure the `ALTER TABLE` is no longer running (`SHOW PROCESSLIST`). While it runs, the column does not exist yet, and `migrate force` fails with `can't acquire lock`.
2. Check whether `conference_conferences.tm_timeout` exists.
3. Run `conference-control migrate force 2` if it exists, or `conference-control migrate force 1` if it does not. Then start the service. The `DATABASE_DSN` environment variable gives the database.

The same column check applies when a `down` run fails and leaves version 1 dirty. See `bin-conference-manager/docs/operations.md`.

### 9.5 Data loss

None on upgrade: existing rows get NULL, which is handled as a timeout set before this change. A rollback by image removes no stored data, but a conference can be removed before its current timeout (9.4). `down` loses the stored deadlines.

## Deployment order

The `bin-common-handler` changes rebuild several services; any order works.

- api-manager first: new request fields are already accepted by ai-manager and contact-manager; address fixes appear when contact-manager follows.
- Services first: the old api-manager sends the same routes and `customer_id`; it does not send the new fields, as today.

## Not changed

DELETE response of a linked address, duplicate unresolved create (500), unsupported address types in contact create, stored old ring method values, list page size and target normalization of the address list.
