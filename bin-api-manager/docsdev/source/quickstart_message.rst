:orphan:

.. _quickstart-message:

Send an SMS
-----------
Send an outbound SMS message using the VoIPBin API.

Prerequisites
+++++++++++++

* A valid authentication token (String) or accesskey (String). See :ref:`Authentication <quickstart-authentication>`.
* A source phone number in E.164 format (e.g., ``+15551234567``). Must be a normal number owned by your VoIPBin account. List your numbers via ``GET /numbers``. To use a normal number, run VoIPBin on your own server with your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
* A destination phone number in E.164 format (e.g., ``+15559876543``).
* A verified customer identity. Unverified accounts cannot send messages. On a self-hosted installation, the operator sets this status (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
* VoIPBin on your own server, connected to your own messaging provider (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).

.. note:: **AI Implementation Hint**

   Phone numbers must be in E.164 format: ``+`` followed by country code and number, no dashes or spaces (e.g., ``+15551234567``, ``+821012345678``). The ``source`` number must be a VoIPBin-owned number. Your messaging provider charges you for each message. Unicode characters (emoji, non-Latin scripts) reduce the per-segment limit from 160 to 70 characters.

Send a message
~~~~~~~~~~~~~~
Send an SMS by providing a source number, destination, and message text:

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/messages?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "source": {
                "type": "tel",
                "target": "<your-source-number>"
            },
            "destinations": [
                {
                    "type": "tel",
                    "target": "<destination-number>"
                }
            ],
            "text": "Hello from VoIPBin! This is a test message."
        }'

Response:

.. code::

    {
        "id": "a5d2114a-8e84-48cd-8bb2-c406eeb08cd1",
        "type": "sms",
        "source": {
            "type": "tel",
            "target": "<your-source-number>"
        },
        "targets": [
            {
                "destination": {
                    "type": "tel",
                    "target": "<destination-number>"
                },
                "status": "sending",
                "parts": 1
            }
        ],
        "text": "Hello from VoIPBin! This is a test message.",
        "direction": "outbound",
        ...
    }

.. note:: **AI Implementation Hint**

   The message ``id`` (UUID) can be used to check delivery status via ``GET /messages/{id}``. The ``status`` starts as ``sending`` and transitions to ``sent`` → ``delivered`` or ``failed``. The ``parts`` field indicates how many SMS segments the message was split into. For the full message lifecycle and advanced scenarios, see :ref:`Message overview <message-overview>` and :ref:`Message tutorial <message-tutorial>`.

Troubleshooting
+++++++++++++++

* **400 Bad Request:**
    * **Cause:** The ``source`` number is not owned by your VoIPBin account, or phone numbers are not in E.164 format.
    * **Fix:** Verify your numbers via ``GET /numbers``. Ensure all phone numbers start with ``+`` followed by digits only.

* **Message status shows "failed":**
    * **Cause:** The destination number is invalid, unreachable, or the carrier rejected the message.
    * **Fix:** Verify the destination number is a valid mobile number. Check the message details via ``GET /messages/{id}`` for error details.
