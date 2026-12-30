.. _billing_account-struct:

Struct
======

.. _billing_account-struct-billing_account:

Billing account
---------------

.. code::

    {
        "id": "62918cd8-0cd7-11ee-8571-b738bed3a5c4",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "",
        "detail": "",
        "plan_type": "free",
        "plan_status": "active",
        "balance_credit": 0,
        "balance_token": 70,
        "payment_type": "prepaid",
        "payment_method": "",
        "tm_last_topup": "2024-01-01T00:00:00Z",
        "tm_next_topup": "2024-02-01T00:00:00Z",
        "tm_create": "2013-06-17T00:00:00Z",
        "tm_update": "2023-06-30T19:18:08.466742Z",
        "tm_delete": null
    }

* ``id`` (UUID): The billing account's unique identifier. Returned by ``GET /billing_account``. Project super admins can also use ``GET /billing_accounts`` and ``GET /billing_accounts/{id}``.
* ``customer_id`` (UUID): The customer that owns this billing account. Obtained from the ``id`` field of ``GET /customer``.
* ``name`` (String): The billing account's display name. Optional.
* ``detail`` (String): An optional description of the billing account.
* ``plan_type`` (enum string): The plan tier of the account. Determines resource creation limits and monthly token allocations. Values: ``free``, ``basic``, ``professional``, ``unlimited``. New accounts are ``free``.
* ``plan_status`` (enum string): The account plan status. Values: ``active`` (plan is active and operational), ``canceling`` (plan cancellation has been requested but is not yet effective).
* ``balance_credit`` (Integer, int64): The credit balance, in micros.
* ``balance_token`` (Integer, int64): Current token balance. Virtual number calls, text-to-speech and recording use tokens (see :ref:`Rate Structure <billing-account-rate-structure>`). Refilled every month.
* ``payment_type`` (enum string): The payment type of the account: ``prepaid``, or empty.
* ``payment_method`` (enum string): The payment method of the account: ``credit card``, or empty.
* ``paddle_subscription_id`` (String): Read-only identifier. Omitted from the response when not set.
* ``paddle_customer_id`` (String): Read-only identifier. Omitted from the response when not set.
* ``tm_last_topup`` (string, ISO 8601): Timestamp of the last token refill.
* ``tm_next_topup`` (string, ISO 8601): Timestamp of the next scheduled token refill.
* ``tm_create`` (string, ISO 8601): Timestamp when the billing account was created.
* ``tm_update`` (string, ISO 8601): Timestamp when the billing account was last updated.
* ``tm_delete`` (string, ISO 8601 or null): Timestamp when the billing account was deleted. ``null`` indicates the account is active.

.. note:: **AI Implementation Hint**

   ``tm_delete`` is ``null`` for an active billing account. Check for ``null`` to determine if a billing account is active.

**Admin-Only Fields**

The admin-only ``/billing_accounts`` (plural) endpoints -- which require ``ProjectSuperAdmin`` permission -- return an extended representation that additionally includes:

* ``status`` (enum string): The account's operational status. Values: ``active``, ``frozen``, ``deleted``. Not present in the regular self-service ``GET /billing_account`` (singular) response.

.. _billing_account-struct-billing:

Billing (Ledger Entry)
----------------------

Each billing record is a ledger entry recording a single transaction. A usage entry starts as ``progressing`` and is updated with the final amounts when it changes to ``end``. The ledger tracks both the delta (change in balance) and a post-transaction snapshot.

.. code::

    {
        "id": "69cacd9e-f542-11ee-ab6d-afb3c2c93e56",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "account_id": "62918cd8-0cd7-11ee-8571-b738bed3a5c4",
        "transaction_type": "top_up",
        "status": "end",
        "reference_type": "monthly_allowance",
        "reference_id": "a1b2c3d4-5678-abcd-ef12-345678901234",
        "cost_type": "",
        "usage_duration": 0,
        "billable_units": 0,
        "rate_token_per_unit": 0,
        "rate_credit_per_unit": 0,
        "amount_token": 100,
        "amount_credit": 0,
        "balance_token_snapshot": 100,
        "balance_credit_snapshot": 0,
        "idempotency_key": "b2c3d4e5-6789-bcde-f123-456789012345",
        "tm_billing_start": "2024-01-01T00:00:00Z",
        "tm_billing_end": "2024-01-01T00:00:00Z",
        "tm_create": "2024-01-01T00:00:00Z",
        "tm_update": null,
        "tm_delete": null
    }

* ``id`` (UUID): The unique identifier of this ledger entry. Returned when listing billings via ``GET /billings``.
* ``customer_id`` (UUID): The customer that owns this billing account. Obtained from the ``id`` field of ``GET /customer``.
* ``account_id`` (UUID): The billing account this entry belongs to. Obtained from the ``id`` field of ``GET /billing_account``.
* ``transaction_type`` (enum string): The nature of the transaction. Values: ``usage`` (service usage), ``top_up`` (monthly token refill), ``adjustment`` (manual correction), ``refund``.
* ``status`` (enum string): The billing entry status. Values: ``progressing`` (in progress), ``end`` (completed), ``pending`` (awaiting processing), ``finished`` (finalized).
* ``reference_type`` (enum string): The source of the transaction. See :ref:`Billing's Reference Type <billing-struct-billing-reference-type>` for the complete, authoritative list of values.
* ``reference_id`` (UUID): The ID of the originating resource (e.g., call ID, number ID). Obtained from the ``id`` field of the corresponding resource endpoint (e.g., ``GET /calls/{id}``). For ``sms``, ``mms``, ``email``, ``number_renew`` and ``monthly_allowance`` it is a generated ID, not the ID of the message, email or number.
* ``cost_type`` (enum string): Classification of the billing cost. Values include: ``call_pstn_outgoing``, ``call_pstn_incoming``, ``call_vn``, ``call_extension``, ``call_direct_ext``, ``sms``, ``mms``, ``email``, ``number``, ``number_renew``.
* ``usage_duration`` (Integer): Actual usage duration in seconds (for calls). Not applicable for non-call services.
* ``billable_units`` (Integer): Number of billable units after ceiling rounding (e.g., 135 seconds becomes 3 minutes for call billing).
* ``rate_token_per_unit`` (Integer, int64): Token rate per billable unit.
* ``rate_credit_per_unit`` (Integer, int64): Credit rate per billable unit, in micros.
* ``amount_token`` (Integer, int64): Token delta for this transaction. Negative for usage, positive for the monthly refill.
* ``amount_credit`` (Integer, int64): Credit change of this transaction, in micros.
* ``balance_token_snapshot`` (Integer, int64): The token balance immediately after this transaction was applied.
* ``balance_credit_snapshot`` (Integer, int64): The credit balance after this transaction, in micros.
* ``idempotency_key`` (UUID): Unique key to prevent duplicate billing entries for the same event.
* ``tm_billing_start`` (string, ISO 8601): Timestamp marking the start of the billing period for this transaction.
* ``tm_billing_end`` (string, ISO 8601 or null): Timestamp marking the end of the billing period for this transaction. ``null`` while the entry is ``progressing``.
* ``tm_create`` (string, ISO 8601): Timestamp when this ledger entry was created.
* ``tm_update`` (string, ISO 8601): Timestamp when this ledger entry was last updated.
* ``tm_delete`` (string, ISO 8601 or null): Timestamp when this ledger entry was deleted. ``null`` indicates the entry is active.

.. note:: **AI Implementation Hint**

   ``amount_token`` is signed: a negative value is usage, a positive value is a refill. Call durations are ceiling-rounded to the next whole minute for billing (e.g., 135 seconds = 3 billable minutes).
