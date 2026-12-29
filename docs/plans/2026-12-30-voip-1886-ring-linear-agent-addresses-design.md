# Ring the addresses of a linear agent in order (design)

## Problem

An agent with `ring_method: linear` and two or more addresses rings all of them at once when the agent is the first
destination. `groupcallhandler.startWithDestination` creates one child per address and starts them together. Only the
later steps of a linear groupcall dial the addresses in order, and those lose the owner of extension calls. The caller
of a connect waits 60 seconds at most, so a second phone could not ring even if the order were right.

## Decisions

### 1. First dial
For a destination of type `agent` whose ring method is linear and which has two or more addresses,
`startWithDestination` creates one child groupcall with all the addresses and `ring_method: linear`, instead of one child
per address. The groupcall of the agent keeps its owner, destination, ring method and push ring. An agent with one
address, a ringall agent and an extension destination are unchanged. The child is created over the same RPC as the other
chained groupcalls, and receives the same variables, anonymous option and dial timeout.

At most `groupcall.MaxLinearAddresses` (10) addresses are rung for a linear agent. This bounds how long one agent
can ring, and so the wait of the caller.

### 2. Owner
- A linear groupcall whose master groupcall is the groupcall of one agent (one destination of type `agent`, owned by an
  agent) takes that owner. Its `tel` and `sip` calls inherit it, as they do today under the agent's groupcall.
- A later step of a linear groupcall whose destination is an extension passes the extension destination, not its SIP
  contacts, to the child groupcall (both with and without push). The child resolves the contacts itself and owns its
  calls like the first step does. An extension without a registered contact is still skipped (or rings by push only).

### 3. Interpretation of `tel` and `sip` calls (bin-api-manager)
The call of a `tel` or `sip` address now belongs to the linear child, whose destinations are not only agents and
extensions. The check accepts such a groupcall only when all of these hold: it is linear and owned by the requesting
agent; its master groupcall is not deleted, belongs to the same customer, is owned by the agent, has exactly the
destination `agent:<that agent>` and lists the groupcall as its child. Only the platform creates chained groupcalls, so
the trust is the same as today: a number which the agent registered counts only when it was dialed for that agent.

### 4. Wait of the caller
- When the legs of a connect are recorded, each groupcall with an `agent` destination is looked up. For a linear agent
  with two or more addresses the ring total is `min(addresses, 10) * ring seconds` (the dial timeout of the request, else
  60). The wait of the connect is the largest ring total plus 30 seconds, and it applies only when above 60.
- It is stored in the cache under the confbridge and the master call, after the connect record was written. When the
  master call joins that confbridge, the join channel dials with this timeout. Every other join, and every failure to
  compute, store or read the value, keeps 60 seconds. The queue is unchanged.
- The top level destinations ring in parallel, so the largest total is enough. Skipped addresses only shorten the
  ringing; the connect judgement releases the caller as soon as nothing can answer.

### 5. No next phone after another destination answered
Before a linear groupcall with a master call dials its next destination, it asks the connect handler whether any leg of
the flow of the connect has answered. If so, the groupcall ends. A flow without a connect record (POST /calls with
several destinations, the queue, transfer) is not affected. A failed lookup dials as before.

### 6. Create API
`POST /agents` accepts `linear`. Unknown values still return `INVALID_RING_METHOD`. The update rules are unchanged.

### 7. Queue caller who leaves before an answer (bin-queue-manager)
The queue dials the agent groupcall and then moves the caller into the queue confbridge. The queuecall becomes
`service` when the caller joins it, not when an agent answers. When the caller leaves it before an agent answers (the
60 second wait ends while the call stays up, or the caller hangs up), the queuecall ends as `done`.
The call-manager stops a linear sequence only when the caller's call ends, so with decision 1 the remaining phones,
`tel` numbers included, would be dialed with no caller while the flow goes on. `UpdateStatusDone` therefore sends
`hangup_others` for the agent groupcall. This existing request ends a groupcall without an answer as a whole (push ring,
chained groupcalls, calls, and no further dial), and keeps the answered call of an answered one.

- Every path to `done` is covered: the leave event, and the forced kick of the health check or of a deleted customer.
- Only the winner of the `service` to `done` transition sends it, right after it reads the queuecall and before it
  removes the queuecall from the queue, whose failure returns early. An empty groupcall id is skipped. A failure is
  logged and the rest of the cleanup runs.
- It applies to every ring method: a ringall phone which still rang after the caller left now stops too.
- If `done` is handled before the answer is recorded, the agent who has just answered is hung up too. The caller has
  left and the confbridge is deleted, so that call had nobody to talk to.
- `kick` and `service_timeout` only stop the flow of a serviced queuecall. They do not move the caller, so the phones
  ring until the caller really leaves. Unchanged.

No database schema change, no new setting, no new public field or value.

## Known limits
- Only the first phone receives the variables of the request. The groupcall does not persist variables.
- Queue (a deliberate trade-off of this change). The queue dials the same agent groupcall (connect=false), so a linear
  agent's phones now ring in order there too, while the queue caller still waits 60 seconds. Today every phone rings at
  once and any of them can answer within that time. After this change, if the first phone rings unanswered for the whole
  60 seconds, the caller leaves the queue confbridge and the ringing stops (decision 7). So a queue effectively reaches
  only the first phone of a linear agent, unless that phone is unregistered or rejects quickly. Moving the queue caller
  only after an answer is a separate change, which is not part of this one. Agents who need every phone in a queue can
  use `ringall`.
- A queue caller who leaves may still leave phones ringing, without a retry, when: the queuecall cannot be read after it
  became `done`, or the `hangup_others` request fails; the queuecall stays `service` because the leave event is lost or
  cannot be processed (the queue health check ends it only once the caller's call has ended or cannot be read); the join
  event was never processed and the queuecall stays `connecting` (the reconcile rollback hangs the groupcall up, later).
  Events are handled concurrently, so a caller who leaves right after joining can have the leave handled first, and a
  caller who enters a queue again at once can have the old leave matched to the new queuecall. The old queuecall then
  stays `service` or `connecting` as above.
- A caller who leaves before the chained groupcalls or calls exist (right after the dial) may leave them ringing for
  one dial timeout. A chained linear groupcall under an ended one dials no further address.
- Between the record of the next dial and the creation of its call, a hangup of the groupcall can miss that call, which
  then rings.
- An agent who answers and hangs up before joining the confbridge keeps the caller until the wait ends.
- A linear agent which is a later step of another linear groupcall, dialed without push, has no single-agent master:
  its `tel`/`sip` calls stay refused for interpretation, as today. Extension calls are owned and accepted.
- Route retries of a `tel` address, a failed dial record or lookup, or an old instance during a deploy can make the
  wait of a connect end before the sequence does.
- The Talk app rings by push at the same time as the first phone, and can ring again for a phone which starts after the
  push ring record expired (150 seconds).
- A carrier or device may stop an unanswered call before the extended wait ends. Not measured. The platform SIP proxies
  forward statelessly (`forward()`, `send_data()`, no `t_relay`), so they add no INVITE timer of their own.
- A connect which mixes a linear agent with other destinations checks for an answer only before the next dial. A phone
  already ringing keeps ringing, as today.

## Rolling update
Old and new instances share the queues. An old instance dials a new child linearly. An old instance which dials a later
step drops the owner as today, and one which handles the join keeps 60 seconds. It ignores the new cache key. An old
bin-api-manager refuses interpretation of `tel`/`sip` calls of a linear agent until updated. The `hangup_others`
request which bin-queue-manager now sends exists in bin-call-manager on main already, so bin-queue-manager may be
deployed first. No deploy order is required; until bin-queue-manager is updated (or if it alone is reverted), a caller
who leaves a queue can still have a linear agent's next phones dialed. Reverting is otherwise safe.

## Visible differences
The groupcall of a linear agent has one chained groupcall (and one per extension step) instead of calls and groupcalls
directly under it. They appear in groupcall lists and events.
