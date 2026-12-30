.. _webchat-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Medium -- three resources (Widget, Session, Message) with two distinct auth models: an access key or an agent token for admin CRUD, and a widget-scoped direct-token JWT for the anonymous visitor flow.
   * **Cost:** No direct charge for webchat operations.
   * **Async:** Session creation and message send are synchronous; the Flows triggered by Session creation and by each inbound message run asynchronously. Subscribe to the WebSocket (``GET /ws``) to receive real-time outbound messages.

VoIPBin's webchat feature lets you embed a live chat widget on your website. Anonymous website visitors can start a conversation without creating an account; opening a session and sending a message each trigger the Flow you configured for them, which can route the conversation to an AI assistant. An agent can take over a conversation that is assigned to the agent.

Domain model
------------
Three resources work together:

* **Widget** -- a customer's chat widget configuration (name, the Flow to trigger, appearance theme). Created and managed via the admin endpoints with an access key, or with the token of an agent that has Customer Admin or Customer Manager permission. Also issues a **direct hash**, used to authenticate anonymous visitors.
* **Session** -- a single visitor's continuity token for one browsing session. ``Session.id`` is the value your frontend uses to send/receive messages for that visitor.
* **Message** -- an individual chat message, either ``inbound`` (from the visitor) or ``outbound`` (from your Flow, an AI, or a human agent).

Visitor authentication flow
----------------------------
The visitor-facing flow never uses a customer JWT. Instead:

::

    +------------------------------------------------------------------+
    |                     Visitor Authentication Flow                   |
    +------------------------------------------------------------------+

    1. Widget embed script          2. POST /auth/boot          3. Widget-scoped JWT
    +-------------------+           +-----------------+          +------------------+
    | direct_hash        |--------->| Exchange hash   |--------->| Direct-scope JWT |
    | baked into script   |          | for a JWT       |          | (allowed:        |
    +-------------------+           +-----------------+          |  webchat_session)|
                                                                   +--------+---------+
                                                                            |
                                                                            v
                                                                  +------------------+
                                                                  | POST /webchat_    |
                                                                  | sessions           |
                                                                  | (creates Session)  |
                                                                  +------------------+

1. The widget embed script (delivered by your site) carries the widget's ``direct_hash``.
2. On page load, the script calls ``POST /auth/boot`` with the hash to exchange it for a short-lived, widget-scoped JWT.
3. That JWT authorizes exactly one resource type (``webchat_session``) and is scoped to the specific Widget it was issued for -- it cannot be reused to access a different widget's sessions, nor can it read the Widget's admin configuration.
4. The script then calls ``POST /webchat_sessions`` with the JWT to create a Session. If the widget has ``session_flow_id`` configured, that Flow fires as part of Session creation and can deliver a greeting with the ``conversation_send`` action; a widget with no ``session_flow_id`` sends no automatic greeting.
5. Subsequent messages are sent via ``POST /webchat_messages`` using the same JWT, referencing the created ``session_id``.

.. note:: **AI Implementation Hint**

   The direct-token JWT from ``POST /auth/boot`` is scoped to a single ``resource_id`` (the Widget) and a single allowed resource type (``webchat_session``). It cannot be used to call the admin ``GET/PUT/DELETE /webchat_widgets/{id}`` endpoints -- those require an access key, or the token of an agent with Customer Admin or Customer Manager permission.

Flow trigger
------------
Two independent Flows can be configured per Widget:

* ``Widget.session_flow_id`` -- triggered once, at Session creation (``POST /webchat_sessions``), before the visitor has sent any message. VoIPBin creates the Conversation for this Widget/Session pair up front and triggers the Flow against it; use this for routing decisions that don't depend on message content (e.g. time-of-day routing, a proactive greeting flow).
* ``Widget.message_flow_id`` (optional) -- triggered independently on every inbound message, except while the conversation is assigned to an agent, mirroring the Flow-per-message pattern used by SMS/WhatsApp. Use this when the Flow needs to react to what the visitor actually typed (e.g. an AI reply per message, or a ``webhook_send`` that tells your server to assign an agent).

Both are optional and independent; a Widget can configure either, both, or neither.

Optionally, ``Widget.run_message_flow_after_session_flow`` (default ``false``) makes the Message Flow also run once, as its own activeflow, right after the Session Flow ends when both Flows are set. That run has no visitor message (the ``voipbin.conversation_message.*`` variables are empty) and ``voipbin.activeflow.reference_activeflow_id`` holds the Session Flow's activeflow id, so a Flow can branch on it. The option replaces any ``on_complete_flow_id`` configured on the Session Flow itself, and the Message Flow also starts after a Session Flow that failed or was stopped.

Session lifecycle
------------------
A Session is ``active`` from creation until it is explicitly ended (``POST /webchat_sessions/{id}/end``). Sessions are not ended automatically: ``Widget.session_idle_timeout`` (default 1800 seconds) is stored only. Once ``ended``, a Session cannot accept new messages, and ``POST /webchat_messages`` returns ``404``. A new Session is not created for you: call ``POST /auth/boot`` again to get a new token, then ``POST /webchat_sessions``. A direct token can create only one Session.
