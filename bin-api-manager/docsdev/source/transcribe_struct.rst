.. _transcribe-struct-transcribe:

Transcribe
==========

Transcribe
----------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "activeflow_id": "<string>",
        "on_end_flow_id": "<string>",
        "reference_type": "<string>",
        "reference_id": "<string>",
        "status": "<string>",
        "language": "<string>",
        "direction": "<string>",
        "provider": "<string>",
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The transcribe session's unique identifier. Returned when creating a transcription via ``POST /transcribes`` or listing via ``GET /transcribes``. Normally server-generated; a caller may optionally supply this id on ``POST /transcribes`` (see :ref:`Tutorial <transcribe-tutorial>`), in which case ``id`` in the response equals the caller-supplied value.
* ``customer_id`` (UUID): The customer who owns this transcription. Obtained from ``GET /customer``.
* ``activeflow_id`` (UUID): The activeflow ID associated with this transcription session. Obtained from the ``id`` field of ``GET /activeflows``. Set to ``00000000-0000-0000-0000-000000000000`` if no activeflow is associated.
* ``on_end_flow_id`` (UUID): The flow to execute when a live transcription ends. It does not run for a recording. Obtained from the ``id`` field of ``GET /flows``. Set to ``00000000-0000-0000-0000-000000000000`` if no on-end flow is assigned.
* ``reference_type`` (enum string): The type of resource being transcribed. See :ref:`Reference Type <transcribe-struct-transcribe-reference_type>`.
* ``reference_id`` (UUID): The ID of the resource being transcribed. Depending on ``reference_type``, obtained from ``GET /calls`` or ``GET /recordings``. For ``confbridge`` it is the internal bridge ID of the conference, not the conference ID.
* ``status`` (enum string): The transcription session's current status. See :ref:`Status <transcribe-struct-transcribe-status>`.
* ``language`` (String, BCP47): The language code for transcription (e.g., ``en-US``, ``ko-KR``, ``ja-JP``). See :ref:`Supported Languages <transcribe-overview-supported_languages>`.
* ``direction`` (enum string): The transcription direction. See :ref:`Direction <transcribe-struct-transcribe-direction>`.
* ``provider`` (enum string, optional): The STT provider requested for this transcription. Empty when none was requested. See :ref:`Provider <transcribe-struct-transcribe-provider>`.
* ``tm_create`` (string, ISO 8601): Timestamp when the transcribe session was created.
* ``tm_update`` (string, ISO 8601): Timestamp of the last update to any transcribe property.
* ``tm_delete`` (string, ISO 8601): Timestamp when the transcribe session was deleted. ``null`` if not deleted.

.. note:: **AI Implementation Hint**

   A ``null`` timestamp means that the event has not yet occurred. For example, ``tm_delete`` is ``null`` while the transcription has not been deleted.

Example
+++++++

.. code::

    {
        "id": "bbf08426-3979-41bc-a544-5fc92c237848",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "activeflow_id": "00000000-0000-0000-0000-000000000000",
        "on_end_flow_id": "00000000-0000-0000-0000-000000000000",
        "reference_type": "call",
        "reference_id": "12f8f1c9-a6c3-4f81-93db-ae445dcf188f",
        "status": "done",
        "language": "en-US",
        "direction": "both",
        "provider": "gcp",
        "tm_create": "2024-04-01T07:17:04.091019Z",
        "tm_update": "2024-04-01T13:25:32.428602Z",
        "tm_delete": null
    }

.. _transcribe-struct-transcribe-reference_type:

reference_type
--------------

All possible values for the ``reference_type`` field:

=========== ============
Type        Description
=========== ============
call        Transcribing a live call in real-time. The ``reference_id`` is a call ID from ``GET /calls``.
recording   Transcribing a previously recorded audio file. The ``reference_id`` is a recording ID from ``GET /recordings``.
confbridge  Transcribing a live conference. To start one, send ``reference_type`` ``conference`` and the conference ID from ``GET /conferences`` to ``POST /transcribes``. The response has ``reference_type`` ``confbridge`` and the internal bridge ID in ``reference_id``.
=========== ============

.. _transcribe-struct-transcribe-provider:

provider
--------------

All possible values for the ``provider`` field:

=========== ============
Provider    Description
=========== ============
gcp         Google Cloud Speech-to-Text
aws         Amazon Transcribe
moonshine   Local speech-to-text for English and Spanish only. It is never part of the default order and is used only when requested, on a deployment that runs the local speech service.
=========== ============

When creating a transcription, the ``provider`` field is optional. It applies to live transcriptions only and is ignored for the ``recording`` reference type. If omitted, VoIPBin uses ``gcp``, and ``aws`` when ``gcp`` is not available (the default order). If a specific provider is requested but unavailable, or ``moonshine`` is requested for a language other than English or Spanish, the system falls back to the default order. The stored ``provider`` is the requested value; the provider that actually ran is not part of the resource.

.. _transcribe-struct-transcribe-direction:

direction
---------

All possible values for the ``direction`` field on the Transcribe resource:

=========== ============
Direction   Description
=========== ============
both        Transcribe both incoming and outgoing audio directions.
in          Transcribe only incoming audio (what the remote party says).
out         Transcribe only outgoing audio (what VoIPBin sends).
=========== ============

.. _transcribe-struct-transcribe-status:

status
--------------

All possible values for the ``status`` field:

=========== ============
Status      Description
=========== ============
progressing Transcription is actively in progress. New transcript segments are being generated and delivered via webhook or WebSocket.
done        Transcription is complete. No more transcript segments will be generated. All transcripts are available via ``GET /transcripts?transcribe_id={id}``.
failed      The recording could not be transcribed. Only a recording transcription fails. Do not use any transcripts of it; request it again to retry.
=========== ============

.. _transcribe-struct-transcription:

Transcription
=============

Transcription
-------------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "transcribe_id": "<string>",
        "direction": "<string>",
        "message": "<string>",
        "offset_ms": <integer>,
        "tm_create": "<string>",
    },

* ``id`` (UUID): The individual transcript segment's unique identifier.
* ``customer_id`` (UUID): The customer who owns this transcript.
* ``transcribe_id`` (UUID): The parent transcribe session's ID. Obtained from ``GET /transcribes`` or the response of ``POST /transcribes``.
* ``direction`` (enum string): Whether the speech was incoming or outgoing. See :ref:`Direction <transcribe-struct-transcription-direction>`.
* ``message`` (String): The transcribed text content of this speech segment.
* ``offset_ms`` (Integer): Offset in milliseconds from the start of the transcription when this segment was spoken (e.g., ``64441`` means 1 minute and 4.441 seconds into the call). Sort by this field to reconstruct conversation order.
* ``tm_create`` (string, ISO 8601): Absolute timestamp when this transcript segment was created.

.. note:: **AI Implementation Hint**

   The ``offset_ms`` field is a time offset in milliseconds, not an absolute timestamp. To reconstruct a conversation in order, sort all transcript segments by ``offset_ms``, not by ``tm_create`` (which reflects delivery time, not speech time).

Example
+++++++

.. code::

    {
        "id": "06af78f0-b063-48c0-b22d-d31a5af0aa88",
        "transcribe_id": "bbf08426-3979-41bc-a544-5fc92c237848",
        "direction": "in",
        "message": "Hi, good to see you. How are you today.",
        "offset_ms": 304441,
        "tm_create": "2024-04-01T07:22:07.229309Z"
    }

.. _transcribe-struct-transcription-direction:

direction
---------

All possible values for the ``direction`` field:

=========== ============
Direction   Description
=========== ============
in          Incoming speech toward VoIPBin (i.e., what the caller/remote party said).
out         Outgoing speech from VoIPBin (i.e., TTS audio, recorded prompts, or the connected party's speech sent from VoIPBin).
both        Both directions in one audio file. Used for recordings that are not split by direction.
=========== ============

.. _transcribe-struct-speech-webhook:

Speech Webhook Message
======================

Speech Webhook Message
----------------------
The speech webhook message is the payload delivered for ``transcribe_speech_started``, ``transcribe_speech_interim``, and ``transcribe_speech_ended`` events. These events are generated during a real-time streaming transcription session when voice activity is detected.

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "streaming_id": "<string>",
        "transcribe_id": "<string>",
        "direction": "<string>",
        "message": "<string>",
        "tm_event": "<string>",
        "tm_create": "<string>"
    }

* ``id`` (UUID): The unique identifier of the speech event.
* ``customer_id`` (UUID): The customer who owns this transcription session. Obtained from ``GET /customer``.
* ``streaming_id`` (UUID): The unique identifier of the audio streaming session that produced this event.
* ``transcribe_id`` (UUID): The parent transcribe session's ID. Obtained from ``GET /transcribes`` or the response of ``POST /transcribes``.
* ``direction`` (enum string): Whether the speech was incoming or outgoing. See :ref:`Direction <transcribe-struct-transcription-direction>`.
* ``message`` (String): The interim transcribed text. Present for ``transcribe_speech_interim`` events. Omitted for ``transcribe_speech_started`` and ``transcribe_speech_ended`` events.
* ``tm_event`` (string, ISO 8601): Timestamp when the speech event occurred.
* ``tm_create`` (string, ISO 8601): Timestamp when the speech event record was created.

Example
+++++++

**transcribe_speech_started:**

.. code::

    {
        "type": "transcribe_speech_started",
        "data": {
            "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "streaming_id": "c0d1e2f3-a4b5-6c7d-8e9f-0a1b2c3d4e5f",
            "transcribe_id": "bbf08426-3979-41bc-a544-5fc92c237848",
            "direction": "in",
            "tm_event": "2024-04-01T07:22:07.229309Z",
            "tm_create": "2024-04-01T07:22:07.229309Z"
        }
    }

**transcribe_speech_interim:**

.. code::

    {
        "type": "transcribe_speech_interim",
        "data": {
            "id": "b2c3d4e5-f6a7-8901-bcde-f23456789012",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "streaming_id": "c0d1e2f3-a4b5-6c7d-8e9f-0a1b2c3d4e5f",
            "transcribe_id": "bbf08426-3979-41bc-a544-5fc92c237848",
            "direction": "in",
            "message": "Hello, I need help with my account",
            "tm_event": "2024-04-01T07:22:08.115Z",
            "tm_create": "2024-04-01T07:22:08.115Z"
        }
    }

**transcribe_speech_ended:**

.. code::

    {
        "type": "transcribe_speech_ended",
        "data": {
            "id": "c3d4e5f6-a7b8-9012-cdef-345678901234",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "streaming_id": "c0d1e2f3-a4b5-6c7d-8e9f-0a1b2c3d4e5f",
            "transcribe_id": "bbf08426-3979-41bc-a544-5fc92c237848",
            "direction": "in",
            "tm_event": "2024-04-01T07:22:12.5Z",
            "tm_create": "2024-04-01T07:22:12.5Z"
        }
    }
