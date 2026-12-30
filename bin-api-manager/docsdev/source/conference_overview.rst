.. _conference-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Medium-High
   * **Cost:** No charge for the conference itself. The call of each participant is charged like any other call.
   * **Async:** Yes. ``POST https://api.voipbin.net/v1.0/conferences`` returns immediately with status ``progressing``. Poll ``GET https://api.voipbin.net/v1.0/conferences/{id}`` or subscribe via WebSocket to track conference status changes.

The Conference API creates voice conference rooms. The participants are calls: phone, SIP and WebRTC calls can join the same conference, and all participants hear each other.

A call joins with the ``conference_join`` flow action or by dialing the conference's direct SIP address (see ``direct_hash`` in :ref:`Conference <conference-struct-conference>`). The conference keeps the IDs of its current participants, its recordings and its transcriptions.

.. image:: _static/images/conference_overview_flow.png

The diagram shows ``post_flow_id`` as post-actions. The field is stored, but the flow is not executed. When a participant leaves, the call continues with the action after ``conference_join``.

Use conferences for meetings, customer support and other calls with several participants.


How Conferences Work
--------------------
A conference is a virtual room where multiple participants can communicate. Understanding the architecture helps you build reliable applications.

**Conference Architecture**

::

    +-------------------------------------------------------------------------+
    |                      Conference Architecture                            |
    +-------------------------------------------------------------------------+

    Application Layer                         Infrastructure Layer
    +-------------------------+              +-------------------------+
    |      Conference         |              |       Confbridge        |
    |   (conference-manager)  |              |    (call-manager)       |
    |                         |              |                         |
    |  • Participant list     |--------------|  • Audio mixing         |
    |  • Recording control    |   manages    |  • Voice bridge         |
    |  • Transcription        |              |  • Join/leave events    |
    |  • Metadata & state     |              |  • Media streams        |
    +-------------------------+              +-------------------------+
              |                                        |
              |                                        |
              v                                        v
    +-------------------------------------------------------------------------+
    |                         Participants (Calls)                            |
    |                                                                         |
    |  +----------+    +----------+    +----------+    +----------+           |
    |  | Call A   |    | Call B   |    | Call C   |    | Call D   |           |
    |  | (phone)  |    | (WebRTC) |    | (SIP)    |    | (phone)  |           |
    |  +----------+    +----------+    +----------+    +----------+           |
    |                                                                         |
    |                     All audio mixed together                            |
    +-------------------------------------------------------------------------+

**Key Concepts**

- **Conference**: High-level container that manages participants, recording, and transcription
- **Confbridge**: Low-level audio bridge that actually mixes the audio
- **Conferencecall**: A participant in the conference (links a call to a conference)


Conference Lifecycle
--------------------
Every conference moves through a predictable set of states.

**State Diagram**

::

    +-------------------------------------------------------------------------+
    |                     Conference State Machine                            |
    +-------------------------------------------------------------------------+

                    POST /conferences
                           |
                           v
                    +------------+
                    |progressing |
                    |  (active)  |
                    +-----+------+
                          |
                          | DELETE or timeout
                          v
                    +------------+
                    |terminating | (participants are being removed)
                    | (closing)  |
                    +-----+------+
                          |
                          | last participant left
                          v
                    +------------+
                    | terminated |
                    |  (closed)  |
                    +------------+

**State Descriptions**

+-------------+---------------------------------------------------------------------+
| Status      | What's happening                                                    |
+=============+=====================================================================+
| starting    | Reserved. A new conference starts in progressing.                   |
+-------------+---------------------------------------------------------------------+
| progressing | Conference is active. Participants can join, recording can start.   |
+-------------+---------------------------------------------------------------------+
| terminating | Conference is closing. No new participants. Waiting for everyone    |
|             | to leave.                                                           |
+-------------+---------------------------------------------------------------------+
| terminated  | Conference is completely closed. No further operations possible.    |
+-------------+---------------------------------------------------------------------+


Participant Lifecycle
---------------------
Each participant (conferencecall) has their own lifecycle independent of the conference.

**Participant States**

::

    +-------------------------------------------------------------------------+
    |                   Participant (Conferencecall) States                   |
    +-------------------------------------------------------------------------+

         Flow triggers join
                |
                v
         +------------+
         |  joining   |  (pre-flow executing, connecting to bridge)
         +-----+------+
               |
               | audio connected
               v
         +------------+
         |   joined   |  (actively in conference, can hear/speak)
         +-----+------+
               |
               | removed by the API or by the end of the conference
               | (a hangup goes directly to leaved)
               v
         +------------+
         |  leaving   |  (being removed from bridge)
         +-----+------+
               |
               | fully disconnected
               v
         +------------+
         |   leaved   |  (no longer in conference)
         +------------+

+----------+--------------------------------------------------------------------+
| Status   | What's happening                                                   |
+==========+====================================================================+
| joining  | Participant is connecting. Pre-conference flow may be executing.   |
+----------+--------------------------------------------------------------------+
| joined   | Participant is active. Audio is flowing. Can hear and speak.       |
+----------+--------------------------------------------------------------------+
| leaving  | Participant is being removed. A hangup goes directly to leaved.    |
+----------+--------------------------------------------------------------------+
| leaved   | Participant has fully left. No longer part of the conference.      |
+----------+--------------------------------------------------------------------+


Joining a Conference
--------------------
When a participant joins a conference, a coordinated sequence occurs.

**Join Sequence**

::

    +-------------------------------------------------------------------------+
    |                      Participant Join Sequence                          |
    +-------------------------------------------------------------------------+

    Flow                    Conference-Manager              Call-Manager
      |                            |                             |
      | conference_join action     |                             |
      |--------------------------->|                             |
      |                            |                             |
      |                            | Create conferencecall       |
      |                            | status: joining             |
      |                            |                             |
      |                            | Pre-flow? Execute it        |
      |                            |                             |
      |                            | Push confbridge_join        |
      |                            |---------------------------->|
      |                            |                             |
      |                            |                             | Connect call
      |                            |                             | to audio bridge
      |                            |                             |
      |                            |   confbridge_joined event   |
      |                            |<----------------------------|
      |                            |                             |
      |                            | Update conferencecall       |
      |                            | status: joined              |
      |                            |                             |
      |                            | Add to participant list     |
      |                            |                             |
      | Flow waits. It continues   |                             |
      | when the participant       |                             |
      | leaves the conference.     |                             |

**What Happens at Each Step**

1. **Flow Action**: Your flow executes a ``conference_join`` action
2. **Conferencecall Created**: A participant record is created with status "joining"
3. **Pre-Flow (Optional)**: If configured, a welcome flow plays (greeting, instructions)
4. **Audio Connected**: The call's audio is routed to the conference bridge
5. **Joined**: Participant can now hear and be heard by others in the conference


Leaving a Conference
--------------------
Participants can leave naturally (hangup) or be removed via API.

**Natural Leave (Call Ends)**

::

    +-------------------------------------------------------------------------+
    |                    Natural Leave (Participant Hangup)                   |
    +-------------------------------------------------------------------------+

    Participant              Call-Manager              Conference-Manager
        |                         |                            |
        | Hangs up phone          |                            |
        |------------------------>|                            |
        |                         |                            |
        |                         | Detects leave from bridge  |
        |                         |                            |
        |                         |  confbridge_leaved event   |
        |                         |--------------------------->|
        |                         |                            |
        |                         |                            | Update status
        |                         |                            | to "leaved"
        |                         |                            |
        |                         |                            | Remove from
        |                         |                            | participant list
        |                         |                            |

**Forced Removal (API)**

::

    DELETE https://api.voipbin.net/v1.0/conferencecalls/{participant-id}
                     |
                     v
    +----------------------------------------+
    | 1. Validate participant is in          |
    |    "joined" status                     |
    |                                        |
    | 2. Update status to "leaving"          |
    |                                        |
    | 3. Send kick request to confbridge     |
    |                                        |
    | 4. Confbridge removes participant      |
    |                                        |
    | 5. confbridge_leaved event fires       |
    |                                        |
    | 6. Update status to "leaved"           |
    +----------------------------------------+


Conference Types
----------------
VoIPBin supports different conference types for different use cases.

**Type: Conference (Standard)**

::

    +-------------------------------------------------------------------------+
    |                    Type: Conference (Multi-Party)                       |
    +-------------------------------------------------------------------------+

    +-------------------------------------------------------------------------+
    |                        Conference Room                                  |
    |                                                                         |
    |   +------+    +------+    +------+    +------+    +------+              |
    |   |User A|    |User B|    |User C|    |User D|    |User E|              |
    |   +------+    +------+    +------+    +------+    +------+              |
    |                                                                         |
    |   • Supports 2+ participants                                            |
    |   • Remains active even with 0 or 1 participant                         |
    |   • Ends only when it is deleted or its timeout expires                 |
    |   • Recording captures all participants                                 |
    |                                                                         |
    +-------------------------------------------------------------------------+

.. note:: **AI Implementation Hint**

   The ``type`` field is immutable after creation. Choose ``conference`` for multi-party rooms (2+ participants, stays active until it is deleted or its timeout expires) or ``connect`` for 1:1 bridges (when either party leaves, the other one is removed too). A ``connect`` conference cannot be joined again after that. Its status stays ``progressing``, so delete it. ``GET /conferences`` lists only the ``conference`` type. If unsure, default to ``conference`` since it handles both single and multi-party scenarios.

**Type: Connect (1:1 Bridge)**

::

    +-------------------------------------------------------------------------+
    |                      Type: Connect (Two-Party)                          |
    +-------------------------------------------------------------------------+

    +-------------------------------------------------------------------------+
    |                        Connect Bridge                                   |
    |                                                                         |
    |         +------------+              +------------+                      |
    |         |  Caller    |<------------>|   Agent    |                      |
    |         +------------+              +------------+                      |
    |                                                                         |
    |   • Designed for exactly 2 participants                                 |
    |   • Auto-ejects remaining participant when one leaves                   |
    |   • Useful for customer-agent calls                                     |
    |   • Cannot be joined again after that. Delete it when done              |
    |                                                                         |
    +-------------------------------------------------------------------------+

    When one participant leaves:
    +----------+           +----------+
    |  Caller  |           |  Agent   |
    |  leaves  |---------->| AUTO-KICK|
    +----------+           +----------+
                                 |
                                 v
                  Audio bridge closes. The conference
                  stays "progressing" until you delete it
                  or its timeout expires


Recording
---------
Conferences support recording all participant audio into a single file.

**Starting a Recording**

::

    POST https://api.voipbin.net/v1.0/conferences/{id}/recording_start

    +-------------------------------------------------------------------------+
    |                     Recording Active                                    |
    +-------------------------------------------------------------------------+

    Conference
    +-------------------------------------------------------------------------+
    |                                                                         |
    |   +------+    +------+    +------+                                      |
    |   |User A|    |User B|    |User C|                                      |
    |   +--+---+    +--+---+    +--+---+                                      |
    |      |           |           |                                          |
    |      +-----------+-----------+                                          |
    |                  |                                                      |
    |                  v                                                      |
    |          +-------------+                                                |
    |          |  Recording  |                                                |
    |          |    File     |                                                |
    |          +-------------+                                                |
    |                                                                         |
    |   recording_id: "abc-123"  (current active recording)                   |
    |   recording_ids: ["abc-123", ...]  (all recordings history)             |
    |                                                                         |
    +-------------------------------------------------------------------------+

.. note:: **AI Implementation Hint**

   Recording and transcription can only start when the conference status is ``progressing`` and the first participant has joined. Before the first join the conference has no audio, and the request fails. If you attempt ``POST https://api.voipbin.net/v1.0/conferences/{id}/recording_start`` on a conference in ``terminating`` or ``terminated`` status, the request will fail. Always poll ``GET https://api.voipbin.net/v1.0/conferences/{id}`` and verify ``status`` is ``progressing`` and ``conferencecall_ids`` is not empty before starting recording or transcription.

**Recording Rules**

- Only one active recording per conference at a time
- Recording can only start when conference is in "progressing" status and the first participant has joined
- All participant audio is mixed into a single recording
- ``duration`` is in seconds. A value above ``86400`` (24 hours) is reduced to ``86400``
- A new recording is refused while the conference has a ``recording_id``. A recording that ends by its ``duration`` leaves the value set, so use a ``duration`` that covers the whole conference
- Recording history is preserved in ``recording_ids`` array

**Stopping a Recording**

::

    POST https://api.voipbin.net/v1.0/conferences/{id}/recording_stop

    • Stops active recording
    • Clears recording_id field
    • Recording file becomes available for download


Transcription
-------------
Real-time transcription converts conference audio to text.

**Starting Transcription**

::

    POST https://api.voipbin.net/v1.0/conferences/{id}/transcribe_start

    +-------------------------------------------------------------------------+
    |                    Transcription Active                                 |
    +-------------------------------------------------------------------------+

    Conference Audio                              Transcription Service
    +---------------------+                      +---------------------+
    | User A: "Hello"     |                      |                     |
    | User B: "Hi there"  |--------------------->|  Speech-to-Text     |
    | User C: "Welcome"   |      audio stream    |                     |
    +---------------------+                      +----------+----------+
                                                            |
                                                            v
                                                 +---------------------+
                                                 | Transcript Output   |
                                                 | "Hello. Hi there.   |
                                                 |  Welcome."          |
                                                 +---------------------+

**Transcription Rules**

- One active transcription per language. A second start with the same language is rejected
- Can only start when conference is in "progressing" status and the first participant has joined
- Language must be specified for accurate transcription
- History preserved in ``transcribe_ids`` array


Recording and Transcription Together
------------------------------------
For complete conference documentation, you can run recording and transcription simultaneously.

**Combined Setup**

::

    +---------------------------------------------------------------+
    |                    Conference                                 |
    |  +------+    +------+    +------+                             |
    |  |User A|    |User B|    |User C|                             |
    |  +--+---+    +--+---+    +--+---+                             |
    |     |           |           |                                 |
    |     +-----+-----+-----+-----+                                 |
    |           |           |                                       |
    |           v           v                                       |
    |     +----------+  +-------------+                             |
    |     |Recording |  |Transcription|                             |
    |     |  File    |  |   Stream    |                             |
    |     +----------+  +------+------+                             |
    +---------------------------------------------------------------+
                               |
                               v
                        +-----------+
                        | Your App  |
                        | (webhook) |
                        +-----------+

**Sequence**

::

    1. Create conference
       POST https://api.voipbin.net/v1.0/conferences

    2. First participant joins
       (recording and transcription fail before this)

    3. Start recording
       POST https://api.voipbin.net/v1.0/conferences/{id}/recording_start
       { "format": "wav", "duration": 3600, "on_end_flow_id": "" }

    4. Start transcription
       POST https://api.voipbin.net/v1.0/conferences/{id}/transcribe_start
       { "language": "en-US" }

       Other participants join and talk
       → Recording captures all audio
       → Transcripts stream to webhook

    5. Stop transcription
       POST https://api.voipbin.net/v1.0/conferences/{id}/transcribe_stop

    6. Stop recording
       POST https://api.voipbin.net/v1.0/conferences/{id}/recording_stop

    7. Result: Audio file + searchable text transcripts

**Use Cases for Combined Recording + Transcription**

+---------------------------+------------------------------------------------+
| Use Case                  | Benefit                                        |
+===========================+================================================+
| Compliance                | Full audio archive + searchable text records   |
+---------------------------+------------------------------------------------+
| Meeting minutes           | Auto-generated text from recording             |
+---------------------------+------------------------------------------------+
| Quality assurance         | Review both audio and transcript               |
+---------------------------+------------------------------------------------+
| Legal documentation       | Verifiable audio + readable transcript         |
+---------------------------+------------------------------------------------+


Timeout and Auto-Cleanup
------------------------
Conferences can be configured to automatically terminate after a period.

**Timeout Behavior**

::

    +-------------------------------------------------------------------------+
    |                     Conference Timeout                                  |
    +-------------------------------------------------------------------------+

    Conference created                                      Timeout expires
    with timeout: 3600 (1 hour)                             |
         |                                                  |
         v                                                  v
    -----o--------------------------------------------------o------------->
         |<------------- 3600 seconds --------------------->|    Time
         |                                                  |
         | Conference is progressing                        | Auto-terminate
         | Participants can join/leave                      | All participants
         |                                                  | kicked

- Set ``timeout`` when creating the conference (in seconds)
- When timeout expires, conference moves to "terminating"
- All remaining participants are kicked
- Conference moves to "terminated" when the last participant has left. A conference without participants stays "terminating" with ``tm_delete`` set
- A ``timeout`` between 1 and 59 seconds is silently replaced with the default of 86400 seconds (24 hours); use ``0`` for no timeout, or 60 seconds or more for an explicit timeout
- Changing ``timeout`` counts from the time of the change, sending the current value again keeps the current deadline, and ``0`` removes it
- ``DELETE`` ends the conference at once, whatever the timeout

**Auto-Cleanup When Empty**

::

    Conference in "terminating" status
                |
                v
    +------------------------+
    | Any participants left? |
    +-----------+------------+
                |
       +--------+--------+
       |                 |
      Yes               No
       |                 |
       v                 v
    They are removed.   Status stays terminating.
    After the last      tm_delete is set.
    one leaves:
    terminated


Health Checks
-------------
The system continuously monitors participant health.

**Health Check Process**

::

    +-------------------------------------------------------------------------+
    |                    Participant Health Checks                            |
    +-------------------------------------------------------------------------+

    Every 5 seconds, for each participant:

    +----------------------------------------+
    | 1. Is the participant's call still     |
    |    in "progressing" status?            |
    |                                        |
    | 2. Is the conference still in          |
    |    "progressing" status?               |
    |                                        |
    | 3. Was the participant created less    |
    |    than 24 hours ago?                  |
    +----------------------------------------+
                     |
            +--------+--------+
            |                 |
         All Yes          Any No
            |                 |
            v                 v
       Continue         Remove participant
       monitoring       (after 2 retries)


Common Scenarios
----------------

**Scenario 1: Simple Conference Call**

::

    1. Create conference
       POST https://api.voipbin.net/v1.0/conferences
       → Conference in "progressing" status

    2. Participants join through flow
       +----------+  +----------+  +----------+
       | User A   |  | User B   |  | User C   |
       |  joins   |  |  joins   |  |  joins   |
       +----------+  +----------+  +----------+

    3. All can hear each other

    4. Users hang up one by one

    5. Delete conference when done
       DELETE https://api.voipbin.net/v1.0/conferences/{id}

**Scenario 2: Recorded Meeting**

::

    1. Create conference
    2. First participant joins
    3. Start recording
       POST https://api.voipbin.net/v1.0/conferences/{id}/recording_start
       Other participants join and talk
    4. Stop recording
       POST https://api.voipbin.net/v1.0/conferences/{id}/recording_stop
    5. Recording file available for download

**Scenario 3: Customer-Agent Connect**

::

    1. Create connect-type conference
       POST https://api.voipbin.net/v1.0/conferences
       { "type": "connect" }

    2. Customer call joins
    3. Agent call joins
    4. Customer and agent talk

    5. When either hangs up:
       → Other is auto-ejected
       → The conference cannot be joined again

    6. Delete the conference
       DELETE https://api.voipbin.net/v1.0/conferences/{id}


Events and Webhooks
-------------------
Conference changes trigger events you can subscribe to.

**Event Types**

::

    +-------------------------------------------------------------------------+
    |                     Conference Events                                   |
    +-------------------------------------------------------------------------+

    Event                    When it fires
    -------------------------------------------------------------------------
    conference_created       Conference is created
    conference_updated       Participant joins/leaves, settings or status change
                             (not for recording or transcription)
    conference_deleted       DELETE or timeout. Sent again when the last
                             participant has left


Best Practices
--------------

**1. Choose the Right Conference Type**

::

    Use Case                          Type
    ----------------------------------------------------
    Team meeting (3+ people)          conference
    Customer support call             connect
    Webinar/broadcast                 conference


**2. Set Appropriate Timeouts**

::

    • Short meetings: timeout: 3600 (1 hour)
    • Long workshops: timeout: 14400 (4 hours)
    • Persistent rooms: timeout: 0 (no timeout)

**3. Handle Participant Lifecycle**

- Subscribe to ``conference_updated`` events to track joins/leaves
- Implement cleanup logic when all participants leave
- Consider pre-flows for instructions or greetings

**4. Recording Best Practices**

- Notify participants that recording is active (legal requirement)
- Set reasonable duration limits
- Download and store recordings promptly


Related Documentation
---------------------
Conferences integrate with many VoIPBin features. Use these links for detailed information:

**Recording a Conference**

Capture all participant audio into a single file.

::

    Conference                        Recording
    +-------------+                   +------------+
    | progressing |--recording_start->| recording  |
    |             |                   |            |
    |             |<--recording_id----| ended      |
    +-------------+                   +------------+

See :ref:`Recording Overview <recording-overview>` for recording lifecycle, storage, and download.

**Transcribing a Conference**

Convert conference audio to text in real-time.

::

    Conference                        Transcription
    +-------------+                   +---------------+
    | progressing |--transcribe_start>| transcribing  |
    |             |                   |               |
    |             |<--transcript events| (streaming)  |
    +-------------+                   +---------------+

See :ref:`Transcribe Overview <transcribe-overview>` for transcript delivery and language support.

**Streaming Conference Audio**

Access raw conference audio via WebSocket for AI or custom processing.

::

    Conference                        Your App
    +-------------+                   +---------------+
    | progressing |<== WebSocket ====>|  AI / STT     |
    |             |   (audio stream)  |  Processing   |
    +-------------+                   +---------------+

See :ref:`Media Stream Overview <mediastream-overview>` for message format and media modes.

**Joining a Call to Conference**

Connect an existing call to a conference.

::

    Call                              Conference
    +-------------+                   +---------------+
    | progressing |--conference_join->| progressing   |
    |             |                   |               |
    |             |<--audio mixed-----| (all parties) |
    +-------------+                   +---------------+

See :ref:`Call Overview <call-overview>` for call lifecycle and chaining.

**Queue Integration**

Queues do not use conferences. Each queued call gets its own private bridge, which the Conference API does not show.

::

    Queue                             Private bridge
    +-------------+                   +---------------+
    |  service    |--agent connected->| progressing   |
    |             |                   | (customer +   |
    |             |                   |  agent)       |
    +-------------+                   +---------------+

See :ref:`Queue Overview <queue-overview>` for queue management and agent matching.
