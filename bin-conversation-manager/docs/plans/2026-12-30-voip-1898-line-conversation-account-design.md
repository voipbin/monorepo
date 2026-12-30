# VOIP-1898 LINE conversation account: design

## Problem

A conversation created for LINE has no `account_id`. `ConversationV1ConversationCreate` does not take one and the LINE handler never sets it afterwards, unlike the WhatsApp and KakaoTalk handlers. As a result:

- a reply fails, because the sender looks the account up by `account_id`;
- the account's `message_flow_id` never runs.

In addition, a message from a user without a conversation is dropped, and a repeated follow creates another conversation.

## Goals

1. Every LINE conversation created by a webhook carries the account id.
2. The first message of a user is stored even without a follow event.
3. One stored message and one flow run per LINE message, in the normal case.
4. A temporary failure of a helper (profile lookup, lock, duplicate lookup, account update) does not drop a message.

## Non-goals

- No change of the create RPC, of bin-common-handler, or of the database schema.
- No change of the behavior of other channels or of agent owned conversations.
- Group and multi person chats do not create conversations.
- Renaming an existing conversation from a newer profile name.

## Behavior

### Webhook

A webhook of a deleted account is rejected as a whole: nothing is stored.

### Conversation resolution

Used by follow and message events. Look up the conversations with the customer, type `line`, the dialog id and not deleted (up to 100), and compare the dialog id case sensitively.

1. a conversation of this account: use it;
2. else a conversation with no account: set this account on it and use it;
3. else, for a one to one source: create it, then set the account;
4. else (group, room): none.

A conversation of another account is never used. After a LINE account is deleted and registered again, a new conversation starts.

### Events

- **follow** (one to one only): resolve the conversation. A follow of an existing conversation adds nothing.
- **message**: skip if a message with the same LINE message id exists (customer, reference type `line`, incoming, exact match). Without a message id the check is skipped and the message is stored. Resolve the conversation. Store the message with the LINE message id as `transaction_id`. A group or room message without a conversation is not stored, as today.
- A message that is not text is stored with empty text and returns no result, so no flow runs.

### Serialization

Each event takes the lock `conversation:line:<account id>:<dialog id>` (the existing `HookLockTry` / `HookLockRelease`), so a follow and a first message arriving together create one conversation and a redelivery sees the first message.

- One lock per event, released when that event is done, so two events of one user in the same webhook do not block each other.
- TTL 2 minutes: longer than the worst case of the storage RPCs under the lock (two lookups of up to 30 seconds each plus the writes). A long TTL can not lose a message because a waiter goes on without the lock.
- Release uses a context detached from the request (`context.WithoutCancel`) with its own 1 second timeout, never the budget context.
- While the lock store answers, every event tries the lock at least once, also after the budget is used up. One try is capped at 200 milliseconds, so a slow lock store can not stall the request; while budget is left, a busy lock is retried every 100 milliseconds. A try that ends in an error is followed by one release with the same token, in the background, because the store may have taken the lock while the answer was lost (release only removes the own token). After such an error the other events of the same webhook do not try the lock again, so a broken lock store costs at most one capped try per webhook.

### Time budget

The hook RPC has a 3 second limit and the listen handler gives no request deadline. One webhook request therefore has a budget of 2 seconds shared by all lock waits and profile lookups of all its events; one profile lookup is capped at 1 second, and with no budget left it is skipped. Storage RPCs are not bound by the budget, so an exhausted budget never makes a store fail.

### Failure handling

A processing error is answered 200, so a dropped message is not sent again. Where storing is still possible, it wins over the duplicate protection.

| Failure | Behavior |
|---|---|
| lock busy after the budget, or lock store error | warn, continue without the lock |
| duplicate lookup fails | warn, store |
| profile lookup fails or times out, or no budget is left | create the conversation without a display name |
| setting the account fails | warn, store the message in the conversation; no flow for it. The next event of the user sets the account |
| conversation lookup or creation fails, or storing the message fails | error log; the event is not stored (there is nothing to store it in) |

After a successful account update the returned conversation gets the account id set explicitly, because the update answers through a cache that may still hold the old value.

### Flow execution

In `hookLine` a failure to run the flow of one result is logged and the other results are processed, as for KakaoTalk.

## Side effects

- A new LINE conversation publishes `conversation_updated` after `conversation_created` (same as WhatsApp and KakaoTalk).
- A LINE account with a message flow now runs it, with the cost of the flow actions.

## Test plan

Unit tests with a mock request handler, a mock lock and a local fake LINE API server (profile and push): account id on follow and first message, the flow of the account, a reply that pushes and ends as done, the resolution order, duplicates, a concurrent follow and message under `-race`, every row of the failure table, the budget, non text, group and room, a deleted account, and the continuation after a failed flow.

## Documents

- Developer docs (`conversation_overview.rst`, `conversation_struct_account.rst`, `conversation_struct_conversation.rst` including the `account_id` description, `ai_overview.rst` channel lists), rebuilt HTML.
- The OpenAPI description of the account `message_flow_id` and every generated file that holds it.
- Service docs `domain.md`, `architecture.md`, `dependencies.md`: the LINE webhook flow and the lock.

They state that LINE text messages are received and answered, the account's message flow runs, a conversation is created on follow or on the first message, non text messages are recorded without content and start no flow, and group and multi person chats create no conversation. Channel lists in other repositories are updated separately after the server is deployed.
