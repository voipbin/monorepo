.. _speaking-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before using the Speaking API, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`).
* An active call in ``progressing`` status. Create one via ``POST /calls`` and poll ``GET /calls/{id}`` until answered. To speak into a conference, use the call of one of its participants.
* (Optional) A language code in BCP47 format (e.g., ``en-US``, ``ko-KR``, ``ja-JP``).
* (Optional) A provider-specific voice ID. Defaults to the provider's default voice if omitted.

.. note:: **AI Implementation Hint**

   The call must be in ``progressing`` status before attaching a speaking session.
   Poll ``GET /calls/{id}`` until ``status`` is ``progressing``. If the call reaches
   ``hangup`` status, the call was not answered and you must retry. For conferences,
   at least one participant must have joined, because the session is attached to the call of a participant.


Create a Speaking Session
-------------------------

Attach a TTS session to a live call. The API responds with ``201 Created`` after the session has started, so ``status`` is normally ``active``.

.. code::

   $ curl --location --request POST 'https://api.voipbin.net/v1.0/speakings?token=<YOUR_AUTH_TOKEN>' \
   --header 'Content-Type: application/json' \
   --data-raw '{
       "reference_type": "call",
       "reference_id": "12f8f1c9-a6c3-4f81-93db-ae445dcf188f",
       "language": "en-US",
       "direction": "both"
   }'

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
       "tm_update": "2025-06-15T14:30:00.623456Z"
   }

You can check the session at any time:

.. code::

   $ curl --location --request GET 'https://api.voipbin.net/v1.0/speakings/a1b2c3d4-e5f6-7890-abcd-ef1234567890?token=<YOUR_AUTH_TOKEN>'

   {
       "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
       "status": "active",
       ...
   }

When ``status`` is ``active``, you can send text right away.


Send Text to Speak
-------------------

Once the session is ``active``, send text to be synthesized and played into the call.

.. code::

   $ curl --location --request POST 'https://api.voipbin.net/v1.0/speakings/a1b2c3d4-e5f6-7890-abcd-ef1234567890/say?token=<YOUR_AUTH_TOKEN>' \
   --header 'Content-Type: application/json' \
   --data-raw '{
       "text": "Hello! This is your AI agent speaking. How can I help you today?"
   }'

   {
       "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
       "status": "active",
       "reference_type": "call",
       "reference_id": "12f8f1c9-a6c3-4f81-93db-ae445dcf188f",
       ...
   }

You can call ``/say`` multiple times to queue additional speech segments. Each segment is synthesized and played in order. Maximum text length per request is 5,000 bytes. A non-English character can take several bytes.


Choose a TTS Provider
---------------------

Specify the ``provider`` field when creating a session to select a TTS engine. If omitted, ElevenLabs is used by default.

**ElevenLabs (default):**

.. code::

   {
       "reference_type": "call",
       "reference_id": "<call-id>",
       "language": "en-US",
       "provider": "elevenlabs",
       "direction": "both"
   }

ElevenLabs provides high-quality neural voices with natural intonation. This is the default provider—if ``provider`` is omitted, ElevenLabs is used.

**Google Cloud TTS:**

.. code::

   {
       "reference_type": "call",
       "reference_id": "<call-id>",
       "language": "en-US",
       "provider": "gcp",
       "direction": "both"
   }

Google Cloud TTS uses Chirp 3 HD voices. A ``voice_id`` must be a Chirp 3 HD voice name, for example ``ko-KR-Chirp3-HD-Aoede``.

**Amazon Polly:**

.. code::

   {
       "reference_type": "call",
       "reference_id": "<call-id>",
       "language": "en-US",
       "provider": "aws",
       "direction": "both"
   }

Amazon Polly provides standard voices. Send plain text. SSML tags are not supported.


Select a Voice
--------------

Use the ``voice_id`` field to choose a specific voice from the provider's voice library.

.. code::

   $ curl --location --request POST 'https://api.voipbin.net/v1.0/speakings?token=<YOUR_AUTH_TOKEN>' \
   --header 'Content-Type: application/json' \
   --data-raw '{
       "reference_type": "call",
       "reference_id": "12f8f1c9-a6c3-4f81-93db-ae445dcf188f",
       "language": "en-US",
       "provider": "elevenlabs",
       "voice_id": "21m00Tcm4TlvDq8ikWAM",
       "direction": "both"
   }'

   {
       "id": "b2c3d4e5-f6a7-8901-bcde-f23456789012",
       "provider": "elevenlabs",
       "voice_id": "21m00Tcm4TlvDq8ikWAM",
       "status": "active",
       ...
   }

The ``voice_id`` is provider-specific. Obtain available voice IDs from your TTS provider's documentation. If omitted, ``elevenlabs`` uses a default multilingual voice, and ``gcp`` and ``aws`` use a default English voice whatever ``language`` is. To speak another language with ``gcp`` or ``aws``, set a ``voice_id`` of that language.


Control Audio Direction
-----------------------

The ``direction`` field controls who hears the synthesized speech. It is relative to the call in ``reference_id``. Always set it for a call: without a ``direction``, no one hears the speech.

**Both directions (announcements):**

Use ``"direction": "both"`` when both parties should hear the speech. Suitable for announcements, greetings, or AI agent conversations.

.. code::

   {
       "direction": "both"
   }

**Outgoing only (IVR prompts, agent coaching):**

Use ``"direction": "out"`` so only the party on the call hears the speech. The other side does not. Suitable for IVR-style prompts. For real-time agent coaching or whisper prompts, attach the session to the call of the agent.

.. code::

   {
       "direction": "out"
   }

**Incoming only (the other side):**

Use ``"direction": "in"`` so only the other side hears the speech: the connected party, or the other participants of a conference. The party on the call does not.

.. code::

   {
       "direction": "in"
   }


Flush the Speech Queue
----------------------

Ask the provider to flush the text sent so far. The session stays open. With ``elevenlabs`` (the default provider), speech that is already generated or queued can still play.

.. code::

   $ curl --location --request POST 'https://api.voipbin.net/v1.0/speakings/a1b2c3d4-e5f6-7890-abcd-ef1234567890/flush?token=<YOUR_AUTH_TOKEN>'

   {
       "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
       "status": "active",
       "reference_type": "call",
       "reference_id": "12f8f1c9-a6c3-4f81-93db-ae445dcf188f",
       ...
   }

After flushing, you can send new text via ``/say`` to continue the conversation.


Attach Speaking to a Conference
-------------------------------

To speak into a conference, attach the session to the call of one participant with the direction ``both``. All participants hear the synthesized speech. The ``id`` of a conference cannot be used as the ``reference_id``.

Get the call ID of a participant from the ``reference_id`` field of ``GET /conferencecalls``. Then create the session:

.. code::

   $ curl --location --request POST 'https://api.voipbin.net/v1.0/speakings?token=<YOUR_AUTH_TOKEN>' \
   --header 'Content-Type: application/json' \
   --data-raw '{
       "reference_type": "call",
       "reference_id": "c0d1e2f3-a4b5-6c7d-8e9f-0a1b2c3d4e5f",
       "language": "en-US",
       "provider": "elevenlabs",
       "direction": "both"
   }'

   {
       "id": "d4e5f6a7-b8c9-0123-def4-567890123456",
       "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
       "reference_type": "call",
       "reference_id": "c0d1e2f3-a4b5-6c7d-8e9f-0a1b2c3d4e5f",
       "language": "en-US",
       "provider": "elevenlabs",
       "direction": "both",
       "status": "active",
       "tm_create": "2025-06-15T15:00:00.123456Z",
       "tm_update": "2025-06-15T15:00:00.623456Z"
   }

The session follows the call of that participant. If the participant leaves, stop the session and attach a new one to the call of another participant.


Stop and Delete a Speaking Session
----------------------------------

When finished, stop the session, then delete it.

**Stop the session:**

.. code::

   $ curl --location --request POST 'https://api.voipbin.net/v1.0/speakings/a1b2c3d4-e5f6-7890-abcd-ef1234567890/stop?token=<YOUR_AUTH_TOKEN>'

   {
       "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
       "status": "stopped",
       ...
   }

**Delete the session:**

.. code::

   $ curl --location --request DELETE 'https://api.voipbin.net/v1.0/speakings/a1b2c3d4-e5f6-7890-abcd-ef1234567890?token=<YOUR_AUTH_TOKEN>'

A session stops by itself when its call or conference bridge ends. Stop it with ``POST /speakings/{id}/stop`` to end it earlier. Deleting a session that is still ``active`` stops it first. The session time is counted until the session is stopped. When the call or conference bridge ended before that, the time is normally counted only up to its end.


Troubleshooting
---------------

* **400 Bad Request:**
    * **Cause:** ``reference_type`` is not valid, ``reference_id`` is not a UUID, ``direction`` is not valid, or the ``text`` of ``/say`` is empty or longer than 5,000 bytes. The ``language`` code is not checked.
    * **Fix:** Correct the field named in the error message.

* **403 Forbidden:**
    * **Cause:** The speaking session belongs to another customer, or your agent is not a customer admin or manager. When creating a session, ``reference_id`` is not a resource of your own customer.
    * **Fix:** Use a session from ``GET /speakings`` and an account with the admin or manager permission. When creating a session, use a ``reference_id`` of your own customer.

* **404 Not Found:**
    * **Cause:** The speaking session ID does not exist, or ``/say`` or ``/flush`` was sent to a session that is not ``active``. When creating a session, the call or confbridge in ``reference_id`` does not exist.
    * **Fix:** Check the session via ``GET /speakings/{id}``. If it is ``stopped``, create a new one.

* **500 Internal Server Error when creating a session:**
    * **Cause:** The call already has an open speaking session, or the call has already ended.
    * **Fix:** Stop the existing session via ``POST /speakings/{id}/stop`` first. Verify the call status is ``progressing`` via ``GET /calls/{id}``.
