.. _outbound-config-overview:

OutboundConfig Overview
=======================

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free (no billing impact)
   * **Async:** No

OutboundConfig controls per-customer outbound call behaviour:

- ``destination_whitelist`` — ISO 3166 alpha-2 country codes permitted for outbound PSTN calls and for outbound SMS/MMS messages. **Always enforced** — an empty list denies all PSTN calls and all SMS/MMS messages. Customers must populate this before making any outbound PSTN call or sending any SMS/MMS message. A customer that has no OutboundConfig at all is denied as well. A message is checked for every destination, whichever way it is sent (``POST /messages``, a conversation or case reply, the ``message_send`` flow action or the ``send_message`` AI tool); if one destination is not allowed, the whole request is rejected and nothing is sent or charged. The codes are stored in lowercase (``"US"`` is saved as ``"us"``) and compared exactly, so a list that was saved with uppercase codes before this behavior existed must be saved again with ``PUT``.
- ``codecs`` — Comma-separated codec preference list applied to **SIP outgoing calls** (e.g. ``PCMU,PCMA,G729``). Empty string = server default. **Not applied to PSTN calls** — PSTN trunks negotiate codecs directly with the carrier via SDP.
- ``default_outgoing_source_number_id`` — Fallback source number used when an outgoing call is placed without a valid customer-owned source (e.g., a SIP caller dialling out, or a missing/non-E.164 source). It is also the source of a message sent without a ``source`` (``POST /messages``, the ``message_send`` flow action and the ``send_message`` AI tool); a message with an invalid ``source`` is rejected and never falls back to it. Must be the UUID of a normal active number owned by the same customer; ``00000000-0000-0000-0000-000000000000`` disables the fallback so such calls and messages are rejected.

There is exactly one OutboundConfig per customer. It is **automatically created** (with an empty ``destination_whitelist``) when a customer account is created through the API (customer creation and signup). A customer that was created in another way, for example by an installer or an operator command, has no OutboundConfig: ``GET`` and ``PUT`` on ``/v1.0/outbound_config`` return ``404`` and PSTN calls and SMS/MMS messages are denied until one is created with ``POST /v1.0/outbound_configs``. All outbound PSTN calls and SMS/MMS messages remain blocked until the customer populates ``destination_whitelist``.

API endpoints follow the billing-account pattern — singular path for self-service, plural path for admin:

* ``GET https://api.voipbin.net/v1.0/outbound_config`` — Retrieve own OutboundConfig (authenticated customer, no ID required). Requires ``PermissionCustomerAdmin``.
* ``PUT https://api.voipbin.net/v1.0/outbound_config`` — Update own OutboundConfig (authenticated customer, no ID required). Requires ``PermissionCustomerAdmin``.
* ``GET https://api.voipbin.net/v1.0/outbound_configs`` — ``ProjectSuperAdmin`` only: list all configs (optionally filtered by ``customer_id``).
* ``GET https://api.voipbin.net/v1.0/outbound_configs/{id}`` — ``ProjectSuperAdmin`` only: get by ID.
* ``PUT https://api.voipbin.net/v1.0/outbound_configs/{id}`` — ``ProjectSuperAdmin`` only: update by ID.
* ``DELETE https://api.voipbin.net/v1.0/outbound_configs/{id}`` — ``ProjectSuperAdmin`` only: delete by ID.
* ``POST https://api.voipbin.net/v1.0/outbound_configs`` — ``ProjectSuperAdmin`` only: create the OutboundConfig of the **calling user's own customer** (for cases where auto-create did not fire). The customer is always the caller's customer; the body cannot name another one. A second ``POST`` for the same customer fails because there is exactly one OutboundConfig per customer: use ``PUT`` to change it.

.. note::

   **Deploy-day behaviour:** The Alembic migration ``b43193683818`` automatically creates an empty OutboundConfig for every active customer that does not yet have one. After migration, every customer will have a row with an empty ``destination_whitelist``, meaning all outbound PSTN calls and SMS/MMS messages remain blocked until the customer explicitly populates ``destination_whitelist``. No manual intervention is required.

.. note:: **AI Implementation Hint**

   Before placing an outbound PSTN call or sending an SMS/MMS message on behalf of a customer, verify the destination country is in ``destination_whitelist``. If not, add it via ``PUT https://api.voipbin.net/v1.0/outbound_config`` before attempting the call or the message. A missing or empty whitelist causes a ``403 Forbidden`` with the reason ``DESTINATION_NOT_WHITELISTED``.

Troubleshooting
---------------

* **403 Forbidden**, reason ``DESTINATION_NOT_WHITELISTED``:
    * **Cause:** Destination country not in ``destination_whitelist``, the whitelist is empty, the customer has no OutboundConfig, or the country of the destination number could not be determined. It is returned by ``POST /calls`` for ``tel`` destinations and by ``POST /messages`` (SMS and MMS) for every destination.
    * **Fix:** Check the destination number, then add the country code via ``PUT https://api.voipbin.net/v1.0/outbound_config`` with ``{"destination_whitelist": ["us", "gb"]}``.

* **403 Forbidden**, reason ``IDENTITY_VERIFICATION_REQUIRED``:
    * **Cause:** The customer identity is not verified. Calls to phone numbers (``tel``) need a verified customer.
    * **Fix:** PSTN calls are for a self-hosted installation. The installer prepares a verified customer; for a customer created later, the operator sets the status (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).

* **403 Forbidden**, reason ``CUSTOMER_NOT_ACTIVE``:
    * **Cause:** The customer account is not active.

* **402 Payment Required**, reason ``INSUFFICIENT_BALANCE``:
    * **Cause:** The balance of the customer is not enough for the call.
    * **Fix:** Virtual number calls and calls to extensions work again after the monthly token refill (``tm_next_topup``). PSTN calls, SMS, MMS and email do not use tokens: for them, run VoIPBin on your own server. On a self-hosted installation, the operator changes the plan of the customer (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).

* **409 Conflict**, reason ``NO_ROUTE_AVAILABLE``:
    * **Cause:** No provider route exists for the destination country, neither for the customer nor as a system default.
    * **Fix:** Create a provider and a route for the destination country.

* **403 Forbidden** ``SOURCE_NOT_OWNED``, **400 Bad Request** ``SOURCE_REQUIRED``, **409 Conflict** ``DEFAULT_SOURCE_INVALID``:
    * **Cause:** The ``source`` of the call is not an active normal number of the customer, and no valid ``default_outgoing_source_number_id`` can replace it. ``SOURCE_NOT_OWNED`` is returned when a source was given, ``SOURCE_REQUIRED`` when none was given, and ``DEFAULT_SOURCE_INVALID`` when the default number is configured but is not valid.
    * **Fix:** Use a number of the customer as ``source``, or set ``default_outgoing_source_number_id`` to one.

* **503 Service Unavailable**, reasons ``OUTBOUND_CONFIG_UNAVAILABLE`` and ``BILLING_UNAVAILABLE``:
    * **Cause:** The OutboundConfig or the balance of the customer could not be read, so the call is refused (fail closed).
    * **Fix:** Retry after a short delay.

* **404 Not Found** on ``GET /v1.0/outbound_config``:
    * **Cause:** No OutboundConfig has been created for this customer yet.
    * **Fix:** Create it with ``POST https://api.voipbin.net/v1.0/outbound_configs`` (``ProjectSuperAdmin``), or contact support. An OutboundConfig is auto-created only when the customer is created through the API.
