:orphan:

.. _quickstart_email:

Send an Email
-------------
Send an email using the VoIPBin API.

Prerequisites
+++++++++++++

* A valid authentication token (String) or accesskey (String). See :ref:`Authentication <quickstart-authentication>`.
* A verified customer identity. Sending is gated on your customer account's identity verification status, not on a sender domain; unverified accounts cannot send. On a self-hosted installation, the operator sets this status (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
* VoIPBin on your own server, connected to your own email provider (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`). Emails are always sent from ``service@voipbin.net``, so your email provider has to accept this sender. Check this first: providers usually accept only a domain that you own.
* A destination email address.

.. note:: **AI Implementation Hint**

   The sender address is always VoIPBin's own platform address (``service@voipbin.net``) -- it is fixed and not configurable per request. The request body has no ``source`` field. The ``destinations`` field uses the Address format with ``type`` set to ``email``. The ``attachments`` field is required (send an empty array ``[]`` when there is nothing to attach). ``content`` is plain text only. Your email provider charges you for each email.

Send an email
~~~~~~~~~~~~~
Send an email by providing the destination, subject, content, and attachments:

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/emails?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "destinations": [
                {
                    "type": "email",
                    "target": "recipient@example.com"
                }
            ],
            "subject": "Hello from VoIPBin",
            "content": "This is a test email sent via the VoIPBin API.",
            "attachments": []
        }'

To attach a call recording, replace the empty ``attachments`` array above with an entry like the following. The supported attachment ``reference_type`` values are ``recording`` (``reference_id`` is a recording ID from ``GET /recordings``) and ``file`` (``reference_id`` is a storage file ID from ``GET /storage_files``, a file of type ``talk``, ``media`` or ``recording``). At most 5 attachments and 18 MiB in total.

.. code::

    "attachments": [
        {
            "reference_type": "recording",
            "reference_id": "e5f6a7b8-c9d0-1234-5678-90abcdef0123"
        }
    ]

Response:

.. code::

    {
        "id": "1f25e6c9-6709-44d1-b93e-a5f1c5f80411",
        "customer_id": "550e8400-e29b-41d4-a716-446655440000",
        "source": {
            "type": "email",
            "target": "service@voipbin.net",
            "target_name": "voipbin service"
        },
        "destinations": [
            {
                "type": "email",
                "target": "recipient@example.com"
            }
        ],
        "status": "initiated",
        "subject": "Hello from VoIPBin",
        "content": "This is a test email sent via the VoIPBin API.",
        "attachments": [],
        ...
    }

.. note:: **AI Implementation Hint**

   The email ``id`` (UUID) can be used to check delivery status via ``GET /emails/{id}``. The ``status`` starts as ``initiated`` and transitions to ``processed`` then ``delivered``. The response's ``source`` is always ``service@voipbin.net``. For the full email lifecycle and advanced scenarios, see :ref:`Email overview <email-overview>`.

Troubleshooting
+++++++++++++++

* **400 Bad Request:**
    * **Cause:** The body is not valid JSON, a destination address type is not ``email``, a ``target`` is not a valid email address, or an attachment is not valid. A customer identity that is not verified and a balance that is too low also return ``400``.
    * **Fix:** Send all four fields (``attachments`` as an empty array ``[]`` if there is nothing to attach). A missing field is not reported as an error: without ``destinations``, the email is created but sent to nobody. Check that each ``destinations[].type`` is ``"email"`` and each ``target`` is a valid email address.

* **Email status stuck at "initiated":**
    * **Cause:** Usually no email provider accepted the email: the provider key is missing or wrong, or the provider does not accept the sender ``service@voipbin.net``. The status also stays ``initiated`` when an attachment cannot be read, or when the delivery webhooks of the provider do not reach your installation.
    * **Fix:** On a self-hosted installation, check the provider keys and the log of ``email-manager``, and check that your provider accepts this sender. For Mailgun webhooks, set ``MAILGUN_WEBHOOK_SIGNING_KEY``.

* **Email status shows "bounce":**
    * **Cause:** The destination email address is invalid, the mailbox does not exist, or the mailbox is full.
    * **Fix:** Verify the destination email address. Check the email details via ``GET /emails/{id}`` for bounce details.

* **Email not arriving (status shows "delivered"):**
    * **Cause:** The email may be in the recipient's spam folder.
    * **Fix:** Ask the recipient to check spam.
