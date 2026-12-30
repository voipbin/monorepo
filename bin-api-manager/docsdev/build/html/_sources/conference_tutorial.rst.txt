.. _conference-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before working with conferences, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`).
* (Optional) A flow ID (UUID) for ``pre_flow_id``. The flow runs for each participant before the participant joins. ``post_flow_id`` is stored, but not executed. Create one via ``POST /flows`` or obtain from ``GET /flows``.
* (Optional) To add participants, you need an active call. Create one via ``POST /calls`` or obtain from ``GET /calls``.

.. note:: **AI Implementation Hint**

   Conferences are created with ``POST /conferences`` and are in ``progressing`` status right away. Participants do not join via the conference API directly -- they join through flow actions (``conference_join``). To remove a participant, use ``DELETE /conferencecalls/{conferencecall_id}``. To terminate the entire conference, use ``DELETE /conferences/{conference_id}``.

Get list of conferences
-----------------------

Example
+++++++

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/conferences?token=<YOUR_AUTH_TOKEN>'

    {
        "result": [
            {
                "id": "17039950-eab0-421d-a5f5-05acd1ac6801",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "type": "conference",
                "status": "progressing",
                "name": "team standup",
                "detail": "Daily standup conference",
                "pre_flow_id": "00000000-0000-0000-0000-000000000000",
                "post_flow_id": "00000000-0000-0000-0000-000000000000",
                "recording_id": "00000000-0000-0000-0000-000000000000",
                "transcribe_id": "00000000-0000-0000-0000-000000000000",
                "direct_hash": "direct.a1b2c3d4e5f6",
                "tm_end": null,
                "tm_create": "2021-02-04T02:55:39.659316Z",
                "tm_update": "2021-02-04T02:56:07.525985Z",
                "tm_delete": null
            },
            ...
        ],
        "next_page_token": "2021-02-03T09:33:58.077756Z"
    }


Get detail of conference
------------------------

Example
+++++++

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/conferences/0e7112d7-6ddc-47ea-bba5-223a3a55ff79?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "0e7112d7-6ddc-47ea-bba5-223a3a55ff79",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "type": "conference",
        "status": "progressing",
        "name": "team standup",
        "detail": "Daily standup conference",
        "pre_flow_id": "00000000-0000-0000-0000-000000000000",
        "post_flow_id": "00000000-0000-0000-0000-000000000000",
        "recording_id": "00000000-0000-0000-0000-000000000000",
        "transcribe_id": "00000000-0000-0000-0000-000000000000",
        "direct_hash": "direct.b2c3d4e5f6a7",
        "tm_end": null,
        "tm_create": "2021-02-03T10:44:42.163464Z",
        "tm_update": "2021-02-03T10:52:08.488301Z",
        "tm_delete": null
    }


Create a new conference
-----------------------

Example
+++++++

.. code::

    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/conferences?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "type": "conference",
            "name": "test conference",
            "detail": "test conference for example"
        }'

    {
        "id": "85252d7b-777b-4580-9420-4df8c6adfc30",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "type": "conference",
        "status": "progressing",
        "name": "test conference",
        "detail": "test conference for example",
        "pre_flow_id": "00000000-0000-0000-0000-000000000000",
        "post_flow_id": "00000000-0000-0000-0000-000000000000",
        "recording_id": "00000000-0000-0000-0000-000000000000",
        "transcribe_id": "00000000-0000-0000-0000-000000000000",
        "direct_hash": "direct.c3d4e5f6a7b8",
        "tm_end": null,
        "tm_create": "2021-02-04T03:05:57.710583Z",
        "tm_update": null,
        "tm_delete": null
    }

Update a conference
--------------------

.. note:: **AI Implementation Hint**

   ``PUT /conferences/{id}`` updates ``name``, ``detail``, ``data``, ``timeout``, ``pre_flow_id``, and ``post_flow_id``. ``type`` cannot be changed after creation. Fields you omit from the request body keep their current value, so send only the fields you want to change. To clear ``data``, send an empty object (``{}``).

Example
+++++++

.. code::

    $ curl -k --location --request PUT 'https://api.voipbin.net/v1.0/conferences/85252d7b-777b-4580-9420-4df8c6adfc30?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "test conference (renamed)",
            "detail": "updated conference detail",
            "data": {},
            "timeout": 3600,
            "pre_flow_id": "00000000-0000-0000-0000-000000000000",
            "post_flow_id": "00000000-0000-0000-0000-000000000000"
        }'

    {
        "id": "85252d7b-777b-4580-9420-4df8c6adfc30",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "type": "conference",
        "status": "progressing",
        "name": "test conference (renamed)",
        "detail": "updated conference detail",
        "timeout": 3600,
        "pre_flow_id": "00000000-0000-0000-0000-000000000000",
        "post_flow_id": "00000000-0000-0000-0000-000000000000",
        "recording_id": "00000000-0000-0000-0000-000000000000",
        "transcribe_id": "00000000-0000-0000-0000-000000000000",
        "direct_hash": "direct.c3d4e5f6a7b8",
        "tm_end": null,
        "tm_create": "2021-02-04T03:05:57.710583Z",
        "tm_update": "2021-02-04T03:07:12.881204Z",
        "tm_delete": null
    }

Kick the conferencecall from the conference
-------------------------------------------

.. note:: **AI Implementation Hint**

   Kicking is only meaningful for participants whose status is ``joined``. A request for a participant that is still ``joining`` returns an error. If the conferencecall is already ``leaving`` or ``leaved``, ``DELETE /conferencecalls/{id}`` is a no-op: it returns ``200`` with the conferencecall's current (unchanged) state rather than an error. Obtain the conferencecall ID from the conference's ``conferencecall_ids`` array (via ``GET /conferences/{id}``, omitted when nobody has joined) or from ``GET /conferencecalls``.

Example
+++++++

.. code::

    $ curl --location --request DELETE 'https://api.voipbin.net/v1.0/conferencecalls/4833755c-f5d0-4bf2-a101-7d3a7e5e586f?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "4833755c-f5d0-4bf2-a101-7d3a7e5e586f",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "activeflow_id": "d4e5f6a7-b8c9-0123-4567-890abcdef012",
        "conference_id": "99accfb7-c0dd-4a54-997d-dd18af7bc280",
        "reference_type": "call",
        "reference_id": "153c2866-ade0-4a55-a5a7-027e463d9207",
        "status": "leaving",
        "tm_create": "2022-08-09T03:53:49.142446Z",
        "tm_update": "2022-08-09T03:54:10.035297Z",
        "tm_delete": null
    }

Regenerate direct conference hash
----------------------------------

Regenerate the direct hash for a conference. This invalidates the previous SIP URI and creates a new one. If the conference has no existing direct hash, one is created automatically.

.. code::

    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/conferences/99accfb7-c0dd-4a54-997d-dd18af7bc280/direct-hash-regenerate?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "99accfb7-c0dd-4a54-997d-dd18af7bc280",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "type": "conference",
        "status": "progressing",
        "name": "test conference",
        "detail": "test conference for example.",
        "pre_flow_id": "00000000-0000-0000-0000-000000000000",
        "post_flow_id": "00000000-0000-0000-0000-000000000000",
        "recording_id": "00000000-0000-0000-0000-000000000000",
        "transcribe_id": "00000000-0000-0000-0000-000000000000",
        "direct_hash": "direct.b3c4d5e6f7a8",
        "tm_end": null,
        "tm_create": "2022-02-03T06:08:56.672025Z",
        "tm_update": "2022-08-06T19:11:13.040418Z",
        "tm_delete": null
    }

.. note:: **AI Implementation Hint**

   This endpoint requires no request body. The ``direct_hash`` in the response is the new hash (already prefixed with ``direct.``), and the previous hash is permanently invalidated. The direct SIP URI is ``sip:<direct_hash>@sip.voipbin.net``.

Troubleshooting
---------------

* **400 Bad Request:**
    * **Cause:** The request body is not valid JSON, or a field has the wrong JSON type (e.g., ``timeout`` sent as a string).
    * **Fix:** Correct the request body. Always send ``"type": "conference"``. A request without ``type`` is not rejected, but it creates a two-party bridge that ``GET /conferences`` does not list.

* **404 Not Found:**
    * **Cause:** The conference UUID or conferencecall UUID does not exist. A resource of a different customer returns ``403 PERMISSION_DENIED`` instead.
    * **Fix:** Verify the UUID was obtained from ``GET /conferences`` or ``GET /conferencecalls``.

* **Kick request succeeds but participant was already gone:**
    * **Cause:** ``DELETE /conferencecalls/{id}`` was called on a participant whose status was already ``leaving`` or ``leaved``.
    * **Behavior:** This is not an error. The endpoint returns ``200`` with the conferencecall's unchanged current state. Check the returned ``status`` field to confirm whether the kick had any effect.

* **Conference has no participants:**
    * **Cause:** Participants join through flow actions (``conference_join``), not through the conference API.
    * **Fix:** Create a call with a flow containing a ``conference_join`` action that references the conference ID.
