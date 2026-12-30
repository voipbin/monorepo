.. _team-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Medium
   * **Cost:** No charge for the AI session. The call itself is charged like any other call: a virtual number call uses 1 token per minute. On a self-hosted installation, your LLM, TTS and STT providers charge you for their usage.
   * **Async:** Yes. Team conversations run asynchronously during calls. Monitor via ``GET https://api.voipbin.net/v1.0/calls/{id}`` or WebSocket events.

A **Team** models a multi-agent conversation as a directed graph. Each node in the graph is a **Member** backed by a reusable :ref:`AI configuration <ai-struct-ai>`. Directed edges between members are **Transitions** — LLM tool-functions that, when invoked by the currently active AI, hand the conversation to the next member.

.. note:: **AI Implementation Hint**

   A Team is a configuration resource, not a runtime entity. You create a Team via ``POST https://api.voipbin.net/v1.0/teams``, then reference it in a flow action (e.g., ``ai_talk`` or ``ai_task`` with ``assistance_type: "team"`` and ``assistance_id: <team_id>``) to activate it during a call. The Team itself does not start conversations — it defines the graph that the flow engine traverses.

How it works
============

Architecture
------------

::

    +-----------------------------------------------------------------------+
    |                     Team Conversation Architecture                    |
    +-----------------------------------------------------------------------+

    1. TEAM DEFINITION (design-time)

       +---------------------+
       |       Team          |
       | start_member_id: A  |
       +----------+----------+
                  |
       +----------v----------+       +---------------------+
       |   Member A           |       |   Member B           |
       |   "Receptionist"     |------>|   "Billing Agent"    |
       |   ai_id: <uuid-A>   | xfer  |   ai_id: <uuid-B>   |
       +-----------+----------+ _to_  +---------------------+
                   |            billing
                   |
                   |  xfer_to_support
                   v
       +---------------------+
       |   Member C           |
       |   "Support Agent"    |
       |   ai_id: <uuid-C>   |
       +---------------------+

    2. RUNTIME (during a call)

       Caller  ──>  Member A (Receptionist)
                       │
                       │ LLM invokes "xfer_to_billing"
                       v
                    Member B (Billing Agent)
                       │
                       │ LLM invokes "xfer_to_support"  (if defined)
                       v
                    Member C (Support Agent)

Graph Model
-----------
A Team is a directed graph where:

* **Nodes** are Members. Each member wraps an existing :ref:`AI configuration <ai-struct-ai>` (``ai_id``), inheriting its LLM, TTS, STT, prompt, and tools. The AI must belong to the same customer as the team.
* **Edges** are Transitions. Each transition is an LLM tool-function (``function_name``) with a human-readable ``description`` the LLM uses to decide when to invoke it. When triggered, the conversation switches to ``next_member_id``.
* **Entry point** is the ``start_member_id`` on the Team. The conversation begins with this member when the flow action activates the team.

::

    +-----------------------------------------------------------------------+
    |                          Graph Model                                  |
    +-----------------------------------------------------------------------+

    Members (nodes)              Transitions (edges)
    +-----------+                +------------------------------+
    | id        |---<defines>---→| function_name                |
    | name      |                | description                  |
    | ai_id     |                | next_member_id → Member.id   |
    +-----------+                +------------------------------+

Conversation Flow
-----------------
When a flow action references a Team:

1. The system starts the conversation with the member identified by ``start_member_id``.
2. The active member's AI configuration (prompt, LLM, TTS, STT, tools) drives the conversation.
3. Transitions are injected into the LLM as additional tool-functions. The LLM's ``description`` field tells the model when to trigger each transition.
4. When the LLM invokes a transition's ``function_name``, the system seamlessly switches to ``next_member_id``. The new member's AI configuration takes over.
5. This repeats until the call ends, the flow stops, or no further transitions are available.

.. note:: **AI Implementation Hint**

   Transition descriptions act as instructions to the LLM. Write them as clear conditions: ``"Transfer to billing when the caller asks about invoices, payments, or account charges."`` Vague descriptions (``"Transfer to billing"`` without context) may cause the LLM to trigger transitions unexpectedly.

Runtime Behavior
================

When a team is activated during a call, the system handles member switching automatically:

**Service switching:**

Each member carries its own LLM, TTS, and STT configuration (inherited from its ``ai_id``). When a transition fires, the system switches all three services to the new member's configuration. The caller hears the new member's TTS voice immediately after the transition.

**Tool availability:**

Each member's AI tools (defined via ``tool_names`` on the AI configuration) are available only while that member is active. When a transition fires, the new member's tools replace the previous member's tools. Transition functions themselves are always available alongside the member's regular tools.

**STT language:**

The speech-to-text language is shared across all members in a team. It is the ``stt_language`` of the start member's AI, and the ``stt_language`` of the other members is not used. If it is empty, English is used.

**Graceful fallback:**

If a member does not have a TTS or STT service configured (e.g., ``tts_type`` is empty on its AI), the system keeps the previous member's TTS or STT service active. This prevents silence or deafness during the conversation. The start member has no previous member, and the default providers of a single AI are not applied to team members. Always set ``tts_type`` and ``stt_type`` on the start member's AI.

.. note:: **AI Implementation Hint**

   For the best caller experience, configure consistent STT types across all members in a team. While the system gracefully falls back to the previous member's service, mixing STT providers mid-conversation may cause subtle differences in transcription behavior.

Use Cases
=========

* **Customer service routing** — A receptionist AI qualifies intent and routes to specialized agents (billing, support, sales).
* **Multi-step onboarding** — A greeting agent collects basic info, then hands off to a verification agent, then to an account setup agent.
* **Escalation chains** — A first-line support AI attempts resolution, then escalates to a senior agent if needed.
* **Survey + follow-up** — A survey agent collects responses, then transitions to a follow-up agent for scheduling or issue resolution.

Troubleshooting
===============

* **Team conversation does not start:**
    * **Cause:** The AI of a member cannot be used in a voice call. One such member, even if it is not the start member, stops the whole team. For example, its ``tts_type`` is not ``cartesia``, ``elevenlabs`` or ``google``, its ``stt_type`` is not ``deepgram`` or ``google``, or its ``engine_model`` is not available.
    * **Fix:** Get the ``ai_id`` of every member with ``GET https://api.voipbin.net/v1.0/teams/{id}`` and check each AI with ``GET https://api.voipbin.net/v1.0/ais/{id}``.

* **LLM never triggers a transition:**
    * **Cause:** The transition ``description`` is too vague for the LLM to decide when to invoke it.
    * **Fix:** Write clear, conditional descriptions: ``"Transfer to billing when the caller asks about invoices, payments, or account charges."`` Avoid generic descriptions like ``"Transfer to billing"``.

* **Caller hears silence after a transition:**
    * **Cause:** Neither the target member's AI nor any earlier member's AI has a TTS service configured (``tts_type`` is empty). If an earlier member has one, the system keeps using it.
    * **Fix:** Set ``tts_type`` on the start member's AI, and on the AI of each member that needs its own voice.

* **404 when creating a team with an ``ai_id``:**
    * **Cause:** The AI configuration UUID does not exist.
    * **Fix:** Verify the ``ai_id`` was obtained from a recent ``GET https://api.voipbin.net/v1.0/ais`` list call with your authentication token.


Related Documentation
=====================

- :ref:`AI Configuration <ai-struct-ai>` — AI resource referenced by each member
- :ref:`AI Overview <ai-overview>` — How AI voice conversations work
- :ref:`Tool Functions <ai-struct-tool>` — Tools available to each member's AI
- :ref:`Flow Actions <flow-struct-action>` — How to reference a team in a flow
