# bin-conversation-manager Domain Model

## Core Concepts

### Account
Platform-specific credentials for sending messages. Stored in `conversation_accounts` table.

- `type`: `sms` | `line` | `whatsapp` | `kakaotalk`
- `secret` — LINE channel secret, SMS provider credential, or WhatsApp webhook verify token, or the secret webhook URL path segment of a KakaoTalk account (write-only)
- `token` — LINE channel access token or Meta system user access token (write-only)
- `provider_data` — platform-specific JSON blob; for `whatsapp` contains `phone_number_id` (Meta phone number ID) and `app_secret` (HMAC signing key for inbound webhook validation). API responses and webhook events carry only the keys listed per type in `models/account/webhook.go` (`phone_number_id` for `whatsapp`, none for other types); `app_secret` is write-only. An update of a WhatsApp account merges `provider_data` with the stored value (omitted key kept, empty string removes) and validates it before the write. For `kakaotalk` it contains `sender_key` (the sender profile key, compared with the key in every webhook) and is never returned in API responses or webhook events. `token` is the API key of the counseling talk provider for `kakaotalk`.

### Conversation
A communication thread between two parties. Persisted in `conversation_conversations` table.

- `type`: `message` (SMS/MMS) | `line` (LINE) | `whatsapp` (WhatsApp) | `email` (sent email) | `webchat` (web chat) | `kakaotalk` (KakaoTalk counseling talk) | `poppy` (Personal Agent Protocol; see Poppy conversation below)
- `dialog_id` — external platform conversation identifier (LINE chatroom ID, WhatsApp recipient phone, KakaoTalk user key; empty for SMS/MMS, email, webchat and Poppy)
- `self` — platform address of the VoIPbin-side participant (e.g., phone number, webchat widget ID; the target is empty for LINE)
- `peer` — platform address of the customer/end user

A conversation belongs to one customer. A LINE, WhatsApp or KakaoTalk conversation is looked up by the customer, the account and `dialog_id`: every account has its own conversations. The get-or-create by `self` and `peer` (SMS/MMS, email, webchat and the Case message send) looks up by the customer and the two addresses.

### Message
Individual message within a conversation. Persisted in `conversation_messages` table.

- `direction`: `incoming` | `outgoing`
- `status`: `progressing` | `done` | `failed`
- `reference_type` — source resource type: `message` (SMS/MMS) | `line` | `whatsapp` | `email` | `webchat` | `kakaotalk` | `poppy`
- `transaction_id` — external platform message ID for dedup
- `medias` — JSON array of media attachments

`*message.Message` implements `eventtopic.SubscriptionIdentifier` (pointer receiver) returning `ConversationID`, not its own id (VOIP-1405 Category B). A message id is stable, but it first appears in the very event that announces the message, so it is not an address anybody can bind to in advance; the consumption axis is the conversation. `Conversation` and `Account` need no override — their own ids already are their subscription addresses.

### Poppy conversation
A conversation of type `poppy` is a thread between a person that a Personal Agent Protocol agent represents and the company flow. The base row is in `conversation_conversations` (`self` is `{poppy, <poppy id>}`, `peer` is `{poppy, <agent-chosen User ID>}`; the peer is a pseudonym and never a CRM contact). Only the poppy create path makes one; the generic create paths refuse it.

- `conversation_poppy_conversations` — ownership (`poppy_id`, `client_id`, `user_id`; compared byte by byte), the four state fields (`handoff` none|pending, `responder` agent|human, `closed`, and the working state derived from `pending_requests` and `tm_pending`), `parent_conversation_id` and `open_direct_id` (a Direct conversation has a parent, and a parent has at most one open Direct conversation) and `event_seq`.
- `conversation_poppy_events` — the ordered events (`message`, `state`, `authorization`, `user_requested`, `direct_opened`, `direct_closed`) read by cursor; the cursor is an event id.
- `conversation_poppy_requests` — one row per accepted request id and owner, written in the same transaction as the events, so a repeated request replays its first response.

Every write is one transaction (`dbhandler.PoppyWrite`). A message of the user triggers the flow; the flow answer goes through `messagehandler.Send` and is stored as a `message` event of role `company`. A handoff request keeps `handoff` pending and `responder` agent until a person joins, the request is canceled, the conversation is closed or 5 minutes pass (then `handoff` none with an explanation message; `tm_handoff` holds the time of the request).

A request can be signed in (bin-api-manager verifies the access token and passes the phone number or the email address, and the scopes). An account is a kind and a value: a phone account and an email account are never linked, and two addresses that differ (a `+` part included) are two accounts.

| account | `account_phone_number` | `account_email` (`varbinary`, compared byte by byte) |
|---|---|---|
| none | empty | empty |
| phone | the number | empty |
| email | `email` (fixed marker, never a number) | the address in lower case |

The marker keeps an email conversation closed to a reader that knows only the phone column; a marker without an address is open to nobody. The first signed in request binds its account to the conversation and its Direct conversations (`account_phone_number`, `account_email`, `account_scope`). From then on a signed out request is refused with `POPPY_SIGN_IN_REQUIRED` and another account with not found; every write of a request is conditional on the account it was checked against. Each message that runs a flow sets the `voipbin.poppy.*` variables of the activeflow through the reserved write path: `signed_in`, `sign_in_method` (`phone`, `email` or empty), `phone_number`, `email`, `scope` and `history`; every one is always set. With the scope `voipbin:history`, `history` holds the newest messages of the other conversations of the same Poppy and account.

A person joins by the owner of the conversation: setting an agent as the owner makes `responder` human, removing it makes `responder` agent. The owner, the state and the state event are one transaction. An agent of the customer who sends a message while a request is pending becomes the owner (the send permission of api-manager limits this to admins and managers, because a pending conversation has no owner). While `responder` is human, messages of the user do not run a flow. A message of the company is from a `human` when an agent of the customer sends it, and from an `agent` otherwise.

### Media
Media attachment metadata for messages. Stored in `conversation_medias` table.

## Message Flows

### Incoming Message (LINE / WhatsApp webhook)
```
LINE / WhatsApp platform → POST /v1/hooks
    → conversationhandler.Hook() (parse account_id from URI, select handler by account type)
    → linehandler.Hook() / whatsapphandler.Hook() (verify signature, parse payload)
    → find or create the Conversation of the customer by account and dialog_id
    → create Message record (direction=incoming)
    → publish conversation_created (new conversation only) + conversation_message_created events
    → execute-mode dispatch (agent: no-op; flow: start activeflow via account.MessageFlowID)
```

LINE note: the inbound signature is validated as base64 HMAC-SHA256 of the raw body (`X-Line-Signature`) keyed on the account `secret` (the channel secret). The handler is fail-closed: an empty secret, a missing or a different signature rejects the request. A `follow` event of a one to one chat and every message event look up the conversation of the customer by the LINE dialog id (case sensitive): first the one of the account, else one without an account (which gets the account), else, for a one to one chat only, a new one (the account id is set right after the create). A conversation of another account is never used. Group and multi person chats create no conversation; their messages are stored only when such a conversation already exists. `message.transaction_id` of an incoming message is the LINE message id and is the duplicate guard. A message that is not text is stored with empty text and starts no flow. A webhook of a deleted account stores nothing. The profile lookup and the lock waits of one webhook share a 2 second budget; when a helper fails (lock, duplicate lookup, profile lookup, account update) the message is still stored.

KakaoTalk note: the provider does not sign webhooks. The webhook is authenticated by the secret path segment and the payload sender key, both compared against the stored account, and every check fails closed (see `docs/architecture.md`). `message.transaction_id` of an incoming message is the provider message key and is the duplicate guard. Outbound sends need an incoming message of the conversation created within the last 30 days (the counseling session), a text of 1 to 1,000 characters, and an account with a token and a sender key; the checks run before any message is created.

WhatsApp note: inbound signature is validated as HMAC-SHA256 (`X-Hub-Signature-256`, `sha256=` prefix) keyed on `provider_data.app_secret`. The handler is fail-closed: an empty `app_secret` rejects the request. A message looks up the conversations of the customer by `dialog_id` (the sender's `wa_id`, compared exactly): first the one of the account, else one without an account whose `self` number equals the receiving number after normalization, else one without an account and without a `self` number (the newest of each; it gets the account), else a new one (the account id is set right after the create). A conversation of another account is never used. `message.transaction_id` of an incoming message is the WhatsApp message id and is the duplicate guard, within the incoming WhatsApp messages of the customer. When the duplicate lookup or the account update fails, the message is still stored; without an account no flow starts.

### Outgoing Message (API)
```
Caller → POST /v1/messages/create
    → conversationhandler.MessageSend() / MessageSendByAgent() → messagehandler.Send()
    → create Message record (direction=outgoing, status=progressing), publish conversation_message_created
    → linehandler.Send() / whatsapphandler.Send() / kakaotalkhandler.Send() / smshandler.Send()
      (smshandler: no medias → MessageV1MessageSend (SMS, or MMS for a long text); medias → MessageV1MessageSendMMS with Media.ID as the storage file id.
       A media without an id is rejected with MEDIA_ID_REQUIRED before the record is created. Other conversation types ignore medias.)
    → update Message status to done or failed, publish conversation_message_updated
      (SMS/MMS: done is set when the message_created event of message-manager arrives)
```

This order is for LINE, WhatsApp, KakaoTalk and SMS/MMS. Webchat sends through webchat-manager first and stores the message as `done`. Email stores the message when the `email_created` event arrives.

### Incoming SMS/MMS (event subscription)
```
message-manager publishes message_created event
    → subscribehandler processes event
    → conversationhandler.Event()
    → find or create Conversation by customer and phone numbers
    → create Message record (direction=incoming)
    → publish conversation_created (new conversation only) + conversation_message_created events
    → execute-mode dispatch (agent: no-op; flow: start activeflow via number.MessageFlowID)
```

## Flow Integration Variables

Conversations can set flow context variables for integration with `bin-flow-manager`:

| Variable | Value |
|----------|-------|
| `voipbin.conversation.self.*` | Self party: name, detail, target, target_name, type |
| `voipbin.conversation.peer.*` | Peer party: name, detail, target, target_name, type |
| `voipbin.conversation.id` | Conversation UUID |
| `voipbin.conversation.owner_id` | Owner UUID |
| `voipbin.conversation_message.*` | The message that started the flow: id, text, direction (not set at a webchat session start) |

## Database Schema

Tables (schema in `migrations/`; `scripts/database_scripts_test/` holds the sqlite test copies):

| Table | Purpose |
|-------|---------|
| `conversation_accounts` | Platform credentials (type, secret, token) |
| `conversation_conversations` | Conversation threads (type, dialog_id, self, peer) |
| `conversation_messages` | Individual messages (direction, status, text, medias JSON) |
| `conversation_medias` | Media attachment metadata |
| `conversation_poppy_conversations` | Poppy ownership, state and Direct relation |
| `conversation_poppy_events` | Ordered Poppy events |
| `conversation_poppy_requests` | Poppy request id records |

**Soft deletes:** `tm_delete` is NULL for active records.

**Cache:** Redis cache for account and conversation lookups by ID. DB is source of truth; a mutation rewrites the cached record.
