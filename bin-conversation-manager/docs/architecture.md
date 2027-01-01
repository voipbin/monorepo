# bin-conversation-manager Architecture

## Component Overview

`bin-conversation-manager` manages multi-channel conversation threads (SMS/MMS, LINE, WhatsApp, KakaoTalk, email, webchat, Poppy) and their messages. It handles bidirectional communication with external platforms and maintains conversation state across interactions.

```
cmd/conversation-manager/main.go
    ├── pkg/dbhandler            (MySQL + Redis cache via Squirrel SQL builder)
    ├── pkg/cachehandler         (Redis operations)
    ├── pkg/accounthandler       (messaging platform credentials)
    ├── pkg/conversationhandler  (conversation business logic + webhook processing + execute-mode dispatch)
    ├── pkg/messagehandler       (message create/send/status)
    ├── pkg/linehandler          (LINE Bot SDK v7 integration)
    ├── pkg/whatsapphandler      (WhatsApp Meta Cloud API integration)
    ├── pkg/kakaotalkhandler     (KakaoTalk counseling talk integration)
    ├── pkg/smshandler           (SMS/MMS via message-manager RPC)
    ├── pkg/poppyhandler         (Personal Agent Protocol conversations)
    ├── pkg/listenhandler        (RabbitMQ RPC router)
    └── pkg/subscribehandler     (event consumer from message, email and webchat managers)
```

**Supporting binaries:**
- `cmd/conversation-control/` — CLI tool for direct DB/cache operations

## Layer Responsibilities

| Layer | Package | Responsibility |
|-------|---------|----------------|
| Transport | `pkg/listenhandler` | Receives RPC requests from `bin-manager.conversation-manager.request`; routes by URI regex |
| Transport | `pkg/subscribehandler` | Consumes `message_created` (message-manager), `email_created` and `email_updated` (email-manager) and `webchat_message_created` (webchat-manager) events |
| Transport | notifyhandler (bin-common-handler) | Publishes conversation/message events to the global topic exchange `bin-manager.event`; as of VOIP-1407 this is the sole publish path (the fanout exchange `bin-manager.conversation-manager.event` is no longer published to) |
| Domain | `pkg/conversationhandler` | Create/get/update conversations; process platform webhooks; execute-mode dispatch (agent vs flow); event handling |
| Domain | `pkg/messagehandler` | Create message records; dispatch outbound messages; status tracking |
| Domain | `pkg/accounthandler` | CRUD for platform credentials (LINE channel secret/token, SMS credentials, WhatsApp Meta credentials, KakaoTalk counseling talk API key and sender key) |
| Platform | `pkg/linehandler` | LINE Bot SDK: webhook signature verification (`X-Line-Signature`), message send/receive |
| Platform | `pkg/whatsapphandler` | WhatsApp Meta Cloud API: HMAC webhook validation, hub challenge verification, message send/receive |
| Platform | `pkg/kakaotalkhandler` | KakaoTalk counseling talk: path-secret webhook authentication, per-user lock and duplicate check, text send inside an open session |
| Platform | `pkg/smshandler` | SMS/MMS sending via RPC to message-manager (medias → `MessageV1MessageSendMMS`, otherwise `MessageV1MessageSend`) |
| Data | `pkg/dbhandler` | MySQL CRUD using Squirrel SQL builder |
| Data | `pkg/cachehandler` | Redis cache for account/conversation lookups |
| Data | `migrations` | Embedded golang-migrate SQL files (service-owned schema of the seven conversation tables); applied by `cmd/conversation-manager` at startup through `bin-common-handler/pkg/migrationhandler`, after the database connection and before the cache connection |

## Request Routing

ListenHandler routes over `bin-manager.conversation-manager.request`:

| Pattern | Purpose |
|---------|---------|
| `GET /v1/accounts?` | List accounts (paginated) |
| `GET/PUT/DELETE /v1/accounts/<uuid>` | Get / update / delete account |
| `POST /v1/accounts` | Create messaging platform account |
| `GET /v1/conversations?` | List conversations (paginated) |
| `GET/PUT /v1/conversations/<uuid>` | Get / update conversation |
| `POST /v1/conversations` | Create conversation (refuses type `poppy`) |
| `POST /v1/conversations/get_or_create_by_self_and_peer` | Get the conversation of the two addresses, or create it |
| `POST /v1/conversations/create_and_execute_flow` | Create a conversation and run a flow on it (webchat session start) |
| `PUT /v1/conversations/<uuid>/metadata` | Update the metadata of a conversation |
| `POST /v1/poppy_conversations` | Create a Poppy conversation with its first message (optionally a Direct conversation under a parent) |
| `POST /v1/poppy_conversations/<uuid>/messages` | Add a message of the user |
| `GET /v1/poppy_conversations/<uuid>/events` | Read the events after a cursor |
| `POST /v1/poppy_conversations/<uuid>/handoff` | Ask a person to join. A background task (every 10 seconds) ends a request nobody joined within 5 minutes |
| `POST /v1/poppy_conversations/<uuid>/handoff/cancel` | Cancel the pending handoff |
| `POST /v1/poppy_conversations/<uuid>/authorization` | Record that the user is asked to sign in with scopes (flow action `poppy_authorization_request`) |
| `POST /v1/poppy_conversations/<uuid>/close` | Close the conversation |
| `GET /v1/hooks` | Meta hub challenge verification (WhatsApp) |
| `POST /v1/hooks` | Incoming platform webhook (LINE, WhatsApp, KakaoTalk, etc.) |
| `GET /v1/messages?` | List messages (paginated) |
| `POST /v1/messages` | Create message record |
| `POST /v1/messages/create` | Create and send message |

## Event Subscriptions

As of VOIP-1407, SubscribeHandler (`pkg/subscribehandler/`) receives its events
exclusively through pattern bindings on the global topic exchange `bin-manager.event`:
at boot, Run() binds the subscribe queue with one pattern per dispatch pair. The old
per-service fanout subscriptions (`QueueSubscribe` to `bin-manager.message-manager.event`,
`bin-manager.email-manager.event`, `bin-manager.webchat-manager.event`) and the
fanout-unbind step that used to follow a successful topic bind have been removed from
`Run()` entirely — this topic-pattern binding is the **sole intake mechanism**, and a bind
failure is now fatal to `Run()`. The exact bind set is pinned by
`pkg/subscribehandler/binding_golden_test.go`:

| Topic pattern (on `bin-manager.event`) | Event | Action |
|-------|-------|--------|
| `message-manager.message.*.created` | `message_created` | Get or create the conversation. Inbound: create the incoming message and dispatch it by execute mode. Outbound: create the outgoing message, or set the existing one to `done` |
| `email-manager.email.*.created` | `email_created` | Record the sent email as an outgoing conversation message (status=progressing); one message per destination, keyed by a composite `email.ID + peer` transaction ID |
| `email-manager.email.*.updated` | `email_updated` | Reconcile the matching outgoing message's status from email-manager's own provider-webhook-driven lifecycle (`delivered`/`open`/`click`/`unsubscribe`/`spamreport` -> done; `bounce`/`dropped` -> failed); non-terminal statuses and already-terminal messages are no-ops |
| `webchat-manager.webchat.*.message_created` | `webchat_message_created` | Mirror the webchat-manager message onto the conversation (mirrors the message-manager pattern; unmarshaled inside `conversationHandler.Event`) |

## Events Published

Exchange: the global topic exchange `bin-manager.event` (see "Global topic exchange" below).

| Event type | Trigger | Topic routing key |
|-----------|---------|-------------------|
| `account.EventTypeAccountCreated` | New platform account created | `conversation-manager.account.<account-id>.created` |
| `account.EventTypeAccountUpdated` | Account credentials/metadata updated | `conversation-manager.account.<account-id>.updated` |
| `account.EventTypeAccountDeleted` | Account deleted | `conversation-manager.account.<account-id>.deleted` |
| `conversation.EventTypeConversationCreated` | New conversation thread created | `conversation-manager.conversation.<conversation-id>.created` |
| `conversation.EventTypeConversationUpdated` | Conversation metadata updated | `conversation-manager.conversation.<conversation-id>.updated` |
| `conversation.EventTypeConversationHandoffUpdated` | The handoff or the responder of a Poppy conversation changed | `conversation-manager.conversation.<conversation-id>.handoff_updated` |
| `message.EventTypeMessageCreated` | New message added to conversation | `conversation-manager.conversation.<conversation-id>.message_created` |
| `message.EventTypeMessageDeleted` | Message deleted | `conversation-manager.conversation.<conversation-id>.message_deleted` |
| `message.EventTypeMessageUpdated` | Message status updated | `conversation-manager.conversation.<conversation-id>.message_updated` |

`conversation.EventTypeConversationDeleted` is declared but never published today (a stream-completeness follow-up is registered); it has no routing key above on purpose.

### Global topic exchange (VOIP-1404 / VOIP-1405 / VOIP-1407)

Both `cmd/conversation-manager` and `cmd/conversation-control` construct their NotifyHandler with `notifyhandler.WithGlobalTopicPublish()`. **As of VOIP-1407, this is the sole publish path** — the previous per-service fanout exchange `bin-manager.conversation-manager.event` is no longer published to, and (per the operational runbook in `docs/reference/rabbitmq-queues-reference.md`) will eventually be deleted from the broker. Events publish to the global topic exchange `bin-manager.event` with the routing key `conversation-manager.<resource>.<subscription-id>.<action>`. This service's publish-side behavior change comes entirely from `bin-common-handler/pkg/notifyhandler`'s shared library update (its own consumer-side subscribehandler code also changed separately for VOIP-1407, see the Event Subscriptions section above). The two cmds must stay in lockstep on this option — enabling it in only one would leave consumers with gaps depending on which process published. A topic publish failure is logged (`Could not publish the call event`); the caller gets no error, because `PublishEvent` returns nothing.

Because `conversation_message_*` splits into resource `conversation` + action `message_*`, and `*message.Message` overrides its subscription address to the parent `ConversationID`, the conversation lifecycle events and every message of that conversation share one key space: `conversation-manager.conversation.<conversation-id>.#` follows a whole conversation. Accounts stay in their own `conversation-manager.account.<account-id>.#` namespace. See [docs/domain.md](domain.md) and the monorepo design docs `docs/plans/2026-08-27-voip-1404-global-topic-exchange-design.md` / `...-voip-1405-topic-publisher-rollout-design.md`.

Note: account events (`account_created`, `account_updated`, `account_deleted`) publish the stripped `account.WebhookMessage`, the same fields as the customer webhook, so the payload carries no `secret` or `token`. The subscription address is still the account id. `provider_data` in the message carries only the allowed keys (`phone_number_id` of a WhatsApp account), so `app_secret` is not published. Service logs and error strings never print an account object, a request body or a hook URI query (`hub.verify_token`); they carry ids, the request method and the URI path.

## Inbound Dispatch: Execute Mode

Every inbound message (LINE/WhatsApp/KakaoTalk webhook, or SMS/webchat event) is dispatched by `conversationhandler` based on the conversation's owner snapshot (`pkg/conversationhandler/execute_mode.go`). The snapshot loaded by the inbound handler is authoritative: the dispatch path resolves the mode from the in-hand snapshot and never re-fetches the conversation (per-type flow runners fetch only the account, number or webchat widget, never the conversation).

| Mode | Condition | Action |
|------|-----------|--------|
| `ExecuteModeAgent` | `OwnerType == agent` and `OwnerID != uuid.Nil` | No flow triggered. The agent UI receives the new message via the `conversation_message_created` event, which webhook-manager also routes to the owner of the conversation. Logging only. |
| `ExecuteModeFlow` | otherwise | Resolve the per-type flow source and start an activeflow. LINE/WhatsApp/KakaoTalk use `account.MessageFlowID`; SMS uses `number.MessageFlowID` resolved from `self.target`; webchat uses `widget.MessageFlowID` (`self.target` is the widget id). Poppy gets the flow id with the request (`ExecuteFlow`). A `uuid.Nil` flow id is a no-op. |

`ExecuteModeNone` is reserved (not currently produced by `getExecuteMode`). The flow integration creates an activeflow (`reference_type=conversation`), injects conversation variables, and executes it.

## External Webhook Processing

The service receives inbound webhooks from external platforms via the `POST /v1/hooks` endpoint. The account type (resolved from the `account_id` in the URI) selects the platform handler:

- **LINE**: `pkg/linehandler/hook.go` verifies `X-Line-Signature` (base64 HMAC-SHA256 of the raw body, keyed with the channel secret stored as the account `secret`) before it parses the payload or takes a lock, then produces conversation/message records. The check is in `pkg/linehandler/signature.go`. A webhook with an empty channel secret, without a signature or with a signature that does not match stores nothing and starts no flow, and is still answered 200. The handler logs one warning with the `account_id` and the reason (`the channel secret is empty`, `the signature is missing`, `the signature does not match`).
- **LINE conversations and messages**: each event takes a short per-(account, dialog id) Redis lock (`conversation:line:<account id>:<dialog id>`, TTL 2 minutes) around the duplicate check, the conversation lookup or create and the message create. A processing error of a LINE webhook is answered 200, so the event is not sent again, and therefore a lock that is busy or unavailable does not stop the processing. The resolution rules are in `docs/domain.md`. `conversationhandler` logs a failed flow start of one message and goes on with the others.
- **WhatsApp**: `pkg/whatsapphandler/hook.go` validates the Meta `X-Hub-Signature-256` HMAC (using `app_secret` from `provider_data`), parses the Cloud API payload, and produces conversation/message records. `GET /v1/hooks` answers the Meta hub challenge (`hub.mode`/`hub.verify_token`/`hub.challenge`) via `whatsapphandler.VerifyWebhook`. On signature failure the payload is discarded without persistence, and the endpoint still returns 200 so Meta does not retry a forged request (duplicate valid-signature deliveries are deduplicated by transaction/wamid, not by the 200).
- **KakaoTalk**: the webhook URL is `.../v1.0/conversation/accounts/<account_id>/<secret>` and the provider appends `/cstalk/<event>`. `conversationhandler.Hook` recognizes the `cstalk` path segment before it loads the account, so an account lookup failure is answered as such. `pkg/kakaotalkhandler/hook.go` compares the path secret (digest, constant time) and the payload `senderKey` with the stored values, re-checks the stored `secret` and `sender_key` on every delivery, takes a short per-(account, user key) Redis lock, skips an already stored `msgKey` (stored as `transaction_id`), and creates the conversation and the incoming message. Only `message` events with `msgType` `TEXT` are stored; every other event or type is acknowledged and ignored. A failed check gives a typed `Unauthenticated` error (HTTP 401), a failure before the message is stored gives a typed `Unavailable` error (the provider retries), and a flow start failure after the message is stored is logged only. `listenhandler` turns only typed errors with the `KAKAOTALK_` reason prefix into a non-200 hook answer; every other hook error is still answered 200. The hook logs carry the path only up to the account id and the body length, never the body.
- Hook URI pattern in the platform account config: `/v1.0/conversation/accounts/<account_id>`
