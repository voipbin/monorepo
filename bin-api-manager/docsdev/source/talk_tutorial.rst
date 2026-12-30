.. _talk-tutorial:

Tutorial
========

This tutorial demonstrates how to use the Talk API to create conversations, manage participants, send messages with threading and reactions.

Prerequisites
+++++++++++++

Before using the Talk API, you need:

* The authentication token of a signed-in agent. Obtain one via ``POST /auth/login``. An access key does not work for the ``/service_agents`` endpoints used here.
* Agent IDs (UUIDs) for the participants you want to add. Obtain agent IDs via ``GET /service_agents/agents``.
* (For threading) An existing message ID to reply to. Obtain message IDs via ``GET https://api.voipbin.net/v1.0/service_agents/talk_messages?chat_id=<chat-id>``.

.. note:: **AI Implementation Hint**

   Talk API uses the ``/service_agents/talk_chats`` and ``/service_agents/talk_messages`` endpoints. The agent who creates a talk automatically becomes its first participant. Only a participant can add other participants, send messages and add reactions. In a ``talk`` type chat an agent can also add themselves. When adding other participants, use their agent ``id`` (UUID) from ``GET /service_agents/agents`` as the ``owner_id``. A ``direct`` chat needs exactly one other agent in ``participants`` when it is created. Chat types are: ``direct`` (1:1 private), ``group`` (private multi-user), or ``talk`` (public channel).

Create a Talk
-------------

Create a new talk conversation:

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/service_agents/talk_chats?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "type": "group"
    }'

    {
        "id": "e8b2e976-f043-44c8-bb89-e214e225e813",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "type": "group",
        "member_count": 1,
        "tm_create": "2024-01-17T10:30:00Z",
        "tm_update": "2024-01-17T10:30:00Z",
        "tm_delete": null
    }

Add Participants
----------------

Add agents to the talk:

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/service_agents/talk_chats/e8b2e976-f043-44c8-bb89-e214e225e813/participants?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "owner_type": "agent",
        "owner_id": "47fe0b7c-7333-46cf-8b23-61e14e62490a"
    }'

    {
        "id": "f4d6e9b3-5c4a-4d5e-9f8a-2b3c4d5e6f70",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "owner_type": "agent",
        "owner_id": "47fe0b7c-7333-46cf-8b23-61e14e62490a",
        "chat_id": "e8b2e976-f043-44c8-bb89-e214e225e813",
        "tm_joined": "2024-01-17T10:31:00Z"
    }

Send a Message
--------------

Send a message to the talk:

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/service_agents/talk_messages?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "chat_id": "e8b2e976-f043-44c8-bb89-e214e225e813",
        "type": "normal",
        "text": "Hello team! Let'\''s discuss the new feature."
    }'

    {
        "id": "a3c5e8f2-4d3a-4b5c-9e7f-1a2b3c4d5e6f",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "owner_type": "agent",
        "owner_id": "eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b",
        "chat_id": "e8b2e976-f043-44c8-bb89-e214e225e813",
        "type": "normal",
        "text": "Hello team! Let's discuss the new feature.",
        "medias": [],
        "metadata": {
            "reactions": []
        },
        "tm_create": "2024-01-17T10:32:00Z",
        "tm_update": "2024-01-17T10:32:00Z",
        "tm_delete": null
    }

Reply to a Message (Threading)
-------------------------------

Reply to an existing message by specifying the parent_id:

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/service_agents/talk_messages?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "chat_id": "e8b2e976-f043-44c8-bb89-e214e225e813",
        "parent_id": "a3c5e8f2-4d3a-4b5c-9e7f-1a2b3c4d5e6f",
        "type": "normal",
        "text": "Great idea! I'\''ll start working on the requirements."
    }'

    {
        "id": "b2d4f7a1-3c2e-4f5a-8d9c-2e3f4a5b6c7d",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "owner_type": "agent",
        "owner_id": "47fe0b7c-7333-46cf-8b23-61e14e62490a",
        "chat_id": "e8b2e976-f043-44c8-bb89-e214e225e813",
        "parent_id": "a3c5e8f2-4d3a-4b5c-9e7f-1a2b3c4d5e6f",
        "type": "normal",
        "text": "Great idea! I'll start working on the requirements.",
        "medias": [],
        "metadata": {
            "reactions": []
        },
        "tm_create": "2024-01-17T10:33:00Z",
        "tm_update": "2024-01-17T10:33:00Z",
        "tm_delete": null
    }

Add a Reaction
--------------

Add an emoji reaction to a message:

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/service_agents/talk_messages/b2d4f7a1-3c2e-4f5a-8d9c-2e3f4a5b6c7d/reactions?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "emoji": "thumbsup"
    }'

    {
        "id": "b2d4f7a1-3c2e-4f5a-8d9c-2e3f4a5b6c7d",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "owner_type": "agent",
        "owner_id": "47fe0b7c-7333-46cf-8b23-61e14e62490a",
        "chat_id": "e8b2e976-f043-44c8-bb89-e214e225e813",
        "parent_id": "a3c5e8f2-4d3a-4b5c-9e7f-1a2b3c4d5e6f",
        "type": "normal",
        "text": "Great idea! I'll start working on the requirements.",
        "medias": [],
        "metadata": {
            "reactions": [
                {
                    "emoji": "thumbsup",
                    "owner_type": "agent",
                    "owner_id": "eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b",
                    "tm_create": "2024-01-17T10:34:00Z"
                }
            ]
        },
        "tm_create": "2024-01-17T10:33:00Z",
        "tm_update": "2024-01-17T10:34:00Z",
        "tm_delete": null
    }

List Messages
-------------

Retrieve messages from a talk with pagination. ``chat_id`` is required, and the newest message comes first:

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/service_agents/talk_messages?chat_id=e8b2e976-f043-44c8-bb89-e214e225e813&page_size=50&token=<YOUR_AUTH_TOKEN>'

    {
        "result": [
            {
                "id": "b2d4f7a1-3c2e-4f5a-8d9c-2e3f4a5b6c7d",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "owner_type": "agent",
                "owner_id": "47fe0b7c-7333-46cf-8b23-61e14e62490a",
                "chat_id": "e8b2e976-f043-44c8-bb89-e214e225e813",
                "parent_id": "a3c5e8f2-4d3a-4b5c-9e7f-1a2b3c4d5e6f",
                "type": "normal",
                "text": "Great idea! I'll start working on the requirements.",
                "medias": [],
                "metadata": {
                    "reactions": [
                        {
                            "emoji": "thumbsup",
                            "owner_type": "agent",
                            "owner_id": "eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b",
                            "tm_create": "2024-01-17T10:34:00Z"
                        }
                    ]
                },
                "tm_create": "2024-01-17T10:33:00Z",
                "tm_update": "2024-01-17T10:34:00Z",
                "tm_delete": null
            },
            {
                "id": "a3c5e8f2-4d3a-4b5c-9e7f-1a2b3c4d5e6f",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "owner_type": "agent",
                "owner_id": "eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b",
                "chat_id": "e8b2e976-f043-44c8-bb89-e214e225e813",
                "type": "normal",
                "text": "Hello team! Let's discuss the new feature.",
                "medias": [],
                "metadata": {
                    "reactions": []
                },
                "tm_create": "2024-01-17T10:32:00Z",
                "tm_update": "2024-01-17T10:32:00Z",
                "tm_delete": null
            }
        ],
        "next_page_token": "2024-01-17T10:32:00.000000Z"
    }

Remove a Participant
--------------------

Remove a participant from the talk:

.. code::

    $ curl --location --request DELETE 'https://api.voipbin.net/v1.0/service_agents/talk_chats/e8b2e976-f043-44c8-bb89-e214e225e813/participants/f4d6e9b3-5c4a-4d5e-9f8a-2b3c4d5e6f70?token=<YOUR_AUTH_TOKEN>'

    null

The response is ``200`` with the body ``null``. The removed participant is in the ``chatparticipant_removed`` event.

Delete a Talk
-------------

Delete a talk (soft delete):

.. code::

    $ curl --location --request DELETE 'https://api.voipbin.net/v1.0/service_agents/talk_chats/e8b2e976-f043-44c8-bb89-e214e225e813?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "e8b2e976-f043-44c8-bb89-e214e225e813",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "type": "group",
        "member_count": 1,
        "tm_create": "2024-01-17T10:30:00Z",
        "tm_update": "2024-01-17T10:35:00Z",
        "tm_delete": null
    }

The response shows the talk as it was before the deletion, so ``tm_delete`` is ``null``.

Pin a Message
-------------

Pin a message so that it is easy to find again. A pin is personal to the agent who creates it:

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/service_agents/talk_pins?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "target_type": "message",
        "target_id": "0d4b7a3e-2f5c-4b8e-8a21-9c3e6f1d7a42"
    }'

    {
        "id": "6f1c1a52-8d3b-4c1e-9a5e-0b7f2d9a1c10",
        "target_type": "message",
        "target_id": "0d4b7a3e-2f5c-4b8e-8a21-9c3e6f1d7a42",
        "chat_id": "9a2b5c7d-1e3f-4a6b-8c9d-0e1f2a3b4c5d",
        "tm_create": "2026-11-02T09:15:30.123456Z"
    }

To pin a whole chat, use ``"target_type": "chat"`` and the chat ID as ``target_id``.

List Pins
---------

List the pins of the calling agent, newest first. The list can be narrowed with ``target_type`` and ``chat_id``:

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/service_agents/talk_pins?token=<YOUR_AUTH_TOKEN>&target_type=message'

A pin of a message carries the pinned message in the ``message`` field.

Remove a Pin
------------

.. code::

    $ curl --location --request DELETE 'https://api.voipbin.net/v1.0/service_agents/talk_pins/6f1c1a52-8d3b-4c1e-9a5e-0b7f2d9a1c10?token=<YOUR_AUTH_TOKEN>'
