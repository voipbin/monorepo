# bin-message-manager — Domain

## Domain Entities

### Message

An SMS message with source/destination addresses and per-target delivery tracking.

| Field | Type | Description |
|-------|------|-------------|
| `id` | UUID | Primary key |
| `customer_id` | UUID | Owning customer |
| `source` | address | Source phone number (E.164) |
| `targets` | []Target | One entry per recipient (see below) |
| `text` | string | Message body |
| `type` | string | `sms` or `mms` |
| `medias` | []string | Storage file ids of an MMS |
| `direction` | string | `outbound` or `inbound` |
| `provider_name` | string | `telnyx`, `messagebird` or `twilio` (the first provider of the order of the message when it is created, then the provider that accepted the most targets) |
| `tm_delete` | timestamp | Soft-delete time (NULL = active) |

### Target

An individual recipient within a message. Each destination address maps to one Target.

| Field | Type | Description |
|-------|------|-------------|
| `destination` | address | Recipient phone number (E.164) |
| `status` | string | `queued`, `gw_timeout`, `sent`, `dlr_timeout`, `delivered`, `failed`; `received` for an inbound message |
| `parts` | int | Segment count of the text |
| `provider_reference_id` | string | Provider's own message reference ID |

## Key Business Rules

### Send Flow

1. `messageHandler.Send()` validates customer billing balance via RPC to `bin-billing-manager`.
2. Message record created in database with status `queued` for all targets.
3. `message.EventTypeMessageCreated` published to notify billing-manager.
4. Provider handler runs asynchronously in a goroutine (non-blocking to the caller).
5. Every MMS and every Telnyx or Twilio SMS uses one request per target, sent concurrently (a limited number at a time); a MessageBird SMS is one request for all targets.
6. Target statuses updated in database after provider response.
7. Prometheus counters incremented per provider.

### Destination check

Before the source check and the balance check, `Send` and `SendMMS` judge every destination (`pkg/messagehandler/destination.go`). If one destination is refused the whole request is refused, and nothing is created, charged or sent.

- Format: an empty type is read as `tel`, any other type is `DESTINATION_TYPE_INVALID` (400); the raw text must be a phone number that normalizes to E.164, otherwise `DESTINATION_INVALID` (400). The result (type `tel`, normalized target) is what is stored and sent.
- Whitelist: the rules of the outgoing calls (bin-call-manager `ValidateDestination`). An internal system customer is not checked. Otherwise a country that cannot be determined, a customer without an outbound config row, an empty `destination_whitelist` and a country that is not in the list are all `DESTINATION_NOT_WHITELISTED` (403). The country comes from `github.com/dongri/phonenumber`, the same call as bin-call-manager `getCountry`.
- The outbound config is read once per request and shared with the source check. A failed read is `DESTINATION_LOOKUP_FAILED` (500, fail closed). Because the read happens first, a customer without an outbound config row gets `DESTINATION_NOT_WHITELISTED` (also when it gives a source or has no default source).
- Every send path is covered (api-manager, case and conversation replies, flow `message_send`, the AI `send_message` tool, `message-control`), because they all call `Send` or `SendMMS`.
- Logs and the `destination_rejected_total` counter carry the reason, never the phone number.

### Sender (source) check

Before the balance check, `Send` and `SendMMS` (a long text promoted to an MMS goes through `Send`) check the source (`pkg/messagehandler/source.go`):

- A source is missing when it is nil or its target is blank. The default outgoing source number of the customer (`default_outgoing_source_number_id` of the call-manager outbound config) is then used. No config, or the nil id, is `SOURCE_REQUIRED` (400).
- A given source must be of type `tel` (an empty type is read as `tel`) and in E.164 format (`SOURCE_INVALID`, 400; alphanumeric sender ids are refused), and a normal, active, not deleted number of the customer (`SOURCE_NOT_OWNED`, 403); a virtual number is not accepted as a sender. It is never replaced by the default.
- The default number is checked with the same filter on every send, because the stored id can be stale (`DEFAULT_SOURCE_INVALID`, 409).
- A failed number lookup is `SOURCE_LOOKUP_FAILED` (500), also when the request context is cancelled; it never turns into a pass or a fallback. A hung up client therefore raises the 500 count.
- The caller's address is not modified. The stored message and the provider call use the resolved address.

### Provider Selection

The order of the providers is a value of each message (`pkg/messagehandler/order.go`). The provider that owns the source number (the `provider_name` of the number row that the source check already read, so there is no extra lookup) comes first when it can send, and the rest of the default order (Telnyx, MessageBird) follows. A number with no owner, or an owner that cannot send, gives the default order. Twilio can answer `0` segments right after the message is queued; the count is then not recorded and the segment mismatch metric does not apply to that target. Twilio can send only when `TWILIO_ACCOUNT_SID` and `TWILIO_AUTH_TOKEN` are both set, and it is in the order of a number that Twilio owns only; it is never a fallback of a Telnyx or MessageBird number.
SMS: the ordered chain of the message (`pkg/messagehandler/dispatch.go`): the targets that a provider definitively refused go to the next provider. A result that is unknown is never sent again.
Segments: `pkg/segmenthandler` counts the segments of a text from the GSM-7 and UCS-2 rules (3GPP TS 23.038 and TS 23.040), whatever the provider reports. A text of more than one segment is created as an `mms` without media, charged the MMS rate for each recipient; more than 10 segments is refused as `TEXT_TOO_LONG`. A promoted text is sent as an MMS to a +1 destination from a +1 source (Telnyx, then MessageBird) and as SMS segments otherwise or when the MMS is refused.
`Target.Parts` is the platform count; `ProviderParts` and `ProviderReferenceID` are internal and removed from the API and the events.
MMS: the same order. MessageBird and Twilio send an MMS only when the source and the destination are both `+1` numbers (a target that does not fit is passed over); Telnyx sends to every target (see the MMS Send Flow below).
The provider identifier is stored on the Message record for webhook routing.

### Webhook Processing

Provider webhooks arrive at `POST /v1/hooks` via `bin-hook-manager`. The URI suffix identifies the provider:
- URI ending in `/telnyx` → Telnyx webhook handler
- URI ending in `/twilio` → Twilio delivery callback handler. The request is verified first (the `X-Twilio-Signature` header, forwarded by `bin-hook-manager`, checked with the Auth Token against the configured callback URL; fail-closed: a missing or wrong signature, or a missing Auth Token or callback URL, is refused with 401 and nothing is changed). A verified `sent`, `delivered`, `failed`, `undelivered` or `canceled` status updates the Target found by the Twilio message id and never moves it back. A body without `MessageStatus` (an incoming message) is ignored and no message is created.

Telnyx `message.sent` and `message.finalized` events update the Target found by the provider reference id (status never moves back from a final state; a receipt that cannot be applied is answered with 500 so the provider sends it again). Only `message.received` creates a message.

### Inbound Message and Inbound MMS

A Telnyx `message.received` event creates an inbound message at once (`direction` `inbound`, targets in status `received`). The type is `mms` when the provider says `MMS` or the payload lists media, otherwise `sms`; inbound messages are charged through the same `message_created` event as outbound ones (an inbound `mms` at the MMS rate).

The media of an inbound MMS is not downloaded inside the hook: the hook must answer within the RPC timeout (the caller would otherwise answer the provider with an error and the provider delivers the event again). After the message is created, `hookTelnyx` starts one background ingest (`ingestInboundMedias` in `pkg/messagehandler/inbound_media.go`):

1. The payload `media` list is decoded one item at a time (`telnyx.MessageEvent.GetMedias`); an unreadable item is skipped and counted, it never fails the event.
2. Each media is fetched by the `MediaFetcher` (`media_fetcher.go`): https only, host on the allow list `mediaAllowedHostSuffixes` (assumption: `telnyx.com`), the dialled address must be a public address (checked in the dialer, after name resolution), no redirects, no credentials, no compression, content type from an allow list, at most 2 MiB per file, 5 MiB and 10 files per message, 20 seconds per file and 90 seconds for the whole ingest.
3. Each downloaded file is stored through `StorageV1FileCreateContent` (storage-manager `POST /v1/files/content`, file type `media`, generated file name).
4. The stored file ids are written to `medias` once (`dbUpdateMedias`) and `message_updated` is published. When nothing was stored there is no write.

At most two ingests run at the same time in one process; when both slots are taken the message keeps an empty `medias` (result `busy`). The `message_created` event of an inbound MMS carries an empty `medias`; the final list comes with `message_updated`.

### Soft Deletes

Messages use `tm_delete` for soft deletes. It is NULL for active records. Targets are stored in the message row and have no `tm_delete`.

### Event Publishing

| Event | Trigger |
|-------|---------|
| `message.EventTypeMessageCreated` | Message created |
| `message.EventTypeMessageDeleted` | Message soft-deleted |
| `message.EventTypeMessageUpdated` | Message or target status updated |

Events are consumed by `bin-billing-manager` to charge accounts for SMS usage.

### Database Queries

Uses Squirrel SQL builder (not raw SQL):
```go
sq.Select("*").From("message_messages").Where(sq.Eq{"id": id}).Where(sq.Eq{"tm_delete": nil})
```

### Redacted Send

`POST /v1/messages/redacted` (`messagehandler.SendRedacted`) is an internal route for a text that must not stay readable, such as a sign-in code. It runs the same steps as `POST /v1/messages`, with these differences:

- The message is created with the text `message.TextRedacted` (`[redacted]`). The database row, the cache, `List` and `Get`, the `message_*` events and webhooks, the RPC response and the conversation record of the outbound message all hold the placeholder.
- The segment count, the type (sms or promoted mms), `Target.Parts` and the balance check follow the real text.
- The providers receive the real text. It is held only in the arguments of the dispatch: it is not stored and not read back, so nothing resends it after a restart.
- The request, its body and the length of the text are not logged (`loggableRequest` clears the body of this URI, and the handler logs no request field).
- The route has its own URI so that an older instance that does not know it answers 404 and never stores the text. A caller must not fall back to `POST /v1/messages`. The public API does not reach this route.

### MMS Send Flow

`POST /v1/messages/mms` (`messagehandler.SendMMS`) sends a message with media attachments:

1. Identity verification gate and address normalization, the same as SMS.
2. Text length check (2000 characters) and media validation: every media is a storage file id of the same customer, uploaded with file type `media`, with a supported extension and within the size limits. All checks run before the message is created.
3. Balance check with the `mms` billing reference type.
4. A fresh signed download URL is requested for every media. The URLs are handed to the provider only; they are not stored or logged.
5. The message is created with type `mms` and the file ids in `medias`, then dispatched in a goroutine.
6. Every target is sent to each provider of the order of the message at most once. A target that a provider definitively refused (HTTP 4xx other than 408) goes to the next provider of the order; MessageBird and Twilio only get a target with a `+1` source and destination. A target with an unknown result (timeout, 5xx, transport error) is never sent through another provider, so it cannot be delivered twice. A target that no provider accepted becomes `failed`; an MMS is never sent as text only.
7. The final target states and the provider that accepted the targets are written once.
