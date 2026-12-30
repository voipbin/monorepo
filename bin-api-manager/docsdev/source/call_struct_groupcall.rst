.. _call-struct-groupcall:

Struct Groupcall
================

.. _call-struct-groupcall-groupcall:

Groupcall
---------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "owner_type": "<string>",
        "owner_id": "<string>",
        "status": "<string>",
        "flow_id": "<string>",
        "source": {
            ...
        },
        "destinations": [
            {
                ...
            },
            ...
        ],
        "master_call_id": "<string>",
        "master_groupcall_id": "<string>",
        "ring_method": "<string>",
        "answer_method": "<string>",
        "answer_call_id": "<string>",
        "call_ids": [
           "<string>",
           ...
        ],
        "answer_groupcall_id": "<string>",
        "groupcall_ids": [
           "<string>",
           ...
        ],
        "call_count": <integer>,
        "groupcall_count": <integer>,
        "dial_index": <integer>,
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The groupcall's unique identifier. Returned when creating a groupcall or when listing groupcalls via ``GET /groupcalls``.
* ``customer_id`` (UUID): The customer who owns this groupcall. Obtained from the ``id`` field of ``GET /customer``.
* ``owner_type`` (enum string): The type of owner for this groupcall. Possible values: ``agent`` (owned by a specific agent), or empty string (no specific owner).
* ``owner_id`` (UUID): The ID of the owner. When ``owner_type`` is ``agent``, this is an agent UUID from ``GET /agents``. Set to ``00000000-0000-0000-0000-000000000000`` if no owner.
* ``status`` (enum string): The groupcall's current status. See :ref:`Status <call-struct-groupcall-status>`.
* ``flow_id`` (UUID): The flow associated with this groupcall. Obtained from the ``id`` field of ``GET /flows``. Set to ``00000000-0000-0000-0000-000000000000`` if no flow is assigned.
* ``source`` (Object): Source address info. See :ref:`Address <common-struct-address-address>`.
* ``destinations`` (Array of Object): List of destination addresses to ring. Each entry follows the :ref:`Address <common-struct-address-address>` structure. When there are several destinations, each ``agent`` or ``extension`` destination is rung through a nested groupcall.
* ``master_call_id`` (UUID): The ID of the master call that initiated this groupcall. Obtained from ``GET /calls``. Set to ``00000000-0000-0000-0000-000000000000`` if none.
* ``master_groupcall_id`` (UUID): The ID of the parent groupcall if this is a nested groupcall. Obtained from ``GET /groupcalls``. Set to ``00000000-0000-0000-0000-000000000000`` if this is a top-level groupcall.
* ``ring_method`` (enum string): How destinations are rung. See :ref:`Ring method <call-struct-groupcall-ring_method>`.
* ``answer_method`` (enum string): What happens when a destination answers. See :ref:`Answer method <call-struct-groupcall-answer_method>`.
* ``answer_call_id`` (UUID): The call ID of the destination that answered. When a nested groupcall answered, it is the call that answered inside it, at any depth of nesting. Set to ``00000000-0000-0000-0000-000000000000`` until a destination answers. Obtained from ``GET /calls``.
* ``call_ids`` (Array of UUID): IDs of the calls that this groupcall created directly. The calls of a nested groupcall are in the ``call_ids`` of that groupcall. Each ID can be used with ``GET /calls/{id}`` to check individual call status.
* ``answer_groupcall_id`` (UUID): The ID of the direct nested groupcall that answered, if applicable. It is set together with ``answer_call_id``. Set to ``00000000-0000-0000-0000-000000000000`` until a nested groupcall answers. Obtained from ``GET /groupcalls``.
* ``groupcall_ids`` (Array of UUID): List of nested groupcall IDs created for this groupcall. Each ID can be used with ``GET /groupcalls/{id}`` to check status.
* ``call_count`` (Integer): The number of remaining calls for the current dial attempt.
* ``groupcall_count`` (Integer): The number of remaining nested groupcalls for the current dial attempt.
* ``dial_index`` (Integer): The index in ``destinations`` of the destination currently being dialed. Only meaningful when ``ring_method`` is ``linear``.
* ``tm_create`` (string, ISO 8601): Timestamp when the groupcall was created.
* ``tm_update`` (string, ISO 8601): Timestamp of the last update to any groupcall property.
* ``tm_delete`` (string, ISO 8601): Timestamp when the groupcall was deleted.

.. note:: **AI Implementation Hint**

   A timestamp is omitted from the response while its event has not occurred. For example, a response without ``tm_delete`` means the groupcall has not been deleted. ``call_ids`` and ``groupcall_ids`` are omitted while they are empty, and ``call_count``, ``groupcall_count`` and ``dial_index`` are omitted while they are 0. Read a missing list as empty and a missing number as 0. ``answer_method`` is omitted when the groupcall was created with an empty ``answer_method``.

.. note:: **AI Implementation Hint**

   Groupcalls involve active calls to real destinations, and each call to a phone number is chargeable. One destination can create more than one call, for example an extension with two registered phones. With ``ring_all``, all calls are placed simultaneously. Monitor ``call_ids`` for the calls that the groupcall created directly, and look at each groupcall in ``groupcall_ids`` in the same way: the calls to an ``agent`` or ``extension`` can be there.

Example
+++++++

.. code::

    {
        "id": "d8596b14-4d8e-4a86-afde-642b46d59ac7",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "owner_type": "",
        "owner_id": "00000000-0000-0000-0000-000000000000",
        "status": "progressing",
        "flow_id": "00000000-0000-0000-0000-000000000000",
        "source": {
            "type": "tel",
            "target": "+15551234567"
        },
        "destinations": [
            {
                "type": "extension",
                "target": "test11",
                "target_name": "test11"
            },
            {
                "type": "extension",
                "target": "test12",
                "target_name": "test12"
            }
        ],
        "master_call_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "master_groupcall_id": "00000000-0000-0000-0000-000000000000",
        "ring_method": "ring_all",
        "answer_method": "hangup_others",
        "answer_call_id": "00000000-0000-0000-0000-000000000000",
        "answer_groupcall_id": "00000000-0000-0000-0000-000000000000",
        "groupcall_ids": [
            "3c77eb43-2098-4890-bb6c-5af0707ba4a6",
            "8a1f6c52-3d0e-4b7a-9c25-6e4d1f7b2a90"
        ],
        "groupcall_count": 2,
        "tm_create": "2023-04-21T15:33:28.569053Z"
    }

.. _call-struct-groupcall-status:

Status
------

All possible values for the ``status`` field:

============ ===========
Status       Description
============ ===========
progressing  The groupcall is dialing its destinations, or a destination answered and the call is still going on. ``answer_call_id`` tells whether it was answered.
hangingup    The groupcall is in the process of hanging up all calls.
hangup       The groupcall has ended. All calls have been terminated. Final state.
============ ===========

.. _call-struct-groupcall-ring_method:

Ring method
-----------
Groupcall's ringing method (enum string).

=========== ============
Type        Description
=========== ============
ring_all    Make a call to all destinations at once. With the answer method ``hangup_others``, the first answer ends all other calls.
linear      Make a call to each destination one-by-one in order. If a destination does not answer, the next one is tried.
=========== ============

.. _call-struct-groupcall-answer_method:

Answer method
-------------
What happens when a destination answers (enum string).

============= ===================
Type          Description
============= ===================
hangup_others Hang up all other unanswered calls when one destination answers.
============= ===================
