# VOIP-1898 LINE conversation account: implementation plan

Design: `2026-12-30-voip-1898-line-conversation-account-design.md`.

## Files

| File | Change |
|---|---|
| `pkg/linehandler/main.go` | `Locker` interface (`HookLockTry`, `HookLockRelease`); `NewLineHandler(reqHandler, locker, clientOptions ...linebot.ClientOption)` (the options are empty in the service; tests point the SDK at a local server); fields `locker`, `budget` (2s), `profileTimeout` (1s), `lockTryTimeout` (200ms), `lockStep` (100ms), `lockTTL` (2m) |
| `pkg/linehandler/lock.go` (new) | `waitBudget` and `lock(ctx, budget, key) (release func())`; the release is a no-op, never nil, when the lock was not taken |
| `pkg/linehandler/conversation.go` (new) | `findConversation`, `createConversation`, `setAccount`, `isDuplicate` |
| `pkg/linehandler/hook.go` | the flow of `Hook`, follow and message; `GetPeer` passes ctx to the profile call |
| `pkg/linehandler/send.go` | `getClient` applies the client options |
| `pkg/conversationhandler/hook.go` | `hookLine` logs a failed agent or flow run and goes on |
| `pkg/linehandler/mock_linehandler.go` | regenerated (adds `MockLocker`) |
| `cmd/conversation-manager/main.go`, `cmd/conversation-control/main.go` | pass `db` to `NewLineHandler` |
| `docs/domain.md`, `docs/architecture.md`, `docs/dependencies.md` | LINE webhook flow and lock |
| `bin-openapi-manager/openapi/openapi.yaml`, `gens/models/gen.go` | account `message_flow_id` description |
| `bin-api-manager/gens/openapi_server/gen.go`, `gens/openapi_redoc/openapi.json`, `api.html` | regenerated |
| `bin-api-manager/docsdev/source/*.rst` and `build/` | developer docs |

`bin-common-handler`, the create RPC and the schema are not changed.

## Details

```
Hook(ctx, ac, data)
  ac.TMDelete != nil                -> error, nothing is read or stored
  unmarshal
  budget := &waitBudget{left: h.budget}
  for event: hookEventHandle(ctx, ac, event, budget); log and continue on error

follow
  no dialog id                      -> error (source may be nil: checked first)
  source is not a user              -> return
  release := h.lock(...); defer release()
  cv := findConversation(dialogID); none -> createConversation(user id)

message
  e.Message == nil, dialog id ""    -> error, before the lock
  release := h.lock(...); defer release()
  id := message id of the concrete message type
  id != "" && isDuplicate(id)       -> nil, nil
  cv := findConversation(dialogID)
  none: source user -> createConversation; else error (as today)
  MessageCreate(..., transaction id = id, ...)
  not a TextMessage                 -> nil, nil (stored, no flow)
  return {cv, message}
```

- `waitBudget{left, lockDown}`. Only lock waits and the profile call spend it, each exactly once when it ends (`spend(start)`); inside the busy loop the check is `left - time.Since(start) <= lockStep`, so nothing is counted twice and the loop ends.
- `lock`: token per event. Loop: try with a `lockTryTimeout` context; taken: return the release. Error: release once with the token in a goroutine, set `lockDown` (later events of the request skip the lock), warn, go on without the lock. Busy: if the budget left is not more than `lockStep`, warn and go on; else sleep `lockStep`, try again. The release uses `context.WithTimeout(context.WithoutCancel(ctx), time.Second)`.
- `findConversation`: list size 100 with customer, type, dialog id, deleted false; first pass exact dialog id and this account; second pass exact dialog id and no account, then `setAccount`. A list error is returned.
- `createConversation`: peer with the profile name when the lookup succeeds within `min(profileTimeout, budget left)`, else without a name; `convtitle.Build`; create; `setAccount`.
- `setAccount`: `ConversationV1ConversationUpdate(FieldAccountID)`. Success: set `AccountID` on the result and return it. Failure: warn, return the conversation unchanged (no account).
- `isDuplicate`: `ConversationV1MessageList` (size 100) with customer, reference type line, incoming, transaction id; exact compare in code. A list error is a warning and "not a duplicate".

## Steps

1. Add only the client options to `NewLineHandler` (no behavior change). Then write the tests that show the defects in `pkg/conversationhandler`: the real LINE and message handlers, a stateful mock of the conversation and message RPCs, a local fake LINE server. A follow stores the account id; a first message stores it and runs the account's flow; a reply to that conversation pushes and ends as done (the reply path goes through the database handler mock, which shares the state of the RPC mock). They fail against the current behavior.
2. Constructor, lock, conversation resolution, hook flow; make the tests pass, add the failure table, concurrency and budget tests.
3. `hookLine` continuation with its test.
4. Full verification in `bin-conversation-manager`, `bin-openapi-manager` and `bin-api-manager`: `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m`, plus `go test -race ./pkg/linehandler/...`.
5. Documents and generated files; Sphinx clean build; spec bundle with the version pinned in `.circleci/config_work.yml`.
6. Coverage gate, repository `scripts/check-*.sh`.

## Existing assertions that change

- LINE conversation lookup: filters gain the customer, page size 1 becomes 100.
- Message create: `transaction_id` is the LINE message id.
- A non text message returns no result (it is still stored).
- A message of a one to one source without a conversation creates one instead of failing.
- A failed profile lookup on follow creates the conversation without a name instead of failing.
- A failed flow run in `hookLine` is logged and no longer returned.
- Test code only: the constructor calls and struct literals get a lock, the direct calls of the follow and message functions get a budget, and the group and room fixtures use a conversation with that dialog id.
