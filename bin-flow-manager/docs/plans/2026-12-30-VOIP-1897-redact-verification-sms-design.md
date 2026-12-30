# VOIP-1897: Redact the verification SMS of Flow actions

## Problem

`sms_code_issue`, `sms_verification` and `visitor_verification` (method `sms`) send the code with `MessageV1MessageSend`. The message record therefore holds the full text with the code, and so do the message events, the webhooks and the SMS conversation.

## Supersedes

`VOIP-1807-webchat-sms-verification-design.md` accepted that the SMS body stays in the message record, the `message_created` event and the customer webhook, because redaction needed a change of message-manager. message-manager now has `POST /v1/messages/redacted` (VOIP-1818), so that acceptance is replaced by this design.

## Change

- `smsCodeIssueRun` always sends with `MessageV1MessageSendRedacted`.
- `smsCodeIssueInput.Redacted` is removed. All three callers (the two action paths and the AI verification) need the same value.
- No option or flag is added. message-manager is not changed.

The receiver gets the same text from the same source number. The checks, the segment count, the message type, the balance check, the billing and the typed errors of message-manager are those of the ordinary send, so `verify.issue_reason` and the refund rules do not change. A failed redacted send is never repeated with the ordinary send.

## Visible change

`text` of these messages is `[redacted]` in `GET /messages`, in the conversation messages and in the `message_*` and `conversation_message_*` webhooks. The whole text is replaced, including the `message` option of the customer. Fields, events, delivery status and billing are unchanged. Records stored before this change are not rewritten. A test setup without an SMS provider can no longer read the code from `GET /messages`.

Consumers that receive these events (conversation-manager, billing-manager, timeline-manager, ai-manager, push-manager) do not depend on the text of an outbound message.

## Documents

- RST: the three action sections of `flow_struct_action.rst`, and the `text` field of the message and conversation message structs. The HTML under `docsdev/build` is rebuilt from a clean state and committed.
- OpenAPI: the `text` description of `MessageManagerMessage`, which says that it holds the delivered body and is not true for a redacted message, and of `ConversationManagerMessage`, so that a client knows `[redacted]` can appear there. The generated files are regenerated.
- `docs/domain.md` and `docs/operations.md` of flow-manager.

## Deploy and rollback

- message-manager with the redacted route must run before flow-manager. Without the route a send answers 404: no code is sent, the reason is `internal` and the send is not given back to the counters.
- A rollback of flow-manager stores the code again. Prefer a forward fix. If both services are rolled back, roll flow-manager back first.

## Verification

- Each of the three actions has a test that expects only `MessageV1MessageSendRedacted`, with the source, destination and text of today. The tests fail before the change.
- A 404 of the redacted send ends as `internal` without a refund and without an ordinary send.
- The existing tests of the two action paths that expect the ordinary send change that expectation to the redacted send; their other assertions, including the log tests for code lengths 4 to 8, stay. The `message_send` and AI verification tests are not changed.
- The request log of message-manager needs no change: its existing tests show that the body of a redacted request and the stored text are not the real text.
