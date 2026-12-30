.. _webchat-struct-session:

Session
=======

.. _webchat-struct-session-session:

Session
-------
Session struct

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "widget_id": "<string>",
        "page_url": "<string>",
        "referrer": "<string>",
        "peer": {},
        "local": {},
        "status": "<string>",
        "tm_last_activity": "<string>",
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_end": "<string>"
    }

* ``id`` (UUID): The session's unique identifier, and the visitor's continuity token for this browsing session. Returned from ``POST /webchat_sessions`` or ``GET /webchat_sessions``.
* ``customer_id`` (UUID): The customer who owns the parent widget. Obtained from the ``id`` field of ``GET /customer``.
* ``widget_id`` (UUID): The widget this session belongs to. Obtained from the ``id`` field of ``GET /webchat_widgets``.
* ``page_url`` (string, optional): The URL of the page the widget was embedded on when this session was created, captured client-side from ``window.location.href`` at session-creation time. Not re-captured on subsequent navigation within the same session. Absent for sessions created via the admin/accesskey direct-create path or by pre-upgrade embed snippets.
* ``referrer`` (string, optional): The value of ``document.referrer`` captured client-side at session-creation time -- the URL of the page that linked to (or otherwise led to) the page the widget was embedded on. Same optionality and capture semantics as ``page_url``. Absent for sessions created via the admin/accesskey direct-create path or by pre-upgrade embed snippets.
* ``peer`` (:ref:`Address <common-struct-address>`): The visitor's synthetic address for this session. ``type`` is always ``web_session`` and ``target`` is this session's own ``id`` -- it identifies the visitor's side of the webchat interaction, not a network endpoint.
* ``local`` (:ref:`Address <common-struct-address>`): The widget's synthetic address for this session. ``type`` is always ``webchat`` and ``target`` is this session's ``widget_id`` -- it identifies the widget side of the interaction, not a network endpoint.
* ``status`` (enum string): The session's status. See :ref:`Status <webchat-struct-session-status>`.
* ``tm_last_activity`` (string, ISO 8601): Set when the session is created. It is not updated by later messages.
* ``tm_create`` (string, ISO 8601): Timestamp when the session was created.
* ``tm_update`` (string, ISO 8601): Timestamp of the last update to any session property.
* ``tm_end`` (string, ISO 8601): Reserved. Not set today, so it is omitted from responses. Use ``status`` to check whether the session has ended.

.. note:: **AI Implementation Hint**

   ``Session.id`` is the value your frontend must persist (e.g. in browser storage) together with the direct token from ``POST /auth/boot`` and reuse across page loads within the same visit. A direct token is bound to one session and cannot post to another one. ``Session.id`` is the sole visitor identity webchat uses; there is no separate customer-facing "visitor" or "contact" resource for anonymous webchat traffic.

.. _webchat-struct-session-status:

Status
------
Defines the session's lifecycle state.

============= ================
Type          Description
============= ================
active        The session is live; ``POST /webchat_messages`` is accepted.
ended         The session was ended via ``POST /webchat_sessions/{id}/end``. ``POST /webchat_messages`` is rejected with ``404``; a new session must be created to continue the conversation.
============= ================
