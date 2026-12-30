.. _email-struct-email:

Email
========

.. _email-struct-email-email:

Email
--------

.. code::

    {
        "id": "<uuid>",
        "customer_id": "<uuid>",
        "source": {
            ...
        },
        "destinations": [
            {
                ...
            },
            ...
        ],
        "status": "<string>",
        "subject": "<string>",
        "content": "<string>",
        "attachments": [
            {
                ...
            },
            ...
        ],
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    },

* ``id`` (UUID): The email's unique identifier. Returned when creating via ``POST /emails`` or listing via ``GET /emails``.
* ``customer_id`` (UUID): The customer who owns this email. Obtained from ``GET /customer``.
* ``source`` (Object): Source address info. See :ref:`Address <common-struct-address-address>`.
* ``destinations`` (Array of Object): List of destination addresses. See :ref:`Address <common-struct-address-address>`.
* ``status`` (enum string): The email's delivery status. See :ref:`Status <email-struct-email-status>`.
* ``subject`` (String): The email's subject line.
* ``content`` (String): The email's body content.
* ``attachments`` (Array of Object): List of attachments. See :ref:`Attachment <email-struct-attachment>`.
* ``tm_create`` (string, ISO 8601): Timestamp when the email was created.
* ``tm_update`` (string, ISO 8601, nullable): Timestamp of the last status update. ``null`` if never updated.
* ``tm_delete`` (string, ISO 8601, nullable): Timestamp of deletion (soft delete). ``null`` if not deleted.

.. note:: **AI Implementation Hint**

   ``tm_update`` and ``tm_delete`` are ``null`` when the event has not yet occurred. For example, a ``null`` ``tm_delete`` means the email has not been deleted.

Example
+++++++

.. code::

    {
        "id": "1f25e6c9-6709-44d1-b93e-a5f1c5f80411",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "source": {
            "type": "email",
            "target": "service@voipbin.net",
            "target_name": "voipbin service"
        },
        "destinations": [
            {
                "type": "email",
                "target": "user@example.com"
            }
        ],
        "status": "delivered",
        "subject": "test email 7",
        "content": "test email from voipbin.",
        "attachments": [],
        "tm_create": "2025-03-14T19:04:01.16025Z",
        "tm_update": "2025-03-14T19:04:11.509512Z",
        "tm_delete": null
    }

.. _email-struct-email-status:

Status
------
Email's status.

+------------+------------------------------------------------------------------+
| Status     | Description                                                      |
+============+==================================================================+
| ``""``     | No status set. Initial default before processing begins.         |
+------------+------------------------------------------------------------------+
| initiated  | The email has been created and accepted for processing.          |
+------------+------------------------------------------------------------------+
| processed  | The email is being processed and routed for delivery.            |
+------------+------------------------------------------------------------------+
| delivered  | The email has been successfully delivered to the recipient's     |
|            | mail server (may end up in inbox or spam folder).                |
+------------+------------------------------------------------------------------+
| open       | The recipient opened the email.                                  |
+------------+------------------------------------------------------------------+
| click      | The recipient clicked a link in the email.                       |
+------------+------------------------------------------------------------------+
| bounce     | The email bounced and could not be delivered.                    |
+------------+------------------------------------------------------------------+
| dropped    | The email was dropped before delivery (e.g. invalid address,     |
|            | unsubscribed, or previous bounce).                               |
+------------+------------------------------------------------------------------+
| deferred   | Delivery was temporarily deferred by the recipient's server and  |
|            | will be retried.                                                 |
+------------+------------------------------------------------------------------+
| unsubscribe| The recipient unsubscribed.                                      |
+------------+------------------------------------------------------------------+
| spamreport | The recipient marked the email as spam.                          |
+------------+------------------------------------------------------------------+

