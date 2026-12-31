.. _agent-struct-agent:

Struct
======

.. _agent-struct-agent-agent:

Agent
-----

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "username": "<string>",
        "name": "<string>",
        "detail": "<string>",
        "ring_method": "<string>",
        "status": "<string>",
        "permission": <number>,
        "tag_ids": [
            "<string>"
        ],
        "addresses": [
            ...
        ],
        "direct_hash": "<string>",
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    },

* ``id`` (UUID): The agent's unique identifier. Returned when creating an agent via ``POST /agents`` or when listing agents via ``GET /agents``.
* ``customer_id`` (UUID): The customer's ID. Obtained from the ``id`` field of ``GET https://api.voipbin.net/v1.0/customer``.
* ``username`` (String): The agent's login username. Must be an email address that no other agent of any customer account uses.
* ``name`` (String): The agent's display name.
* ``detail`` (String): An optional description of the agent.
* ``ring_method`` (enum string): The method used to ring the agent's addresses when a call is routed. See :ref:`Ring method <agent-struct-agent-ring_method>`.
* ``status`` (enum string): The agent's current availability status. See :ref:`Status <agent-struct-agent-status>`.
* ``permission`` (Integer): The agent's permission level as a bitmask value. See :ref:`Permission <agent-struct-agent-permission>`.
* ``tag_ids`` (Array of UUID): List of tag IDs used as a skill-based filter for this agent. Each ID is obtained from the ``id`` field of ``GET /tags``. Queue call routing considers an agent eligible if it shares at least one tag with the queue's own ``tag_ids``, or if the queue has no tags (see :ref:`Agent Overview <agent-overview>`).
* ``addresses`` (Array of Object): List of contact addresses where calls are delivered to this agent. See :ref:`Address <common-struct-address-address>`.
* ``direct_hash`` (String): Hash for direct agent access, already prefixed with ``direct.`` (e.g. ``direct.a8f3b2c1d4e5``). Created automatically with the agent. The direct SIP URI is ``sip:<direct_hash>@sip.voipbin.net``. Regenerating replaces the current address: use ``POST /agents/{id}/direct-hash-regenerate``.
* ``tm_create`` (string, ISO 8601): Timestamp when the agent was created.
* ``tm_update`` (string, ISO 8601): Timestamp when the agent was last updated. Left out of the response until the first update.
* ``tm_delete`` (string, ISO 8601): Timestamp when the agent was deleted. Left out of the response if not deleted.

.. note:: **AI Implementation Hint**

   A response without ``tm_delete`` means the agent has not been deleted. When creating an agent, ``status`` defaults to ``offline`` and ``permission`` defaults to ``0`` (no permissions). The agent must set their status to ``available`` via ``PUT /agents/{id}/status`` before they can receive queue calls.

.. note:: **AI Implementation Hint: PUT partial update**

   ``PUT /agents/{id}`` (admin/manager) and ``PUT /service_agents/me`` (agent self-service) both use partial-update ("omit to leave unchanged") semantics for ``name``, ``detail``, and ``ring_method``. Omit any field from the request body to leave its current stored value unchanged; only fields explicitly present in the request are modified. In particular, sending a rename-only body such as ``{"name": "New Name"}`` will NOT reset ``ring_method`` or clear ``detail``.

.. _agent-struct-agent-ring_method:

Ring method
-----------
The method used to ring the agent's contact addresses when a call is routed.

========== ============
Type       Description
========== ============
ringall    Dial all of the agent's addresses simultaneously. The first address to answer is connected; the rest are cancelled.
linear     Dial the agent's addresses one at a time, in order. If one address doesn't answer, the next address is dialed.
========== ============

When a queue caller leaves the queue before an agent answers (the caller hangs up, or the queuecall is kicked), the
agent's phones normally stop ringing. This applies to every ring method.

How ``linear`` rings:

* The addresses ring in the order of ``addresses``. Answering one stops the sequence. An extension with no registered phone, and no
  app which can be woken by a push notification, is skipped at once.
* Each address rings for the ``dial_timeout`` of the request (60 seconds when not set, and always for calls started by a flow, a
  queue or a transfer). The total ringing time is the sum over the addresses, for example up to 180 seconds for three.
* At most the first 10 addresses are rung.
* The Talk app of the agent is normally woken at the same time as the first address, not after it.
* The ``variables`` of the request reach only the call to the first address.
* The caller of a ``connect`` action waits for the whole sequence. Actions after the ``connect`` (for example voicemail) start that
  much later.
* A queue caller keeps hearing the wait flow while the addresses ring, so a queue reaches every address in turn. The queue
  moves to the next agent only after the whole sequence ended without an answer, and ``wait_timeout`` is not applied while
  an agent is ringing.

.. _agent-struct-agent-status:

Status
------
The agent's current availability status. Determines whether the agent can receive calls from queues.

========== ============
Type       Description
========== ============
available  Agent is ready to receive queue calls. The agent sets it; a login does not.
away       Agent is temporarily unavailable (e.g., break, meeting). Cannot receive queue calls.
busy       Set automatically when the agent answers a call placed to the agent (destination type ``agent``), for example from a queue. The agent can also set it. It stays after the call ends, until a new status is set. Cannot receive queue calls.
offline    Agent is off work. Cannot receive queue calls. The agent sets it; a logout does not.
========== ============

.. _agent-struct-agent-permission:

Permission
----------
The agent's permission level, represented as a bitmask integer.

============== ================
Permission     Description
============== ================
0              (0x0000) No permissions.
65535          (0xFFFF) All permissions.
1              (0x0001) VoIPBin project super admin.
15             (0x000F) All project-level permissions.
16             (0x0010) Customer-level agent (basic user).
32             (0x0020) Customer-level admin (can manage agents and resources).
64             (0x0040) Customer-level manager.
240            (0x00F0) All customer-level permissions.
============== ================

.. _agent-struct-agent-push_device:

Push device
-----------
A push device of an agent: one installed app that can receive notifications. Returned by ``POST /service_agents/push_devices`` and ``DELETE /service_agents/push_devices/{id}``.

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "agent_id": "<string>",
        "platform": "<string>",
        "tm_create": "<string>",
        "tm_update": "<string>"
    }

* ``id`` (UUID): The device's unique identifier. Returned from the ``POST /service_agents/push_devices`` response.
* ``customer_id`` (UUID): The customer ID of the owner agent. Obtained from ``GET /service_agents/me``.
* ``agent_id`` (UUID): The owner agent's ID. Obtained from ``GET /service_agents/me``.
* ``platform`` (enum string): The platform of the app. Only ``android`` is supported.
* ``tm_create`` (string, ISO 8601): Timestamp when the device was first registered.
* ``tm_update`` (string, ISO 8601): Timestamp when the device was last registered or refreshed.

.. note:: **AI Implementation Hint**

   The push token is never part of a response. Registering the same token again keeps the ``id`` and moves ``tm_update``.

.. _agent-struct-agent-push_settings:

Push settings
-------------
The push notification settings of an agent. Returned by ``GET`` and ``PUT /service_agents/me/push_settings`` and by ``PUT`` and ``DELETE /service_agents/me/push_mutes/{chat_id}``.

.. code::

    {
        "kinds": {
            "chat_mentioned": true,
            "chat_message": false,
            "conversation_message": true,
            "case_assigned": true,
            "case_note": false
        },
        "muted_chat_ids": [
            "5d7f9b1c-3e4a-4c68-8a0e-2c4e6a8c0e11"
        ]
    }

* ``kinds`` (Object): Every kind the agent can switch, with ``true`` for on and ``false`` for off. The keys are ``chat_mentioned``, ``chat_message``, ``conversation_message``, ``case_assigned`` and ``case_note``.
* ``muted_chat_ids`` (Array of UUID): The chats the agent muted, the oldest mute first. Each ID is a chat ``id`` returned from ``GET /service_agents/talk_chats``. Empty when no chat is muted.
