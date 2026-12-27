# Exclude deleted items from message lists (VOIP-1855)

## Goal

Soft-deleted items are left out of the message lists, and the content of a deleted talk message is not
returned by the talk list, talk get and reaction operations.

## Behavior

1. `GET /messages` does not return deleted messages.
2. `GET /service_agents/talk_messages` returns a deleted message only while it has at least one reply that is
   not deleted (direct reply, same chat). No other deleted message is returned.
3. A returned deleted message has `tm_delete` set, an empty `text`, and empty `medias` and
   `metadata.reactions` lists. `id`, `chat_id`, `parent_id`, `owner_type`, `owner_id`, `tm_create` are unchanged.
4. The list filtering happens in SQL, so pages are filled up to `page_size` and `next_page_token` continues
   without gaps or repeats.
5. `GET /service_agents/talk_messages/{id}` clears a deleted message the same way.
6. Adding or removing a reaction on a deleted message is refused and publishes no event.
7. Unchanged: the delete response, the `chatmessage_deleted` event, replying to a deleted message, the pin
   and mention lists.

No database schema change.

## Design decisions

### D1. Message list: the existing `deleted` filter

`serviceHandler.MessageList` sends `customer_id` and `deleted: false`. bin-message-manager already supports
the filter.

### D2. Talk list: a new filter key in bin-talk-manager

New filter-only field `exclude_deleted_without_reply` (bool). When true, `dbhandler.MessageList` adds:

```sql
(tm_delete IS NULL OR (
    SELECT COUNT(*) FROM talk_messages AS r
    WHERE r.parent_id = talk_messages.id
      AND r.chat_id = talk_messages.chat_id
      AND r.tm_delete IS NULL) > 0)
```

`COUNT(*) > 0` is used instead of `EXISTS`: with a 20,000 row test table MariaDB 12.3 ran the `EXISTS` form as
a materialized subquery with a full table scan, and the count form as an `idx_parent_id` lookup (MySQL 8.0 used
the lookup for both).

It uses the existing `idx_parent_id` / `idx_chat_id` indexes. The key is not a column, so `MessageList` takes
it out of the filter map before the generic filters are applied, whatever its value. When the key is absent or false the query is the
same as today, so `talk-control message list` keeps showing every message.

The existing `deleted` filter cannot express this rule, and filtering after the query would leave short pages.

### D3. Clearing the content: at the public API boundary

A method on the talk `WebhookMessage` empties `text`, `medias` and `metadata.reactions` when `tm_delete` is
set. bin-api-manager calls it in `ServiceAgentTalkMessageGet` and `ServiceAgentTalkMessageList`.

- Not inside `ConvertWebhookMessage`: that conversion also builds the delete response and events, which stay
  as they are.
- Not inside bin-talk-manager `messagehandler`: `talk-control message get/list` uses it to inspect stored
  messages. bin-api-manager is the only RPC caller of talk message get and list.

### D4. Reactions: refused by bin-talk-manager with 409 `MESSAGE_DELETED`

`reactionhandler.ReactionAdd` and `ReactionRemove` read the message first and return
`FailedPrecondition(MESSAGE_DELETED)` (HTTP 409) when it is deleted, before any write or event. After the
write they read the message again (they already do) and refuse in the same way if it was deleted in between,
so no `chatmessage_reaction_updated` event is published for a message seen as deleted. In that race the
reaction change stays stored on the deleted row; every public response of a deleted message has an empty
reaction list, so it is not visible.

`requesthandler.TalkV1MessageReactionCreate` decodes the response with `parseResponse`, as the pin RPCs do, so
the typed error reaches the client. The function signature does not change.

Other error answers of the reaction RPC now keep their status too. The public API reads the message before it
calls this RPC, so its other error responses do not change in practice. On the RPC itself, removing a reaction
of an unknown message id now answers 404 instead of 500, because the handler reads the message first.

The alternative, a check in bin-api-manager only, would leave the RPC and `talk-control` paths open and would
answer 500 when the message is deleted between the check and the RPC call.

## Deployment order

The two services deploy separately. No order produces a new request error on the list and get endpoints.

| bin-api-manager | bin-talk-manager | Talk list | Talk get | Reaction on a deleted message |
|---|---|---|---|---|
| new | old | every deleted message, content cleared (the new filter key is ignored) | cleared | accepted as today |
| old | new | unchanged from today | unchanged from today | refused, answered as 500 |
| new | new | behavior 2 and 3 | cleared | refused, 409 `MESSAGE_DELETED` |

## Affected parts

- bin-api-manager: `MessageList`, talk list and get, docsdev RST and built HTML, generated OpenAPI output.
- bin-talk-manager: filter field, list query, reaction handler, docs.
- bin-common-handler: error decoding of the reaction RPC.
- bin-openapi-manager: descriptions of the list and get operations, 409 on the reaction operation.

Consumers of the changed lists (admin console, talk web and mobile apps, MCP `list_messages`) receive the same
response shape with fewer items. The talk apps handle the placeholder rows in their own repositories.

## Known limit

The reply rule looks at direct replies only. If message A is deleted, its reply B is deleted and only a reply
to B is left, A is not listed and B is listed as a cleared message.

## Implementation plan

### bin-talk-manager
- `models/message/field.go`: add `FieldExcludeDeletedWithoutReply Field = "exclude_deleted_without_reply"` and the
  matching `FieldStruct` entry `ExcludeDeletedWithoutReply bool` (without it `ConvertFilters` drops the key).
- `models/message/message.go`: `func (m *WebhookMessage) ClearDeletedContent()`: when `TMDelete != nil` set
  `Text = ""`, `Medias = []Media{}`, `Metadata.Reactions = []Reaction{}` (JSON `[]`, not `null`).
- `pkg/dbhandler/message.go` `MessageList`: copy the filter map without the new key (the caller's map is not
  changed), add the condition of D2 when the value is `true`.
- `pkg/reactionhandler/reaction.go`: one helper returning `FailedPrecondition(talk-manager, MESSAGE_DELETED,
  "The message was deleted.")` when `TMDelete != nil`. `ReactionAdd`: after the first read (before the
  idempotent branch, which publishes) and after the refresh read. `ReactionRemove`: new read before the write,
  and after the refresh read.
- `pkg/messagehandler/message.go`: correct the comment about placeholders (behavior unchanged).
- `docs/domain.md`, `CLAUDE.md`: threading and placeholder rules, reaction refusal.

### bin-common-handler
- `pkg/requesthandler/talk_messages.go` `TalkV1MessageReactionCreate`: replace the status comparison and
  unmarshal with `parseResponse`.

### bin-api-manager
- `pkg/servicehandler/message.go`: add `mmmessage.FieldDeleted: false`.
- `pkg/servicehandler/serviceagent_talk.go`: add the new filter (value `true`) to `talkMessageListByChatIDs`;
  call `ClearDeletedContent` in `ServiceAgentTalkMessageGet` and `ServiceAgentTalkMessageList`. The private
  helper `talkMessageGet` is unchanged, so the delete permission check and response are unchanged.
- `docsdev/source`: `talk_struct_message.rst` (list and get behavior, reaction refusal, threading rule),
  `talk_overview.rst` ("Thread not showing"), `message_overview.rst` (list excludes deleted messages),
  `restful_api_errors.rst` (`MESSAGE_DELETED`, 409); clean rebuild of `docsdev/build`.
- Regenerate `gens/openapi_server` and `gens/openapi_redoc`.

### bin-openapi-manager
- Descriptions of `GET /messages`, `GET /service_agents/talk_messages`, `GET /service_agents/talk_messages/{id}`;
  `409` on the reaction operation. Regenerate `gens`.

### Tests
- talk-manager `dbhandler`: two chats; live, deleted without reply, deleted with live reply, deleted with only
  deleted replies, deleted with a live reply only in another chat. Assert the exact ids with the key `true`,
  every row with the key absent and `false`, caller map unchanged, and paging with `size=2` to the end equals
  the single-page result. SQLite compares times as strings, so these tokens use the stored format; the engine run
  below pages with the API token format.
- `listenhandler`: the request body key reaches `MessageList` as the typed field.
- `models`: clearing of a deleted message; a live message is untouched.
- `reactionhandler`: add and remove on a deleted message (no write, no event, 409 reason), including a deleted
  message that already holds the same reaction; deleted between read and write for both add and remove (no event); existing tests get the extra read of remove, assertions unchanged.
- `requesthandler`: a typed 409 response is returned as the typed error.
- api-manager: exact filter maps for both lists; get and list clear a deleted message and leave a live one.
- Existing tests that must change: `Test_ServiceAgentTalkMessageList_h3` (exact filter), `Test_MessageList`
  (`gomock.Any()` becomes an exact filter), the reaction remove tests (extra read).
- Existing tests of the delete response, delete event, reply to a deleted parent, pin and mention lists stay
  unchanged.

### Verification
- Per module: `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run` for
  talk-manager, api-manager, common-handler, openapi-manager.
- Because a `bin-common-handler` function changes behavior, `go test ./...` (with a cleared test cache) for
  every other module of the repository.
- The list query run through `dbhandler.MessageList` against a throwaway MariaDB 12.3 and MySQL 8.0 with the
  service migrations applied; `EXPLAIN` shows index access for the subquery.
- `python3 scripts/go-coverage.py`, repository `scripts/check-*.sh`.
