# VOIP-1830 implementation plan

Design: [2026-12-25-voip-1830-create-edit-mismatch-fixes-design.md](2026-12-25-voip-1830-create-edit-mismatch-fixes-design.md)

Each fix gets a test that fails on the old code (written first, run against the old code, then fixed).

## 1. bin-contact-manager

`pkg/dbhandler`
- `address.go`: `AddressClaim` moves `AddressGet` into the loop (returns nil when already claimed by the contact); after `staleRowRepairTx` the expected owner is `uuid.Nil`. New `AddressUpdateUnresolved(ctx, customerID, id, fields) error` (one `UPDATE` with `contact_id IS NULL`, sets `tm_update`; duplicate target maps to `ErrDuplicateTarget` after one stale-row repair; 0 rows `ErrStaleTarget`) and `AddressDeleteUnresolved(ctx, customerID, id) error`. The repair for an unresolved update deletes the row of the deleted contact (`resetToNull=false`).
- `address_ownership_write.go`: `AddressCreateTx` calls `AddressResetPrimaryTx` for a primary row with a contact. `AddressUpdateTx` / `AddressDeleteTx` replace `ErrConflict` of the old-period close with an untyped error. `AddressClaimTx` takes the expected owner and the target in its `WHERE`; 0 rows `ErrStaleTarget` (interface `main.go` and mock follow).
- New `contact_create.go`: `ContactCreateWithRelations`. Loop: transaction { insert contact, `AddressCreateTx` for each address, insert each distinct tag }; deadlock retry; on `ErrDuplicateTarget` roll back, repair that `(type, target)` once, retry. Returns `ErrConflict` / `ErrDuplicateTarget`. Cache refresh after commit.

`pkg/contacthandler`
- `validateAddressFields` (255 runes), used by `Create`, `AddAddress`, `CreateUnresolvedAddress`, `UpdateAddress`, unresolved update.
- `Create`: build normalized addresses (skip unsupported type and empty target), validate all, then `ContactCreateWithRelations`; map both conflict errors to 409 `ADDRESS_ALREADY_EXISTS`; publish only on success.
- `AddAddress`: no outer reset; map both conflict errors.
- `UpdateAddress`: 404 when the address is not of the contact; empty target 400; no outer reset; map both conflict errors.
- `RemoveAddress`: 404 when the address is not of the contact.
- `UpdateAddressByID(ctx, customerID, addressID, fields) (*Address, error)`, `RemoveAddressByID(ctx, customerID, addressID) (*Contact, *Address, error)`: bounded loop, branch on the stored `contact_id`, `ErrStaleTarget` reads again.
- `CreateUnresolvedAddress`: normalize, validate.

`pkg/listenhandler`
- `v1_contacts.go` create, `v1_contact_addresses.go` (unresolved create, PUT, DELETE), `v1_contacts_addresses.go` (PUT, DELETE): `errorResponse`. Independent PUT/DELETE require `customer_id` and call the `ByID` methods.

Existing tests that mock `AddressResetPrimary`, `ContactCreate` or address rows without `contact_id`, and the route table test (independent PUT/DELETE need `customer_id`), are updated.

Tests: real dbhandler (SQLite) through contacthandler for: unresolved update and delete (also a number with ownership history, no period written, no event); duplicate, missing and value errors of the four routes; a failed add or update keeps the primary; contact create with a number of a live contact, of an unresolved row, twice in one request (all 409, no contact, address, tag or period row, no event); create with two numbers of a deleted contact succeeds; two primaries succeed, the last wins; name and detail are stored, empty clears, omitted keeps; unresolved update/delete of a number with ownership history followed by claim (`valid_from`); both claim orders (a wrapper that runs a claim between the read and the write; `AddressClaimTx` with a stale target or owner rolls the period back; claim of a deleted owner's address succeeds); listenhandler status codes.

`docs/architecture.md`, `docs/domain.md` where they describe these paths.

## 2. bin-common-handler

- `contact_addresses.go`, `contact_contact_addresses.go`: copy `name`, `detail`; list adds `unresolved=true`, escapes `type` and `target`.
- `ai_ais.go`: `AIV1AICreate`, `AIV1AIUpdate` take `vadConfig *amai.VADConfig, smartTurnEnabled bool`.
- `conference_conference.go`: `ConferenceV1ConferenceDeleteDelay(ctx, id, delay, tmTimeout time.Time)` sends `cfrequest.V1DataConferencesIDDelete{TMTimeout}`.
- Interface and mock; request-building tests.

## 3. bin-api-manager, bin-openapi-manager

- OpenAPI: `smart_turn_enabled` on AI create/update, `target` on the service agent address list, 409 responses, primary wording, omitted AI fields, route 400. Regenerate `bin-openapi-manager` then `bin-api-manager`.
- `server/ais.go`, `servicehandler/ai.go`: pass the two AI fields.
- `server/campaigns.go`: one helper for the optional IDs (empty or nil: none; unparsable: 400 `INVALID_ARGUMENT`, the reason the next-campaign route already uses). `server/routes.go`: required IDs.
- `server/contact_addresses.go`, `service_agents_contact_addresses.go`: read `unresolved`, `target`.
- `ai-control`: compile check (it calls the handler directly).
- RST pages that describe the changed behaviors; rebuild `docsdev/build`.

## 4. bin-ai-manager

`aihandler/chatbot.go`: VAD validation error is `InvalidArgument` `INVALID_VAD_CONFIG`. Tests: invalid value gives 400; create/update stores; aicall copy. `bin-pipecat-manager`: test that the start request carries the stored values (test only).

## 5. bin-conference-manager

- `migrations/000002_conference_conferences_add_column_tm_timeout.{up,down}.sql` (`ADD COLUMN tm_timeout datetime(6) DEFAULT NULL, ALGORITHM=INPLACE, LOCK=NONE`; down drops it, `-- DOWN-LOSSY`); SQLite test script; `docs/workflows/service-owned-migrations.md` unchanged unless it lists columns.
- `models/conference`: `TMTimeout` field and `FieldTMTimeout` (not in the webhook message).
- `dbhandler`: `ConferenceGetFromDB`.
- `conferencehandler`: the deadline is `TimeNow()` plus the timeout, truncated to a microsecond (the column precision; an untruncated value would never match the stored one), and compared with `time.Equal`; `Create` sets the deadline and schedules; `Update` reads the current row and changes deadline and request only when the value changes; `TimeoutDelete(ctx, id, tmTimeout *time.Time)` per the design table.
- `listenhandler`: request DTO; DELETE with publisher `conference-manager` goes to `TimeoutDelete`, else `Delete`.
- `docs/architecture.md`, `docs/domain.md`.

Tests: each row of the design table for `TimeoutDelete`; the listen handler with publisher `conference-manager` and with `api-manager`; an update with the same value schedules nothing; a changed value and 0; the 24 day cap; a `TimeNow` with nanoseconds gives a request deadline truncated to microseconds; request body round trip.

Verification: `scripts/verify-service-migrations.sh bin-conference-manager` and `scripts/check-service-migrations.sh bin-conference-manager`.

Tests of sections 2 to 4: requesthandler builds the body and URI for name, detail, `unresolved`, a `target` with `+` (decoded again by `url.Parse`, as contact-manager does), the AI fields; api-manager server tests for the AI fields reaching the service handler, campaign IDs (empty and nil accepted, unparsable 400 for each of the four), route IDs (empty, nil, unparsable 400; default route customer accepted), the list filters on both routes, name/detail on the address routes.

## 6. bin-agent-manager, bin-rag-manager, bin-conversation-manager

As in the design, sections 5 and 6, each with a failing test first: only admin changes to a combined admin permission (allowed) and loses admin (refused); ring method `ringall`, `linear`, stored old value, other value (400 with reason through the listen handler); `RagUpdate` returns sources and status; WhatsApp invalid `provider_data` on update is 400 with a reason and no value in the message, database failure stays 500, create carries the reason.

## 7. Verification

For every changed service: `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run`. Every other service that compiles `bin-common-handler` builds and tests (the changed signatures are used by the services above; CI builds all). Repository check scripts, `git merge-tree` against `origin/main`.
