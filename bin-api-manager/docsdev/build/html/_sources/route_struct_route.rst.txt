.. _route-struct-route:

Route
========

.. _route-struct-route-route:

Route
--------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "name": "<string>",
        "detail": "<string>",
        "provider_id": "<string>",
        "priority": <integer>,
        "target": "<string>",
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The route's unique identifier. Returned when creating via ``POST /routes`` or listing via ``GET /routes``.
* ``customer_id`` (UUID): The customer this route applies to. Obtained from ``GET /customers``. The special value ``00000000-0000-0000-0000-000000000001`` means this route applies to all customers (system default).
* ``name`` (String): A human-readable label for the route. Free-form text for organizational use.
* ``detail`` (String): A longer description of the route's purpose or configuration notes.
* ``provider_id`` (UUID): The provider used for outbound calls on this route. Obtained from the ``id`` field of ``GET /providers``. Creating a route with an empty, all-zero or malformed ``customer_id`` or ``provider_id``, or updating it with such a ``provider_id``, is rejected with ``400``.
* ``priority`` (Integer): Route priority for failover ordering. Lower values are attempted first (1 = highest priority). Routes with the same priority are attempted newest first, and a route without a priority is attempted last. Multiple routes with different priorities enable automatic failover.
* ``target`` (String): Target country code prefix for destination matching (e.g., ``+82``, ``+1``). Set to ``"all"`` to match every destination.
* ``tm_create`` (string, ISO 8601): Timestamp when the route was created.
* ``tm_update`` (string, ISO 8601): Timestamp of the last update to any route property.
* ``tm_delete`` (string, ISO 8601): Timestamp when the route was deleted. Set to ``9999-01-01 00:00:00.000000`` if not deleted.

.. note:: **AI Implementation Hint**

   Timestamps set to ``9999-01-01 00:00:00.000000`` indicate the event has not yet occurred. For example, ``tm_delete`` with this value means the route has not been deleted.

.. note:: **AI Implementation Hint**

   ``PUT /routes/{id}`` is a true partial update: every field (``name``,
   ``detail``, ``provider_id``, ``priority``, ``target``) is optional, and
   omitting a field leaves its current value unchanged. A full resend of
   every field is never required -- for example,
   ``PUT {"priority": 5}`` only changes the route's priority and leaves
   ``provider_id``/``target`` exactly as they were. This matters most for
   ``provider_id`` and ``target``: omitting them no longer silently
   misroutes live outbound traffic. One exception worth calling out:
   ``priority: 0`` is a valid, meaningful value (the highest possible
   priority) and is distinct from omitting the ``priority`` field
   entirely. A ``provider_id`` that is present but not a valid UUID is
   rejected with a 400 error, not silently treated as omitted.

Example
+++++++

.. code::

    {
        "id": "491b6858-5357-11ed-b753-8fd49cd36340",
        "customer_id": "00000000-0000-0000-0000-000000000001",
        "name": "Default route",
        "detail": "System default route for all destinations",
        "provider_id": "4dbeabd6-f397-4375-95d2-a38411e07ed1",
        "priority": 1,
        "target": "all",
        "tm_create": "2022-10-22 16:16:16.874761",
        "tm_update": "2022-10-22 16:16:16.874761",
        "tm_delete": "9999-01-01 00:00:00.000000"
    }

