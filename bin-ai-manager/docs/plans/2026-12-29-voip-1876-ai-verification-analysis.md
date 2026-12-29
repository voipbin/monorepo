# VOIP-1876 issue analysis: on-demand verification by an AI, and an MCP gate

Baseline: origin/main `12d43669a`. All paths below are in this repository.

## Request

1. An AI can start the verification of the person it talks to (webchat visitor or caller) when it needs it. The server reads the contact and the code and decides the result.
2. An MCP server can be marked "verified visitor only". The server enforces this and hands the verified phone number or email address to the MCP server itself.

Channels: webchat supports SMS or email; a call supports SMS only, with the code typed on the keypad. A verification of a call lasts for that call.

## Ticket review

The ticket is valid.

| Claim | Check |
|---|---|
| No tool runs a verification | `bin-ai-manager/models/tool/main.go` has none. |
| The store and limits are in the Redis of flow-manager, with no verification RPC | `bin-flow-manager/pkg/cachehandler/verification.go`; no route in `pkg/listenhandler`. |
| The raw visitor message reaches the AI today | `voipbin.conversation_message.text` is read by `startReferenceTypeConversation` (`bin-ai-manager/pkg/aicallhandler/start.go`) and stored as an AI message. |
| DTMF digits reach the AI one by one, in no guaranteed order | `bin-call-manager/pkg/callhandler/digit.go`, `bin-ai-manager/pkg/aicallhandler/event.go` `EventCMDTMFReceived`; both consumers run concurrently. The ARI event has a timestamp that is not forwarded today. |
| Every MCP `tools/call` goes through one place | `CallTool` has one caller, `toolHandleMcpCall` (`bin-ai-manager/pkg/aicallhandler/mcp_tool.go`). |
| `all` expands to the allowed set | `ExpandAllToolNames` and `AllowedToolNames` (`bin-ai-manager/models/ai/tool_validation.go`), also used by pipecat-manager `GetByNames`. |
| `verify.*` can be written by a customer or an AI | the `variables` given at call or activeflow creation (`sanitizeInitialVariables`), the `variable_set` action, the AI `set_variables` tool. The last one goes through the internal RPC `POST /v1/variables/{id}/variables`. An injected value is overwritten for a conversation activeflow and stays for a call activeflow. |

No existing change solves this. The later change on main that ends a dedicated activeflow when an aicall ends does not touch the keys of a verification (conversation id, call id).

## Places a code can reach today

- Webchat: the raw message is an AI message and also the variable `voipbin.conversation_message.text`, which `get_variables` returns to the AI. It is also stored by webchat and conversation manager and in the event store (kept, as for the existing actions).
- Call: every DTMF branch of call-manager writes the digit to the variable `voipbin.call.digits` (during an AI talk this is the default branch), which `get_variables` returns to the AI. The DTMF event goes to ai-manager and is stored by timeline-manager with every other event (kept, as for `digits_receive`; the customer call timeline does not include it). call-manager logs the digits. So both the variable and the event have to be handled, not the event only.
- The raw ARI event `ChannelDtmfReceived` is a second copy of each digit: the proxy publishes every ARI event and timeline-manager stores it. call-manager also puts that event in the log fields when the channel lookup fails.
- flow-manager logs the whole variable map of `SetVariable` at debug level.
- A code that the person says aloud is heard by the AI and kept in the AI message history. The server never uses it; this remaining risk is not closed here.

## What must not hold a code, and what may

A code is single use and expires, and removing it from every store would change several services. So the requirement is applied to the places below.

| Place | Webchat code | Keypad code |
|---|---|---|
| The AI that runs the verification (LLM input, AI messages) | not passed | not passed |
| Flow variables | emptied; the AI does not run when this fails | not written |
| Sent SMS and email records | redacted send | redacted send |
| Service logs added or changed by this work | not written | not written (call-manager included) |
| flow-manager variable debug log, for a code inside a sentence | may remain | not written |
| Webchat and conversation message, conversation-manager log, their events | kept, as for the existing actions | not applicable |
| Event store (DTMF event and raw ARI event) | not applicable | kept, as for `digits_receive` |

## Consumers

- DTMF events: ai-manager acts on them; timeline-manager stores them (it subscribes to all events).
- `verify.*` through the variable RPC: no service writes such a key (ai-manager forwards the keys an AI chose; the others write fixed keys).
- Tool name lists: `AllToolNames` is also read by `teamhandler/validation.go` (reserved transition names) and `builderhandler/parse.go` (warnings); the OpenAPI tool name enum lists the names.
- MCP server create and update RPC: called by api-manager only.
- `models/builder/main.go` `AllowedTools` (tools the AI builder may set) and `toolhandler/whitelist.go` `ConversationSafeTools` (not wired) list tools by name; the new tool is added to neither (it sends paid messages and is enabled by the customer).
- square-admin stores and reads "all tools" as exactly `['all']` (`ais_create.js`, `ais_detail.js`, `teamgraph/sidebar.js`). Keeping the new tool out of `all` needs a frontend change to enable it next to `all`; it is a separate change in monorepo-javascript.

## Constraints kept

- The existing verification actions keep their behavior.
- No Asterisk, Kamailio or proxy change: the ARI event is already forwarded as raw JSON.
- A new table column only; no destructive schema change.
