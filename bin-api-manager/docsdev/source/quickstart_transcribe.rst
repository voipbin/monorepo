:orphan:

.. _quickstart-transcribe:

Transcribe
==========
Set up real-time speech-to-text transcription on a voice call using the VoIPBin API. This walkthrough creates a flow that starts transcription, speaks a greeting and pauses, then calls your softphone with that flow. It also shows how to receive transcription events via WebSocket and webhook.

Prerequisites
+++++++++++++

* A valid authentication token (String) or accesskey (String). See :ref:`Authentication <quickstart-authentication>`. If you use an accesskey, replace ``token=`` with ``accesskey=`` in every URL.
* An active account: the email address is verified, and the account has tokens left. A call to an extension uses no tokens, but the account needs tokens left to start one. Check it via ``GET /billing_account``.
* A registered SIP extension and softphone. See :ref:`Extension & Softphone Setup <quickstart-extension>`. The examples call the extension ``quickstart1``.
* A source phone number in E.164 format (e.g., ``+15551234567``). Any number of your account works because the destination is an extension, so a free virtual number (``+899`` prefix) is enough. List your numbers via ``GET /numbers``, or create a virtual number (see :ref:`Number tutorial <number-tutorial>`).
* Your customer ID (UUID). Obtained from ``GET https://api.voipbin.net/v1.0/customer`` or from your admin console profile.

.. note:: **AI Implementation Hint**

   A person must answer the call on the softphone and speak. The TTS ``talk`` action produces audio that is transcribed as ``direction: "out"`` (VoIPBin to the softphone). What the person says into the softphone appears as ``direction: "in"`` (softphone to VoIPBin). The ``sleep`` action keeps the call alive for 30 seconds after the greeting, so there is time to speak.

Step 1: Create a transcription flow
------------------------------------
Create a flow that starts transcription, speaks a greeting, and then pauses for 30 seconds. The ``transcribe_start`` action begins real-time speech-to-text; all subsequent audio (both the TTS output and the speech of the person on the softphone) is transcribed.

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/flows?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "quickstart transcribe flow",
            "detail": "Start transcription, speak greeting, pause 30s",
            "actions": [
                {
                    "type": "transcribe_start",
                    "option": {
                        "language": "en-US"
                    }
                },
                {
                    "type": "talk",
                    "option": {
                        "text": "Hello. This is a VoIPBin transcription test. Everything you say will be transcribed in real time. Please speak now.",
                        "language": "en-US"
                    }
                },
                {
                    "type": "sleep",
                    "option": {
                        "duration": 30000
                    }
                }
            ]
        }'

The response includes the created flow with a server-generated ``id`` (UUID). Save it for the call in Step 3:

.. code::

    {
        "id": "b3f7a1d2-9c4e-4f8a-b6d1-2e5f8a3c7d90",
        "name": "quickstart transcribe flow",
        "detail": "Start transcription, speak greeting, pause 30s",
        "actions": [
            {
                "id": "a1b2c3d4-0001-0000-0000-000000000001",
                "type": "transcribe_start",
                "option": {
                    "language": "en-US"
                }
            },
            {
                "id": "a1b2c3d4-0001-0000-0000-000000000002",
                "type": "talk",
                "option": {
                    "text": "Hello. This is a VoIPBin transcription test. Everything you say will be transcribed in real time. Please speak now.",
                    "language": "en-US"
                }
            },
            {
                "id": "a1b2c3d4-0001-0000-0000-000000000003",
                "type": "sleep",
                "option": {
                    "duration": 30000
                }
            }
        ],
        "tm_create": "2026-02-18T10:00:00Z",
        "tm_update": null,
        "tm_delete": null
    }

Key actions:

- ``transcribe_start``: Starts real-time speech-to-text. The ``language`` field (String, BCP47 format) must match the speaker's language (e.g., ``en-US``, ``ko-KR``). See :ref:`Supported Languages <transcribe-overview-supported_languages>`.
- ``talk``: Generates TTS audio from the ``text`` field and plays it. This audio is transcribed as ``direction: "out"``.
- ``sleep``: Pauses flow execution for ``duration`` milliseconds (Integer). ``30000`` = 30 seconds. Keeps the call alive so you can speak and observe transcription.

The flow has no ``answer`` action because VoIPBin makes the call here: the flow starts when the softphone answers. To use the same flow for incoming calls, add ``answer`` as the first action.

Step 2: Subscribe to transcript events via WebSocket
----------------------------------------------------
Before making the call, connect to the VoIPBin WebSocket and subscribe to transcript events. This way you receive transcripts as they are generated during the call.

**Connect to WebSocket:**

.. code::

    wss://api.voipbin.net/v1.0/ws?token=<your-token>

**Send a subscription message** after connecting. Replace ``<your-customer-id>`` with your customer ID (UUID) obtained from ``GET https://api.voipbin.net/v1.0/customer``:

.. code::

    {
        "type": "subscribe",
        "topics": [
            "customer_id:<your-customer-id>:transcript"
        ]
    }

A topic matches every event topic that starts with it, so this one receives the transcript events of all calls under your account. Do not add ``*``: it is not a wildcard, and a topic that ends with it receives nothing. The transcribed text is published under ``transcript``. The ``transcribe`` resource carries the events of the transcription session and of speech detection, such as ``transcribe_created`` and ``transcribe_speech_started``.

**Python example:**

Install the library with ``pip install websocket-client``. Keep the script running and use another terminal for Step 3.

.. code::

    import websocket
    import json

    token = "<your-token>"
    customer_id = "<your-customer-id>"

    def on_message(ws, message):
        data = json.loads(message)
        if data.get("event_type") == "transcript_created":
            direction = data["direction"]  # "in" = softphone, "out" = VoIPBin TTS
            text = data["message"]
            print(f"[{direction}] {text}")

    def on_open(ws):
        subscription = {
            "type": "subscribe",
            "topics": [
                f"customer_id:{customer_id}:transcript"
            ]
        }
        ws.send(json.dumps(subscription))
        print("Subscribed to transcript events. Waiting for transcripts...")

    ws = websocket.WebSocketApp(
        f"wss://api.voipbin.net/v1.0/ws?token={token}",
        on_open=on_open,
        on_message=on_message
    )
    ws.run_forever()

Step 3: Call your softphone with the flow
-----------------------------------------
With the WebSocket connected and the softphone registered, call the extension. Replace ``<flow-id>`` with the flow ``id`` from Step 1:

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/calls?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "flow_id": "<flow-id>",
            "source": {
                "type": "tel",
                "target": "<your-source-number>"
            },
            "destinations": [
                {
                    "type": "extension",
                    "target_name": "quickstart1"
                }
            ]
        }'

.. code::

    {
        "calls": [],
        "groupcalls": [
            {
                "id": "8dfb3692-9403-49d5-b2b2-031ef7f52d9d",
                "flow_id": "b3f7a1d2-9c4e-4f8a-b6d1-2e5f8a3c7d90",
                "source": {
                    "type": "tel",
                    "target": "<your-source-number>"
                },
                "destinations": [
                    {
                        "type": "extension",
                        "target_name": "quickstart1"
                    }
                ],
                "call_ids": [
                    "c7d8e9f0-a1b2-3c4d-5e6f-7a8b9c0d1e2f"
                ],
                "call_count": 1,
                ...
            }
        ]
    }

Save the call ID (UUID) from ``groupcalls[0].call_ids[0]``. You can use it in Step 5 to find the transcription.

The softphone rings. **Answer the call**, listen to the greeting, and then speak. The call ends about 30 seconds after the greeting.

.. note:: **AI Implementation Hint**

   The destination ``type`` is ``extension`` (not ``tel``), and ``target_name`` (String) is the extension's ``extension`` field (not its ``name``). Do not call a virtual number with a ``tel`` destination: that is handled as a call to a real phone number and is refused. If both ``flow_id`` and ``actions`` are given, ``flow_id`` is used.

Step 4: Receive real-time transcription events
----------------------------------------------
Within seconds of the call being answered, the WebSocket begins delivering ``transcript_created`` events: ``direction: "out"`` for the TTS greeting and ``direction: "in"`` for what you say into the softphone.

**Example WebSocket event:**

.. code::

    {
        "event_type": "transcript_created",
        "id": "9d59e7f0-7bdc-4c52-bb8c-bab718952050",
        "transcribe_id": "8c5a9e2a-2a7f-4a6f-9f1d-debd72c279ce",
        "direction": "out",
        "message": "Hello. This is a VoIPBin transcription test. Everything you say will be transcribed in real time. Please speak now.",
        "offset_ms": 8991,
        "tm_create": "2026-02-18T10:02:05.233415Z"
    }

**Fields:**

- ``event_type`` (String): Always ``transcript_created`` for new transcript segments.
- ``transcribe_id`` (UUID): The transcription session ID. Use this to query all transcripts for this session via ``GET /transcripts?transcribe_id=<transcribe_id>``.
- ``direction`` (enum string): ``"out"`` = audio from VoIPBin to the softphone (TTS output). ``"in"`` = audio from the softphone to VoIPBin (your speech).
- ``message`` (String): The transcribed text.

If you run the Python WebSocket example from Step 2, you will see output like:

.. code::

    Subscribed to transcript events. Waiting for transcripts...
    [out] Hello. This is a VoIPBin transcription test. Everything you say will be transcribed in real time. Please speak now.
    [in] Hi, this is a test of the transcription feature.

Receive events via webhook (alternative)
-----------------------------------------
Instead of WebSocket, you can receive transcription events via your customer webhook. Configure a webhook URI on your customer account — VoIPBin sends HTTP POST requests for **all** events associated with your account, including transcription events:

.. code::

    $ curl --request PUT 'https://api.voipbin.net/v1.0/customer?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "webhook_method": "POST",
            "webhook_uri": "https://your-server.com/webhook"
        }'

Once configured, transcription events (along with all other account events) are delivered to your ``webhook_uri`` as HTTP POST requests. There is no per-event-type filtering: your endpoint receives all events and must filter by the ``type`` field (e.g., ``transcript_created``).

VoIPBin sends a ``POST`` request to your endpoint each time a transcript segment is generated. The webhook body has two fields, ``type`` (the event type) and ``data`` (the resource). This differs from the WebSocket event above:

.. code::

    POST https://your-server.com/webhook

    {
        "type": "transcript_created",
        "data": {
            "id": "06af78f0-b063-48c0-b22d-d31a5af0aa88",
            "transcribe_id": "8c5a9e2a-2a7f-4a6f-9f1d-debd72c279ce",
            "direction": "in",
            "message": "Hi, this is a test of the transcription feature.",
            "offset_ms": 15500,
            "tm_create": "2026-02-18T10:02:10.1Z"
        }
    }

.. note:: **AI Implementation Hint**

   Webhook delivery requires your ``webhook_uri`` endpoint to be publicly accessible. Return HTTP ``200`` right away and process the event afterwards. VoIPBin tries again only if no response starts within 15 seconds, the connection fails, or your endpoint returns a ``5xx`` status, up to 3 attempts in total. For local development, use a tunneling tool (e.g., ngrok) to expose your local server. WebSocket is simpler for development and testing since it requires no public endpoint.

Step 5: Verify transcription results
------------------------------------
After the call ends, you can retrieve the full transcript via the API. Use the ``transcribe_id`` (UUID) from the WebSocket or webhook events. In this flow-based scenario, no ``POST /transcribes`` call is made directly: the ``transcribe_id`` is generated internally when the ``transcribe_start`` action executes. If you did not capture it from an event, find it with the call ID from Step 3. Send both ``reference_type`` and ``reference_id``: a request with only one of them is refused with ``400``. The response has a ``result`` list. The ``id`` of the item in it is the ``transcribe_id``.

.. code::

    $ curl --request GET 'https://api.voipbin.net/v1.0/transcribes?token=<your-token>&reference_type=call&reference_id=<call-id>'

**Get the transcripts:**

.. code::

    $ curl --request GET 'https://api.voipbin.net/v1.0/transcripts?token=<your-token>&transcribe_id=<transcribe-id>'

.. code::

    {
        "result": [
            {
                "id": "06af78f0-b063-48c0-b22d-d31a5af0aa88",
                "transcribe_id": "8c5a9e2a-2a7f-4a6f-9f1d-debd72c279ce",
                "direction": "in",
                "message": "Hi, this is a test of the transcription feature.",
                "offset_ms": 15500,
                "tm_create": "2026-02-18T10:02:10.1Z"
            },
            {
                "id": "9d59e7f0-7bdc-4c52-bb8c-bab718952050",
                "transcribe_id": "8c5a9e2a-2a7f-4a6f-9f1d-debd72c279ce",
                "direction": "out",
                "message": "Hello. This is a VoIPBin transcription test. Everything you say will be transcribed in real time. Please speak now.",
                "offset_ms": 8991,
                "tm_create": "2026-02-18T10:02:05.233415Z"
            }
        ],
        "next_page_token": "2026-02-18T10:02:05.233415Z"
    }

The ``direction`` field distinguishes speakers: ``"out"`` is the TTS greeting played by VoIPBin, ``"in"`` is what you said into the softphone.

Troubleshooting
+++++++++++++++

* **No transcription events received:**
    * **Cause:** The WebSocket topic does not match your customer ID, it ends with ``*``, it names ``transcribe`` instead of ``transcript``, or the subscription was sent before the connection opened.
    * **Fix:** Use ``customer_id:<your-customer-id>:transcript`` with the customer ID of your account (from ``GET https://api.voipbin.net/v1.0/customer``). Send the subscribe message only after the ``on_open`` callback fires.

* **409 Conflict on call creation:**
    * **Cause:** No softphone or push device is registered for the extension (reason ``EXTENSION_NOT_REGISTERED``).
    * **Fix:** Verify that the softphone shows "Registered" and that ``target_name`` is the extension's ``extension`` field. See :ref:`Extension & Softphone Setup <quickstart-extension>`.

* **Call created but the softphone does not ring:**
    * **Cause:** The softphone went offline after it registered, or the account has no tokens left (check ``GET /billing_account``), or the email address of the account is not verified yet (``status`` in ``GET /customer`` is not ``active``).
    * **Fix:** Verify that the softphone shows "Registered". If the tokens are used up, wait for the monthly refill (``tm_next_topup``). If the account is not active, open the link in the verification email and click **Verify Email**.

* **Transcripts show only "out" direction, no "in":**
    * **Cause:** Nobody spoke into the softphone, or its audio does not reach VoIPBin.
    * **Fix:** Speak during the 30-second ``sleep`` period after the greeting. If you did, check the microphone and the network settings of the softphone (see :ref:`Extension & Softphone Setup <quickstart-extension>`).

For more details, see the full :ref:`Transcribe tutorial <transcribe-tutorial>` and :ref:`WebSocket tutorial <websocket-tutorial>`.
