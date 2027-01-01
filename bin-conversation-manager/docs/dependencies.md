# bin-conversation-manager Dependencies

## Local Monorepo Dependencies

Local modules that the code imports directly. This is not the list of services that this service calls:

| Module | Purpose |
|--------|---------|
| `bin-common-handler` | Shared transport (sockhandler, requesthandler, notifyhandler, databasehandler, utilhandler) |
| `bin-message-manager` | SMS/MMS models; RPC client for sending messages |
| `bin-flow-manager` | Flow models (conversation variables injected into flow context) |
| `bin-hook-manager` | Hook/webhook models |
| `bin-number-manager` | Phone number models |
| `bin-agent-manager` | Agent models |
| `bin-email-manager` | Email models |
| `bin-poppy-manager` | Poppy configuration models (authorization requests and variables of Poppy conversations) |
| `bin-webchat-manager` | Webchat message models; RPC client for sending messages |

`bin-agent-manager` is called through `requesthandler`; only test files import its types. The other modules in `go.mod` (`replace` lines and `// indirect` requires) are there because packages of `bin-common-handler` import their types.

## External Dependencies

| Dependency | Purpose |
|-----------|---------|
| MySQL | Conversation, message, account, media records |
| Redis | Cache for account/conversation lookups; short locks of the LINE and KakaoTalk webhooks |
| RabbitMQ | RPC transport and event pub/sub |
| LINE Bot SDK v7 (`github.com/line/line-bot-sdk-go/v7`) | LINE webhook event types and message delivery (the webhook signature is checked in `pkg/linehandler`) |
| KakaoTalk counseling talk provider API (`mars.ibapi.kr`, `POST /api/comm/v1/cstalk/plain`) | KakaoTalk counseling talk text send; called over plain `net/http` with the API key of the account, 15 second timeout, 64 KiB response limit |
| Meta Graph API (`graph.facebook.com`, v19.0) | WhatsApp Cloud API message delivery; inbound webhook HMAC validation and hub challenge verification (called over plain `net/http`, no SDK) |

## RabbitMQ Queue Names

| Queue | Direction | Purpose |
|-------|-----------|---------|
| `bin-manager.conversation-manager.request` | Inbound | RPC requests |
| `bin-manager.event` | Outbound | Conversation/message lifecycle events |
| `bin-manager.conversation-manager.subscribe` | Subscribed | Bound to exchange `bin-manager.event` for events of message, email and webchat managers |
