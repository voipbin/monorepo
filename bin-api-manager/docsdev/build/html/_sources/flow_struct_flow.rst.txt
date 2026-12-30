.. _flow-struct-flow:

Flow
====

.. _flow-struct-flow-flow:

Flow
----

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "type": "flow",
        "name": "test conference_join",
        "detail": "test flow for conference_join",
        "actions": [
            ...
        ],
        "direct_hash": "<string>",
        "on_complete_flow_id": "<string>",
        "tm_create": "2022-02-03T05:37:48.545532Z",
        "tm_update": "2022-02-03T06:10:23.604222Z",
        "tm_delete": null
    },

* ``id`` (UUID): The flow's unique identifier. Returned when creating via ``POST /flows`` or listing via ``GET /flows``.
* ``customer_id`` (UUID): The customer's ID. Obtained from the ``id`` field of ``GET https://api.voipbin.net/v1.0/customer``.
* ``type`` (enum string): The flow's type. See detail :ref:`here <flow-struct-flow-type>`.
* ``name`` (String): The flow's display name.
* ``detail`` (String): A human-readable description of the flow.
* ``actions`` (Array of Object): Ordered list of actions to execute. See detail :ref:`here <flow-struct-action>`.
* ``direct_hash`` (String): Hash for direct flow access, created together with the flow. The value already includes the ``direct.`` prefix (e.g., ``direct.a1b2c3d4e5f6``), so the direct SIP URI is ``sip:<direct_hash>@sip.voipbin.net``. The field is omitted when the flow has no hash. Regenerate via ``POST /flows/{id}/direct-hash-regenerate``.
* ``on_complete_flow_id`` (UUID): Flow to execute when this flow completes. Obtained from the ``id`` field of ``GET /flows``. Set to ``00000000-0000-0000-0000-000000000000`` if no completion flow is assigned.
* ``tm_create`` (String, ISO 8601): Timestamp when the flow was created.
* ``tm_update`` (String, ISO 8601): Timestamp of the last update to the flow. ``null`` if the flow has not been updated.
* ``tm_delete`` (String, ISO 8601): Timestamp when the flow was deleted. ``null`` if not deleted.

.. note:: **AI Implementation Hint**

   A timestamp of ``null`` means the event has not yet occurred. For ``tm_delete``, this means the flow is still active.

   On ``PUT /flows/{id}``, ``name``, ``detail``, and ``on_complete_flow_id`` follow partial-update semantics: omit a field to leave its stored value unchanged. ``actions`` is required and is always fully replaced with the provided list, so a ``PUT`` without ``actions`` (or with an empty array) is rejected with ``400``. To keep the existing actions unchanged, resend the current action list.

**Example**
.. code::

    {
        "id": "ff8e4528-a743-4913-948c-81abaf563f80",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "type": "flow",
        "name": "test flow for message sending",
        "detail": "test scenario for sending a test message.",
        "actions": [
            {
                "id": "605f5650-ba92-4dcd-bdac-91fcf6260939",
                "next_id": "00000000-0000-0000-0000-000000000000",
                "type": "message_send",
                "option": {
                    "text": "hello, this is test message.",
                    "source": {
                        "type": "tel",
                        "target": "+15559876543"
                    },
                    "destinations": [
                        {
                            "type": "tel",
                            "target": "+31616818985"
                        }
                    ]
                },
                "tm_execute": null
            }
        ],
        "direct_hash": "direct.a1b2c3d4e5f6",
        "on_complete_flow_id": "00000000-0000-0000-0000-000000000000",
        "tm_create": "2022-03-21T02:11:15.033396Z",
        "tm_update": null,
        "tm_delete": null
    }


.. _flow-struct-flow-type:

Type
----

======================= ==================
type                    Description
======================= ==================
flow                    Normal flow. ``GET /flows`` lists only this type.
campaign                Flow that a campaign builds from its ``actions``.
transfer                Temporary flow that a call transfer creates.
======================= ==================
