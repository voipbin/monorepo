.. _outdial-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before working with outdials, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`).
* Target phone numbers in E.164 format (e.g., ``+15551234567``) for telephone destinations.
* (Optional) SIP URIs for SIP destinations. A ``call`` campaign can dial only ``tel`` and ``sip`` destinations.
* The ID (UUID) of the campaign that will use the outdial. ``POST /outdials`` requires it. Create the campaign first via ``POST /campaigns`` (see :ref:`Campaign tutorial <campaign-tutorial>`).

.. note:: **AI Implementation Hint**

   Outdialtargets support up to 5 destinations per target (``destination_0`` through ``destination_4``). The campaign dials destinations in order, moving to the next only when all attempts on the current destination are used. Only a call that ended normally sets the target to ``done``. A target whose attempts are all used stays ``idle`` and is not dialed again. Phone numbers must be in E.164 format with the ``+`` prefix.

Get list of outdials
--------------------

Example

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/outdials?token=<YOUR_AUTH_TOKEN>'

    {
        "result": [
            {
                "id": "40bea034-1d17-474d-a5de-da00d0861c69",
                "customer_id": "7a1b2c3d-4e5f-6789-abcd-ef0123456789",
                "campaign_id": "00000000-0000-0000-0000-000000000000",
                "name": "test outdial",
                "detail": "outdial for test use.",
                "data": "",
                "tm_create": "2022-04-28T01:41:40.50379Z",
                "tm_update": null,
                "tm_delete": null,
                "target_counts": {
                    "total": 1,
                    "idle": 1,
                    "progressing": 0,
                    "done": 0
                }
            }
        ],
        "next_page_token": "2022-04-28T01:41:40.503790Z"
    }

Get a detail of outdial
-----------------------

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/outdials/40bea034-1d17-474d-a5de-da00d0861c69?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "40bea034-1d17-474d-a5de-da00d0861c69",
        "customer_id": "7a1b2c3d-4e5f-6789-abcd-ef0123456789",
        "campaign_id": "00000000-0000-0000-0000-000000000000",
        "name": "test outdial",
        "detail": "outdial for test use.",
        "data": "",
        "tm_create": "2022-04-28T01:41:40.50379Z",
        "tm_update": null,
        "tm_delete": null,
        "target_counts": {
            "total": 1,
            "idle": 1,
            "progressing": 0,
            "done": 0
        }
    }

Create a new outdial
---------------------

``campaign_id``, ``name``, ``detail`` and ``data`` are required and must not be empty. The outdial can be used only by the campaign in ``campaign_id``. To let the campaign dial it, also set ``outdial_id`` of the campaign via ``PUT /campaigns/{id}/resource_info``.

Example

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/outdials?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "campaign_id": "c3d4e5f6-a7b8-9012-3456-7890abcdef01",
            "name": "test outdial",
            "detail": "outdial for test use.",
            "data": "test data"
        }'

    {
        "id": "40bea034-1d17-474d-a5de-da00d0861c69",
        "customer_id": "7a1b2c3d-4e5f-6789-abcd-ef0123456789",
        "campaign_id": "c3d4e5f6-a7b8-9012-3456-7890abcdef01",
        "name": "test outdial",
        "detail": "outdial for test use.",
        "data": "test data",
        "tm_create": "2022-04-28T01:41:40.50379Z",
        "tm_update": null,
        "tm_delete": null
    }


Update an outdial's basic info
-------------------------------

Example

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/outdials/40bea034-1d17-474d-a5de-da00d0861c69?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "test outdial updated",
            "detail": "outdial for test use, updated."
        }'

    {
        "id": "40bea034-1d17-474d-a5de-da00d0861c69",
        "customer_id": "7a1b2c3d-4e5f-6789-abcd-ef0123456789",
        "campaign_id": "00000000-0000-0000-0000-000000000000",
        "name": "test outdial updated",
        "detail": "outdial for test use, updated.",
        "data": "",
        "tm_create": "2022-04-28T01:41:40.50379Z",
        "tm_update": "2022-04-28T01:45:12.114552Z",
        "tm_delete": null
    }

Update an outdial's campaign ID
--------------------------------

This changes only the outdial. The campaign dials the outdial that is set in its own ``outdial_id``, which you change via ``PUT /campaigns/{id}/resource_info``. That request also updates ``campaign_id`` of the outdial. Send ``00000000-0000-0000-0000-000000000000`` here to release the outdial, so that another campaign can use it.

Example

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/outdials/40bea034-1d17-474d-a5de-da00d0861c69/campaign_id?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "campaign_id": "c3d4e5f6-a7b8-9012-3456-7890abcdef01"
        }'

    {
        "id": "40bea034-1d17-474d-a5de-da00d0861c69",
        "customer_id": "7a1b2c3d-4e5f-6789-abcd-ef0123456789",
        "campaign_id": "c3d4e5f6-a7b8-9012-3456-7890abcdef01",
        "name": "test outdial updated",
        "detail": "outdial for test use, updated.",
        "data": "",
        "tm_create": "2022-04-28T01:41:40.50379Z",
        "tm_update": "2022-04-28T01:46:33.88112Z",
        "tm_delete": null
    }

Update an outdial's data
--------------------------

Example

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/outdials/40bea034-1d17-474d-a5de-da00d0861c69/data?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "data": "updated custom data"
        }'

    {
        "id": "40bea034-1d17-474d-a5de-da00d0861c69",
        "customer_id": "7a1b2c3d-4e5f-6789-abcd-ef0123456789",
        "campaign_id": "c3d4e5f6-a7b8-9012-3456-7890abcdef01",
        "name": "test outdial updated",
        "detail": "outdial for test use, updated.",
        "data": "updated custom data",
        "tm_create": "2022-04-28T01:41:40.50379Z",
        "tm_update": "2022-04-28T01:47:02.55231Z",
        "tm_delete": null
    }

Delete an outdial
------------------

Example

.. code::

    $ curl --location --request DELETE 'https://api.voipbin.net/v1.0/outdials/40bea034-1d17-474d-a5de-da00d0861c69?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "40bea034-1d17-474d-a5de-da00d0861c69",
        "customer_id": "7a1b2c3d-4e5f-6789-abcd-ef0123456789",
        "campaign_id": "c3d4e5f6-a7b8-9012-3456-7890abcdef01",
        "name": "test outdial updated",
        "detail": "outdial for test use, updated.",
        "data": "updated custom data",
        "tm_create": "2022-04-28T01:41:40.50379Z",
        "tm_update": "2022-04-28T01:48:19.99744Z",
        "tm_delete": "2022-04-28T01:48:19.99744Z"
    }

Create a new outdialtarget
--------------------------

``name``, ``detail``, ``data`` and at least one destination are required. ``name``, ``detail`` and ``data`` must not be empty.

Example

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/outdials/40bea034-1d17-474d-a5de-da00d0861c69/targets?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "test destination 0",
            "detail": "test detatination 0 detail",
            "data": "test data",
            "destination_0": {
                "type": "tel",
                "target": "+15559876543"
            }
        }'

    {
        "id": "1b3d7a92-7146-466d-90f5-4bc701ada4c0",
        "outdial_id": "40bea034-1d17-474d-a5de-da00d0861c69",
        "name": "test destination 0",
        "detail": "test detatination 0 detail",
        "data": "test data",
        "status": "idle",
        "destination_0": {
            "type": "tel",
            "target": "+15559876543"
        },
        "destination_1": null,
        "destination_2": null,
        "destination_3": null,
        "destination_4": null,
        "try_count_0": 0,
        "try_count_1": 0,
        "try_count_2": 0,
        "try_count_3": 0,
        "try_count_4": 0,
        "tm_create": "2022-04-30T17:52:16.484341Z",
        "tm_update": "2022-04-30T17:52:16.484341Z",
        "tm_delete": null
    }

Get list of outdialtargets
--------------------------

Example

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/outdials/40bea034-1d17-474d-a5de-da00d0861c69/targets?token=<YOUR_AUTH_TOKEN>'

    {
        "result": [
            {
                "id": "1b3d7a92-7146-466d-90f5-4bc701ada4c0",
                "outdial_id": "40bea034-1d17-474d-a5de-da00d0861c69",
                "name": "test destination 0",
                "detail": "test detatination 0 detail",
                "data": "test data",
                "status": "done",
                "destination_0": {
                    "type": "tel",
                    "target": "+15559876543"
                },
                "destination_1": null,
                "destination_2": null,
                "destination_3": null,
                "destination_4": null,
                "try_count_0": 1,
                "try_count_1": 0,
                "try_count_2": 0,
                "try_count_3": 0,
                "try_count_4": 0,
                "tm_create": "2022-04-30T17:52:16.484341Z",
                "tm_update": "2022-04-30T17:53:51.183345Z",
                "tm_delete": null
            },
            ...
        ],
        "next_page_token": "2022-04-28T01:44:07.212667Z"
    }

Get a detail of outdialtarget
------------------------------

Example

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/outdials/40bea034-1d17-474d-a5de-da00d0861c69/targets/1b3d7a92-7146-466d-90f5-4bc701ada4c0?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "1b3d7a92-7146-466d-90f5-4bc701ada4c0",
        "outdial_id": "40bea034-1d17-474d-a5de-da00d0861c69",
        "name": "test destination 0",
        "detail": "test detatination 0 detail",
        "data": "test data",
        "status": "done",
        "destination_0": {
            "type": "tel",
            "target": "+15559876543"
        },
        "destination_1": null,
        "destination_2": null,
        "destination_3": null,
        "destination_4": null,
        "try_count_0": 1,
        "try_count_1": 0,
        "try_count_2": 0,
        "try_count_3": 0,
        "try_count_4": 0,
        "tm_create": "2022-04-30T17:52:16.484341Z",
        "tm_update": "2022-04-30T17:53:51.183345Z",
        "tm_delete": null
    }

Delete an outdialtarget
-------------------------

Example

.. code::

    $ curl --location --request DELETE 'https://api.voipbin.net/v1.0/outdials/40bea034-1d17-474d-a5de-da00d0861c69/targets/1b3d7a92-7146-466d-90f5-4bc701ada4c0?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "1b3d7a92-7146-466d-90f5-4bc701ada4c0",
        "outdial_id": "40bea034-1d17-474d-a5de-da00d0861c69",
        "name": "test destination 0",
        "detail": "test detatination 0 detail",
        "data": "test data",
        "status": "done",
        "destination_0": {
            "type": "tel",
            "target": "+15559876543"
        },
        "destination_1": null,
        "destination_2": null,
        "destination_3": null,
        "destination_4": null,
        "try_count_0": 1,
        "try_count_1": 0,
        "try_count_2": 0,
        "try_count_3": 0,
        "try_count_4": 0,
        "tm_create": "2022-04-30T17:52:16.484341Z",
        "tm_update": "2022-04-30T18:02:47.33681Z",
        "tm_delete": "2022-04-30T18:02:47.33681Z"
    }
