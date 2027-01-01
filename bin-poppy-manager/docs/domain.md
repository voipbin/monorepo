# bin-poppy-manager Domain

## Domain Entities

### Poppy
One Personal Agent Protocol ("Poppy") configuration (`poppy_poppies`): one company and one issuer. Model `models/poppy`, handler `pkg/poppyhandler`.

| Field | Meaning |
|---|---|
| `id`, `customer_id` | identity |
| `name` | display name, required, at most 255 characters |
| `status` | `active` or `inactive`. `inactive` hides the configuration from the public routes |
| `organization_name`, `agent_description` | text for the discovery document, at most 255 and 1024 characters |
| `domains` | customer host names (lowercase, no scheme, port or path, no IP literal, at least two labels, at most 10, no duplicates) |
| `session_flow_id`, `message_flow_id` | the first message of a conversation runs the Session Flow, or the Message Flow when no Session Flow is set. A later message with text, data or extensions runs the Message Flow, except while a person answers. The ids are stored as given and are not validated here |
| `domain_status`, `tm_domain_check` | result and time of the last domain check: `unverified` (initial), `verified` (every domain passed), `failed`. Changing `domains`, or the effective organization name or description, resets them |
| `blocked_client_ids` | client ids the customer blocks, at most 100 entries of 1 to 512 characters |
| `sign_in_enabled`, `sign_in_email_enabled`, `sign_in_source_number`, `sign_in_scopes`, `sign_in_daily_send_limit` | sign-in settings: phone switch, email switch (both off unless given), E.164 number that sends the text codes, scopes (at most 50, low risk only, with the two scope hints), sign-in codes per day over both methods (1 to 1000, default 300) |
| `tm_create`, `tm_update`, `tm_delete` | timestamps; soft delete |

Text fields are trimmed, counted in characters, and must not contain a character above U+FFFF. `domains` and `blocked_client_ids` are always lists in responses, never `null`.

The external response type of the management API is `poppy.WebhookMessage` (`models/poppy/webhook.go`): the same fields with the flow ids as strings, and empty lists instead of `null`.

## Key Business Rules

- **Address.** The id is part of the issuer address. The `slug` column is not used: it is not an input and not part of a response. It is not nullable and unique, so a new row holds its id.
- **Ownership.** Every id-based operation carries the caller's `customer_id`. A configuration of another customer and a deleted one are both reported as not found. Two kinds of lookup have no customer. The public state takes the id and reads an active, not deleted row from the database (no cache); it returns the whole record while serving, so a public route built on it must expose only what it needs. The public documents lookup takes the id, reads an active, not deleted row from the database (no cache) and returns only the two documents of a listed domain.
- **Update.** Name, organization name, agent description, domains and flows are replaced as a whole; a document input is written only when it differs from the stored value, and a changed domain set or a changed effective organization name or description resets the domain check. `status` and `blocked_client_ids` keep their stored value when omitted (an empty list clears the blocked ids).
- **Sign-in settings.** Phone and email are switched on separately. The stored column, the cached record and the internal `Poppy` field `sign_in_enabled` mean phone sign-in. The external response computes the master switch: `sign_in_enabled` is true when a method is on, `sign_in_phone_enabled` is the phone switch, `sign_in_email_enabled` the email switch. Requests carry the external meaning, and `poppy.ResolveSignIn` turns them into the two switches:
  - `PUT` first treats a switch equal to the stored state as not given. `sign_in_enabled: true` without a method switch turns phone on; `false` turns both off, and with a method left on `true` it is `POPPY_SIGN_IN_METHOD_CONFLICT`; a method switch changes that method only.
  - `POST` takes the switches and the source number only. Nothing means off, `sign_in_enabled: true` alone means phone, and a contradiction is `POPPY_SIGN_IN_METHOD_CONFLICT`.
  - An omitted or `null` field keeps the stored value, an empty number or scope list clears it. Phone sign-in needs a source number; turning sign-in on needs a usable encryption key and creates the issuer signing key when there is none (at creation before the row is written, so a refused request stores nothing). A write with sign-in fields is conditional on the row not having changed (`POPPY_UPDATE_CONFLICT` after three tries). The number's ownership is checked by the gateway.
  - These settings decide what the published documents say about sign-in (see Documents). A cached record without `sign_in_email_enabled` is read again from the database.
- **Sign-in account.** A grant holds exactly one of `phone_number` and `email` (canonical form: `NormalizeSignInEmail`, lower case). Approval, code exchange and device poll need the method of that account to be on; refresh and revoke do not check it.
- **Platform scopes.** `PlatformScopes()` (`voipbin:history`) is offered after the customer scopes by `OfferedScopes()` and `ScopeNames()`. The prefix `voipbin:` is reserved.
- **Signing keys** (`poppy_keys`, `pkg/keyhandler`). RSA 2048 for RS256, `kid` is the RFC 7638 thumbprint. The private key is stored encrypted (`secretcrypto`, with the key version) and never leaves the service. The newest key signs; all are published. A rotation stores a new key. A superseded key stays published for 25 hours (the longest access token lifetime plus one hour) and is then removed by the periodic pass; with `revoke_previous` the earlier keys are deleted at once. A configuration holds at most 10 keys unless the earlier ones are dropped. The keys of a configuration deleted more than a day ago are removed. Revoking the grants of a configuration ends every sign-in at once and changes no setting.
- **Sign-in items** (`pkg/signinhandler`). A grant is one approval (client, verified phone number or email address, scopes, expiry, revocation). Authorization code 60 seconds, device code 10 minutes with a poll interval of 5 seconds, refresh token 30 days without use, grant 90 days from the redemption. Only SHA-256 hashes of codes and tokens are stored. Codes are used once and refresh tokens rotate; a second use by the same client revokes the grant. The one exception is a repeat of a rotation: within 60 seconds of it and while the new refresh token is unused, the same new token is given again (it is derived from the used token and a seed stored with it, `successor_seed`). A request with another client, redirect URI or PKCE verifier changes nothing. Before anything is consumed, the configuration state, the scopes, the issuer and the signing key are checked. A deleted or inactive configuration and a blocked client refuse everything except revocation (a pending device code of a blocked client can still be denied); sign-in off refuses new sign-ins only. Effective scopes are the granted ones still configured. A periodic pass (every 10 minutes) removes grants a day after they ended.
- **Delete.** Soft delete; the deleted record is returned once, every later read, update or delete of that id is not found.
- **Documents.** The customer publishes two documents on every domain: `/.well-known/poppy.json` (protocol version, organization name and domain, the agent protocol entry with the conversation endpoint and the description, and `auth`: the issuer and `disabled` true, or, when the configuration offers sign-in (phone on with a source number, or email on), `disabled` false with `scopes` and `scope_hints`) and `/.well-known/oauth-protected-resource` (`resource` is `https://<domain>`, `authorization_servers` is the issuer). They are generated by `models/poppy` with a fixed serialization (field order, two-space indent, one trailing newline). The issuer is `<public Poppy address>/poppies/<poppy-id>` (the public Poppy address is `POPPY_PUBLIC_BASE_URL`, or `API_PUBLIC_BASE_URL` when that is empty) and the conversation endpoint is `<issuer>/conversations`. An empty organization name falls back to `name`, an empty description to a fixed text. A configuration can not be verified or served while the public Poppy address is not an `https` address on port 443.
- **Domain check.** `pkg/domaincheckhandler` sends one HTTPS GET per document to the customer domain and passes a document when the body is the same JSON object as the generated one (key order and white space are ignored; an extra field, a different value, a repeated key, a byte order mark or trailing data is a mismatch). In `poppy.json` the members `auth.disabled`, `auth.scopes` and `auth.scope_hints` are not compared, so a change of the sign-in settings does not stop a configuration before the customer republishes. Only status 200 is compared: a 404 (including a missing protected resource document), another status and any redirect fail. Per document the reason is `ok`, `blocked`, `unreachable`, `redirect`, `not_found`, `status`, `too_large` or `mismatch`. The client connects only to global unicast addresses on port 443 (every resolved address is judged when the connection is made; private, loopback, link-local, multicast, carrier-grade NAT, documentation, translation and reserved ranges are refused), uses no proxy, follows no redirect, verifies the certificate, takes at most 5 seconds and reads at most 256 KiB.
- **Check result.** One stored result per configuration: `verified` when it has at least one domain and every domain passed, `failed` when a domain failed, `unverified` without domains. The result is written only if the configuration did not change since it was read (`tm_update`); otherwise it is discarded. The periodic job (every 5 minutes) checks the active configurations that were not checked for an hour, at most 100 per pass. A check can also be started on demand (at most one per 30 seconds per configuration).
- **Public state.** `PublicState` of a poppy id says whether it may be served: `serving` is true only for an active configuration with at least one domain, `verified`, checked at most 3 hours ago and not in the future, and a usable issuer. Otherwise `reason` is `issuer_unavailable`, `no_domains`, `not_verified`, `verification_failed` or `verification_stale`.
- **No events.** Poppy changes publish no events.

## RPC routes (queue `bin-manager.poppy-manager.request`)

| Method and URI | Body | Result |
|---|---|---|
| POST `/v1/poppies` | `customer_id`, `name`, `organization_name`, `agent_description`, `domains`, `session_flow_id`, `message_flow_id`, optional sign-in switches and source number | Poppy |
| GET `/v1/poppies?page_size=&page_token=` | filters; `customer_id` is required, `deleted` is always forced to false | list of Poppy, newest first |
| GET `/v1/poppies/<id>` | `{customer_id, fresh}` (`fresh` skips the cache) | Poppy |
| PUT `/v1/poppies/<id>` | `customer_id`, descriptive fields, optional `status`, `blocked_client_ids` and sign-in settings | Poppy |
| DELETE `/v1/poppies/<id>` | `{customer_id}` | deleted Poppy |
| GET `/v1/poppies/<id>/documents` | `customer_id`, `domain` | Documents: `domain`, `poppy_json`, `oauth_protected_resource` (the exact text to publish). `POPPY_DOMAIN_NOT_FOUND` (400) for a domain that is not listed, `POPPY_ISSUER_UNAVAILABLE` (409) |
| GET `/v1/poppies/<id>/public-documents` | `domain` (no `customer_id`; used by the public document route) | Documents of an active, not deleted configuration, whatever its domain check says. Every refusal (no such configuration, domain not listed, unusable issuer) is 404 |
| POST `/v1/poppies/<id>/domain-check` | `{customer_id}` | `poppy` and `domains[]` (`domain`, `verified`, `poppy_json_check` and `oauth_protected_resource_check` with `verified` and `reason`) in stored order. `POPPY_DOMAIN_CHECK_TOO_FREQUENT` and `POPPY_DOMAIN_CHECK_BUSY` (429), `POPPY_DOMAIN_CHECK_SUPERSEDED` and `POPPY_ISSUER_UNAVAILABLE` (409) |
| GET `/v1/poppies/<poppy-id>/public-state` | none | `serving`, `reason`, `poppy`, `issuer`, `conversation_endpoint` (the last three are set only while serving); 404 for an unknown, inactive or deleted poppy |

Sign-in operations, all below `/v1/poppies/<id>` (no `customer_id`; secrets travel in bodies, and request and response bodies are not logged):

| Method and path | Body | Result |
|---|---|---|
| GET `/keys` | none | `[{kid, alg, jwk}]` |
| POST `/tokens` | `claims` (with `exp` at most 24 hours ahead) | `{token, kid}`; `iss` is set by the service |
| POST `/authorization-codes` | `client_id`, `phone_number` or `email`, `scopes, redirect_uri, code_challenge` | `{code, expires_in, grant_id}` |
| POST `/authorization-codes/redeem` | `code, client_id, redirect_uri, code_verifier` | `{grant, refresh_token, refresh_token_expires_in}` |
| POST `/device-codes` | `client_id, scopes` | `{device_code, user_code, expires_in, interval}` |
| POST `/device-codes/lookup`, `/deny` | `user_code` | `{client_id, scopes, status, tm_expire}` |
| POST `/device-codes/approve` | `user_code`, `phone_number` or `email`, `scopes` | same |
| POST `/device-codes/poll` | `device_code, client_id` | as redeem |
| POST `/refresh-tokens/rotate` | `refresh_token, client_id, scopes` (optional subset) | as redeem |
| POST `/refresh-tokens/revoke` | `refresh_token, client_id` | empty; an unknown token is a success |
| GET `/grants/<grant-id>` | none | grant with its effective scopes |

Administration, also below `/v1/poppies/<id>` and limited to the customer of the configuration:

| Method and path | Body | Result |
|---|---|---|
| POST `/signing-keys/rotate` | `customer_id`, `revoke_previous` | `{kid}`; `POPPY_SIGNING_KEY_NOT_FOUND`, `POPPY_SIGNING_KEY_LIMIT` or `POPPY_SIGN_IN_NOT_CONFIGURED` (failed precondition) |
| POST `/grants/revoke` | `customer_id` | `{revoked}` |

Error reasons: `POPPY_NOT_FOUND` (404), `POPPY_SIGN_IN_DISABLED`, `POPPY_SIGN_IN_NOT_CONFIGURED`, `POPPY_INVALID_GRANT`, `POPPY_AUTHORIZATION_PENDING`, `POPPY_SLOW_DOWN`, `POPPY_ACCESS_DENIED`, `POPPY_EXPIRED_TOKEN` (failed precondition), `POPPY_UNAUTHORIZED_CLIENT` (403), `POPPY_INVALID_REQUEST`, `POPPY_INVALID_SCOPE` (400), `POPPY_USER_CODE_NOT_FOUND`, `POPPY_GRANT_NOT_FOUND` (404).

`page_size` 0 or omitted means 100, and the maximum is 100. `page_token` is a time in `2006-01-02T15:04:05.000000Z` form (the `tm_create` of the last item of the previous page); a malformed token is 400. A malformed or missing `customer_id` is 400.
