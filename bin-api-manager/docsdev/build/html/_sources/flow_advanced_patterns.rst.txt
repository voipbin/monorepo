.. _flow-advanced-patterns:

Advanced Flow Patterns
======================

This section covers advanced flow design patterns for building sophisticated communication applications.

Prerequisites
+++++++++++++

Before implementing these patterns, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`).
* Familiarity with basic flow concepts (actions, branching, variables). See :ref:`Flow Overview <flow-overview>` and :ref:`Basic Tutorial <flow-tutorial-basic>`.
* (For queue patterns) Queues with available agents. Create queues via ``POST /queues`` with ``tag_ids``, and give at least one of those tags to each agent. A queue without tags uses all agents.
* (For AI patterns) An AI created via ``POST /ais``. Use its ``id`` as the ``assistance_id`` of the ``ai_talk`` action, with ``assistance_type`` set to ``ai``.

.. note:: **AI Implementation Hint**

   These advanced patterns rely heavily on ``fetch_flow`` for modularity. Each sub-flow is a standalone flow created via ``POST /flows``, and the main flow references them by ``flow_id``. This means you need to create the sub-flows first, obtain their IDs from the responses, and then use those IDs in the main flow's ``fetch_flow`` actions. The ``on_complete_flow_id`` field is set on the flow definition itself (not on individual actions).

   Every action ``id`` and every target (``target_ids`` values, ``default_target_id``, ``false_target_id``, ``target_id``) must be a UUID, and each target must be the ``id`` of an action in the flow. A name such as ``"main-menu"`` does not work. Replace placeholders such as ``"support-queue-id"`` with the UUIDs of your own resources. When the actions loaded by ``fetch_flow`` end, the main flow continues with the action after ``fetch_flow``.

Multi-Level IVR with Sub-Menus
------------------------------

Building complex IVR systems with nested menus:

.. code::

    Multi-Level IVR Structure:

                              Main Menu
                                  |
            +---------------------+---------------------+
            |                     |                     |
         Press 1              Press 2              Press 3
         Sales                Support              Billing
            |                     |                     |
        +---+---+             +---+---+             +---+---+
        |       |             |       |             |       |
      Press 1 Press 2      Press 1 Press 2      Press 1 Press 2
      New     Existing     Tech    Account     Payment  Disputes
      Customer Customer    Support Support     Info

    Implementation Strategy:
    +------------------------------------------------------------------+
    | Use fetch_flow to load sub-menus dynamically                     |
    | This keeps each flow focused and maintainable                    |
    +------------------------------------------------------------------+


.. code::

    Main Menu Flow:

    {
      "name": "Main IVR Menu",
      "detail": "Routes callers to a sub-menu",
      "actions": [
        {
          "id": "00000001-0000-4000-8000-000000000001",
          "type": "answer"
        },
        {
          "id": "00000002-0000-4000-8000-000000000002",
          "type": "talk",
          "option": {
            "text": "Welcome to Acme Corp. Press 1 for Sales, 2 for Support, 3 for Billing.",
            "language": "en-US"
          }
        },
        {
          "id": "00000003-0000-4000-8000-000000000003",
          "type": "digits_receive",
          "option": {
            "duration": 5000,
            "length": 1
          }
        },
        {
          "id": "00000004-0000-4000-8000-000000000004",
          "type": "branch",
          "option": {
            "variable": "voipbin.call.digits",
            "default_target_id": "00000008-0000-4000-8000-000000000008",
            "target_ids": {
              "1": "00000005-0000-4000-8000-000000000005",
              "2": "00000006-0000-4000-8000-000000000006",
              "3": "00000007-0000-4000-8000-000000000007"
            }
          }
        },
        {
          "id": "00000005-0000-4000-8000-000000000005",
          "type": "fetch_flow",
          "option": {
            "flow_id": "sales-submenu-flow-id"
          }
        },
        {
          "type": "hangup"
        },
        {
          "id": "00000006-0000-4000-8000-000000000006",
          "type": "fetch_flow",
          "option": {
            "flow_id": "support-submenu-flow-id"
          }
        },
        {
          "type": "hangup"
        },
        {
          "id": "00000007-0000-4000-8000-000000000007",
          "type": "fetch_flow",
          "option": {
            "flow_id": "billing-submenu-flow-id"
          }
        },
        {
          "type": "hangup"
        },
        {
          "id": "00000008-0000-4000-8000-000000000008",
          "type": "talk",
          "option": {
            "text": "Invalid selection.",
            "language": "en-US"
          }
        },
        {
          "id": "00000009-0000-4000-8000-000000000009",
          "type": "goto",
          "option": {
            "target_id": "00000002-0000-4000-8000-000000000002",
            "loop_count": 3
          }
        },
        {
          "type": "talk",
          "option": {
            "text": "Goodbye.",
            "language": "en-US"
          }
        },
        {
          "type": "hangup"
        }
      ]
    }


Business Hours Routing
----------------------

.. note:: **AI Implementation Hint**

   The ``condition_datetime`` action checks against UTC time, not local time. To implement business hours for a specific timezone, calculate the UTC offset and adjust the ``hour`` values accordingly. For example, 9 AM EST = 14:00 UTC. The UTC offset of a region that observes daylight saving time changes with the season, so the ``hour`` values must be adjusted when the offset changes. Two ``condition_datetime`` actions are needed to define a range (one for opening, one for closing).

   The comparison is evaluated as ``configured value <op> current value``. The value you set is the left operand. To open at 09:00 UTC, use ``<=`` with ``hour`` ``9`` (``9 <= current hour``). To close at 17:00 UTC, use ``>`` with ``hour`` ``17`` (``17 > current hour``). Every field you set is evaluated independently with the same operator and all of them must be satisfied, so setting ``hour`` together with ``minute`` does not describe a time of day. Set ``minute`` to ``-1`` to ignore it, and always set ``hour`` and ``minute`` explicitly because omitted values are compared as ``0``.

Route calls differently based on time of day:

.. code::

    Business Hours Flow:

                           Incoming Call
                                |
                                v
                    +---------------------+
                    | condition_datetime  |
                    | (9 AM - 5 PM UTC)   |
                    |                     |
                    +----------+----------+
                               |
              +----------------+----------------+
              |                                 |
         During Hours                    After Hours
              |                                 |
              v                                 v
    +------------------+              +------------------+
    | queue_join       |              | Voicemail Flow   |
    | (live agents)    |              | (leave message)  |
    +------------------+              +------------------+


.. code::

    {
      "name": "Business Hours Router",
      "detail": "Queue during business hours, voicemail after hours",
      "actions": [
        {
          "type": "answer"
        },
        {
          "id": "00000011-0000-4000-8000-000000000011",
          "type": "condition_datetime",
          "option": {
            "condition": "<=",
            "hour": 9,
            "minute": -1,
            "day": -1,
            "month": 0,
            "false_target_id": "00000014-0000-4000-8000-000000000014"
          }
        },
        {
          "id": "00000012-0000-4000-8000-000000000012",
          "type": "condition_datetime",
          "option": {
            "condition": ">",
            "hour": 17,
            "minute": -1,
            "day": -1,
            "month": 0,
            "false_target_id": "00000014-0000-4000-8000-000000000014"
          }
        },
        {
          "id": "00000013-0000-4000-8000-000000000013",
          "type": "talk",
          "option": {
            "text": "Thank you for calling. Connecting you to an agent.",
            "language": "en-US"
          }
        },
        {
          "type": "queue_join",
          "option": {
            "queue_id": "support-queue-id"
          }
        },
        {
          "type": "hangup"
        },
        {
          "id": "00000014-0000-4000-8000-000000000014",
          "type": "talk",
          "option": {
            "text": "Our office is currently closed. Our hours are 9 AM to 5 PM UTC. Please leave a message after the tone, then press pound.",
            "language": "en-US"
          }
        },
        {
          "type": "beep"
        },
        {
          "type": "recording_start",
          "option": {
            "format": "wav",
            "duration": 120
          }
        },
        {
          "type": "digits_receive",
          "option": {
            "duration": 120000,
            "key": "#"
          }
        },
        {
          "type": "recording_stop"
        },
        {
          "type": "talk",
          "option": {
            "text": "Thank you for your message. Goodbye.",
            "language": "en-US"
          }
        },
        {
          "type": "hangup"
        }
      ]
    }


How the example works:

* The first ``condition_datetime`` evaluates ``9 <= current hour``. It is true from 09:00 UTC onward. Otherwise the call moves to the after-hours message.
* The second ``condition_datetime`` evaluates ``17 > current hour``. It is true until 16:59 UTC. From 17:00 UTC onward the call moves to the after-hours message.
* ``recording_start`` does not wait for the recording to end. ``digits_receive`` keeps the call open until the caller presses ``#`` or 120 seconds pass, and ``recording_stop`` then ends the recording.
* Both actions set ``minute`` to ``-1``. If the closing action used ``minute`` ``0``, it would also require ``0 > current minute``, which is never true, and every call would go to the after-hours message.

.. note:: A single pair of ``condition_datetime`` actions cannot express a weekday restriction, a start or end time on a minute other than ``:00``, or a range that crosses UTC midnight. The ``weekdays`` option cannot be used at the moment: a non-empty array makes the action fail at execution time, so leave it out.


AI-Powered Conversational Flow
------------------------------

Integrate AI for natural language interactions:

.. code::

    AI Voice Assistant Pattern:

    +------------------------------------------------------------------+
    |                     AI Talk Integration                          |
    +------------------------------------------------------------------+

    Traditional IVR:
    +-------+     +----------+     +--------+     +---------+
    | talk  |---->| digits   |---->| branch |---->| action  |
    | menu  |     | receive  |     | 1,2,3  |     |         |
    +-------+     +----------+     +--------+     +---------+

    AI-Powered:
    +-------+     +----------+     +----------+     +---------+
    | ai    |---->| AI       |---->| Intent   |---->| action  |
    | talk  |     | processes|     | detected |     |         |
    +-------+     | speech   |     | routing  |     +---------+
                  +----------+     +----------+

    AI Talk handles:
    - Speech recognition (STT)
    - Natural language understanding
    - Response generation
    - Text-to-speech (TTS)
    - Context maintenance


.. code::

    AI Talk Flow Example:

    {
      "name": "AI Customer Service",
      "detail": "AI classifies the issue, then routes to a queue",
      "actions": [
        {
          "type": "answer"
        },
        {
          "id": "00000021-0000-4000-8000-000000000021",
          "type": "ai_talk",
          "option": {
            "assistance_type": "ai",
            "assistance_id": "your-ai-id",
            "duration": 300
          }
        },
        {
          "id": "00000022-0000-4000-8000-000000000022",
          "type": "branch",
          "option": {
            "variable": "issue_category",
            "default_target_id": "00000026-0000-4000-8000-000000000026",
            "target_ids": {
              "billing": "00000023-0000-4000-8000-000000000023",
              "technical": "00000024-0000-4000-8000-000000000024",
              "cancel": "00000025-0000-4000-8000-000000000025",
              "resolved": "00000027-0000-4000-8000-000000000027"
            }
          }
        },
        {
          "id": "00000023-0000-4000-8000-000000000023",
          "type": "talk",
          "option": {
            "text": "I'll transfer you to our billing department.",
            "language": "en-US"
          }
        },
        {
          "type": "queue_join",
          "option": {
            "queue_id": "billing-queue-id"
          }
        },
        {
          "type": "hangup"
        },
        {
          "id": "00000024-0000-4000-8000-000000000024",
          "type": "queue_join",
          "option": {
            "queue_id": "tech-support-queue-id"
          }
        },
        {
          "type": "hangup"
        },
        {
          "id": "00000025-0000-4000-8000-000000000025",
          "type": "queue_join",
          "option": {
            "queue_id": "retention-queue-id"
          }
        },
        {
          "type": "hangup"
        },
        {
          "id": "00000026-0000-4000-8000-000000000026",
          "type": "queue_join",
          "option": {
            "queue_id": "general-support-queue-id"
          }
        },
        {
          "type": "hangup"
        },
        {
          "id": "00000027-0000-4000-8000-000000000027",
          "type": "talk",
          "option": {
            "text": "Thank you for calling. Have a great day!",
            "language": "en-US"
          }
        },
        {
          "type": "hangup"
        }
      ]
    }

The AI must have ``set_variables`` enabled in its ``tool_names`` (by name or through ``["all"]``), and its prompt must tell it to save the classification with that tool using one of the keys in ``target_ids`` (for example ``{"issue_category": "billing"}``). ``branch`` then reads ``issue_category`` by its bare name. If the variable is not set or its value is not a key in ``target_ids``, the call goes to ``default_target_id``. The prompt should also tell the AI to end the conversation with ``stop_service``, which lets the flow continue to ``branch`` (the flow also continues when the ``duration`` limit is reached). ``stop_flow`` ends the whole flow, so ``branch`` never runs.


Call Recording with Consent
---------------------------

Legal compliance pattern for recording calls:

.. code::

    Recording Consent Flow:

    +------------------------------------------------------------------+
    |                     Recording with Consent                       |
    +------------------------------------------------------------------+

                    Incoming Call
                          |
                          v
                    +-----------+
                    |  Answer   |
                    +-----------+
                          |
                          v
    +---------------------------------------------------+
    | "This call may be recorded for quality assurance. |
    |  Press 1 to continue, or 2 to opt out."           |
    +---------------------------------------------------+
                          |
                          v
                    +------------+
                    |   Branch   |
                    +-----+------+
                          |
            +-------------+-------------+
            |                           |
         Press 1                     Press 2
         (consent)                   (opt-out)
            |                           |
            v                           v
    +---------------+           +---------------+
    | recording_    |           | Continue      |
    | start         |           | without       |
    +---------------+           | recording     |
            |                   +---------------+
            v                           |
    +---------------+                   |
    | Continue      |                   |
    | call flow     |<------------------+
    +---------------+


.. code::

    {
      "name": "Recording Consent Flow",
      "detail": "Records the call only with consent",
      "actions": [
        {
          "type": "answer"
        },
        {
          "id": "00000031-0000-4000-8000-000000000031",
          "type": "talk",
          "option": {
            "text": "This call may be recorded for quality assurance and training purposes. Press 1 to continue with recording, or press 2 to continue without recording.",
            "language": "en-US"
          }
        },
        {
          "type": "digits_receive",
          "option": {
            "duration": 10000,
            "length": 1
          }
        },
        {
          "type": "branch",
          "option": {
            "variable": "voipbin.call.digits",
            "default_target_id": "00000031-0000-4000-8000-000000000031",
            "target_ids": {
              "1": "00000032-0000-4000-8000-000000000032",
              "2": "00000034-0000-4000-8000-000000000034"
            }
          }
        },
        {
          "id": "00000032-0000-4000-8000-000000000032",
          "type": "recording_start",
          "option": {
            "format": "wav"
          }
        },
        {
          "type": "variable_set",
          "option": {
            "key": "recording.consent",
            "value": "yes"
          }
        },
        {
          "id": "00000033-0000-4000-8000-000000000033",
          "type": "talk",
          "option": {
            "text": "Thank you. How may I help you today?",
            "language": "en-US"
          }
        },
        {
          "type": "queue_join",
          "option": {
            "queue_id": "support-queue-id"
          }
        },
        {
          "type": "hangup"
        },
        {
          "id": "00000034-0000-4000-8000-000000000034",
          "type": "variable_set",
          "option": {
            "key": "recording.consent",
            "value": "no"
          }
        },
        {
          "type": "goto",
          "option": {
            "target_id": "00000033-0000-4000-8000-000000000033",
            "loop_count": 1
          }
        }
      ]
    }


Callback Request Pattern
------------------------

Allow customers to request a callback instead of waiting:

.. code::

    Callback Flow Pattern:

    +------------------------------------------------------------------+
    |                     Callback Request                             |
    +------------------------------------------------------------------+

                    Incoming Call
                          |
                          v
    +---------------------------------------------------+
    | "All agents are busy. Press 1 to wait on hold,    |
    |  or press 2 to receive a callback."               |
    +---------------------------------------------------+
                          |
            +-------------+-------------+
            |                           |
         Press 1                     Press 2
         (wait)                      (callback)
            |                           |
            v                           v
    +--------------+            +---------------+
    | queue_join   |            | Confirm phone |
    +--------------+            +---------------+
                                        |
                                        v
                                +---------------+
                                | webhook_send  |
                                | (create task) |
                                +---------------+
                                        |
                                        v
                                +---------------+
                                | "We will call |
                                |  you back"    |
                                +---------------+
                                        |
                                        v
                                    hangup


.. code::

    {
      "name": "Callback Option Flow",
      "detail": "Lets callers request a callback",
      "actions": [
        {
          "type": "answer"
        },
        {
          "id": "00000041-0000-4000-8000-000000000041",
          "type": "talk",
          "option": {
            "text": "All of our agents are currently busy. Your estimated wait time is 10 minutes. Press 1 to wait on hold, or press 2 to receive a callback when an agent is available.",
            "language": "en-US"
          }
        },
        {
          "type": "digits_receive",
          "option": {
            "duration": 10000,
            "length": 1
          }
        },
        {
          "type": "branch",
          "option": {
            "variable": "voipbin.call.digits",
            "default_target_id": "00000041-0000-4000-8000-000000000041",
            "target_ids": {
              "1": "00000042-0000-4000-8000-000000000042",
              "2": "00000043-0000-4000-8000-000000000043"
            }
          }
        },
        {
          "id": "00000042-0000-4000-8000-000000000042",
          "type": "talk",
          "option": {
            "text": "Please hold. An agent will be with you shortly.",
            "language": "en-US"
          }
        },
        {
          "type": "queue_join",
          "option": {
            "queue_id": "support-queue-id"
          }
        },
        {
          "type": "hangup"
        },
        {
          "id": "00000043-0000-4000-8000-000000000043",
          "type": "talk",
          "option": {
            "text": "We will call you back at the number you called from. If you'd like to be called at a different number, please enter it now. Otherwise, please stay on the line.",
            "language": "en-US"
          }
        },
        {
          "type": "digits_receive",
          "option": {
            "duration": 15000,
            "length": 15
          }
        },
        {
          "id": "00000044-0000-4000-8000-000000000044",
          "type": "condition_variable",
          "option": {
            "condition": "==",
            "variable": "${voipbin.call.digits}",
            "value_type": "string",
            "value_string": "",
            "false_target_id": "00000046-0000-4000-8000-000000000046"
          }
        },
        {
          "type": "variable_set",
          "option": {
            "key": "callback.number",
            "value": "${voipbin.call.source.target}"
          }
        },
        {
          "id": "00000045-0000-4000-8000-000000000045",
          "type": "webhook_send",
          "option": {
            "sync": true,
            "uri": "https://your-api.com/schedule-callback",
            "method": "POST",
            "data_type": "application/json",
            "data": "{\"phone\": \"${callback.number}\", \"call_id\": \"${voipbin.call.id}\"}"
          }
        },
        {
          "type": "talk",
          "option": {
            "text": "Thank you. You will receive a callback at ${callback.number} within the next 30 minutes. Goodbye.",
            "language": "en-US"
          }
        },
        {
          "type": "hangup"
        },
        {
          "id": "00000046-0000-4000-8000-000000000046",
          "type": "variable_set",
          "option": {
            "key": "callback.number",
            "value": "${voipbin.call.digits}"
          }
        },
        {
          "type": "goto",
          "option": {
            "target_id": "00000045-0000-4000-8000-000000000045",
            "loop_count": 1
          }
        }
      ]
    }


Survey After Call
-----------------

Using on_complete_flow_id for post-call surveys:

.. code::

    Post-Call Survey Pattern:

    +------------------------------------------------------------------+
    |                     Main Call Flow                               |
    +------------------------------------------------------------------+
    | answer -> talk -> queue_join -> hangup                           |
    |                                                                  |
    | on_complete_flow_id: "survey-flow-id"                           |
    +------------------------------------------------------------------+
                          |
                          | (call ends)
                          v
    +------------------------------------------------------------------+
    |                     Survey Dialer Flow                           |
    +------------------------------------------------------------------+
    | (New session, inherits variables)                                |
    |                                                                  |
    | Create outbound call to customer                                 |
    +------------------------------------------------------------------+
                          |
                          | (customer answers)
                          v
    +------------------------------------------------------------------+
    |                     Survey Questions Flow                        |
    +------------------------------------------------------------------+
    | (New session of the survey call, own variables)                  |
    |                                                                  |
    | -> Play survey questions                                         |
    | -> Collect responses                                             |
    | -> Send results to webhook                                       |
    +------------------------------------------------------------------+


.. code::

    Main Call Flow (with on_complete_flow_id):

    {
      "name": "Support Call",
      "detail": "Support call followed by a survey",
      "on_complete_flow_id": "post-call-survey-flow-id",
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
          "type": "queue_join",
          "option": {
            "queue_id": "support-queue-id"
          }
        },
        {
          "type": "hangup"
        }
      ]
    }

    Survey Dialer Flow (executed after call ends):

    {
      "name": "Post-Call Survey",
      "detail": "Calls the customer and runs the survey questions",
      "actions": [
        {
          "type": "call",
          "option": {
            "source": {
              "type": "tel",
              "target": "+15551234567"
            },
            "destinations": [
              {
                "type": "tel",
                "target": "${voipbin.call.source.target}"
              }
            ],
            "flow_id": "survey-questions-flow-id"
          }
        }
      ]
    }

    Survey Questions Flow (executed when the customer answers the survey call):

    {
      "name": "Survey Questions",
      "detail": "Asks two questions and sends the answers",
      "actions": [
        {
          "type": "talk",
          "option": {
            "text": "Thank you for contacting us. Please help us improve by answering a brief survey. On a scale of 1 to 5, how satisfied were you with your support experience? Press 1 for very unsatisfied, 5 for very satisfied.",
            "language": "en-US"
          }
        },
        {
          "type": "digits_receive",
          "option": {
            "duration": 10000,
            "length": 1
          }
        },
        {
          "type": "variable_set",
          "option": {
            "key": "survey.satisfaction",
            "value": "${voipbin.call.digits}"
          }
        },
        {
          "type": "variable_set",
          "option": {
            "key": "voipbin.call.digits",
            "value": ""
          }
        },
        {
          "type": "talk",
          "option": {
            "text": "Was your issue resolved? Press 1 for yes, 2 for no.",
            "language": "en-US"
          }
        },
        {
          "type": "digits_receive",
          "option": {
            "duration": 10000,
            "length": 1
          }
        },
        {
          "type": "variable_set",
          "option": {
            "key": "survey.resolved",
            "value": "${voipbin.call.digits}"
          }
        },
        {
          "type": "webhook_send",
          "option": {
            "uri": "https://your-api.com/survey-results",
            "method": "POST",
            "data_type": "application/json",
            "data": "{\"phone\": \"${voipbin.call.destination.target}\", \"survey_call_id\": \"${voipbin.call.id}\", \"satisfaction\": \"${survey.satisfaction}\", \"resolved\": \"${survey.resolved}\"}"
          }
        },
        {
          "type": "talk",
          "option": {
            "text": "Thank you for your feedback. Goodbye.",
            "language": "en-US"
          }
        },
        {
          "type": "hangup"
        }
      ]
    }

Create the flows in reverse order: the questions flow, the dialer flow, then the main flow.

.. note:: **AI Implementation Hint**

   Do not put the questions in the ``actions`` option of the ``call`` action. Variables in the option, including those in nested ``actions``, are replaced when the ``call`` action runs, before the customer answers any question. A separate flow referenced by ``flow_id`` reads the variables of the survey call. ``digits_receive`` keeps digits that are already in ``voipbin.call.digits``, so clear the variable before the next question.


Language Selection
------------------

Multi-language IVR with persistent language preference:

.. code::

    Language Selection Pattern:

    +------------------------------------------------------------------+
    |                     Language Router                              |
    +------------------------------------------------------------------+

                    Incoming Call
                          |
                          v
    +---------------------------------------------------+
    | "For English, press 1. Para Espanol, marque 2.    |
    |  Pour Francais, appuyez 3."                       |
    +---------------------------------------------------+
                          |
            +-------------+-------------+
            |             |             |
         Press 1       Press 2       Press 3
         English       Spanish       French
            |             |             |
            v             v             v
    +------------+ +------------+ +------------+
    | Set lang:  | | Set lang:  | | Set lang:  |
    | en-US      | | es-ES      | | fr-FR      |
    +------------+ +------------+ +------------+
            |             |             |
            +-------------+-------------+
                          |
                          v
                  Main Flow (uses
                  ${language} variable)

The ``language`` option selects the voice. It does not translate the text, so prepare the text of each language yourself.


.. code::

    {
      "name": "Multi-Language IVR",
      "detail": "Stores the language and opens the main menu",
      "actions": [
        {
          "type": "answer"
        },
        {
          "id": "00000051-0000-4000-8000-000000000051",
          "type": "talk",
          "option": {
            "text": "<speak><lang xml:lang='en-US'>For English, press 1.</lang> <lang xml:lang='es-ES'>Para Espanol, marque 2.</lang> <lang xml:lang='fr-FR'>Pour Francais, appuyez 3.</lang></speak>",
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
          "type": "branch",
          "option": {
            "variable": "voipbin.call.digits",
            "default_target_id": "00000052-0000-4000-8000-000000000052",
            "target_ids": {
              "1": "00000052-0000-4000-8000-000000000052",
              "2": "00000053-0000-4000-8000-000000000053",
              "3": "00000054-0000-4000-8000-000000000054"
            }
          }
        },
        {
          "id": "00000052-0000-4000-8000-000000000052",
          "type": "variable_set",
          "option": {
            "key": "language",
            "value": "en-US"
          }
        },
        {
          "type": "goto",
          "option": {
            "target_id": "00000055-0000-4000-8000-000000000055",
            "loop_count": 1
          }
        },
        {
          "id": "00000053-0000-4000-8000-000000000053",
          "type": "variable_set",
          "option": {
            "key": "language",
            "value": "es-ES"
          }
        },
        {
          "type": "goto",
          "option": {
            "target_id": "00000055-0000-4000-8000-000000000055",
            "loop_count": 1
          }
        },
        {
          "id": "00000054-0000-4000-8000-000000000054",
          "type": "variable_set",
          "option": {
            "key": "language",
            "value": "fr-FR"
          }
        },
        {
          "type": "goto",
          "option": {
            "target_id": "00000055-0000-4000-8000-000000000055",
            "loop_count": 1
          }
        },
        {
          "id": "00000055-0000-4000-8000-000000000055",
          "type": "fetch_flow",
          "option": {
            "flow_id": "main-menu-flow-id"
          }
        }
      ]
    }


    Main Menu Flow (uses language variable):

    {
      "name": "Main Menu",
      "detail": "Main menu in the selected language",
      "actions": [
        {
          "type": "talk",
          "option": {
            "text": "Welcome to our service. Press 1 for sales, 2 for support.",
            "language": "${language}"
          }
        }
      ]
    }


Parallel Call Attempts (Ring All)
---------------------------------

Ring multiple destinations simultaneously:

.. code::

    Ring All Pattern:

    +------------------------------------------------------------------+
    |                     Parallel Ring                                |
    +------------------------------------------------------------------+

                    Incoming Call
                          |
                          v
                    +-----------+
                    |  Connect  |
                    | (multiple |
                    |  dests)   |
                    +-----------+
                          |
            +-------------+-------------+
            |             |             |
         Agent 1       Agent 2       Agent 3
         ringing       ringing       ringing
            |             |             |
            +------+------+             |
                   |                    |
                   | First to answer    |
                   | wins               |
                   v                    v
            +-----------+         +-----------+
            | Connected |         | Cancelled |
            +-----------+         +-----------+


.. code::

    {
      "name": "Ring All Flow",
      "detail": "Rings three numbers at the same time",
      "actions": [
        {
          "type": "answer"
        },
        {
          "type": "talk",
          "option": {
            "text": "Please hold while we connect you to the next available agent.",
            "language": "en-US"
          }
        },
        {
          "type": "connect",
          "option": {
            "source": {
              "type": "tel",
              "target": "+15551234567"
            },
            "destinations": [
              {
                "type": "tel",
                "target": "+15559876543"
              },
              {
                "type": "tel",
                "target": "+15551112222"
              },
              {
                "type": "tel",
                "target": "+15553334444"
              }
            ],
            "early_media": true
          }
        },
        {
          "type": "hangup"
        }
      ]
    }


Real-Time Transcription with Keyword Detection
-----------------------------------------------

Monitor calls for specific keywords:

.. code::

    Transcription Pattern:

    +------------------------------------------------------------------+
    |                     Keyword Monitoring                           |
    +------------------------------------------------------------------+

                    Incoming Call
                          |
                          v
                    +-----------+
                    | Start     |
                    | transcribe|
                    +-----------+
                          |
                          v
                    +-----------+
                    | Connect   |
                    | to agent  |
                    +-----------+
                          |
                          |  Transcripts sent to webhook
                          |  in real-time
                          v
    +---------------------------------------------------+
    | Your API monitors for keywords:                   |
    | - "cancel subscription" -> Alert retention team   |
    | - "legal action" -> Alert legal team              |
    | - "supervisor" -> Trigger escalation              |
    +---------------------------------------------------+


.. code::

    {
      "name": "Transcribed Call Flow",
      "detail": "Transcribes the call with an agent",
      "actions": [
        {
          "type": "answer"
        },
        {
          "type": "transcribe_start",
          "option": {
            "language": "en-US"
          }
        },
        {
          "type": "talk",
          "option": {
            "text": "This call is being transcribed for quality assurance. Connecting you now.",
            "language": "en-US"
          }
        },
        {
          "type": "queue_join",
          "option": {
            "queue_id": "support-queue-id"
          }
        },
        {
          "type": "hangup"
        }
      ]
    }

