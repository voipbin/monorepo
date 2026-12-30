.. _agent-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before managing agents, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`). The push device and push notification requests under ``/service_agents`` need the token of a signed-in agent; an access key does not work for them.
* (For tag assignment) Tag IDs (UUIDs). Create tags via ``POST /tags`` or obtain existing ones via ``GET /tags``.
* (For address assignment) Contact addresses in the correct format: E.164 for ``tel`` type (e.g., ``+15559876543``), the extension id (UUID) for ``extension`` type (assigned by an admin), or ``user@domain`` for ``sip`` type.

.. note:: **AI Implementation Hint**

   When creating an agent, ``username`` must be an email address that no other agent uses. The ``password`` field is required but is write-only and never returned in responses. The agent's initial ``status`` will be ``offline``. After creation, the agent must explicitly set their status to ``available`` via ``PUT /agents/{id}/status`` before they can receive calls from queues.

   ``addresses`` is optional. An agent with no addresses can still be assigned to chat/conversation work, since those are routed by agent ID rather than by dial address -- but it cannot receive voice-queue calls (``ring_method`` ``ringall``/``linear`` dials the agent's addresses directly) until at least one address is added, e.g. via ``PUT /agents/{id}/addresses``.

Create a new agent
------------------

Create a new agent.

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/agents?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "username": "agent@example.com",
            "password": "test2",
            "name": "test tag",
            "detail": "test tag example",
            "ring_method": "ringall",
            "permission": 0,
            "tag_ids": ["d7450dda-21e0-4611-b09a-8d771c50a5e6"]
        }'

    {
        "id": "f1a2b3c4-d5e6-7890-abcd-ef1234567890",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "username": "agent@example.com",
        "name": "test tag",
        "detail": "test tag example",
        "ring_method": "ringall",
        "status": "offline",
        "permission": 0,
        "tag_ids": ["d7450dda-21e0-4611-b09a-8d771c50a5e6"],
        "addresses": [],
        "direct_hash": "direct.a8f3b2c1d4e5",
        "tm_create": "2022-10-22T16:16:16Z"
    }


Get list of agents
-------------------
Gets the list of agents. Supports filtering by ``status`` and by ``tag_ids`` (comma-separated tag id list -- only agents sharing at least one of the given tags are returned; the parameter must not be empty when present).

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/agents?token=<YOUR_AUTH_TOKEN>'

    {
        "result": [
            {
                "id": "f1a2b3c4-d5e6-7890-abcd-ef1234567890",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "username": "agent@example.com",
                "name": "test tag",
                "detail": "test tag example",
                "ring_method": "ringall",
                "status": "offline",
                "permission": 0,
                "tag_ids": ["d7450dda-21e0-4611-b09a-8d771c50a5e6"],
                "addresses": [],
                "direct_hash": "direct.a8f3b2c1d4e5",
                "tm_create": "2022-10-22T16:16:16Z"
            }
        ],
        "next_page_token": "2022-10-22T16:16:16.000000Z"
    }

Get an agent
------------
Get the details of an agent by its ID.

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/agents/f1a2b3c4-d5e6-7890-abcd-ef1234567890?token=<YOUR_AUTH_TOKEN>'

Update an agent
----------------
Update an agent's name, detail, and ring method.

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/agents/f1a2b3c4-d5e6-7890-abcd-ef1234567890?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "updated name",
            "detail": "updated detail",
            "ring_method": "linear"
        }'

Update agent's tag IDs
------------------------
Replace the full list of tag IDs assigned to the agent.

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/agents/f1a2b3c4-d5e6-7890-abcd-ef1234567890/tag_ids?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "tag_ids": [
                "d7450dda-21e0-4611-b09a-8d771c50a5e6",
                "b1a2c3d4-e5f6-7890-abcd-ef1234567890"
            ]
        }'

Update agent's permission
----------------------------
Update an agent's permission bitmask. See :ref:`Permission <agent-struct-agent-permission>` for valid values.

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/agents/f1a2b3c4-d5e6-7890-abcd-ef1234567890/permission?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "permission": 32
        }'

.. note:: **AI Implementation Hint**

   Setting a project-level permission bit (part of the ``0x000F`` / ``15`` project mask), or changing the permission of an agent that already holds one, requires the caller to hold project super admin permission (``0x0001``). Other permission changes (agent/admin/manager bits) require the caller to have customer admin or manager permission.

Update agent's password
--------------------------
Update an agent's password.

.. note:: **AI Implementation Hint**

   Changing the password of an agent that holds any project-level permission bit (``0x000F`` / ``15``) requires the caller to hold project super admin permission (``0x0001``). An agent changing its own password does not need the project super admin permission; the customer admin or manager permission required by this endpoint still applies.

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/agents/f1a2b3c4-d5e6-7890-abcd-ef1234567890/password?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "password": "new_secure_password"
        }'

Delete an agent
----------------
Delete an agent by its ID.

.. note:: **AI Implementation Hint**

   Deleting an agent that holds any project-level permission bit (``0x000F`` / ``15``) requires the caller to hold project super admin permission (``0x0001``).

.. code::

    $ curl --location --request DELETE 'https://api.voipbin.net/v1.0/agents/f1a2b3c4-d5e6-7890-abcd-ef1234567890?token=<YOUR_AUTH_TOKEN>'

Update agent's status
---------------------
Update agent's status to the available.

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/agents/eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b/status?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "status": "available"
        }'

Update agent's addresses
------------------------
Update agent's addresses.

.. note:: **AI Implementation Hint**

   The ``PUT /agents/{id}/addresses`` endpoint replaces all addresses for the agent. To add a new address while keeping existing ones, first retrieve the current addresses via ``GET /agents/{id}``, then include all desired addresses in the update request. Phone numbers in ``tel`` type addresses must be in E.164 format (e.g., ``+15559876543``) and contain at least one digit. The ``extension`` target is the extension id (UUID), stored in the canonical form (lowercase, hyphenated). An ``extension`` can only be assigned by a customer admin or manager, through this endpoint or when creating the agent with ``POST /agents``. An agent cannot add or change its own ``extension`` through ``PUT /service_agents/me/addresses``.

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/agents/eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b/addresses?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "addresses": [
                {
                    "type": "tel",
                    "target": "+15559876543"
                }
            ]
        }'

Regenerate direct agent hash
------------------------------

Regenerate the direct hash for an agent. This invalidates the previous SIP URI and creates a new one. If the agent has no existing direct hash, one is created automatically.

.. code::

    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/agents/eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b/direct-hash-regenerate?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "username": "agent@example.com",
        "name": "test tag",
        "detail": "test tag example",
        "ring_method": "ringall",
        "status": "offline",
        "permission": 0,
        "tag_ids": [],
        "addresses": [],
        "direct_hash": "direct.e9f0a1b2c3d4",
        "tm_create": "2022-10-22T16:16:16Z",
        "tm_update": "2022-10-22T16:20:00Z"
    }

.. note:: **AI Implementation Hint**

   This endpoint requires no request body. The ``direct_hash`` in the response is the new hash (already prefixed with ``direct.``) — the previous hash is permanently invalidated. The direct SIP URI is formed directly from it: ``sip:<direct_hash>@sip.voipbin.net``.


Register a push device
----------------------

Register the push token of the agent's mobile app. This requires an agent token (a token of a signed-in agent).

.. code::

    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/service_agents/push_devices?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "platform": "android",
            "token": "<PUSH_TOKEN_FROM_THE_APP>"
        }'

    {
        "id": "3f6c1d2e-8a4b-4c7d-9e10-5b2a7c8d9e01",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "agent_id": "eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b",
        "platform": "android",
        "tm_create": "2026-11-09T09:15:30.123456Z",
        "tm_update": "2026-11-09T09:15:30.123456Z"
    }

Delete a push device
--------------------

Delete one of the calling agent's push devices. A device of another agent or customer, or an unknown id, returns ``404``.

.. code::

    $ curl -k --location --request DELETE 'https://api.voipbin.net/v1.0/service_agents/push_devices/3f6c1d2e-8a4b-4c7d-9e10-5b2a7c8d9e01?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "3f6c1d2e-8a4b-4c7d-9e10-5b2a7c8d9e01",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "agent_id": "eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b",
        "platform": "android",
        "tm_create": "2026-11-09T09:15:30.123456Z",
        "tm_update": "2026-11-09T09:15:30.123456Z"
    }

.. note:: **AI Implementation Hint**

   The response never contains the push token. Registering again with the same token refreshes the device and returns the same ``id``.

Get the push notification settings
----------------------------------

Everything is on and nothing is muted until the agent changes it. This requires an agent token (a token of a signed-in agent).

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/service_agents/me/push_settings?token=<YOUR_AUTH_TOKEN>'

    {
        "kinds": {
            "chat_mentioned": true,
            "chat_message": true,
            "conversation_message": true,
            "case_assigned": true,
            "case_note": true
        },
        "muted_chat_ids": []
    }

Switch push notification kinds
------------------------------

Switch kinds on (``true``) or off (``false``). A kind that is not in the body is not changed. The response is the settings after the change.

.. code::

    $ curl -k --location --request PUT 'https://api.voipbin.net/v1.0/service_agents/me/push_settings?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "kinds": {
                "chat_message": false,
                "case_note": false
            }
        }'

    {
        "kinds": {
            "chat_mentioned": true,
            "chat_message": false,
            "conversation_message": true,
            "case_assigned": true,
            "case_note": false
        },
        "muted_chat_ids": []
    }

Mute and unmute a chat
----------------------

Mute a chat so that its ``chat_message`` notifications stop. A mention of the agent in the chat is still delivered. The ``chat_id`` is the chat ``id`` returned by ``GET /service_agents/talk_chats``.

.. code::

    $ curl -k --location --request PUT 'https://api.voipbin.net/v1.0/service_agents/me/push_mutes/5d7f9b1c-3e4a-4c68-8a0e-2c4e6a8c0e11?token=<YOUR_AUTH_TOKEN>'

    {
        "kinds": {
            "chat_mentioned": true,
            "chat_message": true,
            "conversation_message": true,
            "case_assigned": true,
            "case_note": true
        },
        "muted_chat_ids": [
            "5d7f9b1c-3e4a-4c68-8a0e-2c4e6a8c0e11"
        ]
    }

Unmute it again. Unmuting a chat that is not muted also returns ``200``.

.. code::

    $ curl -k --location --request DELETE 'https://api.voipbin.net/v1.0/service_agents/me/push_mutes/5d7f9b1c-3e4a-4c68-8a0e-2c4e6a8c0e11?token=<YOUR_AUTH_TOKEN>'

.. note:: **AI Implementation Hint**

   A key in ``kinds`` that is not one of the five switchable kinds (for example ``call_incoming``) returns ``400 INVALID_KIND`` and nothing is changed. A chat that does not exist or belongs to another customer returns ``404 CHAT_NOT_FOUND``. If a ``PUT /service_agents/me/push_settings`` call fails with a ``5xx`` error, send the same request again: some of the kinds may be changed already and the call can be repeated.
