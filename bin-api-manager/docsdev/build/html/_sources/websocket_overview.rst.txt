.. _websocket-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Medium -- Requires persistent connection management, topic subscription, and reconnection logic.
   * **Cost:** Free -- WebSocket connections and event delivery do not incur charges.
   * **Async:** Yes. Connect via ``wss://api.voipbin.net/v1.0/ws?token=<token>``, then send subscribe messages to receive events. Events are pushed asynchronously as they occur on subscribed topics.

VoIPBin's WebSocket API enables real-time, bi-directional communication for receiving instant event notifications. WebSockets maintain persistent connections, allowing immediate delivery of call status changes, message arrivals, flow updates, and other platform events without polling.

The WebSocket API provides:

- Real-time event streaming for calls, messages, and flows
- Topic-based subscription filtering
- Bi-directional communication channel
- Low-latency event delivery
- Prefix-based topic matching for broad or narrow subscriptions


How WebSocket Works
-------------------
WebSocket maintains a persistent connection for instant event delivery.

**WebSocket Architecture**

::

    +-----------------------------------------------------------------------+
    |                       WebSocket System                                |
    +-----------------------------------------------------------------------+

    Client                          VoIPBin                        Services
       |                               |                               |
       | 1. WSS Connection             |                               |
       +------------------------------>|                               |
       |                               |                               |
       |   2. Connection Accepted      |                               |
       |<------------------------------+                               |
       |                               |                               |
       | 3. Subscribe to topics        |                               |
       +------------------------------>|                               |
       |     (no ack is sent back --   |                               |
       |      subscribe is fire-and-   |                               |
       |      forget from the client's |                               |
       |      point of view)           |                               |
       |                               |                               |
       |                               |        4. Event occurs        |
       |                               |<------------------------------+
       |                               |                               |
       |   5. Event delivered          |                               |
       |<------------------------------+                               |
       |                               |                               |

    Continuous Connection:
    +-----------------------------------------------------------------------+
    | Unlike HTTP (request-response), WebSocket maintains an open channel   |
    | Events are pushed instantly as they occur - no polling needed         |
    +-----------------------------------------------------------------------+

.. note:: **AI Implementation Hint**

   The topic format is ``<scope>:<scope_id>:<resource>:<resource_id>``. To subscribe to all resources of a type, omit the ``resource_id`` segment entirely (e.g., ``customer_id:<your-customer-id>:call`` for all call events) -- matching is prefix-based, so a topic without a trailing resource ID matches every event whose topic starts with that prefix. Always implement automatic reconnection with exponential backoff since connections can drop due to network issues or a service update. The token is checked only when the connection opens, so get a new token before you reconnect if the old one has expired.

**Key Components**

- **WebSocket Connection**: Persistent bi-directional channel
- **Topics**: Event filters for specific resources
- **Subscriptions**: Active topic registrations
- **Events**: Real-time notifications pushed to clients


Connection Architecture
-----------------------
WebSocket connections integrate with VoIPBin's event system.

**Event Flow Architecture**

::

    +-----------------------------------------------------------------------+
    |                    WebSocket Event Pipeline                           |
    +-----------------------------------------------------------------------+

    +-------------------+     +-------------------+     +-------------------+
    |   VoIPBin         |     |   Event           |     |   WebSocket       |
    |   Services        |---->|   Router          |---->|   Handler         |
    +-------------------+     +-------------------+     +-------------------+
                                      |
                                      | Route by topic
                                      v
                              +-------+-------+
                              |               |
                              v               v
                    +-------------+   +-------------+
                    | Client A    |   | Client B    |
                    | Topics:     |   | Topics:     |
                    | - call      |   | - message   |
                    | - queuecall |   | - activeflow|
                    +-------------+   +-------------+

    Event Publishing:
    +-----------------------------------------------------------------------+
    | 1. Service generates event (call answered, message received, etc.)    |
    | 2. Event router matches topic patterns                                 |
    | 3. Event pushed to all subscribed clients                             |
    +-----------------------------------------------------------------------+


Topic System
------------
Topics define which events a client receives.

**Topic Format**

::

    +-----------------------------------------------------------------------+
    |                         Topic Structure                               |
    +-----------------------------------------------------------------------+

    Format: <scope>:<scope_id>:<resource>:<resource_id>

    Examples:
    +-----------------------------------------------------------------------+
    | customer_id:<id>:call               | All calls for customer          |
    | customer_id:<id>:call:<call_id>     | Specific call                   |
    | customer_id:<id>:message            | All messages for customer       |
    | agent_id:<id>:call                  | The agent's own calls           |
    | agent_id:<id>:conversation          | All conversation events of the  |
    |                                     | agent's own conversations       |
    +-----------------------------------------------------------------------+

    Matching all resources of a type:
    +-----------------------------------------------------------------------+
    | Topic matching is prefix-based: a subscribed topic matches any        |
    | delivered event topic that starts with it. Omit the resource_id       |
    | segment (and its leading colon) to receive every event for that       |
    | resource type.                                                        |
    | customer_id:<id>:call      -> All call events of the customer        |
    +-----------------------------------------------------------------------+

**Available Resource Types**

+-------------------+------------------------------------------------------------------+
| Resource          | Description                                                      |
+===================+==================================================================+
| call              | Call status changes, connection, hangup                          |
+-------------------+------------------------------------------------------------------+
| message           | SMS/MMS received, sent, delivery status                          |
+-------------------+------------------------------------------------------------------+
| activeflow        | Flow execution updates, action changes                           |
+-------------------+------------------------------------------------------------------+
| conference        | Conference events, participant join/leave                        |
+-------------------+------------------------------------------------------------------+
| queuecall         | Queue entry, exit, agent assignment                              |
+-------------------+------------------------------------------------------------------+
| agent             | Agent status changes                                             |
+-------------------+------------------------------------------------------------------+
| recording         | Recording started and finished                                   |
+-------------------+------------------------------------------------------------------+
| transcribe        | Transcription session status and live speech events              |
+-------------------+------------------------------------------------------------------+
| transcript        | Transcribed text                                                 |
+-------------------+------------------------------------------------------------------+


Connection Lifecycle
--------------------
WebSocket connections follow a defined lifecycle.

**Connection States**

::

    +-------------------+
    |   Disconnected    |
    +--------+----------+
             |
             | WSS Connect with token
             v
    +-------------------+
    |   Connecting      |
    +--------+----------+
             |
             | Token validated
             v
    +-------------------+     Subscribe
    |   Connected       |<-------------------+
    +--------+----------+                    |
             |                               |
             | Send subscription             |
             v                               |
    +-------------------+     Unsubscribe    |
    |   Subscribed      +--------------------+
    +--------+----------+
             |
             | Connection lost / Close
             v
    +-------------------+
    |   Disconnected    |
    +-------------------+
             |
             | Reconnect with backoff
             v
    +-------------------+
    |   Reconnecting    |
    +-------------------+

**Connection Endpoint**

::

    WebSocket URL:
    +-----------------------------------------------------------------------+
    | wss://api.voipbin.net/v1.0/ws?token=<YOUR_AUTH_TOKEN>                 |
    +-----------------------------------------------------------------------+

    Authentication:
    +-----------------------------------------------------------------------+
    | Sent as a query parameter, same as for the REST API                   |
    | JWT:        ?token=<YOUR_AUTH_TOKEN>                                  |
    | Access key: ?accesskey=<YOUR_ACCESSKEY> (customer_id topics only)     |
    +-----------------------------------------------------------------------+


Event Message Format
--------------------
A server-pushed event is the resource payload itself -- the same fields as the corresponding webhook ``data`` documented in :ref:`Webhook Struct <webhook-struct-webhook>` -- with one added top-level key, ``event_type``, naming the event (e.g. ``"call_created"``). There is no ``topic``/``timestamp`` envelope and no ``data`` wrapper.

**Example**

::

    {
        "event_type": "call_created",
        "id": "xyz789",
        "customer_id": "abc123",
        ...
    }

``event_type`` is the only key added to the resource payload; the resource's own keys are unchanged. Some resources have their own field named ``type`` (for example chats and conversations); that field belongs to the resource and is not the event type.

.. note:: **AI Implementation Hint**

   Branch on ``event_type`` to tell events of the same resource apart (for example ``chatmessage_created`` vs ``chatmessage_deleted``, or ``chatparticipant_added`` vs ``chatparticipant_removed``). Frames carry no ``topic`` field, so correlate an event to the subscription that produced it using the resource fields in the payload itself (``id``, ``customer_id``, ``owner_id``). A connection receives each event once, even when its subscriptions overlap (for example ``customer_id:<id>:chat`` and ``agent_id:<id>:chat``). The platform keeps a short, bounded memory of the events it already delivered on a connection, so under unusual load or during a service upgrade the same event can still arrive again. A repeated frame has exactly the same content, so compare the whole frame (for example its hash) to detect a repeat. Do not use only the resource ``id`` and ``event_type``: one resource sends the same event type, such as ``call_updated``, many times.

**Common Event Types**

The webhook event type strings below use the same underscored naming as :ref:`Webhook Struct <webhook-struct-webhook>` (not the dotted ``resource.action`` style used elsewhere in this page for topic *resource* names).

.. list-table::
   :header-rows: 1

   * - Event Type
     - Description
   * - call_created
     - New call initiated
   * - call_ringing
     - Call is ringing
   * - call_progressing
     - Call is in progress (answered)
   * - call_updated
     - Call info updated
   * - call_hangup
     - Call ended
   * - activeflow_created
     - Flow execution started
   * - activeflow_updated
     - Flow execution progressed or ended (``status`` is ``ended`` when it ended)
   * - activeflow_deleted
     - Activeflow deleted
   * - queuecall_created
     - Call entered a queue
   * - queuecall_connecting
     - Call connecting to an agent
   * - queuecall_serviced
     - Call connected to an agent
   * - agent_status_updated
     - Agent availability changed
   * - conversation_created, conversation_updated
     - Conversation created or updated (including owner changes)
   * - conversation_handoff_updated
     - The request for a person or the responder of a ``poppy`` conversation changed
   * - conversation_message_created, conversation_message_updated, conversation_message_deleted
     - Conversation message events. When the conversation is owned by an agent, these frames also carry ``owner_id`` and ``owner_type``, which are the owner of the conversation the message belongs to (not of the message itself). An agent subscribed to ``agent_id:<agent-id>:conversation`` receives these for the conversations it owns.

See :ref:`Webhook Struct <webhook-struct-webhook>` for the full list of event types and their exact payload shapes.


Common Scenarios
----------------

**Scenario 1: Real-Time Call Dashboard**

Build a live dashboard showing all active calls.

::

    Setup:
    +--------------------------------------------+
    | Subscribe to: customer_id:<id>:call        |
    |               customer_id:<id>:queuecall   |
    |                                            |
    | Events received:                           |
    | - call_created  -> Add to active list      |
    | - call_ringing, call_progressing           |
    |                 -> Update call state       |
    | - call_hangup   -> Remove from list        |
    +--------------------------------------------+

    Dashboard Updates:
    +--------------------------------------------+
    | Incoming Call  |  +1-555-1234  |  Ringing  |
    | Active Call    |  +1-555-5678  |  Answered |
    | In Queue       |  +1-555-9012  |  Waiting  |
    +--------------------------------------------+

    Benefits:
    +--------------------------------------------+
    | - Instant visibility into call status      |
    | - No polling required                      |
    | - Real-time metrics and KPIs               |
    +--------------------------------------------+

**Scenario 2: Agent Desktop Application**

Power a contact center agent interface. The ``customer_id`` topics need an admin or manager permission of the customer. If an agent without it subscribes to them, the server closes the connection. Such an agent must subscribe only to its own ``agent_id`` topics.

::

    Subscriptions:
    +--------------------------------------------+
    | customer_id:<cust-id>:queuecall            |
    | agent_id:<agent-id>:call                   |
    | customer_id:<cust-id>:message              |
    +--------------------------------------------+

    Event Handling:
    +--------------------------------------------+
    | queuecall_created -> Show notification      |
    |                     "New caller waiting"    |
    |                                            |
    | call_ringing      -> Pop customer info     |
    | call_progressing  -> Show call controls    |
    |                                            |
    | message_created   -> Display in chat panel |
    |                     Enable quick reply      |
    +--------------------------------------------+

    Agent Interface:
    +--------------------------------------------+
    | [New Call Alert]      [Customer: John D.]  |
    | Queue: Sales          Previous: 3 calls    |
    | Wait time: 45s        Last purchase: $299  |
    |                                            |
    | [Accept Call] [Transfer] [Send to VM]     |
    +--------------------------------------------+

**Scenario 3: Message Auto-Response System**

Automatically respond to incoming messages.

::

    Subscription:
    +--------------------------------------------+
    | customer_id:<id>:message                   |
    +--------------------------------------------+

    Event Processing:
    +--------------------------------------------+
    | 1. Receive message_created event. Handle   |
    |    it only if direction is "inbound"       |
    | 2. Analyze message content                 |
    | 3. Match against response rules            |
    | 4. Send appropriate auto-reply             |
    +--------------------------------------------+

    Example Flow:
    +--------------------------------------------+
    | Incoming: "What are your hours?"           |
    |                                            |
    | -> Match keyword: "hours"                  |
    | -> Auto-reply: "We're open Mon-Fri 9-5!"  |
    |                                            |
    | Incoming: "STOP"                           |
    |                                            |
    | -> Match keyword: "STOP"                   |
    | -> Unsubscribe user from messages          |
    | -> Confirm: "You've been unsubscribed"    |
    +--------------------------------------------+


Best Practices
--------------

**1. Connection Management**

- Implement automatic reconnection with exponential backoff
- Start with 1 second delay, double on each failure (max 30 seconds)
- Answer the WebSocket ping frames. The server sends one every 10 seconds and closes the connection if it gets no pong for 60 seconds. Browsers and most libraries answer automatically
- Handle network transitions gracefully (WiFi to cellular)

**2. Subscription Strategy**

- Subscribe only to events your application needs
- Use specific resource IDs when possible (not the broad resource-type-only prefix)
- Unsubscribe when events are no longer needed
- Resubscribe after reconnection

**3. Error Handling**

- Handle connection errors gracefully
- Parse messages safely with try/catch
- Log all errors for debugging
- Implement timeout handling for stale connections

**4. Performance Optimization**

- Process events asynchronously for heavy operations
- Batch UI updates to avoid excessive re-rendering
- Use message queues for high-volume scenarios
- Avoid blocking operations in event handlers


Troubleshooting
---------------

**Connection Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Connection refused        | Verify token is valid; check endpoint URL;     |
|                           | ensure WSS (not WS) for production             |
+---------------------------+------------------------------------------------+
| Connection drops          | Implement reconnection logic; check network;   |
|                           | answer the ping frames of the server           |
+---------------------------+------------------------------------------------+
| Authentication failure    | Token may be expired; regenerate token;        |
|                           | a delegate token cannot open a WebSocket       |
+---------------------------+------------------------------------------------+

**Subscription Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Not receiving events      | Verify topic format is correct; there is no    |
|                           | subscription acknowledgment message, so        |
|                           | confirm events are actually occurring for      |
|                           | the resource                                   |
+---------------------------+------------------------------------------------+
| Receiving wrong events    | Review topic patterns; remember matching is    |
|                           | prefix-based, so an overly short topic can     |
|                           | match more than intended; check customer_id    |
|                           | is correct                                     |
+---------------------------+------------------------------------------------+
| Connection closes right   | The server closes the WebSocket connection     |
| after sending subscribe   | (no error frame) if a subscribed topic fails   |
|                           | validation -- e.g., a customer_id that does    |
|                           | not match the token, a customer_id topic used  |
|                           | by an agent without an admin or manager        |
|                           | permission, or an agent_id that is not the     |
|                           | token owner. An access key can use only        |
|                           | customer_id topics.                            |
+---------------------------+------------------------------------------------+

**Message Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Malformed messages        | Validate JSON parsing; handle unexpected       |
|                           | fields gracefully; log raw messages            |
+---------------------------+------------------------------------------------+
| Missing event data        | The delivered message has no wrapper --        |
|                           | inspect its own ``event_type`` field (e.g.     |
|                           | ``call_created``) and resource fields          |
|                           | directly, per :ref:`Webhook Struct             |
|                           | <webhook-struct-webhook>`                      |
+---------------------------+------------------------------------------------+
| Delayed events            | Check client processing time; verify           |
|                           | network latency; monitor server health         |
+---------------------------+------------------------------------------------+


Related Documentation
---------------------

- :ref:`WebSocket Tutorial <websocket-tutorial>` - Implementation examples and code
- :ref:`WebSocket Structures <websocket-struct>` - Message format specifications
- :ref:`Authentication Quickstart <quickstart-authentication>` - Token generation
- :ref:`Call Overview <call-overview>` - Call event details
- :ref:`Message Overview <message-overview>` - Message event details
- :ref:`Flow Overview <flow-overview>` - Activeflow event details

