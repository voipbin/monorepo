.. _flow-execution-internals:

Flow Execution Internals
========================

This section provides deep technical details about how VoIPBin's flow engine executes actions internally, including the interaction between services and the state machine that drives flow execution.

.. note:: **AI Implementation Hint**

   This section describes internal architecture and is primarily useful for understanding how the system works, not for building flows. Key takeaways for API consumers: (1) After an action the engine continues to the next action, waits for the call, pauses, or ends the flow. (2) Variables are kept in a cache, separate from the activeflow record, and resolved via ``${...}`` pattern substitution right before each action runs. An undefined variable becomes an empty string. (3) The cursor of an activeflow is moved under a lock, one request at a time.

Flow Manager Architecture
-------------------------

The flow-manager service is responsible for executing all flow logic:

.. code::

    Flow Manager Internal Architecture:

    +------------------------------------------------------------------+
    |                        bin-flow-manager                          |
    +------------------------------------------------------------------+
    |                                                                  |
    |  +------------------+    +------------------+    +-------------+ |
    |  | Listen Handler   |    | Flow Handler     |    | Action      | |
    |  | (RabbitMQ RPC)   |--->| (Orchestrator)   |--->| Executors   | |
    |  +------------------+    +------------------+    +-------------+ |
    |           |                      |                     |         |
    |           v                      v                     v         |
    |  +------------------+    +------------------+    +-------------+ |
    |  | Request Router   |    | Activeflow       |    | External    | |
    |  | (message types)  |    | State Machine    |    | Services    | |
    |  +------------------+    +------------------+    +-------------+ |
    |                                  |                               |
    +----------------------------------+-------------------------------+
                                       |
                                       v
    +------------------------------------------------------------------+
    |                    Storage                                       |
    |  +------------------+    +------------------+    +-------------+ |
    |  | activeflows      |    | flows            |    | variables   | |
    |  | (database)       |    | (database)       |    | (cache)     | |
    |  +------------------+    +------------------+    +-------------+ |
    +------------------------------------------------------------------+


Activeflow Lifecycle
--------------------

When a flow executes, an "activeflow" instance is created to track its state:

.. code::

    Activeflow State Transitions:

    +-----------+                      +-----------+
    | running   |--------------------->| ended     |
    +-----------+                      +-----------+

    The status is running from the creation until the flow ends. It stays
    running while an action waits or is blocked. An action error also ends
    the flow. There is no separate error status.


    Activeflow Database Record:
    +------------------------------------------------------------------+
    | id: uuid                    | Unique activeflow identifier       |
    | flow_id: uuid               | Reference to flow definition       |
    | customer_id: uuid           | Owner of this execution            |
    | reference_type: string      | "call", "conversation", "api", ... |
    | reference_id: uuid          | Associated call/conversation ID    |
    | status: string              | "running" or "ended"               |
    | stack_map: json             | Actions of main and nested flows   |
    | current_stack_id: uuid      | Stack of the current action        |
    | current_action: json        | Cursor position in flow            |
    | forward_action_id: uuid     | Next action, if already decided    |
    | on_complete_flow_id: uuid   | Flow to start after the end        |
    | execute_count: int          | Safety counter                     |
    | executed_actions: json      | Actions that have run              |
    +------------------------------------------------------------------+


Execution Loop Detail
---------------------

The core execution loop processes actions one at a time:

.. code::

    Flow Execution Loop:

    +------------------------------------------------------------------+
    |                     Execution Engine                             |
    +------------------------------------------------------------------+

    1. Get Next Action
    +-----------------+
    | Load activeflow |
    | with a lock     |
    +--------+--------+
             |
             v
    +------------------+
    | Take the forward |
    | action, or the   |
    | one after the    |
    | current action   |
    +--------+---------+
             |
             v
    2. Execute Action
    +------------------+     +-----------------------------------+
    | Run the action   |---->| flow-manager runs:                |
    |                  |     | - branch, goto, connect, ...      |
    +------------------+     | call-manager runs:                |
                             | - answer, talk, play, hangup, ... |
                             +-----------------------------------+
             |
             v
    3. Process Result
    +------------------+
    | Execution Result |
    +--------+---------+
             |
             +------------------+------------------+
             |                  |                  |
             v                  v                  v
    +-------------+    +---------------+    +-------------+
    | result_next |    | result_wait   |    | result_done |
    | (continue)  |    | (async event) |    | (flow ends) |
    +------+------+    +-------+-------+    +------+------+
           |                   |                   |
           v                   v                   v
    Move cursor to      Keep cursor,         Mark activeflow
    next action         wait for event       as ended


Action Execution Results
------------------------

Each action executor returns one of these result types:

.. code::

    Action Result Types:

    +------------------------------------------------------------------+
    |                         result_next                              |
    +------------------------------------------------------------------+
    | Meaning: Action completed, move to next action immediately       |
    | Used by: goto, branch, variable_set, condition_*, answer         |
    |                                                                  |
    | Flow continues without waiting:                                  |
    | +-------+     +-------+     +-------+                           |
    | | goto  |---->| talk  |---->| next  |                           |
    | +-------+     +-------+     +-------+                           |
    |     ^                                                            |
    |     |                                                            |
    |  result_next                                                     |
    +------------------------------------------------------------------+

    +------------------------------------------------------------------+
    |                         result_wait                              |
    +------------------------------------------------------------------+
    | Meaning: Action started async operation, wait for completion     |
    | Used by: talk, play, digits_receive, connect, queue_join         |
    |                                                                  |
    | Execution pauses, waiting for event:                             |
    | +-------+     +-----------------+     +-------+                  |
    | | talk  |---->| (waiting...)    |---->| next  |                  |
    | +-------+     | TTS playing     |     +-------+                  |
    |               +-----------------+                                |
    |                       ^                                          |
    |                       |                                          |
    |               Media complete event                               |
    +------------------------------------------------------------------+

    +------------------------------------------------------------------+
    |                         result_block                             |
    +------------------------------------------------------------------+
    | Meaning: Flow is blocked until VoIPBin resumes it                |
    | Used by: block                                                   |
    |                                                                  |
    | Execution stops until VoIPBin continues the flow:                |
    | +-------+     +-------------------+     +-------+                |
    | | block |---->| BLOCKED           |---->| next  |                |
    | +-------+     | (waiting)         |     +-------+                |
    |               +-------------------+                              |
    |                       ^                                          |
    |                       |                                          |
    |           The service that runs the action continues the flow    |
    +------------------------------------------------------------------+

    +------------------------------------------------------------------+
    |                         result_done                              |
    +------------------------------------------------------------------+
    | Meaning: Flow execution is complete                              |
    | Used by: stop, hangup (when call ends), end of actions           |
    |                                                                  |
    | Flow terminates:                                                 |
    | +-------+     +-------+                                          |
    | | stop  |---->| END   |                                          |
    | +-------+     +-------+                                          |
    +------------------------------------------------------------------+


Inter-Service Communication During Execution
--------------------------------------------

For a call, call-manager drives the flow. It asks flow-manager for the next action, runs it, and asks again when the action is complete:

.. code::

    Talk Action Execution Flow:

    flow-manager          call-manager         asterisk-proxy        Asterisk
         |                     |                     |                   |
         |<-(RPC)--------------|                     |                   |
         | Next action?        |                     |                   |
         |                     |                     |                   |
         |--(Response)-------->|                     |                   |
         | talk                |                     |                   |
         |                     | Generate TTS        |                   |
         |                     |                     |                   |
         |                     |--(RPC)------------->|                   |
         |                     | Play request        |                   |
         |                     |                     |                   |
         |                     |                     |--(ARI)----------->|
         |                     |                     | Play media        |
         |                     |                     |                   |
         |                     |                     |<-(Event)----------|
         |                     |                     | PlaybackFinished  |
         |                     |                     |                   |
         |                     |<-(Event)------------|                   |
         |                     | PlaybackFinished    |                   |
         |                     |                     |                   |
         |<-(RPC)--------------|                     |                   |
         | Next action?        |                     |                   |


.. code::

    Connect Action Execution Flow:

    flow-manager          call-manager         asterisk-proxy        Asterisk
         |                     |                     |                   |
         | connect is the      |                     |                   |
         | next action         |                     |                   |
         |                     |                     |                   |
         |--(RPC)------------->|                     |                   |
         | Create a bridge and |                     |                   |
         | outbound calls      |--(RPC)------------->|                   |
         |                     | Create channel      |                   |
         |                     |                     |--(ARI)----------->|
         |                     |                     | channels/create   |
         |                     |                     |                   |
         |--(Response)-------->|                     |                   |
         | Join the bridge     |                     |                   |
         |                     | The caller waits    |                   |
         |                     | in the bridge       |                   |
         |                     |                     |                   |
         |                     |                     |<-(Event)----------|
         |                     |<-(Event)------------| Channel is up     |
         |                     |                     |                   |
         |                     | The answered call   |                   |
         |                     | joins the bridge    |                   |
         |                     |                     |                   |
         |                     | The caller leaves   |                   |
         |                     | the bridge          |                   |
         |                     |                     |                   |
         |<-(RPC)--------------|                     |                   |
         | Next action?        |                     |                   |


Variable System Internals
-------------------------

Variables are stored in a cache, keyed by the activeflow ID, and resolved during flow execution:

.. code::

    Variable Storage Architecture:

    +------------------------------------------------------------------+
    |                     Activeflow Variables                         |
    +------------------------------------------------------------------+
    |                                                                  |
    | Storage: cache entry of the activeflow                           |
    |                                                                  |
    | {                                                                |
    |   "voipbin.activeflow.id": "abc-123",                           |
    |   "voipbin.activeflow.reference_id": "call-456",                |
    |   "voipbin.call.id": "call-456",                                |
    |   "voipbin.call.source.target": "+15551234567",                 |
    |   "voipbin.call.destination.target": "+15559876543",            |
    |   "voipbin.call.digits": "123",                                 |
    |   "voipbin.recording.id": "rec-789",                            |
    |   "customer.tier": "premium",                 <- custom          |
    |   "order.id": "ORD-12345"                     <- custom          |
    | }                                                                |
    |                                                                  |
    +------------------------------------------------------------------+


.. code::

    Variable Resolution Process:

    Input: "Hello ${customer.name}, your order ${order.id} is ready"

    +------------------------------------------------------------------+
    |                     Variable Resolver                            |
    +------------------------------------------------------------------+

    Step 1: Find all ${...} patterns
    +------------------+
    | Pattern scanner  |---> ["${customer.name}", "${order.id}"]
    +------------------+

    Step 2: Look up each variable
    +------------------+     +------------------+
    | customer.name    |---->| activeflow.vars  |---> "John Smith"
    +------------------+     +------------------+

    +------------------+     +------------------+
    | order.id         |---->| activeflow.vars  |---> "ORD-12345"
    +------------------+     +------------------+

    Step 3: Substitute values
    +------------------------------------------------------------------+
    | Output: "Hello John Smith, your order ORD-12345 is ready"        |
    +------------------------------------------------------------------+


    Variable Set Timing:

    +------------------------------------------------------------------+
    | When Variables Are Set                                           |
    +------------------------------------------------------------------+
    |                                                                  |
    | At activeflow creation:                                          |
    |   - voipbin.activeflow.id                                        |
    |   - voipbin.activeflow.reference_id                              |
    |   - voipbin.activeflow.reference_type                            |
    |   - voipbin.activeflow.reference_activeflow_id                   |
    |   - voipbin.activeflow.flow_id                                   |
    |   - voipbin.activeflow.complete_count                            |
    |                                                                  |
    | When call starts:                                                |
    |   - voipbin.call.id                                              |
    |   - voipbin.call.source.target                                   |
    |   - voipbin.call.destination.target                              |
    |   - voipbin.call.direction                                       |
    |                                                                  |
    | When the caller presses a key (emptied by branch after reading): |
    |   - voipbin.call.digits                                          |
    |                                                                  |
    | After recording_start action:                                    |
    |   - voipbin.recording.id                                         |
    |                                                                  |
    | After transcribe starts:                                         |
    |   - voipbin.transcribe.id                                        |
    |                                                                  |
    | By variable_set action:                                          |
    |   - Any custom variable                                          |
    +------------------------------------------------------------------+


Flow Forking and Stack Management
---------------------------------

Nested flows use a stack-based execution model:

.. code::

    Flow Fork Mechanism:

    Main Flow (stack depth 0)
    +------------------------------------------------------------------+
    | action 1: answer                                                 |
    | action 2: talk "Welcome"                                         |
    | action 3: queue_join  ----+                                      |
    | action 4: talk "Goodbye"  |                                      |
    +---------------------------|--------------------------------------+
                                |
                                | Fork creates new stack frame
                                v
    Forked Flow (stack depth 1) - Wait Flow
    +------------------------------------------------------------------+
    | action 1: talk "Please hold..."                                  |
    | action 2: play music.mp3                                         |
    | (repeats automatically, with a 1 second pause between rounds)    |
    +------------------------------------------------------------------+
                                |
                                | When queue_join completes
                                | (agent call ends, wait timeout, or kick)
                                v
    Returns to Main Flow
    +------------------------------------------------------------------+
    | action 4: talk "Goodbye"  <-- continues here                     |
    +------------------------------------------------------------------+


.. code::

    Stack Frame Storage:

    A nested flow does not create another activeflow. Its actions are added
    to the stack_map of the same activeflow:

    +------------------------------------------------------------------+
    | Activeflow                                                       |
    +------------------------------------------------------------------+
    | id: "main-af-123"                                                |
    | status: "running"                                                |
    | current_stack_id: "wait-flow-stack"                              |
    | current_action: "play-music-action"                              |
    | stack_map:                                                       |
    |   main stack:       actions of the main flow                     |
    |   queue_join stack: return to the queue_join action of main      |
    |   wait-flow-stack:  return to the queue_join stack               |
    +------------------------------------------------------------------+


Event-Driven Execution
----------------------

Many actions wait for external events to continue. For a call, call-manager handles the event and then asks flow-manager for the next action:

.. code::

    Event Types and Sources:

    +------------------------------------------------------------------+
    |                     Event Processing                             |
    +------------------------------------------------------------------+

    Media Events:
    +----------------------+------------------------------------------+
    | Event                | Effect                                   |
    +----------------------+------------------------------------------+
    | Playback finished    | talk/play action completion              |
    | DTMF received        | digits_receive completion                |
    | Action timeout       | digits_receive/sleep completion          |
    +----------------------+------------------------------------------+

    Call Events:
    +----------------------+------------------------------------------+
    | Event                | Effect                                   |
    +----------------------+------------------------------------------+
    | Call answered        | Flow start of an outgoing call           |
    | Bridge left          | connect, conference_join, queue_join and |
    |                      | ai_talk completion                       |
    | Call hangup          | Flow termination                         |
    +----------------------+------------------------------------------+

    Queue Events (from queue-manager):
    +----------------------+------------------------------------------+
    | Event                | Effect on the flow                       |
    +----------------------+------------------------------------------+
    | Agent answers        | Caller is moved from the wait flow into  |
    |                      | the queue's conference bridge            |
    | Wait timeout or kick | queue_join ends, flow continues with the |
    |                      | next action                              |
    +----------------------+------------------------------------------+

    AI Events (flows without a call):
    +----------------------+------------------------------------------+
    | Event                | Effect                                   |
    +----------------------+------------------------------------------+
    | AI session ends      | ai_talk/ai_task completion               |
    +----------------------+------------------------------------------+


.. code::

    Event Routing to Activeflow:

    +------------------------------------------------------------------+
    |                     Event Router                                 |
    +------------------------------------------------------------------+

    1. Event arrives at call-manager
    +------------------+
    | Channel event    |
    | (playback done,  |
    |  DTMF, hangup)   |
    +--------+---------+
             |
             v
    2. Look up the call of the channel
    +------------------+
    | The call has the |
    | activeflow id    |
    | and the current  |
    | action           |
    +--------+---------+
             |
             v
    3. Ask flow-manager for the next action
    +------------------+
    | Move the cursor, |
    | return the next  |
    | action           |
    +------------------+


Safety Mechanisms
-----------------

VoIPBin includes safeguards to prevent runaway flows:

.. code::

    Execution Limits:

    +------------------------------------------------------------------+
    |                     Safety Counters                              |
    +------------------------------------------------------------------+

    Per-Cycle Iteration Limit:
    +------------------------------------------+
    | Max iterations: 1000                     |
    | Counted: Each action in one cycle        |
    | Reset: When flow waits for async event   |
    +------------------------------------------+

    Example:
    +-------+  +-------+  +-------+     +-------+
    | goto  |->| talk  |->| goto  |...->| STOP  |
    +-------+  +-------+  +-------+     +-------+
       1          2          3    ...    over 100
                              (total limit is reached first)

    Total Execution Limit:
    +------------------------------------------+
    | Max total executions: 100                |
    | Counted: Each action the activeflow runs |
    | Never reset during activeflow lifetime   |
    | Queue wait: call-only actions not counted|
    +------------------------------------------+

    Example:
    A menu loop of goto, talk and digits_receive hits this limit after about 33 rounds

    While a call waits in a queue, actions of the wait flow that have no
    effect outside the call (talk, play, sleep, goto, and so on) are not
    counted. See the Execution limits section of the Flow overview.

    On-Complete Chain Limit:
    +------------------------------------------+
    | Max chain depth: 5                       |
    | Counted: on_complete and on_end flows    |
    +------------------------------------------+

    Flow A -> Flow B -> Flow C -> Flow D -> Flow E -> STOP
      0         1         2         3         4        5(blocked)


.. code::

    Loop Detection:

    Goto Loop Counter:
    +------------------------------------------------------------------+
    | The goto action has a built-in loop_count parameter              |
    |                                                                  |
    | {                                                                |
    |   "type": "goto",                                                |
    |   "option": {                                                    |
    |     "target_id": "<action-uuid>",                                |
    |     "loop_count": 3   <- Maximum times to execute this goto     |
    |   }                                                              |
    | }                                                                |
    |                                                                  |
    | Execution:                                                       |
    | Loop 1: goto -> action-123                                       |
    | Loop 2: goto -> action-123                                       |
    | Loop 3: goto -> action-123                                       |
    | Loop 4: goto SKIPPED -> continue to next action                  |
    +------------------------------------------------------------------+


Concurrent Execution Handling
-----------------------------

Multiple events can arrive for the same activeflow:

.. code::

    Concurrency Control:

    +------------------------------------------------------------------+
    |                     Execution Locking                            |
    +------------------------------------------------------------------+

    Problem: Two events arrive simultaneously
    +-------------+                    +-------------+
    | Event A:    |                    | Event B:    |
    | DTMF "1"    |                    | Timeout     |
    +------+------+                    +------+------+
           |                                  |
           v                                  v
    +------------------------------------------------------------------+
    |           Both try to resume activeflow                          |
    +------------------------------------------------------------------+

    Solution: One cursor move at a time
    +------------------------------------------------------------------+
    | 1. The call accepts one next-action request at a time            |
    | 2. flow-manager takes the lock of the activeflow                 |
    | 3. Check the status and the current action id                    |
    | 4. Move the cursor to the next action                            |
    | 5. Release the lock                                              |
    +------------------------------------------------------------------+

    Result:
    - Event A wins (arrives first)
    - Event B is a timeout of an action that is no longer current
    - Event B is ignored


RabbitMQ Message Patterns
-------------------------

Flow-manager uses specific message patterns:

.. code::

    Queue Names:

    +------------------------------------------------------------------+
    | bin-manager.flow-manager.request                                 |
    | - Incoming RPC requests (create activeflow, execute, stop)       |
    +------------------------------------------------------------------+
    | bin-manager.flow-manager.subscribe                               |
    | - Events from other services (customer deleted)                  |
    +------------------------------------------------------------------+


    Request Message Format:
    +------------------------------------------------------------------+
    | {                                                                |
    |   "uri": "/v1/activeflows",                                      |
    |   "method": "POST",                                              |
    |   "data": {                                                      |
    |     "customer_id": "customer-123",                               |
    |     "flow_id": "flow-123",                                       |
    |     "reference_type": "call",                                    |
    |     "reference_id": "call-456"                                   |
    |   }                                                              |
    | }                                                                |
    +------------------------------------------------------------------+


    Event Message Format:
    +------------------------------------------------------------------+
    | {                                                                |
    |   "type": "customer_deleted",                                    |
    |   "publisher": "customer-manager",                               |
    |   "data_type": "application/json",                               |
    |   "data": {                                                      |
    |     "id": "customer-123"                                         |
    |   }                                                              |
    | }                                                                |
    +------------------------------------------------------------------+


Database Schema
---------------

Key tables involved in flow execution:

.. code::

    flows table:
    +------------------------------------------------------------------+
    | Column               | Type          | Description               |
    +----------------------+---------------+---------------------------+
    | id                   | uuid          | Flow definition ID        |
    | customer_id          | uuid          | Owner                     |
    | type                 | varchar(255)  | Flow type, "flow"         |
    | name                 | varchar(255)  | Display name              |
    | detail               | text          | Description               |
    | actions              | json          | Array of action objects   |
    | direct_id            | uuid          | Direct access ID          |
    | direct_hash          | varchar(255)  | Direct access hash        |
    | on_complete_flow_id  | uuid          | Chain to next flow        |
    | tm_create            | datetime      | Created timestamp         |
    | tm_update            | datetime      | Updated timestamp         |
    | tm_delete            | datetime      | Soft delete timestamp     |
    +------------------------------------------------------------------+

    activeflows table:
    +------------------------------------------------------------------+
    | Column               | Type          | Description               |
    +----------------------+---------------+---------------------------+
    | id                   | uuid          | Activeflow instance ID    |
    | customer_id          | uuid          | Owner                     |
    | flow_id              | uuid          | Flow definition reference |
    | status               | string        | "running" or "ended"      |
    | reference_type       | varchar(255)  | "call", "api", ...        |
    | reference_id         | uuid          | Associated resource ID    |
    | on_complete_flow_id  | uuid          | Chain to next flow        |
    | webhook_uri          | varchar(1024) | Webhook of this run       |
    | webhook_method       | varchar(16)   | Method of the webhook     |
    | stack_map            | json          | Stacks of the flow        |
    | current_stack_id     | uuid          | Stack of current action   |
    | current_action       | json          | Cursor position           |
    | forward_stack_id     | uuid          | Stack of next action      |
    | forward_action_id    | uuid          | Next action, if decided   |
    | execute_count        | int           | Safety counter            |
    | executed_actions     | json          | Actions that have run     |
    | tm_create            | datetime      | Created timestamp         |
    | tm_update            | datetime      | Updated timestamp         |
    | tm_delete            | datetime      | Soft delete timestamp     |
    +------------------------------------------------------------------+
    | reference_activeflow_id (uuid) holds the activeflow that started |
    | this one by on_complete_flow_id or an on_end_flow_id.            |
    +------------------------------------------------------------------+

