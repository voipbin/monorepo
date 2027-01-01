.. _architecture-flow:

System Request Flows
====================

.. note:: **AI Context**

   This page demonstrates detailed request flows through VoIPBin: creating a call, reading with cache, event broadcasting, multi-service orchestration, real-time WebSocket notifications, and error handling with retries. Relevant when an AI agent needs to understand the step-by-step processing of API requests, timing breakdowns, caching behavior, or debugging strategies.

This section demonstrates how requests flow through VoIPBin's architecture from client to backend services and back. Understanding these flows helps developers build integrations and debug issues.

Request Flow Overview
---------------------

All external requests follow this general pattern:

.. code::

    Complete Request Flow:

    Client App          API Gateway         Message Queue       Backend Service      Data Layer
        |                   |                    |                     |                  |
        |  HTTP Request     |                    |                     |                  |
        +------------------>|                    |                     |                  |
        |                   |  1. Authenticate   |                     |                  |
        |                   |  2. Authorize      |                     |                  |
        |                   |  3. Validate       |                     |                  |
        |                   |                    |                     |                  |
        |                   |  RPC Request       |                     |                  |
        |                   +------------------->|                     |                  |
        |                   |                    |  Dequeue            |                  |
        |                   |                    +-------------------->|                  |
        |                   |                    |                     |  Query           |
        |                   |                    |                     +----------------->|
        |                   |                    |                     |                  |
        |                   |                    |                     |  Result          |
        |                   |                    |                     |<-----------------+
        |                   |                    |  Response           |                  |
        |                   |                    |<--------------------+                  |
        |                   |  RPC Response      |                     |                  |
        |                   |<-------------------+                     |                  |
        |  JSON Response    |                    |                     |                  |
        |<------------------+                    |                     |                  |
        |                   |                    |                     |                  |

Flow 1: Create Call (Simple)
-----------------------------

This flow shows how a basic call creation request flows through the system.

**Step-by-Step Flow:**

.. code::

    1. Client Request:

    Client Application
        |
        |  POST /v1.0/calls
        |  Authorization: Bearer eyJhbGc...
        |  Content-Type: application/json
        |
        |  {
        |    "source": {"type": "tel", "target": "+15551234567"},
        |    "destinations": [{"type": "tel", "target": "+15559876543"}]
        |  }
        |
        v

    2. API Gateway (bin-api-manager):

    +-------------------------------------------------+
    |  a) Extract JWT token                           |
    |     → token = "eyJhbGc..."                      |
    |                                                 |
    |  b) Validate JWT signature                      |
    |     → customer_id = "customer-123"              |
    |     → agent_id = "agent-456"                    |
    |                                                 |
    |  c) Check permissions                           |
    |     → customer admin or manager permission      |
    |     → ✓ Allowed                                 |
    |                                                 |
    |  d) Validate the request                        |
    |     → Request body is valid JSON                |
    |     → Identity verified (tel destinations)      |
    |     → ✓ Valid                                   |
    |                                                 |
    |  e) Build RPC message                           |
    |     {                                           |
    |       "uri": "/v1/calls",                       |
    |       "method": "POST",                         |
    |       "data": {                                 |
    |         "customer_id": "customer-123",          |
    |         ...                                     |
    |       }                                         |
    |     }                                           |
    |                                                 |
    |  f) Send to RabbitMQ                            |
    |     → Queue: bin-manager.call-manager.request   |
    +-------------------------------------------------+
        |
        v

    3. RabbitMQ:

    +------------------------------------------------+
    |  a) Receive message                            |
    |     → Queue: bin-manager.call-manager.request  |
    |                                                |
    |  b) Route to available consumer                |
    |     → bin-call-manager instance 2 (of 3)       |
    +------------------------------------------------+
        |
        v

    4. Call Manager (bin-call-manager):

    +-------------------------------------------------+
    |  a) Receive RPC message                         |
    |     → Parse route: POST /v1/calls               |
    |     → Extract customer_id                       |
    |                                                 |
    |  b) Validate business logic                     |
    |     → Check billing balance                     |
    |     → ✓ Sufficient funds                        |
    |                                                 |
    |  c) Create call record                          |
    |     → Generate call_id = "call-789"             |
    |     → Insert the call record                    |
    |     → Status: "dialing"                         |
    |                                                 |
    |  d) Initiate SIP call                           |
    |     → Request Asterisk channel creation         |
    |     → via Kamailio SIP routing                  |
    |                                                 |
    |  e) Publish event                               |
    |     → Event: call_created                       |
    |     → RabbitMQ exchange: bin-manager.event      |
    |                                                 |
    |  f) Build response                              |
    |     → The created call, status "dialing"        |
    |     → The status changes to "ringing" later,    |
    |       when the destination rings                |
    |                                                 |
    |  g) Send RPC response                           |
    |     → Reply to: reply_to queue                  |
    +-------------------------------------------------+
        |
        v

    5. RabbitMQ (Response):

    +------------------------------------------------+
    |  a) Deliver response to API Gateway            |
    |     → Queue: amq.gen-xyz (reply_to)            |
    +------------------------------------------------+
        |
        v

    6. API Gateway (Response):

    +------------------------------------------------+
    |  a) Receive RPC response                       |
    |     → status_code: 200                         |
    |     → body: {...}                              |
    |                                                |
    |  b) Format HTTP response                       |
    |     → HTTP 200 OK                              |
    |     → Content-Type: application/json           |
    +------------------------------------------------+
        |
        v

    7. Client Response:

    HTTP/1.1 200 OK
    Content-Type: application/json

    {
      "calls": [
        {
          "id": "call-789",
          "status": "dialing",
          "source": {"type": "tel", "target": "+15551234567"},
          "destination": {"type": "tel", "target": "+15559876543"},
          "tm_create": "2026-01-20T12:00:00.000Z"
        }
      ],
      "groupcalls": []
    }

**Timing Breakdown:**

.. code::

    Component               Time      Cumulative
    ---------------------------------------------
    API Gateway auth        5ms       5ms
    RabbitMQ routing        2ms       7ms
    Call Manager logic      30ms      37ms
    Database insert         8ms       45ms
    Asterisk SIP setup      50ms      95ms
    Response routing        5ms       100ms
    ---------------------------------------------
    Total                   100ms

.. note:: **AI Implementation Hint**

   When creating a call via ``POST https://api.voipbin.net/v1.0/calls``, the response returns immediately with an initial status (``dialing``). The call status changes asynchronously. To track call progress, either subscribe to WebSocket events or configure a webhook on your customer profile via ``PUT https://api.voipbin.net/v1.0/customer``.

Flow 2: Get Call with Caching
------------------------------

This flow demonstrates cache-aside pattern for reading data.

.. code::

    1. Client Request:

    GET /v1.0/calls/call-789
    Authorization: Bearer eyJhbGc...

        |
        v

    2. API Gateway:

    +------------------------------------------------+
    |  • Authenticate (5ms)                          |
    |  • Build RPC message                           |
    |  • Send to bin-manager.call-manager.request    |
    +------------------------------------------------+
        |
        v

    3. Call Manager:

    +------------------------------------------------+
    |  a) Check Redis cache first                    |
    |     key = "call:call-789"                      |
    |                                                |
    |     GET call:call-789                          |
    |     → Cache HIT! (90% of requests)             |
    |     → Return cached data (2ms)                 |
    |                                                |
    |     OR                                         |
    |                                                |
    |     → Cache MISS (10% of requests)             |
    |                                                |
    |  b) If cache miss, query MySQL                 |
    |     SELECT * FROM calls WHERE id='call-789'    |
    |     → Query time: 10ms                         |
    |                                                |
    |  c) Store in Redis for next time (24 hours)    |
    |     → Store time: 2ms                          |
    |                                                |
    |  d) Return the call to the API Gateway         |
    +------------------------------------------------+
        |
        v

    API Gateway (Authorization):

    +------------------------------------------------+
    |  if call.customer_id != caller customer_id:    |
    |    return 403 PERMISSION_DENIED                |
    |                                                |
    |  Return the call to the client                 |
    +------------------------------------------------+
        |
        v

    4. Response Times:

    Cache Hit Path:  ~12ms total
    • API Gateway: 5ms
    • Redis lookup: 2ms
    • Response: 5ms

    Cache Miss Path: ~27ms total
    • API Gateway: 5ms
    • Redis lookup: 2ms (miss)
    • MySQL query: 10ms
    • Redis store: 2ms
    • Response: 5ms
    • Authorization: 3ms

Flow 3: Call with Event Broadcasting
-------------------------------------

This flow shows asynchronous event publishing to multiple subscribers.

.. code::

    Call State Change Flow:

    1. Call Answered (in bin-call-manager):

    +------------------------------------------------+
    |  a) Receive the answer from Asterisk           |
    |                                                |
    |  b) Update database                            |
    |     status = "progressing"                     |
    |     tm_progressing = current time              |
    |                                                |
    |  c) Refresh cache                              |
    |                                                |
    |  d) Publish event to RabbitMQ                  |
    |     Exchange: bin-manager.event                |
    |     Event: call_progressing                    |
    |                                                |
    |  e) Send the event to the Webhook Manager (RPC)|
    +------------------------------------------------+
        |
        +----------------------+
        |                      |
        v                      v

    2a. Billing Manager    2b. Webhook Manager     3. API Gateway

    +----------------+    +------------------+    +------------------+
    | Start billing  |    | Send webhook to  |    | Push the event   |
    | for call       |    | the customer     |    | to subscribed    |
    |                |    | webhook_uri      |    | WebSocket        |
    | • Create       |    |                  |    | clients          |
    |   billing      |    | {                |    |                  |
    |   record       |    |   "type":        |    | {                |
    | • Finish the   |    |     "call_       |    |   "event_type":  |
    |   billing on   |    |     progressing",|    |     "call_       |
    |   call_hangup  |    |   "data": {      |    |     progressing",|
    |                |    |     "id": ...    |    |   "id": ...,     |
    |                |    |   }              |    |   ...            |
    |                |    | }                |    | }                |
    |                |    |                  |    |                  |
    |                |    | Publish to the   +--->|                  |
    |                |    | API Gateway      |    |                  |
    +----------------+    +------------------+    +------------------+

    All subscribers process event independently and concurrently

Flow 4: Complex Multi-Service Flow
-----------------------------------

This flow demonstrates a complex operation involving multiple services.

.. code::

    Conference Join with Flow Execution:

    Call Manager                Flow Manager                Conference Manager
      |                            |                            |
      |  1. Get next action        |                            |
      +--------------------------->|                            |
      |                            |  2. conference_join action |
      |                            |     Start conferencecall   |
      |                            +--------------------------->|
      |                            |                            |  Get conference
      |                            |                            |  Create conferencecall
      |                            |  3. Actions to run:        |
      |                            |     pre_flow_id flow       |
      |                            |     (if set), bridge join  |
      |                            |<---------------------------+
      |  4. Run the actions        |                            |
      |<---------------------------+                            |
      |                            |                            |
      |  5. Join the call to       |                            |
      |     the conference bridge  |                            |
      |                            |                            |

    There is no API endpoint to join a conference. A call joins when its flow
    runs the conference_join action.

    Services Involved:
    • Flow Manager (orchestration)
    • Conference Manager (conference state)
    • Call Manager (call handling)
    • Asterisk / Kamailio (not shown, handles SIP/media)

Flow 5: Real-Time Event Notification
-------------------------------------

This flow shows how real-time events reach clients via WebSocket.

.. code::

    Real-Time Call Status Updates:

    1. Client Subscribes:

    Client (Browser)        API Gateway (WebSocket)    Backend Services
        |                           |                       |
        |  WebSocket Connect        |                       |
        +-------------------------->|                       |
        |  wss://api.voipbin.net    |                       |
        |  /v1.0/ws?token=eyJhb...  |                       |
        |                           |  Validate JWT         |
        |                           |  → customer_id: <id>  |
        |                           |                       |
        |  Subscribe                |                       |
        |  {                        |                       |
        |    "type": "subscribe",   |                       |
        |    "topics": [            |                       |
        |      "customer_id:<your   |                       |
        |       customer id>:call"  |                       |
        |    ]                      |                       |
        |  }                        |                       |
        +-------------------------->|                       |
        |                           |  Register             |
        |                           |  subscription         |
        |                           |                       |

    2. Event Occurs:

    Webhook Manager             RabbitMQ              API Gateway (WS)      Client
        |                           |                       |                  |
        |  Call status changed      |                       |                  |
        |  (progressing)            |                       |                  |
        |                           |                       |                  |
        |  Publish event            |                       |                  |
        +-------------------------->|                       |                  |
        |  type: call_progressing   |                       |                  |
        |  data: the call           |                       |                  |
        |                           |                       |                  |
        |                           |  Route by customer    |                  |
        |                           |  and agent            |                  |
        |                           +---------------------->|                  |
        |                           |                       |  Match topic     |
        |                           |                       |  filter          |
        |                           |                       |                  |
        |                           |                       |  Push to client  |
        |                           |                       +----------------->|
        |                           |                       |                  |
        |                           |                       |  {               |
        |                           |                       |    "event_type": |
        |                           |                       |    "call_        |
        |                           |                       |    progressing", |
        |                           |                       |    "id":         |
        |                           |                       |    "call-789",   |
        |                           |                       |    "status":     |
        |                           |                       |    "progressing",|
        |                           |                       |    ...           |
        |                           |                       |  }               |

    Latency: < 100ms from event to client notification

Flow 6: Error Handling Flow
----------------------------

This flow demonstrates how errors reach the client.

.. code::

    Failed Requests:

    1. Temporary Error (No Automatic Retry):

    API Gateway         Call Manager        Database
        |                   |                   |
        |  RPC: Create Call |                   |
        +------------------>|                   |
        |                   |  Insert the call  |
        |                   +------------------>|
        |                   |                   X  Connection lost
        |                   |                   |
        |                   |  ← Error          |
        |                   |<------------------+
        |                   |                   |
        |  Error 5xx        |  No automatic     |
        |<------------------+  retry            |
        |                   |                   |

    2. Permanent Error (No Retry):

    API Gateway         Call Manager        Billing Manager
        |                   |                   |
        |  RPC: Create Call |                   |
        +------------------>|                   |
        |                   |  Check balance    |
        |                   +------------------>|
        |                   |                   |
        |                   |  Insufficient     |
        |                   |  balance          |
        |                   |<------------------+
        |                   |                   |
        |  Error 402        |  Don't retry      |
        |  Payment Required |  (permanent error)|
        |<------------------+                   |
        |                   |                   |

    Error Categories:
    • Transient → Retry read requests from the client (5xx, or 429 after Retry-After).
      After a 5xx on a create request, check with GET first: the resource can exist
    • Permanent → Don't retry (400 invalid data, 403 permissions)
    • Business → Return error (402 insufficient balance)

Performance Optimization
------------------------

VoIPBin optimizes flow performance through several techniques:

**Parallel Processing**

.. code::

    Sequential vs Parallel:

    Sequential (Slow):           Parallel (Fast):
    +----------+                 +----------+
    | Task A   | 50ms            | Task A   | 50ms
    +----+-----+                 +----+-----+
         |                            |
         v                            |
    +----------+                      |
    | Task B   | 50ms                 +-------------+
    +----+-----+                      |             |
         |                            v             v
         v                        +----------+ +----------+
    +----------+                  | Task B   | | Task C   |
    | Task C   | 50ms             | 50ms     | | 50ms     |
    +----------+                  +----------+ +----------+

    Total: 150ms                 Total: 100ms (1.5x faster)

**Caching Strategy**

.. code::

    Without Cache:               With Cache:
    Every request → DB           First request → DB
    Query time: 10ms             Query time: 10ms
                                 Cache for 24 hours

                                 Subsequent requests → Cache
                                 Query time: 2ms

    1000 requests = 10s          1000 requests = 2s (5x faster)

**Connection Pooling**

.. code::

    No Pooling:                  With Pooling:
    Each request:                Each request:
    • Connect: 20ms              • Get from pool: 1ms
    • Query: 10ms                • Query: 10ms
    • Disconnect: 5ms            • Return to pool: 1ms
    Total: 35ms                  Total: 12ms (3x faster)

Best Practices for Developers
------------------------------

**When Integrating with VoIPBin:**

1. **Always Include Authentication**
   - Include the JWT token in the Authorization header, or the access key in the ``accesskey`` query parameter
   - Handle 401 responses (log in again with ``POST /auth/login``, a login token is valid for 7 days)

2. **Handle Asynchronous Operations**
   - Many operations are asynchronous
   - Use webhooks or WebSocket for notifications
   - Poll with reasonable intervals if needed

3. **Implement Retry Logic**
   - Retry read requests (``GET``) on 5xx errors
   - After a 5xx on a create request, check with ``GET`` first: the resource can already exist
   - Use exponential backoff
   - Don't retry on 4xx errors, except a 429 (wait for the ``Retry-After`` time; without that header, read ``error.reason`` first)

4. **Subscribe to Events**
   - Use WebSocket for real-time updates
   - Configure webhooks for important events
   - Handle duplicate events gracefully

5. **Optimize Requests**
   - Use pagination for lists (``page_size``, ``page_token``)
   - Cache responses when appropriate

6. **Monitor Performance**
   - Track response times
   - Alert on high error rates
   - Monitor webhook delivery

Debugging Request Flows
------------------------

**Using Correlation IDs:**

.. code::

    Request Tracing:

    1. Client sends request with X-Request-Id header (optional):
       POST /v1.0/calls
       X-Request-Id: req-abc-123

       Allowed: up to 64 characters of A-Z, a-z, 0-9, "_" and "-".
       Otherwise the API Gateway generates a new ID.

    2. API Gateway returns the ID in the response header:
       X-Request-Id: req-abc-123

    3. An error response also has the ID in the body:
       {
         "error": {
           "status": "PERMISSION_DENIED",
           "reason": "PERMISSION_DENIED",
           "message": "You do not have permission to access this resource.",
           "request_id": "req-abc-123"
         }
       }

    4. Include this ID when you report a problem

**Common Issues:**

.. code::

    Issue: 401 Unauthorized
    → Check JWT token or access key validity
    → Ensure token not expired

    Issue: 403 Forbidden
    → The resource belongs to another customer, or your permission is not enough
    → Check the "reason" field of the error body

    Issue: 404 Not Found
    → Verify resource exists

    Issue: 500 Internal Server Error
    → Backend service error
    → Report the request_id of the error body
    → May require retry

    Issue: Slow Response
    → Check cache hit rate
    → Review database query performance
    → Monitor service health

Summary
-------

VoIPBin's request flows are designed for:

* **Performance**: Caching, connection pooling, parallel processing
* **Reliability**: Retry logic, circuit breakers, health checks
* **Scalability**: Stateless services, horizontal scaling, queue-based communication
* **Observability**: Request IDs, Prometheus metrics, comprehensive logging
* **Security**: Gateway authentication, authorization checks, HTTPS for API requests

Understanding these flows helps developers build efficient integrations and troubleshoot issues effectively.
