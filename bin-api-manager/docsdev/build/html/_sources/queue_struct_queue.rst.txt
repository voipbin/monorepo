.. _queue-struct-queue:

Queue
======

.. _queue-struct-queue-queue:

Queue
-----
Queue struct

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "name": "<string>",
        "detail": "<string>",
        "routing_method": "<string>",
        "tag_ids": [
            "<string>",
            ...
        ],
        "wait_flow_id": "<string>",
        "wait_timeout": <number>,
        "service_timeout": <number>,
        "wait_queuecall_ids": [
            "<string>",
            ...
        ],
        "service_queuecall_ids": [
            "<string>",
            ...
        ],
        "direct_hash": "<string>",
        "total_incoming_count": <number>,
        "total_serviced_count": <number>,
        "total_abandoned_count": <number>,
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The queue's unique identifier. Returned when creating a queue via ``POST /queues`` or when listing queues via ``GET /queues``.
* ``customer_id`` (UUID): The customer who owns this queue. Obtained from the ``id`` field of ``GET /customers``.
* ``name`` (String): Human-readable name for the queue.
* ``detail`` (String): Detailed description of the queue's purpose.
* ``routing_method`` (enum string): The queue's call routing method for selecting agents. See :ref:`Routing Method <queue-struct-queue-routing-method>`.
* ``tag_ids`` (Array of UUID): Tag IDs used as a skill-based filter for this queue. Each ID is obtained from ``GET /tags``. An agent is eligible for this queue only if it shares at least one tag with these ids; an empty ``tag_ids`` applies no tag constraint (any available agent of the queue's customer is eligible). See :ref:`Agent Searching <queue-overview>`.
* ``wait_flow_id`` (UUID): The flow to execute while callers wait in the queue. Obtained from the ``id`` field of ``GET /flows``. Set to ``00000000-0000-0000-0000-000000000000`` if no wait flow is assigned.
* ``wait_timeout`` (Integer): Maximum time in milliseconds a caller can wait in the queue before being removed, measured from the moment the call entered the queue. It is not applied while an agent is ringing. Set to ``0`` for no timeout (wait indefinitely).
* ``service_timeout`` (Integer): Maximum time in milliseconds a caller and agent can talk before the call is ended. Set to ``0`` for no timeout (talk indefinitely).
* ``wait_queuecall_ids`` (Array of UUID): List of queuecall IDs that are waiting for an agent (``waiting`` or ``connecting``). Each ID can be used with ``GET /queuecalls/{id}`` to retrieve details. Read-only, managed by the system.
* ``service_queuecall_ids`` (Array of UUID): List of queuecall IDs currently in the service state (connected to an agent). Each ID can be used with ``GET /queuecalls/{id}``. Read-only, managed by the system.
* ``direct_hash`` (String): Hash for direct queue access, already prefixed with ``direct.`` (e.g. ``direct.a8f3b2c1d4e5``). Empty string when direct access is disabled. When enabled, this value forms the direct SIP URI directly: ``sip:<direct_hash>@sip.voipbin.net``. Regenerate via ``POST /queues/{id}/direct-hash-regenerate``.
* ``total_incoming_count`` (Integer): Total number of calls that have entered this queue. Read-only.
* ``total_serviced_count`` (Integer): Total number of calls that were successfully connected to an agent. Read-only.
* ``total_abandoned_count`` (Integer): Total number of calls that left the queue without being serviced. Read-only.
* ``tm_create`` (string, ISO 8601): Timestamp when the queue was created.
* ``tm_update`` (string, ISO 8601): Timestamp of the last update to any queue property.
* ``tm_delete`` (string, ISO 8601): Timestamp when the queue was deleted. Set to ``9999-01-01 00:00:00.000000`` if not deleted.

.. note:: **AI Implementation Hint**

   The ``wait_timeout`` and ``service_timeout`` fields are in **milliseconds**. A 5-minute wait timeout should be ``300000``, not ``300``. Setting either to ``0`` disables that timeout entirely.

.. note:: **AI Implementation Hint**

   ``PUT /queues/{id}`` treats all body fields as optional. Omitting a field
   leaves its current value unchanged; there is no need to resend the full
   object. Sending an explicit empty array for ``tag_ids`` (``[]``) clears
   all tags. ``wait_timeout: 0`` and ``service_timeout: 0`` are real values
   meaning "no timeout", distinct from omitting the field. A request body
   that omits every field is a no-op and returns the queue unchanged
   without publishing a ``queue_updated`` event.

.. _queue-struct-queue-routing-method:

Routing Method
--------------
Defines how the queue selects an agent when multiple matching agents are available.

======== ================
Type     Description
======== ================
random   Selects among the available, eligible agents (see :ref:`Agent Searching <queue-overview>`). Agents not yet called for the queuecall are tried first in random order, then the others, longest ago first. Agents who did not answer within the last 30 seconds are skipped.
======== ================

