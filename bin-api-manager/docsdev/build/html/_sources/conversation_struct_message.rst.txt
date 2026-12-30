.. _conversation-struct-message:

Message
===============

.. _conversation-struct-message-message:

Message
------------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "conversation_id": "<string>",
        "direction": "<string>",
        "status": "<string>",
        "reference_type": "<string>",
        "reference_id": "<string>",
        "source": {},
        "destination": {},
        "text": "<string>",
        "medias": [],
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The message's unique identifier within the conversation.
* ``customer_id`` (UUID): The customer's ID. Obtained from the ``id`` field of ``GET /customer``.
* ``conversation_id`` (UUID): The parent conversation's ID. Obtained from ``GET /conversations`` or from the URL path when sending messages.
* ``direction`` (enum string): Whether the message is incoming or outgoing. See :ref:`Direction <conversation-struct-message-direction>`.
* ``status`` (enum string): The message's delivery/processing status. One of ``progressing``, ``done``, or ``failed``.
* ``reference_type`` (enum string): The channel used for this message. Same values as the parent conversation's ``type``. See :ref:`Type <conversation-struct-conversation-type>`.
* ``reference_id`` (UUID): The ID of the message in the channel service (for example the SMS message, email or webchat message). ``00000000-0000-0000-0000-000000000000`` for ``line``, ``whatsapp`` and ``kakaotalk`` messages.
* ``source`` (Object): The sending party of the message as an absolute address ``{type, target}``. Direction-independent: ``source`` is always the origin.
* ``destination`` (Object): The receiving party of the message as an absolute address ``{type, target}``. Direction-independent: ``destination`` is always the target.
* ``text`` (String): The message body text content. For a sent message that carries a verification code or a sign-in code of the platform, the value is ``[redacted]``.
* ``medias`` (Array of Object): List of media attachments included with the message. For a message sent to a conversation that sends SMS, each item's ``id`` is the storage file id of the attached file. See :ref:`Sending attachments <conversation-overview-mms>`.
* ``tm_create`` (string, ISO 8601): Timestamp when the message was created.
* ``tm_update`` (string, ISO 8601): Timestamp of the last status update.
* ``tm_delete`` (string, ISO 8601): Timestamp of deletion (soft delete).

.. note:: **AI Implementation Hint**

   A timestamp is ``null`` while its event has not occurred. For example, a ``null`` ``tm_delete`` means the message has not been deleted.

Example
+++++++

.. code::

    {
        "id": "cc46341b-f00a-452f-b527-19c85d030eaf",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "conversation_id": "64558b45-40a8-43db-b814-9c0dbf6d47b5",
        "direction": "incoming",
        "status": "done",
        "reference_type": "line",
        "reference_id": "00000000-0000-0000-0000-000000000000",
        "source": {
            "type": "line",
            "target": "Ud871bcaf7c3ad13d2a0b0d78a42a287f"
        },
        "destination": {
            "type": "line",
            "target_name": "Me"
        },
        "text": "안녕",
        "tm_create": "2022-06-24T04:28:51.558082Z",
        "tm_update": "2022-06-24T04:28:51.55809Z",
        "tm_delete": null
    }

.. _conversation-struct-message-direction:

Direction
--------------
Message's direction.

+------------------+------------------------------------------------------------------+
| Direction        | Description                                                      |
+==================+==================================================================+
| incoming         | Incoming message from a participant towards VoIPBin. Delivered   |
|                  | to your application via webhook.                                 |
+------------------+------------------------------------------------------------------+
| outgoing         | Outgoing message sent from your application via VoIPBin to a     |
|                  | conversation participant.                                        |
+------------------+------------------------------------------------------------------+
