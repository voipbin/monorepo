.. _mediastream-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** High
   * **Cost:** Free (no additional charge beyond the underlying call/conference costs)
   * **Async:** Yes. ``GET https://api.voipbin.net/v1.0/calls/{id}/media_stream`` upgrades to a WebSocket connection (pull). The ``media_stream_start`` flow action makes VoIPBin connect to a ``wss://`` URL of yours (push). Both carry the same messages.

VoIPBin's Media Stream gives your application direct access to call audio over a WebSocket. You can receive the audio of a call, send audio into it, or both, for real-time processing, AI voice assistants, custom IVR and monitoring.

Media Stream has two ways to open a connection:

.. list-table::
   :header-rows: 1

   * - Aspect
     - Pull
     - Push
   * - Who connects
     - Your app connects to VoIPBin
     - VoIPBin connects to your ``wss://`` URL
   * - Started by
     - ``GET /calls/{id}/media_stream`` or ``GET /conferences/{id}/media_stream``
     - Flow action ``media_stream_start`` (calls only)
   * - Options
     - Query parameters
     - Action options
   * - Ends when
     - Either side closes, or the call or conference ends
     - Either side closes, ``external_media_stop`` runs, or the call ends

Both use the same message format, described below.


Audio Format
------------

Audio is always linear PCM, signed 16-bit little endian, 8 kHz, mono. A 20 ms frame is 320 bytes. The ``start`` message repeats these values in its ``format`` field.


Media Modes
-----------

``media_mode`` chooses how voice is carried. Control messages are always JSON text frames.

.. list-table::
   :header-rows: 1

   * - ``media_mode``
     - Voice in both directions
   * - ``json`` (default)
     - JSON text messages ``{"event":"media","payload":"<base64 PCM>"}``. Binary frames from you are ignored.
   * - ``binary``
     - Raw PCM in binary WebSocket frames. A ``media`` text message from you is ignored.

Use ``json`` when your platform can only exchange text messages. Use ``binary`` to avoid the base64 overhead.


Messages
--------

.. note:: **AI Implementation Hint**

   The endpoint is a WebSocket upgrade, not a regular HTTP GET. Use a WebSocket client library. Read the ``start`` message first; your audio before it is queued but is not played until the stream is up. Send audio in whole 20 ms frames (320 bytes) when you can. Unknown or invalid messages are ignored.

**start** (VoIPBin to you, once, first)

.. code::

    {
      "event": "start",
      "stream_id": "7b5a2f0e-6c1d-4d0e-9a54-3b0c8a1e2f10",
      "reference_type": "call",
      "reference_id": "652af662-eb45-11ee-b1a5-6fde165f9226",
      "media_mode": "json",
      "format": {"encoding": "slin", "sample_rate": 8000, "channels": 1},
      "direction": {"listen": "in", "speak": "out"},
      "custom": "order-42"
    }

``reference_type`` is ``call`` or ``conference``. ``reference_id`` is the id you connected with: the call id for ``call`` and the conference id for ``conference``. ``direction`` is ``both`` and ``both`` for a conference stream. ``custom`` is the value you set on a push stream and is omitted otherwise.

**media** (both directions, ``json`` mode only)

.. code::

    {"event": "media", "payload": "<base64 of 16-bit PCM>"}

In ``binary`` mode the same audio is a binary frame.

**clear** (you to VoIPBin)

.. code::

    {"event": "clear"}

Discards the audio that you sent and that has not been played yet. Audio you send after ``clear`` is played. Use it to stop a prompt when the remote party starts speaking (barge-in). Up to about 20 ms of audio that is already being played may still be heard.

**mark** (you to VoIPBin, answered by VoIPBin)

.. code::

    {"event": "mark", "name": "greeting-1"}

VoIPBin answers with the same message when the audio you sent before the mark has been handed to the telephony core. This is slightly earlier than the moment the far end hears it. ``name`` is 1 to 64 characters of ``A-Z a-z 0-9 _ . : -``. If you send ``clear``, the marks that were not answered yet are answered right after the clear. At most 64 marks can be unanswered at once.

**stop** (VoIPBin to you, once, last)

.. code::

    {"event": "stop", "reason": "ended"}

``reason`` is ``ended`` when the call, conference or external media ended, or ``error`` when the stream failed or your queued audio exceeded the limit. The connection is closed after it. If you close first, nothing is sent.

**Limits**

- A message from you can be at most 64 KiB. A longer message closes the connection.
- VoIPBin queues at most 30 seconds of audio you send faster than real time. Send long prompts in pieces. An overflow ends the stream with ``stop`` reason ``error``.
- VoIPBin sends WebSocket pings every 20 seconds and closes a connection that is silent for 60 seconds. Answer pings (most libraries do this automatically).
- Audio is delivered in real time. A customer that does not read its connection ends the stream.


Pull: Options
-------------

.. code::

    GET https://api.voipbin.net/v1.0/calls/<call-id>/media_stream?media_mode=<mode>&direction_listen=<d>&direction_speak=<d>&token=<token>
    GET https://api.voipbin.net/v1.0/conferences/<conference-id>/media_stream?media_mode=<mode>&token=<token>

.. list-table::
   :header-rows: 1

   * - Parameter
     - Values
     - Default
   * - ``media_mode``
     - ``json``, ``binary``
     - ``json``
   * - ``direction_listen`` (calls only)
     - ``none``, ``in``, ``out``, ``both``
     - ``in``
   * - ``direction_speak`` (calls only)
     - ``none``, ``in``, ``out``, ``both``
     - ``out``

An invalid value is answered with HTTP 400 before the upgrade. ``direction_listen`` and ``direction_speak`` cannot both be ``none``. The call or conference must be ``progressing``. Permissions are the same as for the other call and conference endpoints. A conference accepts a limited number of simultaneous pull streams.

.. note:: **Breaking change**

   The ``encapsulation`` query parameter (``rtp``, ``sln``, ``audiosocket``) and the AudioSocket-based media stream are removed. The ``external_media_start`` flow action with ``external_host`` is not affected by this removal. See :ref:`External Media Start <flow-struct-action-external_media_start>` for the accepted values of ``external_host``.


Push: Flow Action
-----------------

Add the :ref:`media_stream_start <flow-struct-action-media_stream_start>` action to a flow. VoIPBin connects to your ``wss://`` URL in the background, so the flow continues with the next action without waiting for the stream to end.

.. code::

    {
        "type": "media_stream_start",
        "option": {
            "url": "wss://example.com/voipbin-stream",
            "media_mode": "json",
            "direction_listen": "in",
            "direction_speak": "out",
            "custom": "order-42"
        }
    }

- Only ``wss://`` URLs are accepted, at most 2048 bytes. Addresses inside private or internal networks are refused.
- The connection must be established within about 15 seconds. If it is not, no stream is created and the flow is not affected. The reason is not returned to you; check your server's log and certificate.
- Stop it with the ``external_media_stop`` action, by closing the connection, or by ending the call. ``external_media_stop`` stops every external media of the call.
- A call can have at most 5 external media at the same time, including the ones started by AI and interpretation features.
- There is no automatic reconnect.


Directions
----------

For calls, ``direction_listen`` is the audio VoIPBin sends to you and ``direction_speak`` is the audio you inject.

.. list-table::
   :header-rows: 1

   * - Value
     - Meaning
   * - ``in``
     - Audio coming in from the remote party
   * - ``out``
     - Audio going out to the remote party
   * - ``both``
     - Both, mixed
   * - ``none``
     - Nothing (listen ``none`` sends you no audio; speak ``none`` ignores your audio)

The defaults (listen ``in``, speak ``out``) are what you need for a voice assistant: you hear the remote party and your audio is played to them.

Conference streams are fixed to ``both``: you hear the mixed conference and your audio is heard by all participants.


.. _mediastream-recording:

Recording of Injected Audio
---------------------------

Audio that you inject is included in the ``out`` side of the call's recording when all of the following hold:

- ``direction_speak`` is ``out``, and ``direction_listen`` is ``none`` or ``in``
- the call is a single call (not a conference leg, not a connect leg, not a group call leg)
- the call is ``progressing`` and has a bridge when the stream starts (a push stream started before the call is answered is not recorded)

Otherwise the stream works, but the injected audio is not part of the recording. Conference streams are not part of conference recordings. If two streams, or a stream and another audio feature of the same call, speak ``out`` at the same time, they can hear each other.


Supported Resources
-------------------

.. list-table::
   :header-rows: 1

   * - Aspect
     - Call
     - Conference
   * - Pull
     - Yes
     - Yes
   * - Push
     - Yes
     - No
   * - Audio you receive
     - Selected by ``direction_listen``
     - All participants, mixed
   * - Audio you send
     - Selected by ``direction_speak``
     - Heard by all participants


Integration Patterns
--------------------

**AI voice assistant.** Open a stream with the defaults. Forward the received audio to your speech-to-text, play the generated speech back as ``media`` messages, and send ``clear`` when the remote party starts speaking while a prompt plays.

**Real-time monitoring.** Open a stream with ``direction_listen`` ``in`` or ``both`` and ``direction_speak`` ``none``. Analyze the audio and do not send anything back.

**Audio playback.** Open a stream with ``direction_listen`` ``none`` and send prompts as ``media`` messages. Use ``mark`` to know when a prompt has been played.

For code examples, see the :ref:`Media Stream Tutorial <mediastream-tutorial>`.


Troubleshooting
---------------

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - HTTP 400 on connect
     - Check ``media_mode`` and the direction values
   * - HTTP 404 on connect, or the connection opens and closes at once
     - Verify the call or conference exists and is ``progressing``. If the media channel cannot be created after the upgrade, the connection is closed without a ``stop`` message
   * - 401 Unauthorized
     - Check the token and the permissions
   * - Push stream never connects
     - Verify the URL is ``wss://``, publicly reachable, with a valid certificate chain and host name, and answers the WebSocket upgrade within 5 seconds
   * - No audio received
     - Check ``direction_listen`` and that the remote party is speaking
   * - Your audio is not heard
     - Check ``direction_speak``, ``media_mode`` (binary frames are ignored in ``json`` mode and the opposite), and the audio format
   * - Injected audio is missing in the recording
     - See "Recording of Injected Audio"
   * - Stream ends with ``stop`` reason ``error``
     - You sent more than 30 seconds of audio faster than real time, or the connection stalled


Related Documentation
---------------------

- :ref:`Media Stream Tutorial <mediastream-tutorial>` - Code examples
- :ref:`Call Overview <call-overview>` - Call lifecycle and states
- :ref:`Conference Overview <conference-overview>` - Conference management
- :ref:`Flow Action media_stream_start <flow-struct-action-media_stream_start>`
