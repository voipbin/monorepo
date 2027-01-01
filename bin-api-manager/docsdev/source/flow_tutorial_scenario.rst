.. _flow-tutorial-scenario:

Tutorial scenario
=================

Prerequisites
+++++++++++++

Before running these scenarios, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`).
* A source phone number in E.164 format (e.g., ``+15559876543``). The scenarios that send an SMS or call a phone number need a normal number you own. List your numbers via ``GET /numbers``. To use a normal number, run VoIPBin on your own server with your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
* A destination phone number in E.164 format (e.g., ``+15551112222``).
* (Optional) An existing flow to attach to a number. Create one via ``POST /flows``.

.. note:: **AI Implementation Hint**

   The call and message scenarios use ``POST /calls`` with inline ``actions`` arrays. Their examples show only ``actions``, so add ``source`` and ``destinations`` to the request. The webchat scenarios do not use ``POST /calls``: their examples are request bodies of ``POST /flows``, and the ``id`` of the created flow goes into ``message_flow_id`` of the :ref:`webchat widget <webchat-struct-widget-widget>`. You can also pre-register a call flow via ``POST /flows`` and then reference it by ``flow_id`` when creating a call. The inline approach is simpler for one-off calls; the flow approach is better when reusing the same logic across multiple calls or numbers. All phone numbers must be in E.164 format (e.g., ``+15559876543``).

.. _flow-tutorial-scenario-simple_branch:

Simple branch
---------------------------------

It will get the digits from the call and will execute the branch.

.. code::

                  Start
                    |
                    |
    ------------>  Talk("Press 1 for show must go on. Press 2 for bohemian rhapsody. Press 3 for another one bites the dust")
    |               |
    |               |
    |              Digit(DTMF) receive
    |               |
    |               |
    |       -----------------------------------------------
    |       |           |                |                |
    |     default      "1"              "2"              "3"
    |       |           |                |                |
    |       |           |                |                |
    |       |          Talk(...)        Talk(...)        Talk(...)
    |       |           |                |                |
    |       |           |                |                |
    |       |          Hangup          Hangup           Hangup
    |       |
    |       |
    |      Talk(...)
    |       |
    ----goto(loop 2 times)
            |
            |
           Talk(...)
            |
            |
           Hangup

.. code::

    {
        "actions": [
            {
                "id": "b8781e56-c524-11ec-889f-d37b0dbb7eb8",
                "type": "talk",
                "option": {
                    "text": "Hello. This is branch test. Press 1 for show must go on. Press 2 for bohemian rhapsody. Press 3 for another one bites the dust",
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
                    "default_target_id": "ed9705ca-c524-11ec-a3fb-8feb7731ad45",
                    "target_ids": {
                        "1": "c3eb8e62-c524-11ec-94c5-abafec8af561",
                        "2": "dc87123e-c524-11ec-89c6-5fb18da14034",
                        "3": "e70fb030-c524-11ec-b657-ebec72f097ef"
                    }
                }
            },
            {
                "id": "c3eb8e62-c524-11ec-94c5-abafec8af561",
                "type": "talk",
                "option": {
                    "text": "Empty spaces, what are we living for? Abandoned places, I guess we know the score, on and on. Does anybody know what we are looking for? Another hero, another mindless crime. Behind the curtain, in the pantomime",
                    "language": "en-US"
                }
            },
            {
                "type": "hangup"
            },
            {
                "id": "dc87123e-c524-11ec-89c6-5fb18da14034",
                "type": "talk",
                "option": {
                    "text": "Mama, Just killed a man. Put a gun against his head, pulled my trigger. Now he's dead. Mama, life had just begun, But now I've gone and thrown it all away.",
                    "language": "en-US"
                }
            },
            {
                "type": "hangup"
            },
            {
                "id": "e70fb030-c524-11ec-b657-ebec72f097ef",
                "type": "talk",
                "option": {
                    "text": "Steve walks warily down the street. With his brim pulled way down low. Ain't no sound but the sound of his feet. Machine guns ready to go. Are you ready hey are you ready for this?",
                    "language": "en-US"
                }
            },
            {
                "type": "hangup"
            },
            {
                "id": "ed9705ca-c524-11ec-a3fb-8feb7731ad45",
                "type": "talk",
                "option": {
                    "text": "You didn't choose the correct number. Default selected.",
                    "language": "en-US"
                }
            },
            {
                "type": "goto",
                "option": {
                    "target_id": "b8781e56-c524-11ec-889f-d37b0dbb7eb8",
                    "loop_count": 2
                }
            },
            {
                "type": "talk",
                "option": {
                    "text": "Loop over. Hangup the call. Thank you, good bye.",
                    "language": "en-US"
                }
            },
            {
                "type": "hangup"
            }
        ]
    }

.. _flow-tutorial-scenario-simple_message_send:

Simple message send
---------------------------------

Send the message to the multiple destinations.

.. code::

                  Start
                    |
                    |
                  Message send
                    |
                    |
                   End

.. code::

    {
        "actions": [
            {
                "type": "message_send",
                "option": {
                    "source": {
                        "type": "tel",
                        "target": "+821100000001"
                    },
                    "destinations": [
                        {
                            "type": "tel",
                            "target": "+821100000002"
                        },
                        {
                            "type": "tel",
                            "target": "+821100000003"
                        },
                        {
                            "type": "tel",
                            "target": "+821100000004"
                        }
                    ],
                    "text": "hello, this is test message."
                }
            }
        ]
    }

.. _flow-tutorial-scenario-simple_message_send_and_make_a_new_outbound_call:

Simple message send and make a new outbound call
------------------------------------------------

Send the message to the destination and start a new outbound call with talk action.

.. code::

                  Start
                    |
                    |
                  Message send
                    |
                    |
                  Call ------------------- Start
                    |                        |
                    |                        |
                   End                      Talk
                                             |
                                             |
                                            End

.. code::

    {
        "actions": [
            {
                "type": "message_send",
                "option": {
                    "source": {
                        "type": "tel",
                        "target": "+821100000001"
                    },
                    "destinations": [
                        {
                            "type": "tel",
                            "target": "+821100000002"
                        }
                    ],
                    "text": "hello, this is test message."
                }
            },
            {
                "type": "call",
                "option": {
                    "source": {
                        "type": "tel",
                        "target": "+821100000001"
                    },
                    "destinations": [
                        {
                            "type": "tel",
                            "target": "+821100000003"
                        }
                    ],
                    "actions": [
                        {
                            "type": "talk",
                            "option": {
                                "text": "hello, this is test message.",
                                "language": "en-US"
                            }
                        }
                    ]
                }
            }
        ]
    }

.. _flow-tutorial-scenario-webchat_visitor_verification:

Webchat visitor verification
----------------------------

Verify the visitor of a webchat with one action, :ref:`visitor_verification <flow-struct-action-visitor_verification>`. Set the flow as ``message_flow_id`` of the :ref:`webchat widget <webchat-struct-widget-widget>`. Do not use ``session_flow_id``: it runs once when the session is created, not for the messages of the visitor.

.. code::

    visitor_verification  (next_id = main flow, failure_target_id = failure flow)
    main flow
    stop
    failure flow
    stop

Every message of the visitor starts the flow again from its first action, except while the conversation is assigned to an agent. Until the visitor is verified, the action asks for the contact, sends the code or checks it, and ends the run. The message that verifies the visitor gets the ``verified`` text and does not run the main flow; every later message runs it. The ``stop`` after the main flow keeps verified visitors out of the failure flow.

.. code::

    {
        "name": "Webchat visitor verification (SMS)",
        "detail": "Verifies the phone number of a webchat visitor with one action. visitor_verification asks for the phone number, sends the code and checks it, one step per message. The message that verifies the visitor does not run the main flow; every later message does. The stop action after the main flow keeps verified visitors out of the failure flow. Place visitor_verification first.",
        "actions": [
            {
                "id": "7a1d4b10-3f2a-4c8e-9d61-0b5e8a7c0001",
                "type": "visitor_verification",
                "next_id": "7a1d4b10-3f2a-4c8e-9d61-0b5e8a7c0002",
                "option": {
                    "method": "sms",
                    "message": "Example Shop: your verification code is ${verify.code}. It expires in 10 minutes.",
                    "failure_target_id": "7a1d4b10-3f2a-4c8e-9d61-0b5e8a7c0004"
                }
            },
            {
                "id": "7a1d4b10-3f2a-4c8e-9d61-0b5e8a7c0002",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Your phone number ${verify.phone_number} is verified in this chat. Your request can continue here."
                }
            },
            {
                "id": "7a1d4b10-3f2a-4c8e-9d61-0b5e8a7c0003",
                "type": "stop"
            },
            {
                "id": "7a1d4b10-3f2a-4c8e-9d61-0b5e8a7c0004",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "We could not verify your phone number in this chat. Please contact our support team."
                }
            },
            {
                "id": "7a1d4b10-3f2a-4c8e-9d61-0b5e8a7c0005",
                "type": "stop"
            }
        ]
    }

For email set ``method`` to ``email``; ``subject`` is the subject of the email. Also change the texts of the main flow and the failure flow, which speak of a phone number: the verified address is ``${verify.email}``, and an email verification does not set ``${verify.phone_number}``.

.. _flow-tutorial-scenario-webchat_sms_verification:

Webchat phone number verification by SMS
----------------------------------------

Learn that the visitor of a webchat owns a phone number. The visitor sends the phone number, receives a code of 6 digits by SMS (4 to 8 with ``code_length``), and sends the code back in the chat. Set the flow as ``message_flow_id`` of the :ref:`webchat widget <webchat-struct-widget-widget>`, so it runs for every message of the visitor (except while the conversation is assigned to an agent). It starts by looking at ``verify.state``.

.. code::

    verify.state = verified ---------------------------> reply, the request can continue
    verify.state = pending  --> sms_code_verify -------> success / mismatch / locked / expired
                                    |
                                    +-- invalid_format --> (the text is a phone number) sms_code_issue
    verify.state = none     --> sms_code_issue --------> sent / invalid_number / destination_not_allowed / rate_limited / ...

Notes:

* The phone number must be entered in E.164 format with the country code, for example ``+14155550123``. The flow tells the visitor when it is not.
* The flow replies with ``conversation_send`` and ends with ``stop``, so each reply is the end of that branch.
* While a code is pending, the text of the visitor is first checked as a code. A text that is not made of the number of digits of the issued code does not use an attempt and is sent to ``sms_code_issue``. A corrected phone number gets a new code, which makes the previous code void. Any other text is refused with ``invalid_number``, and a phone number sent within 30 seconds of the previous code is refused with ``rate_limited``; the previous code stays valid in both cases.
* A code can be used for 5 minutes. After that ``verify.state`` is ``none`` at the start of the next message, so a code that is entered late goes to ``sms_code_issue`` and gets the ``invalid_number`` reply. The ``expired`` reply is sent only when the code expires while the flow is running.
* The reply text of the example says "6 digit" because the example uses ``code_length`` 6. Change the text when you change ``code_length``.
* ``sms_code_issue`` sends a real SMS, or an MMS when the text is longer than one segment (see :ref:`Long texts <message-overview-long-text>`), that your messaging provider charges you for. See :ref:`SMS code issue <flow-struct-action-sms_code_issue>` for the limits and the failure reasons.
* The example reply for ``verified`` is where your own steps go. Do not use the phone number alone for a high risk request such as a payment or an account change.

.. code::

    {
        "name": "Webchat SMS verification",
        "detail": "Verifies the phone number of a webchat visitor with an SMS code.",
        "actions": [
            {
                "id": "e088c4f2-5a64-5840-864a-0f44db23feaf",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.state}",
                    "value_type": "string",
                    "value_string": "verified",
                    "false_target_id": "ab23b3fd-74fc-520d-acaa-ced6de21e9f8"
                }
            },
            {
                "id": "650d9f29-a794-55ba-92f6-f67359d7aa48",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Your phone number ${verify.phone_number} is verified in this chat. Your request can continue here."
                }
            },
            {
                "id": "e86339da-0d89-582f-92bb-dbb09edf54ac",
                "type": "stop"
            },
            {
                "id": "ab23b3fd-74fc-520d-acaa-ced6de21e9f8",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.state}",
                    "value_type": "string",
                    "value_string": "pending",
                    "false_target_id": "5b8a97fe-43eb-5c7c-b384-2a5b35f8aa1e"
                }
            },
            {
                "id": "8a89cbcd-d589-5cf1-9ec3-8d2508d79c53",
                "type": "sms_code_verify",
                "option": {
                    "code": "${voipbin.conversation_message.text}"
                }
            },
            {
                "id": "dd3349ed-2fe7-59c8-8d2c-ae8fd27feec6",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.result}",
                    "value_type": "string",
                    "value_string": "success",
                    "false_target_id": "c3eebcba-7ba1-5f06-8d8c-a24f9370b60a"
                }
            },
            {
                "id": "798014f9-4ffa-5f0d-bf2c-f97178c0015f",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Thank you. Your phone number ${verify.phone_number} is verified."
                }
            },
            {
                "id": "4673c936-8d26-5a84-9775-39a6f54f7d2c",
                "type": "stop"
            },
            {
                "id": "c3eebcba-7ba1-5f06-8d8c-a24f9370b60a",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.result}",
                    "value_type": "string",
                    "value_string": "mismatch",
                    "false_target_id": "425caee6-f5a9-5243-b6d9-9fc586c5f8c7"
                }
            },
            {
                "id": "af9c9ecd-b08d-5321-924e-e61333692f73",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "That code is not correct. You have ${verify.remaining_attempts} attempts left."
                }
            },
            {
                "id": "5b8aa8e4-7491-56d3-b185-5cff44c0474e",
                "type": "stop"
            },
            {
                "id": "425caee6-f5a9-5243-b6d9-9fc586c5f8c7",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.result}",
                    "value_type": "string",
                    "value_string": "invalid_format",
                    "false_target_id": "cfb62612-b7db-5f09-ad1d-63c87ddaec01"
                }
            },
            {
                "id": "24265dfa-e4b9-5337-aaf5-9fc8ff57d741",
                "type": "goto",
                "option": {
                    "target_id": "5b8a97fe-43eb-5c7c-b384-2a5b35f8aa1e",
                    "loop_count": 1
                }
            },
            {
                "id": "cfb62612-b7db-5f09-ad1d-63c87ddaec01",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.result}",
                    "value_type": "string",
                    "value_string": "locked",
                    "false_target_id": "76c4fc4a-5407-50c9-8e1d-1bb915a4269b"
                }
            },
            {
                "id": "65189985-5a6f-585b-bc03-1979316cb8e6",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Too many wrong codes. Please send your phone number again to get a new code."
                }
            },
            {
                "id": "1fde9c92-7082-5b28-a390-55fc6b3b72eb",
                "type": "stop"
            },
            {
                "id": "76c4fc4a-5407-50c9-8e1d-1bb915a4269b",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.result}",
                    "value_type": "string",
                    "value_string": "expired",
                    "false_target_id": "7d8c1028-8c7a-5fda-b9b9-e72fdcce48ae"
                }
            },
            {
                "id": "f82d7ed4-9728-5d18-88f2-efecd9ab831d",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "The code has expired. Please send your phone number again to get a new code."
                }
            },
            {
                "id": "fb9b7071-96f4-5c6f-a5ae-410a6143b038",
                "type": "stop"
            },
            {
                "id": "7d8c1028-8c7a-5fda-b9b9-e72fdcce48ae",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Please send your phone number again to get a new code."
                }
            },
            {
                "id": "960614ad-0707-5adc-881f-a3b471ca3bb6",
                "type": "stop"
            },
            {
                "id": "5b8a97fe-43eb-5c7c-b384-2a5b35f8aa1e",
                "type": "sms_code_issue",
                "option": {
                    "phone_number": "${voipbin.conversation_message.text}",
                    "code_length": 6,
                    "message": "Example Shop: your verification code is ${verify.code}. It expires in 5 minutes."
                }
            },
            {
                "id": "611455c3-db7c-5b41-8139-04e61fe50ba6",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.issue_result}",
                    "value_type": "string",
                    "value_string": "sent",
                    "false_target_id": "77a79ffb-270c-5bd4-ae4f-200952393eef"
                }
            },
            {
                "id": "4bce3817-02bf-5f7a-b382-f906dfdc9351",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "I sent a 6 digit code to your phone number. ${verify.sender_note} Please enter the code here. If it does not arrive in a few minutes, send your phone number again."
                }
            },
            {
                "id": "f8f4c0c3-5228-5069-b7e4-da138514f6ba",
                "type": "stop"
            },
            {
                "id": "77a79ffb-270c-5bd4-ae4f-200952393eef",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.issue_reason}",
                    "value_type": "string",
                    "value_string": "invalid_number",
                    "false_target_id": "5d2e8b1a-6c41-5f0e-9a73-1b4c8e2d7f10"
                }
            },
            {
                "id": "da856cd7-03c7-50bc-babe-66be3d0039ec",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Please send your phone number with the country code, starting with + (for example +1 415 555 0123). Leave out the 0 that some countries put after the country code."
                }
            },
            {
                "id": "294cbfb0-243e-5a5a-a1b7-1977f01f8ffd",
                "type": "stop"
            },
            {
                "id": "5d2e8b1a-6c41-5f0e-9a73-1b4c8e2d7f10",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.issue_reason}",
                    "value_type": "string",
                    "value_string": "destination_not_allowed",
                    "false_target_id": "d120c190-7f71-5bb3-9bd6-b070687ac080"
                }
            },
            {
                "id": "9a7c3e52-0b8d-5e64-8f21-c5d6a4b7e390",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Sorry, verification codes cannot be sent to this phone number. Please use another number."
                }
            },
            {
                "id": "e1f4a6c8-2d3b-5a79-b0c1-7d8e9f203a4b",
                "type": "stop"
            },
            {
                "id": "d120c190-7f71-5bb3-9bd6-b070687ac080",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.issue_reason}",
                    "value_type": "string",
                    "value_string": "rate_limited",
                    "false_target_id": "f42a3388-a2b2-55ee-9bd4-06b6ec539b44"
                }
            },
            {
                "id": "7ab7a207-6890-5960-9172-adcb86c021e9",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Too many codes were requested. Please wait a while and try again."
                }
            },
            {
                "id": "73d56e98-43d0-5ed2-b851-89b403af2e6d",
                "type": "stop"
            },
            {
                "id": "f42a3388-a2b2-55ee-9bd4-06b6ec539b44",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.issue_reason}",
                    "value_type": "string",
                    "value_string": "daily_cap",
                    "false_target_id": "34c672d0-56f7-54a1-a2b9-0c8ab8a9833e"
                }
            },
            {
                "id": "5ce9673f-8b0f-5eaa-9117-f9c6824874b5",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Verification is not available right now. Please try again later."
                }
            },
            {
                "id": "f3c825c2-89e5-54ba-b98f-84b9bd8885ff",
                "type": "stop"
            },
            {
                "id": "34c672d0-56f7-54a1-a2b9-0c8ab8a9833e",
                "type": "condition_variable",
                "option": {
                    "condition": "==",
                    "variable": "${verify.issue_reason}",
                    "value_type": "string",
                    "value_string": "already_verified",
                    "false_target_id": "06a49603-5218-5286-a600-f7a0c05cf892"
                }
            },
            {
                "id": "f4cf88f5-6dee-5793-a0d1-7aa5730b0c57",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Your phone number is already verified in this chat."
                }
            },
            {
                "id": "4e260185-18fa-581c-8948-bd88b4dcd9df",
                "type": "stop"
            },
            {
                "id": "06a49603-5218-5286-a600-f7a0c05cf892",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Verification is not available right now. Please contact us another way."
                }
            },
            {
                "id": "3872c3ad-9727-5f54-88eb-6c20a42563e3",
                "type": "stop"
            }
        ]
    }

.. _flow-tutorial-scenario-webchat_sms_verification_three_actions:

Webchat phone number verification by three actions
--------------------------------------------------

The same verification with three actions: :ref:`verification_check <flow-struct-action-verification_check>`, :ref:`phone_number_collect <flow-struct-action-phone_number_collect>` and :ref:`sms_verification <flow-struct-action-sms_verification>`. Set the flow as ``message_flow_id`` of the :ref:`webchat widget <webchat-struct-widget-widget>`. Every message of the visitor starts the flow again from its first action, except while the conversation is assigned to an agent, so the actions go in this order, and each of them does one step and, when the visitor must send the next message, ends the run. For a new flow, :ref:`one action <flow-tutorial-scenario-webchat_visitor_verification>` does the same verification.

.. code::

    verification_check   (next_id = main flow)
        verified   ---------------------------------------> main flow
        code waiting or failed (pending_target_id) -------> sms_verification
        otherwise  (none_target_id) ----------------------> phone_number_collect
    phone_number_collect
        a phone number -> voipbin.collect.phone_number ---> sms_verification
        otherwise -> ask_phone / invalid_number, run ends
    sms_verification   (phone_number = ${voipbin.collect.phone_number}, next_id = main flow)
        no code waiting -> sends the code, "code_sent", run ends
        code waiting -> checks the text of the visitor:
            right code    -> "verified", main flow
            wrong input   -> "wrong_code", run ends
            attempts used, a send is left -> "retry", run ends (the visitor sends the number again)
            attempts used, no send left   -> failed (failure_target_id or the "failed" text)
            code_timeout passed           -> failed (code_expired)
    main flow
    stop                      (only when there is a failure flow)
    failure flow              (failure_target_id)

.. code::

    visitor: hello                     --> "Please enter your phone number ..."          (ask_phone)
    visitor: +15550100123              --> SMS sent, "We sent a verification code ..."   (code_sent)
    visitor: 123 456 (wrong code)      --> "That is not a valid code ..."                (wrong_code)
    visitor: 654 321 (right code)      --> "Thank you ..." (verified), main flow runs
    visitor: when do you open?         --> main flow (the visitor is verified)

Notes:

* The order of the actions matters. ``verification_check`` must be first and its ``next_id`` must be the first action of the main flow: without it a verified visitor goes on with the next action of the list, ``phone_number_collect``, and is asked for the phone number again. ``sms_verification`` also needs ``next_id`` of the main flow, because the action after it in the list is the main flow only when you place it there.
* The ``stop`` action after the main flow keeps a verified visitor out of the failure flow, which follows it in the list. A flow without a failure flow does not need it.
* The number that the visitor sends in the same message reaches ``sms_verification`` through ``voipbin.collect.phone_number``. In the next message the variable is empty, because the message starts a new run, and ``sms_verification`` only checks the code.
* The visitor asks for the code again by sending the phone number again, after the attempts of the code are used up. The phone number sent while a code is waiting is a wrong attempt like any other text.
* ``max_retries`` is the number of sends after the first one (0 by default: the code is sent once). When the attempts of the last code are used up, the verification fails and every later message of the visitor fails at once, for up to 24 hours: ``verification_check`` sends it to ``sms_verification``, which answers with ``failure_target_id`` or the ``failed`` text. ``failure_target_id`` is the place for what comes next. It runs again for every later message, so do not put an action that costs money there. Do not use ``queue_join`` either: it works only in calls and is skipped in a webchat conversation. For a hand over to a person, assign the conversation to an agent; the flow does not run while it is assigned.
* A phone number with the country code and a code of 4 to 8 digits are told apart by the ``+``: ``phone_number_collect`` answers a text of up to 8 digits without separators, or up to 6 digits with separators, with ``ask_phone`` (it is not a phone number). A text that looks like a phone number but is not in E.164 format gets ``invalid_number``: 9 or more digits without ``+``, 7 or more digits with separators such as ``555-0123``, or a number with ``+`` that cannot be used.
* ``sms_verification`` sends a real SMS, or an MMS when the text is longer than one segment (see :ref:`Long texts <message-overview-long-text>`), for every code, and your messaging provider charges you for it. Do not use it together with ``sms_code_issue`` or ``sms_code_verify`` in the same flow.
* The phone number of the visitor is an option of the ``sms_verification`` action, so it is in the executed action that the API returns and in its webhook. The platform does not write it to its logs.

.. code::

    {
        "name": "Webchat SMS verification (three actions)",
        "detail": "Verifies the phone number of a webchat visitor with verification_check, phone_number_collect and sms_verification.",
        "actions": [
            {
                "id": "414e1dc1-9c74-429e-b557-2a048d439780",
                "type": "verification_check",
                "next_id": "512cb30c-77bb-4454-9461-3eaa36c7d342",
                "option": {
                    "pending_target_id": "b76c703a-f748-4592-a0a9-9022ec4e8f21",
                    "none_target_id": "4c72a132-bd63-48de-9593-47f0fb1055e6"
                }
            },
            {
                "id": "4c72a132-bd63-48de-9593-47f0fb1055e6",
                "type": "phone_number_collect",
                "option": {
                    "prompts": {
                        "ask_phone": "Please enter your phone number with the country code, for example +15550100123.",
                        "invalid_number": "That phone number is not valid. Please enter it with + and the country code, for example +15550100123."
                    }
                }
            },
            {
                "id": "b76c703a-f748-4592-a0a9-9022ec4e8f21",
                "type": "sms_verification",
                "next_id": "512cb30c-77bb-4454-9461-3eaa36c7d342",
                "option": {
                    "phone_number": "${voipbin.collect.phone_number}",
                    "message": "Example Shop: your verification code is ${verify.code}. It expires in 5 minutes.",
                    "code_length": 6,
                    "max_attempts": 3,
                    "max_retries": 1,
                    "code_timeout": 300,
                    "prompts": {
                        "verified": "Thank you. Your phone number is verified."
                    },
                    "failure_target_id": "684ea3b1-dfdf-4564-998f-ef00b348a521"
                }
            },
            {
                "id": "512cb30c-77bb-4454-9461-3eaa36c7d342",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Your phone number ${verify.phone_number} is verified in this chat. Your request can continue here."
                }
            },
            {
                "id": "e19fa668-62db-4a59-a871-34257ddfca84",
                "type": "stop"
            },
            {
                "id": "684ea3b1-dfdf-4564-998f-ef00b348a521",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "We could not verify your phone number in this chat. Please contact our support team."
                }
            },
            {
                "id": "0b2b9ea2-3b0d-4ac0-9168-2d469b56ce80",
                "type": "stop"
            }
        ]
    }

.. _flow-tutorial-scenario-webchat_email_verification:

Webchat email verification
++++++++++++++++++++++++++
Learn that the visitor of a webchat can read an email address. The flow uses :ref:`verification_check <flow-struct-action-verification_check>` with ``method`` ``email``, :ref:`email_collect <flow-struct-action-email_collect>` and :ref:`email_verification <flow-struct-action-email_verification>`. Set it as ``message_flow_id`` of the :ref:`webchat widget <webchat-struct-widget-widget>`. Every message of the visitor starts the flow again from its first action, except while the conversation is assigned to an agent, so the actions go in this order:

.. code::

    verification_check   (method = email, next_id = main flow)
        verified ------------------------------------------> main flow
        code waiting or failed (pending_target_id) --------> email_verification
        otherwise  (none_target_id) -----------------------> email_collect
    email_collect
        an address -> voipbin.collect.email ---------------> email_verification
    email_verification   (email = ${voipbin.collect.email}, next_id = main flow)
    main flow
    stop
    failure flow         (failure_target_id)

Notes:

* Set ``method`` of ``verification_check`` to ``email``. Without it the check reads the SMS verification.
* A visitor who did not get the email sends the address again. By default the code can be sent one more time (``max_retries``).
* Keep the ``stop`` action after the main flow, so that a verified visitor does not run into the failure flow.
* Every sent code is a real email that your email provider can charge you for. Its subject and content are not stored in the email history.

.. code::

    {
        "name": "Webchat email verification (three actions)",
        "detail": "Verifies the email address of a webchat visitor with three actions. verification_check with method email branches by the stored state, email_collect asks for and checks the address, and email_verification sends the code and checks it. Every visitor message runs the flow from the first action, except while the conversation is assigned to an agent, so the layout matters: the verified visitors go to the main flow, the stop action after it keeps them out of the failure flow, and the failure flow follows it. Place the three actions first.",
        "actions": [
            {
                "id": "3f6c2a10-8e1d-4b7a-9c3e-0d5b7a1f0001",
                "type": "verification_check",
                "next_id": "3f6c2a10-8e1d-4b7a-9c3e-0d5b7a1f0004",
                "option": {
                    "method": "email",
                    "pending_target_id": "3f6c2a10-8e1d-4b7a-9c3e-0d5b7a1f0003",
                    "none_target_id": "3f6c2a10-8e1d-4b7a-9c3e-0d5b7a1f0002"
                }
            },
            {
                "id": "3f6c2a10-8e1d-4b7a-9c3e-0d5b7a1f0002",
                "type": "email_collect",
                "option": {
                    "prompts": {
                        "ask_email": "Please enter your email address, for example name@example.com."
                    }
                }
            },
            {
                "id": "3f6c2a10-8e1d-4b7a-9c3e-0d5b7a1f0003",
                "type": "email_verification",
                "next_id": "3f6c2a10-8e1d-4b7a-9c3e-0d5b7a1f0004",
                "option": {
                    "email": "${voipbin.collect.email}",
                    "subject": "Example Shop verification code",
                    "message": "Example Shop: your verification code is ${verify.code}. It expires in 10 minutes.",
                    "code_length": 6,
                    "max_attempts": 3,
                    "max_retries": 1,
                    "code_timeout": 600,
                    "prompts": {
                        "verified": "Thank you. Your email address is verified."
                    },
                    "failure_target_id": "3f6c2a10-8e1d-4b7a-9c3e-0d5b7a1f0006"
                }
            },
            {
                "id": "3f6c2a10-8e1d-4b7a-9c3e-0d5b7a1f0004",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Your email address ${verify.email} is verified in this chat. Your request can continue here."
                }
            },
            {
                "id": "3f6c2a10-8e1d-4b7a-9c3e-0d5b7a1f0005",
                "type": "stop"
            },
            {
                "id": "3f6c2a10-8e1d-4b7a-9c3e-0d5b7a1f0006",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "We could not verify your email address in this chat. Please contact our support team."
                }
            },
            {
                "id": "3f6c2a10-8e1d-4b7a-9c3e-0d5b7a1f0007",
                "type": "stop"
            }
        ]
    }
