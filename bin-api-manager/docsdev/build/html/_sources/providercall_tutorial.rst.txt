.. _providercall-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before placing a providercall, you need:

* A **platform super-admin** authentication token. Obtain one by logging in as a user with the ``PermissionProjectSuperAdmin`` permission. Customer-tier tokens are rejected with 403.
* A **provider ID** (UUID). Obtain one from ``GET https://api.voipbin.net/v1.0/providers``. Choose a provider from this list. Deleted providers are not listed.
* A **source address** — typically a phone number in E.164 format that the provider's carrier has pre-allowlisted as an acceptable ``From`` / ``P-Asserted-Identity``. Because this endpoint skips the normal customer-ownership check on the source, the admin is trusted to supply a value the provider will accept.
* At least one **destination address** of type ``tel``, in E.164 format. Only ``tel`` destinations go through the provider. ``sip``, ``extension`` and ``agent`` destinations are dialed without it.
* (Optional) A **flow ID** (UUID) from ``GET https://api.voipbin.net/v1.0/flows`` if you want a specific flow to execute after the destination answers.
* (Optional) A list of **inline actions** (see the :ref:`Flow Action struct <flow-struct-action>`) to execute post-answer. A temporary flow is auto-created for the call if you supply actions without a ``flow_id``.

.. note:: **AI Implementation Hint**

   ``POST https://api.voipbin.net/v1.0/providercalls`` creates real, billable outbound calls. One Call record is created per ``tel`` entry in ``destinations``. The calls belong to the admin's own customer, so its balance, identity verification and destination whitelist checks apply. The API request rate limit also applies. Do not call this endpoint in automated CI, because it generates real PSTN traffic.

Place a providercall
--------------------

Send ``provider_id``, ``source`` and at least one destination. Always send ``source``: a request without it fails.

.. code::

    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/providercalls?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "provider_id": "4dbeabd6-f397-4375-95d2-a38411e07ed1",
            "source": {
                "type": "tel",
                "target": "+14155551234"
            },
            "destinations": [
                {
                    "type": "tel",
                    "target": "+821012345678"
                }
            ],
            "anonymous": "auto"
        }'

    {
        "id": "b7d1c0f6-9a2e-4b3f-8e2a-1c7d5b8a9e0f",
        "customer_id": "6a93f71e-8b2d-4e5f-9a1c-2d3e4f5a6b7c",
        "provider_id": "4dbeabd6-f397-4375-95d2-a38411e07ed1",
        "flow_id": "00000000-0000-0000-0000-000000000000",
        "source": {"type": "tel", "target": "+14155551234" },
        "destinations": [{"type": "tel", "target": "+821012345678" }],
        "anonymous": "auto",
        "call_ids": ["9f8e7d6c-5b4a-3c2d-1e0f-abcdef012345"],
        "groupcall_ids": [],
        "tm_create": "2026-04-21T23:15:00Z",
        "tm_update": null,
        "tm_delete": null
    }

Save ``call_ids[0]`` as ``call_id`` and poll it for per-call state.

Place a providercall with inline actions
----------------------------------------

If you want the call to execute a short post-answer sequence (e.g., play a TTS prompt and hang up), supply inline ``actions`` instead of a ``flow_id``. A temporary flow is created for you.

.. code::

    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/providercalls?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "provider_id": "4dbeabd6-f397-4375-95d2-a38411e07ed1",
            "source": {"type": "tel", "target": "+14155551234"},
            "destinations": [{"type": "tel", "target": "+821012345678"}],
            "actions": [
                {"type": "answer"},
                {
                    "type": "talk",
                    "option": {
                        "text": "This is a provider verification call.",
                        "language": "en-US",
                        "gender": "female"
                    }
                },
                {"type": "hangup"}
            ]
        }'

Observe call outcome
--------------------

The ProviderCall record is an audit summary — it does not update as the call progresses. Use the standard call API with each ID in ``call_ids``.

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/calls/9f8e7d6c-5b4a-3c2d-1e0f-abcdef012345?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "9f8e7d6c-5b4a-3c2d-1e0f-abcdef012345",
        "status": "progressing",
        "metadata": {
            "rtp_debug": true,
            "route_provider_ids": ["4dbeabd6-f397-4375-95d2-a38411e07ed1"],
            "skip_source_validation": true
        },
        ...
    }

.. note:: **AI Implementation Hint**

   If the call never reaches ``progressing``, look at ``hangup_reason``. ``failed`` means the provider returned an error such as ``404`` or ``5xx``, or did not respond to the INVITE. ``noanswer`` is also the result when the provider rejects the INVITE with ``401``, ``403`` or ``407``, for example because the source number is not on the provider's allowlist.

Get list of providercalls
-------------------------

Because this endpoint is gated by ``PermissionProjectSuperAdmin`` — a platform-level role — the list is **cross-customer**, not scoped to the authenticated admin's own customer (this matches ``GET /v1.0/providercalls/{id}`` and ``DELETE /v1.0/providercalls/{id}``, which are also not customer-scoped). Optional ``provider_id`` filter narrows to a single provider.

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/providercalls?token=<YOUR_AUTH_TOKEN>&provider_id=4dbeabd6-f397-4375-95d2-a38411e07ed1'

    {
        "result": [
            {
                "id": "b7d1c0f6-9a2e-4b3f-8e2a-1c7d5b8a9e0f",
                "provider_id": "4dbeabd6-f397-4375-95d2-a38411e07ed1",
                "call_ids": ["9f8e7d6c-5b4a-3c2d-1e0f-abcdef012345"],
                ...
            }
        ],
        "next_page_token": "2026-04-21T23:15:00.000000Z"
    }

Get detail of a providercall
----------------------------

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/providercalls/b7d1c0f6-9a2e-4b3f-8e2a-1c7d5b8a9e0f?token=<YOUR_AUTH_TOKEN>'

Delete (soft) a providercall
----------------------------

Removes the audit record from list results. Does **not** affect the underlying Call records.

.. code::

    $ curl -k --location --request DELETE 'https://api.voipbin.net/v1.0/providercalls/b7d1c0f6-9a2e-4b3f-8e2a-1c7d5b8a9e0f?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "b7d1c0f6-9a2e-4b3f-8e2a-1c7d5b8a9e0f",
        "tm_delete": "2026-04-22T00:00:00Z",
        ...
    }


Troubleshooting
---------------

* **403 Forbidden:**
    * **Cause:** Token belongs to a customer-tier user. ProviderCalls require ``PermissionProjectSuperAdmin``.
    * **Fix:** Log in as a platform super-admin. An access key does not work for this endpoint.

* **404 Not Found — provider not found:**
    * **Cause:** The supplied ``provider_id`` does not exist.
    * **Fix:** List providers with ``GET /v1.0/providers`` and choose a current ID.

* **Call immediately hangs up (``hangup_reason: failed``):**
    * **Cause:** The provider returned an error such as ``404`` or ``5xx``, or did not respond. Common reasons: destination unsupported, hostname unreachable.
    * **Fix:** Check the destination format the provider expects. Cross-check the provider's SIP server health via ``GET /v1.0/providers/{id}`` (``health_status`` field).

* **Call reports ``noanswer`` / ``busy``:**
    * **Cause:** The far end did not answer or rejected the call. ``noanswer`` is also reported when the provider itself rejects the INVITE with ``401``, ``403`` or ``407`` (source not on the allowlist, or provider authentication failed).
    * **Fix:** If the call ends right away with ``noanswer``, review the provider's acceptance rules and try a source number the provider is known to accept. Otherwise the provider is usually working and the state of the destination phone is the cause.
