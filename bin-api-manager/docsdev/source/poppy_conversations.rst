.. _poppy-conversations:

Conversations
=============

.. note:: **AI Context**

   * **Complexity:** Medium -- six public routes, a signed header on every request, and long polling for replies.
   * **Cost:** No charge for the conversation routes themselves. The Flows that answer may use billable services.
   * **Async:** A message is accepted at once and answered by a Flow. Replies are read from the events route, with an optional ``wait``.

A personal agent talks to a company through the conversation routes of the issuer of a Poppy. The routes are public and need no VoIPBin token; every request carries a ``Poppy-Session`` header that the agent signs, and a ``Poppy-Version`` header.

Routes
------
All routes are below ``https://<api host>/poppies/{slug}/conversations``.

.. list-table::
   :header-rows: 1
   :widths: 10 45 45

   * - Method
     - Path
     - Answer
   * - POST
     - ``/poppies/{slug}/conversations``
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

Reading events
--------------
``GET .../events`` answers ``200`` with ``conversation_id``, ``events``, ``cursor``, ``has_more``, ``working``, ``handoff``, ``responder`` and ``closed``. The ``cursor`` query starts the read after a returned cursor. The ``wait`` query is a whole number of seconds; the request is held up to that long (at most 25 seconds) until the company has answered. A process holds at most 256 requests that wait at the same time; a request over that limit is answered at once, as if ``wait`` were 0. A ``POST`` accepts the same ``wait`` and ``cursor`` queries and then answers with the same body as a read. A request for ``text/event-stream`` is answered with JSON as well. If the read that follows an accepted ``POST`` fails, the answer is the plain accepted body without ``events``.

Repeated requests
-----------------
A request that is sent again with the same ``id`` must have the same method, path and body; the body is compared as JSON, so the order of members and white space do not matter, but a number written ``1`` and a number written ``1.0`` differ.

Which Flow answers
------------------
The first message of a conversation, which is sent with the request that starts it, runs the Session Flow of the Poppy when it has one, and the Message Flow otherwise. Every later message runs the Message Flow. So a Session Flow handles the first message of the conversation, one turn per conversation, and the Message Flow runs from the second message on. A Poppy without the Flow that a message needs still accepts the message; nothing answers it.

Direct conversations
--------------------
A request without a ``message`` that names a ``parent_conversation_id`` is a Direct conversation start without a user request: the parent is checked, and the request is answered with ``invalid_request`` because no ``user_requested`` event exists.

Requests for a person
---------------------
``handoff`` is accepted unless one of the errors below applies (for example ``conversation_closed``). When no person is available the conversation returns to ``handoff`` ``none`` and a message tells the agent why.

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
     - The conversation does not exist or belongs to someone else.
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
     - An access token was sent. The conversation routes accept none.

A request over the limit is answered with ``429`` and a ``Retry-After`` header. The ``429`` and ``503`` answers carry the API error envelope (``{"error": {"status": ..., "reason": ..., "message": ...}}``) and not the one-string ``error`` form of the table. A busy lookup of an agent is answered with ``503`` and ``Retry-After``. The limit is per client IP address, 30 requests per second with a burst of 60 by default, apart from the issuer routes.

.. note:: **AI Implementation Hint**

   Send ``Poppy-Version: 1.0`` and a fresh ``Poppy-Session`` with every request, with ``htu`` set to the URL you call, without the query. Pass ``wait`` on the ``POST`` to get the reply in the same request.
