# AI message deletion (DELETE /aimessages/{id}) design

Ticket: VOIP-1844

## Problem

`DELETE /aimessages/{id}` is defined in the OpenAPI spec and implemented in `bin-api-manager` and the RPC client, but `bin-ai-manager` has no delete route, so the request always fails with 404. Because no message could ever be deleted, several readers of `ai_messages` have never met a deleted row and treat it wrongly.

## Goals

1. `DELETE /aimessages/{id}` soft deletes the message and returns it (200).
2. A deleted message is gone from the single-message read, from a second delete (404 `MESSAGE_NOT_FOUND`) and from draft decisions (404 `DRAFT_NOT_FOUND`, the new version sends nothing).
3. A deleted message is not given to the language model again, except system messages (see below).
4. The delete itself never makes the server act on its own: no fallback reply, no timeout or error notice and no new Insight session because a row is missing. What the model does in a later turn with a shorter history is a separate matter (see Accepted behavior).

## Non-goals

No hard delete, no `aimessage_deleted` event, no schema change, no flag, no cleanup of messages when an AIcall is deleted, no change to the public message fields, no change in `bin-api-manager` Go code.

## Approach

### Delete

A soft delete (`tm_delete`). The row stays because the draft decision claim relies on the primary key of the message table to refuse a second decision. The update is conditional on `tm_delete IS NULL`, so an unknown id and a second (or concurrent) delete are both "not found". The response is the existing public message shape, read from the database after the update. If the update succeeds and the re-read fails, the request fails, the row stays deleted and a retry answers 404.

### Single-message read

`messageHandler.Get` has exactly two callers, the public read and the draft decision, and for both a deleted row must not exist. `Get` therefore reads the database directly (a primary key lookup) and reports a deleted row as `MESSAGE_NOT_FOUND`. Reading the database, not the cache, is what guarantees that a stale cached row (failed cache refresh, or a concurrent reader writing the old row back after the delete) can never let a deleted draft be sent. The cached read stays for the re-read after message creation.

### Two kinds of readers

* Readers that show content or give it to the model exclude deleted rows: the non-system history of a new AI turn and the `get_aicall_messages` tool (the other such readers already exclude them).
* Readers that decide whether something happened include deleted rows: the delivered-reply check, the "is the newest message an unanswered question" check, the two notice de-duplication scans and the Insight idle time. Each is changed in its own query; the shared filter keeps its meaning.

### System messages

The system-row query of a new AI turn is left unfiltered. A deleted system message disappears from the public reads and from `get_aicall_messages`, but the session keeps its instructions; removing them would leave a running AI without any. Refusing the delete of a system message was rejected: it adds a second error contract for a row the customer may legitimately want removed from the records they can read. The exception is stated in the user documentation.

### Tool call and tool result rows

They are deleted like any other row. The pipeline already drops a tool call or result whose partner is missing, so the request to the model stays valid. Refusing the delete, or keeping the pair with blanked content, was rejected: both make "delete" mean something different per role. The consequence is stated under Accepted behavior and in the user documentation.

## Accepted behavior (documented for users)

* Deletion applies from the next AI turn. A turn that is running and a voice call that is in progress keep their in-memory context.
* A draft approval that read the draft before the delete is carried out.
* Deleting a tool call or a tool result removes the whole pair from the model context, so the AI no longer knows that it ran the tool and may run it again, including a tool that sends a message or places a call. Very old tool rows without ids can drop together or be paired with the wrong partner.
* Deleting an answer can make the AI answer the earlier question again in a later turn.
* A deleted system message still instructs the AI of that session.
* Content that was already copied elsewhere (a later tool result, a delivered message, a sent webhook, event history, an existing audit or prompt proposal) is not removed.
* During a rolling update, and after a rollback, the previous version does not check `tm_delete` in the single-message read, the AI history, `get_aicall_messages` or draft decisions: it can show deleted rows again and carry out the approval of a deleted draft that has not expired.

## Risks

A request that always failed now changes data. Screens that are open keep showing the message until reloaded. An existing AIcall audit can list more message ids than there are visible rows. The request itself costs nothing; a tool that the AI repeats after its pair was deleted costs what that tool costs.

## Documentation

* `bin-api-manager/docsdev/source/ai_struct_message.rst`: a section on deletion with the meaning and every limit listed under Accepted behavior that a user can observe; HTML rebuilt.
* `bin-api-manager/docsdev/source/restful_api_errors.rst`: the not-found reason of the single message read and delete is `MESSAGE_NOT_FOUND`, and a message of another customer is refused with 403.
* `bin-ai-manager/docs/architecture.md`: route table. `docs/domain.md`: only if a statement there becomes wrong.
* The OpenAPI contract already defines the delete and its 404 and does not change.

## Implementation plan

All paths are under `bin-ai-manager` unless named otherwise.

### Code

1. `pkg/dbhandler`
   * `MessageGetSkipCache(ctx, id)` added to the interface (same naming as `AIcallGetSkipCache`): the existing database read, `ErrNotFound` for an unknown id, no cache access. The mock is regenerated.
   * `MessageDelete`: `UPDATE ... SET tm_delete WHERE id = ? AND tm_delete IS NULL`; zero affected rows returns `ErrNotFound`; a failed cache refresh is logged and the call still succeeds.
   * `MessageAssistantReplyExists`: the `tm_delete IS NULL` condition is removed, with a comment saying why.
2. `pkg/messagehandler`
   * `Get`: reads with `MessageGetSkipCache`; a row with `TMDelete` set returns the same typed `MESSAGE_NOT_FOUND` as a missing row.
   * `Delete(ctx, id)` (new, in the interface): `MessageDelete`, `ErrNotFound` mapped to the typed `MESSAGE_NOT_FOUND`, then `MessageGetSkipCache` and return the row. No event.
   * `pipeline_error_timeout.go` (latest row, de-duplication) and `pipeline_error.go` (recent notice): the `FieldDeleted: false` filter is removed.
3. `pkg/listenhandler`: `case regV1MessagesID` with `DELETE` calls `processV1MessagesIDDelete`, which mirrors `processV1MessagesIDGet`.
4. `pkg/aicallhandler`
   * `start.go`: the non-system query gets `FieldDeleted: false`; a comment on the system query states that it keeps deleted rows on purpose.
   * `tool.go` `toolHandleGetAIcallMessages`: `FieldDeleted: false`.
   * `insight_session.go`: the filter is removed from the last-activity query.
   * `listen.go`: the now wrong comment about `getPipecatcallMessages` is corrected.

### Documents

* `restful_api_errors.rst`: the `AIMESSAGE_NOT_FOUND` row is replaced (no code emits that reason) by `MESSAGE_NOT_FOUND`; "belongs to another customer" moves to a 403 statement; the talk note that describes `MESSAGE_NOT_FOUND` as SMS only is widened.
* `ai_struct_message.rst`: deletion section, including `DRAFT_NOT_FOUND` for a deleted draft and that the returned message carries no deletion field.
* `docs/architecture.md`: the row `GET/POST /v1/messages/<uuid>` becomes `GET/DELETE`.

### Tests

* listenhandler: the DELETE request through `processRequest`, success body, and a handler error that asserts both the `Delete` call and the `MESSAGE_NOT_FOUND` reason (a bare 404 would also be produced without the route). The failing run before the change is taken with the interface method and mock in place and the route absent.
* messagehandler, real sqlite and real `dbhandler`: one flow that deletes, reads (404), deletes again (404) and deletes an unknown id (404).
* dbhandler: delete, second delete, unknown id, cache refresh failure; `MessageGetSkipCache` ignores the cache; the `deleted_row` expectation of `MessageAssistantReplyExists` flips to true.
* messagehandler: `Get` and `Delete` cases. With a real sqlite database and real `dbhandler`: after deleting a delivered reply the pipecatcall terminated event sends nothing, after deleting a pending reply the fallback is still sent; the latest-row check and both notice de-duplications count deleted rows.
* aicallhandler with a real sqlite database and a cache that returns the row as it was before the delete: approve and reject of a deleted draft answer `DRAFT_NOT_FOUND`, send nothing and write no claim row; a second decision after the claim row was deleted is still refused; the AI history drops a deleted row and keeps a deleted system row; `get_aicall_messages` drops deleted rows; the idle time counts a deleted question.
* Existing exact mock expectations are updated to the new calls and filters.

### Verification

`go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m` in `bin-ai-manager`, clean Sphinx rebuild for `bin-api-manager/docsdev`, the repository check scripts.
