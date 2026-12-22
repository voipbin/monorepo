# Poppy signing key rotation and sign-in stop

## Goal

The owner of a Poppy configuration can replace the signing key of its issuer, drop a leaked key at
once, and end every sign-in of the configuration in one call. The operator of the platform can move
the stored private keys to a new encryption key.

Not in scope: scheduled rotation, a screen in the admin console, per grant management.

## 1. Signing key rotation

No new column. The newest key (`tm_create DESC, kid DESC`) signs, so creating a key is the switch.
A key is *superseded* when the next newer key was created.

- A superseded key stays published until `KeyRetention` (25 hours: the longest access token
  lifetime the signing call accepts, 24 hours, plus one hour for verifiers that cache the key set)
  after it was superseded. The periodic sign-in cleanup then deletes it. The newest key is never
  deleted.
- `revoke_previous`: the keys that existed before the call are deleted in the call itself. Access
  tokens signed with them no longer verify against the key set. Refresh tokens stay valid, so an
  agent gets a new access token with its next refresh. Only the ids read before the new key was
  stored are deleted, so two calls at the same time can not leave the configuration without a key.
- A configuration without any key (sign-in was never turned on) is refused: a key changes how the
  token and revocation endpoints answer.
- Without `revoke_previous` a configuration can hold at most 10 keys; the eleventh is refused.
- Without a usable encryption key the call is refused and nothing changes.

## 2. Ending every sign-in

The call revokes the live grants of the configuration, the ones of codes not exchanged yet included
(a grant created up to one minute after the call is taken too, which covers a clock difference
between replicas). The answer is the number of grants revoked. A revoked grant
refuses the refresh token, a code or approved device code not exchanged yet, and the grant lookup
from the next request on (the grant is read from the database, there is no cache). An access token
that was issued before stays a valid JWT until it expires, at most one hour; a party that looks the
grant up refuses it at once.

The call changes no setting. A user can sign in again while sign-in is on, so to stop sign-in turn
it off first and then revoke. A device code the user has not decided on yet has no grant and is not
touched; approving it is refused while sign-in is off. Conversations without sign-in continue.

| | `sign_in_enabled: false` | `status: inactive` | revoke grants |
|---|---|---|---|
| New sign-in | refused | refused | possible while sign-in is on |
| Refresh, grant lookup | keeps working | refused | refused |
| Token, revocation, key set routes | answer | `404` | answer |
| Existing sign-ins | kept | kept, work again after `active` | ended for good |

### Storage

Index `(poppy_id, tm_revoke)` on `webchat_poppy_grants` (migration 000011). The grants are read in
batches of 100 ids without locks and updated by primary key, so that rows of other configurations
are not locked (the plan of the update is checked on both database engines). Selected: `poppy_id`,
`tm_revoke IS NULL`, `tm_expire` later than one minute before the call, `tm_create` not later than
one minute after it, so the loop ends even while users sign in. A failure in the middle is returned;
calling again continues. The call has a request timeout of 30 seconds. The service finishes the
loop also when the caller stops waiting.

## 3. Encryption key change

`webchat-control poppy-key reencrypt` needs only the database and `POPPY_ENCRYPTION_KEYS`. It
decrypts every key stored under another version than the highest one with the version of its row and
encrypts it again, with a write conditional on the old version. It prints the number of keys per
version and exits non-zero when one could not be moved.

Order: add the new version (keep the old one), deploy every replica, run the command, check that no
key is left on the old version, remove the old version. Roll out the new list in one go: a signing
key created in that window (first sign-in turned on, or a rotation) is stored under the version of
the replica that created it. A replica without that version can not sign with it, so a token request
that reaches it is answered `temporarily_unavailable`. The exchange and the signature are two calls,
so an authorization or device code used in that request may be consumed and the sign-in has to be
started again; a refresh token can be sent again within 60 seconds.

The periodic jobs do not re-encrypt: during a rolling deployment a replica with the earlier list
could no longer read the key.

## 4. Keys of deleted configurations

The periodic cleanup deletes the keys of a configuration that was deleted more than 24 hours
(`CleanupRetention`) ago. It runs independently of the grant cleanup.

## 5. API

| Public API | Internal RPC (`/v1/poppies/{id}`) | Body | Answer |
|---|---|---|---|
| `POST /poppies/{id}/signing_key_rotate` | `POST /signing-keys/rotate` | public: `revoke_previous` (boolean, default false); internal: `customer_id`, `revoke_previous` | `{kid}` of the new key |
| `POST /poppies/{id}/grants_revoke` | `POST /grants/revoke` | public: none; internal: `customer_id` | `{revoked}`: number of grants revoked |

Both need a customer admin or manager, are limited to the customer's own configuration and work
while it is inactive. A deleted or foreign configuration is not found. The gateway checks the
permission and the owner, and the service checks the owner again on the row read from the database.

Errors: `POPPY_SIGN_IN_NOT_CONFIGURED` (409, no encryption key), `POPPY_SIGNING_KEY_NOT_FOUND`
(409, no key to rotate), `POPPY_SIGNING_KEY_LIMIT` (409, 10 keys).

## 6. Parts that change

| Part | Change |
|---|---|
| `bin-webchat-manager` | models, `keyhandler`, `poppyhandler`, sign-in cleanup, `dbhandler`, `listenhandler`, `webchat-control`, migration 000011, the sqlite test schema, `CLAUDE.md`, `docs/domain.md`, `docs/operations.md` (key change order) |
| `bin-common-handler` | two calls of `requesthandler` and its mock |
| `bin-openapi-manager` | two paths, generated types |
| `bin-api-manager` | `servicehandler`, `server`, generated server code, `docsdev` sources and built pages |

The user documentation (`poppy_overview.rst`, `poppy_publishing.rst`) gets the two calls, the table of
section 2, and the key caching rule: a new key signs at once, so a verifier that meets an unknown
`kid` has to read the key set again, and a verifier that caches the key set can accept a dropped key
until its cache expires.

## 7. Database change impact

Migration `000011` adds one index.

- Destructive operations: none. No drop, no change of data, column, type, default or constraint.
  The down migration drops only this index.
- Old code with the new schema: an index changes no statement of the earlier code. New code with the
  old schema does not occur, the migration runs before the service listens.
- Lock and duration: `ALGORITHM=INPLACE, LOCK=NONE`, reads and writes continue. The table holds
  only sign-in grants of Poppy and is small.
- Rollback: the earlier image ignores the index.
- Data loss: none.

## 8. Verification

- Unit tests on sqlite for rotation, retention, immediate revocation, the key limit, revoke of all
  grants (other configurations untouched), deleted configuration cleanup and re-encryption.
- A token signed with the earlier key verifies against the published keys after a rotation, and does
  not after `revoke_previous`.
- After a revoke: refresh, code exchange and grant lookup are refused.
- `scripts/verify-service-migrations.sh bin-webchat-manager` on MariaDB and MySQL.
- `go test`, `go vet` and lint of the four modules of section 6.

## 9. Implementation plan

### `bin-webchat-manager`
1. `migrations/000011_webchat_poppy_grants_add_index_poppy_id_tm_revoke.{up,down}.sql`, one statement each,
   `ALGORITHM=INPLACE LOCK=NONE`; the same index in `scripts/database_scripts_test/poppy_sign_in.sql`.
2. `models/signin`: `KeyRetention = TokenMaxTTL + time.Hour`, `MaxKeys = 10`, `KeyRotation{KID}` (`kid`),
   `GrantsRevocation{Revoked}` (`revoked`).
3. `pkg/dbhandler` (`signin.go`): `PoppyKeyDelete(ids)`, `PoppyKeyUpdateEncryption(id, oldVersion,
   ciphertext, version) (bool, error)`, `PoppyKeyListAll()`, `PoppyKeyCleanup(supersededBefore,
   deletedBefore)` (selects the ids, then deletes by primary key), `SigninGrantRevokeByPoppy(poppyID) (int64, error)`.
4. `pkg/keyhandler`: `NewCryptoFromEnv()` (moved from the daemon), `Rotate(ctx, poppyID,
   revokePrevious) (kid, error)` with `ErrNoKey` and `ErrKeyLimit` (`ErrNotUsable` without an
   encryption key), `Reencrypt(ctx) (ReencryptResult, error)`; `create` returns the key. The test of
   the key list reading (`cmd/webchat-manager/poppy_keys_test.go`) and the variable name move with
   the function. The key limit is checked before the new key is stored, so calls at the same moment
   can pass it by their own number.
5. `pkg/poppyhandler`: `SigningKeyRotate(ctx, customerID, id, revokePrevious)`, `GrantsRevoke(ctx,
   customerID, id)`; both read the row with `getOwnedFresh`. Reasons `POPPY_SIGNING_KEY_NOT_FOUND`,
   `POPPY_SIGNING_KEY_LIMIT`, `POPPY_SIGN_IN_NOT_CONFIGURED`.
6. `pkg/signinhandler.CleanupRun`: also `PoppyKeyCleanup`, independent of the grant cleanup.
7. `pkg/listenhandler`: `POST /v1/poppies/<id>/signing-keys/rotate`, `POST /v1/poppies/<id>/grants/revoke`,
   with `request.V1DataPoppiesIDSigningKeysRotatePost` and `request.V1DataPoppiesIDGrantsRevokePost`
   (`models/request`); a missing `customer_id` is 400.
8. `cmd/webchat-control`: `poppy-key reencrypt`.

### `bin-common-handler/pkg/requesthandler`
`WebchatV1PoppySigningKeyRotate(ctx, customerID, poppyID, revokePrevious)`,
`WebchatV1PoppyGrantsRevoke(ctx, customerID, poppyID)` (30 s timeout), mock regenerated.

### `bin-openapi-manager`, `bin-api-manager`
Two path files under `openapi/paths/poppies/` with their `$ref` entries in `openapi/openapi.yaml`, schemas `WebchatManagerPoppySigningKeyRotation` and
`WebchatManagerPoppyGrantsRevocation`, generated code; `servicehandler.WebchatPoppySigningKeyRotate`
and `WebchatPoppyGrantsRevoke` (`poppyAllowed`, `poppyGet`, then the call); server handlers (an empty
body means `revoke_previous: false`); RST and built pages.

### Order of work
Tests are written with each step: webchat (handlers, sqlite), requesthandler wire tests, gateway
and server tests; then the engine check of the migration and the query plan, then lint. `bin-common-handler` only gains
methods of `requesthandler` (its one implementation and the generated mock), so the modules verified
are the four of section 6.
