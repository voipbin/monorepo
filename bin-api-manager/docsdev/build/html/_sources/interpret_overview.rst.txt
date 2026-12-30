.. _interpret-overview:

Overview
========
Interpret translates the speech of a two party connect in real time. An interpretation belongs to one call, the requested leg
(``call_id``). Its ``direction`` is always relative to that call: the speech of the call is recognized (speech-to-text),
translated, and played to the other party in ``peer_language`` (``out``, the default); or the speech of the other party is
recognized, translated and played to the call in ``language`` (``in``); or both (``both``). One interpretation can therefore
interpret both parties.

.. note:: **AI Implementation Hint**

   Interpret works only on a two party call: a call that is joined to another call by the ``connect`` action or by a
   queue. A conference call is rejected. Start it with ``POST /interprets`` (admin or manager), with
   ``POST /service_agents/interprets`` (an agent, on its own call only), with the ``interpret_*`` options of the ``connect``
   action (one interpretation on the call that runs the connect, see ``interpret_speakers``), or with the ``interpret_start``
   action (the call of the activeflow only). ``direction`` is relative to the requested call: ``out`` (default), ``in`` or ``both``.

How it works
------------
.. code::

    caller (en-US)                    VoIPBin                         callee (es-ES)
         |  "Hello"                      |                                  |
         |------------------------------>| speech-to-text  -> "Hello"       |
         |                               | translate       -> "Hola"        |
         |                               | text-to-speech  -> audio         |
         |                               |--------------------------------->|  "Hola"

* One interpretation belongs to one call. It never touches the media of the other call: ``call_id`` is the requested call and
  ``peer_call_id`` is only a reference to the other call. Nothing is changed on the other call (no volume change, no voice played
  into it, no change of its recording).
* The original voice that the interpretation replaces is silenced by default. With ``keep_original_audio``
  set to ``true`` it stays audible but is attenuated by ``original_attenuation_db`` (default 12 dB, range 6 to 40).
* The original voice of a call stays at full level in the ``in`` file of the recording of that call itself, in every direction.
* Utterances are interpreted in order. When the translated audio of earlier utterances is still playing, a new utterance
  waits in a queue. An utterance that would delay the conversation by more than about 20 seconds is dropped and recorded as failed.
* A translation that repeats what the listener just heard (echo) is ignored. The echo suppression works only when the two
  interpretations are a matching pair: ``language`` of one is ``peer_language`` of the other. With a mismatched pair each
  interpretation still runs as configured, but the echo is not detected.

.. _interpret-overview-direction:

Direction
---------
``direction`` is relative to the requested call ``call_id`` (the requested leg). If it is omitted it is ``out``.

+-----------+------------------------------------------------------------+------------------------------------------------+-----------------------------+
| Direction | What is interpreted                                        | Who hears the interpreted voice                | Voice field that is used    |
+===========+============================================================+================================================+=============================+
| ``out``   | The speech of ``call_id``, from ``language`` into          | The other party                                | ``peer_voice_id``           |
|           | ``peer_language``                                          |                                                |                             |
+-----------+------------------------------------------------------------+------------------------------------------------+-----------------------------+
| ``in``    | The speech of the other party, from ``peer_language``      | The call ``call_id``                           | ``voice_id``                |
|           | into ``language``                                          |                                                |                             |
+-----------+------------------------------------------------------------+------------------------------------------------+-----------------------------+
| ``both``  | Both of the above                                          | Both                                           | ``voice_id`` and            |
|           |                                                            |                                                | ``peer_voice_id``           |
+-----------+------------------------------------------------------------+------------------------------------------------+-----------------------------+

* ``language`` is always the language spoken on ``call_id`` and ``peer_language`` the language of the other party, whatever the
  direction.
* A voice field that the direction does not use is rejected with ``INVALID_VOICE`` (``voice_id`` with ``out``, ``peer_voice_id``
  with ``in``). An unknown ``direction`` is rejected with ``INVALID_DIRECTION``.
* A ``both`` interpretation uses two of the concurrent interpretation limit of the customer (see Limits and billing).
* The ``in`` direction changes only what the call ``call_id`` hears: the original voice of the other party is silenced (or
  attenuated) towards ``call_id`` and the interpreted voice is played to ``call_id`` only. The other call is not changed.
* Two interpretations on the two calls of one connect that would interpret the same speech (for example ``out`` on one call and
  ``in`` on the other) are rejected with ``409``.

Ways to start
-------------
* ``POST /interprets`` (admin or manager) on a call that is already connected to another call. It interprets ``call_id`` in the
  requested ``direction``. ``POST /service_agents/interprets`` does the same for the own call of an agent, see
  :ref:`Agent API and own leg <interpret-overview-service_agent>`.
* ``interpret_*`` options of the ``connect`` action: one interpretation starts on the call that runs the connect when the connected
  call answers. ``interpret_speakers`` selects its direction: ``both`` (default) is direction ``both``, ``origin`` is direction ``out``
  and ``peer`` is direction ``in``. A wrong option, including an unknown ``interpret_speakers`` value, never fails the connect. The
  call is connected without the interpretation and an interpretation with status ``failed`` is recorded. See
  :ref:`What changed for connect <interpret-overview-connect>`.
* The ``interpret_start`` action, for a flow that already runs on a connected call. It interprets the call of the activeflow only,
  in the requested ``direction``. See :ref:`interpret_start <flow-struct-action-interpret_start>`.

An interpretation ends when it is stopped (``POST /interprets/{id}/stop`` or the ``interpret_stop`` action, which stops the
interpretation of the call of the activeflow only), when its call or the other call of the connect hangs up, when the call is
no longer a two party connect, or when it fails repeatedly. The start, the stop, a failure and the end of a session are one unit: a
``both`` interpretation never runs in one direction only. Interpretations on the two calls of one connect are independent in start
and in failure; a connect that is no longer a two party call ends both.

.. _interpret-overview-supported_languages:

Supported languages
-------------------
``en-US``, ``en-GB``, ``es-ES``, ``fr-FR``, ``de-DE``, ``it-IT``, ``pt-BR``, ``ja-JP``, ``ko-KR``, ``zh-CN``.
``language`` and ``peer_language`` of an interpretation must differ. The recognition quality of a language depends on the speech-to-text provider.

Voice and provider
------------------
``provider`` selects the text-to-speech provider (``elevenlabs``, ``gcp``, ``aws`` or ``piper``). ``stt_provider`` selects the
speech-to-text provider (``gcp``, ``aws`` or ``moonshine``) and is kept for the whole interpretation. ``peer_voice_id`` is the voice that the
other party hears, spoken in ``peer_language``. ``voice_id`` is the voice that the call ``call_id`` hears, spoken in ``language``. The voice id values
depend on the provider.

``piper`` and ``moonshine`` are local providers that serve English and Spanish only, and they run only on a deployment that has the local
speech services. ``moonshine`` is used only when requested. When ``provider`` is empty, the voice of a direction (``voice_id`` or ``peer_voice_id``)
is empty, and the language that the listener hears is English or Spanish, that direction is spoken by ``piper``. A direction that has a
voice id, a direction whose listener language is another language, and every direction of an interpretation with an explicit ``provider``
keep the platform default. For another language, or when the local service is not
available, the platform default provider is used instead; the ``provider`` and ``stt_provider`` of the interpretation keep the requested value
(an empty ``provider`` stays empty). If omitted, the platform defaults are used.

Each voice field is named after the listener, not the speaker, and is used only by the direction that plays it:

+---------------------------------------+-------------------------------+-------------------------------------------------------------+
| Field                                 | Who hears it                  | What it reads                                               |
+=======================================+===============================+=============================================================+
| ``peer_voice_id``                     | The other party               | The translation of the speech of ``call_id`` (the call of   |
| (``POST /interprets``,                |                               | the activeflow for ``interpret_start``), in                 |
| ``interpret_start``; direction        |                               | ``peer_language``                                           |
| ``out`` or ``both``)                  |                               |                                                             |
+---------------------------------------+-------------------------------+-------------------------------------------------------------+
| ``voice_id``                          | The call ``call_id``          | The translation of the speech of the other party, in        |
| (``POST /interprets``,                |                               | ``language``                                                |
| ``interpret_start``; direction        |                               |                                                             |
| ``in`` or ``both``)                   |                               |                                                             |
+---------------------------------------+-------------------------------+-------------------------------------------------------------+
| ``interpret_origin_voice_id``         | The call that runs the        | The translation of the speech of the connected call, in     |
| (``connect``; ``both`` or ``peer``)   | connect                       | ``interpret_origin_language``                               |
+---------------------------------------+-------------------------------+-------------------------------------------------------------+
| ``interpret_peer_voice_id``           | The connected call            | The translation of the speech of the call that runs the     |
| (``connect``; ``both`` or ``origin``) |                               | connect, in ``interpret_peer_language``                     |
+---------------------------------------+-------------------------------+-------------------------------------------------------------+

The two voices are spoken in different languages, so they are usually different voices. A voice that the direction does not use is
rejected with ``INVALID_VOICE`` by ``POST /interprets``, ``POST /service_agents/interprets`` and the ``interpret_start`` action. The
``connect`` action sends only the voice that the mapped direction uses, so a connect with both voices filled keeps working whatever
``interpret_speakers`` is. When ``provider`` is ``gcp``, each voice id must start with the language that its listener hears followed by a
hyphen (``voice_id`` with ``language``, ``peer_voice_id`` with ``peer_language``, for example ``es-ES-...`` for a listener that hears
``es-ES``). Otherwise ``POST /interprets`` is rejected with ``INVALID_VOICE``, ``interpret_start`` fails and the flow continues, and a
``connect`` is connected without that interpretation and records it with status ``failed``.

.. _interpret-overview-recording:

Recordings
----------
The interpretation never changes a recording setting. A recording of a call holds what that call's own channel sends in the ``in``
file and what that call hears in the ``out`` file. The ``in`` file of every call is always the original voice of that call, in every
direction. What the ``out`` file (what the call hears) holds depends on the direction:

+-----------+---------------------------------------------+-----------------------------------------------------------+----------------------------------------------+
| Direction | Recording of the requested call (``out``    | Recording of the other call (``out`` file)                | Recording of the connect (confbridge)        |
|           | file)                                       |                                                           |                                              |
+===========+=============================================+===========================================================+==============================================+
| ``out``   | The original voice of the other party       | The attenuated original voice of the requested call plus  | The interpreted voice and the attenuated     |
|           | (nothing changes on what the call hears)    | its interpreted voice                                     | original voice of the requested call         |
+-----------+---------------------------------------------+-----------------------------------------------------------+----------------------------------------------+
| ``in``    | The original voice of the other party,      | The original voice of the requested call (the other side  | The original voices of both calls            |
|           | attenuated or silenced. The interpreted     | is not changed)                                           |                                              |
|           | voice is not in it                          |                                                           |                                              |
+-----------+---------------------------------------------+-----------------------------------------------------------+----------------------------------------------+
| ``both``  | Both effects above                          | Both effects above                                        | As ``out``                                   |
+-----------+---------------------------------------------+-----------------------------------------------------------+----------------------------------------------+

The other call is never touched by the interpretation. Its recording changes only because it records what its own channel receives.
The interpreted voice that is played to the requested call (direction ``in``) is not part of the recording of that call.

Latency
-------
The interpreted voice starts about 2 to 4 seconds after the speaker stops talking. The time grows with the length of the utterance.

Limits and billing
------------------
* The number of concurrent interpretations per customer is limited. An interpretation with direction ``out`` or ``in`` uses one, and an interpretation with direction ``both`` uses two. The request is rejected with ``429`` above the limit.
* Utterances are stored as customer content (``speech_text`` and ``translated_text``) and removed by ``DELETE /interprets/{id}``.
* The session reports ``translate_in_chars``, ``translate_out_chars`` and ``tts_chars`` for usage.
* The recognized speech and its translation are sent to external translation and text-to-speech providers.

.. _interpret-overview-service_agent:

Agent API and own leg
---------------------
An agent starts and manages interpretations of its own call with the ``/service_agents/interprets`` endpoints. They accept any
authenticated agent of the customer and do not widen the admin and manager endpoints, which an agent still cannot use.

.. list-table::
   :header-rows: 1

   * - Method
     - Path
     - Description
   * - POST
     - ``/service_agents/interprets``
     - Start an interpretation on the own call ``call_id``.
   * - GET
     - ``/service_agents/interprets``
     - List the interpretations of the own call. ``call_id`` is required.
   * - GET
     - ``/service_agents/interprets/{id}``
     - Get an interpretation of the own call.
   * - POST
     - ``/service_agents/interprets/{id}/stop``
     - Stop an interpretation of the own call.
   * - GET
     - ``/service_agents/interprets/{id}/utterances``
     - List the utterances of an interpretation of the own call.

The request body and the response are the same as ``POST /interprets`` and :ref:`Interpret <interpret-struct-interpret>`. The platform
decides from its own call data whether a call is the own leg of the agent. A call is the own leg only when all of these are true:

* The call belongs to the customer of the agent, and its owner is this agent.
* For an incoming call, the call comes from an extension or an agent. An incoming call from a ``tel`` or ``sip`` source is never an own
  leg, because the caller controls the caller id of such a call.
* For an outgoing call, the call is part of a group call that belongs to this agent and that dials only agents or extensions (for
  example a queue that rings the agent). Except in the ``linear`` case below, an outgoing call without such a group call is never an own leg, even when its owner is this agent,
  because an agent can register any ``tel`` or ``sip`` address on its own profile. A group call that was deleted no longer proves the owner of
  the call, so the calls of a deleted group call are not an own leg.
* A call to a ``tel`` or ``sip`` address of an agent with ``ring_method`` ``linear`` is an own leg when the platform dialed it while
  ringing that agent: its group call dials the addresses of the agent in order, below the group call of the agent.

Reading and changing follow different status rules:

* ``GET /service_agents/interprets`` (with ``call_id``), ``GET /service_agents/interprets/{id}`` and
  ``GET /service_agents/interprets/{id}/utterances`` work on the own leg in any call status, including after the call ended, so the
  agent can read what was interpreted in the call history.
* ``POST /service_agents/interprets`` (start) and ``POST /service_agents/interprets/{id}/stop`` need the call to be ``progressing``.
  After the call ended they return ``403``.

Every other case returns the same ``403`` error: the call does not exist or is deleted, the call is a leg of another agent, the call is a
customer leg (it has no agent owner), the call or its group call is not an own leg as described above, the call belongs to another
customer, or (start and stop only) the call is not ``progressing``. The error does not tell which of these it is. For ``GET``, ``stop`` and
``utterances`` the rule is applied to the call of the interpretation: an interpretation that does not exist, that has no call, or whose
call is not the own leg of the agent returns the same ``403``. ``GET /service_agents/interprets`` without ``call_id`` is rejected with
``400``.

An interpretation that the ``connect`` action created sits on the call that runs the connect. If that call is the customer leg, the
agent API does not show or stop it: it is visible through the admin API and by ``peer_call_id``. The agent can start an interpretation
only on its own leg, and gets ``409`` (``ALREADY_INTERPRETING``) when the same flow of speech is already interpreted.

.. _interpret-overview-connect:

What changed for connect
------------------------
The ``connect`` action creates one interpretation on the call that runs the connect (the origin call). ``interpret_speakers`` maps to its
direction: ``both`` (default) is direction ``both``, ``origin`` is direction ``out`` and ``peer`` is direction ``in``.
``interpret_origin_language`` is ``language``, ``interpret_peer_language`` is ``peer_language``, ``interpret_origin_voice_id`` is
``voice_id`` and ``interpret_peer_voice_id`` is ``peer_voice_id``. What changes compared with the earlier behavior, where ``both`` created two interpretations:

* One ``interpret_created`` and one ``interpret_ended`` webhook per started interpretation instead of two. An interpretation that fails to start sends only ``interpret_ended``.
* The list by the connected call (``GET /interprets``) no longer shows an interpretation for that call. The interpretation is on the origin call
  and carries the connected call in ``peer_call_id``.
* ``interpret_speakers`` ``peer`` no longer sits on the connected call: the interpreted voice is played to the origin call only. In a two party
  connect both reach the same listener.
* The utterance events keep ``speaker_call_id`` and ``listener_call_id`` for both directions.
* The number of concurrent interpretations a connect uses is unchanged: ``both`` uses two.

Events
------
The ``interpret_created``, ``interpret_ended`` and ``interpret_deleted`` events carry the :ref:`Interpret <interpret-struct-interpret>`.
The ``interpret_utterance_created`` event carries the :ref:`Utterance <interpret-struct-utterance>`, and ``interpret_utterance_failed`` is
published when an utterance could not be interpreted. It carries the failed ``stage`` and, for a translation failure, an ``error`` class
(see :ref:`Utterance failed <interpret-struct-utterance-failed>`).
