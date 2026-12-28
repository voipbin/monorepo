.. _billing-account-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free (reading billing data incurs no charges)
   * **Async:** No. All billing account operations are synchronous and return immediately. The token balance changes asynchronously as services are used.

The Billing Account API shows the plan of your account, its token balance, and the billing ledger. The **account** holds the current balance. The **billings** are ledger entries: each one records a change of the balance and the balance after it.

With the Billing Account API you can:

- Check the plan and the token balance
- See when the tokens are refilled next
- View the billing history as a ledger of transactions


.. _billing-account-cloud-availability:

Availability on voipbin Cloud
-----------------------------
voipbin Cloud is the hosted service at ``api.voipbin.net``, for trying VoIPBin. It comes with the Free plan. To use PSTN calls, SMS, MMS, email or normal (real) phone numbers, run VoIPBin on your own server with your own carrier and providers (see :ref:`Installation <self-hosting-main>`). The API is the same. For questions about an existing Cloud account, write to support@voipbin.net.

.. list-table::
   :header-rows: 1

   * - Where
     - What you get
   * - voipbin Cloud
     - The Free plan: 100 tokens every month for virtual number calls, text-to-speech and recording, and up to 5 free virtual numbers (``+899`` prefix). Calls to extensions and SIP addresses use no tokens, but the account needs tokens left to start one.
   * - Self-hosted installation
     - No license fee and no charge by VoIPBin. PSTN calls, SMS, MMS and email go through the carrier and the providers that you connect, and they charge you directly.

**Customers of a self-hosted installation**

The guided install (``sudo ./voipbin install``) does the three steps below for its first customer. A customer that you create later through the API or the signup starts on the Free plan, its identity is not verified, and it cannot call or message phone numbers yet. PSTN calls, SMS and MMS need the three steps below. Email, and ordering a normal number with ``POST /numbers``, need steps 1 and 2. You can register a number that you already have at your carrier right away, but do step 1 to keep it. On the Free plan, the number renewal removes the number from VoIPBin about 28 days after the registration.

1. Plan. Removes the limits of the customer, and is needed for SMS, MMS, email, ordering normal numbers and keeping the numbers that you register. ``<billing-account-id>`` is the ``billing_account_id`` of the customer.

   .. code::

       docker exec voipbin-billing-mgr /app/bin/billing-control account update-plan-type --id <billing-account-id> --plan-type unlimited

2. Identity. Needed for outgoing PSTN calls, SMS, MMS, email and ordering normal numbers.

   .. code::

       docker exec voipbin-customer-mgr /app/bin/customer-control customer set-identity-verification --id <customer-id> --status verified

3. Allowed countries. Set ``destination_whitelist`` in the outbound config of the customer (see :ref:`OutboundConfig Overview <outbound-config-overview>`). Without it, every PSTN call, SMS and MMS is refused. An admin of the customer sets it with ``PUT /outbound_config``, and a project super admin with ``PUT /outbound_configs/{id}``.

Emails are always sent from ``service@voipbin.net``. This address, and the Mailgun domain, cannot be changed on a self-hosted installation, so your email provider has to accept this sender. Check this first: providers usually accept only a domain that you own.


How Billing Works
-----------------
The plan gives the account a number of tokens every month. Virtual number calls, text-to-speech and recording use tokens. Calls to extensions and SIP addresses use none.

When the tokens are used up, new calls and recordings can be refused until the next refill. The ``tm_next_topup`` field of the account shows when that is.

**Token Refill**

1. On the first day of each month (UTC), ``balance_token`` is set to the monthly tokens of the plan. Unused tokens are not carried over.
2. ``tm_last_topup`` and ``tm_next_topup`` are updated.
3. The ledger gets an entry with ``transaction_type: top_up`` and ``reference_type: monthly_allowance``.


Plan Tiers
----------
The plan sets the monthly tokens and how many resources the account can create. New accounts start on the **free** plan.

.. list-table::
   :header-rows: 1

   * - Resource
     - Free
   * - Tokens per month
     - 100
   * - Extensions
     - 5
   * - Agents
     - 5
   * - Queues
     - 2
   * - Conferences
     - 2
   * - Trunks
     - 1
   * - Virtual Numbers
     - 5

- When a limit is reached, further creation of that resource type is denied.
- The plan is returned in the ``plan_type`` field of the billing account.
- On a self-hosted installation, the operator can remove the limits of a customer (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).


.. _billing-account-rate-structure:

Rate Structure
--------------
Tokens are counted per minute, rounded up to the next whole minute.

.. list-table::
   :header-rows: 1

   * - Service
     - Tokens
     - Unit
   * - Virtual number calls
     - 1 token
     - Per minute
   * - Text-to-speech (Speaking sessions)
     - 3 tokens
     - Per minute
   * - Recording
     - 3 tokens
     - Per minute
   * - Calls to extensions and SIP addresses
     - Free
     - No charge

PSTN calls, SMS, MMS and email do not use tokens. On a self-hosted installation, your carrier and your providers charge you for them at their own prices.

**Examples**

::

    Virtual number call, 2 minutes 15 seconds:
    +--------------------------------------------+
    | 2 min 15 sec -> 3 minutes (rounded up)     |
    | Tokens: 3 x 1 = 3                          |
    | Ledger entry: amount_token: -3             |
    +--------------------------------------------+

    Text-to-speech, 1 minute 15 seconds:
    +--------------------------------------------+
    | 1 min 15 sec -> 2 minutes (rounded up)     |
    | Tokens: 2 x 3 = 6                          |
    | Ledger entry: amount_token: -6             |
    +--------------------------------------------+

    Monthly refill (Free plan):
    +--------------------------------------------+
    | Ledger entry:                              |
    |   transaction_type: top_up                 |
    |   reference_type: monthly_allowance        |
    |   amount_token: +100                       |
    |   balance_token_snapshot: 100              |
    +--------------------------------------------+


Managing Balance
----------------

**Check Balance**

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/billing_account?token=<token>'

**Response:**

.. code::

    {
        "id": "62918cd8-0cd7-11ee-8571-b738bed3a5c4",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "My Account",
        "detail": "",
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

``balance_token`` is the number of tokens left. See :ref:`Billing account struct <billing_account-struct>` for every field.

.. note:: **AI Implementation Hint**

   The ``status`` field is not present in the response of the self-service ``GET /billing_account`` (singular) endpoint. It is only visible to ``ProjectSuperAdmin`` accounts via the admin-only ``GET /billing_accounts`` (plural) or ``GET /billing_accounts/{id}`` endpoints, which return the extended admin representation.

**Account Status Values (Admin Only)**

The ``status`` field, returned only by the admin ``/billing_accounts`` endpoints, indicates the account's operational state:

* ``active``: Account is operational and can use services.
* ``frozen``: Account is suspended. Services are denied until reactivated.
* ``deleted``: Account has been deleted.

**View Billing Ledger**

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/billings?token=<token>&page_size=10'

Returns a paginated list of ledger entries. See :ref:`Billing struct <billing-struct-billing>` for the fields and their values.


Common Scenarios
----------------

**Monthly token usage**

::

    Free plan, 100 tokens:
    +--------------------------------------------+
    | Week 1:                                    |
    | - 10 virtual number calls (3 min) = 30     |
    | - 2 text-to-speech sessions (5 min) = 30   |
    | balance_token: 40                          |
    |                                            |
    | Week 2:                                    |
    | - 20 virtual number calls (2 min) = 40     |
    | balance_token: 0                           |
    |                                            |
    | Until tm_next_topup:                       |
    | - new calls and recordings can be refused  |
    +--------------------------------------------+


Best Practices
--------------

- Check ``balance_token`` before a test that makes many calls.
- Check ``tm_next_topup`` for the next refill if the tokens are used up early.
- Review the ledger to see which service used the tokens.


Troubleshooting
---------------

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Calls or recordings are refused
     - Check ``balance_token``. When it is 0, virtual number calls, calls to extensions and SIP addresses, and recording work again after the monthly refill (``tm_next_topup``).
   * - PSTN calls, SMS, MMS or email are refused
     - They do not use tokens, so the refill does not help. Run VoIPBin on your own server with your own carrier and providers. On a self-hosted installation, the operator prepares the customer in three steps (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
   * - Tokens used up early
     - Review the ledger for usage patterns. Each call is rounded up to the next whole minute.
   * - Balance not updating
     - Usage is recorded when the call, the text-to-speech session or the recording ends. Check the ledger for recent entries.


Related Documentation
---------------------

- :ref:`Customer Overview <customer-overview>` - Account management
- :ref:`Call Overview <call-overview>` - Voice calls
- :ref:`Message Overview <message-overview>` - SMS and MMS
- :ref:`Number Overview <number-overview>` - Phone numbers
