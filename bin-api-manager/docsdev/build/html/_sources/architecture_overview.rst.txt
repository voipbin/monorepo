.. _architecture-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low -- This is reference documentation describing VoIPBin's system architecture. No API calls are specific to this section.
   * **Cost:** Free. Architecture documentation is informational only; no operations are performed.
   * **Async:** N/A. This section documents the platform structure, not API endpoints.

   This page describes VoIPBin's high-level system architecture, including the three major layers (API gateway, microservices, real-time communication) and core design principles. Relevant when an AI agent needs to understand the overall platform structure, service categories, or technology stack choices.

VoIPBin is a cloud-native Communication Platform as a Service (CPaaS) built on modern microservices architecture. The platform provides comprehensive communication capabilities including PSTN calls, WebRTC, SMS, conferencing, AI-powered features, and workflow orchestration.

VoIPBin is designed from the ground up for scalability, reliability, and developer productivity, enabling businesses to build sophisticated communication solutions through simple API calls.

High-Level System Architecture
-------------------------------

VoIPBin consists of three major architectural layers:

.. code::

    +----------------------------------------------------------------------+
    |                      Client Applications                             |
    |  (Web Apps, Mobile Apps, Server-to-Server Integrations)              |
    +------------------------+---------------------------------------------+
                             | HTTPS/REST API
                             v
    +----------------------------------------------------------------------+
    |                     API Gateway Layer                                |
    |                    (bin-api-manager)                                 |
    |  o Authentication & Authorization                                    |
    |  o Rate Limiting & Throttling                                        |
    |  o Request Routing & Load Balancing                                  |
    +------------------------+---------------------------------------------+
                             | RabbitMQ RPC
                             v
    +----------------------------------------------------------------------+
    |                  Microservices Layer                                 |
    |  +--------------+  +--------------+  +--------------+                |
    |  | Call Manager |  | Flow Manager |  |  AI Manager  |                |
    |  +--------------+  +--------------+  +--------------+                |
    |  +--------------+  +--------------+  +--------------+                |
    |  |Talk Manager  |  | Message Mgr  |  |Queue Manager |                |
    |  +--------------+  +--------------+  +--------------+                |
    |  +--------------+  +--------------+  +--------------+                |
    |  |Agent Manager |  | Billing Mgr  |  |Webhook Mgr   |                |
    |  +--------------+  +--------------+  +--------------+                |
    |                    ... and more services                             |
    +------------------------+---------------------------------------------+
                             |
                             v
    +----------------------------------------------------------------------+
    |              Real-Time Communication Layer                           |
    |  +--------------+  +--------------+  +--------------+                |
    |  |  Kamailio    |  |   Asterisk   |  |  RTPEngine   |                |
    |  | (SIP Proxy)  |  |(Media Server)|  |(Media Proxy) |                |
    |  +--------------+  +--------------+  +--------------+                |
    +----------------------------------------------------------------------+

    +----------------------------------------------------------------------+
    |                  Shared Infrastructure                               |
    |  o MySQL Database  o Redis Cache  o RabbitMQ                         |
    +----------------------------------------------------------------------+

Architectural Layers
--------------------

**1. API Gateway Layer**

The API Gateway (bin-api-manager) serves as the single entry point for all external requests:

* **Authentication**: JWT or access key authentication for all API requests
* **Authorization**: Permission checks based on customer and agent roles
* **Request Routing**: Routes authenticated requests to appropriate backend services via RabbitMQ RPC
* **Protocol Translation**: Converts HTTP/REST to internal RabbitMQ messaging
* **Response Aggregation**: Collects responses from backend services and returns to clients

**2. Microservices Layer**

The main Go microservices, organized by domain:

**Communication Services:**
* bin-call-manager: Call lifecycle and routing
* bin-conference-manager: Conference bridge management
* bin-message-manager: SMS messaging
* bin-talk-manager: Real-time chat

**AI Services:**
* bin-ai-manager: AI assistants, AI calls, and summarization
* bin-transcribe-manager: Speech-to-text processing
* bin-tts-manager: Text-to-speech synthesis

**Workflow Services:**
* bin-flow-manager: Call flow orchestration and IVR
* bin-queue-manager: Call queue management
* bin-campaign-manager: Outbound campaign automation

**Management Services:**
* bin-agent-manager: Agent state and presence
* bin-billing-manager: Usage tracking and billing
* bin-webhook-manager: Webhook delivery
* bin-storage-manager: File and media storage
* bin-push-manager: Agent push device tokens

**3. Real-Time Communication Layer**

See :ref:`RTC Architecture <architecture-rtc>` for detailed information about the VoIP stack.

Core Design Principles
----------------------

VoIPBin is designed around these key architectural principles:

**Microservices Architecture**

.. code::

    Service Isolation:
    +------------+     +------------+     +------------+
    |  Service A |     |  Service B |     |  Service C |
    |            |     |            |     |            |
    |  o Domain  |     |  o Domain  |     |  o Domain  |
    |  o Logic   |     |  o Logic   |     |  o Logic   |
    |  o Data    |     |  o Data    |     |  o Data    |
    +------+-----+     +------+-----+     +------+-----+
           |                  |                  |
           +------------------+------------------+
                    Message Queue (RabbitMQ)

* **Domain Isolation**: Each service owns its domain logic and data
* **Independent Deployment**: Services can be deployed independently
* **Technology Flexibility**: Services can use different technologies as needed
* **Fault Isolation**: Failure in one service doesn't cascade

**Event-Driven Architecture**

.. code::

    Event Flow:
    +--------------+     Event        +--------------+
    |   Service    |----------------> |   Message    |
    |  (Publisher) |                  |    Queue     |
    +--------------+                  +-------+------+
                                              |
                                              +----------------+
                                              |                |
                                              v                v
                                     +------------+   +------------+
                                     | Subscriber |   | Subscriber |
                                     | Service A  |   | Service B  |
                                     +------------+   +------------+

* **Asynchronous Communication**: Services communicate via events
* **Loose Coupling**: Publishers don't know about subscribers
* **Scalability**: Multiple subscribers can process events in parallel
* **Reliability**: A failed event is retried up to 3 times (after 5, 30, and 120 seconds), then dropped

**API Gateway Pattern**

.. code::

    External Request Flow:

    Client App                  API Gateway              Backend Services
        |                           |                           |
        |  HTTPS/REST               |                           |
        +--------------------------->                           |
        |                           |  1. Authenticate          |
        |                           |  2. Authorize             |
        |                           |  3. Route Request         |
        |                           |                           |
        |                           |  RabbitMQ RPC             |
        |                           +--------------------------->
        |                           |                           |
        |                           |  Response                 |
        |                           <---------------------------+
        |  JSON Response            |                           |
        <---------------------------+                           |
        |                           |                           |

* **Single Entry Point**: All external traffic goes through one gateway
* **Security Layer**: Authentication and authorization at the edge
* **Protocol Translation**: HTTP to internal messaging protocols
* **Service Discovery**: Gateway knows the request queue of each service it calls

**Shared Data Layer**

.. code::

    Data Architecture:

    +------------+  +------------+  +------------+
    |  Service   |  |  Service   |  |  Service   |
    |      A     |  |      B     |  |      C     |
    +------+-----+  +-------+----+  +--------+---+
           |                |                |
           +----------------+----------------+
           |                |                |
           v                v                v
    +-------------------------------------------+
    |           Redis Cache (Hot Data)          |
    +-------------------------------------------+
           v                v                v
    +-------------------------------------------+
    |         MySQL Database (Cold Data)        |
    +-------------------------------------------+

* **Shared MySQL**: Main data store for most services
* **Redis Cache**: Fast access to frequently used data
* **Consistent Schema**: Services on the shared database follow common table patterns
* **Transaction Support**: ACID guarantees for critical operations

Communication Channels
----------------------

VoIPBin supports multiple communication channels through dedicated gateways:

**Voice Communication:**

* **PSTN**: Traditional phone calls via carrier integrations
* **WebRTC**: Browser-based voice calls
* **SIP**: Direct SIP trunking for enterprise customers

**Messaging:**

* **SMS**: Text messaging via carrier integrations
* **Chat**: Real-time chat with WebSocket support
* **Email**: Email notifications and campaigns

**AI-Enhanced Communication:**

* **AI Assistants**: Voice-enabled AI agents for customer service
* **Transcription**: Real-time and batch speech-to-text
* **Summarization**: Call summarization and insights
* **Interpretation**: Real-time voice interpretation for two party calls

Integration Capabilities
------------------------

VoIPBin provides multiple integration methods:

**REST API:**

* Comprehensive REST API for all platform features
* OpenAPI/Swagger documentation
* SDKs for multiple languages

**WebSocket:**

* Real-time event streaming
* Bi-directional media streaming
* Live transcription feeds

**Webhooks:**

* Event notifications to external systems
* Automatic retry: up to 3 attempts, 1 second apart, on a connection failure or a 5xx response
* Signature verification for security

Key Architectural Benefits
--------------------------

VoIPBin's architecture is designed to deliver these advantages:

**Scalability**

* **Horizontal Scaling**: Add more service instances to handle increased load
* **Independent Scaling**: Scale only the services that need more capacity

**Reliability**

* **Fault Isolation**: Issues in one service don't affect others
* **Circuit Breakers**: Prevent cascading failures
* **Automatic Restart**: A failed container is restarted automatically
* **SIP Session Recovery**: Answered calls that run a flow on their own can continue when an Asterisk call instance crashes
* **Event Retry**: A service retries a failed event up to 3 times before it drops the event

**Security**

* **API Gateway Security**: All authentication at the edge
* **Service Isolation**: Services communicate via internal network only
* **Encryption**: HTTPS for the REST API, and WSS with DTLS-SRTP for WebRTC calls
* **Credential Protection**: Agent passwords and access keys are stored as hashes

**Developer Productivity**

* **Simple REST API**: Easy to integrate with any application
* **Comprehensive Docs**: Detailed documentation with examples
* **Webhook Events**: Real-time notifications of system events
* **Test Environment**: Sandbox for development and testing
* **SDK Support**: Official SDKs for popular languages

**Operational Excellence**

* **Centralized Logging**: All logs aggregated in one place
* **Metrics & Monitoring**: Prometheus metrics for all services
* **Request IDs**: Every API response carries an ``X-Request-Id`` header
* **Health Checks**: Automated health monitoring
* **Independent Deploys**: Each service is deployed on its own

Service Dependencies
--------------------

VoIPBin services have well-defined dependencies for coordinated operations:

.. code::

    Core Service Dependencies:

    +-----------------------------------------------------------------+
    |                     bin-api-manager                             |
    |                    (API Gateway)                                |
    |  -------------------------------------------------------------  |
    |    Depends on: backend services that own API resources          |
    +-----------------------------------------------------------------+
                                 |
         +-----------------------+-----------------------+
         |                       |                       |
         v                       v                       v
    +-------------+        +-------------+        +-------------+
    |bin-call-mgr |        |bin-flow-mgr |        |bin-ai-mgr   |
    +------+------+        +------+------+        +------+------+
           |                      |                      |
           |                      |                      |
           v                      v                      v
    +-------------+        +-------------+        +-------------+
    |bin-billing  |        |bin-call-mgr |        |bin-transcribe|
    |bin-webhook  |        |bin-queue-mgr|        |bin-call-mgr |
    |bin-number   |        |bin-ai-mgr   |        |bin-pipecat  |
    +-------------+        +-------------+        +-------------+

**Key Dependency Patterns:**

.. code::

    Call Processing Chain:
    bin-call-manager
      +--> bin-flow-manager      (IVR and call flows)
      +--> bin-billing-manager   (usage tracking)
      +--> bin-webhook-manager   (event notifications)
      +--> bin-route-manager     (outbound route selection)
      +--> bin-number-manager    (phone number lookup)

    AI Voice Pipeline:
    bin-pipecat-manager
      +--> bin-ai-manager        (AI configuration and tool execution)
      +--> bin-call-manager      (call media)
      +--> STT, LLM, TTS providers (called from the Python pipeline)

    Flow Orchestration:
    bin-flow-manager
      +--> bin-call-manager      (call actions)
      +--> bin-queue-manager     (queue operations)
      +--> bin-ai-manager        (AI interactions)
      +--> bin-conference-manager (conference bridges)

    Infrastructure Monitoring:
    bin-sentinel-manager
      +--> bin-call-manager      (SIP session recovery events)

**Circular Dependencies:**

Some services call each other in both directions (for example, bin-call-manager and bin-flow-manager). VoIPBin keeps them loosely coupled through:

* **Event-Driven Decoupling**: Services publish events, others subscribe
* **Gateway Orchestration**: API Gateway coordinates cross-service operations
* **RPC Data Access**: A service reads the data of another service through RabbitMQ RPC

Technology Stack
----------------

VoIPBin is built on modern, proven technologies:

**Backend Services:**

* **Language**: Go (Golang) for all microservices, plus Python for the real-time AI voice pipeline
* **API Framework**: Gin for HTTP routing
* **RPC**: RabbitMQ for inter-service communication
* **Database**: MySQL for persistent storage
* **Cache**: Redis for session and hot data

**Real-Time Communication:**

* **SIP Proxy**: Kamailio for SIP routing
* **Media Server**: Asterisk for call processing
* **Media Proxy**: RTPEngine for RTP handling

**Infrastructure:**

* **Container Runtime**: Docker for containerization
* **Monitoring**: Prometheus + Grafana for metrics

**Message Queue:**

* **Broker**: RabbitMQ for async messaging
* **Event Bus**: RabbitMQ pub/sub events; in-process fan-out inside the API gateway for WebSocket delivery

This architecture enables VoIPBin to deliver enterprise-grade communication services at scale while maintaining developer simplicity and operational excellence.
