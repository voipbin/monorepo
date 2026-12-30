.. _architecture-rtc:

Real-Time Communication (RTC)
==============================

.. note:: **AI Context**

   This page describes VoIPBin's real-time communication stack: Kamailio (stateless SIP edge routing), Asterisk (three specialized farms for calls, conferences, and registration), RTPEngine (media proxy and codec transcoding), conference architecture, and SIP session recovery after Asterisk crashes. Relevant when an AI agent needs to understand VoIP call flow mechanics, media handling, codec strategies, or high-availability features.

VoIPBin's RTC architecture handles all real-time voice communication through a distributed stack of specialized components. The architecture separates signaling (SIP) from media (RTP) processing, enabling independent scaling and fault tolerance.

VoIP Stack Overview
-------------------

VoIPBin's VoIP stack consists of three main components working together:

.. code::

    Full SIP Signaling Topology:

    +------------------+
    |  SIP/WebRTC      |
    |  Client          |
    +--------+---------+
             | INVITE / RE-INVITE / 200 OK
             v
    +------------------+
    |  External        |
    |  Load Balancer   |  <-- Internet-facing edge
    |  (Signal GW)     |
    +--------+---------+
             | Distributes to Kamailio Farm
             v
    +--------------------------------------------+
    |            Kamailio Farm                   |
    |  (Kamailio 1 / Kamailio 2 / ...)           |
    |                                            |
    |  o Dispatcher module selects the target:   |
    |    calls         -> Asterisk-Call LB       |
    |    registrations -> Asterisk-Registrar     |
    |  o No per-Asterisk entries                 |
    +------+--------+----------------------------+
           |        |                    ^
           |INVITE  |RE-INVITE           | 200 OK / 200 OK(RE-INVITE)
           |(new    |(in-dialog,         |
           |dialog) |bypasses LB,        |
           |        |direct to           |
           |        |Asterisk(X))        |
           v        |         +----------+----------+
    +----------+    |         |  Internal           |
    | Internal |    |         |  Kamailio LB        |
    | Asterisk |    |         |  (UDP calls)        |
    |    LB    |    |         +---------------------+
    +-----+----+    |                    ^
          |         v                    |
          |   +------------------+       |
          +-->|  Asterisk Farm   +-------+
              |  (Call PBX)      | TCP, TLS and WebSocket calls:
              +------------------+ responses go back to the same
                                   Kamailio, without the LB

.. image:: _static/images/architecture_rtc_voip.png
    :alt: Architecture VoIP

**Key Characteristics:**

* **Stateless SIP Proxies**: Kamailio instances keep no dialog state, enabling dynamic scaling
* **Distributed Media Processing**: RTPEngine handles all media transcoding and routing
* **Separated Concerns**: Signaling (Kamailio) and media (RTPEngine, Asterisk) are independent
* **Failover**: Load balancers send new calls to the Asterisk instances that answer their health checks
* **Horizontal Scaling**: Add more instances of any component to handle increased load
* **Dispatcher-Based Target Selection**: Kamailio uses the built-in dispatcher module to send calls to Asterisk-Call and registrations to Asterisk-Registrar
* **Single-Slot Asterisk Routing**: Kamailio routes new calls through a single dispatcher slot pointing to the Internal Asterisk LB, not to individual Asterisk addresses
* **Response Routing**: For calls that arrive over UDP, Asterisk sends responses to the Internal Kamailio LB. For calls over TCP, TLS, or WebSocket, responses go back to the Kamailio instance that holds the client connection

**Traffic Flow:**

1. **Inbound Signaling**: External Load Balancer distributes incoming SIP traffic to the Kamailio Farm
2. **New Call Routing**: Kamailio forwards new INVITEs to the Internal Asterisk LB (single dispatcher slot), which distributes to the Asterisk Farm
3. **RE-INVITE Routing**: Kamailio routes in-dialog RE-INVITEs directly to the specific Asterisk instance, whose address the client learned from the ``Contact`` header during dialog setup, bypassing the Internal Asterisk LB entirely
4. **Response Path**: Asterisk sends responses (200 OK) to the Internal Kamailio LB for UDP calls, and to the Kamailio instance that holds the client connection for TCP, TLS, and WebSocket calls
5. **Media Setup**: RTPEngine handles RTP media streams and codec transcoding
6. **Call Control**: Asterisk manages call state and conference bridges

This modular design ensures VoIPBin can provide reliable, scalable VoIP services while accommodating high traffic loads.

.. note:: **AI Implementation Hint**

   VoIPBin uses ulaw (G.711) between RTPEngine and Asterisk and between Asterisk instances. External codecs (G.722, Opus, etc.) are transcoded at the edge by RTPEngine. Audio between Asterisk and the AI voice pipeline is 16kHz linear PCM. For the lowest latency, configure your SIP client to prefer G.711 ulaw to avoid transcoding overhead.

Kamailio - SIP Edge Router
---------------------------

Kamailio is an open-source SIP server providing the edge routing layer for all SIP traffic.

* **Official Site**: https://www.kamailio.org/

**Role in VoIPBin:**

Kamailio acts as the stateless SIP proxy and edge router, responsible for:

* **SIP Routing**: Forwarding SIP messages to appropriate backend services
* **Load Distribution**: Sending new calls to the Internal Asterisk LB and registrations to Asterisk-Registrar
* **Authentication**: Validating the SIP credentials of calls to trunk and extension domains. Registration credentials are checked by Asterisk-Registrar
* **Protocol Handling**: Managing SIP message parsing and routing

.. code::

    Dispatcher Module -- Kamailio Load Balancing:

    External LB
         |
         | Distributes SIP traffic
         v
    +-----------+   +-----------+   +-----------+
    | Kamailio 1|   | Kamailio 2|   | Kamailio 3|  ...
    +-----------+   +-----------+   +-----------+
         |               |               |
         +---------------+---------------+
                         |
         Dispatcher module: single slot for calls
                         |
                         v
                +------------------+
                | Internal         |
                | Asterisk LB      |
                +------------------+
                         |
                         v
                +------------------+
                | Asterisk Farm    |
                +------------------+

    Note: Kamailio keeps no dialog state, so another instance can
          handle a later message of the same UDP dialog.
          No Kamailio config change needed when Asterisk instances scale.

.. image:: _static/images/architecture_rtc_kamailio.png
    :alt: Architecture Kamailio

**Key Features:**

* **Dispatcher Module**: Uses Kamailio's built-in dispatcher to select the target. Routes new calls to the Internal Asterisk LB via a single slot, so no per-Asterisk entries are needed
* **Load Balancing**: The External Load Balancer distributes incoming SIP traffic across multiple instances
* **Stateless Operation**: No dialog state maintained, enabling dynamic scaling and failover
* **High Availability**: UDP calls can continue through another instance. Clients on TCP, TLS, or WebSocket must reconnect when their instance is removed
* **Fast Performance**: C-based implementation with minimal overhead

Decoupling and Independent Scaling
++++++++++++++++++++++++++++++++++++

The combination of the dispatcher module and the single-slot Asterisk routing creates
a **bidirectionally decoupled architecture**:

.. code::

    Kamailio -> Asterisk:
    +---------------------+         +------------------+
    | Kamailio Farm       |         | Internal         |
    | (dispatcher module) +-------->| Asterisk LB      |
    |                     |  one    +--------+---------+
    | No per-Asterisk     |  slot            |
    | entries needed      |                  v
    +---------------------+         +------------------+
                                    | Asterisk Farm    |
                                    | (scale freely)   |
                                    +------------------+

    Asterisk -> Kamailio:
    +------------------+         +------------------+
    | Asterisk Farm    +-------->| Internal         |
    |                  |  sends  | Kamailio LB      |
    | No per-Kamailio  |  here   +--------+---------+
    | entries needed   |                  |
    +------------------+                  v
                                 +------------------+
                                 | Kamailio Farm    |
                                 | (scale freely)   |
                                 +------------------+

**Result:**

* Add or remove Asterisk instances: no Kamailio dispatcher config change required
* Add or remove Kamailio instances: no Asterisk config change required
* Both farms can be scaled independently

RE-INVITE and Within-Dialog Routing
-------------------------------------

For requests within an established SIP dialog (such as RE-INVITE for media renegotiation
or hold/resume), VoIPBin uses a **direct routing** strategy that bypasses the Internal
Asterisk LB entirely.

**Why direct routing matters:**

When an INVITE creates a new dialog, Asterisk puts its own address in the SIP ``Contact``
header of the 200 OK, and Kamailio adds itself with a ``Record-Route`` header. All
subsequent in-dialog requests (RE-INVITE, BYE, etc.) carry the Asterisk address as the
Request-URI and the Kamailio address in the ``Route`` header.

Kamailio removes its own ``Route`` entry and forwards the request straight to the
Asterisk instance in the Request-URI, skipping the Internal Asterisk LB completely.

.. code::

    New INVITE (dialog setup):

    Client -> External LB -> Kamailio(any)       adds Record-Route
           -> Internal Asterisk LB -> Asterisk(X)
                                          |
                                Puts own address
                                in Contact header

    RE-INVITE (within dialog):

    Client -> External LB -> Kamailio            <-- Route header
           -> Asterisk(X) directly               <-- Request-URI, bypasses LB
             (instance that owns the dialog)

**Benefits:**

* **Dialog integrity**: RE-INVITE reaches the Asterisk that owns the session
* **No stateful proxy needed**: Kamailio keeps no dialog state, it reads the ``Route`` header and the Request-URI
* **No coordination**: Neither the LB nor Kamailio needs to track which Asterisk owns which dialog
* **Independent scaling**: Adding Asterisk instances during live calls does not affect existing dialogs

.. note:: **AI Implementation Hint**

   When integrating SIP endpoints, ensure your SIP stack sends in-dialog requests to the
   URI in the ``Contact`` header of the 200 OK and copies the ``Record-Route`` headers into
   ``Route`` headers. Most standard SIP libraries (PJSIP, Sofia-SIP, etc.) handle this
   automatically. Do not strip or modify these headers, as in-dialog requests would then
   not reach the Asterisk instance that owns the call.

Asterisk - Media and Call Processing
-------------------------------------

Asterisk is an open-source communications platform providing comprehensive telephony services.

.. image:: _static/images/architecture_rtc_asterisk.png
    :alt: Architecture Asterisk

**VoIPBin's Three Asterisk Farms:**

VoIPBin employs three specialized Asterisk farms for optimized scalability and fault isolation:

.. code::

    Asterisk Farm Architecture:

    +---------------------------------------------------------+
    |                  Kamailio Farm                          |
    +------+-------------------------------------+------------+
           |                                     |
           | All Calls                           | Registrations
           v                 Joined calls        v
    +-------------+    +-------------+    +-------------+
    |  Asterisk   |    |  Asterisk   |    |  Asterisk   |
    |    Call     |    | Conference  |    |  Registrar  |
    |   Farm      |    |    Farm     |    |    Farm     |
    |             |--->|             |    |             |
    | o Call legs |    | o 1:1 calls |    | o SIP       |
    | o Media     |    | o N-way     |    |   REGISTER  |
    |   actions   |    |   conference|    | o Auth      |
    | o DTMF      |    | o Mixing    |    | o Contacts  |
    | o Recording |    | o Recording |    |             |
    +-------------+    +-------------+    +-------------+

**1. Asterisk-Call Farm**

Handles each call leg:

* Call setup and teardown
* Media actions of the flow, such as play and talk
* DTMF processing
* Call recording
* Mute, hold, and music on hold

**2. Asterisk-Conference Farm**

Holds the bridge that joins calls, for both 1:1 calls and conferences:

* Bridge creation and removal
* Mixing the audio of the participants
* Conference recording

**3. Asterisk-Registrar Farm**

Handles SIP registration:

* User authentication
* Registration lifecycle management
* Contact database

**Farm Benefits:**

* **Independent Scaling**: Scale each farm based on specific load patterns
* **Separation of Work**: Registration, call legs, and mixing run on different instances
* **Optimized Configuration**: Each farm can be tuned for its specific workload
* **Targeted Upgrades**: Update one farm at a time

**Inter-Farm Communication:**

Whenever a call joins a conference or is connected to another party, VoIPBin creates a SIP leg from Asterisk-Call to the bridge on Asterisk-Conference.

RTPEngine - Media Proxy and Transcoding
----------------------------------------

RTPEngine is an open-source media proxy providing RTP processing and transcoding capabilities.

.. image:: _static/images/architecture_rtc_rtpengine.png
    :alt: Architecture RTPEngine

**Role in VoIPBin:**

RTPEngine serves as the codec edge server and media proxy:

.. code::

    Codec Transcoding:

    External Client                      VoIPBin Internal
    (Various Codecs)                     (ulaw only)
         |                                     |
         | RTP (G.722, Opus, etc.)             |
         v                                     v
    +---------------------------------------------+
    |            RTPEngine Farm                   |
    |                                             |
    |  o Transcode external -> ulaw (internal)    |
    |  o Transcode ulaw (internal) -> external    |
    |  o NAT traversal                            |
    |  o Packet switching                         |
    |  o SRTP/RTP conversion                      |
    +------------------+--------------------------+
                       |
                       | RTP (ulaw)
                       v
                   Asterisk Farm

**Responsibilities:**

* **Codec Transcoding**: Convert between external codecs and internal ulaw
* **NAT Traversal**: Handle media through NAT and firewalls
* **SRTP Support**: Encrypt/decrypt media streams
* **Packet Routing**: Efficient RTP packet switching
* **Load Distribution**: Distribute media processing across instances

**Internal Codec Strategy:**

* **Internal**: VoIPBin uses ulaw between RTPEngine and Asterisk and between Asterisk instances
* **External**: Clients can use any codec that RTPEngine supports (G.711, G.722, Opus, etc.)
* **Edge Transcoding**: RTPEngine transcodes between external codecs and ulaw at the edge
* **AI Voice**: Audio between Asterisk and the AI voice pipeline is 16kHz linear PCM

This edge transcoding strategy keeps one codec for calls inside VoIPBin while supporting diverse client codecs.

Conference Architecture
-----------------------

VoIPBin's conference functionality is powered by the dedicated Asterisk-Conference farm.

.. image:: _static/images/architecture_rtc_conference.png
    :alt: Architecture Conference

**Conference Design:**

VoIPBin leverages a dedicated Asterisk-Conference component for all calls that are joined together:

**Advantages:**

* **Separation**: Mixing is separated from the call legs, so a participant can join or leave without a change to the other legs
* **Independent Scaling**: The conference farm scales based on the number of joined calls
* **Centralized Management**: All bridges that join calls are managed in one place

Conference Flow
+++++++++++++++

.. code::

    Conference Lifecycle:

    Flow Manager                Conference Manager            Call Manager               Asterisk-Conference
          |                              |                          |                             |
          |                              | 1. Create confbridge     |                             |
          |                              +------------------------->|                             |
          |                              |                          |                             |
          | 2. conference_join action    |                          |                             |
          +----------------------------->|                          |                             |
          |                              |                          |                             |
          |    confbridge_join action    |                          |                             |
          |<-----------------------------+                          |                             |
          |                              |                          |                             |
          | 3. Join the call to the confbridge                      |                             |
          +-------------------------------------------------------->|                             |
          |                              |                          |                             |
          |                              |                          | 4. Create bridge            |
          |                              |                          |    (if it does not exist)   |
          |                              |                          +---------------------------->|
          |                              |                          |                             |
          |                              |                          | 5. SIP leg from the call    |
          |                              |                          +---------------------------->|
          |                              |                          |                             |
          | 6. Next participant joins    |                          |                             |
          +-------------------------------------------------------->|                             |
          |                              |                          |                             |
          |                              |                          | 7. SIP leg from the call    |
          |                              |                          +---------------------------->|
          |                              |                          |                             |
          |                              | 8. End conference:       |                             |
          |                              |    kick participants,    |                             |
          |                              |    delete confbridge     |                             |
          |                              +------------------------->|                             |
          |                              |                          |                             |
          |                              |                          | 9. Destroy bridge           |
          |                              |                          +---------------------------->|
          |                              |                          |                             |

**Conference Steps:**

1. **Conference Creation**: ``POST /conferences`` creates the conference and its confbridge
2. **Participant Joining**: The ``conference_join`` action of a flow joins the call. The bridge on Asterisk-Conference is created when the first participant joins
3. **Conference Interaction**: Participants communicate via voice in real time.
4. **Participant Leaving**: When a participant leaves, the flow of that call continues with the next action. The conference stays open, even when no participant is left
5. **Conference Termination**: ``DELETE /conferences/{id}`` or the conference ``timeout`` removes all participants and destroys the bridge

**Conference Features:**

* Audio mixing
* Recording capabilities
* Transcription
* Removing a participant (``DELETE /conferencecalls/{id}``)
* Mute and unmute of a participant's call (``/calls/{id}/mute``)

1:1 Calls as Conferences
+++++++++++++++++++++++++

VoIPBin joins the two parties of a 1:1 call with the same kind of bridge that a conference uses:

.. code::

    1:1 Call = Bridge with 2 Participants

    +--------------+         +--------------+
    | Participant A|         | Participant B|
    +------+-------+         +------+-------+
           |                        |
      Asterisk-Call            Asterisk-Call
           |                        |
           |         Bridge         |
           |    (2 participants)    |
           +-----------+------------+
                       |
               Asterisk-Conference
                (holds the bridge)

The difference is the end of the bridge. The bridge of a 1:1 call (``connect`` action) ends when only one participant is left. A conference stays open until it is deleted or its timeout is reached.

**Benefits of Unified Approach:**

* **Simplified Development**: Same infrastructure for 1:1 calls and conferences
* **Enhanced Flexibility**: A transfer target joins the bridge of the running call
* **Easier Maintenance**: Single codebase for all call scenarios

**Example Transition:**

.. code::

    Attended Transfer (A transfers B to C):

    Initial State:         C joins the bridge:      A hangs up:
    +-----+  +-----+      +-----+  +-----+         +-----+
    |  A  |--|  B  |      |  A  |  |  B  |         |  B  |
    +-----+  +-----+      +--+--+  +-----+         +--+--+
                             |     on hold            |
                             v                        v
                          +-----+                  +-----+
                          |  C  |                  |  C  |
                          +-----+                  +-----+

    2-participant bridge   A talks to C,           B talks to C
                           B hears hold music      in the same bridge

SIP Session Recovery
--------------------

VoIPBin provides **SIP session recovery** to keep an answered call active when an Asterisk-Call instance crashes unexpectedly. The client receives a re-INVITE within the same dialog and the call continues on another instance.

Recovery covers only answered calls that run a flow on their own. Calls that are in a conference, connected to another party, part of a group call, or streaming external media (for example, an AI voice session) are not recovered and end.

.. youtube:: GMd-pOwyrtA

How It Works
++++++++++++

When an Asterisk instance crashes, all SIP sessions managed by that instance disappear immediately. VoIPBin recovers the sessions that can be recovered through an automated process:

.. code::

    Session Recovery Flow:

    Asterisk-1     Client       Sentinel    Call-manager  HOMER DB    Asterisk-2
        |             |             |              |         |            |
        |   Active    |             |              |         |            |
        |   Session   |             |              |         |            |
        |<----------->|             |              |         |            |
        |             |             |              |         |            |
        X  CRASH      |             |              |         |            |
                      |             |              |         |            |
                      |          Detect Crash      |         |            |
                      |             |              |         |            |
                      |     Publish Crash event    |         |            |
                      |             +------------->|         |            |
                      |                       Query Sessions |            |
                      |                      Get SIP Headers |            |
                      |                            |<--------+            |
                      |                            |                      |
                      |                   Create Channels                 |
                      |                            +--------------------->|
                      |                                                   |
                      |                                                   |
                      |                                                   |
                      |          Send Recovery INVITE                     |
                      |<--------------------------------------------------+
                      |                                                   |
                      |   200 OK (same Call-ID)                           |
                      +-------------------------------------------------->|
                      |                                                   |
            Session   |                                                   |
           Recovered  |                                                   |
                      |<------------------------------------------------->|

.. image:: _static/images/architecture_rtc_sip_session_recovery_flow.png
    :alt: SIP Session Recovery Flow

Detailed Steps
++++++++++++++

**1. Crash Detection**

The `sentinel-manager` quickly detects abnormal termination of an Asterisk instance.

**2. Session Lookup**

The internal database is queried for the calls of the failed instance that started in the last 24 hours. Calls that cannot be recovered are skipped.

**3. SIP Field Collection (via HOMER)**

The HOMER SIP capture API provides SIP header information:

* Call-ID
* From/To headers and tags
* Route headers
* CSeq values
* Other SIP state information

**4. Create SIP Channels on Another Asterisk**

New SIP channels are created on the Asterisk-Call farm with the original session information.

**5. Set Recovery Channel Variables**

Channel variables are set to ensure the new INVITE appears as continuation:

* PJSIP_RECOVERY_FROM_DISPLAY
* PJSIP_RECOVERY_FROM_URI
* PJSIP_RECOVERY_FROM_TAG
* PJSIP_RECOVERY_TO_DISPLAY
* PJSIP_RECOVERY_TO_URI
* PJSIP_RECOVERY_TO_TAG
* PJSIP_RECOVERY_CALL-ID
* PJSIP_RECOVERY_CSEQ (original value plus a margin)
* PJSIP_RECOVERY_ROUTES
* PJSIP_RECOVERY_RECORD-ROUTES
* PJSIP_RECOVERY_REQUEST_URI

**6. Send Recovery INVITE**

The INVITE reuses the original Call-ID and tags, so the client interprets it as a re-INVITE within the existing session.

**7. Switch the Call to the New Channel**

When the client answers the INVITE, the call moves to the new channel and the media path is set up again. If the client does not answer, the call is not recovered.

**8. Resume Flow Execution**

The current action of the flow runs again from its start on the new channel. For example, a ``talk`` action speaks its text again. The call keeps its ID, its activeflow, and its flow variables.

Asterisk Patch for Recovery
+++++++++++++++++++++++++++

VoIPBin patches Asterisk's PJSIP stack to override SIP header fields based on channel variables.

**Patch Implementation:**

This patch allows a newly created SIP channel to impersonate the original one, making the recovery INVITE appear as a legitimate continuation:

.. code::

    // Extract recovery variables from channel
    val_from_display_c_str = pbx_builtin_getvar_helper(session->channel, "PJSIP_RECOVERY_FROM_DISPLAY");
    val_from_uri_c_str     = pbx_builtin_getvar_helper(session->channel, "PJSIP_RECOVERY_FROM_URI");
    val_from_tag_c_str     = pbx_builtin_getvar_helper(session->channel, "PJSIP_RECOVERY_FROM_TAG");

    val_to_display_c_str   = pbx_builtin_getvar_helper(session->channel, "PJSIP_RECOVERY_TO_DISPLAY");
    val_to_uri_c_str       = pbx_builtin_getvar_helper(session->channel, "PJSIP_RECOVERY_TO_URI");
    val_to_tag_c_str       = pbx_builtin_getvar_helper(session->channel, "PJSIP_RECOVERY_TO_TAG");

    // Call-ID, CSeq, Routes, and other headers are handled similarly
    // Override PJSIP headers with recovery values

**Full Patch:**

The complete implementation is available on GitHub:

* https://github.com/voipbin/etc/blob/main/asterisk/add_pjsip_recovery.patch

**What to Expect:**

* **Same Dialog**: The client sees a re-INVITE with the original Call-ID and tags
* **Short Audio Gap**: Audio stops from the crash until the client answers the re-INVITE
* **Flow Continuity**: The current action of the flow runs again from its start
* **Best Effort**: A call ends when its SIP information is not found or the client does not answer

Kamailio Proxy - Provider Health Monitor
-----------------------------------------

The **Kamailio Proxy** is a lightweight Go service that checks the health of the PSTN
providers. It is **not** in the SIP signaling path: no call traffic passes through it.
It asks Kamailio to send the SIP probe and turns the response into a health status.

.. code::

    Position in Architecture:

    +--------------------+     +--------------------+     +--------------------+
    | bin-route-manager  |     |  Kamailio Proxy    |     |  Kamailio          |
    |                    |     |                    |     |                    |
    | o Requests checks  |---->|  o Requests a      |---->|  o Sends SIP       |
    | o Stores the       |     |    probe           |     |    OPTIONS         |
    |   health status    |<----|  o Classifies the  |<----|  o Returns the     |
    |                    |     |    response        |     |    response        |
    +--------------------+     +--------------------+     +---------+----------+
                                                                    |
                                                                    v
                                                          +--------------------+
                                                          |  PSTN Provider     |
                                                          |  (Trunk / Carrier) |
                                                          +--------------------+

**How it works:**

1. ``bin-route-manager`` periodically requests a health check for each configured provider
2. Kamailio Proxy asks Kamailio to send a SIP ``OPTIONS`` request to the provider
3. The provider responds (or times out)
4. Kamailio Proxy reports the health result back to ``bin-route-manager``
5. Route manager stores the result in ``health_status`` of the provider: ``healthy``, ``unhealthy``, or ``unknown`` when the check could not run

The health status is information for the operator. It does not change the routing: outbound calls follow the priority of the routes and can fail over to the next route when a dial attempt fails.

**Key characteristics:**

* **Separate service**: Runs on its own, not together with a Kamailio instance
* **No SIP traffic**: Does not proxy or route any call signaling
* **On-demand active probes**: Each check is triggered by a request from ``bin-route-manager``
* **Diagnosis**: Also runs the probes of the provider diagnosis
