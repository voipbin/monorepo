.. _architecture-deployment:

Deployment Architecture
=======================

.. note:: **AI Context**

   This page describes how the parts of VoIPBin are packaged and connected: service containers, VoIP components, the database, the cache, and the message queue. Relevant when an AI agent needs to understand which component does what. To run your own instance, see :ref:`Installation <self-hosting-main>`.

VoIPBin runs as a set of Docker containers. Each backend service has its own container image and connects to the other services through a message queue.

Infrastructure Overview
-----------------------

.. code::

    VoIPBin Components:

         API Clients                        SIP / WebRTC Clients
              |                                      |
              | HTTPS / WSS                          | SIP, RTP
              v                                      v
    +--------------------+              +--------------------------+
    |  API Gateway       |              |  VoIP Components         |
    |  (bin-api-manager) |              |  o Kamailio              |
    +---------+----------+              |  o RTPEngine             |
              |                         |  o Asterisk              |
              |                         +------------+-------------+
              |                                      |
              v                                      v
    +--------------------------------------------------------------+
    |                   Message Queue (RabbitMQ)                   |
    +-------------------------------+------------------------------+
                                    |
                                    v
    +--------------------------------------------------------------+
    |                      Backend Services                        |
    |     (call, flow, AI, message, billing, and other services)   |
    +-------------------------------+------------------------------+
                                    |
                                    v
    +--------------------------------------------------------------+
    |            MySQL (database)      Redis (cache)               |
    +--------------------------------------------------------------+

Service Containers
------------------

* **One Image per Service**: Each backend service is built and deployed on its own
* **Configuration**: Services read their settings from environment variables or command-line flags at startup
* **Metrics**: Go services expose Prometheus metrics
* **Liveness**: ``GET https://api.voipbin.net/ping`` returns ``{"message": "pong"}`` without authentication

Service Scaling
---------------

Instances of the same service read from the same request queue, so RabbitMQ shares the requests between them. A new instance needs no change in the other services.

VoIP Infrastructure
-------------------

* **Kamailio**: SIP proxy. It receives SIP signaling and routes it to Asterisk
* **Asterisk**: Media server. It handles calls, conferences, and SIP registration
* **RTPEngine**: Media proxy. It relays RTP between the caller and Asterisk

See :ref:`RTC Architecture <architecture-rtc>` for details.

Data and Messaging
------------------

* **MySQL**: Stores resources such as calls, flows, and agents
* **Redis**: Caches frequently used records
* **RabbitMQ**: Carries RPC requests and events between services

See :ref:`Data Architecture <architecture-data>` and :ref:`Inter-Service Communication <architecture-communication>` for details.

Deployment Pipeline
-------------------

A change goes through these steps:

1. Run the tests and the linter of the changed service
2. Build the Docker image of the service
3. Deploy the new image of that service

.. note:: **AI Implementation Hint**

   API clients need only the base URL ``https://api.voipbin.net/v1.0/``. The deployment structure on this page does not change how you call the API.
