.. _provider-diagnosis-struct:

Diagnosis Structure
===================

.. _provider-diagnosis-struct-diagnosis:

Diagnosis
---------

.. code::

    {
        "id": "<string>",
        "provider_id": "<string>",
        "status": "<string>",
        "scenarios": ["<string>"],
        "destination": "<string>",
        "source": "<string>",
        "inbound_number_id": "<string>",
        "observe_inbound": <boolean>,
        "steps": [
            {
                "id": "<string>",
                "scenario": "<string>",
                "status": "<string>",
                "summary": "<string>",
                "evidence": {},
                "hint_code": "<string>",
                "tm_start": "<string>"
            }
        ],
        "tm_create": "<string>",
        "tm_update": "<string>"
    }

* ``id`` (UUID): The diagnosis id. Returned from ``POST /providers/{id}/diagnoses``.
* ``provider_id`` (UUID): The diagnosed provider. Returned from ``GET /providers``.
* ``status`` (enum string): ``running``, ``completed`` or ``failed``.
* ``scenarios`` (Array of enum string): The requested scenarios: ``static``, ``signal``, ``inbound``, ``history``, ``invite_probe``, ``real_call``.
* ``destination`` (String, omitted when empty): The requested destination number.
* ``source`` (String, omitted when empty): The requested source number.
* ``inbound_number_id`` (UUID, omitted when not given): The requested inbound number.
* ``observe_inbound`` (Boolean, omitted when false): Whether the inbound observation was requested.
* ``steps`` (Array of Step): The steps in the order they ran. See :ref:`Step <provider-diagnosis-struct-step>`.
* ``tm_create`` (string, ISO 8601): Timestamp when the diagnosis was created.
* ``tm_update`` (string, ISO 8601): Timestamp of the last step change.

.. _provider-diagnosis-struct-step:

Step
----

* ``id`` (String): The step id: ``static.fields``, ``static.preview``, ``static.tech``, ``static.health``, ``signal.dns``, ``signal.options``, ``inbound.allowlist``, ``inbound.number``, ``inbound.observe``, ``invite_probe.result``, ``real_call.connect``, ``real_call.dtmf``, ``real_call.media``, ``history.calls`` or ``runner`` (a run level failure).
* ``scenario`` (enum string): The scenario of the step.
* ``status`` (enum string): ``running`` (in progress), ``pass``, ``warn``, ``fail`` or ``skipped``.
* ``summary`` (String): One English line.
* ``evidence`` (Object, omitted when empty): Measured values such as response codes, delays and addresses. The keys depend on the step. While ``inbound.observe`` is ``running``, it holds ``observe_until`` (RFC 3339 time, the end of the 120 second window). The step ``real_call.connect`` holds ``voipbin_billed`` (always ``false``: the call is excluded from VoIPBin billing) and ``carrier_cost_possible`` (always ``true``: the carrier can still charge the call). The keys ``sip_call_ids`` (Array of String: the SIP Call-IDs of the OPTIONS of ``signal.options``, in the order they were sent, and of the probe of ``invite_probe.result``; present when the packets were sent, whatever the verdict) and ``call_id`` (String: the id of the call, on ``inbound.observe`` when a call arrived and on ``real_call.connect``) name the packets of the step. Use the step pcap call to download them. The step ``static.tech`` holds ``tech_prefix_bad_chars``, ``tech_postfix_bad_chars`` (Boolean), ``tech_header_count`` and ``tech_header_control_count`` (Integer); it never holds a value or a header name. The step ``signal.options`` can hold ``rtt_ms_threshold`` (Integer, milliseconds) and the step ``inbound.allowlist`` ``ipv6_count`` (Integer). The step ``history.calls`` can hold ``history_window_hours``, ``history_routes``, ``calls_total``, ``calls_answered``, ``calls_failed``, ``calls_failed_pct``, ``calls_answered_pct`` and ``hangup_reasons`` (Object: the count of calls per hangup reason). The step ``static.health`` can hold ``health_status``, ``health_result_code``, ``health_age_sec``, ``health_stale`` and ``health_checked_at`` (RFC 3339 time of the last health check). The step ``real_call.media`` can hold the quality flags ``mos_low``, ``loss_high``, ``jitter_high`` and ``codec_not_offered`` (Boolean), ``quality_skipped`` and ``codec_skipped`` (String: why the value was not judged) and ``provider_codecs`` (Array of String).
* ``hint_code`` (String, omitted when empty): A machine readable name for the finding. See :ref:`hint codes <provider-diagnosis-overview>`.
* ``tm_start`` (string, ISO 8601): Timestamp when the step started.

The internal ``customer_id`` of the requester is never part of the response.

Example
+++++++

.. code::

    {
        "id": "6f1b0d3c-7a52-4f6b-9a4e-2d6f5f9c1a10",
        "provider_id": "4dbeabd6-f397-4375-95d2-a38411e07ed1",
        "status": "completed",
        "scenarios": ["static", "signal", "invite_probe"],
        "destination": "+15550100001",
        "steps": [
            {
                "id": "signal.options",
                "scenario": "signal",
                "status": "pass",
                "summary": "OPTIONS answered.",
                "evidence": {"attempt_codes": [200, 200, 200], "rtt_ms_max": 48},
                "tm_start": "2026-12-03T10:00:02.000000Z"
            },
            {
                "id": "invite_probe.result",
                "scenario": "invite_probe",
                "status": "fail",
                "summary": "The provider rejected the INVITE.",
                "evidence": {"outcome": "rejected", "final_code": 403},
                "hint_code": "auth_or_ip",
                "tm_start": "2026-12-03T10:00:09.000000Z"
            }
        ],
        "tm_create": "2026-12-03T10:00:00.000000Z",
        "tm_update": "2026-12-03T10:00:12.000000Z"
    }

Interpretation
--------------

.. code::

    {
        "available": <boolean>,
        "message": "<string>",
        "suggestions": [
            {
                "field": "<string>",
                "current_value": "<string>",
                "suggested_value": "<string>",
                "reason": "<string>",
                "basis": "<string>"
            }
        ]
    }

* ``available`` (Boolean): ``false`` when the helper is not configured on the platform.
* ``message`` (String): Plain English text, not markdown. Empty when ``available`` is false.
* ``suggestions`` (Array): May be empty. ``field`` is ``hostname``, ``tech_prefix``, ``tech_postfix``, ``codecs`` or ``tech_headers``. ``basis`` is ``rule`` or ``inference``.

``GET /provider_helper/status`` returns ``{"available": <boolean>}``.
