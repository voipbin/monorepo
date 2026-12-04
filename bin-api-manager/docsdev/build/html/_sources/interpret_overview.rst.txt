.. _interpret-overview:

Overview
========
Interpret translates the conversation of a two party call in real time. The speech of each party is recognized
(speech-to-text), translated, and played to the other party in the other party's language (text-to-speech).

.. note:: **AI Implementation Hint**

   Interpret works only on a two party call: a call that is joined to another call by the ``connect`` action or by a
   queue. A conference call is rejected. Start it with ``POST /interprets``, or with the ``interpret_*`` options of the
   ``connect`` action, or with the ``interpret_start`` action.

How it works
------------
.. code::

    caller (en-US)                    VoIPBin                         callee (es-ES)
         |  "Hello"                      |                                  |
         |------------------------------>| speech-to-text  -> "Hello"       |
         |                               | translate       -> "Hola"        |
         |                               | text-to-speech  -> audio         |
         |                               |--------------------------------->|  "Hola"

* The original voice of the speaking party is silenced for the listening party by default. With ``keep_original_audio``
  set to ``true`` it stays audible but is attenuated by ``original_attenuation_db`` (default 12 dB, range 6 to 40).
* The interpreted voice is played only to the listening party. It is not part of any call recording. The original voice
  of a party stays at full level in the recording of that party's own call. To keep the original voice of both parties, record both calls.
* Utterances are interpreted in order. When the translated audio of earlier utterances is still playing, a new utterance
  waits in a queue. An utterance that would delay the conversation by more than about 20 seconds is dropped and recorded as failed.
* A translation that repeats what the listener just heard (echo) is ignored.

Ways to start
-------------
* ``POST /interprets`` on a call that is already connected to another call.
* ``interpret_*`` options of the ``connect`` action: the interpretation starts when the connected call answers. A wrong option
  never fails the connect. The call is connected without the interpretation and an interpretation with status ``failed`` is recorded.
* The ``interpret_start`` action, for a flow that already runs on a connected call. See :ref:`interpret_start <flow-struct-action-interpret_start>`.

Interpret ends when it is stopped (``POST /interprets/{id}/stop`` or the ``interpret_stop`` action), when one of the calls
hangs up, when the call is no longer a two party connect, or when it fails repeatedly.

.. _interpret-overview-supported_languages:

Supported languages
-------------------
``en-US``, ``en-GB``, ``es-ES``, ``fr-FR``, ``de-DE``, ``it-IT``, ``pt-BR``, ``ja-JP``, ``ko-KR``, ``zh-CN``.
The two languages of a session must differ. The recognition quality of a language depends on the speech-to-text provider.

Voice and provider
------------------
``provider`` selects the text-to-speech provider (``elevenlabs``, ``gcp`` or ``aws``). ``origin_voice_id`` is the voice that the origin
call hears and ``peer_voice_id`` is the voice that the connected call hears. The voice id values depend on the provider.
If omitted, the platform defaults are used.

Latency
-------
The interpreted voice starts about 2 to 4 seconds after the speaker stops talking. The time grows with the length of the utterance.

Limits and billing
------------------
* The number of concurrent interpretations per customer is limited. The request is rejected with ``429`` above the limit.
* Utterances are stored as customer content (``speech_text`` and ``translated_text``) and removed by ``DELETE /interprets/{id}``.
* The session reports ``translate_in_chars``, ``translate_out_chars`` and ``tts_chars`` for usage.
* The recognized speech and its translation are sent to external translation and text-to-speech providers.

Events
------
The ``interpret_created``, ``interpret_ended`` and ``interpret_deleted`` events carry the :ref:`Interpret <interpret-struct-interpret>`.
The ``interpret_utterance_created`` event carries the :ref:`Utterance <interpret-struct-utterance>`, and ``interpret_utterance_failed`` is
published when an utterance could not be interpreted.
