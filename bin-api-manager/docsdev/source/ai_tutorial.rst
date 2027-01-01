.. _ai-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before using AI features, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`).
* A source phone number in E.164 format (e.g., ``+15551234567``). Use one owned by your account (``GET /numbers``). For an extension destination, a free virtual number works. For a phone number destination, it must be a normal number. To use a normal number, run VoIPBin on your own server with your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
* A destination phone number in E.164 format or an internal extension (``{"type": "extension", "target_name": "<extension>"}``).
* (Optional for most models) An LLM provider API key (String) from your provider's dashboard (e.g., OpenAI, Google Gemini, xAI). Whether you need it depends on the ``key_mode`` of the model in ``GET /ai_models``: with ``own_or_default`` the platform default key is used when ``engine_key`` is empty, with ``platform`` no key is needed, and with ``own_required`` (custom OpenRouter models) your own key is required.
* An AI configuration (UUID). Create one via ``POST /ais`` (see the first example below) or obtain it from ``GET /ais``. The ``ai_talk`` action needs its ``id``.
* (Optional) A flow ID (UUID). Create one via ``POST /flows`` or obtain from ``GET /flows``.

.. note:: **AI Implementation Hint**

   AI features use three external services: an LLM (e.g., OpenAI), a TTS provider (e.g., ElevenLabs), and an STT provider (e.g., Deepgram). A call to a virtual number uses tokens, so check ``balance_token`` via ``GET /billing_account`` before creating AI calls. On a self-hosted installation, the providers charge you for their usage; check that your provider API keys are valid.

Simple AI Voice Assistant
-------------------------

Create a basic AI voice assistant that answers questions during a call. The AI will listen to the user's speech, process it, and respond using text-to-speech.

First, create the AI. The prompt, the voice and the speech recognition belong to the AI.

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/ais?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "Customer Service Assistant",
            "detail": "Answers customer questions",
            "engine_model": "openai.gpt-5-mini",
            "engine_key": "<YOUR_OPENAI_KEY>",
            "parameter": {},
            "init_prompt": "You are a helpful customer service assistant. Answer questions politely and concisely.",
            "tts_type": "elevenlabs",
            "tts_voice_id": "EXAVITQu4vr4xnSDxMaL",
            "stt_type": "deepgram",
            "stt_language": "en-US",
            "tool_names": ["stop_service"]
        }'

Response (shortened):

.. code::

    {
        "id": "7f3c2a10-5b8e-4d61-9c2f-1a2b3c4d5e6f",   // Save this as the assistance_id
        "name": "Customer Service Assistant",
        "type": "normal",
        "engine_model": "openai.gpt-5-mini",
        "tm_create": "2026-02-18T10:29:00Z",
        "tm_update": null,
        "tm_delete": null
    }

Then, create a call with an ``ai_talk`` action that points to the AI with ``assistance_type`` and ``assistance_id``.

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/calls?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "source": {
                "type": "tel",
                "target": "+15551234567"
            },
            "destinations": [
                {
                    "type": "tel",
                    "target": "+15559876543"
                }
            ],
            "actions": [
                {
                    "type": "answer"
                },
                {
                    "type": "ai_talk",
                    "option": {
                        "assistance_type": "ai",
                        "assistance_id": "7f3c2a10-5b8e-4d61-9c2f-1a2b3c4d5e6f"
                    }
                }
            ]
        }'

Response (shortened):

.. code::

    {
        "calls": [
            {
                "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",   // Save this as call_id
                "activeflow_id": "c3d4e5f6-a7b8-4901-8cde-f01234567892",
                "source": {"type": "tel", "target": "+15551234567"},
                "destination": {"type": "tel", "target": "+15559876543"},
                "status": "dialing",
                "direction": "outgoing",
                "tm_create": "2026-02-18T10:30:00Z"
            }
        ],
        "groupcalls": []
    }

A ``tel`` destination is returned in ``calls``. An ``extension`` or ``agent`` destination is returned in ``groupcalls``.

This creates a call with an AI assistant that will:

1. Start when the destination answers the call
2. Listen to the user's speech using STT (Speech-to-Text)
3. Process the input through the AI engine with the ``init_prompt`` of the AI
4. Respond using TTS (Text-to-Speech)

AI Talk with Real-Time Conversation
------------------------------------

Use AI Talk for natural, low-latency conversations. This enables interruption detection where the AI stops speaking when the user starts talking. The example uses a second AI, created with ``POST /ais`` as above with its own ``init_prompt`` and ``tts_voice_id``, and limits the AI session to 10 minutes with ``duration`` (seconds). When the time is up, the flow continues with the next action.

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/calls?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "source": {
                "type": "tel",
                "target": "+15551234567"
            },
            "destinations": [
                {
                    "type": "tel",
                    "target": "+15559876543"
                }
            ],
            "actions": [
                {
                    "type": "answer"
                },
                {
                    "type": "ai_talk",
                    "option": {
                        "assistance_type": "ai",
                        "assistance_id": "8a4d3b21-6c9f-4e72-8d30-2b3c4d5e6f70",
                        "duration": 600
                    }
                }
            ]
        }'

Response (shortened):

.. code::

    {
        "calls": [
            {
                "id": "b2c3d4e5-f6a7-8901-bcde-f12345678901",   // Save this as call_id
                "activeflow_id": "d4e5f6a7-b8c9-4012-8def-012345678903",
                "source": {"type": "tel", "target": "+15551234567"},
                "destination": {"type": "tel", "target": "+15559876543"},
                "status": "dialing",
                "direction": "outgoing",
                "tm_create": "2026-02-18T10:31:00Z"
            }
        ],
        "groupcalls": []
    }

AI Talk provides:

- **Interruption Detection**: Stops speaking when user talks
- **Low Latency**: Streams responses in chunks for faster perceived response time
- **Natural Voice**: Uses the ``tts_type`` and ``tts_voice_id`` of the AI (ElevenLabs by default)
- **Context Retention**: Remembers previous conversation exchanges

.. note:: **AI Implementation Hint**

   Use the ``ai_talk`` action type for live conversational AI. There is no ``ai`` action type: a request with it is rejected with ``400`` and reason ``INVALID_ACTION_TYPE``. For AI work without a conversation, use ``ai_task``. Unknown options such as ``initial_prompt`` or ``voice_type`` are ignored, so set the prompt and the voice on the AI.

AI with Custom Voice ID
------------------------

Customize the AI voice by setting an ElevenLabs Voice ID as ``tts_voice_id`` of the AI.

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/ais?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "Receptionist",
            "detail": "Greets callers",
            "engine_model": "openai.gpt-5-mini",
            "engine_key": "<YOUR_OPENAI_KEY>",
            "parameter": {},
            "init_prompt": "You are a friendly receptionist. Greet callers warmly and help them with their inquiries.",
            "tts_type": "elevenlabs",
            "tts_voice_id": "21m00Tcm4TlvDq8ikWAM",
            "stt_type": "deepgram",
            "stt_language": "en-US",
            "tool_names": ["stop_service"]
        }'

Use the ``id`` of the response as ``assistance_id`` in the ``ai_talk`` action, as in the first example. The flow variable ``voipbin.tts.elevenlabs.voice_id`` does not change the voice of ``ai_talk``.

See :ref:`Built-in ElevenLabs Voice IDs <ai-overview>` for available voice options.

AI Summary for Call Transcription
----------------------------------

Summarize a call automatically after it ends. The ``ai_summary`` action is skipped in the flow of a call, so run it in the flow of ``on_end_flow_id`` of ``transcribe_start``. That flow starts when the transcription ends, at the latest when the call ends, and its ``reference_type`` is ``transcribe``.

First create the summary flow:

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/flows?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "call summary",
            "detail": "Summarizes the transcription of an ended call",
            "actions": [
                {
                    "type": "ai_summary",
                    "option": {
                        "reference_type": "transcribe",
                        "reference_id": "${voipbin.transcribe.id}",
                        "language": "en-US"
                    }
                }
            ]
        }'

Then use the ``id`` of the response as ``on_end_flow_id`` in the call:

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/calls?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "source": {
                "type": "tel",
                "target": "+15551234567"
            },
            "destinations": [
                {
                    "type": "tel",
                    "target": "+15559876543"
                }
            ],
            "actions": [
                {
                    "type": "answer"
                },
                {
                    "type": "transcribe_start",
                    "option": {
                        "language": "en-US",
                        "on_end_flow_id": "<summary-flow-id>"
                    }
                },
                {
                    "type": "talk",
                    "option": {
                        "text": "Hello! This call is being transcribed and summarized. Please tell me about your experience with our service.",
                        "language": "en-US"
                    }
                },
                {
                    "type": "sleep",
                    "option": {
                        "duration": 30000
                    }
                },
                {
                    "type": "talk",
                    "option": {
                        "text": "Thank you for your feedback. We will summarize your call.",
                        "language": "en-US"
                    }
                }
            ]
        }'

After the call ends, the summary flow will:

- Process the transcription from ``transcribe_start``
- Generate a structured summary of key points
- Store the summary in ``${voipbin.ai_summary.content}``, which the next actions of the summary flow can use, for example ``email_send``
- Send the ``summary_created`` webhook event. The summary is also available via ``GET /aisummaries``

Real-Time AI Summary
--------------------

Request a summary with ``POST /aisummaries`` while the call is still active. VoIPBin listens from that moment and writes the summary once, when the call ends. No separate ``transcribe_start`` is needed. The summary is not updated during the call. A call that has ended is refused.

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/aisummaries?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "reference_type": "call",
            "reference_id": "<call-id>",
            "language": "en-US",
            "on_end_flow_id": "00000000-0000-0000-0000-000000000000"
        }'

All four fields are required. ``on_end_flow_id`` is a flow to run when the summary is ready. The value above means no flow. For a conference, send ``reference_type`` ``conference`` and the conference ID while the conference is in progress.

After the call ends:

- The summary changes from ``progressing`` to ``done`` and gets its ``content``
- VoIPBin sends the ``summary_updated`` webhook event
- The flow in ``on_end_flow_id``, if set, runs with the summary in ``${voipbin.ai_summary.content}``

Retrieving Summaries for a Reference
------------------------------------

You can list the AI summaries tied to a specific origin resource (for example a
recording) by filtering ``GET /aisummaries`` with ``reference_type`` and
``reference_id``. Both parameters must be supplied together; supplying only one
of the two returns a ``400`` error. A single reference can have more than one
summary (one per ``language``), so this endpoint always returns a list.
Regenerating a summary replaces its content and keeps its ``id``.

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/aisummaries?reference_type=recording&reference_id=5e4a0680-804e-11ec-8477-2fea5968d85b&token=<YOUR_AUTH_TOKEN>'

    {
        "result": [
            {
                "id": "550e8400-e29b-41d4-a716-446655440000",
                "customer_id": "7c4d2f3a-1b8e-4f5c-9a6d-3e2f1a0b4c5d",
                "activeflow_id": "00000000-0000-0000-0000-000000000000",
                "on_end_flow_id": "00000000-0000-0000-0000-000000000000",
                "reference_type": "recording",
                "reference_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "status": "done",
                "language": "en-US",
                "content": "The caller reported a billing issue...",
                "tm_create": "2024-04-01T07:22:07.229309Z",
                "tm_update": null,
                "tm_delete": null
            }
        ],
        "next_page_token": "2024-04-01T07:22:07.229309Z"
    }

.. note:: **AI Implementation Hint**

   For ``recording`` and ``transcribe``, ``POST /aisummaries`` generates the
   summary during the request and returns it with ``status`` ``done``. For
   ``call`` and ``conference``, it returns a summary in ``progressing`` with no
   ``content``. The content is generated after the call or the conference ends;
   poll ``GET /aisummaries/{id}`` until ``status`` becomes ``done``. Request a
   ``recording`` summary only after the recording files are stored. A
   transcription of a recording that is still in progress is waited for up to 30
   seconds; after that the request is rejected with
   ``409 TRANSCRIPTION_NOT_COMPLETED``.

Best Practices
--------------

**Initial Prompt Design:**
- Be specific about the AI's role and behavior
- Include constraints (e.g., "Keep responses under 30 seconds")
- Define the tone (professional, friendly, technical, etc.)

**Language Support:**
- AI supports multiple languages (see :ref:`supported languages <transcribe-overview-supported_languages>`)
- Set the ``stt_language`` field on the AI configuration (``POST /ais`` or ``PUT /ais/{id}``) to match the user's expected language in BCP-47 format (e.g., ``ko-KR``, ``en-US``). See :ref:`STT Language <ai-struct-ai-stt_language>`.
- If ``stt_language`` is omitted, the STT provider listens for English. The language is not detected automatically
- For multilingual deployments, create separate AI configurations per language and set the matching AI as ``assistance_id`` in each flow

**Context Retention:**
- AI remembers conversation history within the same call
- Variables set during the call are available to AI
- Use context to build multi-turn conversations

**Error Handling:**
- Put the actions that must run after the conversation behind ``ai_talk``. They run when the AI session ends. If ``ai_talk`` cannot start, for example because the ``assistance_id`` does not exist, the flow ends and they do not run
- Handle cases where AI may not understand the input
- Provide clear instructions to users about what they can ask

Switch the active Insight AI
----------------------------

A customer may keep several ``type=insight`` AI configurations, but only one is *active* — the one the Case Insight Assistant panel auto-attaches when an agent opens a Case. Create as many drafts as you like; each one starts inactive.

.. code::

    # 1. Create a second Insight AI (starts inactive -- no 409, the existing one keeps serving traffic)
    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/ais?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "name": "Case Insight Assistant v2",
        "detail": "Trial run with a larger model",
        "type": "insight",
        "engine_model": "openai.gpt-5-mini",
        "engine_key": "<YOUR_OPENAI_KEY>",
        "init_prompt": "You help agents understand the history of a support case.",
        "tts_type": "elevenlabs",
        "stt_type": "deepgram",
        "tool_names": ["get_contact_interactions", "get_conversation_content"]
    }'

    # 2. Promote it once you are satisfied -- the previously active one is deactivated automatically
    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/ais/b1c2d3e4-0000-4000-8000-000000000002/activate_insight?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "b1c2d3e4-0000-4000-8000-000000000002",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "Case Insight Assistant v2",
        "type": "insight",
        "is_insight_active": true,
        "engine_model": "openai.gpt-5-mini",
        "tm_create": "2024-02-09T07:01:35.666687Z",
        "tm_update": "2024-02-09T07:05:12.123456Z",
        "tm_delete": null
    }

.. note:: **AI Implementation Hint**

   This endpoint requires no request body, and there is no separate "deactivate" call — activating one Insight AI deactivates the previous one in the same operation. Re-activating the already-active AI is a no-op success. To find the current one, list with the ``is_insight_active`` field in view; when none is active, the most recently created Insight AI is used instead. See :ref:`Insight AI activation <ai-struct-ai-is_insight_active>`.

Regenerate direct AI hash
--------------------------

Regenerate the direct hash for an AI configuration. This invalidates the previous SIP URI and creates a new one. If the AI has no existing direct hash, one is created automatically.

.. code::

    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/ais/a092c5d9-632c-48d7-b70b-499f2ca084b1/direct-hash-regenerate?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "a092c5d9-632c-48d7-b70b-499f2ca084b1",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "Sales Assistant AI",
        "detail": "AI assistant for handling sales inquiries",
        "engine_model": "openai.gpt-5-mini",
        "direct_hash": "direct.c5d6e7f8a9b0",
        "tm_create": "2024-02-09T07:01:35.666687Z",
        "tm_update": "2024-02-09T07:05:12.123456Z",
        "tm_delete": null
    }

.. note:: **AI Implementation Hint**

   This endpoint requires no request body. The ``direct_hash`` in the response is the new hash. The previous hash stops working permanently. The value already includes the ``direct.`` prefix, so the direct SIP URI is ``sip:<direct_hash>@sip.voipbin.net``.

Troubleshooting
---------------

* **400 Bad Request:**
    * **Cause:** Invalid ``engine_model`` (reason ``INVALID_ENGINE_MODEL``: the value must be returned by ``GET /ai_models``, use an allowed provider prefix ``openai``, ``gemini``, ``grok``, or be a valid ``openrouter.<author>/<slug>`` or ``customendpoint.<model-id>`` custom model), ``ENGINE_KEY_REQUIRED`` (a custom OpenRouter model needs an ``engine_key``) or an unknown action type in ``actions`` (reason ``INVALID_ACTION_TYPE``).
    * **Fix:** Verify ``engine_model`` is a value returned by ``GET /ai_models`` or uses an allowed provider prefix in ``<provider>.<model>`` format (e.g., ``openai.gpt-5-mini``). List the selectable models with ``GET /ai_models``. Use ``ai_talk`` as the action type.

* **402 Payment Required:**
    * **Cause:** The account has no tokens left to start the call.
    * **Fix:** Check the balance via ``GET /billing_account``. Virtual number calls and calls to extensions work again after the monthly token refill (``tm_next_topup``). PSTN calls, SMS, MMS and email do not use tokens: for them, run VoIPBin on your own server. On a self-hosted installation, the operator changes the plan of the customer (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).

* **AI not responding during call:**
    * **Cause:** LLM provider API key is invalid or rate-limited.
    * **Fix:** Read the messages of the AI call with ``GET /aimessages?aicall_id=<aicall-id>``. In a message with role ``notification``, the ``content`` is a JSON string with ``type`` set to ``pipeline_error`` and the reason in ``category``. Then verify the ``engine_key`` in your AI configuration (when it is empty, an ``own_or_default`` model uses the platform default key), or check the provider's status page and rate limits.

* **No audio from AI:**
    * **Cause:** The ``tts_type`` or ``stt_type`` does not work in voice calls, or the voice ID does not exist.
    * **Fix:** Use ``elevenlabs``, ``cartesia`` or ``google`` as ``tts_type``, and ``deepgram`` or ``google`` as ``stt_type``. The API also stores other values, but the AI session then ends without speech. Check ``tts_voice_id``, or send an empty string to use the default voice.

For more details on AI features and configuration, see :ref:`AI Overview <ai-overview>`.
