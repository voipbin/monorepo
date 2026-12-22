# Poppy request authorization (VOIP-1818)

## Goal

A request of a Personal Agent on a Poppy conversation can carry an access token. The token is verified on every
request, the conversation follows the ownership rules of the specification once it uses an account, the company's
flow can ask the user to sign in, and the flow learns the sign-in state of each message through a path that a
flow, a customer API or a visitor cannot write.

Out of scope: Mediated sign-in, DPoP bound tokens, sign-in pages, high risk scopes, voice.

## 1. Verification of a request (bin-api-manager)

A request without `Authorization` is signed out. Nothing changes for it.

A request with `Authorization: Bearer <token>` is checked in this order, after the existing Session check
(which already requires `ath` to match the token):

| Step | Failure answer |
|---|---|
| Sign-in of the configuration is on | 401 `invalid_token` |
| The signing keys of the issuer are read | 503 (temporary) |
| Signature, `typ`, `kid`, `iss`, `aud`, `exp`, `iat`, grant id, `client_id`, `scope` of the token | 401 `invalid_token` |
| `client_id` of the token is the Session `iss` | 400 `invalid_session` (specification 5.3) |
| The grant is read fresh from the storage: revoked, expired, unknown, blocked client, no scope left | 401 `invalid_token` |
| The grant read fails for any other reason | 503 (temporary) |
| Token scopes intersected with the grant's current scopes is not empty | 401 `invalid_token` |

A `DPoP` credential is answered `invalid_token`: this issuer binds no token. A failed check is never treated
as a signed out request.

The result of the check is a sign-in of the request: the phone number of the grant and the effective scopes
(token scopes that the grant and the configuration still allow). It is passed to bin-conversation-manager with
the owner of the request. The token itself is not passed on.

### How fast a revoked grant is refused

- A new request: at once. The grant is read from the database on every request.
- A long poll that is already waiting: it ends within its wait, at most 25 seconds.
- An open event stream: the configuration (sign-in on) and the grant are read again every 30 seconds and the
  stream ends when either no longer allows the token or cannot be read. A stream also ends when the access token
  expires.

### Client disconnects

The RPC calls of the conversation routes do not use the request context, so a client that goes away does not
count as a failure of the called service. Each call keeps its own RPC timeout, and a waiting read still ends
when the client is gone.

### Logs

The panic recovery dump masks the `Poppy-Session` header.

## 2. Ownership (bin-conversation-manager)

The state of a conversation gets the phone number of the account that uses it and the scopes of the sign-in that
bound it (migrations: two columns, an index for the history read and an index on the parent conversation).

The rules of specification 8.2 are applied where the owner is checked today, for every operation on an existing
conversation, including reads:

| Conversation | Signed out request | Signed in as A | Signed in as B |
|---|---|---|---|
| no account | continues | continues, binds A | continues, binds B |
| account A | 401 challenge | continues | `conversation_not_found` |

- Binding is a conditional update (only while no account is bound), so of two concurrent accounts one wins and
  the other is refused. It happens on the first signed in request of any kind other than a repeat.
- Every write of a request on an existing conversation also requires the account that the request was checked
  against, in the same transaction; a request that changes nothing locks the state with the same condition. If the
  account was bound in the meantime, the write fails and the request is checked again. A read of the events reads
  the account again after the events, and answers by the rules above if it changed.
- A conversation and its Direct conversations (open or closed) always use the same account: binding applies to
  all of them in one update, whichever of them the request names. A Direct conversation opened under a bound
  parent is bound at creation, and creating it requires the parent's account in the same transaction.
- A repeated request (same request id) returns the recorded answer only if the account rules allow the caller to
  access that conversation. A repeat never binds.
- A conversation a person took over follows the same rules. Messages of the company are not affected.
- A new conversation created signed in is bound at creation.

The challenge of a signed out request on a bound conversation is `401` with
`WWW-Authenticate: Bearer realm="<issuer>", scope="<scopes>"` without an error code. The scopes are those of the
binding sign-in that the configuration still offers; the attribute is left out when none remains.

## 3. Scopes (bin-webchat-manager)

The platform defines one scope, `voipbin:history`: risk low, hints `changes: none`, `personal_data: true`,
description "Read your previous conversations with this company."
It is offered by every configuration with sign-in, after the customer's own scopes. Customers cannot define
`voipbin:` or `poppy:` names.

## 4. What the flow gets (bin-conversation-manager)

A message of the user that runs the flow (the company agent answers, a flow is configured, the message carries
text, data or extensions) starts a new activeflow. Before it runs, and after all other variables of the message
are set, these variables are written through the reserved write path:

| Variable | Signed out | Signed in |
|---|---|---|
| `voipbin.poppy.signed_in` | `false` | `true` |
| `voipbin.poppy.scope` | empty | effective scopes, space separated, sorted |
| `voipbin.poppy.phone_number` | empty | phone number of the account |
| `voipbin.poppy.history` | empty | only with `voipbin:history`, else empty |

The variables describe the message that started the activeflow. A flow that is still running keeps them; the next
message starts its own activeflow with its own values. Within a conversation the account never changes, and once
the conversation uses an account, a signed out message is refused before any flow runs.

An AI conversation that spans several messages is reused by the later messages until it ends or is idle: it
keeps the AI and the instructions it started with, also when a later flow branch names another AI. What changes
with a later message is what the AI's tools read: the variables of the current activeflow (the `get_variables`
tool returns all of them, including these). An AI that has to act on a sign-in that happens during the
conversation reads them with that tool; a flow action placed before the AI (such as
`poppy_authorization_request`) still runs for every message.

The history is a JSON array, oldest first, of `{"role", "text", "created_at"}`: the messages of the user and of
the company in other conversations of the same Poppy configuration bound to the same phone number, whatever
agent or user id started them, including Direct conversations and messages sent before the conversation used the
account, excluding the current conversation and deleted conversations. Messages without text are left out. At most the 20 newest messages and 8 KB; older messages are
dropped first, and a single text that does not fit is cut.

If the history cannot be read, the flow runs with an empty history. If a write of these variables fails, the
flow does not run (the same as for the other message variables).

## 5. Asking for sign-in (flow action `poppy_authorization_request`)

Option: `scope`, a string of space separated scope names (the form of the `scope` field of the specification).
Flow variables are substituted.

Unless one of the cases below applies, the action records an `authorization` event (`error:
insufficient_scope`, `scope`) in the Poppy conversation of the activeflow, then the flow goes on. It does not wait for the sign-in: the next message of the user, signed
in, starts a new activeflow.

Every run of the action writes `voipbin.poppy.authorization_granted` before anything else it does: `true` when
this message is signed in and `scope` names at least one scope, all of them held by the sign-in (then no event is
recorded), `false` otherwise. The value depends only on the sign-in of the message, not on whether an event can
be recorded. If the variable
cannot be written, the flow stops. A flow branches on this variable rather than on the text of
`voipbin.poppy.scope`, which conditions can only compare as a whole.

No event is recorded, and the flow goes on, when: the activeflow does not belong to a conversation; the
conversation is not a Poppy conversation of the customer or is closed; sign-in is off; `scope` is empty or names
a scope the configuration does not offer; the request cannot be delivered.

The event is not an answer: the conversation stays `working` until a message of the company or the timeout, so a
flow normally also sends a message that asks the user to sign in. Each run of the action records at most one event.

There is no AI tool for this: an AI conversation asks for sign-in through the flow.

## 6. Logs

bin-flow-manager masks the values of `voipbin.poppy.phone_number` and `voipbin.poppy.history` in the variable
maps it logs, registers the values for masking when it writes or substitutes them, and does not log the request
body of the reserved write when it fails. The history read and the variable write in bin-conversation-manager do
not log the values, and errors of that write do not include them.

## 7. Deployment

No new environment variable or queue. The new columns have defaults, so the old conversation-manager keeps
working with the new schema, and the new code finds the columns because migrations run before it listens.
A conversation can use an account only after a sign-in issued an access token. The pages that issue them are
added after this change is deployed, so no conversation uses an account while this change rolls out. The
rollback of this change is a forward fix; the columns stay.

## 8. Database change impact

Migrations `000007` to `000009` change `conversation_poppy_conversations` only: two columns and two indexes.

- Destructive operations: none. No drop, truncate, data change, type change, default change, rename or new
  constraint on existing data in the upgrade. `account_phone_number` is added as `NOT NULL` with the default `''`,
  `account_scope` as nullable.
- Old code with the new schema: the earlier image names the columns it reads, inserts and updates
  (`pkg/dbhandler/poppy.go:41`, `:95`, `:316` and `:441` before this change), so it does not see the new ones, and
  its inserts take their defaults. New code (`pkg/dbhandler/poppy.go:48`) with the old schema does not occur, the
  migrations run before the service listens (`cmd/conversation-manager/main.go:100`). No other service reads the
  table.
- Lock and duration: every `ALTER` states `ALGORITHM=INPLACE, LOCK=NONE`, so reads and writes continue while it
  runs. It still needs a short metadata lock: the migration connection waits at most 10 seconds each time, and a
  long transaction on the table makes the `ALTER` fail and leaves the database dirty (see Rollback). While an
  `ALTER` waits for that lock, new queries on the table queue behind it, at most 10 seconds per wait. The duration
  follows the number of rows. The table holds one row per Poppy conversation and was created shortly before this
  change (migration `000002`).
- Rollback: forward fix, the columns and indexes stay (section 7). On a clean database the earlier image skips the
  newer schema version and starts on it, but it does not apply the account rules of section 2, so it must not be
  put back once conversations use accounts. A dirty database stops both images from starting until
  `conversation-control migrate force` sets the version (`docs/operations.md`, Schema Migration Failures).
- Data loss: none in the upgrade. The down migration of `000007` drops both columns, so the account bindings are
  lost and those conversations use no account again. The down migrations of `000008` and `000009` drop only the
  indexes. The service never runs a down migration by itself.

## Verification plan

- api-manager: every row of the check table, a revoked grant, a storage failure, token expiry and grant recheck
  in streams, cancelled requests that leave the RPC contexts alive, the masked panic dump.
- conversation-manager: every cell of the ownership table, concurrent binding and a signed out write racing a
  binding, replay, parent and Direct combinations, a failed history read, the variables of
  signed out and signed in messages, history limits and that another configuration's history is never returned
  (database test), the authorization event.
- flow-manager: every no-event case, the granted variable, log masking.
- webchat-manager: the platform scope is granted and refused customer names.
- Migrations: upgrade, downgrade, upgrade on scratch MariaDB 12.3 and MySQL 8.0, with existing rows.
