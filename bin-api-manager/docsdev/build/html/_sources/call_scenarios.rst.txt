.. _call-scenarios:

Advanced Call Scenarios
=======================

This section covers real-world call scenarios that combine multiple VoIPBin features. Each scenario includes the complete flow, API examples, and best practices.

.. note:: **AI Implementation Hint**

   Scenarios that use ``POST /calls`` or a campaign place outbound calls, which are chargeable. Each destination in a ``POST /calls`` request creates a billable call. The IVR scenario handles an inbound call. Test your flow logic with a single destination before scaling to production. Use ``GET /calls/{call-id}`` to verify call status at each step.

IVR Menu with Queue Routing
---------------------------

A common contact center pattern: caller navigates an IVR menu, then enters a queue.

.. code::

    IVR to Queue Flow:

    Caller                          VoIPBin                         Agent
       |                               |                              |
       | Calls support number          |                              |
       +------------------------------>|                              |
       |                               |                              |
       |<------------------------------+                              |
       | "Press 1 for Sales,           |                              |
       |  Press 2 for Support"         |                              |
       |                               |                              |
       | Press 2                       |                              |
       +------------------------------>|                              |
       |                               |                              |
       |<------------------------------+                              |
       | "Please hold, connecting      |                              |
       |  to support..."               |                              |
       |                               |                              |
       |<------------------------------+                              |
       | (Hold music plays)            |                              |
       |                               |                              |
       |                               | Find available agent         |
       |                               +----------------------------->|
       |                               |                              |
       |                               |<-----------------------------+
       |                               | Agent accepts                |
       |                               |                              |
       |<==============================+==============================>|
       | Connected to agent            |       Connected to caller    |
       |                               |                              |

**Flow Configuration:**

.. code::

    {
        "name": "Support IVR with Queue",
        "detail": "Routes callers to a queue by menu selection",
        "actions": [
            {
                "id": "00000001-0000-4000-8000-000000000001",
                "type": "talk",
                "option": {
                    "text": "Thank you for calling. Press 1 for Sales, Press 2 for Support, Press 3 for Billing.",
                    "language": "en-US"
                }
            },
            {
                "type": "digits_receive",
                "option": {
                    "duration": 10000,
                    "length": 1
                }
            },
            {
                "type": "branch",
                "option": {
                    "default_target_id": "00000005-0000-4000-8000-000000000005",
                    "target_ids": {
                        "1": "00000002-0000-4000-8000-000000000002",
                        "2": "00000003-0000-4000-8000-000000000003",
                        "3": "00000004-0000-4000-8000-000000000004"
                    }
                }
            },
            {
                "id": "00000002-0000-4000-8000-000000000002",
                "type": "talk",
                "option": {
                    "text": "Connecting you to Sales. Please hold.",
                    "language": "en-US"
                }
            },
            {
                "type": "queue_join",
                "option": {
                    "queue_id": "sales-queue-uuid"
                }
            },
            {
                "type": "hangup"
            },
            {
                "id": "00000003-0000-4000-8000-000000000003",
                "type": "talk",
                "option": {
                    "text": "Connecting you to Support. Please hold.",
                    "language": "en-US"
                }
            },
            {
                "type": "queue_join",
                "option": {
                    "queue_id": "support-queue-uuid"
                }
            },
            {
                "type": "hangup"
            },
            {
                "id": "00000004-0000-4000-8000-000000000004",
                "type": "talk",
                "option": {
                    "text": "Connecting you to Billing. Please hold.",
                    "language": "en-US"
                }
            },
            {
                "type": "queue_join",
                "option": {
                    "queue_id": "billing-queue-uuid"
                }
            },
            {
                "type": "hangup"
            },
            {
                "id": "00000005-0000-4000-8000-000000000005",
                "type": "talk",
                "option": {
                    "text": "Invalid selection.",
                    "language": "en-US"
                }
            },
            {
                "type": "goto",
                "option": {
                    "target_id": "00000001-0000-4000-8000-000000000001",
                    "loop_count": 2
                }
            },
            {
                "type": "talk",
                "option": {
                    "text": "Goodbye.",
                    "language": "en-US"
                }
            },
            {
                "type": "hangup"
            }
        ]
    }

.. note:: **AI Implementation Hint**

   The ``queue_id`` values (e.g., ``"sales-queue-uuid"``) must be valid UUIDs obtained from ``GET /queues``. The ``branch`` action's ``target_ids`` map DTMF digits to action ``id`` values within the same flow. Every action ``id``, ``target_ids`` value, ``default_target_id`` and ``target_id`` must be a UUID, and each target must be the ``id`` of an action in the flow. A name such as ``"sales_queue"`` does not work. Always include a ``default_target_id`` to handle unexpected input. The ``goto`` action's ``loop_count`` prevents infinite loops -- after the specified number of iterations, execution continues to the next action.

AI-Assisted Customer Service
----------------------------

Combine AI voice assistant with human escalation:

.. code::

    AI First, Human Backup:

    Caller                 AI Assistant              Agent
       |                        |                      |
       | "I need to check       |                      |
       |  my order status"      |                      |
       +----------------------->|                      |
       |                        |                      |
       |                        | Query CRM            |
       |                        | (tool call)          |
       |                        |                      |
       |<-----------------------+                      |
       | "Your order #12345     |                      |
       |  shipped yesterday.    |                      |
       |  Tracking: ABC123"     |                      |
       |                        |                      |
       | "I want to talk to     |                      |
       |  a real person"        |                      |
       +----------------------->|                      |
       |                        |                      |
       |<-----------------------+                      |
       | "Let me transfer you   |                      |
       |  to an agent"          |                      |
       |                        |                      |
       |                        | Transfer             |
       |                        | (tool call)          |
       |                        +--------------------->|
       |                        |                      |
       |<==============================================|
       | Connected to agent     |                      |
       |                        |                      |

**AI Assistant Configuration:**

.. code::

    Step 1: Register the MCP server that looks up orders
    POST /mcpservers
    {
        "name": "Acme Orders",
        "detail": "Order lookup tools",
        "url": "https://your-server.com/mcp",
        "auth_type": "bearer",
        "secret": "your-mcp-server-token"
    }

    Step 2: Create the AI
    POST /ais
    {
        "name": "Customer Service AI",
        "detail": "Answers order questions and hands over to the support queue",
        "engine_model": "openai.gpt-5-mini",
        "engine_key": "your-openai-api-key",
        "parameter": {},
        "init_prompt": "You are a helpful customer service agent for Acme Corp. Use the order lookup tool to answer order questions. If the customer asks for a human, call list_queues, then call join_queue with the ID of the support queue. When the customer says goodbye, call stop_service.",
        "tts_type": "elevenlabs",
        "tts_voice_id": "your-voice-id",
        "stt_type": "deepgram",
        "tool_names": ["list_queues", "join_queue", "stop_service"],
        "mcp_server_ids": ["mcp-server-uuid"]
    }

    Step 3: Start the call with the AI
    POST /calls
    {
        "source": {"type": "tel", "target": "+15551234567"},
        "destinations": [{"type": "tel", "target": "+15559876543"}],
        "actions": [
            {
                "type": "ai_talk",
                "option": {
                    "assistance_type": "ai",
                    "assistance_id": "customer-service-ai-uuid"
                }
            },
            {
                "type": "hangup"
            }
        ]
    }

.. note:: **AI Implementation Hint**

   The ``assistance_id`` in the ``ai_talk`` action is the ``id`` of an AI from ``POST /ais`` or ``GET /ais``. The prompt, voice and tools belong to the AI, not to the ``ai_talk`` action. For external lookups, register a Streamable-HTTP MCP server with ``POST /mcpservers`` and put its ``id`` in the AI's ``mcp_server_ids``. The server URL must use ``https``. For human escalation, enable ``list_queues`` and ``join_queue`` in ``tool_names``: ``join_queue`` ends the AI session and puts the call into the queue. To transfer directly to a phone number, extension or agent, use ``connect_call`` instead. ``stop_service`` ends the AI session and the flow continues with the next action, which is ``hangup`` in this example. ``tts_voice_id`` is a voice ID of the provider in ``tts_type``.

Outbound Campaign with Voicemail Detection
------------------------------------------

Automated calling campaign that detects answering machines:

.. code::

    Campaign Call Flow:

    VoIPBin             Destination              Voicemail
       |                    |                       |
       | Dial               |                       |
       +------------------->|                       |
       |                    |                       |
       | Answer?            |                       |
       |<-------------------+                       |
       |                    |                       |
       | AMD Analysis       |                       |
       | (first few seconds)|                       |
       |                    |                       |
       +--- Human detected --+                      |
       |                    |                       |
       | Play message       |                       |
       +------------------->|                       |
       |                    |                       |
       | "Press 1 to speak  |                       |
       |  with an agent"    |                       |
       +------------------->|                       |
       |                    |                       |
       |                    |                       |
       +--- Machine detected ------------------------>|
       |                    |                       |
       | Hangup             |                       |
       +-------------------------------------->|    |
       |                    |                       |

**Campaign Configuration:**

.. code::

    POST /campaigns
    {
        "name": "Customer Reminder Campaign",
        "detail": "Automated reminder calls before appointments",
        "type": "call",
        "service_level": 100,
        "end_handle": "stop",
        "outplan_id": "outplan-uuid",
        "outdial_id": "00000000-0000-0000-0000-000000000000",
        "queue_id": "queue-uuid",
        "next_campaign_id": "00000000-0000-0000-0000-000000000000",
        "actions": [
            {
                "type": "amd",
                "option": {
                    "machine_handle": "hangup",
                    "async": false
                }
            },
            {
                "id": "00000011-0000-4000-8000-000000000011",
                "type": "talk",
                "option": {
                    "text": "Hello! This is a reminder from Acme Corp about your upcoming appointment. Press 1 to confirm, Press 2 to reschedule.",
                    "language": "en-US"
                }
            },
            {
                "type": "digits_receive",
                "option": {"duration": 10000, "length": 1}
            },
            {
                "type": "branch",
                "option": {
                    "target_ids": {
                        "1": "00000012-0000-4000-8000-000000000012",
                        "2": "00000013-0000-4000-8000-000000000013"
                    },
                    "default_target_id": "00000014-0000-4000-8000-000000000014"
                }
            },
            {
                "id": "00000012-0000-4000-8000-000000000012",
                "type": "talk",
                "option": {"text": "Great! Your appointment is confirmed. Goodbye.", "language": "en-US"}
            },
            {"type": "hangup"},
            {
                "id": "00000013-0000-4000-8000-000000000013",
                "type": "talk",
                "option": {"text": "Please hold while we connect you to schedule a new time.", "language": "en-US"}
            },
            {
                "type": "connect",
                "option": {
                    "destinations": [{"type": "tel", "target": "+15551234567"}]
                }
            },
            {"type": "hangup"},
            {
                "id": "00000014-0000-4000-8000-000000000014",
                "type": "goto",
                "option": {"target_id": "00000011-0000-4000-8000-000000000011", "loop_count": 2}
            },
            {"type": "hangup"}
        ]
    }

.. note:: **AI Implementation Hint**

   ``outplan_id`` and ``queue_id`` must be valid UUIDs obtained from ``GET /outplans`` and ``GET /queues`` respectively. Create the campaign without an ``outdial_id``. Then create an outdial with the ID of this campaign (``POST /outdials``) and link it with ``PUT /campaigns/{id}/resource_info``. This request replaces all four IDs, so send ``outplan_id``, ``queue_id`` and ``next_campaign_id`` again. The campaign needs ``outplan_id`` and ``outdial_id`` to dial. ``queue_id`` is optional: send ``00000000-0000-0000-0000-000000000000`` for none. With a ``queue_id``, the campaign dials only while that queue has enough available agents. Without one, it dials without waiting for agents. Each call placed by the campaign is individually chargeable. The ``amd`` (Answering Machine Detection) action analyzes the first few seconds of audio after answer and only supports two outcomes via ``machine_handle``: ``"hangup"`` (immediately end the call if a machine answered, recorded with ``hangup_reason: "amd"``) or ``"continue"`` (proceed to the next action regardless of who answered). The ``amd`` action does not branch to different action ``id`` values for human vs. machine -- with ``machine_handle: "hangup"``, only calls answered by a person survive past the ``amd`` action, so the flow can safely assume a live person from that point on. Set ``async: false`` to pause the flow until AMD analysis completes before executing the next action.

Click-to-Call with Recording
----------------------------

Website visitor clicks to call, conversation is recorded:

.. code::

    Click-to-Call Flow:

    Website          Your Server        VoIPBin           Visitor Phone      Agent
       |                 |                 |                    |              |
       | Click "Call Me" |                 |                    |              |
       +---------------->|                 |                    |              |
       |                 |                 |                    |              |
       |                 | POST /calls     |                    |              |
       |                 +---------------->|                    |              |
       |                 |                 |                    |              |
       |                 |                 | Call visitor       |              |
       |                 |                 +------------------->|              |
       |                 |                 |                    |              |
       |<----------------+<----------------+<-------------------+              |
       | "Calling you..."| Call created   | Ringing            |              |
       |                 |                 |                    |              |
       |                 |                 |<-------------------+              |
       |                 |                 | Answered           |              |
       |                 |                 |                    |              |
       |                 |                 | Start recording    |              |
       |                 |                 |                    |              |
       |                 |                 | Play greeting      |              |
       |                 |                 +------------------->|              |
       |                 |                 |                    |              |
       |                 |                 | Bridge to agent    |              |
       |                 |                 +---------------------------------->|
       |                 |                 |                    |              |
       |                 |                 |                    |<============>|
       |                 |                 |     Recording both directions     |
       |                 |                 |                    |              |

**API Request:**

.. code::

    POST /calls
    {
        "source": {
            "type": "tel",
            "target": "+15551234567",
            "name": "Acme Support"
        },
        "destinations": [
            {
                "type": "tel",
                "target": "+15559876543"
            }
        ],
        "actions": [
            {
                "type": "talk",
                "option": {
                    "text": "Hello! Thank you for requesting a callback from Acme Corp. Please hold while we connect you to an agent.",
                    "language": "en-US"
                }
            },
            {
                "type": "recording_start",
                "option": {
                    "format": "wav"
                }
            },
            {
                "type": "connect",
                "option": {
                    "source": {"type": "tel", "target": "+15551234567"},
                    "destinations": [
                        {"type": "tel", "target": "+15552222222"}
                    ]
                }
            },
            {
                "type": "recording_stop"
            }
        ]
    }

.. note:: **AI Implementation Hint**

   The ``source.target`` in ``POST /calls`` must be a phone number you own, verified via ``GET /numbers``. Flow actions execute only after the destination answers (this is always the case for calls created via ``POST /calls`` -- there is no way to opt into early execution from the public API). The ``recording_start`` action must be placed before ``connect`` in the action list to capture the full conversation, and only ``format: "wav"`` is currently supported. After the call ends, retrieve the recording via ``GET /recordings/{recording-id}`` using the ID from the call's ``recording_ids`` array.

**Webhook Integration:**

.. code::

    Webhook: call_hangup
    {
        "type": "call_hangup",
        "data": {
            "id": "call-uuid",
            "status": "hangup",
            "recording_ids": ["recording-uuid"],
            "hangup_by": "remote",
            "hangup_reason": "normal",
            "tm_progressing": "2026-01-15T09:30:00.000000Z",
            "tm_hangup": "2026-01-15T09:34:05.000000Z"
        }
    }

    Your Server Response:
    1. Fetch recording: GET /recordings/{recording-uuid} until status is "ended"
    2. Download audio: GET /recordingfiles/{recording-uuid} and follow the redirect to a ZIP file
    3. Store in your CRM
    4. Update call log with recording link

Multi-leg Conference Call
-------------------------

Create a conference with multiple participants joining at different times:

.. code::

    Multi-leg Conference:

    Organizer        VoIPBin       Participant A    Participant B    Participant C
        |               |               |                |                |
        | Create        |               |                |                |
        | Conference    |               |                |                |
        +-------------->|               |                |                |
        |               |               |                |                |
        |<--------------+               |                |                |
        | Conf ID       |               |                |                |
        |               |               |                |                |
        | Add self      |               |                |                |
        +-------------->|               |                |                |
        |               |               |                |                |
        |<==============>               |                |                |
        | In conference |               |                |                |
        |               |               |                |                |
        | Dial out to A |               |                |                |
        +-------------->|               |                |                |
        |               | Call A        |                |                |
        |               +-------------->|                |                |
        |               |               |                |                |
        |               |<--------------+                |                |
        |               | Answered      |                |                |
        |               |               |                |                |
        |<==============><==============>                |                |
        | A joins conf  |               |                |                |
        |               |               |                |                |
        | Dial out to B |               |                |                |
        +-------------->|               |                |                |
        |               | Call B        |                |                |
        |               +------------------------------>|                |
        |               |               |                |                |
        |               |<------------------------------+                |
        |               | Answered      |                |                |
        |               |               |                |                |
        |<==============><==============><==============>|                |
        | B joins conf  |               |                |                |
        |               |               |                |                |
        |               |               |                | C dials in     |
        |               |               |                |                |
        |               |<---------------------------------------+-------+
        |               | Inbound call  |                |                |
        |               |               |                |                |
        |<==============><==============><==============>|<==============>|
        | All in conf   |               |                |                |

**Conference Creation:**

.. code::

    Step 1: Create Conference
    POST /conferences
    {
        "type": "conference",
        "name": "Weekly Team Sync",
        "detail": "Weekly sync call",
        "timeout": 0,
        "data": {},
        "pre_flow_id": "00000000-0000-0000-0000-000000000000",
        "post_flow_id": "00000000-0000-0000-0000-000000000000"
    }

    Response:
    {
        "id": "conf-uuid",
        "customer_id": "customer-uuid",
        "type": "conference",
        "status": "progressing",
        "name": "Weekly Team Sync",
        "detail": "Weekly sync call"
    }

    Step 2: Add Organizer via Dial-in
    POST /calls
    {
        "source": {"type": "tel", "target": "+15551111111"},
        "destinations": [{"type": "tel", "target": "+15550000000"}],
        "actions": [
            {
                "type": "conference_join",
                "option": {
                    "conference_id": "conf-uuid"
                }
            }
        ]
    }

    Step 3: Dial Out to Participants
    POST /calls
    {
        "source": {"type": "tel", "target": "+15551111111", "name": "Team Sync"},
        "destinations": [{"type": "tel", "target": "+15552222222"}],
        "actions": [
            {
                "type": "talk",
                "option": {
                    "text": "You are being connected to the Weekly Team Sync.",
                    "language": "en-US"
                }
            },
            {
                "type": "conference_join",
                "option": {
                    "conference_id": "conf-uuid"
                }
            }
        ]
    }

.. note:: **AI Implementation Hint**

   The ``conference_id`` in ``conference_join`` must be obtained from the ``id`` field in the ``POST /conferences`` response or from ``GET /conferences``. The conference is created for your authenticated customer, so the request has no ``customer_id``. Set ``type`` to ``conference`` for more than two participants. Each dial-out to a participant creates a separate billable call. ``conference_id`` is the only option of ``conference_join``. There are no participant roles.

Warm Transfer with Context
--------------------------

Transfer call with context passed to the receiving agent:

.. code::

    Warm Transfer Flow:

    Caller           Agent A          VoIPBin         Agent B
       |                |                |                |
       |<===============>                |                |
       | Talking         |                |                |
       |                |                |                |
       |                | Initiate       |                |
       |                | transfer       |                |
       |                +--------------->|                |
       |                |                |                |
       |<---------------+                |                |
       | (On hold)      |                |                |
       |                |                | Call Agent B   |
       |                |                +--------------->|
       |                |                |                |
       |                |                |<---------------+
       |                |                | Answered       |
       |                |                |                |
       |                |<===============>================|
       |                | Talk to B      |                |
       |                | (Caller on hold)                |
       |                |                |                |
       |                | "Customer has  |                |
       |                |  billing issue"|                |
       |                |                |                |
       |                | Complete       |                |
       |                | transfer       |                |
       |                +--------------->|                |
       |                |                |                |
       |<===============================>=================|
       | Connected to B | (Disconnected) |                |
       |                |                |                |

**API for Attended Transfer:**

.. code::

    Step 1: Agent A initiates transfer
    POST /transfers
    {
        "transfer_type": "attended",
        "transferer_call_id": "call-uuid-of-agent-a",
        "transferee_addresses": [
            {
                "type": "tel",
                "target": "+15553333333"
            }
        ]
    }

    Response:
    {
        "id": "transfer-uuid",
        "type": "attended",
        "transferer_call_id": "call-uuid-of-agent-a",
        "transferee_call_id": "00000000-0000-0000-0000-000000000000",
        "groupcall_id": "consult-groupcall-uuid",
        "transferee_addresses": [
            {"type": "tel", "target": "+15553333333"}
        ]
    }

    Step 2: Agent A talks to Agent B, then completes
    the transfer by hanging up their call.

    Step 3: The caller and Agent B are now connected.

.. note:: **AI Implementation Hint**

   The ``transferer_call_id`` in ``POST /transfers`` must be the UUID of an active call in ``progressing`` status, obtained from ``GET /calls``. The ``transfer_type`` is an enum: ``attended`` or ``blind``. The ``transferee_addresses`` array must contain at least one address (E.164 phone number or extension). The response includes a ``groupcall_id`` (UUID) for the new outbound call to the transfer destination: check it with ``GET /groupcalls/{id}``, whose ``answer_call_id`` is the consult call once Agent B answers. The ``transferee_call_id`` in the response is always all zeros. The consult call to Agent B is a separate billable call.

Call with Real-time Transcription
---------------------------------

Transcribe call in real-time for live captioning or analysis:

.. code::

    Real-time Transcription:

    Caller          VoIPBin         STT Service       Your Server
       |               |                |                  |
       | Speaking      |                |                  |
       +-------------->|                |                  |
       |               |                |                  |
       |               | Audio stream   |                  |
       |               +--------------->|                  |
       |               |                |                  |
       |               |<---------------+                  |
       |               | Transcript:    |                  |
       |               | "I need help"  |                  |
       |               |                |                  |
       |               | WebSocket push |                  |
       |               +---------------------------------->|
       |               |                |                  |
       |               |                |                  | Display
       |               |                |                  | caption
       |               |                |                  |
       | (continues)   |                |                  |
       +-------------->|                |                  |
       |               |                |                  |
       |               | More audio     |                  |
       |               +--------------->|                  |
       |               |                |                  |
       |               |<---------------+                  |
       |               | "with my order"|                  |
       |               |                |                  |
       |               +---------------------------------->|
       |               |                |                  |

**Enable Transcription:**

.. code::

    POST /calls
    {
        "source": {"type": "tel", "target": "+15551234567"},
        "destinations": [{"type": "tel", "target": "+15559876543"}],
        "actions": [
            {
                "type": "transcribe_start",
                "option": {
                    "language": "en-US",
                    "direction": "both"
                }
            },
            {
                "type": "connect",
                "option": {
                    "destinations": [{"type": "tel", "target": "+15552222222"}]
                }
            }
        ]
    }

    WebSocket subscription for real-time transcripts:
    {
        "type": "subscribe",
        "topics": ["customer_id:<your-id>:transcript"]
    }

    Received events:
    {
        "event_type": "transcript_created",
        "transcribe_id": "transcribe-uuid",
        "direction": "in",
        "message": "I need help with my order",
        "offset_ms": 5123
    }

.. note:: **AI Implementation Hint**

   Real-time transcription events are delivered to your customer webhook and to WebSocket subscriptions. To use WebSocket, establish a connection to ``wss://api.voipbin.net/v1.0/ws?token=<token>`` and subscribe to the ``customer_id:<your-id>:transcript`` topic before the call starts to receive all events. The ``direction`` field in transcript events is relative to the transcribed call: ``in`` is the audio received from the party on that call, and ``out`` is the audio sent to that party. Place ``transcribe_start`` before ``connect`` in the action list to capture transcription from the beginning of the conversation.
