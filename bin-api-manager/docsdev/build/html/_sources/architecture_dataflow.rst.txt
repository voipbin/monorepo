.. _architecture-dataflow:

Data Flow Diagrams
==================

.. note:: **AI Context**

   This page illustrates end-to-end data flows through VoIPBin for common operations: API request lifecycle, event publishing, WebSocket real-time updates, media streaming (audio pipeline), database write patterns, campaign execution, transcription, and webhook delivery. Relevant when an AI agent needs to trace how a request moves through the system or understand data transformations at each stage.

This section illustrates how data flows through VoIPBin's components for common operations. Understanding these flows helps developers integrate with the platform and troubleshoot issues.

End-to-End Request Flow
-----------------------

Every API request follows a consistent path through the system:

.. code::

    Complete API Request Flow:

    Client          Load Balancer      API Gateway       Backend Service        Database
       |                 |                  |                  |                   |
       | HTTPS Request   |                  |                  |                   |
       +---------------->|                  |                  |                   |
       |                 | TLS Termination  |                  |                   |
       |                 +----------------->|                  |                   |
       |                 |                  |                  |                   |
       |                 |                  | 1. Parse Auth    |                   |
       |                 |                  |    Header        |                   |
       |                 |                  |                  |                   |
       |                 |                  | 2. Validate JWT  |                   |
       |                 |                  |    or AccessKey  |                   |
       |                 |                  |                  |                   |
       |                 |                  | 3. Extract       |                   |
       |                 |                  |    customer_id   |                   |
       |                 |                  |                  |                   |
       |                 |                  | 4. RabbitMQ RPC  |                   |
       |                 |                  +----------------->|                   |
       |                 |                  |                  |                   |
       |                 |                  |                  | 5. Check Redis   |
       |                 |                  |                  |    Cache          |
       |                 |                  |                  +------------------>|
       |                 |                  |                  |                   |
       |                 |                  |                  |<------------------+
       |                 |                  |                  | (cache hit/miss) |
       |                 |                  |                  |                   |
       |                 |                  |                  | 6. Query MySQL   |
       |                 |                  |                  |    (if cache miss)|
       |                 |                  |                  +------------------>|
       |                 |                  |                  |                   |
       |                 |                  |                  |<------------------+
       |                 |                  |                  | Data             |
       |                 |                  |                  |                   |
       |                 |                  |                  | 7. Update Cache  |
       |                 |                  |                  +------------------>|
       |                 |                  |                  |                   |
       |                 |                  |<-----------------+                   |
       |                 |                  | RPC Response     |                   |
       |                 |                  |                  |                   |
       |                 |                  | 8. Check         |                   |
       |                 |                  |    Authorization |                   |
       |                 |                  |    (customer_id) |                   |
       |                 |                  |                  |                   |
       |<----------------+-----------------+                   |                   |
       | JSON Response   |                  |                   |                   |
       |                 |                  |                  |                   |

**Key Data Transformations:**

.. code::

    Data Format at Each Stage:

    1. Client -> API Gateway:
       +------------------------------------------+
       | Format: HTTPS/JSON                       |
       | Auth: Bearer JWT or accesskey parameter  |
       | Body: JSON request body                  |
       +------------------------------------------+

    2. API Gateway -> Backend Service:
       +------------------------------------------+
       | Format: RabbitMQ message (JSON)          |
       | Contains: uri, method, publisher,        |
       |           data_type, data                |
       | Queue: bin-manager.<service>-manager.    |
       |        request                           |
       +------------------------------------------+

    3. Backend Service -> Database:
       +------------------------------------------+
       | Format: SQL queries (parameterized)      |
       | Query building: Squirrel query builder   |
       |   in most services                       |
       +------------------------------------------+

    4. Backend Service -> API Gateway:
       +------------------------------------------+
       | Format: RabbitMQ response (JSON)         |
       | Contains: status_code, data_type, data   |
       +------------------------------------------+

    5. API Gateway -> Client:
       +------------------------------------------+
       | Format: HTTPS/JSON                       |
       | Headers: Content-Type, X-Request-Id      |
       +------------------------------------------+

Event Publishing Flow
---------------------

When resources change, events propagate through the system:

.. code::

    Event Publishing Flow:

    call-manager                  RabbitMQ             billing-manager        queue-manager        webhook-manager
          |                           |                       |                     |                     |
          | 1. Business Logic         |                       |                     |                     |
          |    (e.g., call ends)      |                       |                     |                     |
          |                           |                       |                     |                     |
          | 2. Update Database        |                       |                     |                     |
          |                           |                       |                     |                     |
          | 3. Refresh Cache          |                       |                     |                     |
          |                           |                       |                     |                     |
          | 4. Publish Event          |                       |                     |                     |
          | Exchange:                 |                       |                     |                     |
          | bin-manager.event         |                       |                     |                     |
          +-------------------------->|                       |                     |                     |
          |                           |                       |                     |                     |
          |                           | 5. Route by key       |                     |                     |
          |                           |                       |                     |                     |
          |                           | call_hangup           |                     |                     |
          |                           +---------------------->|                     |                     |
          |                           |                       |                     |                     |
          |                           | call_hangup                                 |                     |
          |                           +-------------------------------------------->|                     |
          |                           |                       |                     |                     |
          |                           |                       | 6. Finish billing   |                     |
          |                           |                       |                     |                     |
          |                           |                       |                     | 6. Update           |
          |                           |                       |                     |    queuecall        |
          |                           |                       |                     |                     |
          | 4. RPC: Send webhook                                                                          |
          +---------------------------------------------------------------------------------------------->|
          |                           |                       |                     |                     |
          |                           |                       |                     |                     | 5. POST to customer
          |                           |                       |                     |                     | 6. Publish for WebSocket
          |                           |                       |                     |                     |

    The event and the webhook request in step 4 are sent in parallel.

**Event Data Structure:**

.. code::

    Published Event:

    Exchange: bin-manager.event
    Routing Key: call-manager.call.<call_id>.hangup

    Message:
    {
      "type": "call_hangup",
      "publisher": "call-manager",
      "data_type": "application/json",
      "data": {
        "id": "uuid",
        "customer_id": "uuid",
        "source": {"type": "tel", "target": "+15551234567"},
        "destination": {"type": "tel", "target": "+15559876543"},
        "status": "hangup",
        "hangup_by": "remote",
        "hangup_reason": "normal",
        ...
      }
    }

.. note:: **AI Implementation Hint**

   Events follow the pattern: database write first, cache refresh second, event publish third. If you are integrating with VoIPBin webhooks, your endpoint must handle **duplicate delivery**: the same event may be delivered more than once. The webhook body has no event ID. A repeated delivery has the same body: compare the whole body, for example its hash. Do not use only ``type``, ``id`` and ``status``, because several different events can share them. A delivery that fails 3 times is not sent again.

**Subscriber Processing:**

.. code::

    Event Processing by Service:

    billing-manager:
    +------------------------------------------+
    | On: call_progressing                     |
    | Action:                                  |
    |   1. Create billing record               |
    |                                          |
    | On: call_hangup                          |
    | Action:                                  |
    |   1. Calculate call cost                 |
    |   2. Deduct tokens or credits            |
    |   3. Update billing record               |
    +------------------------------------------+

    webhook-manager:
    +------------------------------------------+
    | On: RPC request from the source service  |
    | Action:                                  |
    |   1. Lookup customer webhook config      |
    |   2. Format webhook payload              |
    |   3. POST to customer endpoint           |
    |   4. Handle retries on failure           |
    +------------------------------------------+

    queue-manager:
    +------------------------------------------+
    | On: call_hangup                          |
    | Action:                                  |
    |   1. Check if caller was still waiting   |
    |   2. Mark queuecall as abandoned         |
    |   3. Release the reserved agent          |
    +------------------------------------------+

Real-Time Data Flow (WebSocket)
-------------------------------

WebSocket connections provide real-time updates to clients:

.. code::

    WebSocket Data Flow:

    Client           API Gateway          In-Proc Broker       Backend Service
       |                  |                    |                      |
       | 1. WS Connect    |                    |                      |
       +----------------->|                    |                      |
       |                  | 2. Authenticate    |                      |
       |                  |    (JWT token)     |                      |
       |                  |                    |                      |
       | 3. Subscribe     |                    |                      |
       | {"type":"subscribe",                  |                      |
       |  "topics":["customer_id:<id>:call"]}  |                      |
       +----------------->|                    |                      |
       |                  | 4. Register        |                      |
       |                  |    Subscription    |                      |
       |                  |                    |                      |
       |                  |                    |                      | 5. Call Starts
       |                  |                    |                      |    (business event)
       |                  |                    |                      |
       |                  |                    |<---------------------+
       |                  |                    | 6. Publish (in-proc) |
       |                  |                    |    topic:            |                      |
       |                  |                    |    customer_id:<id>: |                      |
       |                  |                    |    call:<call_id>    |                      |
       |                  |                    |                      |
       |                  |<-------------------+                      |
       |                  | 7. Match to        |                      |
       |                  |    Subscriptions   |                      |
       |                  |                    |                      |
       |<-----------------+                    |                      |
       | 8. Push Event    |                    |                      |
       | {"event_type":"call_created",...}     |                      |
       |                  |                    |                      |

**Topic Matching:**

.. code::

    Subscription Topic Matching:

    Subscribed Topic (matched by prefix):
    customer_id:<customer_id>:call

    Matches:
    +-----------------------------------------------------+
    | customer_id:<customer_id>:call:<call_id_1>  [match] |
    | customer_id:<customer_id>:call:<call_id_2>  [match] |
    +-----------------------------------------------------+

    Does Not Match:
    +--------------------------------------------------------------------+
    | customer_id:<other_customer_id>:call:<call_id>  [no match]         |
    | customer_id:<customer_id>:conference:<conference_id>    [no match] |
    +--------------------------------------------------------------------+

Media Stream Data Flow
----------------------

Audio data flows through the media pipeline:

.. code::

    Audio Stream Flow (AI Voice):

    Caller           RTPEngine           Asterisk               pipecat-manager             pipecat-runner
       |                 |                   |                         |                           |
       | RTP Audio       |                   |                         |                           |
       | (Various)       |                   |                         |                           |
       +---------------->|                   |                         |                           |
       |                 |                   |                         |                           |
       |                 | Transcode         |                         |                           |
       |                 | to ulaw           |                         |                           |
       |                 +------------------>|                         |                           |
       |                 |                   |                         |                           |
       |                 |                   | WebSocket               |                           |
       |                 |                   | (16kHz 16-bit PCM)      |                           |
       |                 |                   +------------------------>|                           |
       |                 |                   |                         |                           |
       |                 |                   |                         | WebSocket (Protobuf)      |
       |                 |                   |                         | 16kHz 16-bit PCM          |
       |                 |                   |                         +-------------------------->|
       |                 |                   |                         |                           |
       |                 |                   |                         |                           | STT + LLM + TTS
       |                 |                   |                         |                           |
       |                 |                   |                         | Audio Response            |
       |                 |                   |                         | (Protobuf)                |
       |                 |                   |                         |<--------------------------+
       |                 |                   |                         |                           |
       |                 |                   |                         | Resample to 16kHz         |
       |                 |                   |                         | if needed                 |
       |                 |                   |                         |                           |
       |                 |                   | WebSocket               |                           |
       |                 |                   | (16kHz 16-bit PCM)      |                           |
       |                 |                   |<------------------------+                           |
       |                 |                   |                         |                           |
       |                 | RTP               |                         |                           |
       |                 |<------------------+                         |                           |
       |                 |                   |                         |                           |
       | Audio to        |                   |                         |                           |
       | Caller          |                   |                         |                           |
       |<----------------+                   |                         |                           |
       |                 |                   |                         |                           |

**Audio Format Transformations:**

.. code::

    Audio Format Pipeline:

    External (Varies)
    +------------------------------------------+
    | Codecs: G.711, G.722, Opus, etc.         |
    | Sample Rate: 8kHz - 48kHz                |
    | Bitrate: 64kbps - 510kbps                |
    +------------------------------------------+
              |
              | RTPEngine (Edge Transcoding)
              v
    Internal (Standard)
    +------------------------------------------+
    | Codec: G.711 ulaw                        |
    | Sample Rate: 8kHz                        |
    | Bitrate: 64kbps                          |
    +------------------------------------------+
              |
              | Asterisk external media (WebSocket)
              v
    AI Pipeline
    +------------------------------------------+
    | Format: PCM Linear                       |
    | Sample Rate: 16kHz                       |
    | Bit Depth: 16-bit                        |
    +------------------------------------------+

Database Write Flow
-------------------

Write operations follow a specific pattern for consistency:

.. code::

    Service Handler                 DB Handler                   MySQL                 Redis
           |                             |                         |                     |
           | 1. Validate Input           |                         |                     |
           |                             |                         |                     |
           | 2. Business Logic           |                         |                     |
           |                             |                         |                     |
           | 3. Call DB Handler          |                         |                     |
           +---------------------------->|                         |                     |
           |                             |                         |                     |
           |                             | 4. INSERT/UPDATE        |                     |
           |                             +------------------------>|                     |
           |                             |                         |                     |
           |                             | Success                 |                     |
           |                             |<------------------------+                     |
           |                             |                         |                     |
           |                             | 5. Read the new row     |                     |
           |                             +------------------------>|                     |
           |                             |                         |                     |
           |                             | Row                     |                     |
           |                             |<------------------------+                     |
           |                             |                         |                     |
           |                             | 6. SET key (refresh)                          |
           |                             +---------------------------------------------->|
           |                             |                         |                     |
           | Return                      |                         |                     |
           |<----------------------------+                         |                     |
           |                             |                         |                     |
           | 7. Publish Event            |                         |                     |
           |    (RabbitMQ)               |                         |                     |
           |                             |                         |                     |

    Operations that change several rows together use a transaction.

**Write Consistency Rules:**

.. code::

    Data Consistency:

    Order of Operations:
    +------------------------------------------+
    | 1. Write to database FIRST               |
    | 2. Refresh cache SECOND                  |
    | 3. Publish event THIRD                   |
    +------------------------------------------+

    Why This Order:
    +------------------------------------------+
    | o Database is source of truth            |
    | o Cache refresh keeps reads up to date   |
    | o Events notify other services           |
    | o If publish fails, data still correct   |
    +------------------------------------------+

    Failure Handling:
    +------------------------------------------+
    | DB write fails  -> Return error          |
    | Cache set fails -> Continue              |
    | Event pub. fails-> Log, no retry         |
    +------------------------------------------+

Campaign Execution Data Flow
----------------------------

Outbound campaigns involve complex data orchestration:

.. code::

    Campaign Data Flow:

    API Request          campaign-manager               outdial-manager            call-manager
         |                       |                             |                         |
         | 1. Set status         |                             |                         |
         |    to run             |                             |                         |
         +---------------------->|                             |                         |
         |                       |                             |                         |
         |                       | 2. Get campaign             |                         |
         |                       |    and outplan              |                         |
         |                       |                             |                         |
         |                       | 3. Get one available        |                         |
         |                       |    target                   |                         |
         |                       +---------------------------->|                         |
         |                       |                             |                         |
         |                       | Target or none              |                         |
         |                       |<----------------------------+                         |
         |                       |                             |                         |
         |                       | 4. Create campaigncall      |                         |
         |                       |                             |                         |
         |                       | Set target progressing      |                         |
         |                       +---------------------------->|                         |
         |                       |                             |                         |
         |                       | 5. Create call                                        |
         |                       +------------------------------------------------------>|
         |                       |                             |                         |
         |                       | Call created                                          |
         |                       |<------------------------------------------------------+
         |                       |                             |                         |
         |                       | 6. Repeat from step 2       |                         |
         |                       |    after 500 ms             |                         |
         |                       |                             |                         |
         |                       | (Later)                     |                         |
         |                       |                             |                         |
         |                       | 7. Event: call_hangup                                 |
         |                       |<------------------------------------------------------+
         |                       |                             |                         |
         |                       | 8. Set campaigncall         |                         |
         |                       |    to done                  |                         |
         |                       |                             |                         |
         |                       | 9. Update target status     |                         |
         |                       +---------------------------->|                         |
         |                       |                             |                         |

**Campaign State Machine:**

.. code::

    Campaign Data States:

    Campaign Record:
    +------------------------------------------+
    | status: stop -> run -> stopping -> stop  |
    +------------------------------------------+

    Campaigncall (One Dial Attempt):
    +------------------------------------------+
    | status: dialing -> progressing -> done   |
    | result: "" -> success/fail               |
    +------------------------------------------+

    Outdialtarget (Dial Target):
    +------------------------------------------+
    | status: idle -> progressing -> idle/done |
    | try_count_0 .. try_count_4: tries per    |
    |   destination                            |
    +------------------------------------------+

Transcription Data Flow
-----------------------

Real-time transcription processes audio streams:

.. code::

    Transcription Data Flow:

    flow-manager             transcribe-manager                 Asterisk              STT Provider          MySQL
          |                           |                             |                       |                 |
          | 1. Start transcribe       |                             |                       |                 |
          +-------------------------->|                             |                       |                 |
          |                           |                             |                       |                 |
          |                           | 2. Connect audio stream     |                       |                 |
          |                           |    (WebSocket)              |                       |                 |
          |                           +---------------------------->|                       |                 |
          |                           |                             |                       |                 |
          |                           | 3. Connect to STT stream                            |                 |
          |                           +---------------------------------------------------->|                 |
          |                           |                             |                       |                 |
          |                           | 4. Create transcribe record                                           |
          |                           +---------------------------------------------------------------------->|
          |                           |                             |                       |                 |
          |                           | Audio stream                |                       |                 |
          |                           |<----------------------------+                       |                 |
          |                           |                             |                       |                 |
          |                           | Audio chunks                                        |                 |
          |                           +---------------------------------------------------->|                 |
          |                           |                             |                       |                 |
          |                           |                             |                       | 5. Process      |
          |                           |                             |                       |    audio        |
          |                           |                             |                       |                 |
          |                           | Transcript segment                                  |                 |
          |                           |<----------------------------------------------------+                 |
          |                           |                             |                       |                 |
          |                           | 6. Save transcript                                                    |
          |                           +---------------------------------------------------------------------->|
          |                           |                             |                       |                 |
          |                           | 7. Publish event            |                       |                 |
          |                           |    (transcript_created)     |                       |                 |
          |                           |                             |                       |                 |

    The API (POST /transcribes) can start a transcribe in the same way.

**Transcript Data Structure:**

.. code::

    Transcript Record:

    transcribes table:
    +------------------------------------------+
    | id: uuid                                 |
    | customer_id: uuid                        |
    | reference_type: "call" | "confbridge" |  |
    |   "recording"                            |
    | reference_id: uuid                       |
    | language: "en-US"                        |
    | status: "progressing" | "done"           |
    +------------------------------------------+

    transcripts table (segments):
    +------------------------------------------+
    | id: uuid                                 |
    | transcribe_id: uuid                      |
    | direction: "in" | "out"                  |
    | message: "Hello, how can I help?"        |
    | offset_ms: relative offset (ms)          |
    | tm_create: absolute timestamp            |
    +------------------------------------------+

Webhook Delivery Data Flow
--------------------------

Webhooks deliver events to external systems:

.. code::

    Webhook Delivery Flow:

    Event Source    webhook-mgr        Redis         HTTP Client      External
         |              |                |               |               |
         | RPC:         |                |               |               |
         | call_hangup  |                |               |               |
         +------------->|                |               |               |
         |              |                |               |               |
         |              | 1. Lookup      |               |               |
         |              |    Webhook     |               |               |
         |              |    Config      |               |               |
         |              +--------------->|               |               |
         |              |                |               |               |
         |              |<---------------+               |               |
         |              | Webhook URI,   |               |               |
         |              | Method, Secret |               |               |
         |              |                |               |               |
         |              | 2. Format      |               |               |
         |              |    Payload     |               |               |
         |              |    (type/data  |               |               |
         |              |    envelope)   |               |               |
         |              |                |               |               |
         |              | 3. Send        |               |               |
         |              |    (signed)    |               |               |
         |              +------------------------------>|               |
         |              |                |               |               |
         |              |                |               +-------------->|
         |              |                |               | HTTPS POST    |
         |              |                |               | (up to 3      |
         |              |                |               |  attempts)    |
         |              |                |               |               |
         |              |                |               |<--------------+
         |              |                |               | 200 OK        |
         |              |                |               |               |
         |              |<------------------------------+               |
         |              | Success        |               |               |
         |              |                |               |               |

.. note::

   When the customer has a ``webhook_secret``, every request has an ``X-VoIPBIN-Signature: sha256=<hex>`` header. The value is the HMAC-SHA256 of the raw request body with ``webhook_secret`` as the key. Get ``webhook_secret`` from ``GET /customer``, compute the same value on the receiving side and compare the two before you trust the request. See :ref:`Webhook Overview <webhook-overview>`.

**Webhook Payload:**

.. code::

    Webhook HTTP Request:

    POST https://customer.example.com/webhook
    Content-Type: application/json
    X-VoIPBIN-Signature: sha256=<hex>

    {
      "type": "call_hangup",
      "data": {
        "id": "call-uuid",
        "customer_id": "customer-uuid",
        "source": {"type": "tel", "target": "+15551234567"},
        "destination": {"type": "tel", "target": "+15559876543"},
        "status": "hangup",
        "direction": "incoming",
        "hangup_by": "remote",
        "hangup_reason": "normal",
        ...
      }
    }

The envelope has exactly two top-level fields, ``type`` and ``data``; resource fields are always nested inside ``data``, never at the top level.

Data Synchronization Patterns
-----------------------------

Services maintain data consistency through patterns:

.. code::

    Cache-Aside Pattern:

    Service              Redis              MySQL
       |                   |                  |
       | 1. Get Call       |                  |
       +------------------>|                  |
       |                   |                  |
       | Cache Miss        |                  |
       |<------------------+                  |
       |                   |                  |
       | 2. Query DB       |                  |
       +------------------------------------->|
       |                   |                  |
       |<-------------------------------------+
       | Call Data         |                  |
       |                   |                  |
       | 3. Store in Cache |                  |
       | (TTL: 24 hours)   |                  |
       +------------------>|                  |
       |                   |                  |
       | 4. Return Data    |                  |
       |                   |                  |

.. code::

    Write-Through Pattern:

    Service              MySQL              Redis
       |                   |                  |
       | 1. Update Call    |                  |
       +------------------>|                  |
       |                   |                  |
       |<------------------+                  |
       | Commit Success    |                  |
       |                   |                  |
       | 2. Read the row   |                  |
       +------------------>|                  |
       |<------------------+                  |
       |                   |                  |
       | 3. SET key        |                  |
       |    (new value)    |                  |
       +------------------------------------->|
       |                   |                  |
       |<-------------------------------------+
       | SET Success       |                  |
       |                   |                  |

.. code::

    Soft Delete:

    Service              MySQL              Redis
       |                   |                  |
       | 1. Action:        |                  |
       |    Delete Call    |                  |
       |                   |                  |
       | 2. Set tm_delete  |                  |
       |    in the row     |                  |
       +------------------>|                  |
       |                   |                  |
       | 3. SET key        |                  |
       |    (new value)    |                  |
       +------------------------------------->|
       |                   |                  |
       | 4. Publish event  |                  |
       |    call_deleted   |                  |
       |                   |                  |

