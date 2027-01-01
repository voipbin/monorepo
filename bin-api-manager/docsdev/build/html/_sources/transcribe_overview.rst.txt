.. _transcribe-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Medium
   * **Cost:** Free. On a self-hosted installation, your speech provider charges you for its usage.
   * **Async:** Yes. For a call or a conference, ``POST https://api.voipbin.net/v1.0/transcribes`` returns immediately with status ``progressing``. For a recording it also returns immediately with status ``progressing``; the recording is transcribed after the response, and the status becomes ``done`` or ``failed``. Transcripts are delivered asynchronously via webhook (``transcript_created`` events) or WebSocket subscription. Poll ``GET https://api.voipbin.net/v1.0/transcribes/{id}`` until the status is no longer ``progressing``.

VoIPBin's Transcription API converts spoken audio from calls and conferences into text in real-time. Whether you need transcripts for compliance, searchable call logs, AI analysis, or accessibility, the Transcription API delivers accurate text as conversations happen.

With the Transcription API you can:

- Transcribe calls and conferences in real-time
- Distinguish between incoming and outgoing speech
- Receive transcripts via webhooks or WebSocket
- Support 70+ languages and regional variants
- Integrate with AI systems for sentiment analysis and summarization


How Transcription Works
-----------------------
When you start transcription, VoIPBin captures audio from the call or conference, sends it to a speech-to-text (STT) engine, and delivers the resulting text to your application.

**Transcription Architecture**

::

    +--------+        +----------------+        +------------+
    |  Call  |--audio-->|     STT      |--text-->|  Webhook   |
    +--------+        |    Engine      |        |     or     |
                      +----------------+        | WebSocket  |
    +------------+           |                  +------------+
    | Conference |--audio----+                        |
    +------------+                                    v
                                              +------------+
                                              |  Your App  |
                                              +------------+

**Key Components**

- **Audio Source**: The call or conference being transcribed
- **STT Engine**: Google Cloud Speech-to-Text or Amazon Transcribe for live audio (selectable per request; see ``provider`` below for the local option). Recordings always use Google Cloud Speech-to-Text
- **Delivery**: Webhooks (push) or WebSocket (subscribe) to your application

**Transcription Types**

.. list-table::
   :header-rows: 1

   * - Type
     - Description
   * - Call Transcription
     - Transcribes a single call with direction detection
   * - Conference Transcription
     - Transcribes the mixed audio of all participants. The transcripts do not tell who spoke
   * - Recording Transcription
     - Transcribes a previously recorded audio file (post-call)



Transcription Lifecycle
-----------------------
Transcription runs continuously while active, generating transcript segments as speech is detected.

**Lifecycle Diagram**

::

    POST https://api.voipbin.net/v1.0/transcribes or flow action
           |
           v
    +--------------+                         +--------+
    | progressing  |------ stop/hangup ----->|  done  |
    +--------------+                         +--------+

**State Descriptions**

.. list-table::
   :header-rows: 1

   * - State
     - What's happening
   * - progressing
     - Transcription is active. STT engine is connected and processing audio. Transcripts are being generated and delivered.
   * - done
     - Transcription has ended. No more transcripts will be generated. A live transcription ends when you stop it, the call hangs up, or the conference ends.
   * - failed
     - Recording transcription only. The recording could not be transcribed. Do not use any transcripts of it. Send the request again to retry.

A recording transcription is ``progressing`` from the request until it ends. It becomes ``done`` or ``failed`` within about one hour, usually much sooner, and is reported by the ``transcribe_done`` or ``transcribe_failed`` event.


**Transcript Delivery Flow**

::

    Call Audio          VoIPBin STT           Your App
        |                    |                    |
        |====audio chunk====>|                    |
        |                    | process            |
        |                    |----+               |
        |                    |<---+               |
        |                    |                    |
        |                    | transcript_created |
        |                    +------------------->|
        |                    |                    |
        |====audio chunk====>|                    |
        |                    | process            |
        |                    +------------------->|
        |                    |                    |

Each transcript segment is delivered as soon as speech is recognized, enabling real-time processing.


Starting Transcription
----------------------
VoIPBin provides two methods to start transcription based on your use case.

.. note:: **AI Implementation Hint**

   The ``language`` parameter uses BCP47 codes (e.g., ``en-US``, ``ko-KR``). Using the wrong language code significantly degrades accuracy. If the speaker's language is unknown, start with the most likely code and consider switching if results are poor. There is no auto-detect mode. An empty or unreadable value is treated as ``en-US``.

**Method 1: Via Flow Action**

Use the ``transcribe_start`` action in your call flow. The flow continues right away and the transcription runs until the call ends. To stop it earlier, call ``POST https://api.voipbin.net/v1.0/transcribes/{id}/stop``. The ``transcribe_stop`` action does not stop a live transcription.

::

    Your Flow                    VoIPBin                     Your App
        |                           |                           |
        | transcribe_start action   |                           |
        +-------------------------->|                           |
        |                           | Initialize STT            |
        |                           |                           |
        |                           |<====audio stream====      |
        |                           |                           |
        |                           | transcript_created        |
        |                           +-------------------------->|
        |                           |                           |
        | call ends                 |                           |
        +-------------------------->| Stop STT                  |
        |                           |                           |

**Example flow with transcription:**

.. code::

    {
        "actions": [
            {
                "type": "answer"
            },
            {
                "type": "transcribe_start",
                "option": {
                    "language": "en-US"
                }
            },
            {
                "type": "talk",
                "option": {
                    "text": "Hello, how can I help you today?",
                    "language": "en-US"
                }
            },
            {
                "type": "connect",
                "option": {
                    "destinations": [{"type": "tel", "target": "+15551234567"}]
                }
            }
        ]
    }

See detail :ref:`here <flow-struct-action-transribe_start>`.

**Method 2: Via API (Interrupt Method)**

Start transcription on an active call or conference programmatically.

**Start transcription:**

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/transcribes?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "reference_type": "call",
            "reference_id": "8c71bcb6-e7e7-4ed2-8aba-44bc2deda9a5",
            "language": "en-US",
            "direction": "both",
            "provider": "gcp"
        }'

**Parameters:**

.. list-table::
   :header-rows: 1

   * - Parameter
     - Description
   * - reference_type
     - Type of resource: ``call``, ``conference``, or ``recording``
   * - reference_id
     - UUID of the call, conference, or recording
   * - language
     - Language code (e.g., ``en-US``, ``ko-KR``). An empty value means ``en-US``
   * - direction
     - (Optional) Which audio to transcribe: ``in``, ``out``, or ``both``. Defaults to ``both`` when omitted or empty. An invalid or unrecognized value also falls back to ``both`` rather than being rejected. The value is case-sensitive (use lowercase). For a conference, use ``in``: each direction carries the same mixed audio, so ``both`` delivers every sentence twice. Ignored for a recording.
   * - provider
     - (Optional) STT provider: ``gcp``, ``aws`` or ``moonshine`` (a local provider for English and Spanish only). If omitted, VoIPBin uses ``gcp``, and ``aws`` when ``gcp`` is not available. If the requested provider is not available, the same order is used. Ignored for a recording.


**When to Use Each Method**

.. list-table::
   :header-rows: 1

   * - Method
     - Best for
   * - Flow Action
     - Automated transcription based on call flow logic
   * - API (Interrupt)
     - Dynamic control - start/stop based on external events



Receiving Transcripts
---------------------
VoIPBin delivers transcripts to your application via webhooks or WebSocket subscription.

**Webhook Event Types**

VoIPBin generates the following events during a transcription session:

.. list-table::
   :header-rows: 1

   * - Event Type
     - Description
   * - ``transcript_created``
     - Final transcribed text segment
   * - ``transcribe_speech_started``
     - Voice activity detected (speaker began talking)
   * - ``transcribe_speech_interim``
     - Partial transcript while speaker is still talking
   * - ``transcribe_speech_ended``
     - Voice activity ended (speaker stopped talking)


The ``transcript_created`` event delivers final, complete transcript segments. The speech events provide real-time voice activity detection and interim results, useful for AI voice agent integrations. See :ref:`Speech Webhook Message <transcribe-struct-speech-webhook>` for the speech event payload structure.

**Webhook Delivery (Push)**

Configure a webhook URL in your customer settings to receive ``transcript_created`` events automatically.

::

    VoIPBin                           Your App
        |                                 |
        | POST /your-webhook-endpoint     |
        | {transcript_created event}      |
        +-------------------------------->|
        |                                 |
        |            200 OK               |
        |<--------------------------------+
        |                                 |

**Webhook Payload:**

.. code::

    {
        "type": "transcript_created",
        "data": {
            "id": "9d59e7f0-7bdc-4c52-bb8c-bab718952050",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "transcribe_id": "8c5a9e2a-2a7f-4a6f-9f1d-debd72c279ce",
            "direction": "out",
            "message": "Hello, this is transcribe test call.",
            "offset_ms": 8991,
            "tm_create": "2024-04-04T07:15:59.233415Z"
        }
    }

**WebSocket Subscription (Subscribe)**

Subscribe to transcript events via WebSocket for real-time streaming.

::

    Your App                          VoIPBin
        |                                 |
        | WebSocket connect               |
        +-------------------------------->|
        |                                 |
        | Subscribe to transcript events  |
        +-------------------------------->|
        |                                 |
        |<======= transcript events =====>|
        |<======= transcript events =====>|
        |                                 |
        | Unsubscribe                     |
        +-------------------------------->|
        |                                 |

**Comparison: Webhook vs WebSocket**

.. list-table::
   :header-rows: 1

   * - Aspect
     - Webhook
     - WebSocket
   * - Connection
     - VoIPBin initiates POST
     - Your app maintains connection
   * - Latency
     - Higher (HTTP overhead)
     - Lower (persistent connection)
   * - Reliability
     - Retry on failure
     - Must handle reconnection
   * - Best for
     - Simple integration, batch processing
     - Real-time UI, low-latency applications



.. _transcribe-overview-transcription:

Understanding Transcript Direction
----------------------------------
Each transcript includes a ``direction`` field. For a call, it tells whether the speech was incoming or outgoing relative to VoIPBin. For a conference, it does not tell who spoke, because the audio of all participants is mixed.

**Direction Detection**

::

    +----------+                             +---------+
    |  Caller  |-----> direction: "in" ----->| VoIPBin |
    |          |                             |         |
    |          |<---- direction: "out" <-----|         |
    +----------+                             +---------+

**Example Conversation:**

::

    [in]  "Hello, I need help with my account"
    [out] "Sure, I can help you with that"
    [in]  "My account number is 12345"
    [out] "Let me look that up for you"

**Direction Values**

.. list-table::
   :header-rows: 1

   * - Direction
     - Meaning
   * - in
     - Audio from the caller/remote party toward VoIPBin
   * - out
     - Audio from VoIPBin toward the caller/remote party


**Transcript Data Structure:**

.. code::

    [
        {
            "id": "06af78f0-b063-48c0-b22d-d31a5af0aa88",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "transcribe_id": "bbf08426-3979-41bc-a544-5fc92c237848",
            "direction": "in",
            "message": "Hi, good to see you. How are you today.",
            "offset_ms": 64441,
            "tm_create": "2024-04-01T07:22:07.229309Z"
        },
        {
            "id": "3c95ea10-a5b7-4a68-aebf-ed1903baf110",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "transcribe_id": "bbf08426-3979-41bc-a544-5fc92c237848",
            "direction": "out",
            "message": "Welcome to the transcribe test scenario.",
            "offset_ms": 43116,
            "tm_create": "2024-04-01T07:17:27.208337Z"
        }
    ]


Working with Transcripts
------------------------

**Timestamp Fields**

.. list-table::
   :header-rows: 1

   * - Field
     - Description
   * - offset_ms
     - Milliseconds from the start of the transcription, not of the call. For live audio, the time when the final text was ready. For a recording, the time when the sentence starts
   * - tm_create
     - Absolute timestamp when transcript was created


**Combining Transcripts into Conversation**

To reconstruct a conversation, sort transcripts by ``offset_ms``:

::

    Transcripts received (order of delivery):
    [out] 00:00:05 "Welcome to VoIPBin support"
    [in]  00:00:12 "Hi, I have a billing question"
    [out] 00:00:18 "I'd be happy to help"
    [in]  00:00:08 "Hello?"

    Sorted by offset_ms:
    [out] 00:00:05 "Welcome to VoIPBin support"
    [in]  00:00:08 "Hello?"
    [in]  00:00:12 "Hi, I have a billing question"
    [out] 00:00:18 "I'd be happy to help"

**Storing Transcripts**

For long-term storage, consider:

- Store raw transcripts with all metadata
- Index by ``transcribe_id`` to group by session
- Use ``direction`` for speaker attribution
- Create searchable text indexes on ``message`` field


Common Scenarios
----------------

**Scenario 1: Real-Time Call Transcription**

Transcribe a call from start to finish with webhook delivery.

::

    Call starts
         |
         v
    +--------------------+
    | transcribe_start   |
    | language: "en-US"  |
    +--------+-----------+
             |
             v
    +===================+
    | Call in progress  |------> transcript_created events
    +===================+           to your webhook
             |
             v
    +--------------------+
    | Call ends          |
    | (auto-stop)        |
    +--------------------+

**Scenario 2: Conference with Multiple Speakers**

Transcribe the mixed audio of a conference with the direction ``in``. To know who spoke, transcribe the call of each participant instead, also with the direction ``in``. The call ID is the ``reference_id`` in ``GET https://api.voipbin.net/v1.0/conferencecalls``.

::

    Conference
    +-------------------------------------------------------+
    |  +------+    +------+    +------+                     |
    |  |User A|    |User B|    |User C|                     |
    |  +--+---+    +--+---+    +--+---+                     |
    |     |           |           |                         |
    |     +-----+-----+-----+-----+                         |
    |           |                                           |
    |           v                                           |
    |     +------------+                                    |
    |     |Transcription|----> transcript_created events    |
    |     +------------+       (mixed audio)                |
    +-------------------------------------------------------+

**Scenario 3: AI Integration**

Send transcripts to an AI system for real-time analysis.

::

    VoIPBin                Your App               AI Service
        |                      |                      |
        | transcript_created   |                      |
        +--------------------->|                      |
        |                      | Analyze sentiment    |
        |                      +--------------------->|
        |                      |                      |
        |                      | sentiment: positive  |
        |                      |<---------------------+
        |                      |                      |
        |                      | Update agent UI      |
        |                      |                      |

**Scenario 4: Compliance Recording with Transcription**

Combine recording and transcription for complete call documentation.

.. code::

    {
        "actions": [
            {"type": "answer"},
            {"type": "recording_start"},
            {"type": "transcribe_start", "option": {"language": "en-US"}},
            {"type": "connect", "option": {"destinations": [...]}},
            {"type": "recording_stop"}
        ]
    }


.. _transcribe-overview-supported_languages:

Supported Languages
-------------------
VoIPBin supports transcription in 70+ languages and regional variants. Specify the language using the ``language`` option (e.g., ``en-US``, ``ko-KR``).

**Common Languages**

.. list-table::
   :header-rows: 1

   * - Language Code
     - Language
   * - en-US
     - English (United States)
   * - en-GB
     - English (United Kingdom)
   * - es-ES
     - Spanish (Spain)
   * - es-MX
     - Spanish (Mexico)
   * - fr-FR
     - French (France)
   * - de-DE
     - German (Germany)
   * - it-IT
     - Italian (Italy)
   * - pt-BR
     - Portuguese (Brazil)
   * - ja-JP
     - Japanese (Japan)
   * - ko-KR
     - Korean (South Korea)
   * - zh-CN
     - Chinese (Mandarin)
   * - ar-SA
     - Arabic (Saudi Arabia)
   * - hi-IN
     - Hindi (India)
   * - nl-NL
     - Dutch (Netherlands)
   * - ru-RU
     - Russian (Russia)


VoIPBin supports 70+ languages including regional variants for Arabic, Spanish, English, and more. Contact support for the complete language list.

To ensure optimal transcription results, choose the code that best matches your speaker's language and dialect.


Best Practices
--------------

**1. Language Selection**

- Use the most specific regional variant (e.g., ``en-AU`` not just ``en-US`` for Australian speakers)
- Mismatched language codes significantly reduce accuracy
- For multi-language calls, consider separate transcription sessions

**2. Audio Quality**

- Clear audio produces better transcripts
- Reduce background noise when possible
- Avoid overlapping speech in group calls

**3. Handling High Volume**

- Use WebSocket for real-time applications with many concurrent calls
- Batch process webhooks for analytics workloads
- Index transcripts for efficient searching

**4. Storage and Compliance**

- Define retention policies for transcript data
- Store transcripts with call metadata for context
- Consider encryption for sensitive conversations


Troubleshooting
---------------

**Transcription Not Starting**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - No transcribe_id returned
     - ``409 TRANSCRIBE_ALREADY_PROGRESSING``: the call or conference already has a running transcription in this language. Stop it first. ``500``: the call has already ended, or nobody has joined the conference yet
   * - Permission denied
     - The request needs the customer admin or manager permission. Use a resource of your own customer
   * - Invalid language code
     - The API does not check that the engine supports the code. The transcription starts but produces no transcripts. Use a code from the supported list


**Poor Accuracy**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Words frequently wrong
     - Check language code matches speaker's dialect
   * - Missing words
     - Check audio quality - background noise or low volume reduces accuracy
   * - Technical terms wrong
     - STT may not recognize domain-specific terms; consider post-processing


**Missing Transcripts**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Webhook not receiving
     - Verify webhook URL is configured in customer settings and is publicly accessible
   * - WebSocket disconnects
     - Implement reconnection logic; check for network issues
   * - Gaps in transcript
     - Silence or unclear audio produces no transcripts - this is expected behavior


**Webhook Delivery Issues**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Events delayed
     - Check webhook endpoint response time; return 200 OK right away and process the event afterwards
   * - Duplicate events
     - Implement idempotency using transcript ``id``
   * - Events out of order
     - Sort by ``offset_ms`` to reconstruct conversation order



Related Documentation
---------------------

- :ref:`Call Overview <call-overview>` - Transcribing calls
- :ref:`Conference Overview <conference-overview>` - Transcribing conferences
- :ref:`Recording Overview <recording-overview>` - Recording and transcribing together
- :ref:`Speaking Overview <speaking-overview>` - Text-to-speech (the speak counterpart to transcription)
- :ref:`Flow Actions <flow-struct-action-transribe_start>` - Transcribe flow actions
