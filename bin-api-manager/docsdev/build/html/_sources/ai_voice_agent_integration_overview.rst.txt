.. _ai-voice-agent-integration-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Medium
   * **Cost:** Text-to-speech sessions use 3 tokens per minute. Transcription uses no tokens. On a self-hosted installation, your STT and TTS providers charge you for their usage.
   * **Async:** Yes. ``POST https://api.voipbin.net/v1.0/transcribes`` returns immediately. ``POST https://api.voipbin.net/v1.0/speakings`` responds after the session has started, normally with status ``active``. Transcripts are delivered asynchronously via webhook (``transcript_created`` events) or WebSocket subscription.

VoIPBin enables you to build fully custom AI voice agents by combining two independent APIs:

- **Transcribe API** (``https://api.voipbin.net/v1.0/transcribes``): Converts caller speech to text in real-time (STT)
- **Speaking API** (``https://api.voipbin.net/v1.0/speakings``): Converts your AI-generated text to speech and injects it into the call (TTS)

By using these APIs individually, you retain full control over the AI logic — choose any LLM, RAG pipeline, or custom NLP system as your backend. VoIPBin handles the telecom layer (SIP, RTP, codecs) and the speech processing; your backend handles the intelligence.

.. note:: **AI Implementation Hint**

   This guide describes the **custom integration** approach where you manage your own AI backend. If you want VoIPBin to manage the entire STT → LLM → TTS pipeline automatically, use the ``ai_talk`` flow action instead. See :ref:`AI Overview <ai-overview>` for the managed approach.


Architecture
------------
The custom AI voice agent architecture follows a three-step loop:

::

    +-----------------+                    +----------------------------+
    |                 | <=== SIP/RTP ====> |                            |
    |  Caller (Phone) |                    |  VoIPBin (CPaaS)           |
    |                 |                    |  [SIP, RTP, STT, TTS]      |
    +-----------------+                    +----------------------------+
                                               |                  ^
                                               |                  |
                                    (1) transcript_created     (3) POST
                                        webhook/WS            /speakings/{id}/say
                                    [caller's speech as text]  [AI response text]
                                               |                  |
                                               v                  |
                                           +----------------------------+
                                           |                            |
                                           |   Your AI Backend          |
                                           |   [LLM / RAG / NLP]       |
                                           |                            |
                                           |   (2) Process text,        |
                                           |       generate response    |
                                           +----------------------------+

**The Loop:**

1. VoIPBin transcribes the caller's speech and delivers text to your backend via ``transcript_created`` webhook or WebSocket event
2. Your AI backend processes the text (e.g., sends to an LLM) and generates a response
3. Your backend sends the response text to VoIPBin via ``POST https://api.voipbin.net/v1.0/speakings/{id}/say``, which synthesizes and plays it to the caller


API Components
--------------

**Speaking API (Text-to-Speech)**

The Speaking API creates a streaming TTS session on an active call. You send text, and VoIPBin synthesizes it into speech and injects the audio into the call.

.. list-table::
   :header-rows: 1

   * - Endpoint
     - Description
   * - ``POST https://api.voipbin.net/v1.0/speakings``
     - Create a new speaking session on a call
   * - ``POST https://api.voipbin.net/v1.0/speakings/{id}/say``
     - Send text to be spoken. Can be called multiple times.
   * - ``POST https://api.voipbin.net/v1.0/speakings/{id}/flush``
     - Ask the provider to flush the text sent so far. Session stays open. With ``elevenlabs`` (the default), speech that is already generated or queued can still play.
   * - ``POST https://api.voipbin.net/v1.0/speakings/{id}/stop``
     - Terminate the speaking session.
   * - ``GET https://api.voipbin.net/v1.0/speakings``
     - List speaking sessions.
   * - ``GET https://api.voipbin.net/v1.0/speakings/{id}``
     - Get speaking session details.


**Speaking Session Lifecycle:**

::

    POST /speakings
         |
         v
    +-------------+     setup done     +--------+     POST /stop     +---------+
    | initiating  |-------------------->| active |-------------------->| stopped |
    +-------------+                     +--------+    or call ends    +---------+
                                            |
                                     POST /flush
                                     (flushes text,
                                      stays active)

**Speaking Status Values:**

.. list-table::
   :header-rows: 1

   * - Status
     - Description
   * - ``initiating``
     - Session is being created. ``POST /speakings`` responds after this step, so its response normally has ``active``.
   * - ``active``
     - Session is ready. Text sent via ``/say`` is synthesized and played into the call.
   * - ``stopped``
     - Session has been terminated, by a ``stop`` request or by the end of its call. No more text can be sent.


**Speaking Parameters:**

.. list-table::
   :header-rows: 1

   * - Parameter
     - Description
   * - reference_type
     - (Required, String) Type of resource: ``call``. ``confbridge`` takes an internal bridge ID, not a conference ID
   * - reference_id
     - (Required, UUID) ID of the call. To speak into a conference, use the call of one participant. Obtained from ``POST https://api.voipbin.net/v1.0/calls`` or ``GET https://api.voipbin.net/v1.0/calls``.
   * - language
     - (Optional, String) BCP47 language code (e.g., ``en-US``). Defaults to provider default.
   * - provider
     - (Optional, String) TTS provider. Defaults to ``elevenlabs``.
   * - voice_id
     - (Optional, String) Provider-specific voice ID (e.g., ``21m00Tcm4TlvDq8ikWAM`` for ElevenLabs).
   * - direction
     - (Optional, String) Audio injection direction: ``in``, ``out``, ``both``, or empty. See Direction Values below.


**Direction Values:**

.. list-table::
   :header-rows: 1

   * - Direction
     - Meaning
   * - ``in``
     - The other side hears the speech (the connected party, or the other participants of a conference). The party on the call in ``reference_id`` does not.
   * - ``out``
     - The party on the call in ``reference_id`` hears the speech. The other side does not.
   * - ``both``
     - Both sides hear the speech.
   * - (empty)
     - No one hears the speech on a call. Always set a direction.


**Speaking Events:**

Speaking sessions send no webhook or WebSocket events. Read ``status`` in the API responses, or call ``GET https://api.voipbin.net/v1.0/speakings/{id}``.


**Transcribe API (Speech-to-Text)**

The Transcribe API captures audio from an active call or conference and converts it to text in real-time. For full details, see :ref:`Transcribe Overview <transcribe-overview>`.

Key endpoints for this integration:

.. list-table::
   :header-rows: 1

   * - Endpoint
     - Description
   * - ``POST https://api.voipbin.net/v1.0/transcribes``
     - Start a transcription session on a call or conference
   * - ``POST https://api.voipbin.net/v1.0/transcribes/{id}/stop``
     - Stop a transcription session


Transcripts are delivered via ``transcript_created`` webhook events or WebSocket subscription. Each transcript includes:

- ``direction``: ``in`` (speech of the party on the call) or ``out`` (audio sent to that party, such as the voice of the connected party). Speech from a speaking session with the direction ``both`` or ``in`` is not transcribed
- ``message``: The transcribed text
- ``transcribe_id``: UUID linking back to the transcription session


Receiving Events
----------------

VoIPBin delivers events to your backend through two methods: **webhooks** (push-based HTTP POST) and **WebSocket** (persistent bidirectional connection). You must configure at least one before starting the agent loop, since transcript and call events drive the conversation cycle.

**Webhook Delivery**

Webhooks push events to an HTTPS endpoint you register via ``PUT https://api.voipbin.net/v1.0/customer``. VoIPBin sends an HTTP POST with the event payload each time a matching event occurs. Respond with HTTP ``200`` right away and process the event afterwards. Delivery is tried again if no response starts within 15 seconds, the connection fails, or your endpoint returns a ``5xx`` status.

Key event types for AI voice agent integration:

.. list-table::
   :header-rows: 1

   * - Event Type
     - Description
   * - ``transcript_created``
     - Final transcribed text. ``direction`` tells which side spoke
   * - ``transcribe_speech_started``
     - One side began speaking (see ``direction``)
   * - ``transcribe_speech_interim``
     - Partial transcript while that side is still speaking
   * - ``transcribe_speech_ended``
     - That side stopped speaking
   * - ``call_progressing``
     - Call answered — audio flowing, safe to start sessions
   * - ``call_hangup``
     - Call ended. Clean up the transcribe session; the speaking session of the call stops by itself


.. note:: **AI Implementation Hint**

   Implement idempotent processing, because VoIPBin sends an event again if your endpoint does not respond in time or returns a ``5xx`` status. A repeated delivery has exactly the same body, so deduplicate on the whole body (for example its hash). Do not use only ``id`` and ``status``: events with the same ``status`` can carry different changes. See :ref:`Webhook Overview <webhook-overview>` for full configuration details.

**WebSocket Delivery**

WebSocket maintains a persistent connection for instant event delivery. Connect to ``wss://api.voipbin.net/v1.0/ws?token=<token>`` using the same JWT used for REST API calls. With an access key, use ``?accesskey=<your-accesskey>`` instead of ``?token=<token>``. After connecting, send a subscribe message to start receiving events.

Subscribe to transcription and call events for your customer. The transcribed text (``transcript_created``) is published under ``transcript``, and the ``transcribe_speech_*`` events under ``transcribe``:

.. code::

    {
        "type": "subscribe",
        "topics": [
            "customer_id:<your-customer-id>:transcript",
            "customer_id:<your-customer-id>:transcribe",
            "customer_id:<your-customer-id>:call"
        ]
    }

Events arrive as JSON messages on the open connection. No polling required.

.. note:: **AI Implementation Hint**

   Always implement automatic reconnection with exponential backoff (start at 1 second, cap at 30 seconds). When the connection drops, all subscriptions are lost and must be re-sent after reconnecting. See :ref:`WebSocket Overview <websocket-overview>` for the full topic format and subscription lifecycle.

**Choosing a Delivery Method**

.. list-table::
   :header-rows: 1

   * - Aspect
     - Webhook
     - WebSocket
   * - Latency
     - Higher (HTTP round-trip per event)
     - Lower (persistent connection)
   * - Connection model
     - Stateless — VoIPBin POSTs to your endpoint
     - Stateful — your client holds an open connection to VoIPBin
   * - Best for
     - Serverless backends, simple setups, multi-region redundancy
     - Real-time voice agents, low-latency event loops, interactive dashboards


For real-time AI voice agent scenarios where latency directly impacts conversation quality, **WebSocket is recommended**. The persistent connection eliminates per-event HTTP overhead and delivers transcripts faster to your AI backend.


Integration Workflow
--------------------
The complete integration involves six steps in a repeating loop:

::

    Step 1          Step 2              Step 3               Step 4
    Create Call --> Start Transcribe --> Receive Transcripts --> AI Processes
         |                                                        |
         |              Step 6                Step 5              |
         +--- Repeat <-- Listen for next <-- Send via /say <------+
                         transcript

**Step 1: Establish a call**

Create an outbound call or receive an inbound call. Wait until the call reaches ``progressing`` status (answered, audio flowing) before you start transcription and speaking. The call also needs a flow that keeps it open, for example with a ``sleep`` action, because it hangs up when its actions end.

**Step 2: Start transcription**

Create a transcription session on the active call using ``POST https://api.voipbin.net/v1.0/transcribes`` with ``reference_type: "call"`` and ``reference_id`` set to the call UUID.

**Step 3: Receive transcript events**

VoIPBin delivers ``transcript_created`` events to your webhook URL or WebSocket connection. Each event contains the transcribed text and direction.

**Step 4: Process with your AI backend**

Your backend receives the text, sends it to your LLM or NLP system, and generates a response.

**Step 5: Send AI response as speech**

Send the response text to VoIPBin via ``POST https://api.voipbin.net/v1.0/speakings/{id}/say``. VoIPBin synthesizes the text and plays it into the call.

**Step 6: Repeat**

Continue listening for new ``transcript_created`` events and responding. The loop runs until the call ends or you stop the sessions.

.. note:: **AI Implementation Hint**

   Create the speaking session (``POST https://api.voipbin.net/v1.0/speakings``) early — ideally right after the call reaches ``progressing`` status, alongside the transcribe session. The speaking session must be in ``active`` status before you can call ``/say``. Creating it early avoids latency when your AI generates its first response.


Handling Interruptions (Barge-in)
---------------------------------
When the caller speaks while TTS audio is playing, VoIPBin detects the incoming speech and generates a new ``transcript_created`` event. Your backend should handle this by:

1. Calling ``POST https://api.voipbin.net/v1.0/speakings/{id}/flush`` to ask the provider to flush the text sent so far
2. Processing the new transcript through your AI
3. Sending the new response via ``POST https://api.voipbin.net/v1.0/speakings/{id}/say``

::

    Your AI Backend                VoIPBin                    Caller
         |                            |                         |
         | POST /say "Let me check"   |                         |
         +--------------------------->| Playing TTS audio...    |
         |                            |<---"Wait, cancel that"--|
         |                            |                         |
         | transcript_created         |                         |
         |<---------------------------| (caller interrupted)    |
         |                            |                         |
         | POST /flush                |                         |
         +--------------------------->| Flushes the text        |
         |                            |                         |
         | POST /say "Sure, what..."  |                         |
         +--------------------------->| Playing new TTS audio   |
         |                            |                         |

.. note:: **AI Implementation Hint**

   Call ``/flush`` before sending a new response after an interruption. With ``elevenlabs`` (the default provider), speech that is already generated can still play before the new response. Send short texts with ``/say`` so that little speech is left when the caller interrupts.


Custom Integration vs ai_talk
------------------------------
VoIPBin offers two approaches for AI voice agents:

.. list-table::
   :header-rows: 1

   * - Aspect
     - Custom Integration (this guide)
     - ai_talk (Managed)
   * - AI Backend
     - You manage your own LLM (any provider)
     - VoIPBin manages the LLM (configured via AI resource)
   * - STT/TTS Control
     - Individual API calls (``/transcribes``, ``/speakings``)
     - Automatic pipeline (providers and voice configured in the AI resource)
   * - LLM Provider
     - Any (OpenAI, Anthropic, local, custom, etc.)
     - Must be one of the supported providers (see AI docs)
   * - Tools/Functions
     - Implement your own
     - Built-in tools (connect_call, send_email, etc.)
   * - Setup Complexity
     - Higher (webhook server, loop management)
     - Lower (configure AI resource and flow action)
   * - Flexibility
     - Full control over AI logic, prompts, and conversation flow
     - Limited to supported providers and tool set
   * - Best For
     - Custom AI logic, proprietary models, complex pipelines
     - Quick setup, standard conversational agents


See :ref:`AI Overview <ai-overview>` for full details on the managed ``ai_talk`` approach.


Best Practices
--------------

**1. Minimize Latency**

- Create both transcribe and speaking sessions immediately when the call reaches ``progressing`` status
- Keep your AI backend response time under 2 seconds for natural conversation flow
- Use WebSocket subscription instead of webhooks for lower-latency transcript delivery
- Pre-connect to your LLM with a persistent session if supported

**2. Session Lifecycle Management**

- Create one speaking session per call and reuse it for all responses (call ``/say`` multiple times)
- Transcribe and speaking sessions stop by themselves when the call ends. Stop a session with its ``stop`` request only to end it while the call goes on
- Listen for ``call_hangup`` webhook events to trigger cleanup

**3. Error Handling**

- If ``POST https://api.voipbin.net/v1.0/speakings/{id}/say`` returns an error, the speaking session may have been stopped — create a new one
- If transcript events stop arriving, check that the transcribe session is still in ``progressing`` status via ``GET https://api.voipbin.net/v1.0/transcribes/{id}``
- Implement a timeout: if no transcript arrives within 30 seconds, consider prompting the caller

**4. Audio Direction**

- For most AI agent scenarios, use ``direction: "both"`` for the speaking session so both parties hear the AI
- Use ``direction: "both"`` for the transcribe session to transcribe both sides of the call. The voice of a speaking session created with ``both`` or ``in`` is not transcribed. The same applies to every speaking session on a conference, on a connected call and on a groupcall leg, such as a call to an extension. Save the text that you send with ``/say`` yourself


Troubleshooting
---------------

* **Creating a speaking session fails:**
    * **Cause:** The call has already ended, or it already has an open speaking session. Both return ``500``.
    * **Fix:** Check the call status via ``GET https://api.voipbin.net/v1.0/calls/{call-id}`` and the open sessions via ``GET https://api.voipbin.net/v1.0/speakings``. Reuse the open session, or stop it before you create a new one.

* **No transcript events received:**
    * **Cause:** Transcription not started, or webhook URL not configured.
    * **Fix:** Verify the transcribe session exists and is in ``progressing`` status via ``GET https://api.voipbin.net/v1.0/transcribes/{id}``. Check that your webhook URL is configured in customer settings via ``PUT https://api.voipbin.net/v1.0/customer``.

* **TTS audio not playing after ``/say``:**
    * **Cause:** The speaking session is ``stopped`` (``/say`` returns ``404``), or its ``direction`` does not reach the listener.
    * **Fix:** Check the session via ``GET https://api.voipbin.net/v1.0/speakings/{id}``. If ``stopped``, create a new session. To speak to the party on the call, use ``direction`` ``out`` or ``both``.

* **Caller hears old and new responses after interruption:**
    * **Cause:** ``/flush`` was not called before sending the new response, or the provider is ``elevenlabs``, where speech that is already generated can still play after ``/flush``.
    * **Fix:** Call ``POST https://api.voipbin.net/v1.0/speakings/{id}/flush`` before ``POST https://api.voipbin.net/v1.0/speakings/{id}/say`` when handling an interruption, and send short texts with ``/say``.

* **High latency in conversation:**
    * **Cause:** Webhook delivery overhead or slow AI backend response.
    * **Fix:** Switch from webhooks to WebSocket subscription for transcript delivery. Optimize your AI backend response time.


Related Documentation
---------------------

- :ref:`Transcribe Overview <transcribe-overview>` — Full STT documentation
- :ref:`AI Overview <ai-overview>` — Managed AI pipeline with ``ai_talk``
- :ref:`Call Overview <call-overview>` — Call lifecycle and status
- :ref:`Webhook Overview <webhook-overview>` — Webhook configuration
- :ref:`WebSocket Overview <websocket-overview>` — Real-time event delivery via WebSocket
