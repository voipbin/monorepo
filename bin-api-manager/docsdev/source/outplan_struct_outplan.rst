.. _outplan-struct-outplan:

Outplan
=======

.. _outplan-struct-outplan-outplan:

Outplan
-------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "name": "<string>",
        "detail": "<string>",
        "source": {
            ...
        },
        "dial_timeout": 30000,
        "try_interval": 60000,
        "max_try_count_0": <number>,
        "max_try_count_1": <number>,
        "max_try_count_2": <number>,
        "max_try_count_3": <number>,
        "max_try_count_4": <number>,

        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The outplan's unique identifier. Returned when creating via ``POST /outplans`` or listing via ``GET /outplans``.
* ``customer_id`` (UUID): The customer who owns this outplan. Obtained from the ``id`` field of ``GET /customer``.
* ``name`` (String): Human-readable name for the outplan.
* ``detail`` (String): Detailed description of the outplan's strategy.
* ``source`` (Object): Source address (caller ID) used when dialing. See :ref:`Address <common-struct-address-address>`.
* ``dial_timeout`` (Integer): Maximum time in milliseconds to wait for the target to answer before marking as no-answer, applied by campaigns of the ``call`` type. ``0`` uses the default of 60000 ms, otherwise 5000 to 120000. For example, ``30000`` = 30 seconds.
* ``try_interval`` (Integer): Delay time in milliseconds between retry attempts to the same target. For example, ``3600000`` = 1 hour.
* ``max_try_count_0`` (Integer): Maximum number of dial attempts for ``destination_0`` on outdialtargets.
* ``max_try_count_1`` (Integer): Maximum number of dial attempts for ``destination_1`` on outdialtargets.
* ``max_try_count_2`` (Integer): Maximum number of dial attempts for ``destination_2`` on outdialtargets.
* ``max_try_count_3`` (Integer): Maximum number of dial attempts for ``destination_3`` on outdialtargets.
* ``max_try_count_4`` (Integer): Maximum number of dial attempts for ``destination_4`` on outdialtargets.
* ``tm_create`` (string, ISO 8601): Timestamp when the outplan was created.
* ``tm_update`` (string, ISO 8601, nullable): Timestamp of the last update to any outplan property. ``null`` if never updated.
* ``tm_delete`` (string, ISO 8601, nullable): Timestamp when the outplan was deleted. ``null`` if not deleted.

.. note:: **AI Implementation Hint**

   The ``dial_timeout`` and ``try_interval`` fields are in **milliseconds**. Common conversions: 30 seconds = ``30000``, 1 minute = ``60000``, 1 hour = ``3600000``, 2 hours = ``7200000``. ``tm_delete`` is ``null`` when the outplan has **not** been deleted.

.. note:: **AI Implementation Hint: PUT partial update**

   ``PUT /outplans/{id}/dial_info`` accepts a partial body. Any of ``source``, ``dial_timeout``, ``try_interval``, ``max_try_count_0``..``max_try_count_4`` may be omitted; an omitted field is left unchanged, it is never reset to a zero value. Sending an empty JSON object (``{}``) is a valid no-op request that returns the outplan's current state unchanged.

Example
+++++++

.. code::

    {
        "id": "d5fb7357-7ddb-4f2d-87b5-8ccbfd6c039e",
        "customer_id": "5e4a0680-804e-11ec-98a7-2fea5968d85b",
        "name": "test outplan",
        "detail": "outplan for test use.",
        "source": {
            "type": "tel",
            "target": "+15559876543"
        },
        "dial_timeout": 30000,
        "try_interval": 60000,
        "max_try_count_0": 5,
        "max_try_count_1": 5,
        "max_try_count_2": 5,
        "max_try_count_3": 5,
        "max_try_count_4": 5,
        "tm_create": "2022-04-28T01:50:23.414Z",
        "tm_update": "2022-04-30T12:01:13.780469Z",
        "tm_delete": null
    }

Try interval
------------
When VoIPBin makes a retry dial attempt, it waits the ``try_interval`` duration (in milliseconds) after the previous call ends before dialing again.

.. image:: _static/images/outplan_struct_try_interval.png


Max try count
-------------
The ``max_try_count_N`` fields configure the maximum number of dial attempts for the corresponding ``destination_N`` on outdialtargets.

With ``max_try_count_0`` ``2`` and ``max_try_count_1`` ``2``:

.. code::

    Campaign                              Customer
        |                                     |
        |------ destination_0, try 1 -------->|
        |<----- no answer --------------------|
        |                                     |
        |------ destination_0, try 2 -------->|
        |<----- no answer --------------------|
        |                                     |
        |  destination_0 was tried 2 times,   |
        |  so move to destination_1           |
        |                                     |
        |------ destination_1, try 1 -------->|
        |<----- answer -----------------------|
