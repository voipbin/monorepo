# Poppy sign-in pages and sign-in enablement

## 1. Scope

The API gateway serves the two browser sign-in flows of a Poppy issuer and the documents of a
configuration with sign-in on advertise them.

- Direct Sign-In: the authorization endpoint (OAuth 2.0 authorization code with PKCE S256).
- Device Sign-In: the device authorization endpoint and the verification page (RFC 8628).
- The user proves a mobile number by a text message code.
- Discovery: issuer metadata and `poppy.json` of a configuration with sign-in on.

Not in scope: enforcing access tokens on the conversation routes and handing the verified number to
the Flow, which the conversation routes do. No new RPC, table, environment variable or shared-library
change.

## 2. Routes

| Route | Purpose |
|---|---|
| `GET /poppies/{slug}/authorize` | authorization request of an agent; shows the phone page |
| `POST /poppies/{slug}/authorize` | every step of the Direct flow |
| `POST /poppies/{slug}/device_authorization` | device authorization request (`private_key_jwt`) |
| `GET /poppies/{slug}/device` | verification page; `user_code` prefills the field |
| `POST /poppies/{slug}/device` | every step of the Device flow |

A slug that is not served answers the same 404 as the other public routes. Every POST carries a
hidden `action` field that names the step.

## 3. Sign-in on

A configuration offers sign-in when `sign_in_enabled` is true and a source number is set.
`poppy.json`, the pages and the device authorization endpoint use this condition. The issuer metadata
additionally requires that the issuer has signing keys.

The permissions of a sign-in are the configured `sign_in_scopes` followed by the platform scope
`voipbin:history` (`OfferedScopes()`), so there is always one to ask for. `poppy.json`, the metadata
and the consent pages list both.

## 4. Documents

`poppy.json`, sign-in off: unchanged, byte for byte.

`poppy.json`, sign-in on:

```json
"auth": {
  "disabled": false,
  "issuer": "https://api.example/poppies/shop",
  "scopes": {
    "orders:read": "See your orders",
    "voipbin:history": "Read your previous conversations with this company."
  },
  "scope_hints": {
    "orders:read": { "changes": "none", "personal_data": true },
    "voipbin:history": { "changes": "none", "personal_data": true }
  }
}
```

Issuer metadata, sign-in on, adds `authorization_endpoint`, `device_authorization_endpoint`,
`grant_types_supported` `refresh_token`, `authorization_code`,
`urn:ietf:params:oauth:grant-type:device_code`, `response_types_supported` `["code"]`,
`code_challenge_methods_supported` `["S256"]`, `scopes_supported` and
`authorization_response_iss_parameter_supported`, and for the token and revocation endpoints the
authentication method `private_key_jwt` with the signing algorithms `ES256` and `PS384`. With
sign-in off the metadata is unchanged.

### Domain check

The hourly domain check compares the published `poppy.json` with the generated one and ignores
exactly `auth.disabled`, `auth.scopes` and `auth.scope_hints`, in both directions and in every
state. Turning sign-in on or off, or editing a scope, therefore never stops a configuration that is
serving. `auth.issuer`, `organization` and `agent` are compared as before. The largest document the
check reads is raised to 256 KiB, so that 50 scopes with long descriptions still fit. The customer republishes
`poppy.json` to announce a changed sign-in setting; authorization is always decided by the stored
settings, never by the published document.

## 5. Agent identity

The agent is the `client_id`, an HTTPS URL of its client metadata document. The gateway fetches it
with the same network guard as the key lookup (HTTPS, port 443, public addresses, no redirect,
100 KiB), requires its `client_id` member to equal the URL, and reads `client_name` and
`redirect_uris`. The result has its own cache entry and its own lookup slots, so that pages opened
without authentication can not delay token or conversation requests.

A redirect URI is accepted when it is listed in the document and is either HTTPS on the host of the
`client_id`, or a loopback address (`http://127.0.0.1` or `http://[::1]`), where only the port may
differ from the listed value. A redirect URI with a fragment or user information is refused; its
query is kept when the answer parameters are added.

Sign-in accepts what the sign-in storage accepts, and checks it before the first page: `client_id`
at most 512 and `redirect_uri` at most 2048 printable ASCII characters, `state` at most 1024
characters, and a `code_challenge` of 43 base64url characters with `code_challenge_method=S256`
stated. A repeated parameter is refused, except `resource` (RFC 8707).

Display: the name has control and bidirectional characters removed and is cut at 60 characters; an
empty name shows the domain. The domain is the host of the `client_id` in ASCII (punycode). The
organization name is cut at 80 characters and is shown with the first domain of the configuration.
A lookup that can not run now shows a "try again" page, not the "link doesn't work" page. On the
Device review a failed lookup shows the domain as the name. The document is cached for 5 minutes.

## 6. Flows

The screens have no script, forms only, one style block, the footer
"Sign-in page hosted by VoIPBin for (organization)". All permissions are approved or declined
together. Every page a user approves on (approve, Device review and Device code) says "Your
verified phone number will be shared with (organization).", whatever the permissions are.

### Direct

1. `GET authorize` validates `client_id` and `redirect_uri`. A failure shows the "link doesn't
   work" page and never redirects.
2. Other errors of the request show a page with a button back to the agent that carries `error`,
   `state` and `iss`: `response_type` is not `code` (`unsupported_response_type`), no S256
   `code_challenge` (`invalid_request`), missing or unknown `scope` (`invalid_scope`), a
   `resource` that is not a domain of the configuration (`invalid_target`), blocked client
   (`unauthorized_client`), sign-in off (`unauthorized_client`).
3. phone, then code, then approve. The consent page is always shown.
4. Approve creates the authorization code and shows the result page, which returns to the agent by
   `meta refresh` and a link with `code`, `state` and `iss`. Decline returns
   `error=access_denied`.

### Device

1. `device_authorization` authenticates the agent, creates the codes and answers `device_code`,
   `user_code`, `verification_uri` (`<issuer>/device`), `verification_uri_complete`, `expires_in`
   and `interval`. Errors: `invalid_request`, `invalid_client`, `invalid_scope`, `invalid_target`,
   `unauthorized_client` (sign-in off), `temporarily_unavailable` (503, or 429 with `Retry-After`
   over a limit). A blocked client is
   `invalid_client`, as at the token endpoint.
2. The user enters the user code. Opening the link approves nothing.
3. review, then phone, then code. The last button, "Verify and approve", checks the text message
   code and approves in one step. Decline denies the device code.

## 7. Server state

A flow is one record in Redis, valid for 10 minutes (Device: not longer than the device code). The
browser holds only a random browser id in the cookie `__Host-poppy_browser` (Secure, HttpOnly,
SameSite=Lax, Path=/). A POST is accepted only when

- the CSRF field equals the value derived from the cookie, and
- the flow id field names a record that belongs to that browser id and slug.

Phone number, step, scopes, redirect URI, state and the challenge are read from the record, never
from the form. Parallel tabs have separate records. The step changes are atomic: each step is
accepted once, a code attempt is compared and counted in one step, a correct code is consumed once,
and a new number or a new code invalidates the previous code. The approved number is the number
that received the code.

A decline is accepted also after the settings changed. On every POST the configuration is read
again: sign-in off or a blocked client ends the flow.
The permissions shown are the requested ones that are still configured, and exactly the shown ones
are approved. When none is left, or one disappears while the user decides, the flow ends with
`invalid_scope`.

The cookie is set only when the browser has none. A POST without a matching cookie, CSRF value or
record shows the "request expired" page.

### Repeated and failed steps

- A step that was already done shows the result of the first time. A repeated approval therefore
  shows the same return link; a second request that arrives while the first one is still running
  waits for its result.
- A new text message code replaces the old one only when the send succeeded. Every send that was
  reserved counts as one of the codes of the flow.
- After a correct code, an approval that fails for a temporary reason can be submitted again with
  the same code. A definite refusal (sign-in off, client blocked, user code used or expired) shows
  its screen. When a Device approval did not answer and the retry finds the user code approved or
  consumed, the result page is shown.

## 8. Text message and limits

The message is `123456 is your sign-in code. It expires in 5 minutes. Do not share it.` (one
segment, no text from the agent). It is sent with the redacted send operation of the message
service from the configured source number, so the code is not stored with the message.

| Limit | Value |
|---|---|
| code | 6 digits, 5 minutes, 3 tries |
| codes per flow | 3 |
| resend interval | 30 seconds |
| sends per phone number, all configurations | 5 per hour, 10 per day |
| sends per client address | 10 per hour, 30 per day |
| sends per configuration | `sign_in_daily_send_limit` per UTC day |
| flow starts per client address | 60 per 10 minutes |
| user code submissions per client address | 30 per 10 minutes |
| user code submissions per configuration | 300 per 10 minutes |
| device authorizations per configuration and agent | 600 per 10 minutes |

All counters are in Redis and are checked and reserved in one atomic script before the send, so
several gateway instances share them. When Redis does not answer, nothing is sent. When the message
service refuses the destination, the reservation of the phone number and of the configuration is
released; the address and flow counters are not. Every other error keeps the reservation.

The client address of these limits is the peer of the connection, or, when the peer is a private or
loopback address, the last value of the last `X-Forwarded-For` line. An IPv6 address counts by its
/64 prefix. The limits per phone number and per configuration apply whatever the address is. Device authorizations are also limited to 3000 per
configuration per 10 minutes. A flow start is counted before the agent document is fetched. The
phone number is read with spaces, hyphens, dots and parentheses removed and must be in E.164 form.
The sign-in routes have their own in-process rate limiter, separate from the token routes.

### Screens of the limits and errors

| Case | Screen |
|---|---|
| wrong code | wrong code, tries left |
| tries used up | too many tries, send a new code |
| code older than 5 minutes | code expired, send a new code |
| resend within 30 seconds, or phone/address limit with a code outstanding | code page with the wait |
| phone/address limit on the first send | phone page with "Too many codes were requested" and the wait |
| configuration daily limit | daily limit page (resend: note on the code page) |
| resend after the third code | code page with "no more codes, the last one still works" |
| third code used up or expired, flow or device code expired | request expired |
| number not in E.164 form | invalid phone number on the phone page |
| flow start or user code limit | wait message |
| destination refused | number not supported |
| approval failed for a temporary reason | the same page with "Something went wrong on our side. Try again." |
| permissions gone | "This request changed" with "Start again from (agent)" |
| agent document not readable now | "Try again in a few minutes" |
| other send failure | we couldn't text you a code |
| user code unknown / used | the two user code screens |

In the Direct flow the screens that end a flow have a "Return to (agent)" button, when the redirect
URI is known: a request whose record is gone has none, and its page says "your agent" in place of
the agent name. It adds `error`, `state` and `iss` to the
redirect URI. The Device screens have no button.

| Screen | `error` |
|---|---|
| sign-in off, agent blocked | `unauthorized_client` |
| request expired | `access_denied` |
| we couldn't text you a code, daily limit | `temporarily_unavailable` |
| permissions no longer configured | `invalid_scope` |

## 9. Page security

- `Cache-Control: no-store`, `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff`,
  `X-Frame-Options: DENY`.
- `Content-Security-Policy: default-src 'none'; style-src 'sha256-…'; form-action 'self';
  frame-ancestors 'none'; base-uri 'none'`.
- No `Origin` check: with `no-referrer` browsers send `Origin: null` on form posts.
- Templates are `html/template`; every value from the agent or the customer is escaped.
- Return to the agent is a `meta refresh` and a link, not a redirect of the POST response
  (`form-action 'self'` would block it).
- Phone numbers and codes travel only in POST bodies. The access log masks `user_code`, `state`
  and the browser cookie. Handlers do not log phone numbers, codes, user codes, state or flow ids.

## 10. Compatibility between the two services

Either deployment order works. New webchat service with an older gateway: `poppy.json` says sign-in
is on while the metadata lists only `refresh_token`, so agents stay signed out. New gateway with an
older webchat service: `poppy.json` still says `auth.disabled: true`, so agents do not start
sign-in. In both cases conversations keep working.

## 11. Verification

- Unit and HTTP tests with mocked RPC and message sending, Lua scripts on an in-memory Redis
  including concurrent reservations.
- The document bytes of a sign-in-off configuration are pinned; the domain check is tested with
  old and new documents in both directions.
- No real text message is sent.

## 12. Implementation

### bin-webchat-manager

- `models/poppy/signin.go`: `OffersSignIn()` and `OfferedScopes()` (section 3), used by both services.
- `models/poppy/document.go`: `auth.scopes` and `auth.scope_hints` with `omitempty`;
  `disabled` is `!OffersSignIn()`. Scope maps are encoded with sorted keys.
- `pkg/domaincheckhandler`: the comparison of `poppy.json` (not of the other document) removes the
  three members of section 4 from both objects; `maxDocumentBytes` is 256 KiB.
- `docs/domain.md`.

### bin-api-manager

| File | Content |
|---|---|
| `models/poppy/metadata.go` | new metadata members, `omitempty`, after the existing ones |
| `models/poppy/page.go` | `Page` (screen name and data), page input, authorization request, client document, device authorization request and response, flow record |
| `pkg/poppysession/client.go` | `Verifier.ClientDocument(ctx, clientID)`: guarded fetch, own limiter and cache entry (5 minutes, failure 30 seconds); errors: invalid client, `ErrBusy` |
| `pkg/cachehandler/poppy_signin.go` | `PoppyFlowCreate`, `PoppyFlowGet`, `PoppyFlowSwap` (Lua compare of `version`, keeps the TTL), `PoppyLimitReserve` (Lua: all limits or none, returns the failed limit and its TTL), `PoppyLimitRelease`, `PoppyClientDocGet/Set` |
| `pkg/servicehandler/poppy_signin.go` | flow creation and lookup, browser binding, configuration check, Direct steps |
| `pkg/servicehandler/poppy_signin_device.go` | device authorization and Device steps |
| `pkg/servicehandler/poppy_signin_sms.go` | limit reservation, code, redacted send, code verification |
| `pkg/servicehandler/poppy_public.go` | metadata of a configuration with sign-in on |
| `server/poppy_pages.go` | routes, form reading (8 KiB, one value per name), cookie, client address, headers |
| `server/poppypages/` | embedded templates and the style sheet of the pages |
| `lib/logmask` | `user_code`, `state`, `__Host-poppy_browser` |
| `cmd/api-manager/main.go` | route registration; limiter `poppy_sign_in` with the values of `poppy_public` |
| `docsdev/source/poppy_*.rst` and the built HTML | sign-in setup, both flows, limits, republishing |
| `docs/routing.md`, `docs/architecture.md`, `docs/operations.md` | the new routes and limiter |

`ServiceHandler` gains `PoppyAuthorizeStart`, `PoppyAuthorizeStep`, `PoppyDeviceStart`,
`PoppyDeviceStep` and `PoppyDeviceAuthorization`. They take domain values and return `*poppy.Page`
or the response model; `server` only reads the request and renders.

Metadata of a configuration that offers sign-in asks `WebchatV1PoppyKeyList`; a failed call fails
the request, so that a temporary error is never answered with a sign-in-off document.

`device_authorization` checks `client_id` against the 512 character limit and verifies the
assertion before it counts against the agent's limit.

### Flow record

`version`, `device`, `poppy_id`, `slug`, `browser_hash`, `step`, `client_id`, `client_name`,
`scopes`, `redirect_uri`, `state`, `code_challenge`, `user_code`, `phone`, `code_hash`,
`code_expire`, `tries`, `codes_sent`, `send_seq`, `sending_until`, `approving_until`,
`approve_unanswered`, `result_url`, `ended`.

Key: `api-manager.poppy_flow.<sha256(flow id)>`. Flow id and browser id are 32 random bytes. The
CSRF value is HMAC-SHA256 of a fixed label keyed by the browser id. The code hash covers the flow
id and the code; the comparison is constant time.

A Direct flow starts with the authorization request. `GET device` creates no record; the user code
submission (`lookup`, with the CSRF value) creates one at `review`.

### Steps

| `step` | Accepted actions | Next |
|---|---|---|
| `review` (Device) | continue, decline | `phone`, `declined` |
| `phone` | send, decline | `code`, `declined` |
| `code` | verify, resend, change number, decline | Direct `verified`, Device `approving`; `code`; `phone`; `declined` |
| `verified` (Direct) | approve, decline | `approving`, `declined` |
| `approving` | none: the request waits for the result | `done`, back to the previous step, `ended` |
| `done`, `declined`, `ended` | none | the stored screen |

An action that the step does not accept (back button, second click) shows the screen of the current
step. "change number" clears `phone` and `code_hash`.

Every change is read, modify, swap; a lost swap reads again. While the send lease is held every
action waits for it. `lookup` is the one POST without an existing record.

**Send.** (1) A swap takes the send lease (`sending_until`, 15 seconds), increments `codes_sent`
(at most 3) and `send_seq`. A request that finds the lease waits until it is released and shows the
current screen. (2) Limits are reserved; when refused, `codes_sent` is taken back. (3) The redacted
send. (4) On success one swap, only if `send_seq` and `step` are still the same, writes `phone`, `code_hash`,
`code_expire`, `tries` = 3 and `step` = `code` together. On failure the lease is released and
`phone`, `code_hash` and `step` stay as they were, so a code always belongs to the number that
received it.

**Verify.** One swap requires an unexpired code with a try left and compares the code: a wrong
code takes a try, a correct code advances the step and keeps its try. A second submission of the
same code therefore shows the result of the first. The 5 minute lifetime applies.

**Approve.** The swap to `approving` sets `approving_until` (10 seconds), so only one request calls
the storage. Other requests wait for the result. A temporary failure, or a lease that ran out,
returns to the previous step and sets `approve_unanswered`. When a Device approval of such a flow
is answered with "user code not found", the user code is looked up: `approved` or `consumed` shows
the result page, anything else its screen. A decline of such a flow that is answered the same way
is looked up in the same way. `approve_unanswered` stays set for the life of the flow, also across
a new code or a new number; such a flow that can not go on shows "try again", not a page that says
nothing was approved. A lookup refused because sign-in is off or the client is blocked ends the
flow with that screen. A Device decline calls the storage first and records `declined` only
when it succeeded; a temporary failure stays on the current step.

### Answers of the sign-in storage

The mapping uses the reason of the typed error, never its status.

| Call | Reason | Screen or answer |
|---|---|---|
| lookup | `POPPY_USER_CODE_NOT_FOUND` | user code unknown |
| lookup | status other than `pending` | user code used |
| approve | `POPPY_USER_CODE_NOT_FOUND` | see above, else request expired |
| deny | `POPPY_USER_CODE_NOT_FOUND` | user code used |
| lookup, approve, code create | `POPPY_UNAUTHORIZED_CLIENT` | agent blocked |
| lookup, approve, code create | `POPPY_SIGN_IN_DISABLED` | sign-in off |
| approve, code create | `POPPY_INVALID_SCOPE` | request changed |
| code create | `POPPY_INVALID_REQUEST` | request expired |
| device code create | invalid scope, blocked client, sign-in off, invalid request | `invalid_scope`, `invalid_client`, `unauthorized_client`, `invalid_request` |
| device code create | `POPPY_NOT_FOUND` | the 404 of an unserved slug |
| any | every other error | temporary: try again, `temporarily_unavailable` |

### Limits

Keys `api-manager.poppy_limit.<kind>.<sha256(values)>`; no phone number or address appears in a key.
One reservation lists every counter of the operation with its limit and window. The script first
checks all of them and then increments all. A window is fixed and starts with its first increment.
The resend interval is a counter of the configuration and phone number with limit 1 and a 30 second
window. The configuration's daily key contains the UTC date. A release decrements exactly the keys
of the reservation, only when they exist and are above zero, and keeps their TTL. A flow swap never
creates a missing record.

### Send errors

`DESTINATION_NOT_WHITELISTED` and the destination format reasons of the message service: release
phone, resend and configuration counters, "number not supported". Anything else: "we couldn't text
you a code".

### Tests

| Area | Cases |
|---|---|
| documents | off bytes pinned; on document; metadata off unchanged bytes, on members, no signing key, key list failure |
| domain check | old and new documents against both settings; changed `issuer` fails; the other document is compared in full |
| authorize request | each refusal; no redirect for a bad client or redirect URI; every redirect URI rule |
| client document | guard, `client_id` mismatch, cache, own slots; name and domain clean up |
| device authorization | assertion, every error code, limits |
| flows | full Direct and Device with mocked RPC and send; decline; back button; configuration turned off in between |
| send | double submit; late send after a newer one; failed send after a number change; decline or number change during a send or a verification |
| code | three tries, expiry, three codes, parallel attempts |
| approval | repeated and parallel approve; approve and decline at once; lease ran out; unanswered Device approval; user code approved by another flow |
| answers | every row of the mapping table |
| limits | each limit; parallel reservations from two clients of one in-memory Redis; release by reason; release of an expired key; change of the UTC day; Redis error sends nothing |
| page security | headers, CSRF and cookie mismatch, flow id of another browser or slug, hostile client name, `X-Forwarded-For` and IPv6 /64, nothing of phone or code in logs or URLs, log mask names |
