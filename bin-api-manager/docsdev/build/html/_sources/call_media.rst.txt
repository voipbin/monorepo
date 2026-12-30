.. _call-media:

Call Media and Codecs
=====================

This section covers audio media handling in VoIPBin, including codec support, quality considerations, and encryption.

.. note:: **AI Implementation Hint**

   Recording and text-to-speech (``talk``) need an answered call. Obtain the ``call-id`` from ``GET /calls`` or from a webhook event (e.g., ``call_progressing``) before issuing media-related API calls. If the call has not been answered yet, ``POST /calls/{id}/recording_start``, ``POST /calls/{id}/talk`` and the matching flow actions answer the call first. A recording request fails if the call does not become ``progressing`` within 2 seconds. Both fail on a call that has ended.

Audio Codec Support
-------------------

VoIPBin accepts the following codecs from SIP and WebRTC endpoints. Inside the platform the audio of a call is converted to G.711 ulaw (8 kHz), so a wideband codec on one side does not make the whole call wideband. The quality column describes the codec itself:

.. code::

    Supported Audio Codecs:

    +----------+------------+-----------+------------------+------------------------+
    | Codec    | Bitrate    | Sample    | Quality          | Use Case               |
    |          |            | Rate      |                  |                        |
    +----------+------------+-----------+------------------+------------------------+
    | G.711    | 64 kbps    | 8 kHz     | Good (PSTN)      | PSTN calls, SIP trunks |
    | (ulaw/   |            |           |                  |                        |
    |  alaw)   |            |           |                  |                        |
    +----------+------------+-----------+------------------+------------------------+
    | G.722    | 64 kbps    | 16 kHz    | Excellent (HD)   | HD voice SIP calls     |
    +----------+------------+-----------+------------------+------------------------+
    | G.729    | 8 kbps     | 8 kHz     | Acceptable       | Low bandwidth links    |
    +----------+------------+-----------+------------------+------------------------+
    | Opus     | 6-510 kbps | 8-48 kHz  | Excellent        | WebRTC, adaptive       |
    |          | (adaptive) |           |                  |                        |
    +----------+------------+-----------+------------------+------------------------+
    | PCMU     | 64 kbps    | 8 kHz     | Good             | Same as G.711 ulaw     |
    +----------+------------+-----------+------------------+------------------------+
    | PCMA     | 64 kbps    | 8 kHz     | Good             | Same as G.711 alaw     |
    +----------+------------+-----------+------------------+------------------------+

**Codec Selection:**

.. code::

    Codec Selection by Call Type:

    PSTN Calls:
    +------------------------------------------+
    | Codec: G.711 (ulaw and alaw offered)     |
    | Other codecs: "codecs" of the provider   |
    | Quality: Standard telephone quality      |
    +------------------------------------------+

    WebRTC Calls:
    +------------------------------------------+
    | Codec: Opus                              |
    | Reason: Adaptive bitrate, loss resilient |
    | Converted to G.711 inside VoIPBin        |
    +------------------------------------------+

    SIP Calls from VoIPBin:
    +------------------------------------------+
    | Default offer: G.711 (ulaw and alaw)     |
    | Other codecs: set "codecs" with          |
    | PUT /outbound_config                     |
    +------------------------------------------+

    SIP Calls to VoIPBin:
    +------------------------------------------+
    | Codec: any codec of the table above      |
    | Converted to G.711 inside VoIPBin        |
    +------------------------------------------+

.. note:: **AI Implementation Hint**

   Codec selection is automatic. You do not need to specify a codec when creating calls. VoIPBin offers G.711 (``PCMU``, ``PCMA``) on PSTN and SIP calls unless ``codecs`` is set on the provider or in the outbound config, and Opus on WebRTC calls. VoIPBin transcodes between the codecs of the two sides. The audio inside VoIPBin is narrowband (8 kHz), also for WebRTC calls.

Audio Quality Factors
---------------------

Several factors affect call audio quality:

.. code::

    Quality Factor: Network Latency

    +------------------------------------------+
    | < 150ms:  Excellent - natural conversation
    | 150-300ms: Good - slight delay noticeable
    | 300-500ms: Fair - conversation difficult
    | > 500ms:  Poor - echo, overlap issues
    +------------------------------------------+


.. code::

    Quality Factor: Packet Loss

    +------------------------------------------+
    | 0%:    Perfect audio
    | 1-2%:  Minor artifacts, acceptable
    | 3-5%:  Noticeable degradation
    | > 5%:  Significant quality loss
    +------------------------------------------+


.. code::

    Quality Factor: Jitter

    +------------------------------------------+
    | Definition: Variation in packet arrival  |
    |                                          |
    | < 20ms:  Excellent                       |
    | 20-50ms: Good (jitter buffer handles)    |
    | > 50ms:  Poor - buffer underruns         |
    +------------------------------------------+


RTP and Media Transport
-----------------------

Real-time Transport Protocol (RTP) carries audio:

.. code::

    RTP Packet Structure:

    +-----------------------------------+
    | V=2|P|X|CC |M| PT |  Sequence #  |   12 bytes
    |           Timestamp              |   header
    |             SSRC                 |
    +-----------------------------------+
    |            Payload               |   Audio
    |        (codec-encoded audio)     |   data
    +-----------------------------------+

    Header Fields:
    +------------------------------------------+
    | V:  Version (always 2)                   |
    | P:  Padding flag                         |
    | X:  Extension flag                       |
    | CC: CSRC count                           |
    | M:  Marker bit (frame boundary)          |
    | PT: Payload type (codec identifier)      |
    | Sequence: Packet ordering                |
    | Timestamp: Sampling instant              |
    | SSRC: Synchronization source ID          |
    +------------------------------------------+

**RTP Port Ranges:**

.. code::

    VoIPBin RTP Ports:

    Media Proxy (the only media address your client talks to):
    +------------------------------------------+
    | Range: 20000-30000 UDP                   |
    | Handles NAT traversal                    |
    | Provides encryption bridging             |
    +------------------------------------------+

    Client Requirements:
    +------------------------------------------+
    | Outbound UDP to this range is required   |
    | SIP and WebRTC calls use the same range  |
    +------------------------------------------+

.. note:: **AI Implementation Hint**

   If a client reports one-way audio or no audio, the most common cause is a firewall blocking UDP traffic on the RTP port range. Open outbound UDP to the range above. WebRTC media uses the same UDP range, so switching to WebRTC does not avoid the firewall. VoIPBin does not provide a TURN server.

Media Encryption
----------------

VoIPBin supports encrypted media for security:

**SRTP (Secure RTP):**

.. code::

    SRTP Encryption:

    +------------------------------------------+
    | Algorithm: AES-128-CM                    |
    | Authentication: HMAC-SHA1-80             |
    | Key exchange: DTLS-SRTP or SDES          |
    +------------------------------------------+

    SRTP Packet:
    +-----------------------------------+
    | RTP Header (not encrypted)        |
    +-----------------------------------+
    | Encrypted Payload                 |
    | (AES-128 Counter Mode)            |
    +-----------------------------------+
    | Authentication Tag (10 bytes)     |
    +-----------------------------------+

**Encryption by Call Type:**

.. code::

    Encryption Matrix:

    +------------------+-------------+-----------+
    | Call Type        | Signaling   | Media     |
    +------------------+-------------+-----------+
    | WebRTC           | WSS (TLS)   | SRTP      |
    | SIP over TLS     | TLS         | SRTP*     |
    | SIP over UDP     | None        | RTP       |
    | PSTN             | N/A         | RTP**     |
    +------------------+-------------+-----------+

    * SRTP if negotiated via SDES or DTLS
    ** PSTN segment is unencrypted (carrier network)

**End-to-End Encryption:**

.. code::

    E2E Encryption Consideration:

    WebRTC to WebRTC:
    +------------------------------------------+
    | Each leg: SRTP encrypted                 |
    | VoIPBin: Decrypts to mix/process         |
    +------------------------------------------+

    WebRTC to PSTN:
    +------------------------------------------+
    | WebRTC leg: SRTP encrypted               |
    | VoIPBin: Decrypts to mix/process         |
    | PSTN leg: Unencrypted (carrier limit)    |
    +------------------------------------------+

    Note: VoIPBin must decrypt media for:
    - Transcoding between codecs
    - Recording
    - Transcription
    - Conferencing (mixing)

.. note:: **AI Implementation Hint**

   WebRTC calls are always encrypted (SRTP) between the client and VoIPBin. PSTN calls are unencrypted on the carrier segment -- this is a carrier limitation, not a VoIPBin limitation. VoIPBin processes the media of every call, so end-to-end encryption between the two parties is not available.

DTMF Handling
-------------

Dual-Tone Multi-Frequency (DTMF) for IVR input:

.. code::

    DTMF Methods:

    RFC 2833 (RTP Events):
    +------------------------------------------+
    | DTMF sent as special RTP packets         |
    | Payload type: 101 (commonly)             |
    | Most reliable for VoIP                   |
    | VoIPBin default method                   |
    +------------------------------------------+

    In-band (Audio):
    +------------------------------------------+
    | DTMF tones in audio stream               |
    | Can be compressed/distorted              |
    | Fallback for legacy systems              |
    +------------------------------------------+

    SIP INFO:
    +------------------------------------------+
    | DTMF in SIP signaling messages           |
    | Not affected by audio path               |
    | Less common                              |
    +------------------------------------------+

**DTMF in Flow Actions:**

.. code::

    Sending DTMF (flow action):
    {
        "type": "digits_send",
        "option": {
            "digits": "1234#",
            "duration": 250,      // ms per digit tone (100-1000)
            "interval": 100       // ms between digits (0-5000)
        }
    }

    Receiving DTMF (flow action):
    {
        "type": "digits_receive",
        "option": {
            "length": 4,          // Number of DTMF events to gather before continuing
            "duration": 10000,    // Timeout ms
            "key": "#"            // DTMF that ends collection early and triggers the next step
        }
    }

.. note:: **AI Implementation Hint**

   DTMF is handled via flow actions (``digits_send`` and ``digits_receive``), not via a direct API endpoint. Include these actions in the ``actions`` array when creating a call via ``POST /calls`` or in a flow via ``POST /flows``. The ``digits`` field accepts ``0-9``, ``A-D``, ``*``, and ``#``, up to 100 keys. The ``duration`` controls how long each tone plays (in milliseconds). Use ``digits_receive`` to collect caller input for IVR menus; its ``key`` option (not ``terminator``) is the DTMF digit that ends collection early.

Recording Formats
-----------------

VoIPBin currently supports a single recording format:

.. code::

    Recording Format Options:

    +--------+------------+-----------+------------------+
    | Format | Codec      | Quality   | File Size        |
    +--------+------------+-----------+------------------+
    | WAV    | PCM        | Lossless  | ~960 KB/min      |
    +--------+------------+-----------+------------------+

    Default and only supported value: wav
    File size is per file. A call recording has two files (in and out).

**Recording Configuration:**

.. code::

    Recording Options (flow action):

    {
        "type": "recording_start",
        "option": {
            "format": "wav",           // only "wav" is currently supported
            "end_of_silence": 0,       // seconds of silence before auto-stop. 0 = no limit
            "end_of_key": "none",      // DTMF that stops the recording: "none", "any", "*", "#"
            "duration": 0              // maximum recording duration in seconds. 0 = no limit
        }
    }

    {
        "type": "recording_stop"
    }

.. note:: **AI Implementation Hint**

   Recording must be started with a ``recording_start`` flow action (or via ``POST /calls/{id}/recording_start``) and stopped with a ``recording_stop`` flow action, ``POST /calls/{id}/recording_stop``, or automatically when the call hangs up. Only ``format: "wav"`` is currently supported. To run a flow when the recording ends, add ``on_end_flow_id`` with a flow ID from ``GET /flows``; leave the field out otherwise, because an empty string makes the action fail. The ``beep_start`` option is not applied; put a ``beep`` action before ``recording_start`` instead. The files are uploaded to cloud storage shortly after the recording ends. Download a recording with ``GET /recordingfiles/{id}``, which redirects to a signed URL that expires after 24 hours. Call the endpoint again each time you need to download. See :ref:`Recording Overview <recording-overview>` for the full recording lifecycle.

Text-to-Speech (TTS)
--------------------

TTS converts text to spoken audio:

.. code::

    TTS Providers:

    Google Cloud TTS (default):
    +------------------------------------------+
    | Voices: 200+ in 40+ languages            |
    | Quality: Neural and Standard             |
    | SSML: Supported                          |
    +------------------------------------------+

    AWS Polly:
    +------------------------------------------+
    | Voices: 60+ in 30+ languages             |
    | Quality: Standard                        |
    | SSML: Supported                          |
    +------------------------------------------+

    Provider Fallback:
    +------------------------------------------+
    | If the selected provider fails, the      |
    | system falls back to the alternative     |
    | provider with the default voice for the  |
    | language.                                |
    +------------------------------------------+

    TTS Action Example:
    {
        "type": "talk",
        "option": {
            "text": "Hello, welcome to our service.",
            "language": "en-US",
            "provider": "gcp",                  // Optional: "gcp" or "aws"
            "voice_id": "en-US-Neural2-C"       // Optional: provider-specific voice
        }
    }

**SSML Support:**

.. code::

    SSML (Speech Synthesis Markup Language):

    Basic Example:
    {
        "type": "talk",
        "option": {
            "text": "<speak>Your balance is <say-as interpret-as='currency'>$123.45</say-as></speak>",
            "language": "en-US"
        }
    }

    Common SSML Tags:
    +------------------------------------------+
    | <break time='500ms'/>  - Pause           |
    | <emphasis>            - Stress word      |
    | <prosody rate='slow'> - Speed control    |
    | <say-as>              - Format numbers   |
    | <phoneme>             - Pronunciation    |
    +------------------------------------------+

Speech-to-Text (STT)
--------------------

Real-time transcription of audio:

.. code::

    STT Configuration:

    {
        "type": "transcribe_start",
        "option": {
            "language": "en-US",
            "direction": "both",         // "in", "out", "both". default: "both"
            "provider": "gcp"            // "gcp" or "aws"
        }
    }

    Supported Languages:
    +------------------------------------------+
    | 70+ languages and regional variants      |
    | See: transcribe_overview for full list   |
    +------------------------------------------+

**STT Accuracy Tips:**

.. code::

    Improve Transcription Accuracy:

    1. Correct Language:
       +------------------------------------------+
       | Specify exact locale: "en-US" vs "en-GB" |
       | Affects vocabulary and accent models     |
       +------------------------------------------+

    2. Audio Quality:
       +------------------------------------------+
       | Clear audio = better transcription       |
       | Minimize background noise                |
       | Use headsets for agents                  |
       +------------------------------------------+

    3. Sample Rate:
       +------------------------------------------+
       | Calls are transcribed at 8 kHz           |
       | A higher endpoint rate does not help     |
       +------------------------------------------+

.. note:: **AI Implementation Hint**

   Transcription events are delivered to your customer webhook and to WebSocket subscriptions. For WebSocket, subscribe to ``customer_id:<your-id>:transcript``; for the webhook, filter by the ``transcript_created`` type. Each event contains the ``direction`` (``in`` or ``out``) so you can distinguish which party is speaking. The ``language`` parameter must use the exact locale code (e.g., ``en-US``, not ``en``).

Bandwidth Requirements
----------------------

Plan network capacity based on call types:

.. code::

    Bandwidth per Call:

    Audio Only (G.711):
    +------------------------------------------+
    | RTP payload: 64 kbps                     |
    | + Headers: ~15 kbps                      |
    | = Total: ~80 kbps per direction          |
    | Bidirectional: ~160 kbps per call        |
    +------------------------------------------+

    Audio Only (Opus):
    +------------------------------------------+
    | Adaptive: 6-128 kbps                     |
    | Typical: 24-32 kbps                      |
    | + Headers: ~15 kbps                      |
    | Bidirectional: ~100 kbps per call        |
    +------------------------------------------+

**Capacity Planning:**

.. code::

    Example: 100 Concurrent Calls

    Audio Only (G.711):
    +------------------------------------------+
    | 100 calls x 160 kbps = 16 Mbps           |
    | Recommended: 20 Mbps (headroom)          |
    +------------------------------------------+

    Audio Only (Opus):
    +------------------------------------------+
    | 100 calls x 100 kbps = 10 Mbps           |
    | Recommended: 15 Mbps (headroom)          |
    +------------------------------------------+

Quality Monitoring
------------------

Check call quality with these values:

.. code::

    Available Values (via API):

    Call Level (GET /calls/{id}):
    +------------------------------------------+
    | tm_ringing      - When ringing started   |
    | tm_progressing  - When it was answered   |
    | tm_hangup       - When the call ended    |
    | hangup_reason   - Why the call ended     |
    +------------------------------------------+

    Media Level (rtcp_stats of
    GET /timelines/calls/{id}/sip-analysis):
    +------------------------------------------+
    | jitter          - Jitter in ms           |
    | packet_loss_pct - % packets lost         |
    | rtt             - Round trip in us       |
    | mos             - Mean Opinion Score     |
    +------------------------------------------+

    MOS Score Reference:
    +------------------------------------------+
    | 4.3-5.0: Excellent (HD quality)          |
    | 4.0-4.3: Good (toll quality)             |
    | 3.6-4.0: Fair (acceptable)               |
    | 3.1-3.6: Poor (degraded)                 |
    | < 3.1:   Bad (unacceptable)              |
    +------------------------------------------+

.. note:: **AI Implementation Hint**

   The call object has no duration field. Calculate the durations from ``tm_ringing``, ``tm_progressing`` and ``tm_hangup`` of ``GET /calls/{call-id}`` after the call ends. The media values come from ``GET /timelines/calls/{call-id}/sip-analysis`` after the call ends; ``rtcp_stats`` is ``null`` when no statistics were captured. A MOS score below 3.6 typically indicates network issues (high latency, packet loss, or jitter) rather than a VoIPBin platform problem.
