:orphan:

.. _quickstart-queue:

Queue
=====
Queues let you route incoming calls to available agents. Callers hear hold music or messages while waiting for an agent to become available.

Prerequisites
+++++++++++++

* A valid authentication token (String) or accesskey (String). See :ref:`Authentication <quickstart-authentication>`.
* (Optional) Tag IDs (UUID). An empty ``tag_ids`` matches every agent. Create tags via ``POST /tags`` or obtain from ``GET /tags``. Tags are used to match agents to queues.
* At least one agent with the matching tag assigned. Create agents via ``POST /agents`` and assign tags.

Create a queue
--------------
This example creates a queue that routes calls randomly to agents matching a specific tag. Callers hear a wait flow while waiting for an agent to become available. First, create a wait flow (or use an existing one), then reference its ``id`` (UUID) in ``wait_flow_id``:

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/queues?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "support queue",
            "detail": "Customer support queue",
            "routing_method": "random",
            "tag_ids": ["<your-tag-id>"],
            "wait_flow_id": "<your-wait-flow-id>",
            "wait_timeout": 100000,
            "service_timeout": 10000000
        }'

The response includes the created queue with its ID and configuration:

.. code::

    {
        "id": "99bf739a-932f-433c-b1bf-103d33d7e9bb",
        "name": "support queue",
        "detail": "Customer support queue",
        "routing_method": "random",
        "tag_ids": ["<your-tag-id>"],
        "wait_flow_id": "<your-wait-flow-id>",
        "wait_timeout": 100000,
        "service_timeout": 10000000,
        ...
    }

Key parameters:

- ``routing_method`` (enum string): How calls are distributed to agents. One of: ``random`` (random agent selection).
- ``tag_ids`` (Array of UUID): Tag IDs to match agents. Obtained from the ``id`` field of ``GET /tags``. Only agents with at least one matching tag will receive calls from this queue.
- ``wait_flow_id`` (UUID): The flow executed while callers wait in queue. Obtained from the ``id`` field of ``POST /flows`` or ``GET /flows``. It is required: a call that enters a queue without a valid wait flow is hung up. The flow loops until an agent answers.
- ``wait_timeout`` (Integer, milliseconds): Maximum time a caller waits in the queue before timing out, measured from the moment the call entered the queue. It is not applied while an agent is ringing. The call then continues with the next action of your flow. Example: ``100000`` = 100 seconds.
- ``service_timeout`` (Integer, milliseconds): Time after the caller and the agent are connected at which the queue service of the flow is stopped. It does not disconnect the call. ``0`` disables it.

.. note:: **AI Implementation Hint**

   ``wait_timeout`` and ``service_timeout`` are in milliseconds, not seconds. A common mistake is setting ``wait_timeout: 100`` (0.1 seconds) instead of ``wait_timeout: 100000`` (100 seconds). Always verify the unit when setting timeouts. The ``wait_flow_id`` must reference an existing flow — create one via ``POST /flows`` first if you do not have one.

For more details, see the :ref:`Queue tutorial <queue-tutorial>`.

Troubleshooting
+++++++++++++++

* **400 Bad Request:**
    * **Cause:** ``routing_method`` is not ``random``, or the request body is not valid JSON.
    * **Fix:** Set ``routing_method`` to ``random``. ``tag_ids`` can be an empty array: the queue then matches every agent. An invalid tag ID does not return an error, so verify tag IDs via ``GET /tags``.

* **Queue created but calls are not routed to agents:**
    * **Cause:** No agents with matching tags are online or in ``available`` status.
    * **Fix:** Verify agents have matching tags via ``GET /agents``. Check that at least one agent is in ``available`` status.

* **Callers timing out immediately:**
    * **Cause:** ``wait_timeout`` is set too low. The value is in **milliseconds**, not seconds.
    * **Fix:** For a 100-second wait, set ``wait_timeout: 100000``. Setting ``100`` means only 0.1 seconds.
