.. _call-sequences:

Internal Call Sequences
=======================

This section reveals how calls flow through VoIPBin's internal components. Understanding these sequences helps developers debug issues and optimize their integrations.

.. note:: **AI Implementation Hint**

   These internal sequences are provided for debugging and understanding purposes. As an API consumer, you interact only with ``api-manager`` (via REST API) and receive events via webhooks or WebSocket. You do not need to interact with internal components (Kamailio, Asterisk, RabbitMQ) directly.

Inbound PSTN Call Flow
----------------------

When someone calls your VoIPBin number from a regular phone:

.. code::

    Inbound PSTN Call - Complete Internal Flow:

      PSTN Carrier      Kamailio        Asterisk       asterisk-proxy           call-manager              flow-manager
            |               |               |                 |                       |                         |
            | SIP INVITE    |               |                 |                       |                         |
            +-------------->|               |                 |                       |                         |
            |               |               |                 |                       |                         |
            |               | SIP INVITE    |                 |                       |                         |
            |               +-------------->|                 |                       |                         |
            |               |               |                 |                       |                         |
            |               |               | StasisStart     |                       |                         |
            |               |               | (ARI event)     |                       |                         |
            |               |               +---------------->|                       |                         |
            |               |               |                 |                       |                         |
            |               |               |                 | Publish:              |                         |
            |               |               |                 | asterisk.all.event    |                         |
            |               |               |                 +---------------------->|                         |
            |               |               |                 |                       |                         |
            |               |               |                 |                       | Look up number          |
            |               |               |                 |                       | -> call_flow_id         |
            |               |               |                 |                       |                         |
            |               |               |                 |                       | RPC: Create activeflow  |
            |               |               |                 |                       +------------------------>|
            |               |               |                 |                       |                         |
            |               |               |                 |                       | Create call record      |
            |               |               |                 |                       | (MySQL)                 |
            |               |               |                 |                       |                         |
            |               |               |                 |                       | RPC: Get next action    |
            |               |               |                 |                       +------------------------>|
            |               |               |                 |                       |                         |
            |               |               |                 |                       | Action: answer          |
            |               |               |                 |                       |<------------------------+
            |               |               |                 |                       |                         |
            |               |               |                 | RPC: Answer           |                         |
            |               |               |                 |<----------------------+                         |
            |               |               |                 |                       |                         |
            |               |               | ARI: Answer     |                       |                         |
            |               |               |<----------------+                       |                         |
            |               |               |                 |                       |                         |
            | 200 OK        |               |                 |                       |                         |
            |<------------------------------+                 |                       |                         |
            |               |               |                 |                       |                         |
            | ACK           |               |                 |                       |                         |
            +------------------------------>|                 |                       |                         |
            |               |               |                 |                       |                         |
            | RTP Media     |               |                 |                       |                         |
            |<=============================>|                 |                       |                         |
            |               |               |                 |                       |                         |
            |               |               |                 |                       | RPC: Get next action    |
            |               |               |                 |                       +------------------------>|
            |               |               |                 |                       |                         |

**Key Internal Components:**

.. code::

    Component Responsibilities:

    Kamailio (SIP Proxy):
    +------------------------------------------+
    | o Receives SIP from carriers             |
    | o Authenticates SIP trunks               |
    | o Routes to appropriate Asterisk         |
    | o Load balances across Asterisk farm     |
    | o Handles NAT traversal                  |
    +------------------------------------------+

    Asterisk (Media Server):
    +------------------------------------------+
    | o Manages call channels                  |
    | o Handles media (RTP)                    |
    | o Executes Stasis application            |
    | o Provides ARI (Asterisk REST Interface) |
    | o Bridges channels for conferencing      |
    +------------------------------------------+

    asterisk-proxy:
    +------------------------------------------+
    | o Connects to Asterisk ARI WebSocket     |
    | o Translates ARI events to RabbitMQ      |
    | o Publishes to asterisk.all.event        |
    | o One proxy per Asterisk instance        |
    +------------------------------------------+

    call-manager:
    +------------------------------------------+
    | o Processes ARI events                   |
    | o Creates/updates call records           |
    | o Manages call lifecycle                 |
    | o Triggers flow execution                |
    | o Publishes call events                  |
    +------------------------------------------+

    flow-manager:
    +------------------------------------------+
    | o Selects the next action of a flow      |
    | o Returns call actions to call-manager   |
    | o Manages activeflow state               |
    | o Handles branching and loops            |
    +------------------------------------------+

.. note:: **AI Implementation Hint**

   For inbound calls, the flow that executes is determined by the phone number configuration. The destination number is looked up to find the associated ``call_flow_id``. Configure your number's flow assignment via ``PUT /numbers/{number-id}`` with the ``call_flow_id`` field. Verify your number configuration with ``GET /numbers/{number-id}``.

Outbound API Call Flow
----------------------

When you create a call via the API:

.. code::

    Outbound API Call - Complete Flow:

        Your App               api-manager            call-manager              flow-manager          Asterisk         Destination
            |                       |                       |                         |                   |                 |
            | POST /calls           |                       |                         |                   |                 |
            +---------------------->|                       |                         |                   |                 |
            |                       |                       |                         |                   |                 |
            |                       | Check token           |                         |                   |                 |
            |                       | and permission        |                         |                   |                 |
            |                       |                       |                         |                   |                 |
            |                       | RPC: Create temp flow (if actions given)        |                   |                 |
            |                       +------------------------------------------------>|                   |                 |
            |                       |                       |                         |                   |                 |
            |                       | RPC: Create call      |                         |                   |                 |
            |                       +---------------------->|                         |                   |                 |
            |                       |                       |                         |                   |                 |
            |                       |                       | RPC: Create activeflow  |                   |                 |
            |                       |                       +------------------------>|                   |                 |
            |                       |                       |                         |                   |                 |
            |                       |                       | Create call record      |                   |                 |
            |                       |                       | (status: dialing)       |                   |                 |
            |                       |                       |                         |                   |                 |
            |                       |                       | ARI: Create channel     |                   |                 |
            |                       |                       +-------------------------------------------->|                 |
            |                       |                       |                         |                   |                 |
            |                       | Calls, groupcalls     |                         |                   |                 |
            |                       |<----------------------+                         |                   |                 |
            |                       |                       |                         |                   |                 |
            | 200 OK                |                       |                         |                   |                 |
            | calls[], groupcalls[] |                       |                         |                   |                 |
            |<----------------------+                       |                         |                   |                 |
            |                       |                       |                         |                   |                 |
            |                       |                       | StasisStart             |                   |                 |
            |                       |                       |<--------------------------------------------+                 |
            |                       |                       |                         |                   |                 |
            |                       |                       | ARI: Dial               |                   |                 |
            |                       |                       +-------------------------------------------->|                 |
            |                       |                       |                         |                   |                 |
            |                       |                       |                         |                   | SIP INVITE      |
            |                       |                       |                         |                   +---------------->|
            |                       |                       |                         |                   |                 |
            |                       |                       |                         |                   | 180 Ringing     |
            |                       |                       |                         |                   |<----------------+
            |                       |                       |                         |                   |                 |
            |                       |                       | ChannelStateChange (ringing)                |                 |
            |                       |                       |<--------------------------------------------+                 |
            |                       |                       |                         |                   |                 |
            | Webhook: call_ringing |                       |                         |                   |                 |
            |<----------------------------------------------+                         |                   |                 |
            |                       |                       |                         |                   |                 |
            |                       |                       |                         |                   | 200 OK          |
            |                       |                       |                         |                   |<----------------+
            |                       |                       |                         |                   |                 |
            |                       |                       | ChannelStateChange (up) |                   |                 |
            |                       |                       |<--------------------------------------------+                 |
            |                       |                       |                         |                   |                 |
            |                       |                       | Update status           |                   |                 |
            |                       |                       | = progressing           |                   |                 |
            |                       |                       |                         |                   |                 |
            | Webhook: call_progressing                     |                         |                   |                 |
            |<----------------------------------------------+                         |                   |                 |
            |                       |                       |                         |                   |                 |
            |                       |                       | RPC: Get next action    |                   |                 |
            |                       |                       +------------------------>|                   |                 |
            |                       |                       |                         |                   |                 |
            |                       |                       | Action                  |                   |                 |
            |                       |                       |<------------------------+                   |                 |
            |                       |                       |                         |                   |                 |
            |                       |                       | Run the action          |                   |                 |
            |                       |                       |                         |                   |                 |
        |                 |               |                  |               |               |

.. note:: **AI Implementation Hint**

   The ``POST /calls`` response returns before the call connects. It is an object with a ``calls`` array and a ``groupcalls`` array, and each new call has the status ``dialing``. To know when the call is answered, either poll ``GET /calls/{call-id}`` for status ``progressing``, or subscribe to the ``call_progressing`` webhook event. If you provide ``actions`` in the ``POST /calls`` request, a temporary flow is created automatically -- you do not need to create a flow separately via ``POST /flows``.

WebRTC Call Flow
----------------

WebRTC calls (browser-to-phone or browser-to-browser):

.. code::

    WebRTC Inbound Call Flow:

         Browser                Kamailio              Asterisk            call-manager             Destination
            |                       |                     |                     |                       |
            | WSS Connect           |                     |                     |                       |
            +---------------------->|                     |                     |                       |
            |                       |                     |                     |                       |
            | SIP INVITE            |                     |                     |                       |
            | (SDP offer)           |                     |                     |                       |
            +---------------------->|                     |                     |                       |
            |                       |                     |                     |                       |
            | Authentication        |                     |                     |                       |
            | challenge             |                     |                     |                       |
            |<----------------------+                     |                     |                       |
            |                       |                     |                     |                       |
            | SIP INVITE            |                     |                     |                       |
            | (with credentials)    |                     |                     |                       |
            +---------------------->|                     |                     |                       |
            |                       |                     |                     |                       |
            |                       | SIP INVITE          |                     |                       |
            |                       +-------------------->|                     |                       |
            |                       |                     |                     |                       |
            |                       |                     | StasisStart         |                       |
            |                       |                     +-------------------->|                       |
            |                       |                     |                     |                       |
            |                       |                     |                     | Start the flow        |
            |                       |                     |                     | (connect)             |
            |                       |                     |                     |                       |
            |                       |                     | ARI: Dial           |                       |
            |                       |                     |<--------------------+                       |
            |                       |                     |                     |                       |
            |                       |                     | Call the destination                        |
            |                       |                     +-------------------------------------------->|
            |                       |                     |                     |                       |
            |                       |                     | Answer              |                       |
            |                       |                     |<--------------------------------------------+
            |                       |                     |                     |                       |
            |                       | 200 OK              |                     |                       |
            |                       |<--------------------+                     |                       |
            |                       |                     |                     |                       |
            | 200 OK                |                     |                     |                       |
            | (SDP answer)          |                     |                     |                       |
            |<----------------------+                     |                     |                       |
            |                       |                     |                     |                       |
            | ICE and DTLS-SRTP     |                     |                     |                       |
            | handshake (RTPEngine) |                     |                     |                       |
            |<=====================>|                     |                     |                       |
            |                       |                     |                     |                       |
            | SRTP                  |                     |                     |                       |
            |<=====================>|                     |                     |                       |
            |                       |                     |                     |                       |
            |                       | RTP                 |                     |                       |
            |                       |<===================>|                     |                       |
            |                       |                     |                     |                       |
            |                       |                     | RTP                 |                       |
            |                       |                     |<===========================================>|
            |                       |                     |                     |                       |

**WebRTC vs PSTN Differences:**

.. code::

    Protocol Comparison:

    +------------------+------------------+------------------+
    | Aspect           | PSTN Call        | WebRTC Call      |
    +------------------+------------------+------------------+
    | Signaling        | SIP over UDP/TCP | SIP over WSS     |
    | Media            | RTP              | SRTP (encrypted) |
    | NAT Traversal    | Kamailio handles | ICE/STUN         |
    | Codec negotiation| SIP SDP          | WebRTC SDP       |
    | Entry point      | Kamailio         | Kamailio         |
    | Audio quality    | G.711 (64kbps)   | Opus (variable)  |
    +------------------+------------------+------------------+

.. note:: **AI Implementation Hint**

   WebRTC calls use SIP over WebSocket (WSS) and enter through Kamailio like other SIP calls. They do not go through ``api-manager``, so an API token or access key is not used. A browser client that calls from an extension authenticates with the username and password of that extension. If a WebRTC call connects but has no audio, check the ICE connection state in the browser. A firewall that blocks UDP is a common cause.

SIP Trunk Call Flow
-------------------

Calls between registered SIP endpoints (extensions):

.. code::

    SIP Trunk Extension-to-Extension:

       Extension A        Kamailio          Asterisk          call-manager          registrar-mgr        Extension B
            |                 |                 |                   |                     |                   |
            | REGISTER        |                 |                   |                     |                   |
            +---------------->|                 |                   |                     |                   |
            |                 |                 |                   |                     |                   |
            |                 | REGISTER        |                   |                     |                   |
            |                 +---------------->|                   |                     |                   |
            |                 |                 |                   |                     |                   |
            |                 |                 | Store contact     |                     |                   |
            |                 |                 |                   |                     |                   |
            | 200 OK          |                 |                   |                     |                   |
            |<----------------------------------+                   |                     |                   |
            |                 |                 |                   |                     |                   |
            |                 |                 | REGISTER (through Kamailio, same steps) |                   |
            |                 |                 |<------------------------------------------------------------+
            |                 |                 |                   |                     |                   |
            | INVITE          |                 |                   |                     |                   |
            | (to ext B)      |                 |                   |                     |                   |
            +---------------->|                 |                   |                     |                   |
            |                 |                 |                   |                     |                   |
            |                 | Authenticate    |                   |                     |                   |
            |                 |                 |                   |                     |                   |
            |                 | INVITE          |                   |                     |                   |
            |                 +---------------->|                   |                     |                   |
            |                 |                 |                   |                     |                   |
            |                 |                 | StasisStart       |                     |                   |
            |                 |                 +------------------>|                     |                   |
            |                 |                 |                   |                     |                   |
            |                 |                 |                   | RPC: Get contacts   |                   |
            |                 |                 |                   | of extension B      |                   |
            |                 |                 |                   +-------------------->|                   |
            |                 |                 |                   |                     |                   |
            |                 |                 |                   | Contact URIs        |                   |
            |                 |                 |                   |<--------------------+                   |
            |                 |                 |                   |                     |                   |
            |                 |                 | ARI: Dial         |                     |                   |
            |                 |                 |<------------------+                     |                   |
            |                 |                 |                   |                     |                   |
            |                 |                 | INVITE (through Kamailio)               |                   |
            |                 |                 +------------------------------------------------------------>|
            |                 |                 |                   |                     |                   |
            |                 |                 | 200 OK            |                     |                   |
            |                 |                 |<------------------------------------------------------------+
            |                 |                 |                   |                     |                   |
            | 200 OK          |                 |                   |                     |                   |
            |<----------------------------------+                   |                     |                   |
            |                 |                 |                   |                     |                   |
            | RTP Media (RTPEngine)             |                   |                     |                   |
            |<=================================>|                   |                     |                   |
            |                 |                 |                   |                     |                   |
            |                 |                 | RTP Media (RTPEngine)                   |                   |
            |                 |                 |<===========================================================>|
            |                 |                 |                   |                     |                   |
         |              |               |               |               |

Call Recording Sequence
-----------------------

How recording starts and stops:

.. code::

    Recording Start Sequence:

      flow-manager            call-manager                Asterisk       asterisk-proxy      storage-manager           GCS
            |                       |                         |                 |                   |                   |
            | RPC: Get next action  |                         |                 |                   |                   |
            |<----------------------+                         |                 |                   |                   |
            |                       |                         |                 |                   |                   |
            | Action:               |                         |                 |                   |                   |
            | recording_start       |                         |                 |                   |                   |
            +---------------------->|                         |                 |                   |                   |
            |                       |                         |                 |                   |                   |
            |                       | ARI: Snoop channels     |                 |                   |                   |
            |                       | (in and out)            |                 |                   |                   |
            |                       +------------------------>|                 |                   |                   |
            |                       |                         |                 |                   |                   |
            |                       | Create recording        |                 |                   |                   |
            |                       | record (initiating)     |                 |                   |                   |
            |                       |                         |                 |                   |                   |
            |                       | ARI: Record channels    |                 |                   |                   |
            |                       +------------------------>|                 |                   |                   |
            |                       |                         |                 |                   |                   |
            |                       | RecordingStarted        |                 |                   |                   |
            |                       |<------------------------+                 |                   |                   |
            |                       |                         |                 |                   |                   |
            |                       | Status: recording       |                 |                   |                   |
            |                       | recording_started       |                 |                   |                   |
            |                       |                         |                 |                   |                   |
            | RPC: Get next action  |                         |                 |                   |                   |
            |<----------------------+                         |                 |                   |                   |
            |                       |                         |                 |                   |                   |
            |                       |                         | (Call           |                   |                   |
            |                       |                         | continues...)   |                   |                   |
            |                       |                         |                 |                   |                   |
            | Action:               |                         |                 |                   |                   |
            | recording_stop        |                         |                 |                   |                   |
            | (or hangup)           |                         |                 |                   |                   |
            +---------------------->|                         |                 |                   |                   |
            |                       |                         |                 |                   |                   |
            |                       | ARI: Hang up the        |                 |                   |                   |
            |                       | snoop channels          |                 |                   |                   |
            |                       +------------------------>|                 |                   |                   |
            |                       |                         |                 |                   |                   |
            |                       | RecordingFinished       |                 |                   |                   |
            |                       |<------------------------+                 |                   |                   |
            |                       |                         |                 |                   |                   |
            |                       | Status: ended           |                 |                   |                   |
            |                       | recording_finished      |                 |                   |                   |
            |                       |                         |                 |                   |                   |
            |                       | RPC: Move recording files                 |                   |                   |
            |                       +------------------------------------------>|                   |                   |
            |                       |                         |                 |                   |                   |
            |                       |                         |                 | Upload the files  |                   |
            |                       |                         |                 +-------------------------------------->|
            |                       |                         |                 |                   |                   |
            |                       | Done                    |                 |                   |                   |
            |                       |<------------------------------------------+                   |                   |
            |                       |                         |                 |                   |                   |
            |                       | RPC: Create file (one per recording file) |                   |                   |
            |                       +-------------------------------------------------------------->|                   |
            |                       |                         |                 |                   |                   |
            |                       |                         |                 |                   | Move to storage   |
            |                       |                         |                 |                   +------------------>|
            |                       |                         |                 |                   |                   |
         |               |               |               |              |

.. note:: **AI Implementation Hint**

   Recording upload to cloud storage is asynchronous. The files are not available immediately after the call ends. Wait for the ``recording_finished`` event, or poll ``GET /recordings/{recording-id}`` until ``status`` is ``ended``. The files are stored shortly after that. Then call ``GET /recordingfiles/{recording-id}``, which redirects to a signed URL of a ZIP file. If the ZIP file is empty or a file is missing, wait a few seconds and call the endpoint again. The signed URL expires after 24 hours; call the endpoint again each time you need to download. If the call hangs up before ``recording_stop`` executes, the recording is stopped and uploaded automatically.

**Recording File Lifecycle:**

.. code::

    Recording Storage Flow:

    1. During Call:
       +------------------------------------------+
       | Location: Asterisk local disk            |
       | Format: WAV (uncompressed)               |
       | Path: /var/spool/asterisk/recording/     |
       +------------------------------------------+

    2. After Recording Ends:
       +------------------------------------------+
       | Format: WAV (only supported format)      |
       | Call: two files, in and out              |
       | Uploaded as-is, no transcoding           |
       +------------------------------------------+

    3. Upload to Cloud:
       +------------------------------------------+
       | Destination: Google Cloud Storage        |
       | Stored as files of the recording         |
       | Download: GET /recordingfiles/<id>       |
       | Access: Signed URLs (24 hours)           |
       +------------------------------------------+

    4. Cleanup:
       +------------------------------------------+
       | Local file: Deleted after upload         |
       | Cloud files: Kept until you delete them  |
       | Delete: DELETE /recordings/<id>          |
       +------------------------------------------+

AI Voice Call Sequence
----------------------

Calls with AI assistant (Pipecat integration):

.. code::

    AI Voice Call - Detailed Flow:

         Caller           Asterisk             pipecat-manager           pipecat-runner                LLM
            |                 |                       |                         |                       |
            | Call Answered   |                       |                         |                       |
            +---------------->|                       |                         |                       |
            |                 |                       |                         |                       |
            |                 |                       | HTTP: Start session     |                       |
            |                 |                       +------------------------>|                       |
            |                 |                       |                         |                       |
            |                 |                       | WebSocket Connect       |                       |
            |                 |                       |<------------------------+                       |
            |                 |                       |                         |                       |
            |                 | WebSocket audio       |                         |                       |
            |                 | (16kHz PCM)           |                         |                       |
            |                 |<--------------------->|                         |                       |
            |                 |                       |                         |                       |
            | Speak:          |                       |                         |                       |
            | "Hello"         |                       |                         |                       |
            +---------------->|                       |                         |                       |
            |                 |                       |                         |                       |
            |                 | Audio                 |                         |                       |
            |                 | (16kHz PCM)           |                         |                       |
            |                 +---------------------->|                         |                       |
            |                 |                       |                         |                       |
            |                 |                       | Protobuf frame          |                       |
            |                 |                       | (16kHz PCM)             |                       |
            |                 |                       +------------------------>|                       |
            |                 |                       |                         |                       |
            |                 |                       |                         | STT: speech to text   |
            |                 |                       |                         |                       |
            |                 |                       |                         | "Hello"               |
            |                 |                       |                         +---------------------->|
            |                 |                       |                         |                       |
            |                 |                       |                         | LLM Response          |
            |                 |                       |                         |<----------------------+
            |                 |                       |                         |                       |
            |                 |                       |                         | TTS: Generate audio   |
            |                 |                       |                         |                       |
            |                 |                       | Protobuf frame          |                       |
            |                 |                       |<------------------------+                       |
            |                 |                       |                         |                       |
            |                 |                       | Resample to 16kHz       |                       |
            |                 |                       | if needed               |                       |
            |                 |                       |                         |                       |
            |                 | Audio                 |                         |                       |
            |                 | (16kHz PCM)           |                         |                       |
            |                 |<----------------------+                         |                       |
            |                 |                       |                         |                       |
            | AI speaks       |                       |                         |                       |
            |<----------------+                       |                         |                       |
            |                 |                       |                         |                       |

.. note:: **AI Implementation Hint**

   The AI voice call uses a WebSocket connection to bridge Asterisk audio to the Pipecat pipeline. The audio is 16kHz 16-bit mono PCM in both directions. Speech from the TTS provider is resampled to 16kHz only when its rate is different. This happens automatically. If the AI voice sounds unnatural or there is high latency, the issue is typically in the LLM response time or TTS generation, not in the audio pipeline.

**AI Tool Calling Sequence:**

.. code::

    LLM Tool Call (e.g., connect_call):

           LLM               pipecat-runner                pipecat-manager               ai-manager
            |                       |                             |                           |
            | Function call:        |                             |                           |
            | connect_call          |                             |                           |
            +---------------------->|                             |                           |
            |                       |                             |                           |
            |                       | HTTP POST /<id>/tools       |                           |
            |                       +---------------------------->|                           |
            |                       |                             |                           |
            |                       |                             | RPC: Execute tool         |
            |                       |                             +-------------------------->|
            |                       |                             |                           |
            |                       |                             | Tool result               |
            |                       |                             |<--------------------------+
            |                       |                             |                           |
            |                       | HTTP response               |                           |
            |                       |<----------------------------+                           |
            |                       |                             |                           |
            | Function result       |                             |                           |
            |<----------------------+                             |                           |
            |                       |                             |                           |
            | (LLM uses the         |                             |                           |
            | result to answer)     |                             |                           |
            |                       |                             |                           |

Conference Bridge Sequence
--------------------------

Multi-party conference call setup:

.. code::

    Conference Join Sequence:

       Participant        call-manager              flow-manager             conference-manager           Asterisk
            |                   |                         |                           |                       |
            | Call Answered     |                         |                           |                       |
            +------------------>|                         |                           |                       |
            |                   |                         |                           |                       |
            |                   | RPC: Get next action    |                           |                       |
            |                   +------------------------>|                           |                       |
            |                   |                         |                           |                       |
            |                   |                         | Action:                   |                       |
            |                   |                         | conference_join           |                       |
            |                   |                         |                           |                       |
            |                   |                         | RPC: Join conference      |                       |
            |                   |                         +-------------------------->|                       |
            |                   |                         |                           |                       |
            |                   |                         |                           | Get conference        |
            |                   |                         |                           | Create                |
            |                   |                         |                           | conferencecall        |
            |                   |                         |                           |                       |
            |                   |                         | Actions:                  |                       |
            |                   |                         | confbridge_join           |                       |
            |                   |                         |<--------------------------+                       |
            |                   |                         |                           |                       |
            |                   | Action:                 |                           |                       |
            |                   | confbridge_join         |                           |                       |
            |                   |<------------------------+                           |                       |
            |                   |                         |                           |                       |
            |                   | ARI: Create bridge (if not exist)                   |                       |
            |                   +---------------------------------------------------------------------------->|
            |                   |                         |                           |                       |
            |                   | ARI: Join the call to the bridge                    |                       |
            |                   +---------------------------------------------------------------------------->|
            |                   |                         |                           |                       |
            |                   |                         |                           |                       | Mix audio
            |                   |                         |                           |                       | with other
            |                   |                         |                           |                       | participants
            |                   |                         |                           |                       |
            |                   | Event: confbridge_joined                            |                       |
            |                   +---------------------------------------------------->|                       |
            |                   |                         |                           |                       |
            |                   |                         |                           | Conferencecall:       |
            |                   |                         |                           | joined                |
            |                   |                         |                           |                       |
            | Hear other participants                     |                           |                       |
            |<------------------------------------------------------------------------------------------------+
            |                   |                         |                           |                       |

    The conference must exist before a call can join it.

**Conference Audio Mixing:**

.. code::

    Conference Bridge Audio Flow:

    +----------------+       +----------------+       +----------------+
    | Participant A  |       | Participant B  |       | Participant C  |
    +-------+--------+       +-------+--------+       +-------+--------+
            |                        |                        |
            | Audio A                | Audio B                | Audio C
            v                        v                        v
    +-----------------------------------------------------------------------+
    |                        Asterisk Bridge                                |
    |                                                                       |
    |   Audio Mixing:                                                       |
    |   +-----------------------------------------------------------+       |
    |   |  To A: Mix(B + C)                                         |       |
    |   |  To B: Mix(A + C)                                         |       |
    |   |  To C: Mix(A + B)                                         |       |
    |   +-----------------------------------------------------------+       |
    |                                                                       |
    |   Each participant hears everyone except themselves                   |
    +-----------------------------------------------------------------------+
            |                        |                        |
            | Mix(B+C)               | Mix(A+C)               | Mix(A+B)
            v                        v                        v
    +-------+--------+       +-------+--------+       +-------+--------+
    | Participant A  |       | Participant B  |       | Participant C  |
    +----------------+       +----------------+       +----------------+

.. note:: **AI Implementation Hint**

   Conference audio mixing is handled by Asterisk bridges internally. As an API consumer, you join participants to a conference via the ``conference_join`` flow action with a ``conference_id``. Each participant is a separate call (and separately billed). The conference bridge automatically handles audio mixing so each participant hears all others but not themselves.

Event Publication Sequence
--------------------------

How call events propagate through the system:

.. code::

    Event Publication Flow:

        Asterisk            call-manager                RabbitMQ             webhook-manager         billing-manager
            |                     |                         |                       |                       |
            | ChannelDestroyed    |                         |                       |                       |
            | (call ended)        |                         |                       |                       |
            +-------------------->|                         |                       |                       |
            |                     |                         |                       |                       |
            |                     | Update Call Record:     |                       |                       |
            |                     | status=hangup           |                       |                       |
            |                     |                         |                       |                       |
            |                     | Publish event:          |                       |                       |
            |                     | call_hangup             |                       |                       |
            |                     +------------------------>|                       |                       |
            |                     |                         |                       |                       |
            |                     |                         | Deliver to subscribers                        |
            |                     |                         +---------------------------------------------->|
            |                     |                         |                       |                       |
            |                     | RPC: Send webhook       |                       |                       |
            |                     | (call_hangup)           |                       |                       |
            |                     +------------------------>|                       |                       |
            |                     |                         |                       |                       |
            |                     |                         | Deliver request       |                       |
            |                     |                         +---------------------->|                       |
            |                     |                         |                       |                       |
            |                     |                         |                       | Look up               |
            |                     |                         |                       | webhook config        |
            |                     |                         |                       |                       |
            |                     |                         |                       | Send to customer      |
            |                     |                         |                       | endpoint              |
            |                     |                         |                       |                       |
            |                     |                         |                       |                       | Calculate
            |                     |                         |                       |                       | call cost
            |                     |                         |                       |                       |
            |                     |                         |                       |                       | Update
            |                     |                         |                       |                       | balance
            |                     |                         |                       |                       |

.. note:: **AI Implementation Hint**

   Events are published to RabbitMQ, and each service receives only the event types it subscribes to. As an API consumer, you receive events via webhooks (HTTP POST to your endpoint) or via WebSocket subscription. For webhooks, VoIPBin tries again only if no response starts within 15 seconds, the connection fails, or your endpoint returns a ``5xx`` status, up to 3 attempts in total. Always return HTTP 200 immediately and process the webhook asynchronously to avoid timeouts.

**Event Types and Subscribers:**

.. code::

    Call Event Subscriptions:

    Event Type          Subscribers
    ─────────────────────────────────────────────────────────
    call_progressing    billing-manager, interpret-manager
    call_hangup         billing-manager, campaign-manager,
                        queue-manager, transfer-manager,
                        ai-manager, transcribe-manager,
                        interpret-manager
    recording_started,  billing-manager
    recording_finished
    transcribe_done     interpret-manager

    timeline-manager receives every event, including call_created,
    call_ringing and transcribe_created.
    webhook-manager is not a subscriber. The publishing service sends it
    a separate request for each event that goes to the customer.
