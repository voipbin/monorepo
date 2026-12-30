.. _call-struct-call:

Struct Call
===========

.. _call-struct-call-call:

Call
----

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "owner_type": "<string>",
        "owner_id": "<string>",
        "flow_id": "<string>",
        "activeflow_id": "<string>",
        "type": "<string>",
        "master_call_id": "<string>",
        "chained_call_ids": [
            "<string>",
            ...
        ],
        "recording_id": "<string>",
        "recording_ids": [
            "<string>",
            ...
        ],
        "groupcall_id": "<string>",
        "source": {
            ...
        },
        "destination": {
            ...
        },
        "status": "<string>",
        "action": {
            ...
        },
        "metadata": {},
        "direction": "<string>",
        "mute_direction": "<string>",
        "hangup_by": "<string>",
        "hangup_reason": "<string>",
        "tm_progressing": "<string>",
        "tm_ringing": "<string>",
        "tm_hangup": "<string>",
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The call's unique identifier. Returned when creating a call via ``POST /calls`` or when listing calls via ``GET /calls``.
* ``customer_id`` (UUID): The customer's ID. Obtained from the ``id`` field of ``GET https://api.voipbin.net/v1.0/customer``.
* ``owner_type`` (enum string): The resource owner's type. One of: ``""`` (none), ``agent``.
* ``owner_id`` (UUID): The resource owner's ID. When ``owner_type`` is ``agent``, this is the agent's ID obtained from ``GET /agents``. Set to ``00000000-0000-0000-0000-000000000000`` if no owner is assigned.
* ``flow_id`` (UUID): The flow associated with this call. Obtained from the ``id`` field of ``GET /flows``. Set to ``00000000-0000-0000-0000-000000000000`` if no flow is assigned.
* ``activeflow_id`` (UUID): The ID of the activeflow that runs the actions of this call. Obtained from ``GET /activeflows``. The value is kept after the activeflow and the call have ended.
* ``type`` (enum string): The call's type. See :ref:`Type <call-struct-call-type>`.
* ``master_call_id`` (UUID): The master call's ID in a call chain. Obtained from another call's ``id`` field. If set, this call follows the master call's hangup, unless the master call has handed the conversation over by a :ref:`transfer <call-transfer>`. The value is kept after a transfer, so it can name a call that has already ended. The call created for a transfer target names the other party of the transferred conversation as its master, when there is one. Set to ``00000000-0000-0000-0000-000000000000`` if this call has no master.
* ``chained_call_ids`` (Array of UUID): List of chained call IDs linked to this call. Absent from the response if there is none. Each ID is a call ``id`` from ``GET /calls``. When this call hangs up, all chained calls also hang up, except the parties that this call handed over by a :ref:`transfer <call-transfer>`: they stay in the conversation.
* ``recording_id`` (UUID): The currently active recording's ID. Obtained from ``GET /recordings``. Set to ``00000000-0000-0000-0000-000000000000`` if no recording is active.
* ``recording_ids`` (Array of UUID): List of all recording IDs created during this call's lifetime. Absent from the response if there is none. Each ID can be used with ``GET /recordings/{id}`` to retrieve the recording.
* ``groupcall_id`` (UUID): The parent group call's ID. Obtained from ``GET /groupcalls``. Set to ``00000000-0000-0000-0000-000000000000`` if this call is not part of a group call.
* ``source`` (Object): Source address info. See :ref:`Address <common-struct-address-address>`.
* ``destination`` (Object): Destination address info. See :ref:`Address <common-struct-address-address>`.
* ``status`` (enum string): The call's current status. See :ref:`Status <call-struct-call-status>`.
* ``action`` (Object): The call's currently executing flow action. See :ref:`Action <flow-struct-action>`.
* ``metadata`` (Object, Optional): Internal metadata for the call. Absent from the response if empty. See :ref:`Call Metadata <call-struct-call-metadata>` for the list of supported keys and their meanings.
* ``direction`` (enum string): The call's direction. See :ref:`Direction <call-struct-call-direction>`.
* ``mute_direction`` (enum string): Which direction is muted. One of: ``in`` (the others cannot hear the party of this call), ``out`` (the party of this call cannot hear the others), ``both``. Absent from the response if the call is not muted.
* ``hangup_by`` (enum string): Which endpoint initiated the hangup. Absent from the response until the call has ended. See :ref:`Hangup by <call-struct-call-hangupby>`.
* ``hangup_reason`` (enum string): The reason the call ended. Absent from the response until the call has ended. See :ref:`Hangup reason <call-struct-call-hangupreason>`.
* ``tm_progressing`` (string, ISO 8601, optional): Timestamp when the call was answered. Absent from the response if the call hasn't been answered yet.
* ``tm_ringing`` (string, ISO 8601, optional): Timestamp when the destination started ringing. Absent from the response if the destination hasn't started ringing, and always absent for an incoming call.
* ``tm_hangup`` (string, ISO 8601, optional): Timestamp when the call ended. Absent from the response if the call is still in progress.
* ``tm_create`` (string, ISO 8601): Timestamp when the call was created.
* ``tm_update`` (string, ISO 8601, optional): Timestamp of the last update to any call property. Absent if never updated.
* ``tm_delete`` (string, ISO 8601, optional): Timestamp when the call was deleted, if applicable. Absent from the response if not deleted.

.. note:: **AI Implementation Hint**

   Fields without a value are omitted from the JSON response, rather than set to ``null`` or to an empty value: the timestamps (``tm_progressing``, ``tm_ringing``, ``tm_hangup``, ``tm_update``, ``tm_delete``), ``chained_call_ids``, ``recording_ids``, ``metadata``, ``mute_direction``, ``hangup_by`` and ``hangup_reason``. Check for the field's presence (e.g. ``"tm_hangup" in response``). UUID fields are always present and are all zeros when not set.

Example
+++++++

.. code::

    {
        "id": "d9d32881-12fd-4b19-a6b2-6d5b6b6acf76",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "owner_type": "",
        "owner_id": "00000000-0000-0000-0000-000000000000",
        "flow_id": "4553c074-c88d-49e5-9d47-5c01598ac099",
        "activeflow_id": "6f18ae1c-ddf8-413b-9572-ad30574604ef",
        "type": "flow",
        "master_call_id": "00000000-0000-0000-0000-000000000000",
        "recording_id": "00000000-0000-0000-0000-000000000000",
        "groupcall_id": "00000000-0000-0000-0000-000000000000",
        "source": {
            "type": "tel",
            "target": "+15551234567"
        },
        "destination": {
            "type": "tel",
            "target": "+15559876543"
        },
        "status": "hangup",
        "action": {
            "id": "0db08d32-b7d7-470d-8bda-9feff0877077",
            "next_id": "00000000-0000-0000-0000-000000000000",
            "type": "talk",
            "option": {
                "text": "Hello. Thank you for calling. How can I help you today?",
                "language": "en-US"
            },
            "tm_execute": "2022-05-01T15:10:38.785510878Z"
        },
        "direction": "outgoing",
        "hangup_by": "local",
        "hangup_reason": "normal",
        "tm_progressing": "2022-05-01T15:10:38.721Z",
        "tm_ringing": "2022-05-01T15:10:26.978Z",
        "tm_hangup": "2022-05-01T15:10:44.781Z",
        "tm_create": "2022-05-01T15:10:23.414798Z",
        "tm_update": "2022-05-01T15:10:44.781Z"
    }

.. _call-struct-call-type:

Type
----
Call's type (enum string).

=========== ============
Type        Description
=========== ============
flow        Executing a call flow. The call runs the actions defined in the associated flow.
conference  Not used at present. A call that joins a conference also has the type ``flow``.
sip-service Not used at present.
=========== ============

.. _call-struct-call-status:

Status
------
Call's current status (enum string). States only move forward, never backward.

=========== ===================
Status      Description
=========== ===================
dialing     The first status of an outgoing call. The system is dialing the destination.
ringing     The destination has confirmed the call is ringing. An incoming call starts in this status and stays in it until the flow answers it.
progressing The call has been answered. Both endpoints can hear each other and media is flowing.
terminating The system is ending the call. This occurs when the application hangs up or a flow action ends the call.
canceling   The call is being ended from the VoIPBin side before the destination answered. Only applies to outgoing calls.
hangup      The call has ended. This is the final state — no further changes are possible.
=========== ===================

**state diagram**

.. image:: _static/images/call_struct_status.png

.. _call-struct-call-direction:

Direction
---------
Call's direction (enum string).

=========== ============
Direction   Description
=========== ============
incoming    VoIPBin received the call (e.g., a PSTN caller dialing a VoIPBin number, or a registered phone dialing out).
outgoing    The call was initiated by VoIPBin (e.g., via ``POST /calls``).
=========== ============

.. _call-struct-call-hangupby:

Hangup by
---------
Which endpoint sent the hangup request first (enum string).

=========== ============
hangup by   Description
=========== ============
remote      The remote end (the other party) hung up the call first.
local       The local end (your application or flow action) hung up the call first.
=========== ============

.. _call-struct-call-hangupreason:

Hangup reason
-------------
The reason the call ended (enum string).

=========== ============
Reason      Description
=========== ============
normal      The call ended normally after being answered. An incoming call whose caller hangs up before the answer also has this reason.
failed      The call attempt did not reach the phone network. Network or routing failure.
busy        The destination is on another call.
cancel      An outgoing call was ended from the VoIPBin side before the destination answered.
timeout     The call reached the maximum duration of 1 hour. This limit cannot be changed.
noanswer    The destination did not answer before the ring timeout expired (the ``dial_timeout`` or the destination's own).
dialout     The outgoing call ended while dialing or ringing without a specific cause from the network.
amd         The Answering Machine Detection (AMD) action detected a voicemail and hung up the call according to your AMD settings.
=========== ============

.. _call-struct-call-metadata:

Call Metadata
-------------

The ``metadata`` field on a call is an internal-only key/value map populated by VoIPBin services during call setup and execution. Customers can **read** this field via ``GET https://api.voipbin.net/v1.0/calls/{id}`` and via call webhook events for calls they own, but they **cannot set** it on call creation — ``POST /calls`` does not accept a ``metadata`` parameter, and any such field in the request body is ignored.

The map is a JSON object of the form ``{"<key>": <value>}``. Keys not listed below are reserved for internal use and may appear or disappear without notice. Customers should only rely on the documented keys.

Supported keys
++++++++++++++

======================= ========================= ============
Key                     Type                      Description
======================= ========================= ============
route_provider_ids      Array of UUID             Ordered list of provider UUIDs to force routing through when placing the outgoing leg of a call. Set by internal admin test flows only; never populated for normal customer traffic. When present, VoIPBin attempts the listed providers in order and bypasses the default customer provider selection.
rtp_debug               Boolean                   When true, RTPEngine is capturing RTP traffic for this call for debugging. Inherited from the source customer or destination number metadata at call-creation time.
skip_source_validation  Boolean                   When true, VoIPBin uses the caller-supplied ``source`` address for the outgoing leg verbatim, skipping customer-ownership validation and the ``OutboundConfig`` default-source fallback. Set by internal admin test flows only, to preserve a source number a carrier has pre-authorized that is not owned by any VoIPBin customer. Never populated for normal customer traffic.
codecs                  String                    Comma-separated outbound codec preference for the call (e.g. ``PCMU,PCMA,G729``). When present, overrides the customer-level ``OutboundConfig`` codec setting for this call only. For a call to a SIP address, it is filled with the ``codecs`` of the :ref:`outbound config <outbound-config-overview>` of the customer when that is set. Not settable via ``POST /calls``.
push_ring_session_id    String (UUID)             Present on the call that a mobile app opened to answer an incoming call from a push notification. The value is the same as the ``cancel_key`` of that push notification, so the app can find its own call in ``GET https://api.voipbin.net/v1.0/service_agents/calls`` by an exact match. It is an identifier only and grants no access. Set at call-creation time by VoIPBin; not settable via ``POST /calls``.
======================= ========================= ============

.. note:: **AI Implementation Hint**

   Do not include a ``metadata`` field in the request body when calling ``POST https://api.voipbin.net/v1.0/calls``. The field is read-only from a customer's perspective and is managed entirely by VoIPBin's internal services. Treat ``metadata`` in API responses and webhook payloads as informational: use ``rtp_debug`` to surface RTP capture status in admin UIs, but do not depend on ``route_provider_ids`` or ``skip_source_validation`` being present, because they only appear on internal admin test calls. ``codecs`` appears on calls to SIP addresses when the outbound config has ``codecs``. The ``push_ring_session_id`` key is meant for the VoIPBin mobile app; other clients can ignore it.

