.. _flow-debugging:

Flow Debugging and Troubleshooting
==================================

This section provides tools and techniques for debugging flow execution issues.

Prerequisites
+++++++++++++

Before debugging, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`).
* The call ID (UUID) or activeflow ID (UUID) of the session you want to debug. Obtain from ``GET /calls`` or ``GET /activeflows``.
* (Optional) A webhook endpoint (e.g., https://webhook.site) to receive real-time flow events for monitoring.

.. note:: **AI Implementation Hint**

   The most common debugging path is: (1) Find the call via ``GET /calls``. The list has no filter for a phone number or a time range, so page through it with ``page_size`` and ``page_token``. (2) Take ``activeflow_id`` from the call and get the activeflow via ``GET /activeflows/{activeflow_id}``. (3) Check ``status``, ``current_action`` and ``executed_actions`` to understand where execution stopped. (4) Read ``GET /aggregated-events?call_id={call-id}`` for the event history. No endpoint returns the variables of an activeflow. The options in ``executed_actions`` show the values after substitution, and a ``webhook_send`` action can send a variable to your server.

Debugging Tools
---------------

VoIPBin provides several tools for debugging flows:

.. code::

    Available Debugging Resources:

    +------------------------------------------------------------------+
    |                     API Endpoints                                |
    +------------------------------------------------------------------+
    | GET /v1.0/activeflows                                            |
    |   List all activeflow instances for your account                 |
    |                                                                  |
    | GET /v1.0/activeflows/{id}                                       |
    |   Get detailed state of a specific activeflow                    |
    |                                                                  |
    | GET /v1.0/aggregated-events?activeflow_id={id}                   |
    |   Get the events of an activeflow (or use call_id={call-id})     |
    |                                                                  |
    | GET /v1.0/calls/{id}                                             |
    |   Get call details including activeflow_id and current action    |
    +------------------------------------------------------------------+

    +------------------------------------------------------------------+
    |                     Webhooks                                     |
    +------------------------------------------------------------------+
    | activeflow_created     | When a new activeflow starts            |
    | activeflow_updated     | When the action or status changes       |
    | activeflow_deleted     | When an activeflow is deleted           |
    | call_progressing       | When the call is answered               |
    +------------------------------------------------------------------+


Examining Activeflow State
--------------------------

Use the API to inspect activeflow execution:

.. code::

    Get Activeflow Details:

    Request:
    GET /v1.0/activeflows/abc-123-def

    Response:
    {
      "id": "abc-123-def",
      "customer_id": "cust-456",
      "flow_id": "flow-789",
      "status": "running",
      "reference_type": "call",
      "reference_id": "call-xyz",
      "reference_activeflow_id": "00000000-0000-0000-0000-000000000000",
      "on_complete_flow_id": "00000000-0000-0000-0000-000000000000",
      "current_action": {
        "id": "action-456",
        "type": "digits_receive",
        "option": {
          "duration": 5000,
          "length": 1
        }
      },
      "forward_action_id": "00000000-0000-0000-0000-000000000000",
      "executed_actions": [
        ...
      ],
      "tm_create": "2024-01-15T10:30:00Z",
      "tm_update": "2024-01-15T10:30:45Z",
      "tm_delete": null
    }

    Key fields to examine:
    +------------------------------------------------------------------+
    | status             | running or ended                            |
    | current_action     | Which action is the cursor pointing to?     |
    | executed_actions   | Which actions have already run?             |
    | forward_action_id  | Which action is set to run next, if any?    |
    +------------------------------------------------------------------+


Common Issues and Solutions
---------------------------

Flow Never Starts
+++++++++++++++++

.. code::

    Problem: Call connects but no flow actions execute

    Diagnostic Steps:
    +------------------------------------------------------------------+
    | 1. Check if flow is attached to the number                       |
    |    GET /v1.0/numbers/{number-id}                                 |
    |    Look for: call_flow_id field                                  |
    +------------------------------------------------------------------+
    | 2. Check if activeflow was created                               |
    |    GET /v1.0/calls/{call-id}                                     |
    |    Then GET /v1.0/activeflows/{activeflow_id}                    |
    |    Ended with only the start action in executed_actions:         |
    |    the number has no flow or the flow has no actions             |
    |    No call record at all: the flow could not be started          |
    +------------------------------------------------------------------+
    | 3. Check flow definition exists                                  |
    |    GET /v1.0/flows/{flow-id}                                     |
    |    If 404: flow was deleted                                      |
    +------------------------------------------------------------------+

    Common Causes:
    +------------------------------------------------------------------+
    | - Number not linked to a flow                                    |
    | - Flow ID is invalid or deleted                                  |
    | - Flow actions array is empty                                    |
    | - Customer billing issue blocking execution                      |
    +------------------------------------------------------------------+


Flow Stops Unexpectedly
+++++++++++++++++++++++

.. code::

    Problem: Flow stops in the middle without completing

    Diagnostic Steps:
    +------------------------------------------------------------------+
    | 1. Check activeflow status                                       |
    |    GET /v1.0/activeflows/{id}                                    |
    |    Look at: status and current_action                            |
    +------------------------------------------------------------------+
    | 2. Check call status                                             |
    |    GET /v1.0/calls/{call-id}                                     |
    |    If hangup_reason present: call ended                          |
    +------------------------------------------------------------------+
    | 3. Count the entries in executed_actions                         |
    |    If near 100: hit execution limit                              |
    |    A call that waited in a queue can have 100 entries without    |
    |    hitting it: most wait flow actions do not count               |
    +------------------------------------------------------------------+

    Common Causes:
    +------------------------------------------------------------------+
    | - Caller hung up (check call.hangup_reason)                      |
    | - Hit execution limit (count executed_actions; not reliable for  |
    |   a call that waited in a queue)                                 |
    | - Invalid action in flow (skipped, flow ended)                   |
    | - Infinite loop triggered safety stop                            |
    +------------------------------------------------------------------+


Branch Not Working
++++++++++++++++++

.. note:: **AI Implementation Hint**

   Branch matching is **exact string comparison** and case-sensitive. The most common cause of branch failures is that ``digits_receive`` with a ``key`` terminator (e.g., ``#``) includes the terminator in the ``voipbin.call.digits`` variable. For example, if the user presses ``1#``, the variable value is ``1#``, which does not match a ``target_ids`` key of ``"1"``. Either remove the ``key`` parameter or account for the terminator in your target keys.

.. code::

    Problem: Branch always goes to default or wrong target

    Diagnostic Steps:
    +------------------------------------------------------------------+
    | 1. Check the variable value                                      |
    |    Add a webhook_send action before the branch and send          |
    |    "${voipbin.call.digits}" to your server. The branch action    |
    |    clears its variable, so read the value before the branch.     |
    +------------------------------------------------------------------+
    | 2. Compare with branch targets                                   |
    |    The value must EXACTLY match a target_ids key                 |
    +------------------------------------------------------------------+

    Example Debug:
    +------------------------------------------------------------------+
    | Branch action:                                                   |
    | {                                                                |
    |   "type": "branch",                                              |
    |   "option": {                                                    |
    |     "variable": "voipbin.call.digits",                           |
    |     "target_ids": {                                              |
    |       "1": "<UUID of action A>",                                 |
    |       "2": "<UUID of action B>"                                  |
    |     }                                                            |
    |   }                                                              |
    | }                                                                |
    |                                                                  |
    | Variable value: "1#"                                             |
    |                                                                  |
    | Problem: "1#" != "1"                                             |
    | The # terminator was included in the digit string                |
    +------------------------------------------------------------------+

    Common Causes:
    +------------------------------------------------------------------+
    | - Variable contains extra characters (whitespace, terminators)   |
    | - Variable name is misspelled                                    |
    | - Variable was never set (action didn't execute)                 |
    | - Case sensitivity (variable values are case-sensitive)          |
    +------------------------------------------------------------------+


Talk Action Not Playing
+++++++++++++++++++++++

.. code::

    Problem: Talk action executes but no audio heard

    Diagnostic Steps:
    +------------------------------------------------------------------+
    | 1. Check call state when talk executes                           |
    |    talk answers the call if it is not answered yet               |
    +------------------------------------------------------------------+
    | 2. Check the call did not end before talk                        |
    |    GET /v1.0/calls/{call-id}, look at: status, hangup_reason     |
    | 3. Check language parameter                                      |
    |    Must be valid BCP47 code (en-US, not english)                 |
    +------------------------------------------------------------------+

    Common Causes:
    +------------------------------------------------------------------+
    | - Invalid language code                                          |
    | - Call already ended                                             |
    | - Empty text string                                              |
    | - Invalid SSML syntax                                            |
    +------------------------------------------------------------------+


Digits Not Received
+++++++++++++++++++

.. code::

    Problem: digits_receive action never captures input

    Diagnostic Steps:
    +------------------------------------------------------------------+
    | 1. Check if any digits were captured                             |
    |    Send "${voipbin.call.digits}" with a webhook_send action      |
    |    placed right after digits_receive                             |
    +------------------------------------------------------------------+
    | 2. Check duration parameter                                      |
    |    Is it long enough for user to respond?                        |
    +------------------------------------------------------------------+
    | 3. Check if previous audio completed                             |
    |    digits_receive starts after previous action                   |
    +------------------------------------------------------------------+

    Configuration Check:
    +------------------------------------------------------------------+
    | {                                                                |
    |   "type": "digits_receive",                                      |
    |   "option": {                                                    |
    |     "duration": 5000,    <- 5 seconds, is this enough?           |
    |     "length": 1,         <- Expecting 1 digit                    |
    |     "key": "#"           <- Terminate on # key                   |
    |   }                                                              |
    | }                                                                |
    +------------------------------------------------------------------+

    Common Causes:
    +------------------------------------------------------------------+
    | - Duration too short for user to respond                         |
    | - Caller pressed wrong key (DTMF vs voice input)                 |
    | - Phone doesn't support DTMF tones                               |
    | - Audio codec incompatibility stripping DTMF                     |
    +------------------------------------------------------------------+


Connect Action Failing
++++++++++++++++++++++

.. code::

    Problem: Connect action doesn't reach destination

    Diagnostic Steps:
    +------------------------------------------------------------------+
    | 1. Check the outbound call status                                |
    |    GET /v1.0/calls/{call-id}, look at: chained_call_ids          |
    |    Then GET /v1.0/calls/{chained-call-id} for each of them       |
    +------------------------------------------------------------------+
    | 2. Check destination format                                      |
    |    Must be E.164 format (+15551234567)                           |
    +------------------------------------------------------------------+
    | 3. Check source number                                           |
    |    Must be a number you own or have permissions to use           |
    +------------------------------------------------------------------+

    Common Causes:
    +------------------------------------------------------------------+
    | - Invalid destination phone number format                        |
    | - Source number not in your account                              |
    | - Destination is blocking calls                                  |
    | - Carrier routing issue                                          |
    | - Account doesn't have outbound calling enabled                  |
    +------------------------------------------------------------------+


Variables Not Substituting
++++++++++++++++++++++++++

.. code::

    Problem: A variable is empty or ${variable} appears literally in output

    Diagnostic Steps:
    +------------------------------------------------------------------+
    | 1. Check the variable was set before this action                 |
    |    An unknown variable is replaced with an empty string          |
    +------------------------------------------------------------------+
    | 2. Check variable name spelling                                  |
    |    Variable names are case-sensitive                             |
    +------------------------------------------------------------------+
    | 3. Check syntax                                                  |
    |    Must be ${name} not $name or {name}                           |
    +------------------------------------------------------------------+

    Example:
    +------------------------------------------------------------------+
    | Correct:   "${customer.name}"     -> "John Smith"                |
    | Wrong:     "$customer.name"       -> "$customer.name"            |
    | Wrong:     "{customer.name}"      -> "{customer.name}"           |
    | Wrong:     "${Customer.Name}"     -> "" (wrong case)             |
    +------------------------------------------------------------------+


Queue Join Not Working
++++++++++++++++++++++

.. code::

    Problem: Caller joins queue but never gets connected to agent

    Diagnostic Steps:
    +------------------------------------------------------------------+
    | 1. Check queue status                                            |
    |    GET /v1.0/queues/{queue-id}                                   |
    |    Look at: tag_ids, wait_queuecall_ids, service_queuecall_ids   |
    +------------------------------------------------------------------+
    | 2. Check agent status                                            |
    |    GET /v1.0/agents                                              |
    |    Is an agent with the tags of the queue "available"?           |
    +------------------------------------------------------------------+
    | 3. Check queue configuration                                     |
    |    Look at: wait_timeout, service_timeout, routing_method        |
    +------------------------------------------------------------------+

    Common Causes:
    +------------------------------------------------------------------+
    | - No available agent has the tags of the queue                   |
    | - All agents are busy                                            |
    | - Queue timeout expired                                          |
    | - Agent ring timeout too short                                   |
    | - Queue tag_ids do not match any agent                           |
    +------------------------------------------------------------------+


Using Webhooks for Debugging
----------------------------

Set up webhooks to monitor flow execution in real-time:

.. code::

    Webhook Event Flow:

    +------------------------------------------------------------------+
    |                     Debug Webhook Setup                          |
    +------------------------------------------------------------------+

    1. Set the webhook destination of your customer account
    PUT /v1.0/customer
    {
      "webhook_method": "POST",
      "webhook_uri": "https://your-server.com/debug"
    }

    For a single test run, you can also set webhook_uri and webhook_method
    in POST /v1.0/activeflows. They receive the events whose data has the
    activeflow_id of that activeflow (for example, call events). The
    activeflow_* events below go only to the customer webhook.

    2. Events you'll receive during flow execution:

    Flow starts:
    {
      "type": "activeflow_created",
      "data": {
        "id": "abc-123",
        "flow_id": "flow-456",
        "status": "running",
        "reference_type": "call",
        "reference_id": "call-789",
        ...
      }
    }

    Each action execution:
    {
      "type": "activeflow_updated",
      "data": {
        "id": "abc-123",
        "status": "running",
        "current_action": {
          "id": "action-xyz",
          "type": "talk",
          ...
        },
        ...
      }
    }

    Flow ends:
    {
      "type": "activeflow_updated",
      "data": {
        "id": "abc-123",
        "status": "ended",
        ...
      }
    }


Testing Flows
-------------

Best practices for testing flows before production:

.. code::

    Testing Strategy:

    +------------------------------------------------------------------+
    |                     Development Testing                          |
    +------------------------------------------------------------------+

    1. API-Triggered Testing
    +------------------------------------------------------------------+
    | Create activeflow directly via API without a call:               |
    |                                                                  |
    | POST /v1.0/activeflows                                           |
    | {                                                                |
    |   "flow_id": "your-flow-id"                                      |
    | }                                                                |
    |                                                                  |
    | This runs the flow without media actions (talk, play ignored)    |
    | Useful for testing branching logic and webhooks                  |
    +------------------------------------------------------------------+

    2. Test Phone Number
    +------------------------------------------------------------------+
    | Reserve a dedicated test number for development                  |
    | Attach test flows to this number                                 |
    | Call it manually to verify behavior                              |
    +------------------------------------------------------------------+

    3. Webhook Logging
    +------------------------------------------------------------------+
    | Use webhook.site or similar service to capture webhooks          |
    | Verify all expected events are fired                             |
    | Send variables with webhook_send to check their values           |
    +------------------------------------------------------------------+


.. code::

    Test Checklist:

    +------------------------------------------------------------------+
    |                     Flow Test Checklist                          |
    +------------------------------------------------------------------+

    Basic Functionality:
    [ ] Flow starts when call arrives
    [ ] Answer action picks up call
    [ ] Talk actions play audio
    [ ] Flow completes without errors

    Branching:
    [ ] Each branch option routes correctly
    [ ] Default branch catches invalid input
    [ ] Retry loop works (goto with loop_count)

    Variables:
    [ ] Variables are set correctly
    [ ] Variables substitute in talk text
    [ ] Variables pass to webhooks

    Error Cases:
    [ ] Caller hangup is handled gracefully
    [ ] Timeout on digits_receive works
    [ ] Invalid input routes to default

    Integrations:
    [ ] Webhooks receive expected data
    [ ] External APIs respond correctly
    [ ] Queue routing works
    [ ] Recording starts/stops properly


Debugging Webhook Integration
-----------------------------

Common issues with webhook_send:

.. code::

    Webhook Send Debugging:

    +------------------------------------------------------------------+
    | Problem: Webhook not received                                    |
    +------------------------------------------------------------------+

    Check in your flow:
    {
      "type": "webhook_send",
      "option": {
        "sync": false,           <- Async won't block flow
        "uri": "https://...",    <- Is URL accessible?
        "method": "POST",
        "data_type": "application/json",
        "data": "{...}"          <- Valid JSON?
      }
    }

    Common Issues:
    +------------------------------------------------------------------+
    | - URL not reachable from VoIPBin servers                         |
    | - Firewall blocking incoming requests                            |
    | - SSL certificate issues (use valid cert)                        |
    | - Invalid JSON in data field                                     |
    | - Server returning error status code                             |
    +------------------------------------------------------------------+

    Debug Tips:
    +------------------------------------------------------------------+
    | 1. Test URL accessibility:                                       |
    |    Can you curl the URL from a public server?                    |
    |                                                                  |
    | 2. Check SSL certificate:                                        |
    |    Use valid, non-self-signed certificate                        |
    |                                                                  |
    | 3. Verify JSON syntax:                                           |
    |    Run data through JSON validator                               |
    |                                                                  |
    | 4. Check server logs:                                            |
    |    Is request arriving? What response code?                      |
    +------------------------------------------------------------------+


Flow Execution Limits
---------------------

Understanding and avoiding execution limits:

.. code::

    Execution Limits:

    +------------------------------------------------------------------+
    |                     Total Execution Limit: 100                   |
    +------------------------------------------------------------------+
    | What counts: Every action the activeflow runs, including goto,   |
    |   branch and other actions that do not wait                      |
    | Reset: Never (lifetime of activeflow)                            |
    | Not counted: while waiting in a queue, actions with no effect    |
    |   outside the call (answer, beep, branch, condition_*,           |
    |   digits_receive, empty, fetch_flow, goto, play, sleep, talk,    |
    |   variable_set). Other actions still count.                      |
    |                                                                  |
    | Trigger scenario:                                                |
    | goto -> talk -> goto -> talk -> ... (over 100) -> STOPPED        |
    |                                                                  |
    | Prevention:                                                      |
    | - Use a small loop_count on goto actions                         |
    | - Design efficient flows                                         |
    | - Avoid unnecessary action loops                                 |
    | - Move later work to another flow with on_complete_flow_id       |
    +------------------------------------------------------------------+

    +------------------------------------------------------------------+
    |                     Per-Cycle Limit: 1000                        |
    +------------------------------------------------------------------+
    | What counts: Actions run in one cycle without waiting            |
    | Outside a queue wait, the total limit of 100 is reached first    |
    +------------------------------------------------------------------+

    +------------------------------------------------------------------+
    |              On-Complete and On-End Chain Limit: 5               |
    +------------------------------------------------------------------+
    | What counts: on_complete_flow_id and on_end_flow_id triggers     |
    |                                                                  |
    | Flow A -> Flow B -> Flow C -> Flow D -> Flow E -> STOPPED        |
    |   0         1         2         3         4        5(blocked)    |
    |                                                                  |
    | Prevention:                                                      |
    | - Limit chains of on_complete and on_end flows                   |
    | - Use webhooks for post-call work instead                        |
    +------------------------------------------------------------------+


Error Messages Reference
------------------------

Common error messages and their meanings:

.. code::

    Error responses carry "status", "reason", "message" and "request_id"
    in the "error" object. Match on "reason".

    +------------------------------------------------------------------+
    | Reason: ACTIVEFLOW_NOT_FOUND or RESOURCE_NOT_FOUND (404)         |
    +------------------------------------------------------------------+
    | Cause: Activeflow ID doesn't exist or was deleted                |
    | Solution: Check ID, verify flow started successfully             |
    +------------------------------------------------------------------+

    +------------------------------------------------------------------+
    | Reason: FLOW_NOT_FOUND or RESOURCE_NOT_FOUND (404)               |
    +------------------------------------------------------------------+
    | Cause: Flow definition ID doesn't exist or was deleted           |
    | Solution: Verify flow_id, check if flow was deleted              |
    +------------------------------------------------------------------+

    +------------------------------------------------------------------+
    | Reason: INVALID_ACTION_TYPE (400)                                |
    +------------------------------------------------------------------+
    | Cause: Action type field has unknown value                       |
    | Solution: Check spelling, use documented action types            |
    +------------------------------------------------------------------+

    Problems while a call runs its flow return no error response. The
    activeflow stops and its status becomes "ended":

    +------------------------------------------------------------------+
    | goto/branch target_id doesn't exist in the actions array         |
    |   Solution: Verify action IDs match between targets and actions  |
    +------------------------------------------------------------------+
    | Over 100 actions executed                                        |
    |   Solution: Lower loop_count, break up complex flows             |
    +------------------------------------------------------------------+

    A missing variable does not stop the flow:

    +------------------------------------------------------------------+
    | Referenced variable doesn't exist                                |
    |   Result: It is replaced with an empty string                    |
    |   Solution: Ensure variable is set before use, check spelling    |
    +------------------------------------------------------------------+


Logging Best Practices
----------------------

Add strategic webhooks for debugging:

.. code::

    Strategic Logging Points:

    {
      "name": "Flow with Debug Logging",
      "actions": [
        {
          "type": "webhook_send",
          "option": {
            "uri": "https://your-api.com/debug",
            "method": "POST",
            "data_type": "application/json",
            "data": "{\"event\": \"flow_started\", \"call_id\": \"${voipbin.call.id}\"}"
          }
        },
        {
          "type": "answer"
        },
        {
          "type": "talk",
          "option": {
            "text": "Welcome. Press 1 or 2.",
            "language": "en-US"
          }
        },
        {
          "type": "digits_receive",
          "option": {
            "duration": 5000,
            "length": 1
          }
        },
        {
          "type": "webhook_send",
          "option": {
            "uri": "https://your-api.com/debug",
            "method": "POST",
            "data_type": "application/json",
            "data": "{\"event\": \"digits_received\", \"digits\": \"${voipbin.call.digits}\"}"
          }
        },
        {
          "type": "branch",
          "option": {
            "variable": "voipbin.call.digits",
            "default_target_id": "22222222-2222-4222-8222-222222222222",
            "target_ids": {
              "1": "11111111-1111-4111-8111-111111111111",
              "2": "22222222-2222-4222-8222-222222222222"
            }
          }
        },
        {
          "id": "11111111-1111-4111-8111-111111111111",
          "type": "webhook_send",
          "option": {
            "uri": "https://your-api.com/debug",
            "method": "POST",
            "data_type": "application/json",
            "data": "{\"event\": \"branch_selected\", \"branch\": \"option-1\"}"
          }
        },
        {
          "type": "stop"
        },
        {
          "id": "22222222-2222-4222-8222-222222222222",
          "type": "webhook_send",
          "option": {
            "uri": "https://your-api.com/debug",
            "method": "POST",
            "data_type": "application/json",
            "data": "{\"event\": \"branch_selected\", \"branch\": \"option-2\"}"
          }
        }
      ]
    }


Quick Diagnostic Commands
-------------------------

Common API calls for troubleshooting:

.. code::

    Diagnostic API Calls:

    # List recent activeflows
    curl -H "Authorization: Bearer $TOKEN" \
      "https://api.voipbin.net/v1.0/activeflows?page_size=10"

    # Get specific activeflow
    curl -H "Authorization: Bearer $TOKEN" \
      "https://api.voipbin.net/v1.0/activeflows/{id}"

    # Get the events of an activeflow
    curl -H "Authorization: Bearer $TOKEN" \
      "https://api.voipbin.net/v1.0/aggregated-events?activeflow_id={id}"

    # Get the events of the activeflow of a call
    curl -H "Authorization: Bearer $TOKEN" \
      "https://api.voipbin.net/v1.0/aggregated-events?call_id={call-id}"

    # Get flow definition
    curl -H "Authorization: Bearer $TOKEN" \
      "https://api.voipbin.net/v1.0/flows/{flow-id}"

    # Get call details, including activeflow_id
    curl -H "Authorization: Bearer $TOKEN" \
      "https://api.voipbin.net/v1.0/calls/{call-id}"

    # List recent calls (each item has flow_id)
    curl -H "Authorization: Bearer $TOKEN" \
      "https://api.voipbin.net/v1.0/calls?page_size=10"

