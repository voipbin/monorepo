.. _timeline_analysis-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before working with timeline analysis, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`).
* An **ended** activeflow. Obtain the activeflow ID via ``GET /activeflows`` and confirm its ``status`` is ``ended``.

.. note:: **AI Implementation Hint**

   Analysis can only be triggered on an activeflow whose ``status`` is ``ended``. Triggering on a ``running`` activeflow returns HTTP ``409``. Triggering for an activeflow your customer account does not own returns HTTP ``404`` (the API does not reveal whether a foreign activeflow exists).

Trigger an Analysis
-------------------

Start an analysis for an ended activeflow. The request returns immediately with status ``progressing``.

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/timeline-analyses?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "activeflow_id": "b2c3d4e5-f6a7-8901-bcde-f12345678901"
        }'

    {
        "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "customer_id": "12345678-1234-1234-1234-123456789012",
        "activeflow_id": "b2c3d4e5-f6a7-8901-bcde-f12345678901",
        "status": "progressing",
        "tm_create": "2026-01-20T12:00:00.000000Z",
        "tm_update": null
    }

Triggering again for the same activeflow returns the existing analysis (it does not start a second run) unless you request a re-analysis.

Poll for the Result
-------------------

Poll the analysis by ID until ``status`` becomes ``completed`` or ``failed``. A failed analysis has ``error`` and no ``result``. The example leaves out ``session_context``, ``outcome`` and ``metrics``, which are present when they apply (see :ref:`Result <timeline-analysis-struct-timeline-analysis-result>`).

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/timeline-analyses/a1b2c3d4-e5f6-7890-abcd-ef1234567890?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "customer_id": "12345678-1234-1234-1234-123456789012",
        "activeflow_id": "b2c3d4e5-f6a7-8901-bcde-f12345678901",
        "status": "completed",
        "result": {
            "version": 3,
            "overall_status": "warning",
            "input_reduced": false,
            "resources_used": [
                {"type": "call-manager", "count": 14},
                {"type": "transcribe-manager", "count": 6}
            ],
            "interactions": [
                {"resource_type": "call", "summary": "The caller asked for a refund and waited for an agent."}
            ],
            "narrative": "An inbound call was answered and transcribed. The caller hung up before an agent joined.",
            "issues": [
                {
                    "severity": "warning",
                    "area": "call",
                    "summary": "The caller hung up before an agent joined.",
                    "evidence": [
                        {
                            "evidence_index": 12,
                            "event_type": "call_hangup",
                            "timestamp": "2026-01-20T12:05:12.000000Z",
                            "resource_id": "c3d4e5f6-a7b8-9012-cdef-123456789012"
                        }
                    ]
                }
            ]
        },
        "tm_create": "2026-01-20T12:00:00.000000Z",
        "tm_update": "2026-01-20T12:00:20.000000Z"
    }

List Analyses
-------------

List the analyses for your customer account, optionally filtered by ``activeflow_id`` or ``status``.

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/timeline-analyses?token=<YOUR_AUTH_TOKEN>&page_size=10'

Re-analyze
----------

Re-run the analysis for an activeflow. The previous verdict is discarded and replaced in place by the new run.

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/timeline-analyses?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "activeflow_id": "b2c3d4e5-f6a7-8901-bcde-f12345678901",
            "reanalyze": true
        }'

.. note::

   Re-analyzing the same activeflow within 1 minute of its last update returns HTTP ``429``. While an analysis is still ``progressing``, the request returns that analysis and does not start another one. The first analysis of an activeflow also returns HTTP ``429`` when your account already has 20 analyses in progress. Re-analysis does not count against that limit.

Delete an Analysis
------------------

Permanently delete an analysis you no longer need. This is a hard delete: the record is removed and cannot be recovered. The analyzed activeflow and its timeline events are not affected, and the activeflow can be analyzed again afterward.

.. code::

    $ curl --location --request DELETE 'https://api.voipbin.net/v1.0/timeline-analyses/a1b2c3d4-e5f6-7890-abcd-ef1234567890?token=<YOUR_AUTH_TOKEN>'
