.. _customer-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before managing customers, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`). The admin endpoints under ``/customers`` (plural) need a project super admin token; an access key does not work for them.
* (For creation) A project super admin token and an ``email`` that no other customer or agent uses.
* (Optional) A webhook URI to receive event notifications for the customer.

.. note:: **AI Implementation Hint**

   Customer creation and deletion through ``/customers`` require ``ProjectSuperAdmin`` permission. There is no ``password`` field. When a customer is created, a default admin agent is automatically created for that account. Its username is the customer's email address, and an email with a link to set its password is sent to that address.

Get list of customers
----------------------

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/customers?token=<YOUR_AUTH_TOKEN>'

    {
        "result": [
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
        ],
        "next_page_token": "2024-01-15T10:30:00Z"
    }

Get detail of customer
----------------------

Example

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/customers/5e4a0680-804e-11ec-8477-2fea5968d85b?token=<YOUR_AUTH_TOKEN>'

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

Create a new customer
---------------------

Requires ``ProjectSuperAdmin`` permission. ``name``, ``detail``, ``email``, ``phone_number``, ``address``, ``webhook_method``, and ``webhook_uri`` are all required. There is no ``username``/``password`` field on this endpoint -- agent credentials are created separately via the Agent API (a default admin agent whose username is the customer's email is auto-created for the new customer).

Example

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/customers?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "Test Company",
            "detail": "Test customer account",
            "email": "admin@test-company.com",
            "phone_number": "",
            "address": "",
            "webhook_method": "POST",
            "webhook_uri": "https://webhooks.test-company.com/voipbin"
        }'

    {
        "id": "ff424526-f65d-483f-bc36-3b2357c6c6a9",
        "name": "Test Company",
        "detail": "Test customer account",
        "email": "admin@test-company.com",
        "webhook_method": "POST",
        "webhook_uri": "https://webhooks.test-company.com/voipbin",
        "billing_account_id": "00000000-0000-0000-0000-000000000000",
        "metadata": {
            "rtp_debug": false
        },
        "email_verified": true,
        "status": "active",
        "identity_verification_status": "none",
        "tm_deletion_scheduled": null,
        "tm_create": "2024-03-10T15:57:08Z",
        "tm_update": null,
        "tm_delete": null
    }

Delete customer
---------------

.. note:: **AI Implementation Hint**

   Deleting a customer is a destructive operation that removes the customer account and the resources listed under "What Happens on Permanent Deletion" in :ref:`Customer Overview <customer-overview>`. This cannot be undone. The API returns the deleted customer object with ``tm_delete`` set to the deletion timestamp.

Example

.. code::

    $ curl --location --request DELETE 'https://api.voipbin.net/v1.0/customers/ff424526-f65d-483f-bc36-3b2357c6c6a9?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "ff424526-f65d-483f-bc36-3b2357c6c6a9",
        "name": "Test Company",
        "detail": "Test customer account",
        "email": "admin@test-company.com",
        "webhook_method": "POST",
        "webhook_uri": "https://webhooks.test-company.com/voipbin",
        "billing_account_id": "00000000-0000-0000-0000-000000000000",
        "metadata": {
            "rtp_debug": false
        },
        "email_verified": true,
        "status": "deleted",
        "identity_verification_status": "none",
        "tm_deletion_scheduled": null,
        "tm_create": "2024-03-10T15:57:08Z",
        "tm_update": "2024-03-10T15:59:08Z",
        "tm_delete": "2024-03-10T15:59:08Z"
    }

Update customer metadata
------------------------

Update configuration flags for your customer account, such as enabling RTP debug capture.

.. note:: **AI Implementation Hint**

   The ``rtp_debug`` flag enables RTP packet capture for debugging audio quality issues. Only agents with CustomerAdmin permission can update metadata. Enabling this increases storage usage — disable after debugging.

   To configure outbound codec preferences, set ``codecs`` with ``PUT /outbound_config`` instead of customer metadata.

Example

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/customer/metadata?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "rtp_debug": true
        }'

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
            "rtp_debug": true
        },
        "email_verified": true,
        "status": "active",
        "identity_verification_status": "verified",
        "tm_deletion_scheduled": null,
        "tm_create": "2024-01-15T10:30:00Z",
        "tm_update": "2024-06-20T14:22:35Z",
        "tm_delete": null
    }

Update customer's default billing account
-------------------------------------------

Change the default billing account used for your customer account. Requires ``CustomerAdmin`` permission. The billing account must exist and be validated before the update is applied.

Example

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/customer/billing_account_id?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "billing_account_id": "b8c9d0e1-f2a3-4567-8901-23456789abcd"
        }'

    {
        "id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "Acme Corporation",
        "detail": "Enterprise customer account",
        "email": "admin@acme-corp.com",
        "phone_number": "+15551234567",
        "address": "123 Main St, San Francisco, CA 94105",
        "webhook_method": "POST",
        "webhook_uri": "https://webhooks.acme-corp.com/voipbin",
        "billing_account_id": "b8c9d0e1-f2a3-4567-8901-23456789abcd",
        "metadata": {
            "rtp_debug": false
        },
        "email_verified": true,
        "status": "active",
        "identity_verification_status": "verified",
        "tm_deletion_scheduled": null,
        "tm_create": "2024-01-15T10:30:00Z",
        "tm_update": "2024-06-20T14:31:00Z",
        "tm_delete": null
    }

Admin-only customer operations
-------------------------------

The following endpoints require ``ProjectSuperAdmin`` permission and are intended for platform operators, not regular customer accounts. They act on any customer by ``id`` (obtained from ``GET /customers``) and return the same customer object as the other endpoints, without ``webhook_secret``, which only ``GET /customer`` returns (see :ref:`Customer Struct <customer-struct-customer>`).

**Freeze a customer account (schedule deletion)**

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/customers/5e4a0680-804e-11ec-8477-2fea5968d85b/freeze?token=<YOUR_ADMIN_TOKEN>'

    {
        "id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "status": "frozen",
        "tm_deletion_scheduled": "2024-06-20T14:22:35Z",
        "...": "..."
    }

**Recover a frozen customer account**

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/customers/5e4a0680-804e-11ec-8477-2fea5968d85b/recover?token=<YOUR_ADMIN_TOKEN>'

    {
        "id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "status": "active",
        "tm_deletion_scheduled": null,
        "...": "..."
    }

**Update a customer's billing account ID (admin)**

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/customers/5e4a0680-804e-11ec-8477-2fea5968d85b/billing_account_id?token=<YOUR_ADMIN_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "billing_account_id": "b8c9d0e1-f2a3-4567-8901-23456789abcd"
        }'

**Update a customer's internal metadata (admin)**

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/customers/5e4a0680-804e-11ec-8477-2fea5968d85b/metadata?token=<YOUR_ADMIN_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "rtp_debug": true
        }'

.. note:: **AI Implementation Hint**

   Regular agents (even ``CustomerAdmin``) receive ``403 Permission Denied`` on all ``/customers`` (plural) endpoints. Only accounts with ``ProjectSuperAdmin`` permission may list, create, update, delete, freeze, recover, or manage another customer's billing account or metadata this way. Regular customers use the singular ``/customer`` endpoints instead (``GET /customer``, ``PUT /customer``, ``PUT /customer/metadata``, ``PUT /customer/billing_account_id``), and self-service deletion via ``POST /auth/unregister`` / ``DELETE /auth/unregister``.

Unregister account (schedule deletion)
---------------------------------------

Request account deletion with a 30-day grace period. The account transitions to ``frozen`` status and ``tm_deletion_scheduled`` records the time of the request. The account is deleted once 30 days have passed since that time. Requires ``CustomerAdmin`` permission.

Example

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/auth/unregister' \
        --header 'Content-Type: application/json' \
        --header 'Authorization: Bearer <YOUR_AUTH_TOKEN>' \
        --data-raw '{
            "password": "yourPassword"
        }'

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
        "status": "frozen",
        "identity_verification_status": "verified",
        "tm_deletion_scheduled": "2024-06-20T14:22:35Z",
        "tm_create": "2024-01-15T10:30:00Z",
        "tm_update": "2024-06-20T14:22:35Z",
        "tm_delete": null
    }

Unregister account immediately
------------------------------

Skip the 30-day grace period and permanently delete the account immediately. Send exactly one of ``password`` and ``confirmation_phrase``: ``password`` with a token, or ``confirmation_phrase`` set to ``"DELETE"`` with a token or an access key.

Example with a token. With an access key, leave out the ``Authorization`` header and add ``?accesskey=<your-accesskey>`` to the URL.

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/auth/unregister' \
        --header 'Content-Type: application/json' \
        --header 'Authorization: Bearer <YOUR_AUTH_TOKEN>' \
        --data-raw '{
            "confirmation_phrase": "DELETE",
            "immediate": true
        }'

    {
        "id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "deleted_user_5e4a0680",
        "detail": "Enterprise customer account",
        "email": "deleted_5e4a0680@removed.voipbin.net",
        "webhook_method": "POST",
        "billing_account_id": "a1b2c3d4-5678-90ab-cdef-1234567890ab",
        "metadata": {
            "rtp_debug": false
        },
        "email_verified": true,
        "status": "deleted",
        "identity_verification_status": "verified",
        "tm_deletion_scheduled": "2024-06-20T14:25:00Z",
        "tm_create": "2024-01-15T10:30:00Z",
        "tm_update": "2024-06-20T14:25:00Z",
        "tm_delete": "2024-06-20T14:25:00Z"
    }

.. note:: **AI Implementation Hint**

   Immediate deletion cannot be undone. The resources listed under "What Happens on Permanent Deletion" in :ref:`Customer Overview <customer-overview>` are then deleted in the background. PII is anonymized: ``name`` and ``email`` are replaced with generated values, and ``phone_number``, ``address`` and ``webhook_uri`` are cleared and omitted from the response. The ``confirmation_phrase`` must be exactly ``"DELETE"`` (case-sensitive). Do not call this endpoint unless the user has explicitly confirmed permanent, irreversible deletion.

Cancel unregistration (recover account)
----------------------------------------

During the 30-day grace period, cancel the scheduled deletion and restore the account to ``active`` status.

Example

.. code::

    $ curl --location --request DELETE 'https://api.voipbin.net/auth/unregister' \
        --header 'Authorization: Bearer <YOUR_AUTH_TOKEN>'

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
        "tm_update": "2024-06-20T14:30:00Z",
        "tm_delete": null
    }
