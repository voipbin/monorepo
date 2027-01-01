.. _call-troubleshooting:

Call Troubleshooting
====================

This guide helps you diagnose and resolve common call issues. Each problem includes symptoms, causes, and solutions.

.. note:: **AI Implementation Hint**

   When troubleshooting, always start by fetching the call details: ``GET /calls/{call-id}``. The ``status``, ``hangup_by``, ``hangup_reason``, and timestamp fields provide the primary diagnostic information. To see how far the flow of the call went, also check ``status``, ``current_action`` and ``executed_actions`` of ``GET /activeflows/{activeflow-id}``. The response has no error message.

Debugging Tools
---------------

Before troubleshooting, understand the tools available:

**API Endpoints for Debugging:**

.. code::

    Get call details:
    GET /calls/{call-id}

    Get activeflow status:
    GET /activeflows/{activeflow-id}

    Get recordings (use recording_ids from the call object):
    GET /recordings/{recording-id}

    List all recordings:
    GET /recordings

.. note:: **AI Implementation Hint**

   The ``call-id`` is a UUID returned when creating a call via ``POST /calls`` or from webhook events. The ``activeflow-id`` is obtained from the call's ``activeflow_id`` field. The ``recording-id`` is obtained from the call's ``recording_ids`` array. All debugging endpoints require an access key or the JWT of a customer admin or manager. An ordinary agent reads its own calls with ``GET /service_agents/calls/{call-id}``.

**WebSocket for Real-time Monitoring:**

.. code::

    Connect:
    wss://api.voipbin.net/v1.0/ws?token=<token>

    Subscribe to all call, recording and transcribe events:
    {
        "type": "subscribe",
        "topics": [
            "customer_id:<your-id>:call",
            "customer_id:<your-id>:recording",
            "customer_id:<your-id>:transcribe"
        ]
    }

    Events you'll receive:
    - call_created
    - call_ringing
    - call_progressing
    - call_hangup
    - recording_started / recording_finished
    - transcribe_created / transcribe_done / transcribe_failed

Call Never Connects
-------------------

**Symptom:** Call status goes directly from ``dialing`` to ``hangup``. The ``hangup_reason`` is ``failed``. No ringing ever occurred (``tm_ringing`` is absent from the response).

If ``POST /calls`` with one destination returns a ``4xx`` error, the call was refused and no call exists. After a ``5xx`` error, such as ``503 REQUEST_TIMEOUT``, or any error of a request with several destinations, a call can exist: check with ``GET /calls`` before you send the request again. Read the ``reason`` of the error: Causes 1 to 3 are such cases, and :ref:`the error reference <error-reason-catalog>` lists all reasons. When only some of the destinations are refused, the request succeeds and the refused ones are missing from ``calls``.

**Diagnostic API call:**

.. code::

    GET /calls/{call-id}

    Look for:
    {
      "status": "hangup",
      "hangup_reason": "failed",
      "hangup_by": "remote"
      // "tm_ringing" is absent -- the destination never rang
    }

**Cause 1: Invalid Phone Number Format**

.. code::

    Problem:
    "+1 555-123-4567" (has spaces/dashes)
    POST /calls returns 403 DESTINATION_NOT_WHITELISTED, because
    the country of the number cannot be found. The same error is
    returned when the country is not in destination_whitelist of
    GET /outbound_config, which is empty by default.

    Fix:
    "+15551234567" (E.164 format, digits only after +)

**Cause 2: Number Not Provisioned or Invalid Type**

.. code::

    Problem:
    Source number not in your account, or is a virtual number.
    POST /calls returns 403 SOURCE_NOT_OWNED, 400 SOURCE_REQUIRED
    (no source) or 409 DEFAULT_SOURCE_INVALID.

    Diagnostic:
    GET /numbers
    Verify the source number appears in the response with:
    - type: "normal" (not "virtual")
    - status: "active"

    Fix:
    Use a normal, active number of your own. Virtual numbers
    cannot be used as the source for outgoing PSTN calls.
    On a self-hosted installation, register a number you have at
    your carrier:
    docker exec voipbin-number-mgr /app/bin/number-control number register \
      --customer-id <customer-id> --number <number in E.164>

    If you created the customer after the guided install, do
    the three steps of "Customers of a self-hosted
    installation" in the Billing Account overview too. On the
    Free plan, the number is removed about 28 days after the
    registration.

    Instead of registering a number, you can buy one via
    POST /numbers when a number provider is configured.

    If the source fails validation, VoIPBin falls back to the
    OutboundConfig's ``default_outgoing_source_number_id``. If
    that field is not set (uuid.Nil), the call is rejected.

    To configure the default outgoing source number, update
    your OutboundConfig:
    PUT https://api.voipbin.net/v1.0/outbound_config
    { "default_outgoing_source_number_id": "<number-uuid>" }

**Cause 3: Insufficient Balance**

.. code::

    Problem:
    Account balance too low for call. POST /calls returns
    402 INSUFFICIENT_BALANCE and no call is created.

    Diagnostic:
    GET /billing_account
    Check balance_token.

    Fix:
    Virtual number calls and calls to extensions work again after
    the monthly token refill (tm_next_topup). PSTN calls do not use
    tokens: run VoIPBin on your own server for them. On a
    self-hosted installation, the operator changes the plan of the
    customer.

See :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`.

**Cause 4: Carrier Rejection**

.. code::

    Problem:
    Destination carrier rejected the call.

    Symptoms:
    - Works to some numbers, not others
    - Specific area codes fail
    - A call that the carrier rejects has the hangup_reason
      "noanswer", not "failed", and no other route is tried

    Fix:
    Contact support with the call-id for investigation.
    Try alternate routes if available.

Source Number / Caller ID Issues
---------------------------------

**Symptom:** Outgoing PSTN call shows "Anonymous" caller ID, or shows a different number than the one provided in ``source.target``.

**Diagnostic API call:**

.. code::

    GET /calls/{call-id}

    Check the source field in the response:
    {
      "source": {
        "type": "tel",
        "target": "anonymous",
        "target_name": "Anonymous"
      }
    }

    If target is "anonymous", the call leg used anonymous caller ID
    (e.g., a non-PSTN leg that skipped source validation, or a PSTN
    call from before the OutboundConfig migration). For new PSTN calls
    with no valid source and no OutboundConfig default, the call is
    now rejected instead.

.. note::

   A call whose caller ID was hidden with ``anonymous`` (``"yes"``, or ``"auto"``
   inheriting the privacy request of the incoming call) keeps the real number in
   ``source.target``. The API does not show whether it was hidden. If the called
   party saw "Anonymous", check the ``anonymous`` option and the ``Privacy`` header
   of the incoming call (see :ref:`Anonymous Caller ID <call-overview-anonymous>`).

**Cause 1: Source Number Not in E.164 Format**

.. code::

    Problem:
    Source does not start with "+" (e.g., "15551234567").

    Fix:
    Always use E.164 format: "+15551234567".

**Cause 2: Source is a Virtual Number**

.. code::

    Problem:
    Source number exists in your account but has type "virtual".
    Only "normal" type numbers can be used as source for PSTN calls.

    Diagnostic:
    GET /numbers
    Find the number and check its "type" field.

    Fix:
    Use a number with type: "normal" and status: "active".

**Cause 3: Source Number Not Owned by Customer**

.. code::

    Problem:
    The E.164 number is not in the customer's account or
    has been deleted.

    Diagnostic:
    GET /numbers
    Verify the source number appears with status: "active".

    Fix:
    Use a number of your own. On a self-hosted installation,
    register the number of your carrier (see Cause 2 of the
    previous section).

**Cause 4: Default Number Fallback**

.. code::

    If the source fails validation, VoIPBin checks the customer's
    OutboundConfig for ``default_outgoing_source_number_id``.

    If set: The call uses that number as caller ID (after re-validation
            against ``GET /numbers`` filters: customer-owned, normal,
            active, not soft-deleted).
    If unset (uuid.Nil) or the validated number is no longer valid:
            The call is rejected with no fallback.

    To configure the default:
    PUT https://api.voipbin.net/v1.0/outbound_config
    {
      "default_outgoing_source_number_id": "<number-uuid>"
    }

    The number-uuid must be from GET /numbers (an active
    normal number you own). The default is re-validated at
    call time, so a number that was valid when configured but
    later released or deactivated will fail.

.. note:: **AI Implementation Hint**

   When a user reports unexpected caller ID behavior, check three things: (1) the source number format (must be E.164 with ``+``), (2) the number type via ``GET https://api.voipbin.net/v1.0/numbers`` (must be ``normal``, not ``virtual``), and (3) whether the customer's OutboundConfig has ``default_outgoing_source_number_id`` set, via ``GET https://api.voipbin.net/v1.0/outbound_config`` (which returns the customer's OutboundConfig). Non-PSTN calls (SIP, extension) skip source validation entirely and always use the provided source.

Call Rings But No Answer
------------------------

**Symptom:** Call reaches ``ringing`` status, then hangs up. The ``hangup_reason`` is ``noanswer`` or ``dialout``.

**Understanding the reason:**

.. code::

    "noanswer":
    +------------------------------------------+
    | Nobody answered before the ring time     |
    | ended: your dial_timeout, or the         |
    | destination's own timeout.               |
    +------------------------------------------+

    "dialout":
    +------------------------------------------+
    | The call ended while dialing or ringing  |
    | without a specific cause from the        |
    | network.                                 |
    +------------------------------------------+

**Fix for "noanswer":**

.. code::

    This is expected behavior when nobody answers.
    - Consider using AMD to detect voicemail and leave a message
    - Implement retry logic in your application
    - Use groupcall with multiple destinations for fallback
    - If the call stops ringing too early, set a longer dial_timeout:

    POST /calls
    {
      "dial_timeout": 90000,
      "destinations": [...]
    }

``dial_timeout`` is in **milliseconds**. ``0`` or omitted uses the default of 60000 ms (60 seconds), otherwise the value
must be between 5000 and 120000. A value outside of this range is rejected with ``400`` and the reason
``INVALID_DIAL_TIMEOUT``. A value that is not a whole second is rounded up to the next second. If the call is retried on
another route for another reason, the new attempt rings with the same value.

Call Answers But No Audio
-------------------------

**Symptom:** Call reaches ``progressing`` status. One or both parties cannot hear each other. Call may disconnect after silence.

**Diagnostic API call:**

.. code::

    GET /calls/{call-id}

    Check these fields:
    - status: should be "progressing"
    - mute_direction: should be missing (missing = not muted)

**Cause 1: NAT/Firewall Issues (WebRTC)**

.. code::

    Symptoms:
    - WebRTC call connects (signaling OK)
    - No audio in either direction

    Fix:
    - Allow outbound UDP to ports 20000-30000 in the client firewall.
      VoIPBin does not provide a TURN server
    - Verify ICE gathering completes
    - Test with a different network

**Cause 2: Codec Mismatch**

.. code::

    Symptoms:
    - SIP call connects
    - RTP flows but audio is garbled or silent

    Fix:
    VoIPBin auto-transcodes between codecs, but check
    endpoint codec configuration if using SIP trunking.

**Cause 3: Hold State Stuck**

.. code::

    Symptoms:
    - Call was working, then went silent
    - One party can hear, other cannot

    Diagnostic:
    GET /calls/{call-id}
    {
      "mute_direction": "both"
    }
    The response does not show whether the call is on hold.

    Fix (unhold the call):
    DELETE /calls/{call-id}/hold

    Fix (unmute the call, the JSON body is required):
    DELETE /calls/{call-id}/mute
    {
      "direction": "both"
    }

.. note:: **AI Implementation Hint**

   For WebRTC no-audio issues, the problem is almost always network-related (firewall, NAT). Check the browser's developer console for ICE connection state errors. For SIP calls with one-way audio, the issue is typically NAT -- the RTP packets are being sent to the wrong IP address. VoIPBin's RTPEngine handles most NAT traversal automatically.

Flow Actions Not Executing
--------------------------

**Symptom:** Call answers but expected TTS/media does not play. Actions seem to be skipped.

**Diagnostic API call:**

.. code::

    GET /activeflows/{activeflow-id}

    Look at how far the flow went:
    {
      "status": "ended",
      "current_action": {
        "id": "<action-id>",
        "type": "talk",
        ...
      },
      "executed_actions": [...]
    }

    The response has no error message. "current_action" is the
    last action that was started, and "executed_actions" lists
    the actions before it. While a call is in a queue, actions are
    added only while the list has fewer than 100 entries.

**Cause 1: Actions Start Before the Answer**

.. code::

    Problem:
    Actions execute before the destination answers.

    With "early_execution": true in a "call" action, the flow of
    the new call starts when the call starts ringing (before
    200 OK). The call may not be ready for audio.

    Fix:
    Remove early_execution from the "call" action (default false).
    POST /calls has no such option: its flow always starts after
    the call is answered.

**Cause 2: Action Errors**

.. code::

    Problem:
    An action fails.
    - An action that works on the audio of the call, such as talk,
      play or recording_start, is skipped and the flow goes on
      with the next action.
    - An action that controls the flow or connects the call, such
      as branch, goto, connect, queue_join or ai_talk, ends the
      flow, and the call is hung up.

    Diagnostic:
    GET /activeflows/{activeflow-id}

    Fix:
    Find the action in current_action or executed_actions.
    Verify action configuration (correct fields, valid IDs).

**Cause 3: Missing Action IDs for Branching**

.. code::

    Problem:
    Branch targets an action ID that does not exist. The flow
    ends at the branch and the call is hung up.

    Example:
    {
      "type": "branch",
      "option": {
        "target_ids": {
          "1": "00000009-0000-4000-8000-000000000009"
        }
      }
    }

    Fix:
    Verify all target_ids and default_target_id match an action
    "id" (UUID) in the same flow.
    Use GET /flows/{flow-id} to inspect the flow definition.

.. note:: **AI Implementation Hint**

   If flow actions are not executing at all, verify that the call has a ``flow_id`` set (not ``00000000-0000-0000-0000-000000000000``). For outbound calls, you must either provide ``actions`` inline in ``POST /calls`` or reference an existing flow via ``flow_id``. For inbound calls, the flow is determined by the phone number configuration -- check ``GET /numbers/{number-id}`` for the ``call_flow_id`` assignment.

Webhooks Not Received
---------------------

**Symptom:** No webhooks arrive at your endpoint, or only some webhooks arrive.

**Diagnostic steps:**

.. code::

    1. Verify webhook configuration on your customer profile:
    GET /customer

    Check the webhook_method and webhook_uri fields:
    {
      "webhook_method": "POST",
      "webhook_uri": "https://your-server.com/webhook"
    }

    If webhook_uri is empty, webhooks are not configured.
    Update via PUT /customer with webhook_method and webhook_uri.

**Cause 1: Endpoint not accessible**

.. code::

    Symptoms:
    - No request arrives at your server
    - VoIPBin has no API that shows the delivery result, so check
      the access log of your server

    Fix:
    - Use a public address. A URL that resolves to a private or
      reserved IP address is never called
    - Allow requests from the internet in your firewall, and check
      the X-VoIPBIN-Signature header to accept only VoIPBin
    - Use valid SSL certificate (self-signed certs are rejected)
    - Ensure your endpoint returns HTTP 200 OK

**Cause 2: Endpoint too slow**

.. code::

    Symptoms:
    - No response starts within 15 seconds
    - VoIPBin retries, causing duplicate deliveries

    Fix:
    - Return HTTP 200 immediately
    - Process the webhook payload asynchronously
    - Use a message queue (e.g., SQS, RabbitMQ) for processing

**Cause 3: Webhook not configured on customer profile**

.. code::

    Symptoms:
    - No webhooks received at all

    Diagnostic:
    GET /customer
    Check that webhook_method is "POST" and webhook_uri
    is set to your endpoint URL.

    Fix:
    PUT /customer
    {
      "webhook_method": "POST",
      "webhook_uri": "https://your-server.com/webhook"
    }

.. note:: **AI Implementation Hint**

   VoIPBin tries again only if no response starts within 15 seconds, the connection fails, or your endpoint returns a ``5xx`` status, up to 3 attempts in total. If all attempts fail, the event is dropped. Always return HTTP 200 immediately and process asynchronously. Webhook configuration is managed via the customer profile: use ``GET /customer`` to check ``webhook_method`` and ``webhook_uri``, and ``PUT /customer`` to update them. VoIPBin sends all event types to your configured endpoint -- there is no per-event subscription.

Recording Issues
----------------

**Symptom:** Recording not found, recording is empty or truncated, or recording URL does not work.

**Diagnostic API call:**

.. code::

    GET /calls/{call-id}
    Check the recording_ids array. It is missing from the
    response when the call has no recording.

**Cause 1: Recording Not Created**

.. code::

    Symptoms:
    - recording_ids array is missing

    Possible reasons:
    - recording_start action not in flow
    - Call hung up before recording started
    - The recording action failed, for example because another
      recording was running or the balance was too low. The flow
      goes on with the next action

    Fix:
    Verify flow has recording_start action.
    Check executed_actions of GET /activeflows/{activeflow-id}
    to see whether the action was reached.

**Cause 2: Recording Empty (duration 0)**

.. code::

    Symptoms:
    - Recording exists but its audio is empty or silent. The
      recording has no duration field: compare tm_start and tm_end

    Possible reasons:
    - Call ended right after the recording started
    - Audio not flowing during recording (call on mute)

    Fix:
    Place recording_start early in the flow action list.
    Verify call had audio (not on mute/hold).

**Cause 3: Recording URL Returns 403**

.. code::

    Symptoms:
    - GET /recordingfiles/{recording-id} redirects to a signed URL
    - Downloading the URL later fails with HTTP 403

    Cause:
    Signed URLs expire after 24 hours.

    Fix:
    Call the endpoint again to get a fresh URL:
    GET /recordingfiles/{recording-id}

.. note:: **AI Implementation Hint**

   Recording upload to cloud storage is asynchronous. The files are stored shortly after the recording ends. Wait for the ``recording_finished`` event, or poll ``GET /recordings/{recording-id}`` until ``status`` is ``ended``. The files are stored shortly after that. Then call ``GET /recordingfiles/{recording-id}``, which redirects to a signed URL of a ZIP file. If the ZIP file is empty or a file is missing, wait a few seconds and call the endpoint again. Recordings have no automatic expiry.

Transfer Problems
-----------------

**Symptom:** Transfer fails, caller dropped during transfer, or consult call does not connect.

**Diagnostic steps:**

A transfer cannot be looked up after it is created, and no event is sent for the transfer itself. Check the response of ``POST /transfers``, and then the groupcall that rings the transferee. Reading groupcalls and other parties' calls needs an access key or a customer admin or manager; an ordinary agent cannot do it.

.. code::

    1. Check the response of POST /transfers.
       If the request failed, there is no groupcall to check.
       - Attended: the transferer and the caller stay connected.
       - Blind: the transferer may already be disconnected.
       A common cause is an extension that has no registered
       phone and no app to ring.

    2. Check the groupcall with the groupcall_id of the response:
       GET /groupcalls/{groupcall_id}
       - status:         "progressing" while it rings and during
                         the call, "hangingup" while the calls
                         are being ended, "hangup" when it is over
       - answer_call_id: all zeros until the transferee answers
       - call_ids:       the calls to the transferee
       - groupcall_ids:  if not empty, check each of these
                         groupcalls in the same way. If one stays
                         "not found" after a few seconds, its
                         destination has no phone that could be
                         rung. The app may still ring (see below)

    3. Check why a call to the transferee ended:
       GET /calls/{call_id}
       - hangup_reason:  for example "busy" or "noanswer"
       - Not found:      if it stays so after a few seconds, the
                         call was refused before it was created,
                         for example because the destination
                         country is not allowed

If ``call_ids`` stays missing in the groupcall and in all nested groupcalls after a few seconds, no phone was rung. While the groupcall is ``progressing``, the app may still be ringing by push (see :ref:`Ringing the app by push <call-groupcall-push>`). When it is ``hangup``, the app did not answer or there was nothing to ring.

To follow the transfer without polling, use the webhook events ``groupcall_progressing`` (the transferee answered) and ``groupcall_hangup`` (the calls to the transferee are over). Use only the events whose ``data.id`` is the ``groupcall_id`` of the response, because nested groupcalls send the same events with their own IDs.

**Cause 1: Blind Transfer Fails**

.. code::

    Symptoms:
    - Caller disconnected during transfer

    Possible reasons:
    - Transfer destination busy, unavailable or not answering
    - The caller's flow has no action after the one that
      connected the call

    Fix:
    Use attended transfer for important calls.
    If a flow connected the caller, you can add an action after
    the connecting action, for example a short message. The
    caller's call continues there when nobody answers. The same
    action also runs after a normal conversation when the other
    party hangs up first, so choose one that fits both cases.

**Cause 2: Attended Transfer - Consult Fails**

.. code::

    Symptoms:
    - Agent A cannot reach Agent B

    Diagnostic:
    Follow the diagnostic steps above.

    Fix:
    Verify the transferee address is correct and reachable.
    Wait until the first groupcall is "hangup" and Agent A and
    the caller can talk again, then create a new transfer with
    a different destination.

**Cause 3: Caller Does Not Hear Hold Music During Transfer**

.. code::

    Symptoms:
    - Hold music not playing during transfer

    Possible reasons:
    - The transfer is blind. The caller hears ringing, not music.
    - The caller's call was put on hold separately

    Fix:
    Do not hold the caller before a transfer. An attended transfer
    starts the music and mutes the caller, and undoes both when the
    transfer ends. It does not remove a hold you set yourself:
    DELETE /calls/{call-id}/hold

.. note:: **AI Implementation Hint**

   Transfers are initiated via ``POST /transfers`` with ``transferer_call_id`` (UUID, obtained from ``GET /calls``) and ``transferee_addresses`` in the request body. The ``transfer_type`` field specifies ``attended`` or ``blind``. Keep the ``groupcall_id`` (UUID) of the response: you need it to check the transfer later, with ``GET /groupcalls/{id}`` or the groupcall webhook events. If the transferee does not answer a blind transfer, the caller's call continues with the next action of its flow if it has one, and is disconnected otherwise. For critical calls, always prefer attended transfer.

Queue Problems
--------------

**Symptom:** Calls not distributed to agents, long wait times, or agents not receiving calls.

**Diagnostic API calls:**

.. code::

    Check queue status:
    GET /queues/{queue-id}
    {
      "wait_queuecall_ids": ["uuid-1", "uuid-2"]
      // "service_queuecall_ids" is missing when it is empty
    }

    Check agent status:
    GET /agents
    Verify agents have status: "available"

**Cause 1: No Available Agents**

.. code::

    Symptoms:
    - service_queuecall_ids is missing
    - wait_queuecall_ids is growing

    Possible reasons:
    - All agents in "busy" or "offline" status
    - Agents do not share a tag with the queue
    - Agent status not updated after previous call. It becomes
      "busy" when the agent answers and does not go back by itself

    Fix:
    Verify agent status via GET /agents.
    Ensure agents set their status to "available" after calls.

**Cause 2: Calls Timing Out in Queue**

.. code::

    Symptoms:
    - Calls leave the queue after a short wait (queuecall "abandoned")
    - The call continues with the action after queue_join, or the flow
      ends if there is none

    Diagnostic:
    GET /queues/{queue-id}
    {
      "wait_timeout": 30000,
      "service_timeout": 60000
    }

    Fix:
    Increase wait_timeout (measured from the moment the call entered the
    queue) to give agents more time to answer:
    PUT /queues/{queue-id}
    {
      "wait_timeout": 300000
    }
    To handle a timed out call (for example, voicemail), add actions after
    queue_join in the calling flow.

.. note:: **AI Implementation Hint**

   The ``queue-id`` is a UUID obtained from ``GET /queues``. The ``wait_flow_id`` of a queue must reference a valid flow (obtained from ``GET /flows``); it is played while the caller waits. Set the status of an agent with ``PUT /agents/{agent-id}/status``; an agent sets its own with ``PUT /service_agents/me/status``. Common agent statuses are ``available``, ``busy``, ``away``, and ``offline``.

Error Reference
---------------

**Hangup Reason Quick Reference:**

.. code::

    +----------------+----------------------------------+------------------------+
    | Reason         | Meaning                          | Action                 |
    +----------------+----------------------------------+------------------------+
    | normal         | Call completed successfully      | No action needed       |
    | failed         | Network/routing failure          | Check number, routes   |
    | busy           | Destination busy                 | Retry later            |
    | noanswer       | No answer before timeout         | Check dial_timeout     |
    | cancel         | Outgoing call ended by VoIPBin   | No action needed       |
    |                | side before the answer           |                        |
    | dialout        | No specific cause while dialing  | Retry, check number    |
    | timeout        | Max call duration (1h) reached   | Fixed limit            |
    | amd            | Answering machine detected       | Expected behavior      |
    +----------------+----------------------------------+------------------------+

.. note:: **AI Implementation Hint**

   The ``hangup_reason`` field is the most important diagnostic field. ``failed`` means the call never reached the phone network because of a network or routing failure. For a ``tel`` or ``sip`` destination, a wrong number format, a source number that is not yours or a low balance does not create a call: ``POST /calls`` returns an error instead. For an extension or an agent, ``POST /calls`` can return ``200`` with a groupcall that then ends without a call, for example when the balance is low. ``noanswer`` means nobody picked up before the ``dial_timeout`` or the destination's timeout. ``dialout`` means the call ended without a specific cause while dialing or ringing. ``cancel`` means an outgoing call was ended from the VoIPBin side before it was answered. ``amd`` means voicemail was detected and your AMD settings triggered a hangup.

**HTTP Error Codes:**

.. code::

    +------+----------------------------------+-------------------------------+
    | Code | Meaning                          | Fix                           |
    +------+----------------------------------+-------------------------------+
    | 400  | Invalid request format           | Check request body JSON       |
    |      |                                  | and required fields           |
    +------+----------------------------------+-------------------------------+
    | 401  | Authentication failed            | Check JWT token or access key |
    |      |                                  | is valid and not expired      |
    +------+----------------------------------+-------------------------------+
    | 402  | Balance too low                  | Check GET /billing_account    |
    |      | (INSUFFICIENT_BALANCE)           |                               |
    +------+----------------------------------+-------------------------------+
    | 403  | Permission denied                | Check account permissions     |
    |      |                                  | and resource ownership        |
    +------+----------------------------------+-------------------------------+
    | 404  | Resource not found               | Verify the UUID exists via    |
    |      |                                  | the corresponding GET endpoint|
    +------+----------------------------------+-------------------------------+
    | 409  | Conflict (e.g., call ended, no   | Read the reason; re-fetch the |
    |      | route for the destination)       | resource before trying again  |
    +------+----------------------------------+-------------------------------+
    | 429  | Rate limit exceeded              | Slow down requests; implement |
    |      |                                  | exponential backoff           |
    +------+----------------------------------+-------------------------------+
    | 500  | Server error                     | Contact support with the      |
    |      |                                  | request ID from the response  |
    +------+----------------------------------+-------------------------------+
    | 503  | A required service is not        | Try again later. For a create |
    |      | available                        | request, first check with GET |
    |      |                                  | whether it was created        |
    +------+----------------------------------+-------------------------------+

.. note:: **AI Implementation Hint**

   Almost every error response has a ``reason`` code and a ``message``. A ``400`` does not always name the invalid field. For HTTP 404, always verify the resource ID by calling the corresponding list endpoint first (e.g., ``GET /calls`` to verify a call-id exists before operating on it). For HTTP 429, wait for the number of seconds in the ``Retry-After`` response header. For HTTP 500, include the ``x-request-id`` response header when contacting support.

Getting Help
------------

If issues persist after troubleshooting, see :ref:`Support <support>` for contact information and additional resources.
