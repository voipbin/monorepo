.. _outdial-struct-outdial:

Outdial
==============

.. _outdial-struct-outdial-outdial:

Outdial
-------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "campaign_id": "<string>",
        "name": "<string>",
        "detail": "<string>",
        "data": "<string>",
        "tm_create": "<string>",
        "tm_update": "<string or null>",
        "tm_delete": "<string or null>",
        "target_counts": {
            "total": <number>,
            "idle": <number>,
            "progressing": <number>,
            "done": <number>
        }
    }

* ``id`` (UUID): The outdial's unique identifier. Returned when creating via ``POST /outdials`` or listing via ``GET /outdials``.
* ``customer_id`` (UUID): The customer who owns this outdial. Obtained from the ``id`` field of ``GET /customer``.
* ``campaign_id`` (UUID): The campaign this outdial is attached to. Obtained from the ``id`` field of ``GET /campaigns``. Set to ``00000000-0000-0000-0000-000000000000`` if not attached to any campaign.
* ``name`` (String): Human-readable name for the outdial.
* ``detail`` (String): Detailed description of the outdial's purpose.
* ``data`` (String): Arbitrary data associated with the outdial. Can be used for custom metadata.
* ``tm_create`` (string, ISO 8601): Timestamp when the outdial was created.
* ``tm_update`` (string, ISO 8601, nullable): Timestamp of the last update to any outdial property. ``null`` if never updated.
* ``tm_delete`` (string, ISO 8601, nullable): Timestamp when the outdial was deleted. ``null`` if not deleted.
* ``target_counts`` (Object, optional): Number of targets of this outdial that are not deleted, by status. Present only on the responses of ``GET /outdials`` and ``GET /outdials/{id}``. It is left out when the count could not be read: a missing ``target_counts`` means unknown, not zero.

  * ``total`` (Integer): ``idle`` + ``progressing`` + ``done``.
  * ``idle`` (Integer): Targets that are not being dialed and not finished. This includes targets still waiting, targets whose retry attempts are used up, targets without a usable destination and the unfinished targets of a deleted outdial.
  * ``progressing`` (Integer): Targets being dialed.
  * ``done`` (Integer): Targets in status ``done``: the call ended normally, or the flow of a ``flow`` campaign ended. See :ref:`Status <outdial-struct-outdialtarget-status>`.

.. note:: **AI Implementation Hint**

   ``tm_update``/``tm_delete`` are ``null`` when the corresponding event has not occurred, not a sentinel timestamp.

Example
+++++++

.. code::

    {
        "id": "40bea034-1d17-474d-a5de-da00d0861c69",
        "customer_id": "7a1b2c3d-4e5f-6789-abcd-ef0123456789",
        "campaign_id": "183c0d5c-691e-42f3-af2b-9bffc2740f83",
        "name": "test outdial",
        "detail": "outdial for test use.",
        "data": "custom data",
        "tm_create": "2022-04-28T01:41:40.50379Z",
        "tm_update": null,
        "tm_delete": null,
        "target_counts": {
            "total": 90,
            "idle": 48,
            "progressing": 2,
            "done": 40
        }
    }
