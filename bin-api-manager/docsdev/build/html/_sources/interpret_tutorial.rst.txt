.. _interpret-tutorial:

Tutorial
========

Prerequisites
+++++++++++++
* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`). The requests under ``/service_agents`` need the token of a signed-in agent; an access key does not work for them.
* Two calls that are connected to each other (for example a call routed by the ``connect`` action). Obtain the call id from ``GET /calls``.

One interpretation belongs to one call (the requested call). ``direction`` is relative to that call: ``out`` (default) lets the other party
hear the speech of the call interpreted, ``in`` lets the call hear the speech of the other party interpreted, and ``both`` does both
(and uses two of the concurrent interpretation limit). Only the requested call is controlled; the other call is never changed.

Start an interpretation
-----------------------

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/interprets?token=<your-token>' \
        -H 'Content-Type: application/json' \
        -d '{
            "call_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
            "language": "en-US",
            "peer_language": "es-ES",
            "keep_original_audio": false
        }'

    {
        "id": "3f6c8d2a-5b1e-4a7c-9d0f-2e4b6a8c0d11",
        "call_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "peer_call_id": "b2c3d4e5-f6a7-8901-bcde-f12345678901",
        "language": "en-US",
        "peer_language": "es-ES",
        "status": "progressing",
        ...
    }

The response is ``409`` when the call already has an interpretation or is not a progressing two party call, ``400`` when a
language is not supported or both languages are equal, ``429`` above the concurrent limit, and ``503`` when the translation provider is not configured,
the interpretation could not be started, or the request timed out. After a timeout the interpretation may have started, so check with ``GET /interprets`` before you send the request again.

Interpret both directions of one call
-------------------------------------

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/interprets?token=<your-token>' \
        -H 'Content-Type: application/json' \
        -d '{
            "call_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
            "language": "en-US",
            "peer_language": "es-ES",
            "direction": "both",
            "voice_id": "21m00Tcm4TlvDq8ikWAM",
            "peer_voice_id": "AZnzlk1XvdvUeBnXmlld"
        }'

``voice_id`` is what the call ``a1b2c3d4-...`` hears (in ``en-US``) and ``peer_voice_id`` is what the other party hears (in ``es-ES``). With
``"direction": "in"`` only ``voice_id`` is accepted, with ``"direction": "out"`` only ``peer_voice_id``; the other one is rejected with
``INVALID_VOICE``.

Start it as an agent on the own call
------------------------------------

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/service_agents/interprets?token=<agent-token>' \
        -H 'Content-Type: application/json' \
        -d '{
            "call_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
            "language": "en-US",
            "peer_language": "es-ES",
            "direction": "in"
        }'

The call must be the own leg of the agent (see :ref:`Agent API and own leg <interpret-overview-service_agent>`). Any other call returns
the same ``403`` error. List the interpretations of the own call with ``GET /service_agents/interprets?call_id=<call-id>``, and use
``GET /service_agents/interprets/{id}``, ``POST /service_agents/interprets/{id}/stop`` and
``GET /service_agents/interprets/{id}/utterances`` on an interpretation of the own call.
The ``GET`` requests also work after the call ended, so the interpretation can be shown in the call history. Start and stop need a
``progressing`` call and return ``403`` after the call ended.

Start it from a connect action
------------------------------

.. code::

    {
        "type": "connect",
        "option": {
            "destinations": [{"type": "tel", "target": "+821100000001"}],
            "interpret_origin_language": "en-US",
            "interpret_peer_language": "es-ES",
            "interpret_speakers": "both"
        }
    }

``interpret_speakers`` is ``both`` (default), ``origin`` or ``peer``. One interpretation is created on the call that runs the connect:
``both`` is direction ``both``, ``origin`` is direction ``out`` and ``peer`` is direction ``in``. Both languages are given from the point
of view of that call. ``GET /interprets`` shows the interpretation on that call, with the connected call in ``peer_call_id``.

Read the utterances
-------------------

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/interprets/3f6c8d2a-5b1e-4a7c-9d0f-2e4b6a8c0d11/utterances?token=<your-token>'

    {
        "result": [
            {
                "id": "9a8b7c6d-5e4f-4321-8765-0fedcba98765",
                "speaker_language": "en-US",
                "listener_language": "es-ES",
                "speech_text": "Hello, how can I help you?",
                "translated_text": "Hola, en que puedo ayudarle?",
                "latency_ms": 1500,
                ...
            }
        ],
        "next_page_token": "2026-12-04T10:15:35.000000Z"
    }

Stop and delete
---------------

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/interprets/3f6c8d2a-5b1e-4a7c-9d0f-2e4b6a8c0d11/stop?token=<your-token>'
    $ curl -X DELETE 'https://api.voipbin.net/v1.0/interprets/3f6c8d2a-5b1e-4a7c-9d0f-2e4b6a8c0d11?token=<your-token>'

An interpretation that is still active must be stopped before it is deleted (``409`` otherwise). Deleting removes its utterances.
