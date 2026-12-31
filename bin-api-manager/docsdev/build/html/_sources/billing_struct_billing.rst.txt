.. _billing-struct-billing:

Billing
=======

.. _billing-struct-billing-billing:

Billing
-------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "account_id": "<string>",
        "transaction_type": "<string>",
        "status": "<string>",
        "reference_type": "<string>",
        "reference_id": "<string>",
        "cost_type": "<string>",
        "usage_duration": <number>,
        "billable_units": <number>,
        "rate_token_per_unit": <number>,
        "rate_credit_per_unit": <number>,
        "amount_token": <number>,
        "amount_credit": <number>,
        "balance_token_snapshot": <number>,
        "balance_credit_snapshot": <number>,
        "idempotency_key": "<string>",
        "tm_billing_start": "<string>",
        "tm_billing_end": "<string>",
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": null
    }

* ``id`` (UUID): The billing record's unique identifier. Returned when listing via ``GET /billings``.
* ``customer_id`` (UUID): The customer who owns this billing record. Obtained from the ``id`` field of ``GET /customer``.
* ``account_id`` (UUID): The billing account charged for this transaction. Obtained from the ``id`` field of ``GET /billing_account``.
* ``transaction_type`` (enum string): The type of billing transaction. See :ref:`Transaction Type <billing-struct-billing-transaction-type>`.
* ``status`` (enum string): The billing record's current status. See :ref:`Status <billing-struct-billing-status>`.
* ``reference_type`` (enum string): The type of resource that triggered this billing event. See :ref:`Reference Type <billing-struct-billing-reference-type>`.
* ``reference_id`` (UUID): The ID of the resource that triggered this billing event. For example, a call ID or number ID. For ``sms``, ``mms``, ``email``, ``number_renew`` and ``monthly_allowance`` it is a generated ID, not the ID of the message, email or number.
* ``cost_type`` (enum string): The cost classification for this billing event. See :ref:`Cost Type <billing-struct-billing-cost-type>`.
* ``usage_duration`` (integer): The usage duration in seconds (for time-based billing such as calls).
* ``billable_units`` (integer): The number of billable units consumed.
* ``rate_token_per_unit`` (integer): The token rate charged per billing unit.
* ``rate_credit_per_unit`` (integer): The credit rate per billing unit, in micros.
* ``amount_token`` (integer): The token change of this billing event. Negative for usage, positive for the monthly refill.
* ``amount_credit`` (integer): The credit change of this billing event, in micros.
* ``balance_token_snapshot`` (integer): The token balance after this billing event.
* ``balance_credit_snapshot`` (integer): The credit balance after this billing event, in micros.
* ``idempotency_key`` (UUID): A unique key ensuring this billing event is not duplicated.
* ``tm_billing_start`` (string, ISO 8601): Timestamp when the billable activity started.
* ``tm_billing_end`` (string, ISO 8601, nullable): Timestamp when the billable activity ended. ``null`` while the status is ``progressing``.
* ``tm_create`` (string, ISO 8601): Timestamp when this billing record was created.
* ``tm_update`` (string, ISO 8601): Timestamp of the last update to this billing record.
* ``tm_delete`` (string, ISO 8601, nullable): Timestamp when this billing record was deleted. ``null`` indicates the record is active (not deleted).

.. note:: **AI Implementation Hint**

   ``tm_delete`` is ``null`` for active billing records and only set when the record has been (soft-)deleted. A usage record starts as ``progressing`` and is updated with the final amounts when it changes to ``end``. Billing records are essentially never deleted in normal operation.

.. _billing-struct-billing-transaction-type:

Transaction Type
----------------

All possible values for the ``transaction_type`` field:

============ ===========
Type         Description
============ ===========
usage        A charge for resource usage (calls, SMS, numbers, etc.)
top_up       The monthly token refill
adjustment   A manual balance adjustment
refund       A refund for a previous charge
============ ===========

.. _billing-struct-billing-status:

Status
------

All possible values for the ``status`` field:

============= ===========
Status        Description
============= ===========
progressing   The billing event is in progress (e.g., an active call)
end           The billing event has ended
pending       The billing event is pending processing
finished      The billing event has been fully processed
============= ===========

.. _billing-struct-billing-reference-type:

Reference Type
--------------

All possible values for the ``reference_type`` field:

========================= ===========
Type                      Description
========================= ===========
call                      An outgoing call to a phone number, or an incoming call from a phone number, to a virtual number or to a direct hash
call_extension            Any other call, for example a call to an extension, or the incoming call of an extension that dials a phone number
sms                       An SMS message
mms                       An MMS message (a message with media attachments, a received message that the carrier marks as MMS, or a sent text without media that is longer than one segment)
email                     An email message
number                    A normal phone number
number_renew              The renewal of a normal phone number
speaking                  A speaking session
recording                 A recording session
credit_free_tier          A balance adjustment
monthly_allowance         The monthly token refill
credit_adjustment         A manual balance adjustment
token_adjustment          A manual token balance adjustment
paddle_credit_purchase    A payment record
paddle_subscription       A payment record
paddle_refund             A refund record
========================= ===========

.. _billing-struct-billing-cost-type:

Cost Type
---------

All possible values for the ``cost_type`` field:

====================== ===========
Type                   Description
====================== ===========
""                     No cost type. The record is not a usage record, for example the monthly token refill.
call_pstn_outgoing     Outgoing PSTN call
call_pstn_incoming     Incoming PSTN call
call_vn                Call to a virtual number
call_extension         Call to an extension
call_direct_ext        Direct extension call
sms                    SMS message
mms                    MMS message (a message with media attachments, a received message that the carrier marks as MMS, or a sent text without media that is longer than one segment)
email                  Email message
number                 Normal phone number
number_renew           Renewal of a normal phone number
tts                    Text-to-speech usage
recording              Recording usage
====================== ===========

Example
-------

.. code::

    {
        "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "account_id": "b2c3d4e5-f6a7-8901-bcde-f12345678901",
        "transaction_type": "top_up",
        "status": "end",
        "reference_type": "monthly_allowance",
        "reference_id": "c3d4e5f6-a7b8-9012-cdef-123456789012",
        "cost_type": "",
        "usage_duration": 0,
        "billable_units": 0,
        "rate_token_per_unit": 0,
        "rate_credit_per_unit": 0,
        "amount_token": 100,
        "amount_credit": 0,
        "balance_token_snapshot": 100,
        "balance_credit_snapshot": 0,
        "idempotency_key": "d4e5f6a7-b8c9-0123-defa-234567890123",
        "tm_billing_start": "2024-03-01T00:00:00Z",
        "tm_billing_end": "2024-03-01T00:00:00Z",
        "tm_create": "2024-03-01T00:00:00Z",
        "tm_update": null,
        "tm_delete": null
    }
