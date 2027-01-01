.. _architecture-communication:

Inter-Service Communication
============================

.. note:: **AI Context**

   This page describes VoIPBin's inter-service communication patterns: RabbitMQ RPC (synchronous request-response), RabbitMQ pub/sub (asynchronous events), in-process event fan-out inside the API gateway, and WebSocket (client notifications). Relevant when an AI agent needs to understand how services talk to each other, message reliability guarantees, queue naming conventions, or event types.

VoIPBin's microservices communicate through multiple messaging patterns optimized for different use cases. The architecture uses RabbitMQ for RPC and pub/sub, an in-process pub/sub inside the API gateway for WebSocket fan-out, and WebSocket for real-time client communication.

Communication Patterns Overview
--------------------------------

VoIPBin uses three primary communication mechanisms:

.. code::

    Communication Architecture:

    +---------------------------------------------------------+
    |                  RabbitMQ (Primary Bus)                 |
    |                                                         |
    |  +-----------------------+  +-----------------------+   |
    |  |   RPC (Synchronous)   |  |  Pub/Sub (Async)      |   |
    |  |   Request-Response    |  |  Event Broadcasting   |   |
    |  +-----------------------+  +-----------------------+   |
    +---------------------------------------------------------+

    +---------------------------------------------------------+
    |          In-Process Pub/Sub (API Gateway)               |
    |                                                         |
    |  o Fan-out of RabbitMQ events to WebSocket clients      |
    |  o Topic prefix filtering per connection                |
    |  o Local to one process, no network hop                 |
    +---------------------------------------------------------+

    +---------------------------------------------------------+
    |              WebSocket (Client Communication)           |
    |                                                         |
    |  o Real-time client notifications                       |
    |  o Bi-directional media streaming                       |
    |  o Live transcription feeds                             |
    +---------------------------------------------------------+

RabbitMQ RPC Pattern
--------------------

VoIPBin uses RabbitMQ for synchronous request-response communication between services.

**RPC Flow**

.. code::

    RPC Request-Response Pattern:

    Client Service          RabbitMQ             Server Service
         |                     |                       |
         |  1. Send Request    |                       |
         |  +------------+     |                       |
         |  | uri        |     |                       |
         |  | method     |     |                       |
         |  | data       |     |                       |
         |  +------------+     |                       |
         +-------------------->>                       |
         |  Queue: bin-manager.|                       |
         |   call-manager.     |                       |
         |   request           |                       |
         |                     |  2. Dequeue           |
         |                     +---------------------->>
         |                     |                       |
         |                     |  3. Process Request   |
         |                     |     (business logic)  |
         |                     |                       |
         |                     |  4. Send Response     |
         |                     <<----------------------+
         |                     |  Queue: reply_to      |
         |  5. Receive Response|                       |
         <<--------------------+                       |
         |  +------------+     |                       |
         |  | status_code|     |                       |
         |  | data_type  |     |                       |
         |  | data       |     |                       |
         |  +------------+     |                       |
         |                     |                       |

**Queue Naming Convention**

All RPC queues follow a consistent naming pattern:

.. code::

    Queue Name Format:
    bin-manager.<service>-manager.request

    Examples:
    o bin-manager.call-manager.request        -> bin-call-manager
    o bin-manager.conference-manager.request  -> bin-conference-manager
    o bin-manager.message-manager.request     -> bin-message-manager
    o bin-manager.flow-manager.request        -> bin-flow-manager
    o bin-manager.billing-manager.request     -> bin-billing-manager

**Message Structure**

RPC messages use a standardized JSON format:

.. code::

    Request Message:
    {
      "uri": "/v1/calls",
      "method": "POST",
      "publisher": "api-manager",
      "data_type": "application/json",
      "data": {
        "customer_id": "<customer-id>",
        "source": {"type": "tel", "target": "+15551234567"},
        "destinations": [{"type": "tel", "target": "+15559876543"}],
        ...
      }
    }

    Response Message:
    {
      "status_code": 200,
      "data_type": "application/json",
      "data": {
        ...
      }
    }

**RPC Implementation Pattern**

Services implement RPC handlers following this pattern:

.. code::

    Service RPC Handler:

    +------------------------------------------------+
    |        bin-call-manager                        |
    |                                                |
    |  1. Listen on Queue                            |
    |     +- bin-manager.call-manager.request        |
    |     |                                          |
    |  2. Receive Message                            |
    |     +- Deserialize JSON                        |
    |     +- Validate request                        |
    |     |                                          |
    |  3. Route to Handler                           |
    |     +- Parse route: POST /v1/calls             |
    |     +- Call: CreateCallsOutgoing(ctx, ...)     |
    |     |                                          |
    |  4. Execute Business Logic                     |
    |     +- Validate data                           |
    |     +- Create call record                      |
    |     +- Initiate SIP call                       |
    |     |                                          |
    |  5. Send Response                              |
    |     +- Serialize result                        |
    |     +- Reply to reply_to queue                 |
    |                                                |
    +------------------------------------------------+

**Load Balancing**

Multiple service instances share the same queue:

.. code::

    Load Balanced RPC:

    API Gateway                Queue              Service Instances
         |                      |                       |
         |  Request 1           |                       |
         +--------------------->>                       |
         |                      +---------------------->> Instance 1
         |                      |  (round-robin)        | (processes req 1)
         |                      |                       |
         |  Request 2           |                       |
         +--------------------->>                       |
         |                      +---------------------->> Instance 2
         |                      |  (round-robin)        | (processes req 2)
         |                      |                       |
         |  Request 3           |                       |
         +--------------------->>                       |
         |                      +---------------------->> Instance 3
         |                      |  (round-robin)        | (processes req 3)
         |                      |                       |

* **Fair Distribution**: RabbitMQ distributes messages evenly
* **No Coordination**: Instances don't need to know about each other
* **Dynamic Scaling**: Add/remove instances without configuration
* **No Redelivery**: An RPC request is acknowledged before it is processed. If the instance fails, the caller gets a timeout

RabbitMQ Pub/Sub Pattern
-------------------------

For asynchronous event notifications, VoIPBin uses RabbitMQ's pub/sub pattern with one shared topic exchange, ``bin-manager.event``.

**Pub/Sub Flow**

.. code::

    Event Publishing Pattern:

    Publisher                 Exchange                 billing-manager        campaign-manager
        |                         |                           |                       |
        | 1. Publish Event        |                           |                       |
        | type: call_hangup       |                           |                       |
        +------------------------>|                           |                       |
        |                         |                           |                       |
        |                         | bin-manager.event         |                       |
        |                         | (topic exchange)          |                       |
        |                         |                           |                       |
        |                         | 2. Route by key           |                       |
        |                         |                           |                       |
        |                         | call_hangup               |                       |
        |                         +-------------------------->|                       |
        |                         |                           |                       |
        |                         | call_hangup                                       |
        |                         +-------------------------------------------------->|
        |                         |                           |                       |
        |                         |                           | 3. Process event      |
        |                         |                           |                       |
        |                         |                           |                       | 3. Process event
        |                         |                           |                       |

    Routing key: <publisher>.<resource>.<resource_id>.<action>
    Example:     call-manager.call.<call_id>.hangup

**Event Types**

VoIPBin publishes events for major state changes:

.. code::

    Event Categories:

    Call Events:
    o call_created       - New call created
    o call_ringing       - Call ringing
    o call_progressing   - Call answered
    o call_hangup        - Call ended

    Conference Events:
    o conference_created - Conference created
    o conference_updated - Conference updated
    o conference_deleted - Conference deleted

    Message Events:
    o message_created    - Message created
    o message_updated    - Message updated
    o message_deleted    - Message deleted

    Agent Events:
    o agent_created        - Agent created
    o agent_updated        - Agent updated
    o agent_status_updated - Agent status changed
    o agent_deleted        - Agent deleted

    Transcription Events:
    o transcribe_created - Transcription created
    o transcribe_done    - Transcription finished
    o transcribe_failed  - Recording transcription failed
    o transcript_created - New transcript segment

**Event Message Structure**

.. code::

    Event Message Format:
    {
      "type": "call_created",
      "publisher": "call-manager",
      "data_type": "application/json",
      "data": {
        "id": "<call-id>",
        "customer_id": "<customer-id>",
        "source": {"type": "tel", "target": "+15551234567"},
        "destination": {"type": "tel", "target": "+15559876543"},
        "status": "ringing",
        ...
      }
    }

**Subscriber Pattern**

Services subscribe to events they're interested in:

.. code::

    Subscriber Implementation:

    +------------------------------------------------+
    |         bin-billing-manager                    |
    |                                                |
    |  1. Declare Exchange                           |
    |     +- bin-manager.event (topic)               |
    |                                                |
    |  2. Create Queue                               |
    |     +- bin-manager.billing-manager.subscribe   |
    |                                                |
    |  3. Bind Queue to Exchange                     |
    |     +- One pattern per needed event type       |
    |                                                |
    |  4. Consume Events                             |
    |     +- call_progressing -> Start billing       |
    |     +- call_hangup -> Calculate charges        |
    |                                                |
    +------------------------------------------------+

**Event Processing Guarantees**

.. code::

    Event Processing:

    +--------------+
    |   Publish    |
    +------+-------+
           |
           |  RabbitMQ queues event
           |  (not kept over a broker restart)
           v
    +--------------+
    |   Deliver    |
    +------+-------+
           |
           |  Subscriber processes
           |  (up to 3 retries on failure)
           v
    +--------------+
    |     ACK      |
    +--------------+
           |
           |  Remove from queue
           |  (event processed successfully)
           v
    +--------------+
    |   Complete   |
    +--------------+

* **Duplicates Possible**: The same event can be delivered more than once
* **Not Persistent**: Events are published as transient messages and can be lost when the broker restarts
* **Manual ACK**: The consumer acknowledges after the event handler returns
* **Retry on Failure**: A failed event is retried up to 3 times, after 5, 30 and 120 seconds, and then dropped

In-Process Event Fan-Out (API Gateway)
---------------------------------------

For delivering backend events to connected WebSocket clients, the API gateway
uses a lightweight in-process pub/sub (a pure Go broker inside the
api-manager process). Backend events arrive at the gateway over RabbitMQ; the
gateway then fans them out locally to every WebSocket connection whose
subscription matches.

**Architecture**

.. code::

    In-Process Fan-Out (inside the api-manager process):

    RabbitMQ Event Queue
         |
         |  (webhook / resource events)
         v
    +----------------------+
    |  Subscribe Handler   |
    |  (RabbitMQ consumer) |
    +----------+-----------+
               |
               |  Publish(topic, event)
               v
    +----------------------+
    |  In-Process Broker   |
    |  (topic fan-out)     |
    +----------+-----------+
               |
               +----------------------->> WebSocket connection A
               |                          (topics: customer_id:<customer_id>)
               |
               +----------------------->> WebSocket connection B
               |                          (topics: customer_id:<customer_id>:call)
               |
               +----------------------->> WebSocket connection C

**Characteristics**

* **Process-local**: events are fanned out inside the api-manager process, with no
  extra network hop or broker round-trip
* **Topic prefix filtering**: each WebSocket connection subscribes with topic
  prefixes (for example ``customer_id:<id>:call``); an event is delivered when
  its topic starts with a subscribed prefix, and at most once per connection
  even if several prefixes match
* **Best-effort delivery**: a slow WebSocket connection cannot block the
  publisher or other connections; events beyond a connection's buffer are
  dropped for that connection only (reliable delivery paths use webhooks over
  RabbitMQ instead)

.. note:: **AI Implementation Hint**

   For real-time event notifications, subscribe via WebSocket at ``wss://api.voipbin.net/v1.0/ws?token=<JWT>``. For reliable event delivery to external systems, configure webhooks via ``PUT https://api.voipbin.net/v1.0/customer``. The in-process fan-out is internal to the API gateway and not exposed to API clients.

WebSocket Communication
-----------------------

For real-time client communication, VoIPBin uses WebSocket connections.

**WebSocket Architecture**

.. code::

    WebSocket Connection Flow:

    Client (Browser/App)    API Gateway         Backend Services
         |                      |                       |
         |  1. HTTP Upgrade     |                       |
         |  (WebSocket)         |                       |
         +--------------------->>                       |
         |                      |  2. Authenticate      |
         |                      |     (JWT token)       |
         |                      |                       |
         |  3. Connection       |                       |
         |     Established      |                       |
         <<---------------------+                       |
         |                      |                       |
         |  4. Subscribe        |                       |
         |  {"type":"subscribe",|                       |
         |   "topics":["..."]}  |                       |
         +--------------------->>                       |
         |                      |  5. Register          |
         |                      |     subscription      |
         |                      |                       |
         |                      |  6. Backend Event     |
         |                      <<----------------------+
         |                      |  (via RabbitMQ)       |
         |                      |                       |
         |  7. Push to Client   |                       |
         <<---------------------+                       |
         |  {"event_type":      |                       |
         |   "call_created",...}|                       |
         |                      |                       |

**Subscription Topics**

Clients subscribe to specific event topics:

.. code::

    Topic Pattern:
    customer_id:<id>:<resource>:<resource_id>

    Examples:
    o customer_id:<customer_id>:call
      -> All calls of the customer

    o customer_id:<customer_id>:call:<call_id>
      -> Specific call updates

    o customer_id:<customer_id>:agent:<agent_id>
      -> Specific agent updates

    o customer_id:<customer_id>:queue
      -> Queue call events (queuecall_*) of the customer, by prefix

    o customer_id:<customer_id>:conference:<conference_id>
      -> Specific conference updates

**WebSocket Use Cases**

.. code::

    WebSocket Applications:

    Agent Dashboard:
    +--------------------------------------+
    | o Real-time call notifications       |
    | o Queue status updates               |
    | o Agent presence                     |
    | o Live chat messages                 |
    +--------------------------------------+

    Customer Portal:
    +--------------------------------------+
    | o Call status updates                |
    | o Campaign progress                  |
    | o Message status updates             |
    | o System notifications               |
    +--------------------------------------+

    Media Streaming:
    +--------------------------------------+
    | o Bi-directional audio               |
    |   (8 kHz, 16-bit PCM, mono)          |
    | o JSON or binary frames              |
    +--------------------------------------+

**Connection Management**

.. code::

    WebSocket Lifecycle:

    +------------+
    |  Connect   |  Client establishes WebSocket
    +------+-----+
           |
           v
    +------------+
    | Authenticate|  Validate JWT token
    +------+-----+
           |
           v
    +------------+
    | Subscribe  |  Client subscribes to topics
    +------+-----+
           |
           v
    +------------+
    |  Active    |  Bi-directional communication
    |            |  o Server pushes events
    |            |  o Client sends commands
    |            |  o Pinger sends ping frames
    +------+-----+
           |
           |  (Keep-alive ping/pong)
           |
           v
    +------------+
    | Disconnect |  Connection closed
    +------------+

**Keep-Alive Mechanism (Server-Side Ping/Pong)**

VoIPBin implements server-side keep-alive to prevent load balancer timeouts:

.. code::

    Keep-Alive Configuration:

    +------------------------------------------------+
    |  Ping Interval:  10 seconds                    |
    |  Pong Wait:      60 seconds                    |
    |  Write Timeout:  10 seconds                    |
    +------------------------------------------------+

    Keep-Alive Flow:

    Server                                    Client
       |                                         |
       |  Every 10s: Send Ping Frame             |
       +---------------------------------------->>
       |                                         |
       |  Automatic Pong Response                |
       <<----------------------------------------+
       |                                         |
       |  Reset read deadline (60s)              |
       |                                         |

    Error Detection:
    +------------------------------------------------+
    |  No pong within 60s -> Connection dead         |
    |  Write failure -> Connection broken            |
    |  Either error -> Close and cleanup             |
    +------------------------------------------------+

**Keep-Alive Benefits:**

* **Prevents Idle Drops**: Load balancers see regular traffic
* **Dead Connection Detection**: Server detects unresponsive clients
* **Automatic Cleanup**: Zombie connections closed promptly
* **RFC 6455 Compliant**: Uses standard WebSocket ping/pong frames

**Connection Features:**

* **Keepalive**: Server-side ping every 10 seconds
* **Dead Detection**: 60-second timeout for pong response
* **Auto-Reconnect**: Client should reconnect on disconnect
* **Subscription Restore**: Re-subscribe after reconnect
* **Write Protection**: Mutex prevents concurrent write race conditions

Message Reliability
-------------------

Different patterns provide different reliability guarantees:

.. code::

    Reliability Comparison:

    Pattern          Delivery          Persistence    Use Case
    ───────────────────────────────────────────────────────────
    RabbitMQ RPC     At-most-once     No             Request-response
                     (caller times out)

    RabbitMQ Pub/Sub Retried up to    No             Internal events
                     3 times (may
                     duplicate or lose)

    In-process       Best-effort      No             Real-time updates
    Pub/Sub          (may lose)

    WebSocket        Best-effort      No             Client notifications
                     (may lose)

**Reliability Patterns**

.. code::

    Ensuring Reliability:

    Request-Response (RabbitMQ RPC):
    +------------------------------------+
    | o Acknowledged before processing   |
    | o No automatic retry               |
    | o Timeout handling                 |
    | o Circuit breaker per queue        |
    +------------------------------------+

    Internal Events (RabbitMQ Pub/Sub):
    +------------------------------------+
    | o Transient messages               |
    | o Acknowledged after processing    |
    | o Up to 3 delayed retries          |
    | o Multiple subscribers             |
    +------------------------------------+

    Real-Time Updates (In-process pub/sub):
    +------------------------------------+
    | o No persistence                   |
    | o Fast delivery                    |
    | o Acceptable loss                  |
    | o Reliable path: webhooks (RabbitMQ)|
    +------------------------------------+

Message Ordering
----------------

VoIPBin guarantees ordering within specific boundaries:

.. code::

    Ordering Guarantees:

    Same Queue:              Different Queues:
    +----------+             +----------+  +----------+
    | Message 1|             | Message 1|  | Message 2|
    +-----+----+             +-----+----+  +-----+----+
          |                        |             |
          | Queue A                | Queue A     | Queue B
          |                        |             |
          v                        v             v
    +----------+             +----------+  +----------+
    | Message 2|             | Service A|  | Service B|
    +-----+----+             +----------+  +----------+
          |                        |             |
          |                        |  May arrive in any order
          v                        v             v
    +----------+             +----------+  +----------+
    | Message 3|             | Ordered  |  | No order |
    +----------+             | delivery |  | guarantee|
                             +----------+  +----------+

    Ordered [x]               Unordered [ ]

**Ordering Strategy:**

* **Within Queue**: Messages are delivered in order, but the workers and instances that share a queue process them concurrently
* **Across Queues**: No ordering guarantee
* **Single Publisher**: Maintains order if using single connection
* **Application Logic**: Handle out-of-order messages when necessary

Error Handling and Retries
---------------------------

VoIPBin implements comprehensive error handling:

**Retry Strategy**

.. code::

    Delayed Retry of a Failed Event:

    Attempt    Delay before the attempt
    -----------------------------------
    1          none
    2          5s
    3          30s
    4          120s
    Max: 4 attempts, then the event is dropped

**Dead Letter Queue**

VoIPBin has no dead letter queue. An event that still fails after the last retry is dropped, logged and counted in a metric:

.. code::

    Failed Event Processing:

    Normal Flow:              Failed Flow:
    +----------+              +----------+
    | Message  |              | Message  |
    +-----+----+              +-----+----+
          |                         |
          | Process                 | Process (fails)
          v                         v
    +----------+              +----------+
    |  Success |              |  Retry   | (5s, 30s, 120s)
    +----------+              +-----+----+
                                    | (3 retries exceeded)
                                    v
                              +----------+
                              |  Drop    | Error log and metric
                              +----------+

**Error Categories**

.. code::

    Error Handling by Type:

    Failed Event (Retry):
    o Any error returned by the event handler
    -> Retry after 5s, 30s and 120s, then drop

    Failed RPC (Don't Retry):
    o Timeout
    o Error response
    o Open circuit breaker
    -> Return error to caller

    Business Errors (Return):
    o Insufficient balance
    o Invalid phone number
    o Duplicate request
    -> Return error to caller

Performance Optimization
------------------------

VoIPBin optimizes messaging performance:

**Connection Pooling**

.. code::

    Connection Management:

    Service Instance
    +------------------------------------+
    |                                    |
    |  Channels                          |
    |  +----+ +----+ +----+ +----+       |
    |  | 1  | | 2  | | 3  | | .. |       |
    |  +-+--+ +-+--+ +-+--+ +-+--+       |
    |    |      |      |      |          |
    +----+------+------+------+----------+
         |      |      |      |
         +------+------+------+
                    |
                    | Single AMQP connection
                    v
              +----------+
              | RabbitMQ |
              +----------+

* **Single Connection**: Each service instance shares one connection for all requests
* **Multiple Channels**: Channels give concurrency on the connection
* **Automatic Reconnect**: Queues, bindings and consumers are restored after a reconnect
* **Health Checks**: The connection is checked every 30 seconds

**Batch Processing**

VoIPBin does not batch messages. Each message is published and acknowledged one by one. Throughput comes from concurrent workers:

.. code::

    Concurrent Workers:

    +----+ +----+ +----+
    | M1 | | M2 | | M3 |
    +-+--+ +-+--+ +-+--+
      |      |      |
      v      v      v
    Worker Worker Worker

* **Worker Pool**: Each consumer runs several workers
* **Prefetch**: The prefetch count equals the number of workers
* **Scaling**: Add service instances to add workers

Monitoring and Debugging
-------------------------

VoIPBin monitors all communication channels:

**Metrics**

.. code::

    Message Queue Metrics:

    Queue Depth:
    +---------------------------------+
    |     Pending Messages            |
    |  +--++--++--++--++--+           |
    |  |M1||M2||M3||M4||M5|...        |
    |  +--++--++--++--++--+           |
    +---------------------------------+
    Alert if > 1000 messages

    Processing Rate:
    Messages/sec: ======== 850/s
    Target:       ======== 1000/s
    Alert if < 500/s

    Error Rate:
    Failures:     == 2%
    Target:       == < 5%
    Alert if > 10%

**Distributed Tracing**

VoIPBin has no distributed trace across services. The API gateway gives every HTTP request a request ID:

.. code::

    Client                       API Gateway
       |                              |
       | X-Request-Id: <id>           |
       | (optional)                   |
       +----------------------------->|
       |                              | Use the given ID
       |                              | or create a new one
       | X-Request-Id: <id>           |
       |<-----------------------------+

* **Request ID**: Returned in the ``X-Request-Id`` response header
* **Support**: Include this ID when you report a problem

Best Practices
--------------

**Message Design:**

* Keep messages small (<1MB)
* Use JSON for human-readable format
* Include timestamps for debugging
* Add correlation IDs for tracing

**Error Handling:**

* Always handle errors gracefully
* Implement retry with exponential backoff
* Log and count messages that still fail after the last retry (there is no dead letter queue)
* Alert on high error rates

**Performance:**

* Use connection pooling
* Batch messages when possible
* Set appropriate timeouts
* Monitor queue depths

**Security:**

* Encrypt sensitive data in messages
* Validate all incoming messages
* Use authentication for connections
* Limit message size to prevent abuse
