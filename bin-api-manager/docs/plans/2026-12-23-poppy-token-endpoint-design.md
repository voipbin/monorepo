# Poppy token, revocation and JWKS (bin-api-manager, bin-webchat-manager)

Date: 2026-12-23

The issuer of a Poppy configuration (`<api base>/poppies/<slug>`) gets a working token endpoint, a
working revocation endpoint and a JSON Web Key Set, on top of the sign-in storage of
bin-webchat-manager (`bin-webchat-manager/docs/plans/2026-12-22-poppy-sign-in-settings-design.md`).

Not in this change: the authorization and device authorization endpoints and their pages, the grant
advertisement of the issuer metadata and of `poppy.json`, access tokens at the conversation endpoint,
key rotation.

## 1. Design

### 1.1 Routes

| route | answer |
|---|---|
| `GET /poppies/{slug}/jwks.json` | `{"keys":[...]}`: the public keys of the configuration, newest first |
| `POST /poppies/{slug}/token` | `authorization_code`, device code and `refresh_token` grants |
| `POST /poppies/{slug}/revoke` | RFC 7009 revocation |

All three are behind the existing gate of the public routes (a configuration that is not served is one
and the same 404) and the existing `poppy_public` rate limit. The issuer metadata is unchanged.

### 1.2 Two kinds of configuration

A configuration **has sign-in** when the switch is on or it has a signing key. Turning the switch on
creates the key and keys are not removed, so "no key and switch off" means no token was ever issued.

| | never had sign-in | has sign-in |
|---|---|---|
| token | as today: `refresh_token` is `invalid_grant`, any other grant `unsupported_grant_type`; no client authentication | the three grants, with client authentication |
| revoke | as today: 200, body not read | client authentication, then revocation |
| jwks | empty key set | the public keys |

This follows the specification (3.2): a company that never issued a refresh token needs no client
authentication, and tokens issued earlier keep working while sign-in is off. With the switch off, a
new code or device code is refused and refresh and revocation work (the state table of the storage).
When it can not be told which kind a configuration is, the answer is a 503, not one of the fixed
answers.

### 1.3 Client authentication

`private_key_jwt` only (`client_assertion_type`
`urn:ietf:params:oauth:client-assertion-type:jwt-bearer`; a `client_id` form parameter, when present,
equals the one of the assertion). The client assertion is verified by the package that already verifies the
`Poppy-Session` header (`pkg/poppysession`), so the client metadata document and the key set of an
agent are fetched by the same address guarded client, cache and lookup slots.

The assertion: `ES256` or `PS384`; `iss` and `sub` equal and a client id; `aud` the issuer as one
string; `iat`, `exp` and `jti` required. With 30 seconds of clock skew, `iat` is not in the future,
`exp` is not in the past, and `exp` is at most 5 minutes after `iat`, so an assertion lives at most
5 minutes from now. A `jti` is accepted once per client, remembered in Redis until the assertion
(with the skew) expired. A `kid` header picks the key; an assertion without one is tried against every
key of the set that fits its algorithm (the set keeps only keys that have a `kid`). The client id that
is passed to the storage is the one of the verified assertion.

A blocked client is refused at the token endpoint before anything is fetched. At the revocation
endpoint it is authenticated like any other client and can revoke (the storage accepts a revocation in
every state).

### 1.4 Access token

A JWT, `RS256`, header `typ` `at+jwt` and the `kid` of the signing key. bin-api-manager builds the
claims and bin-webchat-manager signs them and sets `iss`.

| claim | value |
|---|---|
| `iss` | issuer of the configuration |
| `aud` | the same issuer: one token works at all services of the company (specification 4.5) |
| `sub` | grant id. The phone number is in no token; the grant is read by this id |
| `client_id` | the personal agent |
| `scope` | the effective scopes, space separated |
| `iat`, `exp` | one hour, and never after the end of the grant |
| `jti` | random |

Tokens are `Bearer`. A `resource` that is not `https://<domain>` of a domain of the configuration is
`invalid_target`. `pkg/poppysession` also gets the function that verifies such a token against the key
set, so that issuing and verifying are defined in one place and tested against each other; the request
authorization of the conversation endpoint uses it and sees the revocation of a grant by reading the
grant.

### 1.5 A retry of a refresh

This changes the storage (bin-webchat-manager) and replaces the statement of the sign-in settings
design that a retry after a lost response means a new sign-in, for refresh tokens only.

A refresh token is rotated at each use and a second use revokes the grant. A personal agent that does
not get the answer of a rotation (the signing fails, the request to the storage times out, the response
is lost) holds only the used token.

The successor of a refresh token is therefore derived: `HMAC-SHA256` of the used token under a random
seed that is stored with the used token. A use of a rotated token is a **repeat** when it comes from the
same authenticated client, at most 60 seconds after the rotation, and the successor is stored and not
used. A repeat then passes every check of a rotation (grant not revoked and not expired, successor not
expired, client not blocked, scopes still configured, signing key usable), changes nothing, returns the
same successor with a new access token, and is logged with the grant id. A failed check of a repeat
refuses the request like a rotation does and revokes nothing. Every other second use revokes the
grant, as before. The same rule applies to a second request that arrives while the first is being
written.

The database holds the seed and hashes only; the seed is of no use without the token, and the token is
of no use without the seed.

The storage adds one nullable column for the seed (an in-place `ADD COLUMN`; the earlier image works on
the new schema). During a rolling update an earlier instance revokes on a repeat as it does today, and
a token rotated by it has no seed, so a repeat of it revokes too.

Authorization codes and device codes stay single use. Signing is tried twice within a request.

### 1.6 Errors

Errors of the token and revocation endpoints use the RFC 6749 form `{"error":"..."}`, status 400.
`invalid_grant` is only answered when the storage decided it (or for a configuration that never had
sign-in). Everything that says nothing about the grant (a request to the storage that fails or times
out, a signing failure, a platform without a usable key, a Redis failure, no free lookup slot) is 503
`temporarily_unavailable` with `Retry-After: 2`, so that an agent keeps its token and retries at once,
well inside the repeat window of 1.5. The window starts at the rotation and is not extended by a retry:
a token that was rotated more than 60 seconds ago is a second use like any other, whatever delayed the
agent. A revocation that can not be done is a 503 too, never a success.

| cause | answer |
|---|---|
| malformed request, repeated or missing parameter | `invalid_request` |
| assertion missing or not valid, agent not verifiable, blocked client (token endpoint) | `invalid_client` |
| `resource` that the configuration does not serve (checked before any code or token is used) | `invalid_target` |
| storage: invalid grant, invalid scope, invalid request | `invalid_grant`, `invalid_scope`, `invalid_request` |
| storage: authorization pending, slow down, access denied, expired token | the RFC 8628 code |
| storage: sign-in off | `unauthorized_client` |
| storage: blocked client | `invalid_client` |
| storage: no such configuration | the 404 of the gate |
| unsupported `grant_type` | `unsupported_grant_type` |

A parameter that is given twice is `invalid_request`, except `resource`, which RFC 8707 allows to
repeat (every value has to be served).

Revocation of an unknown token is a success. A refresh token of another client or of another
configuration is `invalid_grant` and nothing is revoked (the rule of the storage). A revocation revokes
the whole grant.

### 1.7 Logging

No token, code, verifier, assertion or form value is logged, and no grant object (it carries the phone
number). A log line of these routes holds the slug, the grant type, the result code and ids.

### 1.8 Alternatives

- Signing inside the rotation RPC: covers a signing failure, not a time-out or a lost response.
- A new successor on a repeat: needs the old successor to be found and made unusable, and two requests
  in flight end with two different tokens.
- A successor derived from the token alone: a copy of an old token would give every later one.
- Keeping the successor encrypted: needs a key; the derived value needs none.

## 2. Detailed design

### 2.1 bin-webchat-manager

| file | change |
|---|---|
| `migrations/000010_webchat_poppy_refresh_tokens_add_column_successor_seed.{up,down}.sql` | `ADD COLUMN successor_seed binary(32) DEFAULT NULL, ALGORITHM=INPLACE, LOCK=NONE`; the down file drops it and is marked `DOWN-LOSSY` |
| `scripts/database_scripts_test/poppy_sign_in.sql` | the column |
| `models/signin` | `RefreshToken.SuccessorSeed []byte`; `RefreshRepeatWindow = 60 * time.Second` |
| `pkg/signinhandler/secret.go` | `newSeed()` (32 random bytes), `successorToken(seed, used)` = base64url `HMAC-SHA256(key=seed, used)`, 43 characters like any other token |
| `pkg/dbhandler` | `SigninExchange` gets `SuccessorSeed` (written on the used refresh token in the same update as `tm_used`) and `KeepGrantOnReuse` (a used item is reported as `SigninExchangeReused` without revoking; only the refresh exchange sets it) |
| `pkg/signinhandler/token.go`, `device.go` | `exchange` takes the new token from its caller; redemption and poll pass a random one; rotation as below |
| `docs/domain.md`, the sign-in settings design | the column and the repeat rule |

`RefreshTokenRotate`:

1. token by hash, grant of configuration and client (`POPPY_INVALID_GRANT` otherwise);
2. used token: the repeat rule (below);
3. the checks of today (expiry of the token, grant live, client, effective and asked scopes, signer). All but the expiry of the used token are one function `refreshChecks` shared with the repeat rule;
4. `seed`, `successor`; exchange with `KeepGrantOnReuse`;
5. `SigninExchangeReused` (another request used the token in between): read the token and grant again and apply the repeat rule.

Repeat rule. Revoke the grant and return `POPPY_INVALID_GRANT` when the used token has no seed, when
`now - tm_used > RefreshRepeatWindow`, when no token with the hash of `successorToken(seed, token)`
exists for this grant, or when that token is used. A read of the successor that fails for another reason
than not-found is returned as it is and revokes nothing. Otherwise the expiry that counts is the one of
the successor (the used token may have expired since its rotation): successor expired or grant not live
is `POPPY_INVALID_GRANT` with nothing revoked. Then run `refreshChecks`, log `grant_id`, and return the
grant with the successor and `refresh_token_expires_in` from the successor. No write.

The request and response of the RPC do not change.

### 2.2 bin-api-manager

| file | change |
|---|---|
| `models/poppy/signin.go` | `SignIn` (what the routes need of a served configuration: `PoppyID`, `Issuer`, `Resources`, `BlockedClientIDs`, `Active`), `TokenRequest`, `RevokeRequest`, `TokenResponse`, `JWKS`/`JWK`, `AccessTokenClaims`, `OAuthError{Status, Code}` and the codes |
| `pkg/cachehandler` | `PoppyAssertionUse(ctx, clientID, jti, ttl) (bool, error)`: `SETNX` on `api-manager.poppy_assertion.<sha256 of length prefixed client id and jti>`; false when the key was there |
| `pkg/poppysession/assertion.go` | `Verifier.VerifyAssertion(ctx, *AssertionInput{Assertion, Issuer, ClientID, Blocked}) (clientID string, error)` |
| `pkg/poppysession/accesstoken.go` | `VerifyAccessToken(token, keys, issuer, now) (*poppy.AccessTokenClaims, error)` |
| `pkg/servicehandler/poppy_token.go` | `PoppyPublicSignIn`, `PoppyPublicJWKS`, `PoppyPublicToken`, `PoppyPublicRevoke` |
| `pkg/servicehandler/poppy_public.go` | `PoppyPublicServe` is replaced by `PoppyPublicSignIn` and removed |
| `server/poppy_public.go` | the jwks route; token and revoke call the above; form reading and OAuth error writing |
| `docs/routing.md`, `docs/operations.md`, `docs/architecture.md` | route and behavior rows |
| `docsdev/source/poppy_*.rst`, `docsdev/build/` | token, revocation and key set; rebuilt |

No new environment variable, no OpenAPI change (root routes), no change of `bin-common-handler`.

`VerifyAssertion`, in order, each failure `invalid_client`: size (at most 8 KiB) and three parts; `alg`
`ES256`/`PS384`; no `jku`, `x5u`, `jwk`, `crit`; `typ` is not the Session or delegation type; `iss` is a
client id, equals `sub`, equals the form `client_id` when that is given; `aud` is the issuer as a JSON
string; `iat`, `exp` as in 1.3; `jti` 1 to 256 characters; the client is not blocked; the keys of the
client and a signature that verifies with a fitting one (the key of the `kid`, or without `kid` any key;
type, `use` and `alg` of the key fit the algorithm); the `jti` not used, kept for
`max(exp + 30 s - now, 1 s)`; `exp` is checked again when the `jti` is stored, after the lookup.

`agentKeys` takes a function "does this cached set do" instead of a key id: the Session verification
passes "has the key id" as today, the assertion passes "verifies the signature". A cached set that does
is used without a refresh, also for an assertion without `kid`.

Only a failed check is `invalid_client`. `ErrBusy`, a Redis error and an ended request context are
returned as they are, and token and revocation answer each of them with 503.

`PoppyPublicSignIn`: the existing gate; `Active` = the switch, or a non empty key list. A failure of
the key list is `temporarily_unavailable` (a not-found answer of it is the 404 of the gate).

`PoppyPublicToken` (only for `Active`; the server keeps today's handling otherwise):

1. `grant_type` is one of the three (`invalid_request` when missing, `unsupported_grant_type` otherwise);
2. required parameters: `code`, `redirect_uri`, `code_verifier` / `device_code` / `refresh_token`,
   each with `client_assertion_type` and `client_assertion`. Missing grant parameters are
   `invalid_request`; a missing or wrong assertion is `invalid_client`;
3. every `resource` is one of `Resources`, else `invalid_target`;
4. client authentication;
5. the storage RPC (redeem, poll or rotate). A refresh passes the space separated `scope` of the form
   (absent or empty: all scopes of the grant); the other grants ignore `scope`;
6. claims; `exp = min(now + 1 h, grant expiry)`, and `invalid_grant` when less than a second of the
   grant is left; sign, a second time when the first failed without a typed answer of the storage;
7. `{access_token, token_type: "Bearer", expires_in, refresh_token, scope}`.

`PoppyPublicRevoke`: `token` present (`invalid_request`), client authentication (no block check),
`WebchatV1PoppyRefreshTokenRevoke`. `token_type_hint` is ignored; a value that is not a stored refresh token,
an access token included, is unknown and therefore a success.

Storage reasons map as in the table of 1.6; an unknown reason or an untyped error is
`temporarily_unavailable`.

Server: the gate error keeps the envelope of the other routes. The form is read as today (media type,
8 KiB, `PostForm` only). Every answer of the token and revocation handlers has `Cache-Control:
no-store`; token answers also `Pragma: no-cache`; a 503 has `Retry-After: 2`.

`VerifyAccessToken`: `typ` `at+jwt`, `alg` `RS256`, `kid` in the key set, signature, `iss` and `aud`
the issuer, `exp` in the future, `iat` present and not in the future (30 s skew), `sub` a UUID,
`client_id` and `scope` present.

### 2.3 Tests

- webchat, on the test database: a repeat returns the same token and leaves the grant; the three cases
  of a lost rotation (answer thrown away, signing done by the caller failing, a second request while
  the first is writing, forced with a database handler that rotates between read and exchange);
  repeat refused and revoking: outside the window, successor used, no seed; refused without revoking:
  revoked or expired grant, expired successor, blocked client, scope removed; another client;
  `scripts/verify-service-migrations.sh bin-webchat-manager`; rotation and concurrency on MariaDB and
  MySQL with a throwaway run.
- assertion: each rule of the list with a real key and fetch stub, `ES256` and `PS384`, with and without
  `kid`, a reused `jti`, a Redis error, a blocked client (nothing fetched), a busy lookup.
- access token: round trip with a signer of the same format, and each refusal.
- assertion keys: a cached set older than the refresh interval verifies an assertion without `kid` with
  all refresh slots taken.
- webchat also: a failing read of the successor revokes nothing; a repeat of a token that expired after
  its rotation succeeds; a test that expects revocation at an immediate second use moves past the window.
- servicehandler: `scope` passed to the rotation and omitted; busy lookup, Redis error and cancelled
  context are 503 at token and revoke; the callers of `PoppyPublicServe` in the server tests move to
  `PoppyPublicSignIn` with regenerated mocks.
- servicehandler: each grant; each storage reason; untyped errors (rotate time-out, sign failure twice,
  sign failure once) are never `invalid_grant`; a sign failure after rotation followed by a retry with
  the same token succeeds; resource; `Active` cases; jwks has no private member.
- server: routes, form rules, headers, a configuration without sign-in answers byte for byte as before,
  revoke does not read its body there, no value of the form in the log.
