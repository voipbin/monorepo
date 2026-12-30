:orphan:

.. _quickstart-message:

Send an SMS
-----------
Send an outbound SMS message using the VoIPBin API.

Prerequisites
+++++++++++++

* A valid authentication token (String) or accesskey (String). See :ref:`Authentication <quickstart-authentication>`.
* A source phone number in E.164 format (e.g., ``+15551234567``). Must be a normal number owned by your VoIPBin account. List your numbers via ``GET /numbers``. To use a normal number, run VoIPBin on your own server with your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
* A destination phone number in E.164 format (e.g., ``+15559876543``). Its country must be in the ``destination_whitelist`` of the outbound config (``PUT /outbound_config``), which is empty by default.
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
                "status": "queued",
                "parts": 1
            }
        ],
        "text": "Hello from VoIPBin! This is a test message.",
        "direction": "outbound",
        ...
    }

.. note:: **AI Implementation Hint**

   The message ``id`` (UUID) can be used to check delivery status via ``GET /messages/{id}``. Each target has its own ``status`` in ``targets``. It starts as ``queued`` and changes to ``sent`` and then ``delivered``, or to ``failed`` or ``dlr_timeout``. The ``parts`` field is the number of segments of the text. A text of more than one segment is sent as an MMS, see :ref:`Long texts <message-overview-long-text>`. For the full message lifecycle and advanced scenarios, see :ref:`Message overview <message-overview>` and :ref:`Message tutorial <message-tutorial>`.

Troubleshooting
+++++++++++++++

* **400 Bad Request:**
    * **Cause:** A phone number is not in E.164 format, or ``source`` is missing and the account has no default outgoing number.
    * **Fix:** Ensure all phone numbers start with ``+`` followed by digits only, and send a ``source``.

* **403 Forbidden:**
    * **Cause:** The ``source`` number is not owned by your VoIPBin account (``SOURCE_NOT_OWNED``), or the destination country is not allowed (``DESTINATION_NOT_WHITELISTED``).
    * **Fix:** Verify your numbers via ``GET /numbers``. Add the destination country to ``destination_whitelist`` via ``PUT /outbound_config``. The list is empty by default.

* **Message status shows "failed":**
    * **Cause:** The destination number is invalid, unreachable, or the carrier rejected the message.
    * **Fix:** Verify the destination number is a valid mobile number. Check the ``status`` of each target via ``GET /messages/{id}``. The response has no error details.
