.. _ai-voice-agent-integration-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before building a custom AI voice agent, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`).
* A source phone number in E.164 format (e.g., ``+15551234567``). List your numbers via ``GET /numbers``. For an extension destination, a free virtual number works. For a phone number destination, it must be a normal number. To use a normal number, run VoIPBin on your own server with your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
* A destination phone number or extension (``{"type": "extension", "target_name": "<extension>"}``) to call.
* A webhook URL or WebSocket connection to receive ``transcript_created`` events. Configure your webhook URL via ``PUT https://api.voipbin.net/v1.0/customer``.
* An AI backend (LLM, RAG, or NLP system) that can receive text and return a response.

.. note:: **AI Implementation Hint**

   Start the transcription and speaking sessions after the call reaches ``progressing`` status (answered, audio flowing). The API also accepts a call in ``dialing`` or ``ringing`` status, but there is no conversation yet. After the call has ended, both requests fail with ``500``.


Step 1: Create an Outbound Call
-------------------------------

Create a call to the destination. The call hangs up when its actions end, so this example uses a ``sleep`` action to keep it open for up to 10 minutes. Wait for the answer before you start STT and TTS.

**Request:**

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/calls?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "source": {
                "type": "tel",
                "target": "+15551234567"
            },
            "destinations": [
                {
                    "type": "tel",
                    "target": "+15559876543"
                }
            ],
            "actions": [
                {
                    "type": "sleep",
                    "option": {
                        "duration": 600000
                    }
                }
            ]
        }'

**Response (200 OK):**

.. code::

    {
        "calls": [
            {
                "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
                "status": "dialing",
                "source": {
                    "type": "tel",
                    "target": "+15551234567"
                },
                "destination": {
                        "type": "tel",
                        "target": "+15559876543"
                },
                ...
            }
        ],
        "groupcalls": []
    }

A ``tel`` or ``sip`` destination returns a call in ``calls``. Its ``id`` (``calls[0].id``) is your ``call_id``, the UUID you will use for transcription and speaking sessions. An ``extension`` or ``agent`` destination returns a groupcall in ``groupcalls`` instead. Take the call ID from its ``call_ids`` field (``groupcalls[0].call_ids[0]``). If ``call_ids`` is missing, which is common for an ``agent``, get each ID of ``groupcall_ids`` with ``GET /groupcalls/{id}`` and look at its ``call_ids``. Repeat this for the ``groupcall_ids`` of that groupcall until you find a call ID: groupcalls can be nested more than once. A phone that rings by push has a call ID only after it answers. After the answer, ``answer_call_id`` of the first groupcall is the ID of the answered call at any depth. Wait for the call to reach ``progressing`` status by listening for a ``call_progressing`` webhook event, or poll ``GET /calls/{call_id}`` until ``status`` is ``progressing``.


Step 2: Start Transcription
----------------------------

Once the call is in ``progressing`` status, start a transcription session.

**Request:**

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/transcribes?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "reference_type": "call",
            "reference_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
            "language": "en-US",
            "direction": "both"
        }'

**Response (200 OK):**

.. code::

    {
        "id": "550e8400-e29b-41d4-a716-446655440000",
        "customer_id": "7c4d2f3a-1b8e-4f5c-9a6d-3e2f1a0b4c5d",
        "activeflow_id": "00000000-0000-0000-0000-000000000000",
        "on_end_flow_id": "00000000-0000-0000-0000-000000000000",
        "reference_type": "call",
        "reference_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "status": "progressing",
        "language": "en-US",
        "direction": "both",
        "provider": "",
        "tm_create": "2026-01-15T09:30:00.000000Z",
        "tm_update": null,
        "tm_delete": null
    }

Save the ``id`` value — this is your ``transcribe_id`` (UUID).


Step 3: Create a Speaking Session
----------------------------------

Create a speaking session on the same call so you can inject TTS audio.

**Request:**

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/speakings?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "reference_type": "call",
            "reference_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
            "language": "en-US",
            "provider": "elevenlabs",
            "voice_id": "21m00Tcm4TlvDq8ikWAM",
            "direction": "both"
        }'

**Response (201 Created):**

.. code::

    {
        "id": "b2c3d4e5-f6a7-8901-bcde-f12345678901",
        "customer_id": "7c4d2f3a-1b8e-4f5c-9a6d-3e2f1a0b4c5d",
        "reference_type": "call",
        "reference_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "language": "en-US",
        "provider": "elevenlabs",
        "voice_id": "21m00Tcm4TlvDq8ikWAM",
        "direction": "both",
        "status": "active",
        "tm_create": "2026-01-15T09:30:01.000000Z",
        "tm_update": "2026-01-15T09:30:01.000000Z"
    }

Save the ``id`` value — this is your ``speaking_id`` (UUID). The API responds after the session has started, so ``status`` is already ``active`` and you can send text right away.


Step 4: Send an Initial Greeting
----------------------------------

Once the speaking session is ``active``, send an initial greeting to the caller.

**Request:**

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/speakings/b2c3d4e5-f6a7-8901-bcde-f12345678901/say?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "text": "Hello, thank you for calling. How can I help you today?"
        }'

**Response (200 OK):**

.. code::

    {
        "id": "b2c3d4e5-f6a7-8901-bcde-f12345678901",
        "status": "active",
        ...
    }

The caller now hears the greeting. VoIPBin synthesizes the text using the configured TTS provider and voice.


Step 5: Receive and Process Transcripts
-----------------------------------------

When the caller responds, VoIPBin delivers a ``transcript_created`` event to your webhook URL.

**Webhook Payload:**

.. code::

    {
        "type": "transcript_created",
        "data": {
            "id": "9d59e7f0-7bdc-4c52-bb8c-bab718952050",
            "customer_id": "7c4d2f3a-1b8e-4f5c-9a6d-3e2f1a0b4c5d",
            "transcribe_id": "550e8400-e29b-41d4-a716-446655440000",
            "direction": "in",
            "message": "Hi, I need help with my account balance.",
            "offset_ms": 8991,
            "tm_create": "2026-01-15T09:30:15.000000Z"
        }
    }

**Process in your AI backend:**

.. code::

    # Python example — webhook handler
    from flask import Flask, request, jsonify
    import requests

    VOIPBIN_TOKEN = "<YOUR_AUTH_TOKEN>"
    TRANSCRIBE_ID = "550e8400-e29b-41d4-a716-446655440000"
    SPEAKING_ID = "b2c3d4e5-f6a7-8901-bcde-f12345678901"

    app = Flask(__name__)

    @app.route('/webhook', methods=['POST'])
    def handle_webhook():
        payload = request.get_json()

        if payload.get('type') == 'transcript_created':
            transcript = payload['data']

            # Only process caller's speech (direction: "in")
            if transcript['direction'] == 'in':
                caller_text = transcript['message']

                # Send to your LLM
                ai_response = call_your_llm(caller_text)

                # Send AI response back to the call via Speaking API
                requests.post(
                    f'https://api.voipbin.net/v1.0/speakings/{SPEAKING_ID}/say?token={VOIPBIN_TOKEN}',
                    json={'text': ai_response}
                )

        return jsonify({'status': 'ok'}), 200

    def call_your_llm(text):
        # Replace with your actual LLM call
        # e.g., OpenAI, Anthropic, local model, etc.
        return f"I understand you need help with: {text}"


Step 6: Handle Interruptions
------------------------------

If the caller speaks while TTS is playing, you receive a new ``transcript_created`` event. Call ``/flush`` before sending the new response. With ``elevenlabs`` (the default provider), speech that is already generated can still play first.

.. code::

    @app.route('/webhook', methods=['POST'])
    def handle_webhook():
        payload = request.get_json()

        if payload.get('type') == 'transcript_created':
            transcript = payload['data']

            if transcript['direction'] == 'in':
                # Flush the text sent so far
                requests.post(
                    f'https://api.voipbin.net/v1.0/speakings/{SPEAKING_ID}/flush?token={VOIPBIN_TOKEN}'
                )

                # Process and respond
                ai_response = call_your_llm(transcript['message'])
                requests.post(
                    f'https://api.voipbin.net/v1.0/speakings/{SPEAKING_ID}/say?token={VOIPBIN_TOKEN}',
                    json={'text': ai_response}
                )

        return jsonify({'status': 'ok'}), 200


Step 7: Clean Up on Call End
-----------------------------

When the call ends, the transcription and speaking sessions of the call stop by themselves. A cleanup on your side is needed only for your own state. To end a session while the call goes on, send its ``stop`` request, for example:

Listen for the ``call_hangup`` webhook event if you keep data about the call. Sending ``stop`` here is harmless:

.. code::

    if payload.get('type') == 'call_hangup':
        call_id = payload['data']['id']

        # Stop transcription
        requests.post(
            f'https://api.voipbin.net/v1.0/transcribes/{TRANSCRIBE_ID}/stop?token={VOIPBIN_TOKEN}'
        )

        # Stop speaking
        requests.post(
            f'https://api.voipbin.net/v1.0/speakings/{SPEAKING_ID}/stop?token={VOIPBIN_TOKEN}'
        )

.. note:: **AI Implementation Hint**

   Transcription and speaking sessions stop automatically when the call ends. The session time of a speaking session is counted until it is stopped. When the call ended before that, the time is normally counted only up to the end of the call.


Complete Python Example
------------------------

This example combines all steps into a complete webhook server that implements a custom AI voice agent. It handles every answered call of your account. The flow of the call must keep the call open, for example with a ``sleep`` action as in Step 1.

.. code::

    from flask import Flask, request, jsonify
    import requests
    import os

    app = Flask(__name__)

    VOIPBIN_BASE = "https://api.voipbin.net/v1.0"
    TOKEN = os.environ.get("VOIPBIN_TOKEN")

    # Store session IDs per call (in production, use a database)
    call_sessions = {}

    @app.route('/webhook', methods=['POST'])
    def webhook():
        payload = request.get_json()
        event_type = payload.get('type')

        if event_type == 'call_progressing':
            handle_call_progressing(payload['data'])

        elif event_type == 'transcript_created':
            handle_transcript(payload['data'])

        elif event_type == 'call_hangup':
            handle_call_hangup(payload['data'])

        return jsonify({'status': 'ok'}), 200

    def handle_call_progressing(call):
        """Call answered — start transcription and speaking."""
        call_id = call['id']

        # Start transcription
        resp = requests.post(
            f'{VOIPBIN_BASE}/transcribes?token={TOKEN}',
            json={
                'reference_type': 'call',
                'reference_id': call_id,
                'language': 'en-US',
                'direction': 'both'
            }
        )
        transcribe_id = resp.json()['id']

        # Create speaking session
        resp = requests.post(
            f'{VOIPBIN_BASE}/speakings?token={TOKEN}',
            json={
                'reference_type': 'call',
                'reference_id': call_id,
                'language': 'en-US',
                'provider': 'elevenlabs',
                'direction': 'both'
            }
        )
        speaking_id = resp.json()['id']

        call_sessions[call_id] = {
            'transcribe_id': transcribe_id,
            'speaking_id': speaking_id
        }

        # Send initial greeting (the session is already active)
        requests.post(
            f'{VOIPBIN_BASE}/speakings/{speaking_id}/say?token={TOKEN}',
            json={'text': 'Hello, how can I help you today?'}
        )

    def handle_transcript(transcript):
        """Process caller speech and respond."""
        if transcript['direction'] != 'in':
            return

        # Find the speaking session for this transcribe
        transcribe_id = transcript['transcribe_id']
        session = next(
            (s for s in call_sessions.values() if s['transcribe_id'] == transcribe_id),
            None
        )
        if not session:
            return

        speaking_id = session['speaking_id']

        # Flush the text sent so far
        requests.post(
            f'{VOIPBIN_BASE}/speakings/{speaking_id}/flush?token={TOKEN}'
        )

        # Generate AI response
        ai_response = call_your_llm(transcript['message'])

        # Send response to caller
        requests.post(
            f'{VOIPBIN_BASE}/speakings/{speaking_id}/say?token={TOKEN}',
            json={'text': ai_response}
        )

    def handle_call_hangup(call):
        """Clean up sessions when call ends."""
        call_id = call['id']
        session = call_sessions.pop(call_id, None)
        if session:
            requests.post(
                f'{VOIPBIN_BASE}/transcribes/{session["transcribe_id"]}/stop?token={TOKEN}'
            )
            requests.post(
                f'{VOIPBIN_BASE}/speakings/{session["speaking_id"]}/stop?token={TOKEN}'
            )

    def call_your_llm(text):
        """Replace with your actual LLM integration."""
        # Example: OpenAI, Anthropic, local model, etc.
        return f"I understand you said: {text}. Let me help you with that."

    if __name__ == '__main__':
        app.run(host='0.0.0.0', port=8080)
