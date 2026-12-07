.. _provider-diagnosis-tutorial:

Diagnosis Tutorial
==================

Prerequisites
+++++++++++++

* An authentication token with **ProjectSuperAdmin** permission.
* The ``id`` of the provider to diagnose, from ``GET /providers``.
* (Optional) A number you own for ``invite_probe`` or ``real_call``. The provider can charge these calls (``real_call`` is not billed by VoIPBin).

Run the free checks
-------------------

Send an empty body to run ``static``, ``signal`` and ``inbound``.

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/providers/4dbeabd6-f397-4375-95d2-a38411e07ed1/diagnoses?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{}'

The answer is ``202`` with a report in the ``running`` state. Poll it until ``status`` is ``completed`` or ``failed``.

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/providers/4dbeabd6-f397-4375-95d2-a38411e07ed1/diagnoses/6f1b0d3c-7a52-4f6b-9a4e-2d6f5f9c1a10?token=<YOUR_AUTH_TOKEN>'

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/providers/4dbeabd6-f397-4375-95d2-a38411e07ed1/diagnoses/latest?token=<YOUR_AUTH_TOKEN>'

Preview the dial string
-----------------------

Add ``destination`` to the ``static`` scenario to see the request URI and headers that a call would send, without sending anything.

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/providers/4dbeabd6-f397-4375-95d2-a38411e07ed1/diagnoses?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "scenarios": ["static"],
            "destination": "+15550100001"
        }'

Probe with one INVITE (can be billed)
-------------------------------------

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/providers/4dbeabd6-f397-4375-95d2-a38411e07ed1/diagnoses?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "scenarios": ["signal", "invite_probe"],
            "destination": "+15550100001"
        }'

Read ``invite_probe.result``: a ringing answer passes, ``answered_billable`` is a warning (the provider can bill the answered probe), and a rejection names the likely cause in ``hint_code``.

Real call (no VoIPBin billing, carrier cost possible)
-----------------------------------------------------

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/providers/4dbeabd6-f397-4375-95d2-a38411e07ed1/diagnoses?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "scenarios": ["real_call"],
            "destination": "+15550100001",
            "source": "+15550100002"
        }'

Answer the call, press one digit after the prompt and speak to hear the echo. The call is cut at 60 seconds after answer, and in any case 90 seconds after creation.

Observe an inbound call
-----------------------

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/providers/4dbeabd6-f397-4375-95d2-a38411e07ed1/diagnoses?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "scenarios": ["inbound"],
            "inbound_number_id": "550e8400-e29b-41d4-a716-446655440000",
            "observe_inbound": true
        }'

Poll the report. When the ``inbound.observe`` step is ``running``, read ``evidence.observe_until`` and call the number from your own phone before that time. The window is 120 seconds.

Ask the helper
--------------

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/provider_helper/status?token=<YOUR_AUTH_TOKEN>'

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/providers/4dbeabd6-f397-4375-95d2-a38411e07ed1/diagnoses/6f1b0d3c-7a52-4f6b-9a4e-2d6f5f9c1a10/interpret?token=<YOUR_AUTH_TOKEN>'

The answer holds a plain English ``message`` and ``suggestions``. Nothing is applied automatically. To apply a suggestion, update the provider yourself:

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/providers/4dbeabd6-f397-4375-95d2-a38411e07ed1?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{"codecs": "PCMU"}'

Check the call history of a provider
------------------------------------

The ``history`` scenario counts the calls that ended on the routes of the provider in the last 24 hours. It sends nothing and is free, but it is not part of the default scenarios:

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/providers/4dbeabd6-f397-4375-95d2-a38411e07ed1/diagnoses?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "scenarios": ["history"]
        }'

Read ``history.calls`` in the report: ``calls_total``, ``calls_answered_pct`` and ``calls_failed_pct`` show how the calls ended. A warning (``history_high_failure``) means a large share ended with the hangup reason ``failed``. That reason also covers numbers that cannot be routed, so look at the calls themselves before you blame the provider. With fewer than 20 calls the step is skipped (``history_insufficient_sample``).

Download the packets of a step
------------------------------

A step that sent SIP packets (``signal.options``, ``invite_probe.result``, ``inbound.observe`` and the ``real_call`` steps) has a pcap. Download it with the step id from the report:

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/providers/4dbeabd6-f397-4375-95d2-a38411e07ed1/diagnoses/6f1b0d3c-7a52-4f6b-9a4e-2d6f5f9c1a10/steps/invite_probe.result/pcap?token=<YOUR_AUTH_TOKEN>' \
        --output diagnosis-6f1b0d3c-invite_probe.result.pcap

The answer is a pcap file. When there is nothing to download, the answer is an error with a ``reason`` instead of an empty file: ``PCAP_NOT_APPLICABLE``, ``PCAP_NO_SIP_CALL_ID`` or ``PCAP_NO_PACKETS`` (all 404), see the table below.

Errors
------

+---------------------------+------------------------------------------------------------+
| HTTP Status               | Cause and Fix                                              |
+===========================+============================================================+
| 400 Bad Request           | Invalid JSON, an unknown scenario, an invalid number or    |
|                           | an ``inbound_number_id`` that is not yours.                |
+---------------------------+------------------------------------------------------------+
| 403 Forbidden             | Not a ProjectSuperAdmin, or a direct-access token.         |
+---------------------------+------------------------------------------------------------+
| 404 Not Found             | The provider or the diagnosis does not exist, or the       |
|                           | diagnosis belongs to another provider. The pcap call also  |
|                           | answers 404 when the step is not in the report or has no   |
|                           | packet to download: ``PCAP_NOT_APPLICABLE``,               |
|                           | ``PCAP_NO_SIP_CALL_ID`` or ``PCAP_NO_PACKETS``.            |
+---------------------------+------------------------------------------------------------+
| 409 Conflict              | ``diagnosis_running``: a diagnosis of this provider is     |
|                           | still running. Wait and poll it. The interpret call also   |
|                           | answers 409 ``DIAGNOSIS_RUNNING`` while the report is      |
|                           | running. The pcap call answers 409 ``STEP_RUNNING`` while  |
|                           | the step is running.                                       |
+---------------------------+------------------------------------------------------------+
| 429 Too Many Requests     | ``rate_limit_invite_probe`` or ``rate_limit_real_call``:   |
|                           | the limit of 5 per provider per hour was reached. The      |
|                           | helper can also answer 429 when it is busy or its daily    |
|                           | limit is reached.                                          |
+---------------------------+------------------------------------------------------------+
| 503 Service Unavailable   | The helper took too long or is temporarily unavailable.    |
|                           | The pcap call answers 503 when the capture service did     |
|                           | not answer.                                                |
+---------------------------+------------------------------------------------------------+
