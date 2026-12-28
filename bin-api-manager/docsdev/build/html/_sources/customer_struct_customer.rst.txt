.. _customer-struct-customer:

Customer
========

.. _customer-struct-customer-customer:

Customer
--------

.. code::

    {
        "id": "<string>",
        "name": "<string>",
        "detail": "<string>",
        "email": "<string>",
        "phone_number": "<string>",
        "address": "<string>",
        "webhook_method": "<string>",
        "webhook_uri": "<string>",
        "billing_account_id": "<string>",
        "metadata": {
            "rtp_debug": <boolean>
        },
        "email_verified": <boolean>,
        "status": "<string>",
        "identity_verification_status": "<string>",
        "tm_deletion_scheduled": "<string>",
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The customer's unique identifier. Returned when retrieving the customer via ``GET https://api.voipbin.net/v1.0/customer``.
* ``name`` (String, Optional): The display name of the customer organization.
* ``detail`` (String, Optional): An optional description or notes about the customer account.
* ``email`` (String, Optional): The email address associated with the customer account.
* ``phone_number`` (String, Optional): The phone number associated with the customer account.
* ``address`` (String, Optional): The physical or mailing address of the customer.
* ``webhook_method`` (enum string, Optional): The HTTP method used for webhook notifications. One of: ``POST``, ``GET``, ``PUT``, ``DELETE``.
* ``webhook_uri`` (String, Optional): The URI where webhook event notifications are sent for this customer.
* ``billing_account_id`` (UUID, Optional): The default billing account ID for this customer. Obtained from the ``id`` field of ``GET https://api.voipbin.net/v1.0/billing_account``.
* ``metadata`` (Object): Configuration flags for the customer account. Contains:

  - ``rtp_debug`` (Boolean): When ``true``, RTPEngine captures RTP traffic as PCAP files for this customer's calls. Use this to debug audio quality issues (one-way audio, codec problems, jitter). Default is ``false``. Updatable by CustomerAdmin via ``PUT https://api.voipbin.net/v1.0/customer/metadata``.

* ``email_verified`` (Boolean): Whether the customer's email address has been verified. ``true`` if verified, ``false`` otherwise.
* ``identity_verification_status`` (enum string): The customer's identity verification status. Required to get a normal number from a provider, and for outbound PSTN calls, SMS, MMS and email. On a self-hosted installation, the operator sets this status (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`). One of:

  - ``none``: Not yet verified. Default for new customers.
  - ``pending``: Verification in progress.
  - ``verified``: Identity verified. The identity check passes.
  - ``rejected``: Verification failed.

* ``status`` (enum string): The current account status. One of:

  - ``initial``: Account created, pending email verification.
  - ``active``: Normal operation, fully verified.
  - ``frozen``: Deletion scheduled, 30-day grace period (or immediate deletion in progress).
  - ``deleted``: Permanently deleted, PII anonymized.
  - ``expired``: Unverified signup expired. Still not verified once at least 30 days have passed since expiry, the account becomes ``deleted``.

* ``tm_deletion_scheduled`` (String, ISO 8601, nullable): Timestamp when the account is scheduled for permanent deletion. Set when the account transitions to ``frozen`` status. ``null`` if no deletion is scheduled.
* ``tm_create`` (String, ISO 8601): Timestamp when the customer was created.
* ``tm_update`` (String, ISO 8601): Timestamp when the customer was last updated.
* ``tm_delete`` (String, ISO 8601, nullable): Timestamp when the customer was deleted. ``null`` if the customer has not been deleted.

.. note:: **AI Implementation Hint**

   The ``status`` field determines what operations are allowed on the account. Only ``active`` accounts can create resources and make calls. A ``frozen`` account has deletion scheduled but can be recovered by cancelling unregistration before the grace period expires. A ``deleted`` account cannot be recovered -- all PII has been anonymized and all resources cascade-deleted. The ``tm_deletion_scheduled`` field is only set when ``status`` is ``frozen``.

   The ``identity_verification_status`` field gates PSTN operations. ``POST /numbers`` for a non-virtual number and outbound PSTN calls are refused unless the status is ``verified``. New customers default to ``none``. PSTN services are for a self-hosted installation, where the operator sets the status (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).

.. note:: **AI Implementation Hint**

   ``PUT https://api.voipbin.net/v1.0/customer`` and
   ``PUT https://api.voipbin.net/v1.0/customers/{id}`` are true partial
   updates: every field (``name``, ``detail``, ``email``, ``phone_number``,
   ``address``, ``webhook_method``, ``webhook_uri``) is optional, and
   omitting a field leaves its current value unchanged. A full resend of
   every field is never required -- for example,
   ``PUT {"name": "new name"}`` renames the customer and leaves everything
   else (including ``webhook_uri``) exactly as it was. One exception worth
   calling out: ``webhook_method: ""`` and ``webhook_uri: ""`` are valid,
   meaningful values (no webhook method / no webhook target, disabling
   webhook delivery) and are distinct from omitting the field entirely --
   sending an explicit empty string clears the value, while omitting the
   field preserves whatever value the customer already had.

Admin-Only Fields
+++++++++++++++++

The admin-only ``/customers`` (plural) endpoints -- which require ``ProjectSuperAdmin`` permission -- return an extended representation that includes two additional fields not present in the regular ``/customer`` (singular) response:

* ``terms_agreed_version`` (String): Version identifier of the Terms of Service the customer agreed to. Format: ``YYYY-MM-DD`` date string matching a published ToS revision.
* ``terms_agreed_ip`` (String): IPv4 address from which the customer accepted the Terms of Service. Logged for legal compliance and audit trail.

These fields are never returned to regular customer accounts via the singular ``/customer`` endpoints.

Example
+++++++

.. code::

    {
        "id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "Acme Corporation",
        "detail": "Enterprise customer account",
        "email": "admin@acme-corp.com",
        "phone_number": "+15551234567",
        "address": "123 Main St, San Francisco, CA 94105",
        "webhook_method": "POST",
        "webhook_uri": "https://webhooks.acme-corp.com/voipbin",
        "billing_account_id": "a1b2c3d4-5678-90ab-cdef-1234567890ab",
        "metadata": {
            "rtp_debug": false
        },
        "email_verified": true,
        "status": "active",
        "identity_verification_status": "verified",
        "tm_deletion_scheduled": null,
        "tm_create": "2024-01-15T10:30:00Z",
        "tm_update": "2024-06-20T14:22:35Z",
        "tm_delete": null
    }
