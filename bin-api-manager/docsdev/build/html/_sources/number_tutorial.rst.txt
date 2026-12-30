.. _number-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before working with numbers, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`). ``POST /numbers/renew`` needs a project super admin token; an access key does not work for it.
* (For provisioning) A valid number from the available inventory. Search available numbers via ``GET /available_numbers``.
* (For flow assignment) A flow ID (UUID). Create one via ``POST /flows`` or obtain from ``GET /flows``.

.. note:: **AI Implementation Hint**

   All phone numbers must be in E.164 format: start with ``+``, followed by country code and number, no dashes or spaces. For example, ``+15551234567`` (US) or ``+821012345678`` (Korea). Virtual numbers always use the ``+899`` prefix (e.g., ``+899100000001``).

Get list of available numbers
-----------------------------

Example

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/available_numbers?token=<YOUR_AUTH_TOKEN>&country_code=US&page_size=5'

    {
    "result": [
        {
            "number": "+12182558711",
            "country": "US",
            "region": "MN",
            "postal_code": "",
            "features": [
                "emergency",
                "fax",
                "voice",
                "sms",
                "mms"
            ]
        },
        ...
    ]
    }



Get list of available virtual numbers
-------------------------------------

Example

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/available_numbers?token=<YOUR_AUTH_TOKEN>&type=virtual&page_size=5'

    {
    "result": [
        {
            "number": "+899100000001",
            "country": "899",
            "region": "",
            "postal_code": "",
            "features": [
                "voice"
            ]
        },
        ...
    ]
    }


Create virtual number
---------------------

Virtual numbers use the +899 prefix and do not require a provider purchase. Set ``type`` to ``virtual``: without it the request is for a normal number and is refused.

Example

.. code::

    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/numbers?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "number": "+899100000001",
        "type": "virtual"
    }'

    {
        "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "number": "+899100000001",
        "type": "virtual",
        "call_flow_id": "00000000-0000-0000-0000-000000000000",
        "message_flow_id": "00000000-0000-0000-0000-000000000000",
        "name": "",
        "detail": "",
        "status": "active",
        "t38_enabled": false,
        "emergency_enabled": false,
        "metadata": {
            "rtp_debug": false
        },
        "tm_purchase": null,
        "tm_renew": null,
        "tm_create": "2024-01-15T10:30:00Z",
        "tm_update": null,
        "tm_delete": null
    }


Get list of numbers
-------------------------

Example

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/numbers?token=<YOUR_AUTH_TOKEN>&page_size=10'

    {
        "result": [
            {
                "id": "b7ee1086-fcbc-4f6f-96e5-7f9271e25279",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "number": "+16062067563",
                "type": "normal",
                "call_flow_id": "00000000-0000-0000-0000-000000000000",
                "message_flow_id": "00000000-0000-0000-0000-000000000000",
                "name": "",
                "detail": "",
                "status": "active",
                "t38_enabled": true,
                "emergency_enabled": false,
                "metadata": {
                    "rtp_debug": false
                },
                "tm_purchase": "2021-03-03T06:34:09Z",
                "tm_renew": "2021-03-03T06:34:09Z",
                "tm_create": "2021-03-03T06:34:09.733751Z",
                "tm_update": null,
                "tm_delete": null
            },
            {
                "id": "d5532488-0b2d-11eb-b18c-172ab8f2d3d8",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "number": "+16195734778",
                "type": "normal",
                "call_flow_id": "decc2634-0b2a-11eb-b38d-87a8f1051188",
                "message_flow_id": "00000000-0000-0000-0000-000000000000",
                "name": "",
                "detail": "",
                "status": "active",
                "t38_enabled": false,
                "emergency_enabled": false,
                "metadata": {
                    "rtp_debug": false
                },
                "tm_purchase": "2020-10-11T01:00:00.000001Z",
                "tm_renew": "2020-10-11T01:00:00.000001Z",
                "tm_create": "2020-10-11T01:00:00.000001Z",
                "tm_update": null,
                "tm_delete": null
            }
        ],
        "next_page_token": "2020-10-11T01:00:00.000001Z"
    }


Get detail of number
--------------------

Example

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/numbers/d5532488-0b2d-11eb-b18c-172ab8f2d3d8?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "d5532488-0b2d-11eb-b18c-172ab8f2d3d8",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "number": "+16195734778",
        "type": "normal",
        "call_flow_id": "decc2634-0b2a-11eb-b38d-87a8f1051188",
        "message_flow_id": "00000000-0000-0000-0000-000000000000",
        "name": "",
        "detail": "",
        "status": "active",
        "t38_enabled": false,
        "emergency_enabled": false,
        "metadata": {
            "rtp_debug": false
        },
        "tm_purchase": "2020-10-11T01:00:00.000001Z",
        "tm_renew": "2020-10-11T01:00:00.000001Z",
        "tm_create": "2020-10-11T01:00:00.000001Z",
        "tm_update": null,
        "tm_delete": null
    }

Delete number
-------------

Example

.. code::

    $ curl -k --location --request DELETE 'https://api.voipbin.net/v1.0/numbers/b7ee1086-fcbc-4f6f-96e5-7f9271e25279?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "b7ee1086-fcbc-4f6f-96e5-7f9271e25279",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "number": "+16062067563",
        "type": "normal",
        "call_flow_id": "00000000-0000-0000-0000-000000000000",
        "message_flow_id": "00000000-0000-0000-0000-000000000000",
        "name": "",
        "detail": "",
        "status": "deleted",
        "t38_enabled": true,
        "emergency_enabled": false,
        "metadata": {
            "rtp_debug": false
        },
        "tm_purchase": "2021-03-03T06:34:09Z",
        "tm_renew": "2021-03-03T06:34:09Z",
        "tm_create": "2021-03-03T06:34:09.733751Z",
        "tm_update": "2021-03-03T06:52:53.848439Z",
        "tm_delete": "2021-03-03T06:52:53.848439Z"
    }

Update number metadata
----------------------

Update per-number configuration flags. Requires ``CustomerAdmin`` or ``CustomerManager`` permission.

.. note:: **AI Implementation Hint**

   The ``rtp_debug`` flag enables RTP packet capture (PCAP) for incoming calls to this specific number.
   It is OR'd with the customer-level ``rtp_debug`` flag -- if either is ``true``, capture is enabled.
   Use this when you need to debug audio issues on a specific number without enabling capture for all customer calls.
   Disable after debugging to reduce storage usage.

Example

.. code::

    $ curl -k --location --request PUT 'https://api.voipbin.net/v1.0/numbers/d5532488-0b2d-11eb-b18c-172ab8f2d3d8/metadata?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "rtp_debug": true
    }'

    {
        "id": "d5532488-0b2d-11eb-b18c-172ab8f2d3d8",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "number": "+16195734778",
        "type": "normal",
        "call_flow_id": "decc2634-0b2a-11eb-b38d-87a8f1051188",
        "message_flow_id": "00000000-0000-0000-0000-000000000000",
        "name": "Support Line",
        "detail": "",
        "status": "active",
        "t38_enabled": false,
        "emergency_enabled": false,
        "metadata": {
            "rtp_debug": true
        },
        "tm_purchase": "2020-10-11T01:00:00.000001Z",
        "tm_renew": "2020-10-11T01:00:00.000001Z",
        "tm_create": "2020-10-11T01:00:00.000001Z",
        "tm_update": "2026-03-12T10:30:00Z",
        "tm_delete": null
    }

Create number
-------------

.. note:: **AI Implementation Hint**

   ``POST /numbers`` with a normal (non-virtual) number orders the number from a real number provider, which charges you for it. To use a normal number, run VoIPBin on your own server with your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`). For development and testing, use virtual numbers (``+899`` prefix, ``"type": "virtual"``) instead. Virtual numbers are free and do not require provider involvement. The number of virtual numbers is limited by your plan. A normal number needs a customer whose identity verification is complete. Without it the request is refused with ``403 IDENTITY_VERIFICATION_REQUIRED``.

Example

.. code::

    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/numbers?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "number": "+16062067563"
    }'

    {
        "id": "b7ee1086-fcbc-4f6f-96e5-7f9271e25279",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "number": "+16062067563",
        "type": "normal",
        "call_flow_id": "00000000-0000-0000-0000-000000000000",
        "message_flow_id": "00000000-0000-0000-0000-000000000000",
        "name": "",
        "detail": "",
        "status": "active",
        "t38_enabled": true,
        "emergency_enabled": false,
        "metadata": {
            "rtp_debug": false
        },
        "tm_purchase": "2021-03-03T18:41:23Z",
        "tm_renew": "2021-03-03T18:41:23Z",
        "tm_create": "2021-03-03T18:41:24.657788Z",
        "tm_update": null,
        "tm_delete": null
    }

Update number
-------------

Update the number's name, detail, and flow assignments. All four fields are optional. An omitted field keeps its current value.

Example

.. code::

    $ curl -k --location --request PUT 'https://api.voipbin.net/v1.0/numbers/d5532488-0b2d-11eb-b18c-172ab8f2d3d8?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "call_flow_id": "decc2634-0b2a-11eb-b38d-87a8f1051188",
        "message_flow_id": "00000000-0000-0000-0000-000000000000",
        "name": "Support Line",
        "detail": "Primary inbound number for customer support"
    }'

    {
        "id": "d5532488-0b2d-11eb-b18c-172ab8f2d3d8",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "number": "+16195734778",
        "type": "normal",
        "call_flow_id": "decc2634-0b2a-11eb-b38d-87a8f1051188",
        "message_flow_id": "00000000-0000-0000-0000-000000000000",
        "name": "Support Line",
        "detail": "Primary inbound number for customer support",
        "status": "active",
        "t38_enabled": false,
        "emergency_enabled": false,
        "metadata": {
            "rtp_debug": false
        },
        "tm_purchase": "2020-10-11T01:00:00.000001Z",
        "tm_renew": "2020-10-11T01:00:00.000001Z",
        "tm_create": "2020-10-11T01:00:00.000001Z",
        "tm_update": "2026-03-12T10:35:00Z",
        "tm_delete": null
    }

Update number flow IDs
-----------------------

Update only the ``call_flow_id`` and ``message_flow_id`` of a number without touching its name or detail. An omitted field keeps its current value; use ``00000000-0000-0000-0000-000000000000`` to unassign a flow.

Example

.. code::

    $ curl -k --location --request PUT 'https://api.voipbin.net/v1.0/numbers/d5532488-0b2d-11eb-b18c-172ab8f2d3d8/flow_ids?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "call_flow_id": "decc2634-0b2a-11eb-b38d-87a8f1051188",
        "message_flow_id": "00000000-0000-0000-0000-000000000000"
    }'

    {
        "id": "d5532488-0b2d-11eb-b18c-172ab8f2d3d8",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "number": "+16195734778",
        "type": "normal",
        "call_flow_id": "decc2634-0b2a-11eb-b38d-87a8f1051188",
        "message_flow_id": "00000000-0000-0000-0000-000000000000",
        "name": "Support Line",
        "detail": "",
        "status": "active",
        "t38_enabled": false,
        "emergency_enabled": false,
        "metadata": {
            "rtp_debug": false
        },
        "tm_purchase": "2020-10-11T01:00:00.000001Z",
        "tm_renew": "2020-10-11T01:00:00.000001Z",
        "tm_create": "2020-10-11T01:00:00.000001Z",
        "tm_update": "2026-03-12T10:40:00Z",
        "tm_delete": null
    }

Renew numbers
-------------

Renew the numbers whose ``tm_renew`` is earlier than the provided timestamp. Requires ``ProjectSuperAdmin`` permission; this is an administrative, platform-wide operation rather than a per-customer one. The renewed numbers get the current time as ``tm_renew``. A number whose customer does not have enough balance is deleted instead, and is not in the response. Virtual numbers are not renewed.

Example

.. code::

    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/numbers/renew?token=<YOUR_AUTH_TOKEN>' \
    --header 'Content-Type: application/json' \
    --data-raw '{
        "tm_renew": "2023-02-01T00:00:00Z"
    }'

    [
        {
            "id": "0b266038-844b-11ec-97d8-63ba531361ce",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "number": "+821100000001",
            "type": "normal",
            "call_flow_id": "d157ce07-0360-4cad-9007-c8ab89fccf9c",
            "message_flow_id": "00000000-0000-0000-0000-000000000000",
            "name": "test talk",
            "detail": "simple number for talk flow",
            "status": "active",
            "t38_enabled": false,
            "emergency_enabled": false,
            "metadata": {
                "rtp_debug": false
            },
            "tm_purchase": "2022-02-01T00:00:00Z",
            "tm_renew": "2026-03-12T00:00:00Z",
            "tm_create": "2022-02-01T00:00:00Z",
            "tm_update": "2026-03-12T00:00:00Z",
            "tm_delete": null
        }
    ]
