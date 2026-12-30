.. _webchat-struct-message:

Message
=======

.. _webchat-struct-message-message:

Message
-------
Message struct

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "widget_id": "<string>",
        "session_id": "<string>",
        "direction": "<string>",
        "status": "<string>",
        "sender_id": "<string>",
        "text": "<string>",
        "tm_create": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The message's unique identifier. Returned from ``POST /webchat_messages`` or ``GET /webchat_messages``.
* ``customer_id`` (UUID): The customer who owns the parent widget. Obtained from the ``id`` field of ``GET /customer``.
* ``widget_id`` (UUID): The widget this message belongs to (denormalized from the session). Obtained from the ``id`` field of ``GET /webchat_widgets``.
* ``session_id`` (UUID): The session this message belongs to. Obtained from the ``id`` field of ``GET /webchat_sessions``.
* ``direction`` (enum string): The message's direction. See :ref:`Direction <webchat-struct-message-direction>`.
* ``status`` (enum string): The message's delivery status. See :ref:`Status <webchat-struct-message-status>`.
* ``sender_id`` (UUID): The agent ID for an outbound reply sent by an agent with ``POST /webchat_messages``, or the access key ID when it was sent with an access key. ``00000000-0000-0000-0000-000000000000`` for inbound messages, for Flow/AI-originated outbound messages, and for replies sent with ``POST /conversations/{id}/messages``.
* ``text`` (String): The text content of the message.
* ``tm_create`` (string, ISO 8601): Timestamp when the message was created.
* ``tm_delete`` (string, ISO 8601): Timestamp when the message was deleted. ``null`` if not deleted.

.. note:: **AI Implementation Hint**

   Every ``inbound`` message starts the widget's ``message_flow_id`` as a new activeflow, except while the conversation is assigned to an agent. ``session_flow_id`` runs once, when the session is created, not on a message. ``outbound`` messages (agent replies, Flow/AI responses) never trigger a Flow.

.. _webchat-struct-message-direction:

Direction
---------
Defines who sent the message.

============= ================
Type          Description
============= ================
inbound       Sent by the visitor to VoIPBin.
outbound      Sent by VoIPBin (Flow, AI, or an agent) to the visitor.
============= ================

.. _webchat-struct-message-status:

Status
------
Defines the message's delivery status.

============= ================
Type          Description
============= ================
sent          The message has been stored. This is the only value set today. It does not confirm delivery to the visitor.
delivered     Reserved. Not set today.
failed        Reserved. Not set today.
============= ================
