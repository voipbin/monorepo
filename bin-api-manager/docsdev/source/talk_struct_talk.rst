.. _talk-struct-talk:

Talk
====

.. _talk-struct-talk-talk:

Talk
----

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "type": "<string>",
        "name": "<string>",
        "detail": "<string>",
        "member_count": "<integer>",
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The talk's unique identifier. Returned when creating via ``POST /service_agents/talk_chats`` or listing via ``GET /service_agents/talk_chats``.
* ``customer_id`` (UUID): The customer's unique identifier. Obtained from the ``customer_id`` field of ``GET /service_agents/me``.
* ``type`` (enum string): The talk's type. See :ref:`Type <talk-struct-talk-type>`.
* ``name`` (String): The talk's name or title (e.g., "General", "Project Alpha").
* ``detail`` (String): Additional description or context for the talk.
* ``member_count`` (Integer): The number of members currently in the talk.
* ``tm_create`` (string, ISO 8601): Timestamp when the talk was created.
* ``tm_update`` (string, ISO 8601): Timestamp when the talk was last updated.
* ``tm_delete`` (string, ISO 8601, nullable): Timestamp when the talk was deleted (soft delete).

.. note:: **AI Implementation Hint**

   A ``tm_delete`` value of ``null`` means the talk has not been deleted. Once the talk is deleted, ``tm_delete`` is set to the deletion timestamp.

Example
+++++++

.. code::

    {
        "id": "e8b2e976-f043-44c8-bb89-e214e225e813",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "type": "group",
        "name": "Project Alpha",
        "detail": "Discussion channel for Project Alpha",
        "member_count": 3,
        "tm_create": "2024-01-17T10:30:00Z",
        "tm_update": "2024-01-17T10:30:00Z",
        "tm_delete": null
    }

.. _talk-struct-talk-type:

Type
----
Talk's type determines the chat channel style.

=========== ============================================================
Type        Description
=========== ============================================================
direct      1:1 direct message between two users. Private conversation.
group       Group direct message. Private multi-user chat, invite-only.
talk        Public open channel. Topic-based and searchable
            (e.g., #general, #random).
=========== ============================================================
