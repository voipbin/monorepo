.. _architecture-sequences:

Call Flow Sequences
===================

.. note:: **AI Context**

   This page provides detailed sequence diagrams for VoIPBin's core operations: inbound call flow (PSTN to flow execution), outbound campaign flow, AI voice assistant (Pipecat hybrid architecture), call transfer sequences (blind and attended), queue call distribution, conference join, and webhook delivery. Relevant when an AI agent needs to understand the exact component interactions for specific call scenarios or integration points.

This section provides detailed sequence diagrams for VoIPBin's core call flows, showing how components interact during real-world scenarios.

Inbound Call Flow
-----------------

When an external caller dials a VoIPBin number, the following sequence occurs:

.. code::

    Inbound Call Flow:

    PSTN Carrier      Kamailio      Asterisk         asterisk-proxy             call-manager                flow-manager
          |               |             |                   |                         |                           |
          | SIP INVITE    |             |                   |                         |                           |
          +-------------->|             |                   |                         |                           |
          |               |             |                   |                         |                           |
          |               | Route       |                   |                         |                           |
          |               +------------>|                   |                         |                           |
          |               |             |                   |                         |                           |
          |               |             | Channel event     |                         |                           |
          |               |             +------------------>|                         |                           |
          |               |             |                   |                         |                           |
          |               |             |                   | Publish:                |                           |
          |               |             |                   | asterisk.all.event      |                           |
          |               |             |                   +------------------------>|                           |
          |               |             |                   |                         |                           |
          |               |             |                   |                         | Look up number            |
          |               |             |                   |                         | -> flow ID                |
          |               |             |                   |                         |                           |
          |               |             |                   |                         | RPC: Create activeflow    |
          |               |             |                   |                         +-------------------------->|
          |               |             |                   |                         |                           |
          |               |             |                   |                         | Create call record        |
          |               |             |                   |                         |                           |
          |               |             |                   |                         | RPC: Get next action      |
          |               |             |                   |                         +-------------------------->|
          |               |             |                   |                         |                           |
          |               |             |                   |                         | Action: answer            |
          |               |             |                   |                         |<--------------------------+
          |               |             |                   |                         |                           |
          |               |             |                   | RPC: Answer             |                           |
          |               |             |                   |<------------------------+                           |
          |               |             |                   |                         |                           |
          |               |             | ARI: Answer       |                         |                           |
          |               |             |<------------------+                         |                           |
          |               |             |                   |                         |                           |
          | 200 OK                      |                   |                         |                           |
          |<----------------------------+                   |                         |                           |
          |               |             |                   |                         |                           |
          | RTP media established       |                   |                         |                           |
          |<----------------------------+                   |                         |                           |
          |               |             |                   |                         |                           |

**Key Components:**

1. **Kamailio** - Receives SIP INVITE, routes to appropriate Asterisk instance
2. **Asterisk** - Creates SIP channel, generates ARI events via ARI WebSocket
3. **asterisk-proxy** - Bridges ARI events to RabbitMQ (``asterisk.all.event`` exchange)
4. **call-manager** - Processes events, creates call record, initiates flow
5. **flow-manager** - Executes the configured call flow (IVR actions)

**Event Routing in call-manager:**

.. code::

    asterisk-proxy Event Routing:

    asterisk.all.event
          |
          v
    +------------------+
    | subscribehandler |
    +--------+---------+
             |
             | Routes by event type
             v
    +------------------+
    | arieventhandler  |
    +--------+---------+
             |
     +-------+-------+
     |               |
     v               v
    +----------+ +----------+
    |channelhdl| |bridgehdl |
    +----------+ +----------+
         |            |
         v            v
    Channel      Bridge
    Events       Events
    (create,     (join,
    hangup,      leave)
    dtmf)

**Channel Events:**

* ``StasisStart`` - Channel enters Stasis application (call starts)
* ``StasisEnd`` - Channel exits the Stasis application
* ``ChannelDtmfReceived`` - DTMF digit pressed
* ``ChannelDestroyed`` - Channel ended (the call is hung up)
* ``ChannelStateChange`` - Channel state changed (ringing, up, etc.)

**Bridge Events:**

* ``ChannelEnteredBridge`` - Participant joined bridge (conference)
* ``ChannelLeftBridge`` - Participant left bridge

.. note:: **AI Implementation Hint**

   Inbound calls are routed by looking up the dialed number's associated flow ID. To handle inbound calls, first create a number via ``POST https://api.voipbin.net/v1.0/numbers`` (a free virtual number receives calls from non-PSTN callers only, such as SIP and WebRTC; calls from the phone network need a normal number), then create a flow via ``POST https://api.voipbin.net/v1.0/flows``, and finally assign the flow to the number. The flow-manager then executes actions (answer, play, digits_receive, ai_talk, etc.) when calls arrive.

Outbound Campaign Flow
----------------------

Outbound campaigns automate calling lists of targets:

.. code::

    Campaign Execution Flow:

    API Request            campaign-mgr                 outdial-mgr            call-manager                flow-manager
         |                       |                           |                       |                           |
         | Set status to run     |                           |                       |                           |
         +---------------------->|                           |                       |                           |
         |                       |                           |                       |                           |
         |                       | Get one available         |                       |                           |
         |                       | target                    |                       |                           |
         |                       +-------------------------->|                       |                           |
         |                       |                           |                       |                           |
         |                       | Target or none            |                       |                           |
         |                       |<--------------------------+                       |                           |
         |                       |                           |                       |                           |
         |                       | Create campaigncall       |                       |                           |
         |                       |                           |                       |                           |
         |                       | Set target progressing    |                       |                           |
         |                       +-------------------------->|                       |                           |
         |                       |                           |                       |                           |
         |                       | RPC: Create call                                  |                           |
         |                       +-------------------------------------------------->|                           |
         |                       |                           |                       |                           |
         |                       |                           |                       | Dial by Asterisk          |
         |                       |                           |                       |                           |
         |                       | Repeat for the next       |                       |                           |
         |                       | target after 500 ms       |                       |                           |
         |                       |                           |                       |                           |
         |                       |                           |                       | If answered:              |
         |                       |                           |                       |                           |
         |                       |                           |                       | RPC: Get next action      |
         |                       |                           |                       +-------------------------->|
         |                       |                           |                       |                           |
         |                       |                           |                       | Action (play, ai_talk)    |
         |                       |                           |                       |<--------------------------+
         |                       |                           |                       |                           |
         |                       |                           |                       | Run the action            |
         |                       |                           |                       |                           |
         |                       | Event: call_hangup                                |                           |
         |                       |<--------------------------------------------------+                           |
         |                       |                           |                       |                           |
         |                       | Set campaigncall          |                       |                           |
         |                       | to done                   |                       |                           |
         |                       |                           |                       |                           |
         |                       | Update target status      |                       |                           |
         |                       +-------------------------->|                       |                           |
         |                       |                           |                       |                           |

**Campaign Components:**

* **campaign-manager** - Orchestrates campaign execution, tracks progress
* **outdial-manager** - Manages outdials and their dial targets, provides the next target to dial
* **call-manager** - Creates and manages individual calls
* **flow-manager** - Executes call flow when target answers

**Campaign Events:**

.. code::

    Event Subscriptions:

    campaign-manager subscribes to:
    +--------------------------------+
    | o call_hangup                  | - Finish a campaigncall of a call
    | o activeflow_deleted           | - Finish a campaigncall of a flow
    | o activeflow_updated           | - Finish a campaigncall of a flow
    +--------------------------------+

    Event triggers updates:
    o Set the campaigncall status and result
    o Update the outdial target status

AI Voice Assistant Flow (Pipecat)
---------------------------------

VoIPBin's AI voice assistant uses a hybrid Go+Python architecture:

.. code::

    Pipecat AI Voice Architecture:

    Asterisk              pipecat-manager (Go)           pipecat-runner (Python)                 LLM
        |                           |                               |                             |
        | WebSocket                 |                               |                             |
        | (16kHz PCM)               |                               |                             |
        +-------------------------->|                               |                             |
        |                           |                               |                             |
        |                           | WebSocket (Protobuf)          |                             |
        |                           | (16kHz PCM)                   |                             |
        |                           +------------------------------>|                             |
        |                           |                               |                             |
        |                           |                               | STT: speech to text         |
        |                           |                               |                             |
        |                           |                               | "What's the weather?"       |
        |                           |                               +---------------------------->|
        |                           |                               |                             |
        |                           |                               | LLM Response                |
        |                           |                               |<----------------------------+
        |                           |                               |                             |
        |                           |                               | TTS: generate audio         |
        |                           |                               |                             |
        |                           | Audio Response                |                             |
        |                           |<------------------------------+                             |
        |                           |                               |                             |
        | Play to Caller            |                               |                             |
        |<--------------------------+                               |                             |
        |                           |                               |                             |

**Audio Processing Pipeline:**

.. code::

    Audio Path:

    Asterisk                   pipecat-manager                   pipecat-runner
        |                             |                                 |
        | WebSocket                   |                                 |
        | (16kHz 16-bit mono PCM)     |                                 |
        +---------------------------->|                                 |
        |                             |                                 |
        |                             | No resampling                   |
        |                             |                                 |
        |                             | WebSocket                       |
        |                             | (Protobuf frame)                |
        |                             +-------------------------------->|
        |                             |                                 |
        |                             | WebSocket                       |
        |                             | (Protobuf response)             |
        |                             |<--------------------------------+
        |                             |                                 |
        |                             | Resample to 16kHz only if       |
        |                             | the rate is different           |
        |                             |                                 |
        | WebSocket                   |                                 |
        | (16kHz 16-bit mono PCM)     |                                 |
        |<----------------------------+                                 |
        |                             |                                 |

**Why Hybrid Architecture:**

* **Go (pipecat-manager)**: Efficient audio handling, low-latency resampling, integration with VoIPBin RPC
* **Python (pipecat-runner)**: Rich AI/ML ecosystem, Pipecat framework, easy LLM integration

**Protobuf Frame Format:**

.. code::

    Frame Message (one of):
    +-----------------------------------+
    | text: TextFrame                   |
    | audio: AudioRawFrame              |
    |   o audio (16-bit PCM bytes)      |
    |   o sample_rate, num_channels     |
    |   o pts (optional)                |
    | transcription: TranscriptionFrame |
    | message: MessageFrame             |
    |   o data (JSON string)            |
    +-----------------------------------+

**LLM Tool Calling:**

.. code::

    Tool Call Flow:

    LLM                     pipecat-runner                pipecat-manager               ai-manager
     |                             |                             |                           |
     | Function call:              |                             |                           |
     | connect_call                |                             |                           |
     +---------------------------->|                             |                           |
     |                             |                             |                           |
     |                             | HTTP POST /<id>/tools       |                           |
     |                             +---------------------------->|                           |
     |                             |                             |                           |
     |                             |                             | RPC: Execute tool         |
     |                             |                             +-------------------------->|
     |                             |                             |                           |
     |                             |                             | Result                    |
     |                             |                             |<--------------------------+
     |                             |                             |                           |
     |                             | HTTP response               |                           |
     |                             |<----------------------------+                           |
     |                             |                             |                           |
     | Function call result        |                             |                           |
     |<----------------------------+                             |                           |
     |                             |                             |                           |

**Available AI Tools:**

* ``connect_call`` - Connect the caller to another person, department or number
* ``join_queue`` - Put the current call into a queue for a human agent
* ``create_call`` - Place a new, independent outbound call
* ``send_message`` - Send an SMS or MMS
* ``send_email`` - Send an email
* ``search_knowledge`` - Search the configured knowledge base
* ``get_variables``, ``set_variables`` - Read and save flow variables
* ``stop_service`` - End the AI conversation and continue the flow
* ``stop_flow`` - End the whole flow

Call Transfer Sequence
----------------------

Call transfers involve coordination between multiple services:

.. code::

    Blind Transfer Flow:

    Agent A    transfer-manager  call-manager     Asterisk       Agent B
       |              |              |              |              |
       | Transfer     |              |              |              |
       | Request      |              |              |              |
       +------------->|              |              |              |
       |              |              |              |              |
       |              | RPC: Hang up |              |              |
       |              | Agent A      |              |              |
       |              +------------->|              |              |
       |              |              | Hang up      |              |
       |              |              +------------->|              |
       | BYE          |              |              |              |
       |<-------------------------------------------+              |
       |              |              |              |              |
       |              | RPC: Ring    |              |              |
       |              | the Caller   |              |              |
       |              +------------->|              |              |
       |              |              |              |              |
       |              | RPC: Call    |              |              |
       |              | Agent B      |              |              |
       |              +------------->|              |              |
       |              |              | Dial         |              |
       |              |              +------------->|              |
       |              |              |              | INVITE       |
       |              |              |              +------------->|
       |              |              |              |              |
       |              |              |              | 200 OK       |
       |              |              |              |<-------------+
       |              |              |              |              |
       |              |              |              | RTP Media    |
       |              |              |   Caller <------------------>|
       |              |              |              |              |

The transfer request is an API request (``POST /transfers`` or ``POST /service_agents/transfers``), and the transferee receives a new call. SIP ``REFER`` is not used, and a ``REFER`` sent by a phone is declined. See :ref:`Transfer <call-transfer>`.

**Attended Transfer Flow:**

.. code::

    Attended Transfer:

    Agent A            transfer-manager              call-manager            Asterisk         Caller          Agent B
       |                       |                           |                     |               |               |
       | Transfer Request      |                           |                     |               |               |
       | (attended)            |                           |                     |               |               |
       +---------------------->|                           |                     |               |               |
       |                       |                           |                     |               |               |
       |                       | RPC: Hold music on        |                     |               |               |
       |                       | and mute the Caller       |                     |               |               |
       |                       +-------------------------->|                     |               |               |
       |                       |                           |                     |               |               |
       |                       |                           | Hold and mute       |               |               |
       |                       |                           +-------------------->|               |               |
       |                       |                           |                     |               |               |
       |                       |                           |                     | Hold music    |               |
       |                       |                           |                     +-------------->|               |
       |                       |                           |                     |               |               |
       |                       | RPC: Call Agent B         |                     |               |               |
       |                       +-------------------------->|                     |               |               |
       |                       |                           |                     |               |               |
       |                       |                           | Dial                |               |               |
       |                       |                           +-------------------->|               |               |
       |                       |                           |                     |               |               |
       |                       |                           |                     | INVITE                        |
       |                       |                           |                     +------------------------------>|
       |                       |                           |                     |               |               |
       |                       |                           |                     | 200 OK                        |
       |                       |                           |                     |<------------------------------+
       |                       |                           |                     |               |               |
       |                       |                           |                     | B joins the   |               |
       |                       |                           |                     | bridge        |               |
       |                       |                           |                     |               |               |
       | (Discusses with B)    |                           |                     |               |               |
       |                       |                           |                     |               |               |
       | Hang up (completes                                                      |               |               |
       | the transfer)                                                           |               |               |
       +------------------------------------------------------------------------>|               |               |
       |                       |                           |                     |               |               |
       |                       |                           | Call ended          |               |               |
       |                       |                           |<--------------------+               |               |
       |                       |                           |                     |               |               |
       |                       | Event: call_hangup        |                     |               |               |
       |                       |<--------------------------+                     |               |               |
       |                       |                           |                     |               |               |
       |                       | RPC: Hold music off       |                     |               |               |
       |                       | and unmute the Caller     |                     |               |               |
       |                       +-------------------------->|                     |               |               |
       |                       |                           |                     |               |               |
       |                       |                           | Unhold and unmute   |               |               |
       |                       |                           +-------------------->|               |               |
       |                       |                           |                     |               |               |
       |                       |                           |                     | Caller and B  |               |
       |                       |                           |                     | talk          |               |
       |                       |                           |                     |               |               |

    There is no request to complete the transfer. Agent A completes it by hanging up.
    If Agent B has not answered when Agent A hangs up, the Caller does not reach Agent B.
    The Caller's call continues with the next action of its flow, or ends if there is none.
    If Agent B does not answer or hangs up first, the Caller is taken off hold.

Queue Call Distribution
-----------------------

Queue management distributes calls to available agents:

.. code::

    Queue Call Flow:

    Caller         flow-manager                queue-manager             agent-manager       call-manager            Agent
       |                 |                           |                         |                   |                   |
       | Incoming Call   |                           |                         |                   |                   |
       +---------------->|                           |                         |                   |                   |
       |                 |                           |                         |                   |                   |
       |                 | Action: queue_join        |                         |                   |                   |
       |                 +-------------------------->|                         |                   |                   |
       |                 |                           |                         |                   |                   |
       |                 | Wait flow                 |                         |                   |                   |
       |                 |<--------------------------+                         |                   |                   |
       |                 |                           |                         |                   |                   |
       | Hears the       |                           |                         |                   |                   |
       | wait flow       |                           |                         |                   |                   |
       |                 |                           |                         |                   |                   |
       |                 |                           | Get available           |                   |                   |
       |                 |                           | agents by tag           |                   |                   |
       |                 |                           +------------------------>|                   |                   |
       |                 |                           |                         |                   |                   |
       |                 |                           | [agent1, agent2]        |                   |                   |
       |                 |                           |<------------------------+                   |                   |
       |                 |                           |                         |                   |                   |
       |                 |                           | Pick one agent          |                   |                   |
       |                 |                           |                         |                   |                   |
       |                 |                           |                         |                   |                   |
       |                 |                           | Reserve the agent       |                   |                   |
       |                 |                           +------------------------>|                   |                   |
       |                 |                           |                         |                   |                   |
       |                 |                           | Create call                                 |                   |
       |                 |                           +-------------------------------------------->|                   |
       |                 |                           |                         |                   |                   |
       |                 |                           |                         |                   | Ring              |
       |                 |                           |                         |                   +------------------>|
       |                 |                           |                         |                   |                   |
       |                 |                           |                         |                   | Answer            |
       |                 |                           |                         |                   |<------------------+
       |                 |                           |                         |                   |                   |
       |                 |                           |                         |                   | Caller and        |
       |                 |                           |                         |                   | Agent are in      |
       |                 |                           |                         |                   | one bridge        |
       |                 |                           |                         |                   |                   |

    If no agent is available, or the agent does not answer, the caller keeps waiting and the match runs again.

**Queue Features:**

* **Agent Matching**: One available agent that shares a tag with the queue is called
* **Queue Timeouts**: ``wait_timeout`` and ``service_timeout`` are set on the queue in milliseconds
* **Wait Flow**: ``wait_flow_id`` sets the flow that runs while the caller waits, for example music or announcements

Conference Join Sequence
------------------------

Multi-party conferences use dedicated infrastructure:

.. code::

    Conference Join Flow:

    Participant        flow-manager             conference-manager               call-manager              Asterisk-Conf
         |                   |                           |                             |                         |
         | Call Arrives      |                           |                             |                         |
         +------------------>|                           |                             |                         |
         |                   |                           |                             |                         |
         |                   | Action:                   |                             |                         |
         |                   | conference_join           |                             |                         |
         |                   +-------------------------->|                             |                         |
         |                   |                           |                             |                         |
         |                   |                           | Get conference              |                         |
         |                   |                           | Create conferencecall       |                         |
         |                   |                           |                             |                         |
         |                   | Actions:                  |                             |                         |
         |                   | confbridge_join           |                             |                         |
         |                   |<--------------------------+                             |                         |
         |                   |                           |                             |                         |
         |                   | Next action:                                            |                         |
         |                   | confbridge_join                                         |                         |
         |                   +-------------------------------------------------------->|                         |
         |                   |                           |                             |                         |
         |                   |                           |                             | ARI: Create bridge      |
         |                   |                           |                             | (if there is none)      |
         |                   |                           |                             +------------------------>|
         |                   |                           |                             |                         |
         |                   |                           |                             | Join the call to        |
         |                   |                           |                             | the bridge              |
         |                   |                           |                             +------------------------>|
         |                   |                           |                             |                         |
         | Audio Mixed                                                                                           |
         |<------------------------------------------------------------------------------------------------------+
         |                   |                           |                             |                         |
         |                   |                           | Event:                      |                         |
         |                   |                           | confbridge_joined           |                         |
         |                   |                           |<----------------------------+                         |
         |                   |                           |                             |                         |
         |                   |                           | Set conferencecall          |                         |
         |                   |                           | to joined                   |                         |
         |                   |                           |                             |                         |

    The conference must exist before a call can join it.

**Conference Events Published:**

.. code::

    Conference Events (sent to the customer webhook and WebSocket):

    conference_created, conference_updated, conference_deleted
    +----------------------------------+
    | id: uuid                         |
    | customer_id: uuid                |
    | type: "conference" | "connect"   |
    | status: "progressing" | ...      |
    | conferencecall_ids: [uuid]       |
    | recording_id: uuid               |
    | transcribe_id: uuid              |
    | ...                              |
    +----------------------------------+

    Internal events (not sent to customers):
    o confbridge_joined
    o confbridge_leaved

Webhook Delivery Flow
---------------------

Events trigger webhook notifications to customer endpoints:

.. code::

    Webhook Delivery:

    call-manager              RabbitMQ               webhook-manager              Customer Endpoint
          |                       |                         |                             |
          | RPC: Send webhook     |                         |                             |
          | (call_hangup)         |                         |                             |
          +---------------------->|                         |                             |
          |                       |                         |                             |
          |                       | Deliver request         |                             |
          |                       +------------------------>|                             |
          |                       |                         |                             |
          |                       |                         | Look up webhook config      |
          |                       |                         |                             |
          |                       |                         | Send event (signed)         |
          |                       |                         +---------------------------->|
          |                       |                         |                             |
          |                       |                         | Retry on failure            |
          |                       |                         | (1 second apart,            |
          |                       |                         | 3 attempts in total)        |
          |                       |                         |                             |
          |                       |                         | 200 OK                      |
          |                       |                         |<----------------------------+
          |                       |                         |                             |

**Webhook Retry Policy:**

.. code::

    Retry Strategy:
    +----------------------------------+
    | Attempt 1:  Immediate            |
    | Attempt 2:  1 second delay       |
    | Attempt 3:  1 second delay       |
    +----------------------------------+
    | Max Attempts: 3                  |
    | Retry on: connection failure,    |
    |   no response in 15 s, 5xx       |
    +----------------------------------+

**Webhook Payload:**

.. code::

    POST https://customer.example.com/webhook
    Content-Type: application/json
    X-VoIPBIN-Signature: sha256=<hex>

    {
      "type": "call_hangup",
      "data": {
        "id": "call-123",
        "customer_id": "customer-456",
        "source": {"type": "tel", "target": "+15551234567"},
        "destination": {"type": "tel", "target": "+15559876543"},
        "status": "hangup",
        "direction": "incoming",
        "hangup_by": "remote",
        "hangup_reason": "normal",
        ...
      }
    }

