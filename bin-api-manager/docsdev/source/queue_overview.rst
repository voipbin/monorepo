.. _queue-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** High -- Queues require coordinating agents, tags, flows, and calls. Set up agents and tags first.
   * **Cost:** No direct charge for queue operations. The calls in the queue are charged like any other call.
   * **Async:** Yes. ``POST /queues`` creates the queue synchronously, but calls entering a queue via the ``queue_join`` flow action are processed asynchronously. Poll ``GET /queues/{id}`` to monitor queue state, or use ``GET /queuecalls`` to track individual call progress.

Call queueing allows calls to be placed on hold without handling the actual inquiries or transferring callers to the desired party. While in the call queue, the caller is played pre-recorded music or messages. Call queues are often used in call centers when there are not enough staff to handle a large number of calls. Call center operators generally receive information about the number of callers in the call queue and the duration of the waiting time. This allows them to respond flexibly to peak demand by deploying extra call center staff.

With the VoIPBin's queueing feature, businesses and call centers can effectively manage inbound calls, provide a smooth waiting experience for callers, and ensure that calls are efficiently distributed to available agents, improving overall customer service and call center performance.


The purpose of call queueing
----------------------------
Call queueing is intended to prevent callers from being turned away in the case of insufficient staff capacity. The purpose of the pre-recorded music or messages is to shorten the subjective waiting time. At the same time, call queues can be used for advertising products or services. As soon as the call can be dealt with, the caller is automatically transferred from the call queue to the member of staff responsible. If customer or contract data has to be requested in several stages, multiple downstream call queues can be used.


How Queue Routing Works
-----------------------
When a call joins a queue, a coordinated process begins to match the caller with an available agent.

**The Queue Journey**

::

    +-------------------------------------------------------------------------+
    |                       Call's Journey Through Queue                      |
    +-------------------------------------------------------------------------+

    1. Call Joins Queue          2. Wait Flow Plays         3. Agent Search
    +-----------------+         +-----------------+        +-----------------+
    |                 |         |  # Hold music   |        |  Check for      |
    |  queue_join     |-------->|  "Please wait"  |------->|  available      |
    |  action         |         |  announcements  |        |  agents         |
    +-----------------+         +-----------------+        +--------+--------+
                                        ^                           |
                                        |       No agent            v
                                        +<------------------+ Agent found?
                                        |                           |
                                        |                           v
                                        |                  +-----------------+
                                        |   Not answered   |  4. Ring agent  |
                                        +<-----------------|  (caller still  |
                                                           |   waiting)      |
                                                           +--------+--------+
                                                                    | answered
                                                                    v
                                                           +-----------------+
                                                           |  5. Caller and  |
                                                           |  agent talking  |
                                                           +-----------------+

**What Happens Step by Step**

1. **Call Joins Queue**: When your flow executes a ``queue_join`` action, a queuecall is created
2. **Bridge Created**: A private bridge is set up for this call
3. **Wait Flow Starts**: The caller hears music and announcements from your configured wait flow
4. **Agent Search Begins**: The system immediately starts looking for available agents
5. **Continuous Checking**: While no agent is found, the system checks again when an agent becomes available and periodically (about every 5 seconds)
6. **Agent Rings**: A matching agent is called. The caller keeps hearing the wait flow
7. **Agent Answers**: The agent joins the conference, then the caller is moved into it
8. **Service Begins**: Both parties are connected and can talk

**If the Agent Does Not Answer**

If the ring ends without an answer (no answer, rejected, or unreachable), the queuecall returns to ``waiting`` and the next agent is called right away. The caller stays in the queue and hears no interruption of the wait flow. The agent who did not answer is not called again, by any queuecall, for 30 seconds.


Queuecall Lifecycle
-------------------
Every call in a queue moves through a series of states:

::

    +--------------------------------------------------------------------------+
    |                      Queuecall State Machine                             |
    +--------------------------------------------------------------------------+

                        +------------+
                        | initiating |
                        +-----+------+
                              |
                              v
                   +------------------+   wait_timeout, kick,
                   |     waiting      |------ caller hangup ------+
                   | (in wait flow)   |                           |
                   +---+----------+---+                           |
          agent called |          ^ agent did not answer          |
                       v          |                               v
                   +---+----------+---+    kick, caller     +------------+
                   |    connecting    |--- hangup, etc. --->|  abandoned |
                   | (agent ringing)  |                     +------------+
                   +--------+---------+
                            | agent answers and caller is connected
                            v
                   +------------------+                     +------------+
                   |     service      |---- call ends ----->|    done    |
                   | (agent on call)  |                     +------------+
                   +------------------+

**State Descriptions**

.. list-table::
   :header-rows: 1

   * - State
     - What's happening
   * - initiating
     - Call just entered the queue. The bridge is being set up.
   * - waiting
     - Caller is hearing wait flow. System is searching for agents.
   * - connecting
     - Agent is being called, for as long as it rings. Caller still in wait flow. Returns to ``waiting`` if the agent does not answer.
   * - kicking
     - Call is being removed (kicked) from the queue.
   * - service
     - Agent and caller are connected. Conversation in progress.
   * - done
     - Call completed successfully. Agent finished helping caller.
   * - abandoned
     - Call ended before completion - caller hung up, timeout, etc.

A queuecall can move between ``waiting`` and ``connecting`` several times, so you can receive ``queuecall_connecting`` and ``queuecall_waiting`` events more than once for one call. If an agent answers but leaves before the caller is connected, or the caller cannot be connected, the queuecall either returns to ``waiting`` or ends as ``abandoned``.



Agent Searching
---------------
While the call is in the queue, the queue looks for an available agent to handle the call. Each queue has a ``tag_ids`` field used as a skill-based filter: only agents that share at least one tag with the queue are eligible, unless the queue has no tags configured at all.

**How Agent Matching Works**

::

    +--------------------------------------------------------------------------+
    |                      Agent Matching Process                              |
    +--------------------------------------------------------------------------+

    Queue Configuration:                    Agent Pool (same customer):
    +------------------------+             +--------------------------------+
    | customer_id: <id>      |             | Agent A - Tags: english, vip   |
    | Tag IDs: english,      |             |   Status: available            |
    |          billing       |             | Agent B - Tags: spanish        |
    |                        |             |   Status: available            |
    +------------------------+             | Agent C - Tags: english        |
              |                            |   Status: busy                 |
              v                            | Agent D - Tags: (none)         |
    +------------------------+             |   Status: available            |
    | Filter agents by:      |             +--------------------------------+
    |  * customer_id         |
    |  * status = available  |
    |  * tag_ids overlaps    |
    |    queue's tag_ids     |
    +------------------------+
              |
              v
    +--------------------------------------------------------------------------+
    | Results:                                                                 |
    |  [x] Agent A - available, shares "english" tag with the queue            |
    |  [ ] Agent B - available, but no tag overlap ("spanish" only), excluded  |
    |  [ ] Agent C - busy, excluded (status filter)                           |
    |  [ ] Agent D - available, but has no tags, excluded (no overlap)        |
    |                                                                          |
    |  -> Agents are tried in the order described in Selection Method         |
    +--------------------------------------------------------------------------+

.. image:: _static/images/queue_overview_agent.png

.. note:: **Queues with no tags apply no tag constraint**

   If a queue's ``tag_ids`` is empty, tag matching is skipped entirely and every available agent belonging to the queue's customer is eligible, regardless of the agent's own tags. This is the default for queues that don't use skill-based routing. Tag filtering only activates once you set ``tag_ids`` on the queue.

**Tag Field**

- ``Queue.tag_ids`` and each agent's ``tag_ids`` are both real, queryable fields, and are consulted at agent-selection time: an agent is only eligible for a queue with non-empty ``tag_ids`` if it shares **at least one** tag with the queue (an overlap/"any of" match, not "all of").
- ``GET /agents?tag_ids=...`` also filters server-side using the same overlap semantics -- only agents whose ``tag_ids`` contain at least one of the given ids are returned.
- Tags narrow the eligible pool; they don't order or rank within it. The order among eligible agents is described in :ref:`Selection Method <queue-overview-selection>`.

.. note:: **AI Implementation Hint**

   To restrict which agents can receive calls from a queue, set the queue's ``tag_ids`` to the required skill(s) and make sure eligible agents carry at least one matching tag. Leaving a queue's ``tag_ids`` empty routes to any available agent of that customer.

**Agent Status**

The agent's status must be "available" to receive queue calls:

::

    Agent Statuses and Queue Eligibility:

    available  [x] Yes - Agent is ready to take calls
    busy       [ ] No  - Agent answered a call and has not set a new status since
    away       [ ] No  - Agent is temporarily away
    offline    [ ] No  - Agent is off work


.. _queue-overview-selection:

**Selection Method**

When multiple agents match, the queue orders them as follows:

1. Agents who did not answer a queue ring within the last 30 seconds are skipped.
2. Agents not yet called for this queuecall come first, in random order (``random`` routing method).
3. Agents already called for this queuecall come next, the one called longest ago first.

An agent who is already being called for another queuecall is passed over, and the next agent in the order is called.

::

    Multiple agents available:
    +------------+   +------------+   +------------+
    |  Agent A   |   |  Agent C   |   |  Agent E   |
    | (not tried)|   | (not tried)|   | (tried)    |
    +------------+   +------------+   +------------+
          |               |               |
          +-------+-------+               |
                  v                       v
         Random order, first   ---->   Then Agent E


Agent Status Transitions
------------------------
Agents move through a lifecycle as they handle queue calls.

**Status Transition Diagram**

::

    +----------+                        +----------+
    |  offline |--- agent sets status ->| available|
    +----------+                        +-----+----+
         ^                                    |
         |                       routed call answered (automatic)
         |                       (agent reserved during dial, status
         |                        stays available until answered)
         |                                    |
         |                                    v
         |                              +----------+
         +--- agent sets status --------|   busy   |
                                        +-----+----+
                                              |
                                    call ends -- status stays "busy";
                                    agent must manually set a new status
                                              |
                                              v
                                        +----------+
                                        | available|
                                        |(if agent |
                                        | sets it) |
                                        +----------+

**Status Behaviors**

.. list-table::
   :header-rows: 1

   * - Transition
     - What happens
   * - agent sets ``available``
     - Agent can receive queue calls. A login does not change the status: the agent calls ``PUT /service_agents/me/status``
   * - call routed
     - Queue calls an available agent; the agent is reserved during dial and its status stays available until the call is answered
   * - agent answers
     - Status becomes busy (automatic)
   * - call ends
     - Status remains busy; the agent (or your application) must call ``PUT /agents/{id}/status`` to set it back to available
   * - agent sets ``offline``
     - Agent is removed from queue matching. Closing the app or letting the token expire does not change the status



Multi-Queue Agent Scenarios
---------------------------
Agent selection is filtered by tag overlap (see :ref:`Agent Searching <queue-overview>`): an available agent is a candidate for a given queue only if the queue has no ``tag_ids`` configured, or the agent shares at least one tag with the queue. An agent with the right tags can still be eligible for several queues at once.

**Single Agent, Multiple Queues**

::

    Agent A (available, tags: english, billing, tech_support)

    +------------------------+     +------------------------+
    | Queue: English Billing |     | Queue: Tech Support    |
    | Tags: english, billing |     | Tags: tech_support     |
    +------------------------+     +------------------------+
              |                              |
              +--------- Agent A ------------+
              |  (eligible for both -- has   |
              |   a matching tag for each)   |
              v                              v
    Agent A can receive calls from EITHER queue

**Priority Handling**

When an agent becomes available, the system checks the queues that the agent can serve one by one, starting with the most recently created queue. The agent is offered to the oldest waiting caller of the first queue that has one. Waiting times are not compared between queues:

::

    Queue C (created last):  no callers waiting
    Queue B:                 1 caller waiting (30 sec)   <-- This caller gets Agent A
    Queue A (created first): 3 callers waiting (oldest: 5 min)

**Tag Strategy for Multi-Queue**

::

    +-------------------------------------------------------------------------+
    |                     Multi-Queue Tag Strategy                            |
    +-------------------------------------------------------------------------+

    Each queue below has one skill tag, for example billing_basic.
    Do not add a shared tag such as english to these queues: one common
    tag is enough for a match, so every english agent would be eligible.

    Tier 1 Agent (handles simple issues):
    Tags: [english, tier1, billing_basic, tech_basic]
         |
         +---> Matches: Basic Billing Queue, Basic Tech Queue

    Tier 2 Agent (handles complex issues):
    Tags: [english, tier2, billing_advanced, tech_advanced]
         |
         +---> Matches: Advanced Billing Queue, Advanced Tech Queue

    Supervisor (handles escalations):
    Tags: [english, supervisor, billing_basic, billing_advanced,
           tech_basic, tech_advanced]
         |
         +---> Matches: ALL queues (can help anywhere)


Flow Execution
---------------
A call placed in the queue will progress through the queue's waiting actions, continuing through pre-defined steps until an available agent is located. These waiting actions may involve playing pre-recorded music, messages, or custom actions, enhancing the caller's experience while awaiting assistance in the queue.

**Wait Flow Structure**

::

    +--------------------------------------------------------------------------+
    |                          Wait Flow Execution                             |
    +--------------------------------------------------------------------------+

    Caller enters queue
           |
           v
    +-----------------------------------------------------------------------+
    |                            Wait Flow Loop                             |
    |                                                                       |
    |    +----------+     +----------+     +----------+     +----------+    |
    |    | "Please  |---->|  # Hold  |---->| "Thank   |---->|  # Hold  |    |
    |    |  hold"   |     |  music   |     | you for  |     |  music   |    |
    |    |  (talk)  |     |  (play)  |     | waiting" |     |  (play)  |    |
    |    +----------+     +----------+     +----------+     +----------+    |
    |         ^                                                    |        |
    |         |                                                    |        |
    |         +----------------------------------------------------+        |
    |                     (loops until an agent answers)                    |
    +-----------------------------------------------------------------------+
           |
           | Agent answers
           v
    +----------------+
    | Wait flow ends |
    | Service begins |
    +----------------+

.. image:: _static/images/queue_overview_flow.png

**Wait Flow Features**

- **Required**: ``wait_flow_id`` must be an existing flow. Without it, a call that enters the queue is hung up
- **Looping**: The wait flow automatically repeats, with a 1 second pause between rounds, until an agent answers, the wait times out, or the call leaves the queue. It keeps playing while an agent rings
- **Custom Actions**: You can use any flow action that makes sense while waiting. Actions that only affect the call itself do not count toward the flow execution limit while in the queue; actions such as messages, emails, outbound calls, webhooks, fetch and AI actions still count, on every round (see :ref:`Execution limits <flow-overview-execution-limits>`)
- **Announcements**: Play fixed messages, such as opening hours or promotions. There is no variable for the position in the queue or the estimated wait time
- **Music**: Play hold music to make the wait feel shorter


Timeout Handling
----------------
Queues have two timeouts. The wait timeout limits how long a caller waits. The service timeout stops the queue service of the flow and does not disconnect the call.

**Wait Timeout**

Controls how long a caller can wait before being removed from the queue:

::

    +--------------------------------------------------------------------------+
    |                          Wait Timeout                                    |
    +--------------------------------------------------------------------------+

    Call joins queue                                     Wait timeout reached
         |                                                     |
         v                                                     v
    -----o-----------------------------------------------------o------------->
         |<--------------- wait_timeout (ms) ----------------->|    Time
         |                                                     |
         | Caller hears wait flow                              | Call leaves queue
         | System searches for agents                          | Status: abandoned
         |                                                     |

- Set via queue's ``wait_timeout`` field (milliseconds)
- 0 means no timeout (wait forever)
- Measured from the moment the call entered the queue. Calling agents who do not answer does not restart it
- Not applied while an agent is ringing: the ring finishes first, so the actual wait can be longer by one ring (for a ``linear`` agent, the whole sequence of its addresses). If the agent answers, the call is served
- When exceeded, the queuecall ends with status "abandoned" and the call continues with the action that follows ``queue_join`` in your flow

Kicking a ``waiting`` or ``connecting`` queuecall (``POST /queuecalls/{id}/kick``) works the same way and takes effect immediately, also while an agent is ringing; the agent's phone stops ringing.

**Service Timeout**

Stops the queue service of the flow some time after the agent is connected. It does not disconnect the call:

::

    +--------------------------------------------------------------------------+
    |                         Service Timeout                                  |
    +--------------------------------------------------------------------------+

    Agent connects                                    Service timeout reached
         |                                                     |
         v                                                     v
    -----o-----------------------------------------------------o------------->
         |<------------- service_timeout (ms) ---------------->|    Time
         |                                                     |
         | Agent and caller talking                            | Call goes on
         | (status: service)                                   | Status: service
         |                                                     |

- Set via queue's ``service_timeout`` field (milliseconds)
- 0 disables it
- When exceeded, the queue service of the flow is stopped. The conversation goes on until a party hangs up, and the queuecall stays in ``service`` until then

.. note:: **AI Implementation Hint**

   Timeout values are in **milliseconds**, not seconds. A 5-minute wait timeout is ``300000``, not ``300``. Setting ``0`` disables the timeout entirely. If callers leave the queue sooner than expected, check that ``wait_timeout`` is not set in seconds by mistake.

**Timeout Scenarios**

::

    Scenario 1: Caller waits too long
    +----------+                                        +-----------+
    | waiting  |----- wait_timeout exceeded ----------->| abandoned |
    +----------+                                        +-----------+

    Scenario 2: Caller hangs up while waiting
    +----------+                                        +-----------+
    | waiting  |----- caller hangup ------------------->| abandoned |
    +----------+                                        +-----------+

    Scenario 3: Successful call, normal end
    +----------+   +-----------+   +---------+         +------+
    | waiting  |-->| connecting|-->| service |--hangup>| done |
    +----------+   +-----------+   +---------+         +------+

    Scenario 4: Agent does not answer
    +----------+   +-----------+                       +----------+
    | waiting  |-->| connecting|--- not answered ----->| waiting  |
    +----------+   +-----------+                       +----------+

A queuecall is ``service`` only after the agent answered and the caller was moved to the conference with the agent. If
the caller hangs up, or the queuecall is kicked, while an agent is ringing, the queuecall ends as ``abandoned`` and the
agent's phones normally stop ringing.


Queue Metrics and Tracking
--------------------------
Queues track detailed metrics for reporting and analysis:

**Per-Queue Statistics**

::

    +--------------------------------------------------------------------------+
    |                        Queue Statistics                                  |
    +--------------------------------------------------------------------------+

    Queue: "Customer Support"
    .. list-table::

       * - total_incoming_count
         - 1,234 calls entered this queue
       * - total_serviced_count
         - 1,100 calls reached an agent
       * - total_abandoned_count
         - 134 calls abandoned (11% abandon r


**Per-Queuecall Metrics**

Each call in the queue tracks:

::

    Queuecall: "abc-123-def"
    .. list-table::

       * - duration_waiting
         - 45,000 ms (45 seconds in wait flow
       * - duration_service
         - 180,000 ms (3 minutes with agent)
       * - tm_create
         - 2024-01-15T10:30:00Z (entered queue
       * - tm_service
         - 2024-01-15T10:30:45Z (agent connect
       * - tm_update
         - 2024-01-15T10:33:45Z (last update)


**Calculating Service Levels**

You can calculate key performance indicators from these metrics:

::

    Service Level     = (total_serviced_count / total_incoming_count) × 100
                      = (1100 / 1234) × 100 = 89.1%

    Abandonment Rate  = (total_abandoned_count / total_incoming_count) × 100
                      = (134 / 1234) × 100 = 10.9%

    Average Wait Time = Sum of all duration_waiting / total_incoming_count


When No Agents Are Available
----------------------------
If no agents match or all matching agents are busy, the caller waits:

::

    +--------------------------------------------------------------------------+
    |                    No Agents Available Scenario                          |
    +--------------------------------------------------------------------------+

    10:00:00 - Call joins queue, no agents available
         |
         v
    +-------------------------------------------------------------------------+
    | The queue keeps checking:                                               |
    |                                                                         |
    | 10:00:05 - Check agents... none available                               |
    | 10:00:10 - Check agents... none available                               |
    | 10:00:12 - Agent A becomes available and is called right away           |
    |                                                                         |
    | Caller hears wait flow the entire time                                  |
    +-------------------------------------------------------------------------+
         |
         v
    10:00:15 - Agent A answers and is connected

**Retry Behavior**

- The queue checks when an agent becomes available, after an unanswered ring, and about every 5 seconds
- Caller continuously hears the wait flow
- This continues until wait_timeout (if configured) or an agent answers
- An agent who did not answer is called again after 30 seconds at the earliest. With a single agent, the next ring happens at a check after those 30 seconds


Conference Bridge Architecture
------------------------------
Each queuecall gets its own private conference bridge:

::

    +--------------------------------------------------------------------------+
    |                      Conference Bridge Model                             |
    +--------------------------------------------------------------------------+

    Queuecall for Caller A                    Queuecall for Caller B
    +-------------------------+              +-------------------------+
    | Conference Bridge #1    |              | Conference Bridge #2    |
    | +---------+ +---------+ |              | +---------+ +---------+ |
    | | Caller  | |  Agent  | |              | | Caller  | |  Agent  | |
    | |   A     | |   1     | |              | |   B     | |   2     | |
    | +---------+ +---------+ |              | +---------+ +---------+ |
    +-------------------------+              +-------------------------+

**Why This Design?**

- Each call is isolated in its own bridge
- Caller hears the wait flow outside the bridge
- The agent joins the bridge when answering, then the caller is moved into it
- Clean separation - no cross-talk between calls


Common Queue Scenarios
----------------------

**Scenario 1: Quick Answer**

::

    Caller dials -> Enters queue -> Agent available -> Connected in 2 seconds
                                                    |
                                                    v
                                            duration_waiting: 2000ms
                                            status: done

**Scenario 2: Wait Then Connect**

::

    Caller dials -> Enters queue -> No agents -> Waits 45 seconds -> Agent available
                                     |                                  |
                                     v                                  v
                              # Hold music plays              Connected!
                              Announcements                   duration_waiting: 45000ms

**Scenario 3: Caller Abandons**

::

    Caller dials -> Enters queue -> Waits 2 minutes -> Caller hangs up
                                     |                      |
                                     v                      v
                              # Hold music plays      status: abandoned
                                                      duration_waiting: 120000ms

**Scenario 4: Wait Timeout**

::

    Caller dials -> Enters queue -> Waits 5 minutes -> wait_timeout exceeded
                                     |                      |
                                     v                      v
                              # Hold music plays      Kicked from queue
                                                      status: abandoned


Best Practices
--------------

**1. Configure Appropriate Timeouts**

::

    wait_timeout: 300000    (5 minutes - reasonable for customer service)
    service_timeout: 0      (disabled)

**2. Design Engaging Wait Flows**

- Mix music with periodic announcements
- Play fixed messages only. There is no variable for the position in the queue
- Offer callback options for long waits
- Keep announcements concise

**3. Tag Agents Thoughtfully**

::

    Good tag structure:
    +-----------------------------------------+
    | Language tags: english, spanish, french |
    | Skill tags: billing, tech_support, sales|
    | Tier tags: tier1, tier2, supervisor     |
    +-----------------------------------------+

**4. Monitor Key Metrics**

- Track abandonment rates - high rates indicate understaffing or long waits
- Monitor average wait times - aim for your service level target
- Review service durations - identify training opportunities


Related Documentation
---------------------
Queues integrate with many VoIPBin features. Use these links for detailed information:

**Queue Conference Bridge**

Each queuecall uses a private bridge to connect caller and agent. It is not a conference resource: it has no conference ID, and ``GET /conferences`` does not return it.

::

    Queuecall                         Private bridge
    +-------------+                   +---------------+
    |  service    |--uses------------>| progressing   |
    |             |                   | (caller +     |
    |             |                   |  agent)       |
    +-------------+                   +---------------+

See :ref:`Conference Overview <conference-overview>` for conferences that you create yourself.

**Recording Queue Calls**

Record conversations between callers and agents for quality assurance.

::

    Queuecall                         Recording
    +-------------+                   +------------+
    |  service    |--recording_start->| recording  |
    | (call obj)  |                   |            |
    |             |<--recording_id----| ended      |
    +-------------+                   +------------+

See :ref:`Recording Overview <recording-overview>` for recording lifecycle and storage.

**Transcribing Queue Calls**

Convert agent-caller conversations to text in real-time.

::

    Queuecall                         Transcription
    +-------------+                   +---------------+
    |  service    |--transcribe_start>| transcribing  |
    | (call obj)  |                   |               |
    |             |<--transcript events| (streaming)  |
    +-------------+                   +---------------+

See :ref:`Transcribe Overview <transcribe-overview>` for transcript delivery and language support.

**Queue Flow Actions**

Use flow actions to place calls in queues and control queue behavior.

::

    Flow Action                       Queue
    +-------------+                   +---------------+
    | queue_join  |--places call in-->| waiting       |
    |             |                   |               |
    |             |<--continues when--| service/done  |
    +-------------+   call exits      +---------------+

See :ref:`Flow Actions <flow-struct-action-queue_join>` for queue-related flow actions.

**Agent Management**

Which queues an agent can serve is gated by tag overlap: an available agent belonging to a queue's customer is eligible for a given queue if the queue has no ``tag_ids`` configured, or if the agent shares at least one tag with the queue's ``tag_ids`` (see :ref:`Agent Searching <queue-overview>`).

::

    Agent (available, customer X, tags: english)   Queues (customer X)
    +-------------------------+                    +----------------------+
    | status: available       |----eligible-------->| Queue A (no tags)   |
    | tags: english           |                     +----------------------+
    +-------------------------+----eligible-------->| Queue B (english)   |
                               |                     +----------------------+
                               +---not eligible----->| Queue C (spanish)   |
                                                     +----------------------+

See :ref:`Agent Overview <agent-overview>` for agent configuration and status management.

**Call Integration**

Queue calls are built on top of the Call API - each queuecall references a call.

::

    Queuecall                         Call
    +-------------+                   +---------------+
    |  call_id:   |--references------>| progressing   |
    |  "abc-123"  |                   | (the actual   |
    |             |                   |  call object) |
    +-------------+                   +---------------+

See :ref:`Call Overview <call-overview>` for call lifecycle and states.
