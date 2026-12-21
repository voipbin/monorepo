# VOIP-1818 Redacted SMS body: implementation plan

Implements `2026-12-22-VOIP-1818-redacted-sms-design.md`.

## 1. Changes by file

| File | Change |
|---|---|
| `bin-message-manager/models/message/message.go` | add `const TextRedacted = "[redacted]"` with a comment that it is the stored text of a redacted send |
| `bin-message-manager/pkg/messagehandler/main.go` | add `SendRedacted(ctx, id, customerID, source, destinations, text) (*message.Message, error)` to the `MessageHandler` interface; regenerate `mock_main.go` |
| `bin-message-manager/pkg/messagehandler/send.go` | `Send` and `SendRedacted` call one unexported `send(..., redact bool)`. The body is the current `Send`. Differences when `redact` is true: the `message_len` debug line is skipped, and the text passed to `h.create` is `message.TextRedacted`. Everything before (`count`, `promoted`, type, parts, balance check) and after (`dispatchSMS` or `dispatchMMS` arguments) uses the real text |
| `bin-message-manager/pkg/listenhandler/main.go` | add `regV1MessagesRedacted = /v1/messages/redacted$`; add the POST case in `processRequest` (`requestType` `/v1/messages/redacted`); `loggableRequest` also clears `Data` for this URI. The pattern is anchored like the others, so a URI with a query string is not routed (404); a caller does not add one |
| `bin-message-manager/pkg/listenhandler/messages.go` | add `processV1MessagesRedactedPost`: unmarshal `request.V1DataMessagesPost`, call `SendRedacted`, marshal the result. No `request` log field, no `m.Data` in any log, the unmarshal failure logs the error only |
| `bin-common-handler/pkg/requesthandler/message_message.go`, `main.go` | add `MessageV1MessageSendRedacted` (same signature and request type as `MessageV1MessageSend`, URI `/v1/messages/redacted`, resource label `message/messages/redacted`, default timeout); regenerate `mock_main.go` |
| `bin-message-manager/docs/architecture.md`, `docs/domain.md` | routing table row; send flow paragraph for the redacted route |

No change to `bin-api-manager`, `bin-flow-manager`, `bin-ai-manager`, `bin-conversation-manager`, request DTOs, migrations, config, `go.mod`.

## 2. Tests (written with the code; each is checked to fail without the change)

Names follow `Test_<Subject>_<case>`: `Test_SendRedacted_*`, `Test_Send_notRedacted`, `Test_processRequest_redacted*`, `Test_loggableRequest` (extended), `Test_MessageV1MessageSendRedacted`. gomock controllers are named `mc`. A test that reads the log buffer of the dispatch waits for the final `message_updated` event before it reads the buffer, so the dispatch goroutine has finished writing; the listenhandler tests call the handler synchronously.

`bin-message-manager/pkg/messagehandler/send_redacted_test.go`
1. One segment, two destinations: the argument of `MessageCreate` has `Text == TextRedacted`, `Type == sms`, `Parts == 1`; the `PublishWebhookEvent` payload for `message_created`, the returned message and a JSON dump of both do not contain the real text; the SMS provider mock receives the real text.
2. Promoted multi-segment text (161 characters): type mms, `Parts == 2`, balance check with the mms reference type, stored text redacted, the mms provider mock and the sms provider mock receive the real text.
3. First provider returns rejected, second accepts: both provider mocks receive the real text; the stored row and the `message_updated` payload from the final write contain no real text. The test waits for the final event as `Test_Send_promotion` does.
4. Log capture at Debug level (`logtest`) around `SendRedacted` and the dispatch: no real text, no `message_len`.
5. Same test body with `Send`: stored text is the real text and `message_len` is logged (unchanged path).
6. Rejected requests (no destination, too long text, unverified customer) return the same errors as `Send` and write nothing.

`bin-message-manager/pkg/listenhandler`
7. `processRequest` with POST `/v1/messages/redacted` calls `SendRedacted` once with the unmarshalled arguments and never `Send`; POST `/v1/messages` never calls `SendRedacted`; GET on the redacted URI is 404.
8. `loggableRequest`: Data cleared for hooks and the redacted URI, kept for `/v1/messages` and `/v1/messages/mms`.
9. Log capture at Debug: a redacted request with a real text, with a valid body, with an invalid body, and with a `SendRedacted` error; the text never appears in any entry.
10. `TestRegexPatterns` gains the new pattern and its non-matches.

`bin-common-handler/pkg/requesthandler/message_message_test.go`
11. `MessageV1MessageSendRedacted` sends POST `/v1/messages/redacted` with the JSON body of `V1DataMessagesPost` and parses the message response; error response and parse failure.

Mutation checks (scratch copy), each must fail the listed test:

| Mutation | Test |
|---|---|
| `send` stores the real text when `redact` is set | 1, 2, 3 |
| `SendRedacted` calls `send` with `redact=false` | 1 |
| `send` passes the placeholder to `segmenthandler.Count` or to the dispatch | 1, 2, 3 |
| the `message_len` log is not skipped when `redact` is set | 4 |
| the `message_len` log is removed from `Send` | 5 |
| the listener routes the redacted URI to `Send` | 7 |
| the handler logs `m.Data` or the `request` field | 9 |
| `loggableRequest` does not clear the redacted URI | 8 |

## 3. Verification

`go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m` in `bin-message-manager` and `bin-common-handler`; `go build ./...` in every module that imports `requesthandler` (the interface gains a method); `bash scripts/check-test-conventions.sh`, `scripts/check-service-docs.sh` and `scripts/check-docs.sh` from the repository root after `git fetch origin main`; the routing table of `docs/architecture.md` is re-extracted with `bash docs/reference/extractor.sh bin-message-manager`. No real provider is called: providers are mocks.

## 4. Order of work

1. model constant and tests 1 to 6 (red), `send` refactor, green.
2. listenhandler tests 7 to 10 (red), route and handler, green.
3. requesthandler test 11, method, mock generation.
4. docs, full verification, mutation checks.
