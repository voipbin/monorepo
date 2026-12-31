.. _speaking-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** 3 tokens per minute of the session, rounded up.
   * **Async:** No. ``POST https://api.voipbin.net/v1.0/speakings`` responds after the session has started, normally with status ``active``. You can then call ``POST https://api.voipbin.net/v1.0/speakings/{id}/say`` right away.

The Speaking API enables you to inject synthesized speech into live calls and conferences in real-time. You can choose from multiple TTS providers, select specific voices, control audio direction (who hears the speech), and queue multiple speech segments for continuous playback.

Key capabilities:

- Inject synthesized speech into live calls and conferences
- Choose from multiple TTS providers (ElevenLabs, Google Cloud, AWS)
- Select specific voices or use provider defaults
- Control audio direction (the party on the call, the other side, or both)
- Queue multiple speech segments


How Speaking Works
------------------

The Speaking API synthesizes text-to-speech in real-time and delivers it to the specified audio target—either a call or a conference bridge.

::

   +--------+        +----------------+        +-------------+
   |  Call  |<-audio-|  TTS Engine    |<-text--|  Your App   |
   +--------+        +----------------+        | POST /say   |
                            |                  +-------------+
   +------------+           |
   | Conference |<--audio---+
   +------------+

**Key components:**

- **Audio Target:** A live call or conference that will receive the synthesized audio
- **TTS Engine:** The voice synthesis provider (ElevenLabs, Google Cloud, or AWS)
- **Your App:** Sends text via ``POST https://api.voipbin.net/v1.0/speakings/{id}/say`` to be synthesized and played


Speaking Lifecycle
------------------

Each speaking session progresses through a series of states from creation through termination.

::

   POST /speakings
        |
        v
   +-------------+                    +-------------+
   | initiating  |----setup done----->|   active    |
   +-------------+                    +------+------+
                                            |
                          POST /speakings/{id}/stop,
                          or the call or conference bridge ends
                                            |
                                            v
                                     +-------------+
                                     |   stopped   |
                                     +-------------+

**Status values:**

=========== ============
Status      Description
=========== ============
initiating  TTS session is being set up. ``POST https://api.voipbin.net/v1.0/speakings`` responds after this step, so a new session is normally already ``active``. Do not call ``/say`` in this state.
active      TTS session is ready. You can send text via ``POST https://api.voipbin.net/v1.0/speakings/{id}/say``. The status stays ``active`` until you stop the session or the call or conference bridge ends.
stopped     The call or conference bridge ended, the session was stopped via ``POST https://api.voipbin.net/v1.0/speakings/{id}/stop``, or it could not be started. It cannot be used again. The session time is counted until the session is stopped. When the call or conference bridge ended before that, the time is normally counted only up to its end.
=========== ============

.. note:: **AI Implementation Hint**

   Check that ``status`` in the ``POST https://api.voipbin.net/v1.0/speakings`` response is ``active``, then call ``POST https://api.voipbin.net/v1.0/speakings/{id}/say``. Sending text to a session that is not ``active`` returns ``404 Not Found``. Only one open speaking session per call is allowed. Create a new session only after the previous one is ``stopped``.


Providers
---------

The Speaking API supports multiple TTS providers, each with distinct voice libraries and pricing.

=========== ============
Provider    Description
=========== ============
elevenlabs  ElevenLabs TTS. High-quality neural voices with natural intonation. Default provider if omitted.
gcp         Google Cloud Text-to-Speech. Chirp 3 HD voices only (for example ``en-US-Chirp3-HD-Charon``).
aws         Amazon Polly standard voices. Send plain text. SSML tags are not supported.
piper       Local text-to-speech for English and Spanish only. Used only when requested, on a deployment that runs the local speech service; for another language elevenlabs is used instead.
=========== ============

The ``provider`` field is optional and defaults to ``elevenlabs`` if omitted.

The ``voice_id`` field is optional too. If omitted, ``elevenlabs`` uses a default multilingual voice, and ``gcp`` and ``aws`` use a default English voice whatever ``language`` is. To speak another language with ``gcp`` or ``aws``, set a ``voice_id`` of that language.


Direction
---------

Control who hears the synthesized speech by specifying the audio direction.

=========== ============
Direction   Description
=========== ============
in          The other side hears the speech (the connected party, or the other participants of a conference). The party on the call does not.
out         The party on the call hears the speech. The other side does not.
both        Both sides hear the speech.
=========== ============

The ``reference_id`` must be a resource of your own customer.

The direction is relative to the call in ``reference_id``. Always set it for a call: without a ``direction``, no one hears the speech.


Reference Types
---------------

Attach the speaking session to either a call or a conference.

=========== ============
Type        Description
=========== ============
call        Attach TTS to a live call. The ``reference_id`` is a call ID from ``GET https://api.voipbin.net/v1.0/calls``.
confbridge  Attach TTS to an internal conference bridge. The ``reference_id`` is an internal bridge ID, not the ``id`` of a conference in ``GET https://api.voipbin.net/v1.0/conferences``.
=========== ============

To speak into a conference, use ``call`` with the call of one participant and the direction ``both``. Every participant hears the speech. The call ID is the ``reference_id`` of the participant in ``GET https://api.voipbin.net/v1.0/conferencecalls``.


Best Practices
--------------

- Check that the status is ``active`` before sending text via ``POST https://api.voipbin.net/v1.0/speakings/{id}/say``
- Keep individual say requests within 5,000 bytes. A longer text is refused with ``400``. A non-English character can take several bytes
- Send short texts with ``/say``. With ``elevenlabs`` (the default provider), speech that is already generated can still play after ``flush``
- A session ends by itself when its call or conference bridge ends. To stop it earlier, and to stop counting the session time, call ``POST https://api.voipbin.net/v1.0/speakings/{id}/stop``
- Choose direction based on use case: ``out`` for IVR prompts and for coaching an agent (attach the session to the call of the agent), ``both`` for announcements, ``in`` to speak only to the other side
- A session created while the call is ending can be returned with status ``stopped``. Check the status before you send text


Troubleshooting
---------------

* **400 Bad Request:**
    * **Cause:** ``reference_type`` is not ``call`` or ``confbridge``, ``reference_id`` is not a UUID, ``direction`` is not valid, or the ``text`` of ``/say`` is empty or longer than 5,000 bytes. The ``language`` code is not checked.
    * **Fix:** Correct the field named in the error message.

* **403 Forbidden:**
    * **Cause:** The speaking session belongs to another customer, or your agent is not a customer admin or manager. When creating a session, ``reference_id`` is not a resource of your own customer.
    * **Fix:** Use a session from ``GET https://api.voipbin.net/v1.0/speakings`` and an account with the admin or manager permission. When creating a session, use a ``reference_id`` of your own customer.

* **404 Not Found:**
    * **Cause:** The speaking session ID does not exist, or ``/say`` or ``/flush`` was sent to a session that is not ``active``. When creating a session, the call or confbridge in ``reference_id`` does not exist.
    * **Fix:** Check the session via ``GET https://api.voipbin.net/v1.0/speakings/{id}``. If it is ``stopped``, create a new one.

* **500 Internal Server Error when creating a session:**
    * **Cause:** The call already has an open speaking session, or the call has already ended.
    * **Fix:** Stop the existing session via ``POST https://api.voipbin.net/v1.0/speakings/{id}/stop`` first. Verify the call status is ``progressing`` via ``GET https://api.voipbin.net/v1.0/calls/{id}``.


Related Documentation
---------------------

- :ref:`Call Overview <call-overview>` - Attaching TTS to calls
- :ref:`Conference Overview <conference-overview>` - Attaching TTS to conferences
- :ref:`Transcribe Overview <transcribe-overview>` - Speech-to-text (the listen counterpart)
- :ref:`Quickstart: Real-Time Voice <quickstart-realtime>` - End-to-end speaking and transcription example
