.. _recording-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Medium
   * **Cost:** 3 tokens per minute, for the time between the recording's ``tm_start`` and ``tm_end``, in addition to the call. There is no separate per-GB storage charge.
   * **Async:** Yes. Recordings transition through states: ``initiating`` -> ``recording`` -> ``ended``. The state ``stopping`` appears in between only when you stop the recording with a request or a flow action. Poll ``GET https://api.voipbin.net/v1.0/recordings/{id}`` to check for ``ended`` status before downloading.

VoIPBin's Recording API enables you to capture, store, and manage audio from calls and conferences. Whether you need recordings for compliance, quality assurance, training, or analytics, the Recording API provides a complete solution for managing call audio throughout its lifecycle.

With the Recording API you can:

- Record calls and conferences in real-time
- Start and stop recordings programmatically or via flow actions
- Download the files of a recording as a ZIP archive
- Play recordings inline with waveforms
- Delete recordings you no longer need


How Recording Works
-------------------
When you start a recording, VoIPBin captures the audio stream. The recording continues until you stop it, the call ends, or a limit that you set (maximum duration, silence, or end key) is reached. The files are written to cloud storage right after the recording ends.

**Recording Architecture**

::

    +--------+        +----------------+        +-----------+
    |  Call  |--audio-->|   Recording  |--file-->|  Storage  |
    +--------+        |    Engine      |        |   (GCS)   |
                      +----------------+        +-----------+
    +------------+           |
    | Conference |--audio----+
    +------------+

**Key Components**

- **Audio Source**: The call or conference being recorded
- **Recording Engine**: Captures audio in real-time, handles encoding
- **Storage**: Google Cloud Storage for reliable, scalable file storage

**Recording Types**

+------------------+-------------------------------------------------------+
| Type             | Description                                           |
+==================+=======================================================+
| Call Recording   | Records a single call as two files: in and out        |
+------------------+-------------------------------------------------------+
| Conference       | Records all participant audio mixed together          |
| Recording        |                                                       |
+------------------+-------------------------------------------------------+

.. note:: **AI and text-to-speech audio in call recordings**

   For a plain single call, the outgoing (``out``) side of the recording includes the audio that
   VoIPBin injects into the call: an AI voice conversation (``ai_talk``) and a speaking session created
   with ``direction`` ``out``. This does not apply to conference legs, connect legs, group call legs,
   calls that are still dialing or ringing (including flows that run before the call is answered), or audio sent through a customer supplied external media host. Audio injected through a media stream is included only when the stream meets the conditions in :ref:`Recording of Injected Audio <mediastream-recording>` (``direction_speak`` ``out``, a single progressing call with a bridge).
   Recordings made before this change are not modified.

   A transcription of the ``out`` or ``both`` direction (streaming or recording based) of such a call
   also contains the injected AI and text-to-speech speech.

**File Format**

- Format: WAV (PCM)
- Sample Rate: 8 kHz
- Channels: Mono. A call recording has one file per direction (``in`` and ``out``). A conference recording has one file with all audio mixed.
- Bit Depth: 16-bit


Recording Lifecycle
-------------------
Every recording moves through a predictable set of states from creation to availability.

**State Diagram**

::

    POST /calls/{id}/recording_start or flow action
           |
           v
    +-------------+                        +------------+
    | initiating  |------recording-------->|  recording |
    +-------------+                        +-----+------+
                                                 |
                          +----------------------+----------------------+
                          |                                             |
        POST /calls/{id}/recording_stop                   hangup, max duration,
        or recording_stop action                          silence, or end key
                          |                                             |
                          v                                             |
                    +------------+                                      |
                    |  stopping  |                                      |
                    +-----+------+                                      |
                          |                                             |
                          +----------------------+----------------------+
                                                 |
                                                 v
                                           +------------+
                                           |   ended    |
                                           +-----+------+
                                                 |
                                                 v
                                     files are stored for download

**State Descriptions**

+-------------+------------------------------------------------------------------+
| State       | What's happening                                                 |
+=============+==================================================================+
| initiating  | Recording initialization. Audio capture is being set up.         |
+-------------+------------------------------------------------------------------+
| recording   | Actively capturing audio.                                        |
+-------------+------------------------------------------------------------------+
| stopping    | A stop was requested. The recording is about to end.             |
+-------------+------------------------------------------------------------------+
| ended       | Recording is over. The files are stored shortly after this.      |
+-------------+------------------------------------------------------------------+

**Key Behaviors**

- States only move forward, never backward
- A recording in ``ended`` state cannot be modified
- If the call/conference ends, active recordings automatically stop
- There is no fixed platform-wide maximum recording duration; pass the ``duration`` field to ``recording_start`` to cap a given recording, or leave it unset (``0``) for no automatic cap. For a conference, a value above 86400 seconds (24 hours) is reduced to 86400. The agent API (``POST /service_agents/calls/{id}/recording_start``) is the exception: when ``duration`` is omitted it is limited to 7200 seconds, and it accepts values from 1 to 7200 only (``0`` is rejected)


Starting and Stopping Recordings
--------------------------------
VoIPBin provides multiple ways to control recordings based on your use case.

.. note:: **AI Implementation Hint**

   A call that is not answered yet is answered first: ``POST /calls/{id}/recording_start`` and the ``recording_start`` action answer the call and then start the recording. The request fails if the call does not become ``progressing`` within 2 seconds or has already ended. The agent API (``POST /service_agents/calls/{id}/recording_start``) does not answer the call and rejects a call that is not ``progressing``. A conference must be in ``progressing`` status and at least one participant must have joined, otherwise the request fails. To avoid answering a ringing call by accident, check the call status via ``GET https://api.voipbin.net/v1.0/calls/{id}`` first.

**Method 1: Via Flow Action**

Use ``recording_start`` and ``recording_stop`` actions in your call flow for automatic recording control.

::

    Your Flow                    VoIPBin                     Storage
        |                           |                           |
        | recording_start action    |                           |
        +-------------------------->|                           |
        |                           | Capture audio             |
        |                           |                           |
        | recording_stop action     |                           |
        +-------------------------->|                           |
        |                           | Store the files           |
        |                           +-------------------------->|
        |                           |                           |

**Example flow with recording:**

.. code::

    {
        "actions": [
            {
                "type": "answer"
            },
            {
                "type": "recording_start",
                "option": {
                    "format": "wav"
                }
            },
            {
                "type": "talk",
                "option": {
                    "text": "This call is being recorded for quality purposes.",
                    "language": "en-US"
                }
            },
            {
                "type": "connect",
                "option": {
                    "destinations": [{"type": "tel", "target": "+15551234567"}]
                }
            },
            {
                "type": "recording_stop"
            }
        ]
    }

**Method 2: Via API (Interrupt Method)**

Start or stop recording on an active call or conference programmatically.

**Start recording on a call:**

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/calls/<call-id>/recording_start?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "format": "wav"
        }'

The request body also accepts these optional fields (all default to their zero value -- ``0``/empty -- when omitted, which disables the corresponding limit):

* ``end_of_silence`` (Integer): Stop the recording automatically after this many seconds of silence. For a call recording, the recording ends when the ``in`` side (the audio from the party on the call) has been silent for this long.
* ``end_of_key`` (String): The DTMF input that stops the recording. One of ``none``, ``any``, ``*``, or ``#``.
* ``duration`` (Integer): Maximum recording duration in seconds. The recording stops automatically once reached.
* ``on_end_flow_id`` (UUID): A flow to execute automatically after the recording has ended and its files are stored.

**Stop recording on a call:**

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/calls/<call-id>/recording_stop?token=<token>'

**Start recording on a conference:**

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/conferences/<conference-id>/recording_start?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "format": "wav"
        }'

A conference recording accepts only ``format``, ``duration`` and ``on_end_flow_id``. There is no silence or key limit for a conference.

**When to Use Each Method**

+-------------------+----------------------------------------------------------------+
| Method            | Best for                                                       |
+===================+================================================================+
| Flow Action       | Automated recording based on call flow logic                   |
+-------------------+----------------------------------------------------------------+
| API (Interrupt)   | Dynamic control - start/stop based on external events          |
+-------------------+----------------------------------------------------------------+


Recording Storage
-----------------
Recordings are stored securely in Google Cloud Storage and accessible via the VoIPBin API.

**Storage Architecture**

::

    Download:
    +------+   GET /recordingfiles/{id}
    | Your |------------------------------->
    | App  |<------redirect to ZIP----------
    +------+              |
                          v
                   +-------------+
                   |  Recording  |
                   |    File     |
                   +-------------+

**Accessing Recordings**

*List all recordings:*

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/recordings?token=<token>'

*Get recording metadata:*

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/recordings/<recording-id>?token=<token>'

*Download recording file.* The response redirects to a signed URL of a ZIP file, which is valid for 24 hours. Use ``-L`` to follow the redirect:

.. code::

    $ curl -L -X GET 'https://api.voipbin.net/v1.0/recordingfiles/<recording-id>?token=<token>' \
        --output recording.zip

**Inline Playback and Waveforms**

For applications that play recordings inline (in a browser or mobile client) rather than downloading a ZIP archive, use the ``playfiles`` endpoint. It returns the recording's individual audio files, each with a direct streaming download URL and precomputed waveform peaks for rendering an audio waveform without fetching the raw audio first.

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/recordings/<recording-id>/playfiles?token=<token>'

Each entry in the response array contains:

* ``filename`` (String): The audio file's original filename. Unique within the recording.
* ``direction`` (String): ``in``, ``out``, or empty. Only call recordings that produce separate inbound and outbound files carry a direction; conference recordings and single-file recordings return an empty direction.
* ``uri_download`` (String): A signed URL for streaming or downloading the individual audio file.
* ``tm_download_expire`` (String): Timestamp when ``uri_download`` expires.
* ``filesize`` (Integer): File size in bytes.
* ``peaks`` (Array of numbers): Normalized waveform amplitude samples (0.0 to 1.0) for rendering the audio waveform. Empty when peak computation is unavailable; playback still works.
* ``duration`` (Number): Audio duration in seconds, derived from the file header.

.. note:: **AI Implementation Hint**

   Issuing ``GET /recordings/{id}/playfiles`` may proactively re-issue a signed ``uri_download`` when the existing URL is close to expiry, so the URLs returned are always valid for immediate playback. This read has an idempotent write side effect (URL refresh only); it does not modify the recording. Waveform peaks are computed on demand from the stored WAV and cached, so the first request for a long recording may take slightly longer than subsequent ones.

**Storage Details**

.. list-table::
   :header-rows: 1

   * - Aspect
     - Details
   * - Storage Location
     - Google Cloud Storage (GCS)
   * - Retention Period
     - No automatic expiry/retention policy. Use ``DELETE /recordings/{id}`` to remove a recording explicitly when you no longer need it.
   * - Maximum Duration
     - No fixed platform-wide cap. Optionally bounded per recording via the ``duration`` field on ``recording_start``. The agent API (``POST /service_agents/calls/{id}/recording_start``) limits the duration to 7200 seconds when ``duration`` is omitted and accepts 1 to 7200 only.
   * - File Size
     - ~1 MB per minute for each file (8 kHz mono WAV). A call recording has two files (``in`` and ``out``), a conference recording has one.

Recording and Calls/Conferences
-------------------------------
Understanding how recordings relate to calls and conferences helps you track and manage them effectively.

**Call Recording Relationship**

::

    +-------------------------------------------------------------------+
    |                           Call                                    |
    |                                                                   |
    |   recording_id: "abc-123"     <- Currently active recording       |
    |                                                                   |
    |   recording_ids: [            <- All recordings from this call    |
    |       "abc-123",                                                  |
    |       "def-456",                                                  |
    |       "ghi-789"                                                   |
    |   ]                                                               |
    |                                                                   |
    +-------------------------------------------------------------------+

- ``recording_id``: The currently active recording (``00000000-0000-0000-0000-000000000000`` if not recording)
- ``recording_ids``: History of all recordings made during this call

**Multiple Recordings Per Call**

You can start and stop recording multiple times during a single call:

::

    Call Timeline:

    |-----|=========|-----|=========|-----|=========|----->
       ^       ^       ^       ^       ^       ^
       |       |       |       |       |       |
    start   stop    start   stop    start   stop
    rec 1   rec 1   rec 2   rec 2   rec 3   rec 3

    Result: 3 separate recordings, each with its own ID and files


Common Scenarios
----------------

**Scenario 1: Record Entire Call**

Start recording immediately when the call is answered.

.. code::

    {
        "actions": [
            {"type": "answer"},
            {"type": "recording_start"},
            {"type": "connect", "option": {"destinations": [...]}},
            {"type": "recording_stop"}
        ]
    }

**Scenario 2: Record Only After Consent**

Play a consent message, then start recording.

::

    Call answered
         |
         v
    +------------------+
    | "Press 1 to      |
    |  consent to      |
    |  recording"      |
    +--------+---------+
             |
        +----+----+
        |         |
     Pressed 1   Other
        |         |
        v         v
    Start       Continue
    Recording   without
        |       recording
        v
    Continue
    call

**Scenario 3: Conference Recording**

Record all participants in a conference.

::

    Conference
    +-------------------------------------------------------+
    |  +------+    +------+    +------+                     |
    |  |User A|    |User B|    |User C|                     |
    |  +--+---+    +--+---+    +--+---+                     |
    |     |           |           |                         |
    |     +-----+-----+-----+-----+                         |
    |           |                                           |
    |           v                                           |
    |     +----------+                                      |
    |     |Recording |  <- All audio mixed together         |
    |     |  File    |                                      |
    |     +----------+                                      |
    +-------------------------------------------------------+

**Scenario 4: Pause and Resume Recording**

Stop and start recording to skip sensitive information.

::

    Recording active
         |
         v
    "Please provide your credit card number"
         |
         v
    STOP recording
         |
         v
    Customer provides card number (not recorded)
         |
         v
    START recording (new recording file)
         |
         v
    Continue call


Best Practices
--------------

**1. Legal Compliance**

- **Consent**: Many jurisdictions require consent before recording. Always announce recordings.
- **Retention**: Define clear retention policies. Delete recordings when no longer needed.
- **Access Control**: Limit who can access recordings. Use VoIPBin's permission system.
- **Agent-started recordings**: When an agent starts a recording with the agent API (``POST /service_agents/calls/{id}/recording_start``), the platform does not notify the other party that the call is being recorded. Announcing the recording is an operational rule of your organization; in a flow, play the announcement with the ``talk`` action.

**2. Announcement Examples**

.. code::

    {
        "type": "talk",
        "option": {
            "text": "This call may be recorded for quality and training purposes.",
            "language": "en-US"
        }
    }

**3. Storage Management**

- The platform does not auto-delete recordings, so build your own retention/cleanup process for your compliance needs, calling ``DELETE /recordings/{id}`` on a schedule that fits your policy
- For long-term archival, download each recording with ``GET /recordingfiles/{id}``. There is no bulk download
- Check the storage usage with ``GET /storage_account``. Recordings count towards the storage quota of 10 GB, and the files of a new recording are not stored when the quota is full
- Delete recordings that are no longer needed

**4. Recording Quality**

- Ensure good network connectivity for clear audio
- There is no failure event for a recording. Check that ``recording_started`` arrives after you start a recording and that the files are available after ``recording_finished``
- Test recording playback regularly


Troubleshooting
---------------

**Recording Not Starting**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Start request fails       | Check that the call has not ended, that a      |
|                           | conference has at least one participant, and   |
|                           | that the account has enough balance.           |
+---------------------------+------------------------------------------------+
| 403 Permission denied     | Use an agent with the admin or manager         |
|                           | permission, or an access key.                  |
+---------------------------+------------------------------------------------+
| Start request fails       | Only one recording can be active per call or   |
| during a recording        | conference. Stop the active one first.         |
+---------------------------+------------------------------------------------+

**Empty or Corrupted Files**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| File size is 0 bytes      | Recording may have been stopped immediately    |
|                           | after starting. Ensure audio is flowing.       |
+---------------------------+------------------------------------------------+
| File won't play           | Verify file format. VoIPBin uses WAV format.   |
|                           | Some players may not support 8kHz mono.        |
+---------------------------+------------------------------------------------+
| Audio is silent           | Check that audio was flowing during recording. |
|                           | Muted calls produce silent recordings.         |
+---------------------------+------------------------------------------------+

**Download Failures**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Empty ZIP file
     - The files are not stored yet. Wait for ``ended`` status and a few more seconds, then call the endpoint again. If the ZIP stays empty, check that the storage quota is not full.
   * - 404 Not Found
     - The recording ID is wrong or the recording was deleted.
   * - Timeout on large files
     - Download the audio files one by one with the ``uri_download`` values of ``GET /recordings/{id}/playfiles`` instead of the ZIP file.
   * - Recording not found
     - The recording may have been explicitly deleted via ``DELETE /recordings/{id}``. There is no automatic expiry, so a missing recording means it was deleted or the ID is wrong.


Related Documentation
---------------------

- :ref:`Call Overview <call-overview>` - Recording calls
- :ref:`Conference Overview <conference-overview>` - Recording conferences
- :ref:`Transcribe Overview <transcribe-overview>` - Transcribing recordings
