.. _ai-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** High
   * **Cost:** No charge for the AI session. The call itself is charged like any other call: a virtual number call uses 1 token per minute. On a self-hosted installation, your LLM, TTS and STT providers charge you for their usage.
   * **Async:** Yes. AI sessions run asynchronously during calls. Monitor via ``GET https://api.voipbin.net/v1.0/calls/{id}`` or WebSocket events.

VoIPBin's AI is a built-in AI agent that enables automated, intelligent voice interactions during live calls. The AI integrates with multiple LLM providers (OpenAI, Google Gemini, xAI Grok, Anthropic, Meta, DeepSeek, Qwen, and Mistral models), real-time speech processing, and tool functions to create dynamic, interactive voice experiences.

.. note:: **AI Implementation Hint**

   AI is configured in two layers: (1) a reusable AI configuration resource created via ``POST https://api.voipbin.net/v1.0/ais`` (defines LLM, TTS, STT, and tools), and (2) a flow action (``ai_talk``, or ``ai_task`` for work without a conversation) that references the AI with ``assistance_type`` ``ai`` and ``assistance_id``. The prompt, voice and tools always come from the AI resource. The flow action has no inline settings for them.

How it works
============

Architecture Overview
---------------------
VoIPBin's AI system consists of two main components working together: the AI Manager (Go) for orchestration and the Pipecat Manager (Python) for real-time audio processing.

::

    +-----------------------------------------------------------------------+
    |                        VoIPBin AI Architecture                        |
    +-----------------------------------------------------------------------+

    +-------------------+  Start session  +-------------------+  Tool execution  +-------------------+
    |   Flow Manager    |---------------->|    AI Manager     |----------------->| call-manager      |
    |  (ai_talk action) |                 |       (Go)        |                  | message-manager   |
    +-------------------+                 +-------------------+                  | email-manager     |
                                                    ^                            +-------------------+
                                                    | RabbitMQ
                                                    v
    +-------------------+    WebSocket    +-------------------+    Real-time     +-------------------+
    |     Asterisk      |<--------------->|  Pipecat Manager  |<---------------->|  STT / LLM / TTS  |
    |                   |  (16kHz audio)  |    (Go, Python)   |    processing    |     Providers     |
    +-------------------+                 +-------------------+                  +-------------------+
              ^
              | RTP audio
              v
    +-------------------+
    |       User        |
    |      (Phone)      |
    +-------------------+


Audio Flow
----------
Audio flows through the system with sample rate conversion between components:

::

    +-----------------------------------------------------------------------+
    |                           Audio Flow                                  |
    +-----------------------------------------------------------------------+

    User (Phone)                    VoIPBin                    AI Providers
         |                               |                           |
         |  RTP (8kHz PCM)               |                           |
         +------------------------------>|                           |
         |                               |                           |
         |              +----------------+----------------+          |
         |              |                                 |          |
         |              v                                 v          |
         |      +---------------+              +------------------+  |
         |      |   Asterisk    |              |     Pipecat      |  |
         |      |  8kHz<->16kHz |<------------>|     (16kHz)      |  |
         |      +---------------+   WebSocket  +------------------+  |
         |              |          audio stream       |              |
         |              |                             v              |
         |              |                    +------------------+    |
         |              |                    |  Audio Input     |    |
         |              |                    |  16kHz mono PCM  |    |
         |              |                    |  (no conversion) |    |
         |              |                    +--------+---------+    |
         |              |                             |              |
         |              |                             v              |
         |              |                    +------------------+    |
         |              |                    |      STT         |--->|
         |              |                    |   (Deepgram)     |    |
         |              |                    +------------------+    |
         |              |                             |              |
         |              |                             | Text         |
         |              |                             v              |
         |              |                    +------------------+    |
         |              |                    |      LLM         |--->|
         |              |                    |   (OpenAI/etc)   |    |
         |              |                    +------------------+    |
         |              |                             |              |
         |              |                             | Response     |
         |              |                             v              |
         |              |                    +------------------+    |
         |              |<-------------------|      TTS         |<---|
         |              |   Audio response   |  (ElevenLabs)    |    |
         |              |                    +------------------+    |
         |              |                                            |
         |<-------------+                                            |
         |  RTP audio playback                                       |
         |                                                           |


AI Call Lifecycle
-----------------
An AI call goes through several stages from initialization to termination:

::

    +-----------------------------------------------------------------------+
    |                        AI Call Lifecycle                              |
    +-----------------------------------------------------------------------+

    1. INITIALIZATION
       +-------------------+        +-------------------+
       |   Flow Manager    |------->|   AI Manager      |
       |   (ai_talk)       |        |   Start AIcall    |
       +-------------------+        +--------+----------+
                                             |
                                             v
       +-------------------+        +-------------------+
       |   Pipecat         |<-------|   Creates session |
       |   Initializing    |        |   in database     |
       +-------------------+        +-------------------+

    2. PROCESSING (Real-time conversation)
       +-------------------+        +-------------------+
       |      User          |<------>|    Pipecat        |
       |   speaks/listens  |        |  STT->LLM->TTS    |
       +-------------------+        +-------------------+
              ^                            |
              |                            v
              |                   +-------------------+
              |                   |  Tool Execution   |
              |                   |  (if triggered)   |
              |                   +-------------------+
              |                            |
              +----------------------------+

    3. TERMINATION
       +-------------------+        +-------------------+
       |   stop_service    |------->|   AI Manager      |
       |   or hangup       |        |   Terminate       |
       +-------------------+        +--------+----------+
                                             |
                                             v
                                    +-------------------+
                                    |  Cleanup session  |
                                    |  Save messages    |
                                    +-------------------+


Action Component
----------------
The AI is integrated as a configurable action within VoIPBin flows. When a call reaches an AI action, the system triggers the AI to generate responses based on the provided prompt.

.. image:: _static/images/ai_overview_overview.png
    :alt: AI component in action builder
    :align: center

TTS/STT + AI Engine
-------------------
VoIPBin's AI uses Speech-to-Text (STT) to convert spoken words into text, processes through the LLM, and Text-to-Speech (TTS) converts responses back to audio. This happens in real-time for seamless conversations.

.. image:: _static/images/ai_overview_stt_tts.png
    :alt: AI implementation using TTS/STT + AI Engine
    :align: center

Language Model Options
----------------------
The language model of an AI is chosen with ``engine_model``. Besides the models in ``GET /ai_models`` and custom OpenRouter models, an AI can use a model on an OpenAI-compatible server that you host. Set ``engine_model`` to ``customendpoint.<model-id>``, ``engine_base_url`` to the HTTPS address of your server, and ``engine_base_key`` to its API key if it needs one. Key behavior on update: omitted or ``null`` keeps the key, an empty string deletes it, a value replaces it, and changing the URL discards the old key. The key is encrypted, write-only and never returned. A call that is already running keeps the URL and key it started with. If the platform cannot reach your server, a ``pipeline_error`` message with category ``connection`` is recorded. Details are in :ref:`Custom endpoint models <ai-struct-ai-custom-endpoint>`.

Voice Detection and Play Interruption
-------------------------------------
VoIPBin incorporates voice detection for natural conversational flow. While the AI is speaking (TTS playback), if the system detects the user's voice, it immediately stops TTS and routes the user's speech to STT and then to the LLM. This ensures user input is prioritized, enabling dynamic interaction that resembles real conversation.

::

    +-----------------------------------------------------------------------+
    |                       Voice Interruption Flow                         |
    +-----------------------------------------------------------------------+

         AI Speaking                 User Interrupts              AI Listens
              |                            |                          |
    +---------v---------+                  |                          |
    |  TTS audio plays  |                  |                          |
    |  "I can help you  |                  |                          |
    |   with that..."   |                  |                          |
    +-------------------+                  |                          |
              |                            |                          |
              |  <---- Voice detected ---->|                          |
              |                            |                          |
    +---------v---------+                  |                          |
    |  STOP TTS         |                  |                          |
    |  immediately      |                  |                          |
    +-------------------+                  |                          |
              |                            |                          |
              +--------------------------->|                          |
                                           |                          |
                                  +--------v--------+                 |
                                  | User speaks:    |                 |
                                  | "Actually, I    |                 |
                                  |  need help with |                 |
                                  |  something else"|                 |
                                  +--------+--------+                 |
                                           |                          |
                                           | STT -> LLM               |
                                           |                          |
                                           +------------------------->|
                                                              +-------v-------+
                                                              | AI processes  |
                                                              | new request   |
                                                              +---------------+


Context Retention
-----------------
VoIPBin's AI supports context saving. During a conversation, the AI remembers prior exchanges, allowing it to maintain continuity and respond based on earlier parts of the interaction. This provides a more natural and human-like dialogue experience.

Multilingual Support
--------------------
VoIPBin's AI supports multiple languages. The STT language is configured on the AI resource itself using the ``stt_language`` field in BCP-47 format (e.g., ``ko-KR``, ``en-US``). This tells the Speech-to-Text engine which language to listen for, improving recognition accuracy.

To support multiple languages, create separate AI configurations — one per language — and set the matching AI as ``assistance_id`` in each flow action. When ``stt_language`` is omitted, the STT provider listens for English. The language is not detected automatically.

See :ref:`STT Language <ai-struct-ai-stt_language>` for supported language codes and :ref:`supported languages <transcribe-overview-supported_languages>` for the full list.

Tool Functions
==============
AI tool functions enable the AI to take actions during conversations, such as transferring calls, sending messages, or managing the conversation flow.

Tool Execution Architecture
---------------------------

::

    +-----------------------------------------------------------------------+
    |                      Tool Execution Flow                              |
    +-----------------------------------------------------------------------+

    Step 1: User makes request
    +-------------------+
    | "Transfer me to   |
    |  sales please"    |
    +--------+----------+
             |
             v
    Step 2: Speech-to-Text
    +-------------------+
    | STT converts      |
    | audio to text     |
    +--------+----------+
             |
             v
    Step 3: LLM Processing
    +-------------------+
    | LLM detects intent|
    | Generates:        |
    | function_call:    |
    |   connect_call    |
    +--------+----------+
             |
             v
    Step 4: Tool Execution
    +-------------------+        +-------------------+
    | Python Pipecat    |------->|   Go AIcallHandler|
    | sends HTTP POST   |        |   ToolHandle()    |
    +-------------------+        +--------+----------+
                                          |
                                          v
                                 +-------------------+
                                 | Execute via       |
                                 | call-manager      |
                                 +--------+----------+
                                          |
                                          v
    Step 5: Result returned
    +-------------------+        +-------------------+
    | Pipecat receives  |<-------|  Tool result      |
    | success/failure   |        |  returned         |
    +--------+----------+        +-------------------+
             |
             v
    Step 6: AI Response
    +-------------------+
    | LLM generates     |
    | "Connecting you   |
    |  to sales now..." |
    +--------+----------+
             |
             v
    Step 7: TTS Playback
    +-------------------+
    | TTS converts to   |
    | audio, plays to   |
    | user              |
    +-------------------+


Available Tools
---------------

========================= ===================================================
Tool                      Description
========================= ===================================================
connect_call              Transfer or connect to another endpoint
create_call               Place a new, independent outbound call
send_email                Send an email message
send_message              Send an SMS or MMS message
stop_media                Stop currently playing media
stop_service              End AI conversation (soft stop, flow continues)
stop_flow                 Terminate entire flow (hard stop, call ends)
set_variables             Save data to flow context
get_variables             Retrieve data from flow context
get_aicall_messages       Get message history from an AI call
search_knowledge          Search the configured knowledge base (RAG)
get_correlation           List resources linked to an activeflow (diagnostic)
get_resource              Fetch the content of a related resource (diagnostic)
describe_action           Look up a flow action's option schema
case_create               Create a CRM case for the current contact
list_queues               List the queues of the account so that the AI can choose one
join_queue                Put the current call into a queue for a human agent (voice calls only)
request_verification      Verify the caller or webchat visitor by a code
========================= ===================================================

.. note:: **AI Implementation Hint**

   ``type=insight`` AIs use a separate, smaller set of built-in tools instead of the tools
   above: ``get_contact_interactions``, ``get_conversation_content``,
   ``get_related_cases``, ``get_case_notes``,
   ``get_contact_profile``, ``get_call_transcript``, ``emit_info_card``, and
   ``notify_agent``, plus ``search_knowledge`` (the knowledge base lookup above, offered when the AI
   has a ``rag_id``, and included by ``["all"]``). Seven more, ``send_message``, ``draft_message``, ``send_email``, ``draft_email``, ``create_call``,
   ``draft_call`` and ``describe_action``, send, call or propose an SMS, an email or an outbound call: they can be named in ``tool_names`` and are included by
   ``["all"]``, so ``send_message``, ``send_email`` and ``create_call`` act right away without an agent's confirmation. See
   :ref:`Insight Tools <ai-struct-tool-insight>`. They can also use the tools of the MCP
   servers listed in their own ``mcp_server_ids``.

For detailed documentation on each tool, see :ref:`Tool Functions <ai-struct-tool>`.

**Verified identity.** An AI with the :ref:`request_verification <ai-struct-tool-request_verification>` tool can verify a caller or a webchat visitor during the conversation. An MCP server can be limited to verified people with :ref:`require_verified_visitor <mcpserver-struct-mcpserver-verified-visitor>`. Each code that is sent is charged to your account. ``type=insight`` AIs cannot use a server that is limited to verified people.

.. _ai-overview-insight-listening:

Insight Assistant: live call listening
--------------------------------------

When an agent opens a Case whose linked call is still in progress, the Insight
Assistant can follow that call's live transcript and speak up on its own if the
situation warrants it, instead of waiting to be asked.

**What triggers a proactive note is entirely up to you.** It is defined in the
AI's ``init_prompt``, the same field you already edit — for example: *"if the
customer mentions cancellation, a compliance keyword, or requests something
requiring approval, call notify_agent with a short actionable note; otherwise
say nothing."* There is no separate rule engine and no extra configuration.

Proactive notes arrive in the same Case Insight Assistant thread the agent is
already reading, over the same delivery path as any other message, and are
marked ``origin: "proactive"`` so they can be told apart from an answer to a
question. See :ref:`Origin <ai-struct-message-origin>`.

Listening stops automatically when the call ends. Saying nothing is the normal
outcome of most checks — the assistant is expected to stay quiet unless your
instructions genuinely call for an alert.

Starting to listen
++++++++++++++++++

Listening is triggered explicitly, by a single call:

.. code::

    POST /service_agents/aicalls/<aicall-id>/listen

There is no request body. The response is the current AI call
(:ref:`AIcall <aicall-struct-aicall>`), returned immediately — it deliberately
carries no listening-status field, so there is nothing to poll on it. The call
is safe to repeat: opening the same Case panel again is free.

Possible responses are ``200`` with the AI call, ``401``/``403`` if the caller
is not an agent of the AI call's own customer, ``404`` if the AI call does not
exist, and ``500`` on an internal error.

Listening does **not** start automatically when an AI call is created. The two
are separate actions on purpose, so either can be used without the other.

.. _ai-overview-insight-session:

Insight Assistant: session history
----------------------------------

Each Case has exactly one Insight Assistant thread, and opening the Case
panel again returns the agent to it. What the model is shown, however, is scoped to the
CURRENT session, and never includes anything from an earlier session.

For a question the agent asks, the model sees at most the newest 100 messages of
the current session. For a proactive check while the assistant is listening to a
live call or conversation, it sees at most
``AICALL_LISTEN_QA_CONTEXT_SIZE`` (default ``10``) recent question and answer
rows from the current session, plus the transcript window.

A new session starts when an agent reopens the Case panel after
``AICALL_INSIGHT_SESSION_IDLE_MINUTES`` (default ``30``) has passed without an
agent question. At that moment the assistant's instructions are refreshed from
that assistant's current prompt, so a prompt you edited between the two visits
takes effect on the next question rather than at some later point.

Two consequences are worth planning around:

* Proactive notes and earlier answers stay visible in the panel. They are part
  of the Case record. They are simply no longer fed to the model once a new
  session has started.
* An instruction an agent gives the assistant in conversation, for example
  *"from now on flag anything about refunds"*, lives until the next session
  starts. Restate it in the new session, or put it in the AI's ``init_prompt``
  where it belongs permanently.

Configuring Tools
-----------------
Tools are configured per-AI using the ``tool_names`` field (Array of String):

.. code::

    // Enable all tools
    "tool_names": ["all"]

    // Enable specific tools only
    "tool_names": ["connect_call", "send_email", "stop_service"]

    // Disable all tools (conversation-only)
    "tool_names": []

.. note:: **AI Implementation Hint**

   When using ``["all"]``, the AI can invoke any available tool, including ``stop_flow`` which terminates the entire call. For customer-facing deployments, prefer listing specific tools explicitly to prevent unintended call terminations. For a ``type=insight`` AI, ``["all"]`` includes ``send_message``, which sends an SMS or MMS right away and is charged to the customer account. For a ``type=normal`` AI, ``["all"]`` includes :ref:`request_verification <ai-struct-tool-request_verification>`, and each code it sends by SMS or email is charged to the customer account.

Using the AI
============

Initial Prompt
--------------
The initial prompt serves as the foundation for the AI's behavior. A well-crafted prompt ensures accurate and relevant responses. Keep the prompt under 65,535 bytes, which is the size of the field that stores it. We recommend keeping the prompt confidential to ensure consistent performance and security.

Example Prompt:
+++++++++++++++

.. code::

    Pretend you are an expert customer service agent.

    Please respond kindly.

AI Talk
=======

**AI Talk** enables real-time conversational AI with voice in VoIPBin, with natural-sounding speech from ElevenLabs (default), Cartesia or Google.

.. image:: _static/images/ai_overview_ai_talk.png
    :alt: AI Talk component in action builder
    :align: center
    :width: 300px

Key Features
------------

* **Real-time Voice Interaction**: AI generates responses in real-time based on user input and delivers them as speech.
* **Interruption Detection & Listening**: If the user speaks while the AI is talking, the system immediately **stops the AI's speech** and captures the user's voice via STT. This ensures smooth, continuous conversation flow.
* **Low Latency Response**: For longer prompts, AI Talk generates and plays speech in smaller chunks, **reducing perceived response time** for the user.
* **Multiple TTS/STT Providers**: TTS with ElevenLabs, Cartesia or Google (``tts_type``), and STT with Deepgram or Google (``stt_type``).
* **Tool Function Integration**: AI can perform actions like call transfers, sending messages, and managing variables during conversation.

Built-in ElevenLabs Voice IDs
---------------------------------
AI Talk speaks with the voice in ``tts_voice_id`` of the AI. When ``tts_voice_id`` is empty and ``tts_type`` is ``elevenlabs`` or empty, the voice is ``EXAVITQu4vr4xnSDxMaL`` for every language. AI Talk does not choose a voice by language or gender. To use a voice from the table below, set its ID as ``tts_voice_id``:

=========================== ==================================== =================================== =================================
Language                    Male Voice ID (Name)                 Female Voice ID (Name)              Neutral Voice ID (Name)
=========================== ==================================== =================================== =================================
English (Default)           ``21m00Tcm4TlvDq8ikWAM`` (Adam)      ``EXAVITQu4vr4xnSDxMaL`` (Rachel)   ``EXAVITQu4vr4xnSDxMaL`` (Rachel)
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
Japanese                    ``Mv8AjrYZCBkdsmDHNwcB`` (Ishibashi) ``PmgfHCGeS5b7sH90BOOJ`` (Fumi)     ``PmgfHCGeS5b7sH90BOOJ`` (Fumi)
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
Chinese                     ``MI36FIkp9wRP7cpWKPTl`` (Evan)      ``ZL9dtgFhmkTzAHUUtQL8`` (Xiao)     ``ZL9dtgFhmkTzAHUUtQL8`` (Xiao)
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
German                      ``uM8iMoqaSe1eDaJiWfxf`` (Felix)     ``nF7t9cuYo0u3kuVI9q4B`` (Dana)     ``nF7t9cuYo0u3kuVI9q4B`` (Dana)
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
French                      ``IPgYtHTNLjC7Bq7IPHrm`` (Alexandre) ``SmWACbi37pETyxxMhSpc``            ``SmWACbi37pETyxxMhSpc``
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
Hindi                       ``IvLWq57RKibBrqZGpQrC`` (Leo)       ``MF4J4IDTRo0AxOO4dpFR`` (Devi)     ``MF4J4IDTRo0AxOO4dpFR`` (Devi)
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
Korean                      ``nbrxrAz3eYm9NgojrmFK`` (Minjoon)   ``AW5wrnG1jVizOYY7R1Oo`` (Jiyoung)  ``AW5wrnG1jVizOYY7R1Oo`` (Jiyoung)
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
Italian                     ``iLVmqjzCGGvqtMCk6vVQ``             ``b8jhBTcGAq4kQGWmKprT`` (Sami)     ``b8jhBTcGAq4kQGWmKprT`` (Sami)
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
Spanish (Spain)             ``JjHBC66wF58p4ogebCNA`` (Eduardo)   ``UOIqAnmS11Reiei1Ytkc`` (Carolina) ``UOIqAnmS11Reiei1Ytkc`` (Carolina)
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
Portuguese (Brazil)         ``NdHRjGnnDKGnnm2c19le`` (Tiago)     ``CZD4BJ803C6T0alQxsR7`` (Andreia)  ``CZD4BJ803C6T0alQxsR7`` (Andreia)
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
Dutch                       ``G53Wkf3yrsXvhoQsmslL`` (James)     ``YUdpWWny7k5yb4QCeweX`` (Ruth)     ``YUdpWWny7k5yb4QCeweX`` (Ruth)
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
Russian                     ``qJBO8ZmKp4te7NTtYgzz`` (Egor)      ``ymDCYd8puC7gYjxIamPt``            ``ymDCYd8puC7gYjxIamPt``
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
Arabic                      ``s83SAGdFTflAwJcAV81K`` (Adeeb)     ``EXAVITQu4vr4xnSDxMaL`` (Farah)    ``4wf10lgibMnboGJGCLrP`` (Farah)
--------------------------- ------------------------------------ ----------------------------------- ---------------------------------
Polish                      ``H5xTcsAIeS5RAykjz57a`` (Alex)      ``W0sqKm1Sfw1EzlCH14FQ`` (Beata)    ``W0sqKm1Sfw1EzlCH14FQ`` (Beata)
=========================== ==================================== =================================== =================================

Other ElevenLabs Voice ID Options
---------------------------------
VoIPBin allows you to personalize the text-to-speech output with any ElevenLabs Voice ID that the platform's ElevenLabs account can use. Set it as ``tts_voice_id`` of the AI with ``POST https://api.voipbin.net/v1.0/ais`` or ``PUT https://api.voipbin.net/v1.0/ais/{id}``:

.. code::

    "tts_type": "elevenlabs",
    "tts_voice_id": "<Your Custom Voice ID>"

The flow variable ``voipbin.tts.elevenlabs.voice_id`` does not change the voice of AI Talk.

.. _ai-overview-conversation-ai:

Using AI in Conversations (SMS / Chat)
======================================

VoIPBin can run an AI agent inside a text conversation channel (SMS, LINE,
WhatsApp, KakaoTalk or web chat), not only inside voice calls. The plumbing is
the same ``ai_talk`` flow action used for voice; the difference is the reference
type the AIcall is bound to.

.. note:: **AI Context**

   * **Complexity:** Medium
   * **Cost:** No charge for the chat session. On a self-hosted installation, your LLM provider charges you for its usage.
   * **Async:** Yes. The AI's reply is delivered asynchronously via the same
     channel as the inbound message. Whether the activeflow waits at
     ``ai_talk`` depends on what follows it (see Lifecycle).

Lifecycle
---------

* Each inbound message triggers a fresh per-message activeflow. The flow is the
  ``message_flow_id`` of the number (SMS), the conversation account
  (LINE, WhatsApp, KakaoTalk) or the widget (web chat). A conversation that is assigned
  to an agent runs no flow.
* The activeflow's ``ai_talk`` action invokes ``bin-ai-manager`` with
  ``reference_type = conversation`` and ``reference_id = conversation_id``.
* ``bin-ai-manager`` reuses the existing AIcall for the conversation across
  turns; a new one is created only when:

  * The previous AIcall called the ``stop_service`` tool.
  * The previous AIcall sat idle for more than
    ``AICALL_CONVERSATION_IDLE_TIMEOUT_HOURS`` (default 24).
  * The previous AIcall was explicitly terminated.

* The AI's reply is delivered asynchronously via the same channel the inbound
  message used.
* What the per-message activeflow does at ``ai_talk`` depends on what follows
  it:

  * If ``ai_talk`` is the last action, or the action right after it is
    ``stop``, and the activeflow has no ``on_complete_flow``, the activeflow
    ends right away. The AI session stays open, and the reply is delivered
    after the activeflow has ended.
  * In every other case the activeflow waits. This includes a following action
    that a conversation skips, such as ``hangup``. When the AI session is
    explicitly terminated (the ``stop_service`` tool or the API), only the
    activeflow of the latest message the session handled goes on to the next
    action. The activeflows of earlier messages stay waiting: their later
    actions and their ``on_complete_flow`` do not run. An idle expiry of the
    session moves no activeflow on.

.. note:: **AI Implementation Hint**

   Actions after ``ai_talk`` in a message flow do not run after each reply. An
   explicit termination of the session runs them once, in the activeflow of the
   latest message only. Put an action that must run for every message before
   ``ai_talk``.

Tool Availability for Conversation AI
-------------------------------------

The same tool registry is used for voice and conversation AI sessions today.
Some voice-only tools may fail at execute time when invoked in a chat
context (no live phone call exists for ``connect_call`` to operate on, etc.).
A future release will whitelist conversation-safe tools at session start; for
now, configure your AI's ``tool_names`` to include only chat-relevant tools.

========================= ============== =========================================
Tool                      Conversation   Notes
========================= ============== =========================================
``send_email``            Supported      Channel-agnostic
------------------------- -------------- -----------------------------------------
``send_message``          Supported      Channel-agnostic
------------------------- -------------- -----------------------------------------
``set_variables``         Supported      Flow context
------------------------- -------------- -----------------------------------------
``get_variables``         Supported      Flow context
------------------------- -------------- -----------------------------------------
``stop_service``          Supported      Ends the chat session
------------------------- -------------- -----------------------------------------
``get_aicall_messages``   Supported      Context-neutral
------------------------- -------------- -----------------------------------------
``search_knowledge``      Supported      Context-neutral
------------------------- -------------- -----------------------------------------
``describe_action``       Supported      Read-only schema lookup, channel-agnostic
------------------------- -------------- -----------------------------------------
``case_create``           Supported      Web chat: needs the visitor's email
------------------------- -------------- -----------------------------------------
``request_verification``  Supported      Web chat only; each code is charged
------------------------- -------------- -----------------------------------------
``connect_call``          Avoid          Requires a live phone call
------------------------- -------------- -----------------------------------------
``join_queue``            Avoid          Requires a live phone call
------------------------- -------------- -----------------------------------------
``list_queues``           Avoid          Only useful together with ``join_queue``
------------------------- -------------- -----------------------------------------
``create_call``           Avoid          Not blocked: places a real outbound call
------------------------- -------------- -----------------------------------------
``stop_media``            Avoid          No media playback in chat
------------------------- -------------- -----------------------------------------
``stop_flow``             Avoid          Stops only the current message's activeflow; no effect if already ended
------------------------- -------------- -----------------------------------------
``get_correlation``       Avoid          Not blocked: diagnostic tool
------------------------- -------------- -----------------------------------------
``get_resource``          Avoid          Not blocked: diagnostic tool
========================= ============== =========================================

.. note:: **AI Implementation Hint**

   When configuring an AI for use with conversation flows, prefer an explicit
   ``tool_names`` allowlist (e.g., ``["send_email", "send_message",
   "set_variables", "get_variables", "stop_service"]``) instead of
   ``["all"]``. This avoids surprising failures from voice-only tools the LLM
   may try to call.

Concurrency and Reliability
---------------------------

* Multiple inbound messages on the same conversation interrupt the previous
  pipecat session (best-effort) and start a new one. Only the response from
  the most recent user message reaches the user; superseded responses are
  dropped by ``bin-ai-manager``'s response guard, which compares
  ``pipecatcall_id`` between the in-flight session and the LLM response.
* ``bin-pipecat-manager`` restarts do not lose conversation context.
  Message history is persisted in ``ai_messages`` and the next inbound
  message picks up on a healthy instance via the shared queue.
* If a stale or superseded LLM response arrives, it is silently discarded —
  this is normal during rapid user back-and-forth and does not indicate a
  fault.

AI Summary
==========

The AI Summary feature in VoIPBin generates structured summaries of call transcriptions, recordings, or conference discussions. It provides a concise summary of key points, decisions, and action items based on the provided transcription source.

.. image:: _static/images/ai_overview_summary.png
    :alt: AI summary component in action builder
    :align: center

Supported Resources
-------------------

AI summaries work with a single resource at a time. The supported resources (``reference_type``) are:

Real-time Summary:

* ``call``: a call that is in progress
* ``conference``: a conference that is in progress

Request these with ``POST https://api.voipbin.net/v1.0/aisummaries``. VoIPBin listens from that moment and writes the summary once, when the call or the conference ends. The summary is not updated during the conversation.

Non-Real-time Summary:

* ``transcribe``: a transcription, with the transcripts that exist at that moment
* ``recording``: a finished recording of a call or a conference, after its files are stored

Choosing Between Real-time and Non-Real-time Summaries
------------------------------------------------------

Developers must decide whether to use a real-time or non-real-time summary based on their needs:

=========================== ============= ==============================================
Use Case                    Summary Type  Recommendation
=========================== ============= ==============================================
Summary of a live call      Real-time     Use ``reference_type`` ``call`` while the call is in progress
--------------------------- ------------- ----------------------------------------------
Summary of a conference     Real-time     Use ``reference_type`` ``conference`` while the conference is in progress
--------------------------- ------------- ----------------------------------------------
Automatic call summary      Non-real-time Run ``ai_summary`` in the ``on_end_flow_id`` flow of ``transcribe_start``
--------------------------- ------------- ----------------------------------------------
Post-call analysis          Non-real-time Use ``reference_type`` ``transcribe`` or ``recording``
=========================== ============= ==============================================

AI Summary Behavior
-------------------

* The ``ai_summary`` action runs only in a flow whose ``reference_type`` is ``ai``, ``api``, ``campaign``, ``conversation`` or ``transcribe``. It is skipped in the flow of a call, in the ``on_complete_flow_id`` flow of a call and in the ``on_end_flow_id`` flow of a recording.
* ``POST https://api.voipbin.net/v1.0/aisummaries`` creates a summary without a flow. ``reference_type``, ``reference_id``, ``language`` and ``on_end_flow_id`` are required. Send ``00000000-0000-0000-0000-000000000000`` as ``on_end_flow_id`` for no flow. A ``call`` is accepted only until it ends and a ``conference`` only while it is in progress. For a ``recording``, wait until its files are stored. The ``on_end_flow_id`` flow of the recording starts after that, so a ``webhook_send`` action in it can tell your server when to send the request.
* The summary action processes only one resource at a time.
* If multiple AI summary actions are used in a flow, each executes independently.
* If a summary with the same resource and ``language`` already exists, the action returns that summary and does not create a new one. In that case the ``voipbin.ai_summary.*`` variables are not set in the current flow and ``on_end_flow_id`` does not run. Read the summary with ``GET https://api.voipbin.net/v1.0/aisummaries``.
* When a new summary is created for ``transcribe`` or ``recording``, the flow waits for the summary and the next action can read it from ``${voipbin.ai_summary.content}``.
* For ``call`` and ``conference``, the summary has no ``content`` until the call or the conference ends. Set ``on_end_flow_id`` to run a flow that receives the finished summary, or read it with ``GET https://api.voipbin.net/v1.0/aisummaries``.
* In conference calls, the summary is unified across all participants rather than per speaker.

Ensuring Full Coverage
----------------------

A ``call`` or ``conference`` summary covers only what is said after the summary is requested. Follow these practices for full coverage:

* Run ``transcribe_start`` early in the call flow and set its ``on_end_flow_id``. In that flow, run ``ai_summary`` with ``reference_type`` ``transcribe`` and ``reference_id`` ``${voipbin.transcribe.id}``. The summary covers everything that was transcribed.
* For a ``call`` summary, send ``POST https://api.voipbin.net/v1.0/aisummaries`` as soon as the call is answered.
* For post-call summaries, use ``reference_type`` ``recording`` with the recording ID. An existing transcription of the recording is reused. Without one, the recording is transcribed as English (``en-US``). A transcription of a recording that is still in progress is waited for up to 30 seconds. If it does not complete, no summary is written and the request is rejected with ``409 TRANSCRIPTION_NOT_COMPLETED``. In a flow, ``ai_summary`` right after ``transcribe_recording`` fails this way for a recording that takes longer than that to transcribe, and the flow ends.

External AI Agent Integration
=============================
For users who prefer to use external AI services, VoIPBin offers media stream access. This allows third-party AI engines to process voice data directly, enabling deeper customization and advanced AI capabilities.

VoIPBin MCP Server
------------------
VoIPBin publishes an official MCP (Model Context Protocol) server that exposes the VoIPBin API as tools to any MCP-compatible AI client, so an assistant can place calls, build flows, and manage contacts on your account directly.

* Source: https://github.com/voipbin/mcp
* Run it without installing: ``uvx voipbin-mcp``

Authenticate it with an access key from your account and set that key in the ``VOIPBIN_API_KEY`` environment variable.

.. note::

   This is the reverse direction from :ref:`MCP Server <mcpserver-struct-mcpserver>` resources. Here an external AI client calls **into** VoIPBin. An MCP Server resource points **out** to a server you host, so that a VoIPBin AI can call your tools during a conversation, for an AI's single-AI session, including ``type=insight`` AIs (team-typed AI calls do not receive MCP tools). An AI's callable actions also always include its built-in ``tool_names`` set, and custom logic beyond either is reached from a :ref:`Flow <flow-overview>`.


Common Scenarios
================

**Scenario 1: Customer Service Agent**

AI handles routine customer inquiries with tool actions.

::

    Caller: "I want to check my order status"
         |
         v
    +---------------------------+
    | AI: "I'd be happy to help.|
    | What's your order number?"|
    +---------------------------+
         |
         v
    Caller: "Order 12345"
         |
         v
    +---------------------------+
    | AI triggers tool:         |
    | your MCP server tool      |
    | -> Looks up order 12345   |
    +---------------------------+
         |
         v
    +---------------------------+
    | AI: "Your order shipped   |
    | yesterday and will arrive |
    | by Friday."               |
    +---------------------------+

**Scenario 2: Appointment Scheduling**

AI collects information and transfers to agent.

::

    +------------------------------------------------+
    | AI Interaction                                 |
    +------------------------------------------------+
    |                                                |
    | AI: "Welcome! How can I help you today?"       |
    |                                                |
    | Caller: "I need to schedule an appointment"    |
    |                                                |
    | AI: "What day works best for you?"             |
    |                                                |
    | Caller: "Next Tuesday afternoon"               |
    |                                                |
    | AI: "Let me transfer you to our scheduling     |
    |      team with this information."              |
    |                                                |
    | [Tool: set_variables(preferred_date, time)]    |
    | [Tool: list_queues, then join_queue(queue_id)] |
    |                                                |
    +------------------------------------------------+

**Scenario 3: Interactive Voice Survey**

AI collects survey responses with natural conversation.

::

    AI Flow:

    1. Greeting + consent
       "This is a brief satisfaction survey. May I continue?"

    2. Question 1 (scale)
       "On a scale of 1-10, how satisfied are you?"
       [Tool: set_variables(q1_score)]

    3. Question 2 (open-ended)
       "What could we improve?"
       [Tool: set_variables(q2_feedback)]

    4. Thank you + end
       "Thank you for your feedback!"
       [Tool: stop_service]


Best Practices
==============

**1. Prompt Design**

- Keep prompts clear and focused on specific tasks
- Include examples of expected responses
- Define the AI's persona and tone
- Specify what tools the AI should use and when

**2. Tool Configuration**

- Enable only tools the AI needs for its task
- Use ``["all"]`` cautiously - prefer specific tool lists (for an Insight AI it includes ``send_message`` and ``send_email``, which send an SMS or an email right away, and ``search_knowledge`` when the AI has a ``rag_id``)
- Test tool interactions thoroughly before deployment
- Handle tool failures gracefully in prompts

**3. Conversation Flow**

- Limit the length of a voice session with the ``duration`` option of ``ai_talk`` (seconds, default and maximum 21600)
- Tune ``vad_config`` and ``smart_turn_enabled`` of the AI to match your use case
- Rely on the built-in context: the AI keeps the conversation history of the session without any setting
- Plan exit paths (transfer, end call, escalation)

**4. Audio Quality**

- Choose TTS voices appropriate for your language/region
- Test audio quality across different phone networks
- Consider latency when selecting STT/TTS providers
- Use 16kHz providers for better quality when possible


Troubleshooting
===============

.. note:: **AI Implementation Hint**

   When diagnosing AI call issues, check these endpoints in order: (1) ``GET https://api.voipbin.net/v1.0/calls/{id}`` to verify call status and hangup reason, (2) ``GET https://api.voipbin.net/v1.0/activeflows/{id}`` to check flow execution state, (3) WebSocket events for real-time error notifications.

**Common HTTP Errors**

* **400 Bad Request:**
    * **Cause:** Invalid ``engine_model`` (reason ``INVALID_ENGINE_MODEL``). The value must be returned by ``GET /ai_models``, use an allowed provider prefix (``openai``, ``gemini``, ``grok``), or be a valid ``openrouter.<author>/<slug>`` or ``customendpoint.<model-id>`` custom model, for example ``openai.gpt-5-mini``. A custom OpenRouter model without an engine key (none sent and none stored) is rejected with reason ``ENGINE_KEY_REQUIRED``. A ``customendpoint.`` model without ``engine_base_url`` is rejected with reason ``ENGINE_BASE_URL_REQUIRED``, and an address that does not resolve to a public address with reason ``ENGINE_BASE_URL_REJECTED``.
    * **Fix:** Pick an ``id`` from ``GET /ai_models`` (see :ref:`AI Models <ai-models>`) and check the provider table in :ref:`Engine Models <ai-struct-ai-engine_model>`.

* **402 Payment Required:**
    * **Cause:** The account has no tokens left to start the call.
    * **Fix:** Check the balance via ``GET https://api.voipbin.net/v1.0/billing_account``. Virtual number calls and calls to extensions work again after the monthly token refill (``tm_next_topup``). PSTN calls, SMS, MMS and email do not use tokens: for them, run VoIPBin on your own server. On a self-hosted installation, the operator changes the plan of the customer (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).

* **403 Permission Denied:**
    * **Cause:** The AI belongs to a different customer, or the user is neither a customer admin nor a customer manager.
    * **Fix:** Use an AI from ``GET https://api.voipbin.net/v1.0/ais`` of your own account.

* **404 Not Found:**
    * **Cause:** No AI exists with this ID.
    * **Fix:** Verify the UUID was obtained from ``GET https://api.voipbin.net/v1.0/ais`` or ``POST https://api.voipbin.net/v1.0/ais``.

**Errors During the Conversation**

* **The flow ends at ``ai_talk``:**
    * **Cause:** The ``assistance_id`` of the action does not exist. The API accepts the flow, and the error appears only when the action runs.
    * **Fix:** Set ``assistance_type`` to ``ai`` and ``assistance_id`` to the ``id`` of an existing AI.

* **The AI does not answer:**
    * **Cause:** The LLM provider rejected ``engine_key`` or is unavailable. The API does not check the key when you save the AI, so this is not an HTTP error. The AI call gets a message with role ``notification``. Its ``content`` is a JSON string with ``type`` set to ``pipeline_error`` and a ``category`` that tells the reason, for example ``authentication``, ``rate_limited`` or ``timeout``.
    * **Fix:** Read the messages with ``GET https://api.voipbin.net/v1.0/aimessages?aicall_id=<aicall-id>`` or listen for the ``aimessage_created`` event. Then correct ``engine_key`` or check the provider's status page.

**Audio Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| No audio from AI          | Set ``tts_type`` to ``elevenlabs``,            |
|                           | ``cartesia`` or ``google``; check tts_voice_id |
+---------------------------+------------------------------------------------+
| Choppy or delayed audio   | Check network latency; try different TTS       |
|                           | provider; verify sample rate conversion        |
+---------------------------+------------------------------------------------+
| User not heard            | Set ``stt_type`` to ``deepgram`` or ``google``;|
|                           | set ``stt_language`` to the caller's language  |
+---------------------------+------------------------------------------------+

**AI Response Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| AI gives wrong answers    | Review and refine prompt; add examples;        |
|                           | check context length limits                    |
+---------------------------+------------------------------------------------+
| AI doesn't use tools      | Verify tool_names configuration; check tool    |
|                           | descriptions in prompt; review LLM response    |
+---------------------------+------------------------------------------------+
| Tool execution fails      | Check tool handler logs; verify target service |
|                           | (call-manager, etc.) is available              |
+---------------------------+------------------------------------------------+

**Connection Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| AI session won't start    | Check AI Manager connectivity; verify Pipecat  |
|                           | is running; check database connection          |
+---------------------------+------------------------------------------------+
| Session drops unexpectedly| Check timeout settings; review AI Manager logs |
|                           | for errors; verify WebSocket stability         |
+---------------------------+------------------------------------------------+


AI Prompt History
=================

The prompt history tracks the ``init_prompt`` values that have been set on an AI
configuration over time. A new history entry is created automatically whenever
``init_prompt`` changes to a new non-empty value via ``POST /ais``, ``PUT /ais/{id}``
or an accepted prompt proposal. Clearing the prompt creates no entry. History entries
are read-only; to restore a previous prompt, read the desired entry and submit it via
``PUT /ais/{id}``.

List prompt history
-------------------

``GET https://api.voipbin.net/v1.0/ais/{ai_id}/prompt_histories``

Returns a list of ``AIPromptHistory`` objects for the specified AI, newest first.

**Query parameters**

* ``page_size`` (integer, optional): Maximum number of entries to return per page.
* ``page_token`` (string, optional): Pagination token returned in a previous response.

Get a single prompt history entry
----------------------------------

``GET https://api.voipbin.net/v1.0/ais/{ai_id}/prompt_histories/{history_id}``

Returns a single ``AIPromptHistory`` object.

For the full struct definition, see :ref:`AIPromptHistory <ai-struct-aiprompthistory>`.

AI Participants
===============

Participants are the AIs that took part in an AI call session. A session with a
single AI has one participant. A team session gets one more each time the
conversation moves to a member whose AI has not taken part yet. Callers and
agents are not participants. Use these endpoints to see which AIs handled a
given session or to list all sessions a particular AI took part in.

List participants for an AI call
---------------------------------

``GET https://api.voipbin.net/v1.0/aicalls/{aicall_id}/participants``

Returns a list of participant objects for the specified AI call.

**Query parameters**

* ``page_size`` (integer, optional): Maximum number of entries to return per page.
* ``page_token`` (string, optional): Pagination token returned in a previous response.

List participants for an AI agent
-----------------------------------

``GET https://api.voipbin.net/v1.0/ais/{ai_id}/participants``

Returns a list of participant objects across all AI call sessions associated
with the specified AI agent.

**Query parameters**

* ``page_size`` (integer, optional): Maximum number of entries to return per page.
* ``page_token`` (string, optional): Pagination token returned in a previous response.

Terminate AI Call
=================

Use this endpoint to forcefully end an in-progress AI call session. Once
terminated, the session status transitions to ``terminated`` and no further
AI interactions occur on the associated call leg.

A session created with ``POST /aicalls`` or ``POST /service_agents/aicalls`` has
its own activeflow. When the session ends, that activeflow changes to status
``ended``. A session started by a flow (``ai_talk``, ``ai_task``) is different:
its activeflow is the flow itself and is not ended by the end of the session.

Terminate a session
-------------------

``POST https://api.voipbin.net/v1.0/aicalls/{id}/terminate``

Terminates an in-progress AI call session immediately.

**Path parameters**

* ``id`` (UUID, required): The UUID of the AI call session to terminate.

**Response** — 200 OK

Returns the terminated AI call object.

.. code::

    {
        "id": "<uuid>",
        "customer_id": "<uuid>",
        ...
    }

For the full struct definition, see :ref:`AIcall <aicall-struct-aicall>`.

Delete a session
----------------

``DELETE https://api.voipbin.net/v1.0/aicalls/{id}``

Deletes the AI call session.

* A running session created with ``POST /aicalls`` or
  ``POST /service_agents/aicalls`` is terminated first: you receive the
  ``aicall_status_terminated`` event, its activeflow changes to ``ended``, and
  the automatic audit runs if it was enabled on the AI when the session was
  created. In rare cases the termination takes longer than the request, and the
  returned status is not yet ``terminated``.
* A session started by a flow is only deleted. The call and the flow go on.

**Path parameters**

* ``id`` (UUID, required): The UUID of the AI call session to delete.

**Response** — 200 OK

Returns the deleted AI call object.

AI Audit
========

The AI Audit feature evaluates how well the AI assistant performed during a
completed call session. Triggering an audit sends the call transcript and the
prompt snapshot used during the call to an LLM-based evaluator, which returns
a numeric score and structured feedback. Use audits to monitor AI quality over
time and identify calls that need attention.

Audit evaluation is asynchronous. After triggering, poll the audit record
until ``status`` changes from ``progressing`` to ``completed`` or ``failed``.

Automatic auditing
------------------

To audit every finished AICall automatically without calling ``POST /aiaudits``
manually, set ``auto_aicall_audit_enabled: true`` on the AI configuration. When
this flag is enabled, the platform triggers an audit immediately after each
AICall that used the AI finishes — whether the call was a normal voice session
or a team call. Audits created this way behave identically to manually triggered
ones and appear in the same ``GET /aiaudits`` list.

.. note:: **AI Implementation Hint**

   ``auto_aicall_audit_enabled`` is an opt-in field that defaults to ``false``.
   Enable it on AI configurations where you want continuous quality monitoring.
   If you only need to audit specific calls, leave it ``false`` and use
   ``POST /aiaudits`` on demand.

Trigger an audit
----------------

``POST https://api.voipbin.net/v1.0/aiaudits``

Requests the creation of one or more audit records for a completed AI call.

**Request body**

.. code::

    {
        "aicall_id": "<UUID of the AI call to audit>",
        "language": "<BCP47 language code, e.g. en-US>"
    }

* ``aicall_id`` (UUID, required): The call session to evaluate. Must belong to the authenticated customer.
* ``language`` (string, optional): Language for the evaluator. Defaults to the STT language of the AI call, or ``en-US`` when that is not set.

**Response** — 202 Accepted

.. code::

    {
        "result": [ <AIAudit object>, ... ]
    }

List audits
-----------

``GET https://api.voipbin.net/v1.0/aiaudits``

Returns a paginated list of audit records owned by the authenticated customer.

**Query parameters**

* ``page_size`` (integer, optional): Maximum number of entries to return per page (1–100, default 100).
* ``page_token`` (string, optional): Pagination token returned in a previous response.
* ``aicall_id`` (UUID, optional): Filter by AI call session.
* ``ai_id`` (UUID, optional): Filter by AI configuration.

Get a single audit
------------------

``GET https://api.voipbin.net/v1.0/aiaudits/{id}``

Returns the audit record for the given ID.

Delete an audit
---------------

``DELETE https://api.voipbin.net/v1.0/aiaudits/{id}``

Soft-deletes the audit record. The record is retained but marked as deleted and excluded from future list responses.

See :ref:`AI Audit Structure <ai-struct-aiaudit>` for the full field reference.

AI Prompt Improvement Proposals
===============================

VoIPBin can analyze 1 to 20 completed AI audits for a single AI and generate
an improved system prompt that addresses the failure patterns the audits
surfaced. The improved prompt is produced by an LLM and returned for
human review; nothing is applied to the live AI until you explicitly accept
the proposal.

Proposal generation is asynchronous. After triggering, poll the proposal
record until ``status`` changes from ``progressing`` to ``completed`` (or
``failed``), then either ``accept`` to apply the new prompt or ``reject`` to
dismiss it.

Workflow
--------

1. Run audits via the AI Audit API on completed AI calls.
2. ``POST https://api.voipbin.net/v1.0/aipromptproposals`` with the target
   AI's id and a list of audit ids. VoIPBin returns ``202 Accepted`` and a
   proposal record in ``progressing`` status; generation runs asynchronously.
3. Poll ``GET https://api.voipbin.net/v1.0/aipromptproposals/{id}`` until
   ``status`` is ``completed``. The record now contains ``original_prompt``,
   ``proposed_prompt``, and a ``rationale``. Render the diff client-side from
   ``original_prompt`` vs. ``proposed_prompt``.
4. To apply: ``POST https://api.voipbin.net/v1.0/aipromptproposals/{id}/accept``.
   VoIPBin writes a new ``AIPromptHistory`` row and updates the AI's
   ``init_prompt`` in a single transaction. The proposal status becomes
   ``accepted``.
5. To dismiss: ``POST https://api.voipbin.net/v1.0/aipromptproposals/{id}/reject``
   (status becomes ``rejected``) or ``DELETE`` the proposal (soft-deletes).

Create a proposal
-----------------

``POST https://api.voipbin.net/v1.0/aipromptproposals``

Submits a set of completed audits and asks VoIPBin to generate an improved
``init_prompt`` for the target AI.

**Request body**

.. code::

    {
        "ai_id": "<UUID of the AI to improve>",
        "audit_ids": ["<UUID>", "<UUID>", "..."],
        "language": "<BCP47 language code, e.g. en-US>"
    }

* ``ai_id`` (UUID, required): The AI configuration whose ``init_prompt``
  should be improved. Must belong to the authenticated customer.
* ``audit_ids`` (array of UUIDs, required): Between 1 and 20 audit records to
  use as evidence. All audits must have status ``completed``, and must be for
  the target AI AND for the AI's current prompt version.
* ``language`` (string, optional): Language for the proposed prompt and the
  rationale. There is no default language. Set it to get a specific language.

**Response** — 202 Accepted

Returns the proposal record in ``progressing`` status. ``proposed_prompt``
and ``rationale`` are empty until generation completes.

List proposals
--------------

``GET https://api.voipbin.net/v1.0/aipromptproposals``

Returns a paginated list of proposal records owned by the authenticated
customer.

**Query parameters**

* ``page_size`` (integer, optional): Maximum number of entries to return per
  page (1–100, default 100).
* ``page_token`` (string, optional): Pagination token returned in a previous
  response.
* ``ai_id`` (UUID, optional): Filter by AI configuration.
* ``status`` (string, optional): Filter by proposal status (``progressing``,
  ``completed``, ``failed``, ``accepted``, ``rejected`` or ``expired``).

Get a single proposal
---------------------

``GET https://api.voipbin.net/v1.0/aipromptproposals/{id}``

Returns the proposal record for the given ID. Use this endpoint to poll for
generation completion.

Accept a proposal
-----------------

``POST https://api.voipbin.net/v1.0/aipromptproposals/{id}/accept``

Applies ``proposed_prompt`` to the AI's ``init_prompt`` in a single
transaction. A new ``AIPromptHistory`` row is created and its id is written
back to the proposal as ``applied_prompt_history_id``. The proposal status
becomes ``accepted``.

Reject a proposal
-----------------

``POST https://api.voipbin.net/v1.0/aipromptproposals/{id}/reject``

Marks the proposal as ``rejected`` without modifying the AI. Use this to
record an explicit decision to dismiss the suggestion.

Delete a proposal
-----------------

``DELETE https://api.voipbin.net/v1.0/aipromptproposals/{id}``

Soft-deletes the proposal record. The record is retained but marked as
deleted and excluded from future list responses.

Constraints
-----------

* All selected audits MUST be ``completed``, for the target AI AND for the AI's
  current prompt version. Otherwise ``POST /v1.0/aipromptproposals`` returns
  ``400`` with reason ``INVALID_ARGUMENT``. The response does not name the
  audits, so compare the ``prompt_history_id`` of each audit with the
  ``current_prompt_history_id`` of the AI.
* If the AI's ``init_prompt`` is updated between create and accept, the
  proposal becomes ``expired`` and accept returns ``409`` with reason
  ``STATE_INVALID``.
* If any source audit is deleted between create and accept, the proposal also
  becomes ``expired`` and accept returns ``409`` with reason ``STATE_INVALID``.
* Up to 20 audits per proposal.
* Up to 3 ``progressing`` proposals per customer at once. Exceeding returns
  ``429``.

See :ref:`AI Prompt Proposal Structure <ai-struct-aipromptproposal>` for the
full field reference, and :ref:`ai-tutorial-prompt-proposal` for an
end-to-end walkthrough.

Related Documentation
=====================

- :ref:`AI Structure <ai-struct-ai>` - AI configuration options
- :ref:`AI Audit Structure <ai-struct-aiaudit>` - AI audit struct fields
- :ref:`AI Prompt History Structure <ai-struct-aiprompthistory>` - Prompt history struct fields
- :ref:`AI Prompt Proposal Structure <ai-struct-aipromptproposal>` - AI prompt improvement proposal struct fields
- :ref:`Tool Functions <ai-struct-tool>` - Available tool documentation
- :ref:`Transcribe Overview <transcribe-overview>` - Speech-to-text languages
- :ref:`Flow Actions <flow-struct-action>` - ai_talk action configuration
- :ref:`Variable Overview <variable-overview>` - Using variables with AI
