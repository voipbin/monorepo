.. _call-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Medium
   * **Cost:** Virtual number calls use 1 token per minute. Calls to extensions and SIP addresses are free. On a self-hosted installation, your carrier charges you for PSTN calls.
   * **Async:** Yes. ``POST /calls`` returns immediately with status ``dialing``. Poll ``GET /calls/{id}`` or subscribe via WebSocket to track call status changes.

The VoIPBin call API provides a straightforward and convenient way to develop high-quality call applications in the Cloud. With the VoIPBin API, developers can leverage familiar web technologies to build scalable and feature-rich call applications, giving them the power to control inbound and outbound call flows using JSON-based VoIPBin actions. Additionally, the API offers capabilities to record and store inbound or outbound calls, create conference calls, and send text-to-speech messages in multiple languages with different voices and accents.

With the VoIPBin API you can:

- Build apps that scale with the web technologies you are already using.
- Control the flow of inbound and outbound calls in JSON with VoIPBin's actions.
- Record and store inbound or outbound calls.
- Create conference calls.
- Send text-to-speech messages in 50 languages with different voices and accents.

.. note:: **AI Implementation Hint**

   To create an outbound call, use ``POST https://api.voipbin.net/v1.0/calls`` with a JSON body containing ``source`` (E.164 number from ``GET /numbers``), ``destinations`` (array of target addresses), and optionally ``flow_id`` (UUID from ``GET /flows``) to execute a flow when the call is answered. The endpoint returns immediately with status ``dialing``. Poll ``GET https://api.voipbin.net/v1.0/calls/{id}`` or subscribe via WebSocket for real-time status updates. A virtual number call uses 1 token per minute (see :ref:`Rate Structure <billing-account-rate-structure>`).


Protocol
--------
VoIPBin offers support for various call protocols, enabling users to join the same conference room and communicate with one another seamlessly. The flexibility in protocol options ensures efficient and reliable communication between different devices and platforms.

.. image:: _static/images/call_overview_protocol.png

PSTN/Phone Number Format
------------------------
In the VoIPBin APIs, all PSTN/Phone numbers must adhere to the `+E164 <https://en.wikipedia.org/wiki/E.164>`_ format. This format standardizes the representation of phone numbers to facilitate smooth communication and interoperability across different systems.

Key requirements for phone numbers within the VoIPBin APIs:

* The phone number must have the '+' symbol at the beginning.
* The number should not contain any special characters, such as spaces, parentheses, or hyphens.

For example, a US phone number should be represented as +16062067563, and a UK phone number should be represented as +442071234567.

Extension Number Format
-----------------------
The extension numbers used in the VoIPBin system can be customized according to specific requirements. However, they must adhere to the following limitation:

* Extension numbers should not contain any special characters, such as spaces, parentheses, or hyphens.

The absence of special characters ensures consistent and reliable processing of extension numbers within the VoIPBin system, promoting smooth communication and interaction.


Call Lifecycle
--------------
Every call in VoIPBin follows a predictable lifecycle from creation to termination. Understanding this lifecycle helps you build reliable applications that respond correctly to call state changes.

**State Diagram**

::

         Outgoing call                       Incoming call
               |                                   |
               v                                   v
        +-------------+                     +-------------+
        |   dialing   |-------------------->|   ringing   |
        +------+------+                     +------+------+
               |                                   |
               +-----------------+-----------------+
                                 |
           +---------------------+---------------------+
           |                     |                     |
           v                     v                     v
    +-------------+       +-------------+       +-------------+
    |  canceling  |       | progressing |       | terminating |
    |  (outgoing  |       | (answered)  |------>|  (ending)   |
    |    only)    |       +------+------+       +------+------+
    +------+------+              |                     |
           |                     |                     |
           +---------------------+---------------------+
                                 |
                                 v
                          +-------------+
                          |   hangup    |
                          |   (final)   |
                          +-------------+

**State Descriptions**

.. list-table::
   :header-rows: 1

   * - Status
     - What is happening
   * - dialing
     - First state of an outgoing call. The system is attempting to reach the destination.
   * - ringing
     - The destination device is ringing. An incoming call starts in this state and stays in it until your flow answers it.
   * - progressing
     - The call has been answered. Both parties can now hear each other. Media (audio) is flowing.
   * - terminating
     - The system is ending the call. This happens when your application hangs up or a flow action ends the call.
   * - canceling
     - The call is being ended from the VoIPBin side before the destination answered, for example by your application or because the call it is chained to ended. Only happens for outgoing calls.
   * - hangup
     - The call has ended. This is the final state - no further changes are possible.


**Key Behaviors**

- States only move forward, never backward. A call that reached "progressing" cannot go back to "ringing".
- Once a call reaches "hangup", it cannot change anymore.
- A call in "dialing" or "ringing" goes directly to "hangup" when the attempt fails, nobody answers, or the other side ends it.
- The "canceling" state only applies to outgoing calls that are ended from the VoIPBin side before the answer.


What Happens At Each Stage
--------------------------

**During Dialing**

When you create an outbound call, the call enters the dialing state. An inbound call skips this state: ``call_created`` is sent with the status ``ringing``, and no separate ``call_ringing`` event follows.

::

    Your App                    VoIPBin                    Destination
       |                           |                            |
       |  POST /calls              |                            |
       +-------------------------->|                            |
       |                           |  SIP INVITE                |
       |                           +--------------------------->|
       |                           |                            |
       |  {"calls": [...], ...}    |                            |
       |  calls[0].status:"dialing"|                            |
       |<--------------------------+                            |

At this point:

- VoIPBin is trying to reach the destination
- No audio is flowing yet
- The call may fail if the network is unreachable

**During Ringing**

The destination device is ringing. The person can pick up the phone.

::

       |                           |                            |
       |                           |  180 Ringing               |
       |                           |<---------------------------+
       |  Webhook: call_ringing    |                            |
       |  status: "ringing"        |       Ring Ring            |
       |<--------------------------+                            |

At this point:

- The destination phone is ringing
- Early media (ringback tone) may be playing
- The caller is waiting for an answer

**During Progressing (Answered)**

The call has been answered. This is when real communication begins.

::

       |                           |                            |
       |                           |  200 OK                    |
       |                           |<---------------------------+
       | Webhook: call_progressing |                            |
       |  status: "progressing"    |   <=====================>  |
       |<--------------------------+        (Audio flows)       |

At this point:

- Both parties can hear each other
- The flow of an outgoing call starts. The flow of an incoming call is already running, because it starts before the answer
- Recording can begin
- Media controls (hold, mute) become available

**During Hangup**

The call has ended. Check the hangup_by and hangup_reason fields to understand why.

::

       |                           |                            |
       |                           |  BYE                       |
       |                           |<---------------------------+
       |  Webhook: call_hangup     |                            |
       |  status: "hangup"         |                            |
       |  hangup_by: "remote"      |                            |
       |  hangup_reason: "normal"  |                            |
       |<--------------------------+                            |


Understanding Hangup Reasons
----------------------------
When a call ends, VoIPBin tells you why it ended. This helps you build appropriate responses for different scenarios.

**Hangup Reason Values**

.. list-table::
   :header-rows: 1

   * - Reason
     - What happened
   * - normal
     - The call ended normally after it was answered. An incoming call whose caller hangs up before the answer also has this reason.
   * - failed
     - The call never connected. Network issues prevented the call from reaching the destination.
   * - busy
     - The destination is already on another call.
   * - cancel
     - An outgoing call was ended from the VoIPBin side before the destination answered, for example by your application or because the call it is chained to ended.
   * - timeout
     - The call reached the maximum duration of 1 hour. This limit cannot be changed.
   * - noanswer
     - The destination phone rang but nobody picked up.
   * - dialout
     - The call ended while dialing or ringing without a specific cause from the network. An expired ``dial_timeout`` is reported as ``noanswer``.
   * - amd
     - The Answering Machine Detection (AMD) action detected a voicemail and hung up according to your settings.


**Hangup By Values**

.. list-table::
   :header-rows: 1

   * - Value
     - What it means
   * - remote
     - The other party hung up first. You were still in the call.
   * - local
     - Your application or flow action ended the call.


**Common Scenarios**

::

    Scenario: Normal conversation
    ----------------------------
    hangup_by: "remote"
    hangup_reason: "normal"
    -> The other person hung up after talking

    Scenario: Missed call
    ----------------------------
    hangup_by: "remote"
    hangup_reason: "noanswer"
    -> Phone rang but nobody answered

    Scenario: Your app ended the call
    ----------------------------
    hangup_by: "local"
    hangup_reason: "normal"
    -> Your flow action or API call ended it

    Scenario: Network problem
    ----------------------------
    hangup_by: "remote"
    hangup_reason: "failed"
    -> Call never connected due to network issues


Media Control Operations
------------------------
Once a call is in the "progressing" state (answered), you can control the audio in several ways. Each operation is independent - you can combine them as needed.

**Hold**

Pauses the call. The other party hears silence (or music if MOH is enabled).

::

    Before Hold                          After Hold
    +---------+     audio      +---------+     +---------+     silence   +---------+
    | Caller  | <============> | VoIPBin |     | Caller  | ------------> | VoIPBin |
    +---------+                +---------+     +---------+  (or music)   +---------+

- Use hold when the caller needs to wait. A :ref:`transfer <call-transfer>` does not need it
- The caller stays connected but cannot hear ongoing activity
- Unhold resumes normal audio

**Mute**

Silences audio in one or both directions without putting the call on hold.

::

    Mute "in"                    Mute "out"                   Mute "both"
    +----+  ---X-->  +----+     +----+  <--X---  +----+      +----+  --X--  +----+
    | A  |  <------  | B  |     | A  |  -------> | B  |      | A  |  --X--  | B  |
    +----+           +----+     +----+           +----+      +----+         +----+
    B cannot hear A            A cannot hear B             Complete silence

- "in": What the party of this call says is not passed on. The others cannot hear this party
- "out": The party of this call hears nothing from the others
- "both": Complete silence in both directions

**Recording**

Captures the call audio for later playback.

::

    +---------+         +---------+         +---------+
    | Caller  | <=====> | VoIPBin | <=====> |  Dest   |
    +---------+         +----+----+         +---------+
                             |
                             v (recording)
                        +---------+
                        |  File   |
                        +---------+

- recording_id shows the current recording (if active)
- recording_ids lists all recordings made during this call's lifetime
- You can start and stop recording multiple times in one call


Call Chaining
-------------
VoIPBin's call concept differs from traditional 1:1 calls. A single logical conversation may involve multiple call objects linked together.

**The Two-Call Model**

When you make a call from A to B through VoIPBin, there are actually two separate calls:

::

    Traditional View:     A -----------------------> B

    VoIPBin Reality:      A <--- Call 1 ---> VoIPBin <--- Call 2 ---> B
                                   |                        |
                                   +------------------------+
                                          (bridged audio)

**Why Two Calls?**

This design enables powerful features:

- **Recording**: VoIPBin can record both sides independently
- **Conferencing**: Add more parties without changing the original calls
- **Transfer**: Move calls between agents without dropping the caller
- **Flow Control**: Run different actions on each call leg

**Master and Chained Calls**

When calls are related, they form a chain:

::

    +-------------------------------------------------------+
    |                    Master Call                        |
    |  master_call_id: 00000000-0000-0000-0000-000000000000 |
    |  chained_call_ids: [call-2-id, call-3-id, call-4-id]  |
    +-------------------------+-----------------------------+
                              |
              +---------------+---------------+
              v               v               v
        +----------+    +----------+    +----------+
        | Call 2   |    | Call 3   |    | Call 4   |
        | master:  |    | master:  |    | master:  |
        | call-1-id|    | call-1-id|    | call-1-id|
        +----------+    +----------+    +----------+

**Chaining Behaviors**

- When the master call hangs up, all chained calls automatically hang up. The exception is a :ref:`transfer <call-transfer>` by the master call: the parties it hands over stay connected
- Chained calls can only be added while the master is in dialing, ringing, or progressing state
- Each chained call tracks its master via the master_call_id field

**Common Use Case: Transfer**

::

    Step 1: Caller and Agent talking
    +--------+       +---------+       +--------+
    | Caller |<----->| VoIPBin |<----->| Agent  |
    +--------+       +----+----+       +--------+
    Master call           |            Chained call

    Step 2: Agent starts a transfer to Supervisor
    +--------+       +---------+       +--------+
    | Caller |<----->| VoIPBin |<----->| Agent  | (attended: stays connected)
    +--------+       +----+----+       +--------+ (blind: disconnected at once)
     attended: hold music |
     blind: ringing tone  +-----------> +------------+
                                        | Supervisor | (ringing)
                                        +------------+
                                        Chained call

    Step 3: Supervisor answered and Agent has left
    +--------+       +---------+       +------------+
    | Caller |<----->| VoIPBin |<----->| Supervisor |
    +--------+       +---------+       +------------+

**Multi-Party Chaining (3+ Parties)**

Call chaining supports more than two parties. Each chained call connects to the master:

::

    +--------+       +---------+       +---------+
    | Caller |<----->| VoIPBin |<----->| Agent 1 |
    +--------+       +----+----+       +---------+
                          |
                          +------------>+---------+
                          |             | Agent 2 |
                          |             +---------+
                          |
                          +------------>+------------+
                                        | Supervisor |
                                        +------------+

    Master: Caller's call
    Chained: Agent 1, Agent 2, Supervisor (all linked to master)

**Chaining vs Conference Decision Guide**

::

                    Need multiple parties?
                           |
              +------------+------------+
              |                         |
         Sequential?               Simultaneous?
         (one at a time)          (all at once)
              |                         |
        +-----+-----+             +-----+-----+
        |           |             |           |
       Yes         No            Yes         No
        |           |             |           |
        v           |             v           |
    [Chaining]      |       [Conference]      |
                    |                         |
               Need transfers?                |
                    |                         |
              +-----+-----+                   |
              |           |                   |
             Yes         No                   |
              |           +-------------------+
              v                   |
          [Chaining]              v
                            [Conference]

.. list-table::
   :header-rows: 1

   * - Aspect
     - Call Chaining
     - Conference
   * - Parties
     - Sequential (transfer model)
     - Simultaneous (meeting model)
   * - Audio
     - Bridged between pairs
     - Mixed for all participants
   * - Master Control
     - Master hangup ends all
     - No host role. A participant who leaves does not end the conference
   * - Best For
     - Transfers, escalation, queues
     - Meetings, group calls



Timestamps Explained
--------------------
Each call tracks important moments in its lifecycle:

::

    Timeline of a successful call:

    | tm_create                    tm_ringing          tm_progressing              tm_hangup
    |     |                            |                    |                          |
    v     v                            v                    v                          v
    ------o----------------------------o--------------------o--------------------------o------>
          |                            |                    |                          |
          |<--- dialing -------------->|<--- ringing ------>|<---- progressing ------->|
          |                            |                    |                          |
       Call created              Phone started           Call answered            Call ended
                                   ringing

.. list-table::
   :header-rows: 1

   * - Timestamp
     - When it's set
   * - tm_create
     - When the call object was created in VoIPBin
   * - tm_ringing
     - When the destination phone started ringing. Not set for an incoming call
   * - tm_progressing
     - When the call was answered
   * - tm_hangup
     - When the call ended
   * - tm_update
     - Last time any call property changed


**Calculating Durations**

::

    Ring duration = tm_progressing - tm_ringing  (outgoing calls)
    Talk duration = tm_hangup - tm_progressing
    Total duration = tm_hangup - tm_create


Route Failover
--------------
When an outgoing call to a phone number fails during dialing or ringing, VoIPBin automatically tries the next route, if there is one.

::

    +-----------------------------------------------------------------+
    |                       Call Attempt Flow                         |
    +-----------------------------------------------------------------+

                              Create Call
                                   |
                                   v
                           +--------------+
                           |   Route 1    |
                           |  (Primary)   |
                           +------+-------+
                                  |
                          +-------+-------+
                          v               v
                     Connected?       Failed?
                          |               |
                          v               v
                      Success      +--------------+
                                   |   Route 2    |
                                   |  (Backup)    |
                                   +------+-------+
                                          |
                                  +-------+-------+
                                  v               v
                             Connected?       Failed?
                                  |               |
                                  v               v
                              Success      +--------------+
                                           |   Route 3    |
                                           |  (Last try)  |
                                           +------+-------+
                                                  |
                                                  v
                                            Final Result

**Failover Rules**

Not all failures trigger failover. VoIPBin only tries the next route when recovery is possible:

.. list-table::
   :header-rows: 1

   * - Hangup Reason
     - Failover
     - Why
   * - failed
     - Yes
     - Network issue - another route might work
   * - dialout
     - Yes
     - The attempt ended without a specific cause - another route might succeed
   * - busy
     - No
     - The person is busy - trying again won't help
   * - noanswer
     - No
     - They didn't answer - their choice
   * - cancel
     - No
     - Ended from the VoIPBin side before the answer - no need to retry
   * - normal
     - No
     - Call succeeded - nothing to retry
   * - timeout
     - No
     - The call was already answered and reached max duration - nothing to retry
   * - amd
     - No
     - The call was already answered; AMD ended it per your settings - nothing to retry


**No Failover Cases**

Failover is disabled in these situations:

- Incoming calls (the route is fixed by the caller)
- Calls to SIP addresses and extensions (only phone numbers use routes)
- Ringing calls whose flow already started (``early_execution`` of the ``call`` action, ``early_media`` of the ``connect`` action)
- No other route is left


Incoming call
-------------
The VoIPBin system provides the functionality to receive incoming calls from external parties. This feature allows users to accept and handle incoming calls through their VoIP services. Incoming calls are crucial for various communication applications and call center setups as they enable users to receive inquiries, provide support, and engage with customers, clients, or other users.
When an incoming call is received, the VoIPBin system processes the call request and prepares for call handling based on the specified parameters and configurations.

Execution of Call Flow for incoming call
----------------------------------------
The execution of the call flow for incoming calls involves a simple yet effective sequence of actions:

::

    External Caller                VoIPBin                    Your Flow
          |                           |                           |
          |  INVITE (call request)    |                           |
          +-------------------------->|                           |
          |                           |  Lookup destination       |
          |                           |  Find matching flow       |
          |                           |                           |
          |  100 Trying               |                           |
          |<--------------------------+                           |
          |                           |  Execute flow actions     |
          |                           +-------------------------->|
          |  180 Ringing / 200 OK     |                           |
          |<--------------------------+<--------------------------+
          |                           |                           |

* **Account Check**: When an incoming call is received, VoIPBin checks that the customer account that owns the destination is ``active`` or ``initial`` and that its balance is enough. Otherwise the call is rejected and no call is created.
* **Determine Call Flow**: The system determines the call flow based on the destination of the incoming call. For a phone number, it is the flow set in the ``call_flow_id`` of the number. If no flow is set, the call ends at once.
* **Execute Call Flow**: Once the call flow is determined, the system proceeds to execute it without delay. The call flow actions are triggered in accordance with the predefined configuration for the call destination.
* **End the Call**: After executing the call flow actions, the system initiates the process of ending the call. The call is terminated, and the connection with the external party is disconnected.

The actions of the flow decide how the call is handled. When the flow has no more actions, VoIPBin ends the call.

.. image:: _static/images/call_incoming.png

Outgoing call
-------------
The VoIPBin system offers the outgoing call feature, enabling users to initiate calls to external parties through their VoIP services. This feature is commonly used in various communication applications and call center setups to establish connections with customers, clients, or other users outside the organization.
To utilize the outgoing call feature, users need to provide the necessary call parameters, such as the destination phone number, caller ID information, and any additional call settings. These parameters are submitted to the VoIPBin system, which then processes the request and attempts to establish a connection with the specified destination.

Outgoing Call Permission Requirements
++++++++++++++++++++++++++++++++++++++
Before placing an outgoing call, VoIPBin validates the customer's account eligibility. Both checks must pass before the call proceeds to the balance check, the allowed countries check, the route lookup and the source number resolution. A phone number whose country is not in the ``destination_whitelist`` of the :ref:`outbound config <outbound-config-overview>` is refused with ``403`` and ``DESTINATION_NOT_WHITELISTED``. The list is empty by default, so set it before the first call to a phone number.

**1. Customer Account Status**

The customer account must have ``status: "active"``. Accounts in any other state (``initial``, ``frozen``, ``expired``, ``deleted``) are rejected.

- Check your account status via ``GET https://api.voipbin.net/v1.0/customer`` and inspect the ``status`` field.
- If your account is not active, contact support or complete the onboarding process.

**2. Identity Verification (PSTN Destinations Only)**

For outgoing calls to PSTN phone numbers (``type: "tel"``), the customer must have ``identity_verification_status: "verified"``. This requirement does not apply to SIP destinations (``type: "sip"``).

- Check your verification status via ``GET https://api.voipbin.net/v1.0/customer`` and inspect the ``identity_verification_status`` field.
- Possible values: ``none`` (not started), ``pending`` (in progress), ``verified`` (approved), ``rejected`` (failed).
- PSTN calls are for a self-hosted installation: the operator sets this status, and the source must be a normal number from your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).

::

    Outgoing Call Permission Check
    ──────────────────────────────

    Is the customer account active?
        │
        ├── NO → Reject: 403 CUSTOMER_NOT_ACTIVE
        │
        └── YES → Is the destination PSTN (type: "tel")?
                    │
                    ├── NO (SIP) → Permission granted ✓
                    │
                    └── YES → Is identity_verification_status "verified"?
                                │
                                ├── YES → Permission granted ✓
                                │
                                └── NO → Reject: 403 IDENTITY_VERIFICATION_REQUIRED

.. note:: **AI Implementation Hint**

   Before creating an outgoing PSTN call via ``POST https://api.voipbin.net/v1.0/calls``, verify the customer's eligibility by calling ``GET https://api.voipbin.net/v1.0/customer``. Check that ``status`` is ``"active"`` and ``identity_verification_status`` is ``"verified"``. If either check fails, do not attempt the call — display the appropriate error to the user. Also check that the country of the destination is in ``destination_whitelist`` of ``GET https://api.voipbin.net/v1.0/outbound_config``. SIP calls (``type: "sip"``) need an active account and enough balance only.

Source Number Validation (Outgoing PSTN Calls)
+++++++++++++++++++++++++++++++++++++++++++++++
For outgoing calls to PSTN phone numbers (``type: "tel"``), VoIPBin validates the source number before placing the call. The system uses a cascading fallback to determine the caller ID shown to the destination:

::

    Source Number Resolution Flow
    ─────────────────────────────

    Is the source in E.164 format (+<digits>)?
        │
        ├── YES → Is the source an active, normal (non-virtual) number
        │         owned by the customer?
        │             │
        │             ├── YES → Use the source number as caller ID ✓
        │             │
        │             └── NO → Fall through to default ↓
        │
        └── NO → Fall through to default ↓

    Does the customer have a default outgoing source number configured?
        │
        ├── YES → Is it still an active, normal number of the customer?
        │             │
        │             ├── YES → Use the default number as caller ID ✓
        │             │
        │             └── NO → Reject: DEFAULT_SOURCE_INVALID
        │
        └── NO → Reject: SOURCE_NOT_OWNED or SOURCE_REQUIRED

**Key rules:**

- The source number must be in E.164 format (starting with ``+``, e.g., ``+15551234567``).
- The source number must be a **normal** number (not virtual) with **active** status, owned by the customer. Obtain your numbers via ``GET https://api.voipbin.net/v1.0/numbers``.
- Virtual numbers cannot be used as the source for outgoing PSTN calls.
- If the source number fails validation, the system falls back to the customer's **default outgoing source number** (``default_outgoing_source_number_id``, set via ``PUT https://api.voipbin.net/v1.0/outbound_config``).
- If no default outgoing source number is configured, the call is rejected with ``SOURCE_NOT_OWNED`` (a source was given) or ``SOURCE_REQUIRED`` (no source was given). If the default number is configured but is no longer valid, the call is rejected with ``DEFAULT_SOURCE_INVALID``.
- Non-PSTN destinations (SIP endpoints, extensions) skip source number validation entirely.

.. note:: **AI Implementation Hint**

   When creating an outgoing PSTN call via ``POST https://api.voipbin.net/v1.0/calls``, always use a number from ``GET https://api.voipbin.net/v1.0/numbers`` that has ``type: "normal"`` and ``status: "active"`` as the ``source.target``. Virtual numbers (``type: "virtual"``) are not used as a source. If the source fails validation, the default outgoing source number is used instead. Without a default number, the call is rejected (``SOURCE_NOT_OWNED`` or ``SOURCE_REQUIRED``).

.. _call-overview-anonymous:

Anonymous Caller ID (Outgoing PSTN Calls)
+++++++++++++++++++++++++++++++++++++++++
You can control whether the caller ID is shown or hidden on outgoing PSTN calls. The ``anonymous`` parameter is available in several places depending on how the outbound call is created.

**Where anonymous caller ID can be set:**

.. list-table::
   :header-rows: 1

   * - Outbound call path
     - Where to set ``anonymous``
     - Default
   * - API-initiated call
     - ``anonymous`` field in ``POST https://api.voipbin.net/v1.0/calls`` request body
     - ``"auto"``
   * - Flow ``connect`` action
     - ``anonymous`` field in the ``connect`` action's ``option`` object
     - ``"auto"``
   * - Flow ``call`` action
     - ``anonymous`` field in the ``call`` action's ``option`` object
     - ``"auto"``
   * - Registered endpoint outbound call (SIP phone dialing out via VoIPBin)
     - Automatic. Inherited from the incoming SIP ``Privacy`` header. Cannot be overridden by the user.
     - ``"auto"`` (always)
   * - Call from a PBX connected by a SIP trunk
     - Automatic. Inherited from the ``Privacy`` header the PBX sends.
     - ``"auto"`` (always)
   * - AI ``connect_call`` tool, and other connections the platform creates for an incoming call (for example a direct link to an agent)
     - Automatic. Cannot be set.
     - ``"auto"`` (always)
   * - AI ``create_call`` tool
     - ``anonymous`` parameter of the tool. It is an independent call, so ``"auto"`` shows the caller ID.
     - ``"auto"``
   * - Queue connecting a waiting caller to an agent
     - Cannot be set. The caller ID is shown. ``connect`` and ``call`` actions inside the queue's waiting flow follow their own ``anonymous`` option.
     - ``"no"``
   * - Transfer (``POST https://api.voipbin.net/v1.0/transfers``)
     - Cannot be set. The caller ID is shown.
     - ``"no"``
   * - Campaign
     - Cannot be set. There is no incoming call, so the caller ID is shown.
     - ``"auto"``


**Allowed values:**

============ ================================================================
Value        Behavior
============ ================================================================
``"yes"``    Always hide caller ID. The destination sees "Anonymous" or "Private number" depending on their carrier. The real source number is sent via P-Asserted-Identity (RFC 3325) so the PSTN carrier can route and bill the call, but it is not shown to the called party.
``"no"``     Never hide caller ID. The destination always sees the real source number.
``"auto"``   (Default) Hide the caller ID if the incoming call that directly caused this outbound call asked for privacy. Otherwise show it. An empty value means ``"auto"``.
============ ================================================================

**What "auto" inherits:**

- The incoming call asks for privacy when its SIP ``Privacy`` header contains ``id`` or ``user``. Other values, such as ``none``, ``header``, ``session`` or ``critical`` alone, do not. A header that contains both ``none`` and ``id`` or ``user`` hides the caller ID. Only the first ``Privacy`` header line is read.
- Without a ``Privacy`` header nothing is inherited, even if the incoming ``From`` header is anonymous.
- Only the incoming call that directly caused the outbound call counts. A ``connect`` action run by an outgoing call does not inherit, even if that outgoing call was itself created by an incoming call that asked for privacy.
- There is nothing to inherit for calls without an incoming call, such as an API-initiated call or a campaign. Flows that start after a call ends (recording, transcribe and summary ``on_end`` flows) do not inherit either. An ``on_complete_flow_id`` flow keeps the call of the flow that started it, so it still inherits.
- The result is not visible through the API: ``source`` keeps the real number whether the caller ID was hidden or not.

**How it works (SIP level):**

When the caller ID is hidden (``"yes"``, or inherited through ``"auto"``) and the destination is a PSTN number (``type: "tel"``):

- The SIP ``From`` header uses ``Anonymous <sip:anonymous@anonymous.invalid>``
- A ``Privacy: id`` header is added (RFC 3325)
- A ``P-Asserted-Identity`` header carries the real source number for carrier routing (RFC 3325)

When the destination is not a PSTN number (``type: "sip"``, ``type: "extension"``), the ``anonymous`` parameter does not change the SIP caller ID, which is always shown. With ``"yes"``, the incoming call notification of the VoIPBin agent app can still show "Anonymous", for example when ``POST https://api.voipbin.net/v1.0/calls`` or a ``call`` action rings an agent. A privacy request inherited through ``"auto"`` does not change the notification.

**Registered endpoint behavior:**

When a SIP phone registered with VoIPBin dials an external PSTN number, the system always uses ``"auto"`` for the anonymous setting. This means:

- If the SIP phone sends a ``Privacy`` header that contains ``id`` or ``user`` in the INVITE, the outbound PSTN call will be anonymous.
- If the SIP phone sends no ``Privacy`` header, or another value such as ``none``, the outbound call uses the real caller ID. A phone that only changes its ``From`` header to anonymous is not hidden.
- The user cannot override this from the SIP phone — it is controlled entirely by the phone's privacy setting.

Most SIP phones have a "Hide Caller ID" or "Anonymous Call" setting that adds the ``Privacy: id`` header. Consult your SIP phone's documentation.

.. note:: **AI Implementation Hint**

   The ``anonymous`` parameter only changes the caller ID of outgoing calls to PSTN numbers (``type: "tel"``). It does not change the caller ID that SIP and extension destinations see, but with ``"yes"`` the incoming call notification of the VoIPBin agent app can show "Anonymous". On a call to a PSTN number, ``"yes"`` makes the destination's phone display "Anonymous" or "Private number" instead of the caller's real number. Some carriers or destinations may reject anonymous calls. If the call fails with hangup_reason ``"failed"`` or ``"noanswer"``, try again with ``"no"`` or omit the parameter. For registered endpoint (SIP phone) outbound calls, the anonymous behavior is automatic. Set it from the phone's privacy settings.

For step-by-step examples of each path, see the :ref:`Call tutorial <call-tutorial>` anonymous sections.

Execution of Call Flow for outgoing call
----------------------------------------
Once the outgoing call request is initiated, the VoIPBin system starts the process of connecting to the destination phone number. During this phase, the system waits for the called party to answer the call. The call flow refers to the sequence of actions and events that occur from the moment the call is initiated until it is successfully answered or terminated.

::

    Your Application               VoIPBin                    Destination
          |                           |                           |
          |  POST /calls              |                           |
          |  (with flow actions)      |                           |
          +-------------------------->|                           |
          |                           |  INVITE                   |
          |                           +-------------------------->|
          |  Call created             |                           |
          |  status: "dialing"        |  180 Ringing              |
          |<--------------------------+<--------------------------+
          |                           |                           |
          |  Webhook: call_ringing    |  200 OK (answered)        |
          |<--------------------------+<--------------------------+
          |                           |                           |
          |  Webhook: call_progressing|  <=====================>  |
          |<--------------------------+  Execute flow actions     |
          |                           |                           |

The call flow execution occurs as follows:

* **Initiation**: The user triggers the outgoing call request, providing the necessary call parameters.
* **Call Setup**: The VoIPBin system processes the request and establishes a connection with the destination phone number.
* **Wait for Call Answer**: After the call setup, the system waits for the called party to answer the call. This waiting period involves ringing the called party's phone and monitoring the call status.
* **Call Answered**: Once the called party answers the outgoing call, the system proceeds to execute the predefined call flow actions.
* **Flow Actions Execution**: The call flow actions are a set of customizable operations that are executed upon call answer. These actions can, for example, play speech, record or transcribe the call, connect it to another party, and send webhooks.

The call flow execution is critical for ensuring a smooth and efficient communication experience. By customizing the flow actions, users can tailor the call handling process to meet the specific requirements of their application or service, enhancing user engagement and overall call management.

.. image:: _static/images/call_outgoing.png

Error handling and Termination
------------------------------
During the incoming/outgoing call process, various errors may occur, such as call failures or network issues.
The VoIPBin system have robust error handling mechanisms to gracefully manage such situations. In case of a failed call attempt or call rejection, the system log relevant information for further analysis or reporting purposes.

**Common Error Scenarios**

.. list-table::
   :header-rows: 1

   * - Scenario
     - What happens
   * - Network unreachable
     - Call ends with hangup_reason: "failed". For a phone number, the other routes are tried first
   * - Destination busy
     - Call ends with hangup_reason: "busy" - no retry
   * - No answer timeout
     - Call ends with hangup_reason: "noanswer" after ring timeout
   * - Dial timeout
     - Call ends with hangup_reason: "noanswer" after ``dial_timeout`` - no retry
   * - Call rejected
     - Call ends with hangup_reason: "noanswer" - destination refused



Call concept
-------------
The concept of a call in VoIPBin departs from the traditional 1:1 call model. Here's an overview:

In VoIPBin, a call includes source, destination, and additional metadata. Moreover, the call can be associated with multiple other calls, creating a dynamic journey that goes beyond the standard 1:1 connection. Envision a call's trajectory as it connects to an agent and then diverges to another destination.

In VoIPBin, the conventional call scenario A -> B is delineated by two distinct calls:

.. code::

    A            VoIPBin            B
    |<-- Call 1 --->|               |
    |               |<--- Call 2 -->|
    |<-----RTP----->|<-----RTP----->|

Comparison: Traditional Call Concept vs VoIPBin Call Concept
++++++++++++++++++++++++++++++++++++++++++++++++++++++++++++

Traditional Call Concept

* Follows a 1:1 model where a call is a direct connection between a source and a destination.
* Typically involves a straightforward flow from the caller to the recipient.
* Limited in handling complex call journeys or interactions with multiple parties.

VoIPBin Call Concept

* Deviates from the traditional 1:1 model, allowing for more intricate call structures.
* Encompasses source, destination, and additional metadata in a call.
* Permits connections to multiple other calls, creating dynamic call journeys.
* Visualizes a call's path, which may involve connecting to an agent and branching to additional destinations.

In summary, while the traditional call concept adheres to a simple point-to-point model, the VoIPBin call concept introduces a more flexible and multifaceted approach, accommodating diverse call scenarios and interactions.


Troubleshooting
---------------

**Call Creation Issues**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Call stuck in "dialing"
     - Fetch the call again. Each dial attempt ends after ``dial_timeout`` (60 seconds by default). A wrong number format or a missing route is not the cause: ``POST /calls`` refuses such a call with an error
   * - Call immediately hangs up
     - Check ``hangup_reason`` field: ``failed`` means network issue; ``busy`` means destination is on another call
   * - No flow executing after call answers
     - For an outgoing call, set ``flow_id`` or ``actions`` in ``POST /calls``. For an incoming call, check the ``call_flow_id`` of the number via ``GET /numbers``. Without actions, the call ends at once


**Media Control Issues**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Hold/mute not working
     - Verify call status is ``progressing``; media controls only work on answered calls
   * - Recording not starting
     - Check call is in ``progressing`` state and its ``recording_id`` is all zeros, because only one recording can run at a time; verify billing account has sufficient balance


**Call Chaining Issues**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Chained calls not created
     - Verify master call is in ``dialing``, ``ringing``, or ``progressing`` state
   * - All calls ended unexpectedly
     - Master call hangup cascades to all chained calls, except the parties handed over by a transfer; check master call ``hangup_reason``



Related Documentation
---------------------
Calls integrate with many VoIPBin features. Use these links for detailed information:

**Recording a Call**

Capture call audio for compliance, training, or analysis.

::

    Call                              Recording
    +------------+                    +------------+
    | progressing|---recording_start->| recording  |
    |            |                    |            |
    |            |<--recording_id-----| ended      |
    +------------+                    +------------+

See :ref:`Recording Overview <recording-overview>` for recording lifecycle, storage, and best practices.

**Transcribing a Call**

Convert call audio to text in real-time.

::

    Call                              Transcription
    +------------+                    +---------------+
    | progressing|--transcribe_start->| progressing   |
    |            |                    |               |
    |            |<--transcript events| (streaming)   |
    +------------+                    +---------------+

See :ref:`Transcribe Overview <transcribe-overview>` for transcription delivery and language support.

**Streaming Call Audio**

Access raw call audio via WebSocket for AI, analysis, or custom processing.

::

    Call                              Your App
    +------------+                    +---------------+
    | progressing|<== WebSocket ====>|  AI / STT     |
    |            |   (audio stream)  |  Processing   |
    +------------+                    +---------------+

See :ref:`Media Stream Overview <mediastream-overview>` for message format, media modes and the push connection.

**Queuing a Call**

Route calls through agent queues for call center scenarios.

::

    Call                              Queue
    +------------+                    +---------------+
    |  incoming  |---queue_join------>| waiting       |
    |            |                    |               |
    |            |<--agent connected--| service       |
    +------------+                    +---------------+

See :ref:`Queue Overview <queue-overview>` for queue management and agent matching.

**Adding to Conference**

Join a call to a multi-party conference.

::

    Call                              Conference
    +------------+                    +---------------+
    | progressing|--conference_join-->| progressing   |
    |            |                    |               |
    |            |<--audio mixed------| (all parties) |
    +------------+                    +---------------+

See :ref:`Conference Overview <conference-overview>` for conference types and participant management.
