.. _billing_account-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before using the billing account, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`). The admin endpoints under ``/billing_accounts`` (plural) need a project super admin token; an access key does not work for them.
* (For customer admin users) No billing account ID is needed. The ``GET /v1.0/billing_account`` endpoint (singular, no ID) auto-resolves the billing account from your authenticated session.
* (For project super admins only) The billing account ID (UUID) is needed for admin endpoints like ``GET /v1.0/billing_accounts/{id}`` (plural, with ID).

Check Account Balance
----------------------

**Get Billing Account:**

The ``/billing_account`` endpoint (singular, no ID) auto-resolves the billing account from your authenticated session.

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/billing_account?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "62918cd8-0cd7-11ee-8571-b738bed3a5c4",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "Primary Account",
        "detail": "Main billing account",
        "plan_type": "free",
        "plan_status": "active",
        "balance_credit": 0,
        "balance_token": 70,
        "payment_type": "prepaid",
        "payment_method": "",
        "tm_last_topup": "2024-01-01T00:00:00Z",
        "tm_next_topup": "2024-02-01T00:00:00Z",
        "tm_create": "2024-01-01T00:00:00Z",
        "tm_update": "2024-01-15T10:30:00Z",
        "tm_delete": null
    }

``balance_token`` is the number of tokens left. ``tm_next_topup`` is the time of the next monthly refill.

**List All Billing Accounts (Project Admin Only):**

This endpoint uses the admin-only ``/billing_accounts`` (plural) path and requires project super admin permissions.

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/billing_accounts?token=<YOUR_AUTH_TOKEN>'

    {
        "result": [
            {
                "id": "62918cd8-0cd7-11ee-8571-b738bed3a5c4",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "name": "Primary Account",
                "detail": "Main billing account",
                "plan_type": "free",
                "plan_status": "active",
                "balance_credit": 0,
                "balance_token": 70,
                "payment_type": "prepaid",
                "payment_method": "",
                "tm_last_topup": "2024-01-01T00:00:00Z",
                "tm_next_topup": "2024-02-01T00:00:00Z",
                "tm_create": "2024-01-01T00:00:00Z",
                "tm_update": "2024-01-15T10:30:00Z",
                "tm_delete": null
            }
        ],
        "next_page_token": "2024-01-01T00:00:00.000000Z"
    }

.. note:: **AI Implementation Hint**

   Regular customer users should use ``GET /v1.0/billing_account`` (singular, no ID) to retrieve their own billing account. The plural ``/billing_accounts`` endpoint is restricted to project super admins.

Update Billing Account Basic Info
-----------------------------------

Update the display name and detail of your billing account. Requires ``CustomerAdmin`` permission.

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/billing_account?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "Production Account",
            "detail": "Main billing account for production services"
        }'

    {
        "id": "62918cd8-0cd7-11ee-8571-b738bed3a5c4",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "Production Account",
        "detail": "Main billing account for production services",
        "plan_type": "free",
        "plan_status": "active",
        "balance_credit": 0,
        "balance_token": 70,
        "payment_type": "prepaid",
        "payment_method": "",
        "tm_last_topup": "2024-01-01T00:00:00Z",
        "tm_next_topup": "2024-02-01T00:00:00Z",
        "tm_create": "2024-01-01T00:00:00Z",
        "tm_update": "2024-01-15T10:30:00Z",
        "tm_delete": null
    }

Admin: Get and Update a Specific Billing Account
----------------------------------------------------

Project super admins can retrieve or update any billing account by ID using the plural ``/billing_accounts`` path.

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/billing_accounts/62918cd8-0cd7-11ee-8571-b738bed3a5c4?token=<YOUR_ADMIN_TOKEN>'

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/billing_accounts/62918cd8-0cd7-11ee-8571-b738bed3a5c4?token=<YOUR_ADMIN_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "Renamed Account",
            "detail": "Updated by admin"
        }'

Check Tokens Before a Call
---------------------------

A virtual number call uses 1 token per minute, rounded up. For all rates, see :ref:`Rate Structure <billing-account-rate-structure>`.

**Python Example:**

.. code::

    import math
    import requests

    def has_tokens_for(minutes):
        account = requests.get(
            "https://api.voipbin.net/v1.0/billing_account",
            params={"token": "<YOUR_AUTH_TOKEN>"},
        ).json()

        needed = math.ceil(minutes)  # 1 token per minute, rounded up
        left = account["balance_token"]
        print(f"needed: {needed}, left: {left}, next refill: {account['tm_next_topup']}")
        return left >= needed

    has_tokens_for(10)

**Node.js Example:**

.. code::

    async function hasTokensFor(minutes) {
        const url = 'https://api.voipbin.net/v1.0/billing_account?token=<YOUR_AUTH_TOKEN>';
        const account = await (await fetch(url)).json();

        const needed = Math.ceil(minutes);  // 1 token per minute, rounded up
        console.log(`needed: ${needed}, left: ${account.balance_token}, next refill: ${account.tm_next_topup}`);
        return account.balance_token >= needed;
    }

    hasTokensFor(10);

Review the Billing Ledger
--------------------------

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/billings?token=<YOUR_AUTH_TOKEN>&page_size=10'

``amount_token`` is negative for usage and positive for the monthly refill. ``reference_type`` and ``reference_id`` name the call, the text-to-speech session or the recording that used the tokens. See :ref:`Billing struct <billing-struct-billing>` for an example entry.

Troubleshooting
---------------

* **402 Payment Required**, reason ``INSUFFICIENT_BALANCE``:
    * **Cause:** The account has no tokens left to start a call, or its plan does not cover an MMS with media.
    * **Fix:** Virtual number calls and calls to extensions work again after the monthly refill (``tm_next_topup``). For PSTN calls, SMS, MMS and email, run VoIPBin on your own server. On a self-hosted installation, the operator changes the plan of the customer. See :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`.

* **More tokens used than expected:**
    * **Cause:** Each call, text-to-speech session and recording is rounded up to the next whole minute.
    * **Fix:** Review the ledger with ``GET /billings``.

For more information about billing account management, see :ref:`Billing Account Overview <billing-account-overview>`.
