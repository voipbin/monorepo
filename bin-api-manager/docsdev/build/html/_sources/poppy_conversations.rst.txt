.. _poppy-conversations:

Conversations
=============

.. note:: **AI Context**

   * **Complexity:** Medium -- six public routes, a signed header on every request, and long polling for replies.
   * **Cost:** No charge for the conversation routes themselves. The Flows that answer may use billable services.
   * **Async:** A message is accepted at once and answered by a Flow, or by a person who joined. Replies are read from the events route, with an optional ``wait``.

A personal agent talks to a company through the conversation routes of the issuer of a Poppy. The routes are public and need no VoIPBin token; every request carries a ``Poppy-Session`` header that the agent signs, and a ``Poppy-Version`` header.

Routes
------
All routes are below ``https://poppy.voipbin.net/poppies/{id}/conversations``, where ``{id}`` is the ``id`` of the Poppy. A deployment you host yourself serves them on its API host unless a separate Poppy address is configured.

.. list-table::
   :header-rows: 1
   :widths: 10 45 45

   * - Method
     - Path
     - Answer
   * - POST
     - ``/poppies/{id}/conversations``
     - ``201`` with ``{"conversation_id": ...}``. Starts a conversation with its first message.
   * - POST
     - ``.../{conversation_id}/messages``
     - ``202`` with ``{"conversation_id": ...}``. Adds a message.
   * - GET
     - ``.../{conversation_id}/events``
     - ``200``. Reads the events of the conversation from ``cursor``.
   * - POST
     - ``.../{conversation_id}/handoff``
     - ``202``. Asks for a person to join.
   * - POST
     - ``.../{conversation_id}/handoff/cancel``
     - ``202``. Withdraws the request for a person.
   * - POST
     - ``.../{conversation_id}/close``
     - ``202``. Closes the conversation.

A body over 128 KiB, a body that is not a JSON object and a ``wait`` that is not made of the digits 0 to 9 only are answered with ``invalid_request``. Every ``POST`` body is a JSON object with an ``id`` chosen by the agent (1 to 256 characters of ``A-Z a-z 0-9 _ -``). Sending the same request again with the same ``id`` returns the first answer; the same ``id`` with a different request is answered with ``request_id_conflict``. A message is the ``message`` object of the body, with ``text``, ``data``, ``context`` or ``extensions`` and an ``author`` whose ``type`` is ``agent`` if the agent wrote the message and ``human`` if the user did. A type that is not known is read as ``agent``.

.. _poppy-conversations-sign-in:

Signing in
----------
A request can carry the access token of a sign-in in ``Authorization: Bearer <token>``. A request without it is signed out, also when an earlier request of the conversation was signed in. The ``ath`` claim of the ``Poppy-Session`` has to match the token.

The token is checked on every request: its signature, issuer, audience and expiry, its ``client_id``, which has to be the agent of the ``Poppy-Session`` (else ``400 invalid_session``), and its sign-in, which has to be neither revoked nor ended. A token that fails is answered with ``401 invalid_token``; a ``DPoP`` credential is answered the same way. When the check can not be done the answer is ``503`` with ``Retry-After``.

A revoked sign-in is refused by the next request at once. A request that is waiting for events ends within its ``wait`` (at most 25 seconds). An open stream checks the sign-in every 30 seconds and ends when the sign-in no longer holds, and it ends when the access token expires.

The account of a sign-in is the phone number or the email address the user signed in with; a phone account and an email account are never the same account. The first signed in request on a conversation, other than a repeat of an earlier request id, makes the conversation and its Direct conversations use that account, and from then on:

.. list-table::
   :header-rows: 1
   :widths: 40 60

   * - Request
     - Answer
   * - Signed out
     - ``401`` with ``WWW-Authenticate: Bearer realm="<issuer>", scope="<scopes>"``, without an ``error`` and without a body. The ``scope`` parameter is left out when the Poppy no longer offers any of the scopes. Sign the user in and send the request again.
   * - The same account
     - Continues.
   * - Another account
     - ``404 conversation_not_found``.

Scopes
^^^^^^
The scopes of a sign-in are the ``sign_in_scopes`` of the Poppy and ``voipbin:history``, which lets the company read the previous conversations of the user with this Poppy.

Authorization events
^^^^^^^^^^^^^^^^^^^^
When the company needs a sign-in, the conversation gets an event of the type ``authorization`` with ``error`` ``insufficient_scope`` and the space separated ``scope`` names. The event is not a reply: ``working`` stays ``true`` until the company sends a message or the request times out.

A Flow records the event with the :ref:`poppy_authorization_request <flow-struct-action-poppy_authorization_request>` action, and reads the sign-in of a message from the :ref:`Poppy variables <variable-poppy>`.

Reading events
--------------
``GET .../events`` answers ``200`` with ``conversation_id``, ``events``, ``cursor``, ``has_more``, ``working``, ``handoff``, ``responder`` and ``closed``. The ``cursor`` query starts the read after a returned cursor. The ``wait`` query is a whole number of seconds; the request is held up to that long (at most 25 seconds) until the company has answered. A process holds at most 256 requests that wait at the same time; a request over that limit is answered at once, as if ``wait`` were 0. A ``POST`` accepts the same ``wait`` and ``cursor`` queries and then answers with the same body as a read. If the read that follows an accepted ``POST`` fails, the answer is the plain accepted body without ``events``.

Streaming events
----------------
A ``GET .../events`` whose ``Accept`` header names ``text/event-stream`` is answered with server-sent events. The ``Poppy-Session`` and ``Poppy-Version`` headers, the ``cursor`` query and every error are the same as for a JSON read; an error is answered before the stream starts, with the same status and body. ``wait`` has no effect on a stream.

Each event of the conversation is one server-sent event whose ``id`` is the event ID and whose ``data`` is the event as the JSON read returns it. The ``working`` state is sent as a ``working`` event without an ``id``, when the stream starts and each time it changes. A stream that starts on a conversation with many earlier events sends a ``false`` value after those events. A line that starts with ``:`` is a comment that keeps an idle connection open (every 15 seconds); ignore it.

.. code::

   event: working
   data: {"working":true}

   id: evt_0f6c0d5b2a9e4f2b8a53c1d27e90b4aa
   data: {"id":"evt_0f6c0d5b2a9e4f2b8a53c1d27e90b4aa","type":"message","created_at":"2026-12-22T09:30:00.000000001Z","message":{"id":"msg_51f0b7a3c2d84e6a9b1f0c7d2e3a4b5c","role":"company","author":{"type":"agent"},"text":"Your order has shipped."}}

   event: working
   data: {"working":false}

VoIPBin closes a stream after 5 minutes, when the delegation of the Session expires, after the events of a closed conversation were sent, when a read fails, and when the server restarts. A stream ends without an error event; reconnect to continue.

**Reconnecting.** Connect again with the ``Last-Event-ID`` header set to the ``id`` of the last event you handled, and a fresh ``Poppy-Session``. ``Last-Event-ID`` replaces the ``cursor`` query when both are present, and the stream continues with the next event, so none is missed. The header is read only on a request for a stream. A value over 256 bytes, or a repeated header, is answered with ``invalid_cursor``.

**Limits.** A server process holds at most 4 streams of one conversation, 64 streams of one ``client_id`` and 256 streams in total. A request over a limit is answered with the JSON read instead of a stream (including its ``wait``), as the protocol allows, so check the ``Content-Type`` of the answer. The rate limit of the conversation routes counts a stream once, when it starts.

``text-delta`` events are not sent: a reply arrives as one complete ``message`` event. ``POST`` requests are always answered with JSON.

.. note:: **AI Implementation Hint**

   Keep the ``id`` of the last event you processed and send it as ``Last-Event-ID`` on every reconnect. Skip event names and event types you do not recognize. Use a client that lets you set request headers, and reconnect with a new ``Poppy-Session`` each time. A browser ``EventSource`` cannot set the header.

Repeated requests
-----------------
A request that is sent again with the same ``id`` must have the same method, path and body; the body is compared as JSON, so the order of members and white space do not matter, but a number written ``1`` and a number written ``1.0`` differ.

Which Flow answers
------------------
The first message of a conversation, which is sent with the request that starts it, runs the Session Flow of the Poppy when it has one, and the Message Flow otherwise. Every later message that has text, data or extensions runs the Message Flow, except while a person answers (see :ref:`Requests for a person <poppy-conversations-handoff>`). A later message that carries only context is recorded and runs no Flow. The first message needs text, data or extensions; with only context it is refused with ``invalid_request``. So a Session Flow handles the first message of the conversation, one turn per conversation, and the Message Flow runs from the second message on. A Poppy without the Flow that a message needs still accepts the message; nothing answers it.

Direct conversations
--------------------
A request without a ``message`` that names a ``parent_conversation_id`` is a Direct conversation start without a user request: the parent is checked, and the request is answered with ``invalid_request`` because no ``user_requested`` event exists.

.. _poppy-conversations-handoff:

Requests for a person
---------------------
``handoff`` is accepted unless one of the errors below applies (for example ``conversation_closed``). The conversation then has ``handoff`` ``pending`` and ``responder`` ``agent``, and the Flows keep answering. A request made while one is pending, or while a person answers, changes nothing. ``handoff/cancel`` withdraws a pending request.

The company learns of the request from the ``conversation_handoff_updated`` event (:ref:`webhook <webhook-struct-webhook-conversation_handoff_updated>`), which is also sent to the websocket topics of the customer. A person joins when the conversation is given to an agent of the customer:

* an admin or manager, or a request with an access key, sets ``owner_id`` of the conversation (``PUT /conversations/{id}``);
* an admin or manager of the customer who sends a message to a conversation with a pending request joins it. An agent without that permission can send to a conversation only after it is given to them.

The conversation then has ``handoff`` ``none`` and ``responder`` ``human``. The Flows are not run for later messages of the user; a Flow that is already running can still send its messages. When the agent is removed from the conversation, ``responder`` returns to ``agent`` and the Flows answer again. A closed conversation can be released but not given to another agent. A Direct conversation is answered by the Flows, whoever owns its parent conversation.

If nobody joins within five minutes, the conversation returns to ``handoff`` ``none`` and a message tells the agent that no person is available.

A message of the company has ``author.type`` ``human`` when an agent of the customer sends it, and ``agent`` when a Flow, an AI, an access key or a delegate token sends it. The text of a message of the company is required, and attachments are not delivered.

.. note:: **AI Implementation Hint**

   To build a help desk, subscribe to ``conversation_handoff_updated``, and on ``reason`` ``requested`` set ``owner_id`` of the conversation within five minutes.

The Poppy-Session header
------------------------
The header holds a signed token (``ES256``) that the agent's delegation key vouches for. VoIPBin checks, for every request:

* the token, its delegation and their signatures against the keys the agent publishes (the agent's ``client_id`` is the ``https`` URL of its client metadata, on the default port 443, which names the ``jwks_uri`` on the same host);
* ``aud`` is the issuer of the Poppy, character for character, ``htm`` and ``htu`` are the method and the URL of the request without the query and the fragment (``wait`` and ``cursor`` are not signed), ``iat`` is within a minute in the past and half a minute ahead;
* the delegation lasts at most 24 hours;
* the ``client_id`` is not one the company has blocked.

A request that fails is answered with ``400`` and ``{"error": "invalid_session"}``. A ``Poppy-Version`` that is missing, not written as ``major.minor`` or of another major version is answered with ``version_unsupported``. A Poppy that is not served is answered with ``404`` and ``RESOURCE_NOT_FOUND`` before any header is read. The agent's keys are cached for ten minutes.

Errors
------
An error is ``{"error": "<code>"}`` with an optional ``error_description``.

.. list-table::
   :header-rows: 1
   :widths: 30 10 60

   * - Code
     - Status
     - Meaning
   * - ``invalid_session``
     - 400
     - The ``Poppy-Session`` header is missing, malformed or does not verify.
   * - ``version_unsupported``
     - 400
     - ``Poppy-Version`` is missing or not supported.
   * - ``invalid_request``
     - 400
     - The body, an id or a query value is malformed.
   * - ``invalid_cursor``
     - 400
     - The ``cursor`` is not a cursor of the conversation, or is longer than 256 bytes.
   * - ``conversation_not_found``
     - 404
     - The conversation does not exist, belongs to someone else or uses another account.
   * - ``conversation_closed``
     - 409
     - The conversation is closed.
   * - ``direct_conversation_open``
     - 409
     - A Direct conversation is open; ``conversation_id`` names it.
   * - ``request_id_conflict``
     - 409
     - The request ``id`` was used by a different request.
   * - ``invalid_token``
     - 401
     - The access token is not valid: see :ref:`Signing in <poppy-conversations-sign-in>`.

A request over the limit is answered with ``429`` and a ``Retry-After`` header. The ``429`` and ``503`` answers carry the API error envelope (``{"error": {"status": ..., "reason": ..., "message": ...}}``) and not the one-string ``error`` form of the table. A busy lookup of an agent is answered with ``503`` and ``Retry-After``. The limit is per client IP address, 30 requests per second with a burst of 60 by default, apart from the issuer routes.

.. note:: **AI Implementation Hint**

   Send ``Poppy-Version: 1.0`` and a fresh ``Poppy-Session`` with every request, with ``htu`` set to the URL you call, without the query. Pass ``wait`` on the ``POST`` to get the reply in the same request.
