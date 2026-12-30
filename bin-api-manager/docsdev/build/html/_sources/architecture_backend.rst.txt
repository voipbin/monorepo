.. _architecture-backend:

Backend Microservices
======================

.. note:: **AI Context**

   This page describes VoIPBin's Go microservices, their organization by domain, the API gateway (bin-api-manager), and special service architectures (pipecat hybrid Go/Python, sentinel container monitoring). Relevant when an AI agent needs to understand which service handles a specific domain, the routing table from HTTP endpoints to backend services, or the authentication/authorization flow.

VoIPBin's backend consists of specialized Go microservices organized into functional domains. Each service owns its specific business logic and communicates with others through a message queue, enabling independent scaling, deployment, and development.

Microservices Organization
---------------------------

Services are organized by functional domain:

.. code::

    VoIPBin Microservices Architecture

    +-------------------------------------------------------------+
    |                   Communication Services                    |
    +-------------------------------------------------------------+
    |  bin-call-manager        |  Call lifecycle and routing      |
    |  bin-conference-manager  |  Conference bridge management    |
    |  bin-message-manager     |  SMS and MMS messaging           |
    |  bin-talk-manager        |  Real-time chat                  |
    |  bin-email-manager       |  Email sending                   |
    |  bin-transfer-manager    |  Call transfer operations        |
    |  bin-webchat-manager     |  Website chat widgets, sessions  |
    +-------------------------------------------------------------+

    +-------------------------------------------------------------+
    |                      AI Services                            |
    +-------------------------------------------------------------+
    |  bin-ai-manager          |  AI assistants and processing    |
    |  bin-transcribe-manager  |  Speech-to-text transcription    |
    |  bin-tts-manager         |  Text-to-speech synthesis        |
    |  bin-pipecat-manager     |  Real-time AI voice (Go/Python)  |
    |  bin-rag-manager         |  Retrieval-augmented generation  |
    |  bin-interpret-manager   |  Real-time voice interpretation  |
    +-------------------------------------------------------------+

    +-------------------------------------------------------------+
    |                    Workflow Services                        |
    +-------------------------------------------------------------+
    |  bin-flow-manager        |  Call flow and IVR orchestration |
    |  bin-queue-manager       |  Call queue management           |
    |  bin-campaign-manager    |  Outbound campaign automation    |
    |  bin-outdial-manager     |  Outbound dialing targets        |
    |  bin-conversation-manager|  Conversation tracking           |
    +-------------------------------------------------------------+

    +-------------------------------------------------------------+
    |                   Management Services                       |
    +-------------------------------------------------------------+
    |  bin-agent-manager       |  Agent state and presence        |
    |  bin-billing-manager     |  Usage tracking and billing      |
    |  bin-customer-manager    |  Customer and API key management |
    |  bin-contact-manager     |  Customer contact records        |
    |  bin-webhook-manager     |  Webhook delivery                |
    |  bin-storage-manager     |  File, media, and recordings     |
    |  bin-number-manager      |  Phone number management         |
    |  bin-tag-manager         |  Customer tag management         |
    |  bin-timeline-manager    |  Per-resource timeline events    |
    |  bin-push-manager        |  Agent push device tokens        |
    +-------------------------------------------------------------+

    +-------------------------------------------------------------+
    |                  Integration Services                       |
    +-------------------------------------------------------------+
    |  bin-schedule-manager    |  Internal job scheduler          |
    |  bin-poppy-manager       |  Personal Agent Protocol (Poppy) |
    |  bin-hook-manager        |  External webhook gateway        |
    |  bin-sentinel-manager    |  Asterisk container monitoring   |
    |  bin-route-manager       |  Call routing and providers      |
    |  bin-registrar-manager   |  SIP registration management     |
    |  bin-direct-manager      |  Direct hash to resource mapping |
    +-------------------------------------------------------------+

Service Characteristics
-----------------------

Each microservice follows these design principles:

**Domain Isolation**

.. code::

    Service Boundary:

    +----------------------------------------+
    |         bin-call-manager               |
    |                                        |
    |  +----------------------------------+  |
    |  |   Domain Logic (Call Handling)   |  |
    |  +----------------------------------+  |
    |                                        |
    |  +----------------------------------+  |
    |  |   Data Access (Call Records)     |  |
    |  +----------------------------------+  |
    |                                        |
    |  +----------------------------------+  |
    |  |   RPC Handlers (Message Queue)   |  |
    |  +----------------------------------+  |
    +----------------------------------------+

* **Single Responsibility**: Each service owns one specific domain
* **Encapsulated Logic**: Business rules contained within the service
* **Data Ownership**: Service owns its database tables and schema
* **Clear Boundaries**: Well-defined interfaces and APIs

**Technology Stack**

Backend services share a common technology stack:

* **Language**: Go (Golang) 1.27
* **HTTP Framework**: Gin for REST endpoints (when needed)
* **Database**: MySQL 8.0 via database/sql and squirrel for most services. The document search data of bin-rag-manager and the event history of bin-timeline-manager are kept in separate data stores
* **Cache**: Redis 7.0 via go-redis (when needed)
* **Message Queue**: RabbitMQ via bin-common-handler
* **Logging**: Structured logging with logrus
* **Monitoring**: Prometheus metrics

**Common Structure**

Most services follow a consistent directory structure:

.. code::

    bin-<service>-manager/
    +-- cmd/
    |   +-- <service>-manager/
    |       +-- main.go                 # Entry point
    +-- pkg/
    |   +-- <domain>handler/            # Business logic
    |   +-- dbhandler/                  # Database operations
    |   +-- cachehandler/               # Redis operations
    |   +-- listenhandler/              # RabbitMQ RPC handlers
    +-- models/
    |   +-- <resource>/                 # Data models
    +-- go.mod                          # Dependencies

API Gateway - bin-api-manager
------------------------------

The API Gateway serves as the single entry point for all external requests, handling authentication, authorization, and request routing to backend services.

**Gateway Responsibilities**

.. code::

    API Gateway Layer:

    External Clients
    (Web, Mobile, Server)
         |
         | HTTPS
         v
    +----------------------------------------+
    |        bin-api-manager                 |
    |                                        |
    |  1. +----------------------------+     |
    |     |  Authentication (JWT, key) |     |
    |     +----------------------------+     |
    |                                        |
    |  2. +----------------------------+     |
    |     |  Rate Limiting / Throttling|     |
    |     +----------------------------+     |
    |                                        |
    |  3. +-----------------------------+    |
    |     |  Authorization (Permissions)|    |
    |     +-----------------------------+    |
    |                                        |
    |  4. +----------------------------+     |
    |     |  Request Routing (RabbitMQ)|     |
    |     +----------------------------+     |
    |                                        |
    |  5. +----------------------------+     |
    |     |  Response Aggregation      |     |
    |     +----------------------------+     |
    +----------------------------------------+
         |
         | RabbitMQ RPC
         v
    Backend Services

**Authentication Flow**

.. code::

    JWT Authentication:

    Client                    API Gateway              Backend Service
      |                            |                          |
      |  POST /auth/login          |                          |
      +--------------------------->>                          |
      |  {username, password}      |                          |
      |                            |                          |
      |                            |  RPC: verify credentials |
      |                            +------------------------->>
      |                            <<-------------------------+
      |  JWT Token                 |                          |
      <<---------------------------+                          |
      |                            |                          |
      |                            |                          |
      |  GET /calls?token=xyz      |                          |
      +--------------------------->>                          |
      |                            |  1. Validate JWT         |
      |                            |  2. Extract customer_id  |
      |                            |  3. Check permissions    |
      |                            |                          |
      |                            |  RPC: GetCalls(ctx)      |
      |                            +------------------------->>
      |                            |                          |
      |                            |  [Call List]             |
      |                            <<-------------------------+
      |                            |                          |
      |  [Call List]               |  4. Return response      |
      <<---------------------------+                          |
      |                            |                          |

**Authentication Components:**

* **JWT Validation**: Validates token signature and expiration (a login token is valid for 7 days)
* **Access Key Validation**: Accepts an access key in the ``accesskey`` query parameter and rejects an expired or deleted key
* **Customer Extraction**: Extracts customer_id from the JWT claims or the access key
* **Permission Check**: Verifies user has required permissions
* **Customer Scope**: Sends the customer_id in the RPC request when the backend needs it

**Authorization Pattern**

VoIPBin checks API permissions at the API Gateway:

.. code::

    Authorization Check:

    +-----------------------------------------------------+
    |              bin-api-manager (Gateway)              |
    |                                                     |
    |  1. Fetch Resource                                  |
    |     +-------> bin-call-manager.GetCall(call_id)     |
    |     |                                               |
    |  2. Check Authorization                             |
    |     |  if call.customer_id != jwt.customer_id:      |
    |     |      return 403 PERMISSION_DENIED             |
    |     |                                               |
    |  3. Return Resource                                 |
    |     +-------> return call                           |
    |                                                     |
    +-----------------------------------------------------+

    +-----------------------------------------------------+
    |           bin-call-manager (Backend)                |
    |                                                     |
    |  o NO authentication logic                          |
    |  o NO API permission check                          |
    |  o Just process RPC requests                        |
    |  o Return requested data                            |
    |                                                     |
    +-----------------------------------------------------+

**Key Authorization Principles:**

* **Gateway-Only Auth**: JWTs, access keys, and API permissions are checked in bin-api-manager
* **Fetch-Then-Check**: Fetch resource first, then verify ownership
* **Return 403**: Return 403 ``PERMISSION_DENIED`` when the resource belongs to another customer, and 404 when the resource does not exist. Some resources, such as contact cases, return 404 in both cases
* **Backend Trust**: Backend services trust the gateway for API permissions. Some also check that a referenced resource belongs to the same customer

**Request Routing**

The gateway routes requests to appropriate backend services:

.. code::

    Routing Decision:

    HTTP Request          Gateway Router          Backend Service
        |                      |                        |
        |  GET /v1.0/calls     |                        |
        +--------------------->>                        |
        |                      |  Parse: "calls"        |
        |                      |  -> bin-call-manager   |
        |                      |                        |
        |                      |  RPC Request           |
        |                      +----------------------->>
        |                      |                        |
        |                      |  RPC Response          |
        |                      <<-----------------------+
        |                      |                        |
        |  JSON Response       |                        |
        <<---------------------+                        |
        |                      |                        |

**Routing Table:**

===================================  ===========================
HTTP Endpoint                        Backend Service
===================================  ===========================
/v1.0/calls                          bin-call-manager
/v1.0/conferences                    bin-conference-manager
/v1.0/messages                       bin-message-manager
/v1.0/service_agents/talk_chats      bin-talk-manager
/v1.0/emails                         bin-email-manager
/v1.0/agents                         bin-agent-manager
/v1.0/queues                         bin-queue-manager
/v1.0/campaigns                      bin-campaign-manager
/v1.0/outdials                       bin-outdial-manager
/v1.0/flows                          bin-flow-manager
/v1.0/conversations                  bin-conversation-manager
/v1.0/billings                       bin-billing-manager
/v1.0/customer                       bin-customer-manager
/v1.0/transcribes                    bin-transcribe-manager
/v1.0/numbers                        bin-number-manager
/v1.0/routes                         bin-route-manager
/v1.0/tags                           bin-tag-manager
/v1.0/storage_account                bin-storage-manager
/v1.0/transfers                      bin-transfer-manager
/v1.0/service_agents/push_devices    bin-push-manager
/v1.0/service_agents/me/push_*       bin-push-manager
===================================  ===========================

.. note::

   Webhook event delivery does not have a dedicated ``/v1.0/webhooks`` CRUD endpoint. Webhook URL and method are configured on the customer resource (``PUT /v1.0/customer``), and bin-webhook-manager handles asynchronous delivery of events to that configured endpoint. See :ref:`Webhook Overview <webhook-overview>`.

.. note:: **AI Implementation Hint**

   All API requests go through the single gateway at ``https://api.voipbin.net/v1.0/``. The routing table above shows the backend service for common endpoint paths. Authentication (JWT or Access Key) and API permission checks happen in bin-api-manager. Some backend services also check that a referenced resource belongs to the same customer.

Special Service Architectures
-----------------------------

Some services have unique architectures that differ from the standard microservice pattern:

**bin-pipecat-manager (Hybrid Go/Python)**

This service combines Go and Python for AI-powered voice conversations:

.. code::

    Hybrid Architecture:

    +------------------------------------------------------------+
    |                  bin-pipecat-manager                       |
    |                                                            |
    |   Go Service (Port 8001)         Python Service (Port 8000)|
    |   +---------------------+        +---------------------+   |
    |   | o RabbitMQ RPC      |  HTTP  | o FastAPI server    |   |
    |   | o WebSocket server  |<------>| o Pipecat pipelines |   |
    |   | o Session lifecycle |        | o STT/LLM/TTS       |   |
    |   | o Asterisk media    |        | o Tool execution    |   |
    |   +----------+----------+        +---------------------+   |
    |              |                                             |
    +--------------|---------------------------------------------+
                   |
                   | WebSocket (16kHz PCM)
                   v
              Asterisk PBX

    Audio Flow:
    Asterisk (16kHz) --websocket--> Go --websocket/protobuf--> Python
                                        <-----------------------
    STT -> LLM -> TTS pipeline executed in Python/Pipecat

**Key Features:**

* **Dual Runtime**: Go for infrastructure, Python for AI pipelines
* **Protobuf Frames**: Efficient audio frame serialization
* **Sample Rate**: Audio between Asterisk and the AI pipeline is 16kHz. Go resamples pipeline output that has another rate
* **Tool Calling**: LLM can invoke VoIP functions (connect_call, send_email)

**bin-sentinel-manager (Container Monitoring)**

This service monitors the lifecycle of the Asterisk containers:

.. code::

    Container Monitoring:

    +------------+  +------------+  +------------+
    | asterisk-  |  | asterisk-  |  | asterisk-  |
    |   call     |  | conference |  | registrar  |
    +------+-----+  +------+-----+  +------+-----+
           |               |               |
           +---------------+---------------+
                           |
                           | Container start / stop
                           v
           +-------------------------------+
           |     bin-sentinel-manager      |
           |                               |
           |  o Container watch            |
           |  o Event publishing           |
           +---------------+---------------+
                           |
                           | RabbitMQ Events
                           v
                 +-------------------+
                 |  bin-call-manager |
                 |  (SIP Recovery)   |
                 +-------------------+

**Key Features:**

* **Container Watch**: Watches the Asterisk call, conference, and registrar containers
* **Event Publishing**: Publishes ``container_started`` and ``container_died`` events to other services via RabbitMQ
* **Prometheus Metrics**: Exports container state change counters
* **SIP Session Recovery**: Enables call-manager to recover sessions when an Asterisk call container stops. See :ref:`RTC Architecture <architecture-rtc>` for which calls can be recovered

**bin-hook-manager (Webhook Gateway)**

This service receives external webhooks and routes them internally:

.. code::

    External Webhook Flow:

    External Provider                       VoIPBin Internal
    (Telnyx, Twilio, Paddle)                Services
         |                                      |
         | HTTPS POST                           |
         | /v1.0/messages/<provider>            |
         v                                      |
    +-----------------+                         |
    | bin-hook-manager|                         |
    |                 |   RabbitMQ              |
    | o Validate      +------------------------>| bin-message-manager
    | o Parse         |                         | bin-email-manager
    | o Route         |                         | bin-conversation-manager
    |                 |                         | bin-billing-manager
    +-----------------+                         |

**Key Features:**

* **Public Endpoint**: Receives webhooks from external providers
* **Message Routing**: Forwards to internal services via RabbitMQ
* **Provider Support**: Handles Telnyx and Twilio delivery notifications (the Twilio signature is checked by the message service)
* **Thin Proxy**: No business logic, just routing

Service Independence
--------------------

VoIPBin's microservices architecture enables true service independence:

**Independent Deployment**

.. code::

    Service Deployment:

    +--------------+  +--------------+  +--------------+
    |  Service A   |  |  Service B   |  |  Service C   |
    |  v1.2.3      |  |  v2.0.1      |  |  v1.5.0      |
    +------+-------+  +------+-------+  +------+-------+
           |                 |                 |
           |                 |  Deploy v2.1.0  |
           |                 |  (no impact)    |
           |                 v                 |
           |          +--------------+         |
           |          |  Service B   |         |
           |          |  v2.1.0      |         |
           |          +--------------+         |
           |                 |                 |
           +-----------------+-----------------+
                       Message Queue

* **Independent Updates**: A service can be updated without redeploying the others
* **Version Independence**: Each service has its own version
* **Quick Rollback**: Easy to revert problematic deployments

**Independent Scaling**

.. code::

    Horizontal Scaling:

    Normal Load:              High Call Load:
    +----------+              +----------+ +----------+ +----------+
    |   Call   |              |   Call   | |   Call   | |   Call   |
    |  Manager |              | Manager  | | Manager  | | Manager  |
    |   x1     |              |   x1     | |   x2     | |   x3     |
    +----------+              +----------+ +----------+ +----------+
    +----------+              +----------+
    |   SMS    |              |   SMS    |
    |  Manager |              |  Manager |
    |   x1     |              |   x1     |
    +----------+              +----------+

    Scale only what needs scaling

* **Targeted Scaling**: Scale only services experiencing load
* **Cost Optimization**: Don't over-provision underutilized services
* **Resource Efficiency**: Better resource utilization

**Independent Development**

.. code::

    Development Isolation:

    Team A              Team B              Team C
       |                   |                   |
       |  bin-call-        |  bin-flow-        |  bin-ai-
       |  manager          |  manager          |  manager
       |                   |                   |
       |  o Go codebase    |  o Go codebase    |  o Go codebase
       |  o Own git        |  o Own git        |  o Own git
       |    branch         |    branch         |    branch
       |  o Own CI/CD      |  o Own CI/CD      |  o Own CI/CD
       |  o Own tests      |  o Own tests      |  o Own tests
       |                   |                   |
       +-------------------+-------------------+
              Coordinate only via:
              o Message contracts
              o Database schema
              o API contracts

* **Team Autonomy**: Teams work independently
* **Faster Development**: No coordination bottleneck
* **Technology Flexibility**: Can use different libraries
* **Clear Ownership**: Each team owns specific domains

Service Communication Patterns
-------------------------------

Services communicate primarily through RabbitMQ RPC:

**Synchronous RPC (Request-Response)**

.. code::

    RPC Communication:

    API Gateway                RabbitMQ              Call Manager
         |                         |                      |
         |  1. Call Request        |                      |
         +------------------------>>                      |
         |  Queue: bin-manager.    |                      |
         |    call-manager.request |                      |
         |                         |  2. Dequeue Request  |
         |                         +--------------------->>
         |                         |                      |
         |                         |  3. Process Request  |
         |                         |      (create call)   |
         |                         |                      |
         |                         |  4. Send Response    |
         |                         <<---------------------+
         |  5. Response            |                      |
         <<------------------------+                      |
         |                         |                      |

**Asynchronous Events (Pub/Sub)**

.. code::

    Event Broadcasting:

    Call Manager          RabbitMQ Exchange        Subscribers
         |                      |                       |
         |  1. call_hangup      |                       |
         |  (publish event)     |                       |
         +--------------------->>                       |
         |                      |                       |
         |                      |  2. Broadcast         |
         |                      |      to all           |
         |                      +----------+------------+
         |                      |          |            |
         |                      |          v            v
         |                      |    +----------+ +----------+
         |                      |    | Billing  | | Campaign |
         |                      |    | Manager  | | Manager  |
         |                      |    +----------+ +----------+
         |                      |                       |
         |                      |    Process event      |
         |                      |    independently      |

**Communication Patterns Used:**

* **RPC (Synchronous)**: For request-response operations (GET, POST, PUT, DELETE)
* **Pub/Sub (Asynchronous)**: For event notifications (``call_created``, ``message_created``)
* **Webhooks**: For external system notifications
* **WebSocket**: For real-time client updates

Service Discovery and Configuration
------------------------------------

VoIPBin uses a hybrid approach for service discovery:

**Queue-Based Discovery**

.. code::

    Service Registration:

    +------------------------------------------------+
    |            RabbitMQ Queue Naming               |
    |                                                |
    |  bin-manager.<service>-manager.request         |
    |                                                |
    |  Examples:                                     |
    |  o bin-manager.call-manager.request            |
    |  o bin-manager.conference-manager.request      |
    |  o bin-manager.message-manager.request         |
    |                                                |
    |  Services listen on their named queues         |
    |  Clients send to known queue names             |
    +------------------------------------------------+

* **Convention-Based**: Queue names follow predictable pattern
* **No Registry**: No central service registry needed
* **Self-Registering**: Services create queues on startup
* **Load Balanced**: Multiple instances share same queue

**Configuration Management**

Services receive configuration through multiple sources:

.. code::

    Configuration Sources:

    +----------------+
    |   Service      |
    +----+-----------+
         |
         +-------> Environment Variables
         |       o Database connection
         |       o RabbitMQ address
         |       o Redis address
         |
         +-------> Command-Line Flags
         |       o Port number
         |       o Log level
         |
         +-------> Database
         |       o Feature flags
         |       o Business logic config
         |
         +-------> Database
                 o Dynamic configuration
                 o Customer-specific settings

Health Monitoring
-----------------

The API gateway exposes a liveness endpoint:

.. code::

    Health Check:

    Client                         API Gateway
         |                              |
         |  GET /ping                   |
         +----------------------------->>
         |                              |
         |  200 OK {"message": "pong"}  |
         <<-----------------------------+
         |                              |

**Health Check Components:**

* **Liveness**: ``GET https://api.voipbin.net/ping`` returns ``{"message": "pong"}`` without authentication
* **No Dependency Checks**: ``/ping`` does not check the database, the cache, or the message queue

Error Handling and Resilience
------------------------------

Services implement multiple resilience patterns:

**Circuit Breaker**

.. code::

    Circuit Breaker States:

    Closed (Normal)         Open (Failed)          Half-Open (Testing)
         |                       |                       |
         |  Requests pass        |  Requests rejected    |  Limited requests
         |  through              |  immediately          |  allowed
         |                       |                       |
         |  ------------>        |  --------X            |  ------------>
         |                       |                       |
         |  If failures          |  After timeout        |  If success
         |  exceed threshold     |  period               |  threshold met
         |                       |                       |
         +---------------------->>                       |
                                 <<----------------------+
                                 |                       |
                                 +---------------------->>
                                   If still failing      |
                                                         |
                                                         +------> Closed

* **Prevent Cascade Failures**: Stop calling failed services
* **Fast Fail**: Return error immediately when circuit open
* **Auto-Recovery**: Periodically test if service recovered

**Retry with Backoff**

.. code::

    Event Processing Retry:

    Attempt 1: Immediate
         |
         | Failed
         v
    Attempt 2: Wait 5s
         |
         | Failed
         v
    Attempt 3: Wait 30s
         |
         | Failed
         v
    Attempt 4: Wait 120s
         |
         | Failed
         v
    Drop the event, log the error

* **Event Processing**: A service retries a failed event up to 3 times with an increasing wait
* **Webhook Delivery**: Up to 3 attempts, 1 second apart, on a connection failure or a 5xx response
* **RPC Calls**: Not retried automatically. The caller gets the error
* **Idempotency**: Ensure operations safe to retry

**Timeouts**

All RPC calls have strict timeouts:

* **Default Timeout**: 3 seconds for most operations
* **Long Operations**: 30 to 60 seconds for slow operations (for example, MMS sending, AI summaries, and file creation), and 300 seconds for recording file downloads
* **Per-Call Timeout**: Each RPC call has its own timeout. The timeout is not passed to the next service

Deployment Architecture
-----------------------

Each service runs in its own Docker container:

.. code::

    Service Containers:

    +------------------+  +------------------+  +------------------+
    | bin-api-manager  |  | bin-call-manager |  | bin-flow-manager |  ...
    +--------+---------+  +--------+---------+  +--------+---------+
             |                     |                     |
             +---------------------+---------------------+
                                   |
                                   v
    +--------------------------------------------------------------+
    |                     Shared Resources                         |
    |       o MySQL           o Redis           o RabbitMQ         |
    +--------------------------------------------------------------+

**Deployment Characteristics:**

* **Container-Based**: Each service runs in Docker containers
* **Separate Images**: Each service has its own image and is deployed on its own
* **Automatic Restart**: A failed container is restarted automatically

See :ref:`Deployment Architecture <architecture-deployment>` for details.

Monitoring and Observability
-----------------------------

Comprehensive monitoring across all services:

**Metrics Collection**

.. code::

    Metrics Pipeline:

    Services                Prometheus              Grafana
    (all services)              |                      |
         |                      |                      |
         |  Expose /metrics     |                      |
         |  endpoint            |                      |
         |                      |                      |
         |  Scrape every 15s    |                      |
         +--------------------->>                      |
         |                      |                      |
         |                      |  Time-series DB      |
         |                      |  stores metrics      |
         |                      |                      |
         |                      |  Query metrics       |
         |                      +--------------------->>
         |                      |                      |
         |                      |  Visualize           |
         |                      |  dashboards          |
         |                      |                      |

**Key Metrics:**

* **Request Rate**: Requests per second per service
* **Error Rate**: Failed requests percentage
* **Latency**: P50, P95, P99 response times
* **Resource Usage**: CPU, memory, disk per service
* **Queue Depth**: RabbitMQ queue backlogs
* **Database Connections**: Active connections per service

**Logging**

All services use structured logging:

.. code::

    {
      "timestamp": {"seconds": 1768910400},
      "severity": "DEBUG",
      "message": "Creating a new call. call_id: abc-123-def",
      "func": "Create",
      "id": "abc-123-def",
      "customer_id": "customer-789"
    }

* **Structured Format**: JSON logs for easy parsing
* **Centralized Collection**: All logs aggregated in one place
* **Searchable**: Full-text search across all services
* **Request IDs**: The API gateway returns an ``X-Request-Id`` header on every response

Best Practices
--------------

VoIPBin's backend follows these best practices:

**Service Design:**

* One service, one responsibility
* Services communicate via messages, not direct calls
* Shared database, but logical isolation by tables
* Idempotent operations for safe retries

**Error Handling:**

* Always return errors, never panic
* Use context for timeouts and cancellation
* Implement circuit breakers for external dependencies
* Log errors with full context

**Performance:**

* Use connection pooling for database and Redis
* Implement caching for frequently accessed data
* Use batch operations where possible
* Monitor and optimize hot paths

**Security:**

* No JWT or access key checks in backend services
* Trust the API gateway for API permission decisions
* Validate all inputs at service boundaries
* Use parameterized queries to prevent SQL injection

**Testing:**

* Unit tests for business logic
* Integration tests with mock dependencies
* End-to-end tests for critical flows
* Load tests before production deployment
