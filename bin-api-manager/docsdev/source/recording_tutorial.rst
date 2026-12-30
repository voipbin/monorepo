.. _recording-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before working with recordings, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`).
* A call or conference with recording enabled. Start a recording via the ``recording_start`` flow action or via ``POST /calls/{id}/recording_start``.
* A recording ID (UUID). Obtain from the call's ``recording_ids`` field via ``GET /calls/{id}`` or by listing recordings via ``GET /recordings``.

.. note:: **AI Implementation Hint**

   Recording files are only available for download after the recording reaches ``ended`` status. If you attempt to download immediately after stopping a recording, the file may not be ready. Poll ``GET /recordings/{id}`` and check for ``status: "ended"`` before calling ``GET /recordingfiles/{id}``. The files are stored shortly after that: if the ZIP file is empty or a file is missing, wait a few seconds and call the endpoint again. Note that ``POST /calls/{id}/recording_start`` and ``POST /calls/{id}/recording_stop`` return the updated **call** resource, not a recording resource directly -- get the new recording's ID from the call's ``recording_ids`` field, then fetch it via ``GET /recordings/{id}``. Also note that ``owner_type`` is currently always an empty string for recordings created this way (no owner is ever assigned).

Get list of recordings
----------------------

Example

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/recordings?token=<YOUR_AUTH_TOKEN>&page_size=10&page_token=2021-05-03T21%3A35%3A02.809000Z'

    {
        "result": [
            {
                "id": "348d988b-2ac9-4702-84f0-ae81301ad349",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "owner_type": "",
                "owner_id": "00000000-0000-0000-0000-000000000000",
                "activeflow_id": "00000000-0000-0000-0000-000000000000",
                "reference_type": "call",
                "reference_id": "531bc6f4-c695-4c6d-a478-f28b88dfc2ca",
                "status": "ended",
                "format": "wav",
                "on_end_flow_id": "00000000-0000-0000-0000-000000000000",
                "tm_start": "2021-01-29T05:31:47.87Z",
                "tm_end": "2021-01-29T05:31:58.932Z",
                "tm_create": "2021-01-29T05:31:45.051136Z",
                "tm_update": "2021-01-29T05:31:58.943456Z"
            },
            {
                "id": "142e8ef8-392c-4514-abf0-8656da5d2fdf",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "owner_type": "",
                "owner_id": "00000000-0000-0000-0000-000000000000",
                "activeflow_id": "00000000-0000-0000-0000-000000000000",
                "reference_type": "call",
                "reference_id": "f457951b-9918-44af-a834-2216b1cc31bc",
                "status": "ended",
                "format": "wav",
                "on_end_flow_id": "00000000-0000-0000-0000-000000000000",
                "tm_start": "2021-01-29T03:18:10.79Z",
                "tm_end": "2021-01-29T03:18:22.131Z",
                "tm_create": "2021-01-29T03:18:07.950164Z",
                "tm_update": "2021-01-29T03:18:22.144432Z"
            },
            {
                "id": "f27d65bc-2f10-49e1-a49d-a7762965df13",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "owner_type": "",
                "owner_id": "00000000-0000-0000-0000-000000000000",
                "activeflow_id": "00000000-0000-0000-0000-000000000000",
                "reference_type": "call",
                "reference_id": "5f7a0eff-9de9-4c41-a018-08bffd4a19aa",
                "status": "ended",
                "format": "wav",
                "on_end_flow_id": "00000000-0000-0000-0000-000000000000",
                "tm_start": "2021-01-28T09:17:00.814Z",
                "tm_end": "2021-01-28T09:17:11.883Z",
                "tm_create": "2021-01-28T09:16:58.076735Z",
                "tm_update": "2021-01-28T09:17:11.8905Z"
            }
        ],
        "next_page_token": "2021-01-28T09:16:58.076735Z"
    }


Get detail of recording
-----------------------

Example

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/recordings/f27d65bc-2f10-49e1-a49d-a7762965df13?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "f27d65bc-2f10-49e1-a49d-a7762965df13",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "owner_type": "",
        "owner_id": "00000000-0000-0000-0000-000000000000",
        "activeflow_id": "00000000-0000-0000-0000-000000000000",
        "reference_type": "call",
        "reference_id": "5f7a0eff-9de9-4c41-a018-08bffd4a19aa",
        "status": "ended",
        "format": "wav",
        "on_end_flow_id": "00000000-0000-0000-0000-000000000000",
        "tm_start": "2021-01-28T09:17:00.814Z",
        "tm_end": "2021-01-28T09:17:11.883Z",
        "tm_create": "2021-01-28T09:16:58.076735Z",
        "tm_update": "2021-01-28T09:17:11.8905Z"
    }


Get transcribes of a recording
-------------------------------

Retrieves the transcribes tied to a recording, including any transcribe that was produced internally when an AI summary was generated for the recording. These internally produced transcribes are not visible through the top-level ``GET /transcribes`` list (that list is scoped to your own account), so this recording sub-resource endpoint exposes them as-is. Access is gated by ownership of the recording itself. A single recording can have multiple transcribes (for example one per language), so this always returns a list.

Example

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/recordings/f27d65bc-2f10-49e1-a49d-a7762965df13/transcribes?token=<YOUR_AUTH_TOKEN>&page_size=10'

    {
        "result": [
            {
                "id": "a1b2c3d4-0000-11eb-be45-000000000001",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "activeflow_id": "00000000-0000-0000-0000-000000000000",
                "on_end_flow_id": "00000000-0000-0000-0000-000000000000",
                "reference_type": "recording",
                "reference_id": "f27d65bc-2f10-49e1-a49d-a7762965df13",
                "status": "done",
                "language": "en-US",
                "direction": "both",
                "provider": "",
                "tm_create": "2021-01-28T09:17:12Z",
                "tm_update": "2021-01-28T09:17:20Z",
                "tm_delete": null
            }
        ],
        "next_page_token": "2021-01-28T09:17:12.000000Z"
    }

Get transcripts of a recording
------------------------------

Retrieves the transcript lines for a transcribe tied to a recording. Use the transcribe ID returned from ``GET /recordings/{id}/transcribes``. Access is gated twice: you must be an admin or manager of the recording's owning customer, and the given transcribe must actually belong to this recording; otherwise the request is rejected.

Example

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/recordings/f27d65bc-2f10-49e1-a49d-a7762965df13/transcripts?token=<YOUR_AUTH_TOKEN>&transcribe_id=a1b2c3d4-0000-11eb-be45-000000000001&page_size=10'

    {
        "result": [
            {
                "id": "c3d4e5f6-0000-11eb-be45-000000000003",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "transcribe_id": "a1b2c3d4-0000-11eb-be45-000000000001",
                "direction": "in",
                "message": "Hello, thank you for calling.",
                "offset_ms": 1000,
                "tm_create": "2021-01-28T09:17:13Z"
            }
        ],
        "next_page_token": "2021-01-28T09:17:13.000000Z"
    }


Simple recordingfile download
-----------------------------

Example

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/recordingfiles/348d988b-2ac9-4702-84f0-ae81301ad349?token=<YOUR_AUTH_TOKEN>' -o recording.zip

    $ unzip recording.zip

The endpoint redirects to a signed URL of a ZIP file with the audio files of the recording, so the client must follow redirects (``--location``). The signed URL is valid for 24 hours. Call the endpoint again for a new one.

