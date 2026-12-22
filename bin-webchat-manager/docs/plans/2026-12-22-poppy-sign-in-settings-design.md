# Poppy sign-in settings, issuer keys and grant store

## Scope

`bin-webchat-manager` gets what Poppy sign-in needs to store: the sign-in settings of a configuration,
the issuer signing keys and the grant store (grants, authorization codes, device codes, refresh tokens),
with RPCs for the API gateway. The management API (`/poppies`) reads and writes the settings.

Not in this change: the token, revocation and JWKS routes, the authorize and device pages, sending
codes and enforcing the send limits, the request level authorization of the conversation endpoints,
key rotation. The published documents (`poppy.json`, the issuer metadata) do not change.

Management API: the four settings in the `/poppies` request and response schemas
(`bin-openapi-manager`, the generated server code, `bin-api-manager`, the RST docs). The description of
the existing PUT is corrected too: a change of the name, organization name, agent description or domains
resets the domain check.

## Ownership

| concern | owner | why |
|---|---|---|
| settings, keys, grant store | `bin-webchat-manager` | it owns `webchat_poppies` |
| phone number and flow ownership checks | `bin-api-manager` | same place as the existing flow check; the message service checks the source number again at each send |
| signing with an issuer key | `bin-webchat-manager` (RPC) | the private key never leaves the service |
| client authentication (`client_id`), redirect URI rules, OAuth error bodies | `bin-api-manager` (later work) | it terminates the public HTTP routes |

## Settings

Four fields on the configuration, written only by `PUT /poppies/{id}`. A new configuration has
sign-in off.

| field | meaning | default | PUT |
|---|---|---|---|
| `sign_in_enabled` | the customer turns sign-in on for this configuration | `false` | omitted or null keeps |
| `sign_in_source_number` | number of the customer that sends the sign-in codes | empty | omitted or null keeps, `""` clears |
| `sign_in_scopes` | scopes a personal agent can ask for | empty list | omitted or null keeps, `[]` clears |
| `sign_in_daily_send_limit` | sign-in code messages per day | 300 | omitted or null keeps, 1 to 1000 |

A scope has `name`, `description`, `risk` and the two `scope_hints` fields of the specification
(`changes`, `personal_data`). Rules: at most 50 scopes; the name is an OAuth scope token of at most 128
characters, unique in the list; the prefixes `poppy:` and `voipbin:` are reserved; the description is
required (at most 256 characters); `risk` must be `low` (a high risk scope is refused when it is saved);
`changes` is `none`, `reversible` or `irreversible`; `personal_data` is required.

Rules on the resulting state (stored values with the request applied):

- enabled requires a source number;
- turning sign-in on requires a usable encryption key, and creates the issuer signing key when there is none;
- turning sign-in off, or changing other fields while it stays on, needs no key.

A PUT that carries a sign-in field writes on condition that the row did not change since it was read,
and reads again and retries otherwise, so two concurrent requests can not leave sign-in on without a
number. A PUT without sign-in fields behaves as before.

The switch is stored only. `poppy.json` keeps `auth.disabled: true` and the issuer metadata keeps
`grant_types_supported: ["refresh_token"]`, so changing sign-in settings does not reset the domain check.

The gateway checks that the number is a normal, active, not deleted number of the customer when the
request sets a number, and when it turns sign-in on with the stored number.

## Signing keys

One table with any number of keys per configuration. A key is RSA 2048 for RS256; its `kid` is the
RFC 7638 thumbprint of the public key. The private key (PKCS #8) is encrypted with
`bin-common-handler/pkg/secretcrypto` under `POPPY_ENCRYPTION_KEYS` and stored with the key version.
The newest key signs; all keys of the configuration are published. The public key is stored as a JWK
beside the encrypted private key, so listing public keys needs no encryption key.

Signing is an RPC: the caller gives the access token claims, the service sets `iss` to the issuer of the
configuration and `kid` in the header, and requires an `exp` at most 24 hours ahead. It refuses a deleted
or inactive configuration; it works while sign-in is off (refresh keeps working).

A redemption, poll or rotation first checks that the issuer is usable and that the signing key of the
configuration can be decrypted.
If not, the request is refused and nothing is consumed, so a missing key never costs the user the refresh
token.

Two instances creating the first key
at the same moment store two keys, which is valid. The stored private key is in no RPC response, event
or log.

`POPPY_ENCRYPTION_KEYS` is optional. Unset, blank or an unresolved `[[...]]` placeholder means not
configured: the service starts, and turning sign-in on and signing are refused. A set value that is not
a valid key list stops the start, as for the other services with such a list.

## Grant store

A **grant** is one approval of a user: the configuration, the `client_id`, the verified phone number,
the approved scopes, an expiry and a revocation time. Authorization codes and refresh tokens belong to a
grant; a device code gets one when the user approves it. A pending device code holds the configuration,
the `client_id`, the asked scopes and the time of the last poll; a user code is unique among the stored
device codes of one configuration.

| item | lifetime | use |
|---|---|---|
| authorization code | 60 seconds | once; bound to `client_id`, `redirect_uri` and a PKCE S256 challenge |
| device code, user code | 10 minutes, poll interval 5 seconds | pending, then approved or denied, then consumed once |
| refresh token | 30 days without use | rotated at each use |
| grant | 90 days from the redemption of the code | |

Until its code is redeemed a grant expires with the code. Codes and tokens are random and only their
SHA-256 is stored.

- A request with another `client_id`, `redirect_uri` or PKCE verifier consumes and revokes nothing.
- A second redemption of a code, or a use of an already rotated refresh token, by the same client
  revokes the whole grant. A repeat of a rotation is not such a use (see
  `bin-api-manager/docs/plans/2026-12-23-poppy-token-endpoint-design.md`, 1.5): within 60 seconds, by
  the same client and while the new refresh token is unused, the same new token is given again.
- Revoking a refresh token (RFC 7009) revokes its grant.
- Redemption and rotation are one database transaction: the grant row is locked first, the single use
  is a conditional update, the new refresh token is inserted, all or nothing.

Effect of the configuration state, checked from the database (not the cache):

| state | new sign-in (code, device, approve, redeem, poll) | refresh and grant lookup |
|---|---|---|
| deleted or inactive, or the client is blocked | refused | refused |
| sign-in off | refused | works (specification 3.2: earlier refresh tokens work until revoked) |
| a scope was removed | only configured scopes can be asked for | effective scopes are the granted ones still configured; none left means refused |

None of these revokes a grant; revocation is only the revocation request and re-use detection. A
revocation request works in every state, also for a deleted or inactive configuration and a blocked
client.

Which scopes can be asked for and granted comes from one function of the configuration. Today it returns
the configured scopes. A scope defined by the platform (prefix `voipbin:`, which customers can not use)
is added there by the change that defines it.

Bearer tokens only: no DPoP key binding and no RFC 8707 resource is stored (the conversation endpoint
has no protected resource metadata).

A periodic pass removes grants one day after they expired or were revoked, together with their codes,
device codes and refresh tokens, and device codes without a grant one day after they expired. A redeemed
code and a rotated refresh token are therefore recognised for as long as their grant lives.

## RPC surface

All below `/v1/poppies/{poppy_id}` with client methods in `bin-common-handler/pkg/requesthandler`:
public key list, signing, authorization code create and redeem, device code create, lookup, approve,
deny and poll, refresh rotate and revoke, grant lookup. Secrets travel in bodies, never in the URI.

## Logging

The request listener logs the method, URI and status of the `/v1/poppies` routes and no request or
response body.

## Compatibility and deployment

- Migrations only add nullable columns and new tables: an earlier image runs on the new schema.
- New gateway with an earlier `bin-webchat-manager`: the new request fields are pointers omitted when
  not given, so a request without them is the same on the wire as before; new fields sent in that window
  are ignored. New `bin-webchat-manager` with an earlier gateway: omitted fields keep the stored values.
  The two can deploy in either order.
- A cached configuration written by an earlier instance during a rolling update lacks the new fields
  until the next write; writes and grant operations read the database.
- `komodo/docker-compose.yml` passes `POPPY_ENCRYPTION_KEYS`; the deployment variable it refers to is
  defined before the deploy.

## Alternatives

- Refusing `sign_in_enabled: true` until the sign-in routes exist: rejected; the documents are fixed
  anyway, and the number and key rules are exercised with the switch.
- Handing the private key to the gateway for signing: rejected, the key would cross the message broker.
- One table for codes, device codes and tokens: rejected, their columns and state changes differ.
- Keeping codes in Redis: rejected, redemption must be atomic with the grant and the refresh token.

## Verification

- unit tests of validation, the merged state rules and the concurrent write;
- a PUT with only the six descriptive fields (what the current admin screen sends) keeps the settings;
- a redemption or rotation without a usable key consumes nothing;
- gateway tests of the number ownership check (other customer, inactive, deleted, virtual: no update is sent);
- the wire request without new fields is unchanged, and an earlier response decodes;
- documents and metadata are unchanged with sign-in on;
- key generation, encryption, missing, placeholder and malformed key list;
- grant operations on the sqlite schema, and concurrent redemption and rotation on MariaDB 12.3 and MySQL 8.0;
- `scripts/verify-service-migrations.sh bin-webchat-manager`;
- no request or response body of a `/v1/poppies` route in the log.

## Detailed design

### Model

`models/poppy.Poppy` gains `SignInEnabled bool`, `SignInSourceNumber string`, `SignInScopes []Scope` and
`SignInDailySendLimit int` (the same four in `WebhookMessage`). One function normalizes a configuration read from
the database or the cache: a nil scope list becomes empty and a daily limit of 0 or NULL becomes 300.
A new configuration stores 300. `Scope` is `{name, description, risk, scope_hints: {changes, personal_data}}`;
`personal_data` is a pointer so that a missing value is told from `false`.
`ParseIssuerBase` moves from `poppyhandler` to `models/poppy` (both handlers need the issuer).

New `pkg/keyhandler` creates and uses the signing keys. New `models/signin`: `Key` (never serialized with the private key), `PublicKey`, `Grant`,
`AuthorizationCode`, `DeviceCode`, `RefreshToken` and the RPC results `IssuedCode`,
`DeviceAuthorization`, `DeviceRequest`, `TokenGrant`, `SignedToken`.

### Migrations

One statement per file, each with a down file.

| number | statement |
|---|---|
| 000004 | `ALTER TABLE webchat_poppies ADD COLUMN sign_in_enabled tinyint(1) DEFAULT NULL, ADD COLUMN sign_in_source_number varchar(32) DEFAULT NULL, ADD COLUMN sign_in_scopes json DEFAULT NULL, ADD COLUMN sign_in_daily_send_limit int DEFAULT NULL, ALGORITHM=INPLACE, LOCK=NONE` |
| 000005 | `webchat_poppy_keys`: `id` PK, `poppy_id`, `kid varchar(64)`, `public_jwk json`, `private_key_ciphertext varbinary(4096)`, `encryption_key_version int`, `tm_create`; index `(poppy_id, tm_create)` |
| 000006 | `webchat_poppy_grants`: `id` PK, `customer_id`, `poppy_id`, `client_id varchar(512)`, `phone_number varchar(32)`, `scopes json`, `tm_create`, `tm_update`, `tm_expire`, `tm_revoke`; indexes `tm_expire`, `tm_revoke` |
| 000007 | `webchat_poppy_authorization_codes`: `code_hash binary(32)` PK, `grant_id`, `redirect_uri varchar(2048)`, `code_challenge varchar(64)`, `tm_create`, `tm_expire`, `tm_used`; index `grant_id` |
| 000008 | `webchat_poppy_device_codes`: `device_code_hash binary(32)` PK, `poppy_id`, `user_code_hash binary(32)`, `client_id`, `scopes json`, `status varchar(16)`, `grant_id`, `tm_last_poll`, `tm_create`, `tm_expire`; unique `(poppy_id, user_code_hash)`; indexes `grant_id`, `tm_expire` |
| 000009 | `webchat_poppy_refresh_tokens`: `token_hash binary(32)` PK, `grant_id`, `tm_create`, `tm_expire`, `tm_used`; index `grant_id` |

000004's down drops the four columns and the other downs drop their table; all are marked
`-- DOWN-LOSSY`.

### Database operations

Each write is one transaction that contains no plain `SELECT` (no snapshot is taken, so MariaDB's
snapshot isolation does not reject the locking statements). A deadlock, lock wait timeout or "record has
changed" error (1213, 1205, 1020) repeats the transaction, at most three times.

- redeem (authorization code or approved device code) and rotate: (1) update the grant where it is not
  revoked and not expired (locks it; no row: unavailable); (2) conditional single use update of the code
  or token; no row: revoke the grant in the same transaction, commit, report re-use (a rotation reports
  it without revoking and applies the repeat rule); (3) insert the new
  refresh token. A redemption also sets the grant expiry to 90 days from now.
- approve: update the device code where `status='pending'` and not expired, then insert the grant.
- code creation: insert grant and code.
- poll throttle: set `tm_last_poll` where it is NULL or at least 4 seconds old (1 second of slack on the
  advertised interval of 5).
- cleanup: outside a transaction select up to 100 ids of grants that expired or were revoked before the
  cutoff (two queries, one per index), then delete their codes, device codes, tokens and the grants by
  `grant_id` and primary key; repeat up to 100 batches per pass. Expired device codes without a grant are
  selected and deleted by primary key in the same way.

### `pkg/signinhandler`

Every operation reads the configuration from the database. Order of the checks; a refused request
changes nothing:

1. find the item by hash; configuration and `client_id` must match, and for an authorization code
   `redirect_uri` and the PKCE verifier too (else `POPPY_INVALID_GRANT`);
2. already used (also a consumed device code): revoke the grant, `POPPY_INVALID_GRANT`;
3. expired (`POPPY_EXPIRED_TOKEN` for a device code, pending or denied too, else `POPPY_INVALID_GRANT`),
   grant revoked or expired;
4. device poll only: throttle (`POPPY_SLOW_DOWN`), then pending (`POPPY_AUTHORIZATION_PENDING`) or denied
   (`POPPY_ACCESS_DENIED`);
5. configuration state (the table above);
6. effective scopes (granted and still configured, not empty) and, for rotation, the asked subset
   (`POPPY_INVALID_SCOPE`);
7. issuer and signing key usable;
8. transaction.

Scope rules of the grant: asked scopes (device code creation) are a non empty subset of the configured
ones; approval is a non empty subset of the asked and the configured ones; an authorization code needs a
non empty subset of the configured ones. The grant keeps the approved scopes. In `TokenGrant.grant` and
`GET /grants/{grant_id}` `scopes` are the effective ones, for a rotation with `scopes` narrowed to them
(the narrowing is not stored). `GET /grants/{grant_id}` answers only for a grant of the configuration in
the URI. `refresh_token_expires_in` is the smaller of 30 days and the rest of the grant.

`Revoke`: an unknown token is a success; a token of another configuration or client is
`POPPY_INVALID_GRANT`; otherwise the grant is revoked, whatever the configuration state.
`GrantGet` answers only for a grant that is not revoked or expired, under the refresh rule of the state
table, with the effective scopes.

Secrets are 32 random bytes in base64url. A user code is 8 letters of `BCDFGHJKLMNPQRSTVWXZ` shown as
`XXXX-XXXX`; lookup ignores case, hyphens and spaces; a collision draws a new one. Inputs: `client_id`
1 to 512 and `redirect_uri` 1 to 2048 printable ASCII characters; `code_challenge` 43 base64url
characters; `code_verifier` 43 to 128 unreserved characters; phone number E.164.

### RPC

Below `/v1/poppies/{id}`; request fields, response.

| method and path | request | response |
|---|---|---|
| `GET /keys` | | list of `{kid, alg, jwk}` |
| `POST /tokens` | `claims` | `{token, kid}` |
| `POST /authorization-codes` | `client_id, phone_number, scopes, redirect_uri, code_challenge` | `{code, expires_in, grant_id}` |
| `POST /authorization-codes/redeem` | `code, client_id, redirect_uri, code_verifier` | `TokenGrant {grant, refresh_token, refresh_token_expires_in}` |
| `POST /device-codes` | `client_id, scopes` | `{device_code, user_code, expires_in, interval}` |
| `POST /device-codes/lookup` | `user_code` | `DeviceRequest {client_id, scopes, status, tm_expire}` |
| `POST /device-codes/approve` | `user_code, phone_number, scopes` | `DeviceRequest` |
| `POST /device-codes/deny` | `user_code` | `DeviceRequest` |
| `POST /device-codes/poll` | `device_code, client_id` | `TokenGrant` |
| `POST /refresh-tokens/rotate` | `refresh_token, client_id, scopes` (optional, a subset) | `TokenGrant` |
| `POST /refresh-tokens/revoke` | `refresh_token, client_id` | empty |
| `GET /grants/{grant_id}` | | `Grant` |

Error reasons (domain `webchat-manager`) and their status:

| reason | status | when |
|---|---|---|
| `POPPY_NOT_FOUND` | not found | no configuration, or deleted or inactive (any operation except revoke) |
| `POPPY_SIGN_IN_DISABLED` | failed precondition | new sign-in while the switch is off |
| `POPPY_SIGN_IN_NOT_CONFIGURED` | failed precondition | no usable key list, signing key or issuer |
| `POPPY_UNAUTHORIZED_CLIENT` | permission denied | blocked client |
| `POPPY_INVALID_REQUEST` | invalid argument | malformed input, or claims without a valid `exp` |
| `POPPY_INVALID_SCOPE` | invalid argument | scope rules above |
| `POPPY_INVALID_GRANT` | failed precondition | unknown, mismatched, used, expired or revoked code or token |
| `POPPY_AUTHORIZATION_PENDING`, `POPPY_SLOW_DOWN`, `POPPY_ACCESS_DENIED`, `POPPY_EXPIRED_TOKEN` | failed precondition | device poll |
| `POPPY_USER_CODE_NOT_FOUND` | not found | unknown or expired user code; approve or deny of one that is no longer pending |
| `POPPY_GRANT_NOT_FOUND` | not found | grant lookup |
| `POPPY_UPDATE_CONFLICT` | unavailable | the settings write lost three times |

### Settings write

`PoppyHandler.Update` takes four more pointers. With none of them it is unchanged. With any of them:
read fresh, merge, validate, create the key when sign-in is turned on (a new key too when the newest can
not be decrypted), write on condition of the read `tm_update`, retry at most three times, then
`POPPY_UPDATE_CONFLICT`. New reasons: `POPPY_SIGN_IN_SOURCE_INVALID`,
`POPPY_SIGN_IN_SOURCE_REQUIRED`, `POPPY_SIGN_IN_SCOPES_INVALID`,
`POPPY_SIGN_IN_DAILY_SEND_LIMIT_INVALID`.

### Gateway

`WebchatPoppyUpdate` passes the four pointers on. It checks the number of the request when it is not
empty, or the stored one when the request turns sign-in on without a number, with
`NumberV1NumberList` (customer, number, normal, active, not deleted); a miss is `SOURCE_NOT_OWNED`
(400, the existing mapping of that reason) and no update is sent. The stored number comes from a read that skips the cache
(a `fresh` field in the body of the existing get request; an earlier service ignores the unknown field). A nil scope list of an earlier service
is shown as `[]`. `POST /poppies` is unchanged.

### Logging and startup

`processRequest` and the poppy handlers log method, URI and status only for `/v1/poppies`. The startup
log says whether an encryption key is configured, never its text. A pass of the cleanup runs every 10
minutes with a cutoff of 24 hours.
