.. _speaking-struct-speaking:

Speaking
========

Speaking
--------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "reference_type": "<string>",
        "reference_id": "<string>",
        "language": "<string>",
        "provider": "<string>",
        "voice_id": "<string>",
        "direction": "<string>",
        "status": "<string>",
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The speaking session's unique identifier. Returned when creating a TTS session via ``POST /speakings`` or listing via ``GET /speakings``.
* ``customer_id`` (UUID): The customer who owns this speaking session. Obtained from ``GET /customer``.
* ``reference_type`` (enum string): The type of resource receiving TTS audio. See :ref:`Reference Type <speaking-struct-speaking-reference_type>`.
* ``reference_id`` (UUID): The ID of the resource receiving TTS audio. For ``call``, obtained from ``GET /calls``. It must be a resource of your own customer.
* ``language`` (String, BCP47): The language and locale for TTS synthesis (e.g., ``en-US``, ``ko-KR``). The value is not validated against the provider.
* ``provider`` (enum string, optional): The TTS provider used for synthesis. See :ref:`Provider <speaking-struct-speaking-provider>`. If omitted, defaults to ``elevenlabs``.
* ``voice_id`` (String, optional): A provider-specific voice identifier. If omitted, ``elevenlabs`` uses a default multilingual voice, ``gcp`` and ``aws`` use a default English voice for every language, and ``piper`` uses its default voice for the language. The field is then left out of the response. Obtain available voices from the provider's documentation.
* ``direction`` (enum string): Which side hears the speech. Without it, no one on a call hears the speech. See :ref:`Direction <speaking-struct-speaking-direction>`.
* ``status`` (enum string): The speaking session's current status. See :ref:`Status <speaking-struct-speaking-status>`.
* ``tm_create`` (string, ISO 8601): Timestamp when the speaking session was created.
* ``tm_update`` (string, ISO 8601): Timestamp of the last update to any speaking property.
* ``tm_delete`` (string, ISO 8601): Timestamp when the speaking session was deleted. Left out of the response if not deleted.

.. note:: **AI Implementation Hint**

   An empty field is left out of the response. For example, a response without ``tm_delete`` means the speaking session has not been deleted.

Example
+++++++

.. code::

    {
        "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "reference_type": "call",
        "reference_id": "12f8f1c9-a6c3-4f81-93db-ae445dcf188f",
        "language": "en-US",
        "provider": "elevenlabs",
        "direction": "both",
        "status": "active",
        "tm_create": "2025-06-15T14:30:00.123456Z",
        "tm_update": "2025-06-15T14:30:02.456789Z"
    }

.. _speaking-struct-speaking-reference_type:

reference_type
--------------

All possible values for the ``reference_type`` field:

=========== ============
Type        Description
=========== ============
call        Attach TTS to a live call. The ``reference_id`` is a call ID from ``GET /calls``.
confbridge  Attach TTS to an internal conference bridge. The ``reference_id`` is an internal bridge ID, not the ``id`` of a conference in ``GET /conferences``. To speak into a conference, use ``call`` with the call of one participant and the direction ``both``.
call_join   Internal value used by :ref:`Interpret <interpret-overview>`. It is created by the platform only; it cannot be created through the API. The ``reference_id`` is a call ID.
=========== ============

.. _speaking-struct-speaking-provider:

provider
--------

All possible values for the ``provider`` field:

=========== ============
Provider    Description
=========== ============
elevenlabs  ElevenLabs TTS. High-quality neural voices. Default provider if omitted.
gcp         Google Cloud Text-to-Speech. Chirp 3 HD voices only (for example ``en-US-Chirp3-HD-Charon``).
aws         Amazon Polly standard voices. Send plain text. SSML tags are not supported.
piper       Local text-to-speech for English and Spanish only. Used only when requested, on a deployment that runs the local speech service; for another language elevenlabs is used instead, and the session shows the provider that is used.
=========== ============

When creating a speaking session, the ``provider`` field is optional. If omitted, VoIPBin defaults to ``elevenlabs``.

.. _speaking-struct-speaking-status:

status
------

All possible values for the ``status`` field:

=========== ============
Status      Description
=========== ============
initiating  TTS session is being set up. ``POST /speakings`` responds after the setup, so its response normally has ``active``.
active      TTS session is ready. Send text via ``POST /speakings/{id}/say``. Audio is being injected into the call.
stopped     TTS session has ended: the call or conference bridge ended, or it was stopped via ``POST /speakings/{id}/stop``.
=========== ============

.. _speaking-struct-speaking-direction:

direction
---------

All possible values for the ``direction`` field:

=========== ============
Direction   Description
=========== ============
in          The other side hears the speech (the connected party, or the other participants of a conference). The party on the call does not.
out         The party on the call hears the speech. The other side does not.
both        Both sides hear the speech.
=========== ============
