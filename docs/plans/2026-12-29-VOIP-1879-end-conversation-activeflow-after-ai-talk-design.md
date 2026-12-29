# VOIP-1879: End the conversation activeflow when nothing follows ai_talk

## 1. Problem

Every inbound message of a conversation starts a new activeflow. Its `ai_talk` action receives a
`block` action from `bin-ai-manager` and waits. The AI session is reused across messages and
continues only the one activeflow it points to when it is terminated, so the other activeflows stay
`running` for good. When nothing follows `ai_talk`, there is nothing to wait for.

## 2. Rule

In an activeflow with the reference type `conversation`, `ai_talk` does not wait when both hold:

- the next action is absent, or is `stop`; and
- the activeflow has no `on_complete_flow`.

In every other case, including when the next action cannot be determined, it waits as before. The
AI session starts either way and is not terminated. Calls and `ai_task` do not change.

## 3. Decisions

### 3.1 Where: flow-manager, `actionHandleAITalk`

After the service has started, the handler skips pushing the returned actions. The execution loop
then takes the next action as usual: finish, or `stop` then finish. No new action type, field or
setting.

Rejected:

- ai-manager returns no `block`: it knows neither the next action nor `on_complete_flow`.
- Never block for conversations: actions after `ai_talk` would run before the AI conversation, and
  `[ai_talk, ai_talk]` would cut the first answer.
- Stop superseded or expired activeflows: the last activeflow of every conversation stays
  `running`, and `on_complete_flow` would start at moments it does not start today.

### 3.2 How the next action is read

The stack handler's `GetNextAction` runs on a shallow copy of the stack map. It deletes returned
stacks from the map it is given, also with `releaseStack=false` (the `next_id` and next-index
paths call `GetAction` with release on). It never changes a stack itself, so copying the map is
enough. Using the same function as the execution loop keeps the look ahead equal to what runs,
including `next_id`, stacks pushed by `fetch_flow` and targets reached by `branch`.

`GetNextAction` returns the finish action both for a real end (stack id `main`) and for a lookup
failure (empty stack id). Only the real end counts as "nothing follows".

### 3.3 Actions that a conversation skips

`[ai_talk, hangup]` or a `goto` that leads only to `stop` has nothing to do either, but deciding
that needs a simulation of the following actions. They wait, as before. So does a `next_id` set to
the reserved finish id, which the stack handler reports as a failed lookup.

### 3.4 ai-manager: do not move an ended activeflow

`ProcessTerminate` calls the service stop and continue of the activeflow. On an activeflow that
ended by the rule above both fail, because the block was never pushed, and flow-manager logs two
errors. For a conversation aicall, ai-manager reads the activeflow first and skips both calls when
it is `ended`. A failed read calls them as before, and the termination goes on.

The skip also covers an activeflow that was stopped while it was waiting (the stop API or the
`stop_flow` tool). There the service stop would still succeed on the stack of the ended activeflow
and the continue would fail. Neither has an effect on an ended activeflow, so skipping both is
intended.

The simpler option, leaving ai-manager as it is, has no functional effect but turns every
termination of such a session into two error logs. One read per conversation termination is the
cost.

## 4. Effects

- The activeflow is `ended` before the AI answer arrives. The `activeflow_updated` event and
  webhook with the status `ended` are sent then, and a timeline analysis run right away can miss the answer.
- Variables stay readable and writable after the end, so the AI tools work as before. Reply
  delivery uses the conversation and the session, not the activeflow status.
- No database or API change. The two services can be deployed in either order.
- Activeflows that are already `running`, and Flows with actions after `ai_talk`, are not changed.

## 5. Documentation

`ai_overview.rst` says the Flow passes `ai_talk` immediately in a conversation. That is not what
the code does. The section is corrected to this rule, including that a later action of an earlier
message's activeflow does not run. The rule is added to `docs/domain.md` of both services.
