# Poppy email sign-in: design

## 1. Problem

A Poppy configuration can sign a user in only with a code sent by text message, so sign-in needs a number of the
customer. This change adds a code sent by email and lets the customer turn each method on when the configuration is
created or later.

Fixed requirements:

- Phone and email are turned on per configuration, each on its own. With both on, the user chooses.
- Both can be set at creation and changed later. Omitted at creation means off.
- A phone account and an email account are separate. They are never linked.
- The sender is the platform address of `bin-email-manager`. There is no option for it.
- One daily send limit (`sign_in_daily_send_limit`, 300 at creation) counts both methods. Creation does not take the
  scopes or the limit.
- A configuration that exists today behaves as before.

`bin-email-manager` does not change: the existing redacted send RPC is used.

## 2. Settings contract

### 2.1 Fields

| field | POST | PUT | response | meaning |
|---|---|---|---|---|
| `sign_in_enabled` | optional | optional | yes | master switch; in a response true when a method is on |
| `sign_in_phone_enabled` (new) | optional | optional | yes | phone sign-in |
| `sign_in_email_enabled` (new) | optional | optional | yes | email sign-in |
| `sign_in_source_number` | optional (new) | optional | yes | number that sends the text codes; kept after phone is off |
| `sign_in_scopes` | ignored | optional | yes | as before |
| `sign_in_daily_send_limit` | ignored | optional | yes | codes per day, both methods together |

An omitted or `null` field is "not given".

### 2.2 Rules

`E`, `P`, `M` are `sign_in_enabled`, `sign_in_phone_enabled`, `sign_in_email_enabled`.

One pure function, `poppy.ResolveSignIn(storedPhone, storedEmail, change, create)`, returns the resulting methods.
`bin-poppy-manager` applies it to the stored row; `bin-api-manager` uses the same function to decide whether the source
number has to be checked.

PUT first treats a value of `E`, `P` or `M` that equals the stored state (`E` stored = phone or email) as not given, so a
client that sends back a whole GET answer with one change behaves as it did before.

| PUT, values left | result |
|---|---|
| none | stored methods |
| `E=true` (stored: both off) | the given `P`, `M`; with `E` alone, phone on |
| `E=false` | both off; `P=true` or `M=true` left over is 400 `POPPY_SIGN_IN_METHOD_CONFLICT` |
| `P` and/or `M` | those values; the others stay |

| POST | result |
|---|---|
| nothing | off |
| `E=true` alone | phone |
| `P`, `M` (`E` omitted or true) | as given |
| `E=false` with `P=true` or `M=true`; `E=true` and no method on | 400 `POPPY_SIGN_IN_METHOD_CONFLICT` |
| `E=false` otherwise | off |

Then, in `bin-poppy-manager`:

- phone on in the result and no source number: 400 `POPPY_SIGN_IN_SOURCE_REQUIRED`;
- sign-in goes from off to on and no signing key can be made: 400 `POPPY_SIGN_IN_NOT_CONFIGURED`.

A PUT writes the phone column when the request held `E` or `P`, and the email column when the request held `M` or the
value changes. The write stays conditional on `tm_update` with the existing retry.

POST validates everything, prepares the signing key and only then inserts the row, so a refused request leaves no
configuration behind. A key that was made for a row whose insert then fails is an orphan row of `poppy_keys` that
nothing reads.

### 2.3 Source number ownership (`bin-api-manager`)

- A number is given: it is checked as today. When the check refuses it, the stored row is read, and the refusal is
  dropped only when the given number equals the stored one and phone is off in the result (a kept number that was
  released does not block saving an email-only configuration).
- When the refusal is dropped, the number is not written at all (it equals the stored one), so a concurrent change of
  the number cannot be overwritten with a number that was not checked.
- No number is given: the stored number is checked when the request holds `E=true` or `P=true` and phone is on in the
  result. An email-only request never checks a stored number.
- POST: a given number is always checked. There is no stored row to read.

### 2.4 Where the values live

`sign_in_enabled` keeps its stored, cached and internal RPC meaning: **phone sign-in**. The new column and field
`sign_in_email_enabled` is added next to it. The master switch is computed only in `ConvertWebhookMessage`
(`sign_in_enabled = phone || email`, `sign_in_phone_enabled = phone`).

So an instance of the previous version reads an email-only configuration as "sign-in off", and never offers again a
phone sign-in that was turned off while its number was kept. No backfill is needed.

The sign-in fields of a creation request were ignored until now and take effect with this change; the public
documentation says so.

In the RPC create and update requests `sign_in_enabled` carries the external value (the master switch), and the two new
fields are added.

Model helpers: `PhoneSignIn()` (phone on and a number), `EmailSignIn()`, `OffersSignIn()` (either), `SignInOn()`
(either flag), `MethodEnabled(method)`.

Cache: an entry written by the previous version has no `sign_in_email_enabled` key and would read as "email off"; a PUT
that sends such a GET answer back would then turn email off. `cachehandler.PoppyGet` treats an entry without the key as
a miss. The cache key does not change, so a write of either version still replaces the entry.

## 3. Account identity and storage

### 3.1 Grants (`bin-poppy-manager`)

`poppy_grants` gets `email varchar(255) NOT NULL DEFAULT ''`. A grant holds exactly one of `phone_number` and `email`.
An email grant stores an empty phone number, never a marker: the previous `bin-api-manager` refuses a grant without a
phone number.

The authorization code creation and device approval RPCs get `email`; exactly one of the two must be given.

### 3.2 Conversations (`bin-conversation-manager`)

`conversation_poppy_conversations` gets `account_email varbinary(255) NOT NULL DEFAULT ''` and the index
`(poppy_id, account_email)`. `varbinary` compares bytes on every engine and collation, the same way the Go code does.

| account | `account_phone_number` | `account_email` |
|---|---|---|
| none | `''` | `''` |
| phone | the number | `''` |
| email | `email` (fixed marker) | the address |

The marker makes the previous version read the row as "has an account that does not match":

- a signed out request is asked to sign in;
- a signed in phone request is "not found" (no number equals the marker);
- the bind of the previous version writes only where `account_phone_number = ''`;
- its history query searches by a verified phone number.

A marker row with an empty email (a Direct conversation copied by code that does not know the column) matches nobody.

Every account comparison and copy uses both columns: `checkAccount`, `getOwned`/bind, `Create` (new state, Direct child
copy, parent condition), `writeAccepted`, `MessageCreate`, `stateOperation`, `Close`, the event read, the history query,
`PoppyAccountBind` (bind and child copy) and the write condition `ExpectAccount`, which becomes a struct of both values.

`SignIn` gets `email`. `Owner.Validate` requires exactly one of a phone number (not the marker) and a lower case address
of at most 254 bytes. The previous version refuses a sign-in without a phone number, so a new caller with an email
sign-in fails closed against it.

### 3.3 Canonical form of an address

`verification.NormalizeEmail` (exactly one plain ASCII address, at most 254 bytes), then
`address.NormalizeTarget(TypeEmail)` (lower case). Addresses that differ only in case are one account. A `+` part is
kept for the account and removed only for the send limits (`verification.EmailLimitKey`). The same check is one helper,
`pmpoppy.IsSignInEmail`, used by `bin-poppy-manager` and `bin-conversation-manager` to accept only the canonical form.

## 4. Sign-in pages (`bin-api-manager`)

Screens follow the existing template and style; forms only, no script.

- Start: both methods offered: a choose screen. One: its input screen. Phone-only pages are unchanged.
- With both offered, the phone screen has "Use email instead" and the email screen "Use a mobile number instead".
- The code, expired code, too many tries, approve and device review screens show the address or number of the flow and
  the words of the method.
- The facts row lets a long address wrap.

Flow record (Redis, shared by all instances):

- new field `email`; an address is never stored in `phone`;
- new steps `choose`, `email`, `email_code`, `email_verified`. The previous version does not know them: its Direct
  forms, the decline included, answer "try again" (Direct declines only the steps it knows; a Device decline works),
  and for an email-only
  configuration, which it reads as sign-in off, other forms end the flow as "sign-in off";
- a `verified` or code step, or an approval, with neither a number nor an address ends the flow as expired. This covers
  a flow that an instance of the previous version wrote back without the new field.

An approval without an answer goes back to the step it came from (`email_verified`, Device `email_code`), as for a
phone flow. A flow that ends because it has neither value after such an approval shows the "gone" screen, which does
not claim that nothing was approved.

The number of codes of one flow (3) is counted per flow, whatever method or address was used.

A method that is turned off while a flow is open: the form is not acted on. When the other method is still offered the
flow goes to its input screen and drops the number or address and code; when none is, the flow ends with "sign-in off"
as today. Decline always works.

Messages:

| case | text |
|---|---|
| not an address | That doesn't look like an email address. Check it and try again. |
| `EMAIL_DESTINATION_INVALID` | We can't email this address. Try a different one. |
| any other send failure | We couldn't email you a code. The problem is on our side, not your address. |
| new code | We emailed you a new code. Use the newest one. |
| daily limit | We can't email a code today |

The send to the provider is asynchronous, so the code screen mentions the spam folder and keeps "send a new code" and
"use a different email".

The request that a Device flow shows before sign-in names what may be shared by the offered methods: the phone
number, the email address, or either of them.

## 5. The email

Sent with `EmailV1EmailSendRedacted` (stored record and events hold placeholders for the subject and body). Plain text.

Subject: `Your sign-in code`

```
482913 is your sign-in code for Example Dental.

It expires in 5 minutes. Do not share it.
If you did not ask for this code, you can ignore this email.
```

The name is the effective organization name of the customer. Control characters and line breaks become spaces, format
characters (bidirectional ones among them) are removed, spaces are collapsed. When the name is empty, or looks like a
link (`://`, `www.`, or `label.tld`), the body is the text message sentence without a name. Otherwise it is cut to 64
characters. Nothing chosen by the agent is in the email, and the code is not in the subject.

Limits of this: the name is chosen by the customer and is sent from the shared sender address; a text that is not shaped
like a link passes. The limits per address, per client address and per configuration per day apply. There is no limit
across the configurations of one customer. Each email is charged to the customer.

## 6. Limits and metrics

| limit | key | value |
|---|---|---|
| resend | configuration + number, or + address limit key | 1 per 30 s |
| per address | number, or address limit key | 5 per hour, 10 per day |
| per client address | shared by both methods | 10 per hour, 30 per day |
| per configuration | shared by both methods | `sign_in_daily_send_limit` per day |
| per flow | shared by both methods | 3 |

The keys of the text message limits do not change. A refused destination gives back the address and configuration counts,
as today. The reservation and the send lease are unchanged, so parallel requests of one flow send once.

New metrics `api_manager_poppy_email_send_total{result}` and `api_manager_poppy_email_limit_total{limit}`. The `sms`
metrics keep their names and count only text messages.

## 7. What is checked when a method is off

| point | check |
|---|---|
| authorize, device, device_authorization routes, metadata, `poppy.json` | `OffersSignIn()` |
| send, verify, resend, approve (pages) | the method of the flow is offered |
| authorization code creation, device approval (`bin-poppy-manager`) | the method of the given account is on |
| code exchange, device poll | the method of the grant is on |
| device code creation and lookup | a method is on |
| token and revoke routes (`PoppyPublicSignIn` active) | `SignInOn()`, or signing keys exist (as today) |
| access token on a request (`poppyVerifySignIn`) | the method of the grant is on |
| open event stream (`poppyStillSignedIn`) | the method of the sign-in is on |
| `poppy_authorization_request` (`bin-conversation-manager`) | a method is on |
| refresh, revoke | not checked, as today |

A grant or sign-in that does not hold exactly one of a number and an address is refused everywhere; an absent address
never means "phone".

The other method is not affected. Turning the method on again lets the kept grants work.

`poppy.json` carries no method, so it has to be published again only when sign-in as a whole changes. The domain check
does not compare the `auth.disabled` and scope members.

## 8. Flow variables, logs and other exposure

| variable | value |
|---|---|
| `voipbin.poppy.sign_in_method` (new) | `phone`, `email`, or empty when signed out |
| `voipbin.poppy.email` (new) | the address of an email sign-in, else empty |
| `voipbin.poppy.phone_number` | the number of a phone sign-in, else empty |

Every variable is always set. The history of an account holds only conversations of the same kind and value.

- Codes are never logged, counted, stored in an email record or returned.
- Addresses are not logged or used as metric labels by api, poppy, conversation and flow manager; log lines carry
  identifiers and the reason of an error. `logredact` of `bin-flow-manager` handles `voipbin.poppy.email` like the other
  sign-in values.
- The address is in the email record and its events (existing behavior of the email service) and in the Flow variable
  given to the customer.

## 9. Schema change: impact analysis

| migration | statement |
|---|---|
| poppy `000002` | add column `poppy_poppies.sign_in_email_enabled tinyint(1) NOT NULL DEFAULT 0` |
| poppy `000003` | add column `poppy_grants.email varchar(255) NOT NULL DEFAULT ''` |
| conversation `000010` | add column `conversation_poppy_conversations.account_email varbinary(255) NOT NULL DEFAULT ''` |
| conversation `000011` | add index `(poppy_id, account_email)` |

All with `ALGORITHM=INPLACE, LOCK=NONE`, one statement per file.

1. **Destructive operations:** none in any up. The downs drop the new columns and index; the three column downs are
   marked `-- DOWN-LOSSY`.
2. **Compatibility while versions are mixed:** the previous code names its columns in reads and inserts, so the new
   columns are ignored and take their defaults. The new code runs only after its own migration (applied before it
   listens). The one-time data copy of poppy-manager lists its columns, so it gets the defaults.
   The data copy list (`dataImportTables`) does not change, and the source tables of its test do not get the new
   columns; the test schema declares them `NOT NULL DEFAULT`.
3. **Lock and duration:** online (`LOCK=NONE`): reads and writes continue, also while MySQL rebuilds a table. Measured
   times on both engines are in section 12.
4. **Rollback:** revert the code; the columns stay. The migration helper starts an older image on a newer database. A
   migration that stopped half way leaves the version dirty and the service does not start: check in
   `information_schema` whether the column or index of that version exists, run `<service>-control migrate force <that
   version>` when it does and `force <previous version>` when it does not, and start again.
5. **Data loss:** none on upgrade or code rollback. A down migration loses the values of the dropped column; marker rows
   stay closed to everyone after the conversation down.

## 10. Mixed versions and rollback of the code

No state of mixed versions opens an email conversation to another account or writes a number onto it (section 3).

| combination | effect |
|---|---|
| old api, new poppy, email grant | the token is refused (no phone number) |
| new api, old poppy, email approval | refused (no phone number); Direct ends the request, Device shows "try again" |
| new api, old poppy, existing email grant | neither value reaches the api: refused |
| new api, old conversation, email sign-in | refused by `Owner.Validate` |
| new conversation, old flow-manager | `voipbin.poppy.email` can appear in debug logs of the old instance until it is replaced |
| old page instance, new email flow | "try again" or "sign-in off"; nothing is sent or approved |

Settings written during a rolling upgrade or after a rollback, where an old instance handles part of the request:

- an old poppy-manager drops the two new fields. A request that only had them changes nothing. A request that sends a
  whole GET answer of an email-only configuration that still holds a number, with `sign_in_enabled=true`, turns phone
  sign-in on;
- an old api-manager does not know the new fields. It shows an email-only configuration as off, and sending that back
  turns both methods off;
- an old poppy-manager that gets `sign_in_enabled=false` does not clear the email flag, so email sign-in is on again
  after the upgrade is repeated.

None of these gives access to an account. They end with the rollout.

## 11. Verification

Tests (mocks only, nothing is sent):

| area | what is shown |
|---|---|
| settings | the full PUT and POST tables; the GET answer of an email-only configuration sent back changes nothing; refused creation leaves no row; number ownership cases |
| phone regression | the existing phone sign-in tests pass without changed assertions, except whole-struct comparisons that gain the new fields |
| email success | Direct and Device: input, code, approval, token exchange, conversation use; variables set; the account sees its own earlier history |
| isolation | email vs phone and email vs another email cannot see each other's conversations or history; case variants are one account; `+` variants are two |
| method off | every row of section 7, refresh and revoke still work, turning on again resumes |
| limits | shared daily limit; the flow count is not reset by changing method or address; parallel requests send once (`go test -race`) |
| exposure | debug level log buffers, metrics and the email record hold no code or address |
| mixed version | the rows written by the new code are read and written with the conversation-manager of the base commit in a scratch run: signed out and phone requests are refused, rows do not change, other accounts' history does not include them |
| migrations | `scripts/verify-service-migrations.sh` for both services; `scripts/check-service-migrations.sh` |

## 12. Measured migration times

Scratch containers, 100,000 generated rows per table, one run each:

| migration | MariaDB 12.3 | MySQL 8.0 |
|---|---|---|
| poppy `000002` | 0.2 s | 39 s |
| poppy `000003` | 0.2 s | 13 s |
| conversation `000010` | 0.2 s | 10 s |
| conversation `000011` | 0.6 s | 3 s |

MySQL rebuilds the table for `ALGORITHM=INPLACE` column additions; reads and writes continue (`LOCK=NONE`), and the
new instance does not serve until its migrations end.

## 13. Files

- `bin-poppy-manager`: models, migrations, poppyhandler, signinhandler, dbhandler, cachehandler, listenhandler, test
  schema, docs.
- `bin-conversation-manager`: models/poppy, migrations, poppyhandler, dbhandler, test schema, docs.
- `bin-common-handler`: requesthandler (create and update settings, account of approval) and mock.
- `bin-api-manager`: servicehandler, server, page template and style, models/poppy, poppymetrics, docs, RST docs.
- `bin-flow-manager`: logredact, docs.
- `bin-openapi-manager`: schema and paths; generated code here and in `bin-api-manager`.
- `docs/workflows/service-owned-migrations.md` needs no change (no new table).

Out of scope: the admin console and the integration tests live in other repositories. A self-hosted installation can
send email sign-in codes only when its email service can send from the platform sender; the public documentation says so.
