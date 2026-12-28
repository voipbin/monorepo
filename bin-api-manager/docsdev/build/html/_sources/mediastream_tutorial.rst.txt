.. _mediastream-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before using media streaming, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`).
* An active call in ``progressing`` status. Obtain the call ID via ``GET /calls``. Or an active conference via ``GET /conferences``.
* A WebSocket client library (not a standard HTTP client). The media stream endpoint upgrades the HTTP connection to WebSocket.
* The audio format: 16-bit signed linear PCM, little endian, 8 kHz, mono (320 bytes per 20 ms).

.. note:: **AI Implementation Hint**

   ``GET /calls/{id}/media_stream`` is a WebSocket upgrade endpoint. Do not use ``curl`` or standard HTTP libraries to connect. Use a WebSocket client (for example Python ``websockets``, JavaScript ``WebSocket``, Node.js ``ws``). In the default ``json`` mode all frames are text. In ``binary`` mode audio frames are binary and control messages are text.

Pull: Connect to a Call
-----------------------

.. code::

    GET https://api.voipbin.net/v1.0/calls/<call-id>/media_stream?media_mode=json&token=<YOUR_AUTH_TOKEN>

With the default directions you receive what the remote party says and the audio you send is played to the remote party. Add ``direction_listen`` and ``direction_speak`` to change this. See :ref:`Overview <mediastream-overview>`.

Pull: Connect to a Conference
-----------------------------

.. code::

    GET https://api.voipbin.net/v1.0/conferences/<conference-id>/media_stream?media_mode=binary&token=<YOUR_AUTH_TOKEN>

You receive all participants mixed, and the audio you send is heard by all participants.

Python Example (json mode)
--------------------------

.. code::

    import asyncio, base64, json
    import websockets

    URL = ("wss://api.voipbin.net/v1.0/calls/<call-id>/media_stream"
           "?media_mode=json&token=<YOUR_AUTH_TOKEN>")

    async def main():
        async with websockets.connect(URL) as ws:
            async for raw in ws:
                msg = json.loads(raw)
                if msg["event"] == "start":
                    print("stream", msg["stream_id"], msg["format"])
                elif msg["event"] == "media":
                    pcm = base64.b64decode(msg["payload"])
                    # run speech recognition, analysis, ...
                    await ws.send(json.dumps({"event": "media", "payload": msg["payload"]}))  # echo
                elif msg["event"] == "mark":
                    print("played:", msg["name"])
                elif msg["event"] == "stop":
                    print("stopped:", msg["reason"])
                    break

    asyncio.run(main())

Python Example (binary mode, barge-in)
--------------------------------------

.. code::

    import asyncio, json
    import websockets

    URL = ("wss://api.voipbin.net/v1.0/calls/<call-id>/media_stream"
           "?media_mode=binary&token=<YOUR_AUTH_TOKEN>")

    async def main():
        async with websockets.connect(URL) as ws:
            async for message in ws:
                if isinstance(message, bytes):
                    # 16-bit PCM, 8 kHz, mono, from the remote party
                    if caller_started_speaking(message):
                        await ws.send(json.dumps({"event": "clear"}))   # drop the prompt being played
                else:
                    msg = json.loads(message)
                    if msg["event"] == "stop":
                        break

    asyncio.run(main())

Send a prompt in binary mode with ``await ws.send(pcm_bytes)`` and follow it with ``{"event":"mark","name":"prompt-1"}`` to be told when it has been played.

JavaScript Example
------------------

.. code::

    const ws = new WebSocket(
      "wss://api.voipbin.net/v1.0/calls/<call-id>/media_stream?media_mode=json&token=<YOUR_AUTH_TOKEN>");

    ws.onmessage = (e) => {
      const msg = JSON.parse(e.data);
      if (msg.event === "media") {
        const pcm = Uint8Array.from(atob(msg.payload), c => c.charCodeAt(0));
        // process pcm
      } else if (msg.event === "stop") {
        ws.close();
      }
    };

Push: Let VoIPBin Connect to You
--------------------------------

Use the ``media_stream_start`` flow action. Your server accepts a WebSocket connection on a public ``wss://`` URL and receives the same messages as in the pull examples, starting with ``start``.

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/calls?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "source": {"type": "tel", "target": "+155****4567"},
            "destinations": [{"type": "tel", "target": "+155****6543"}],
            "actions": [
                {"type": "answer"},
                {
                    "type": "media_stream_start",
                    "option": {
                        "url": "wss://example.com/voipbin-stream",
                        "media_mode": "json",
                        "custom": "order-42"
                    }
                },
                {"type": "sleep", "option": {"duration": 60000}}
            ]
        }'

The action does not wait for the stream to end. The flow continues with the next action while the stream runs. End it with the ``external_media_stop`` action, by closing your side of the connection, or by hanging up.

Minimal server (Python):

.. code::

    import asyncio, json
    import websockets

    async def handler(ws):
        async for message in ws:
            if isinstance(message, str):
                msg = json.loads(message)
                if msg["event"] == "start":
                    print("custom:", msg.get("custom"))
                elif msg["event"] == "media":
                    pass  # base64 PCM in msg["payload"]
                elif msg["event"] == "stop":
                    break

    async def main():
        async with websockets.serve(handler, "0.0.0.0", 8443, ssl=<your tls context>):
            await asyncio.Future()

    asyncio.run(main())

Audio Format Details
--------------------

- Encoding: signed 16-bit linear PCM, little endian
- Sample rate: 8 kHz, mono
- Frame: 20 ms = 160 samples = 320 bytes
- ``json`` mode: ``payload`` is the base64 of one or more whole frames
- Send audio in whole 320-byte frames when possible. A partial frame at the end of a prompt is played after the next ``mark``; otherwise it waits for more audio.

Best Practices
--------------

- Do not send more than a few seconds of audio ahead of real time. VoIPBin keeps at most 30 seconds of what you sent; more ends the stream.
- Use ``clear`` for barge-in instead of closing the connection.
- Use ``mark`` to learn when a prompt was played, not to measure exact latency.
- Process incoming audio asynchronously so your reads are not blocked.
- Answer WebSocket pings (libraries do this automatically); a silent connection is closed after 60 seconds.

Troubleshooting
---------------

See :ref:`Overview <mediastream-overview>`.

For more information about media streams, see :ref:`Media Stream Overview <mediastream-overview>`.
