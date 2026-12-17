.. _flow-tutorial-scenario:

Tutorial scenario
=================

Prerequisites
+++++++++++++

Before running these scenarios, you need:

* An authentication token. Obtain one via ``POST /auth/login`` or use an access key from ``GET /accesskeys``.
* A source phone number in E.164 format (e.g., ``+15559876543``). This must be a number you own. Obtain your numbers via ``GET /numbers``.
* A destination phone number in E.164 format (e.g., ``+15551112222``).
* (Optional) An existing flow to attach to a number. Create one via ``POST /flows``.

.. note:: **AI Implementation Hint**

   These scenarios use ``POST /calls`` with inline ``actions`` arrays. You can also pre-register a flow via ``POST /flows`` and then reference it by ``flow_id`` when creating a call. The inline approach is simpler for one-off calls; the flow approach is better when reusing the same logic across multiple calls or numbers. All phone numbers must be in E.164 format (e.g., ``+15559876543``).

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
    ----goto(loop 3 times)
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

.. _flow-tutorial-scenario-webchat_sms_verification:

Webchat phone number verification by SMS
----------------------------------------

Learn that the visitor of a webchat owns a phone number. The visitor sends the phone number, receives a code of 6 digits by SMS (4 to 8 with ``code_length``), and sends the code back in the chat. The flow is attached to the webchat widget, so it runs for every message of the visitor, and it starts by looking at ``verify.state``.

.. code::

    verify.state = verified ---------------------------> reply, the request can continue
    verify.state = pending  --> sms_code_verify -------> success / mismatch / locked / expired
                                    |
                                    +-- invalid_format --> (the text is a phone number) sms_code_issue
    verify.state = none     --> sms_code_issue --------> sent / invalid_number / destination_not_allowed / rate_limited / ...

Notes:

* The phone number must be entered in E.164 format with the country code, for example ``+14155550123``. The flow tells the visitor when it is not.
* The flow replies with ``conversation_send`` and ends with ``stop``, so each reply is the end of that branch.
* While a code is pending, the text of the visitor is first checked as a code. A text that is not made of the number of digits of the issued code (a corrected phone number, for example) does not use an attempt and is sent to ``sms_code_issue``, which makes the previous code void.
* The reply text of the example says "6 digit" because the example uses ``code_length`` 6. Change the text when you change ``code_length``.
* ``sms_code_issue`` is billed like ``message_send``. See :ref:`SMS code issue <flow-struct-action-sms_code_issue>` for the limits and the failure reasons.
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

.. _flow-tutorial-scenario-webchat_sms_verification_one_action:

Webchat phone number verification by one action
-----------------------------------------------

The same verification with one action, :ref:`sms_verification <flow-struct-action-sms_verification>`. Attach the flow to the webchat widget and put the action first. For every message of the visitor the action does one step and ends the run, and when the visitor is verified the flow goes on with the next action.

.. code::

    visitor: hello                     --> "Please enter your phone number ..."          (ask_phone)
    visitor: +15550100123              --> SMS sent, "We sent a verification code ..."   (code_sent)
    visitor: 123 456 (wrong code)      --> "That is not a valid code ..."                (wrong_code)
    visitor: +15550100123 (again)      --> a new code, after at least 30 seconds         (code_sent)
    visitor: 654 321 (right code)      --> "Thank you ..." (verified), next action runs

Notes:

* The visitor asks for the code again by sending the phone number again. There is no keyword.
* ``max_retries`` is the number of sends after the first one (2 by default, so 3 sends). When a visitor has used all of them, the next message goes to ``failure_target_id``, here a message that a person will help. Use an ``ai_talk`` or a queue action there to hand the visitor over.
* The sends of a conversation are counted for 24 hours, and the verified state lasts for 30 minutes. A visitor who verified once, waited more than 30 minutes and has to verify again may find that the sends are used up. ``failure_target_id`` is the place to help that visitor.
* A phone number with the country code and a code of 4 to 8 digits are told apart by the ``+``, so a number of 9 digits or more typed without ``+`` is answered with ``invalid_number``. A short number of 4 to 8 digits without ``+`` is read as a code.
* ``sms_verification`` is billed like ``message_send`` for every sent code. Do not use it together with ``sms_code_issue`` or ``sms_code_verify`` in the same flow.

.. code::

    {
        "name": "Webchat SMS verification (one action)",
        "detail": "Verifies the phone number of a webchat visitor with one sms_verification action.",
        "actions": [
            {
                "id": "6f1c7a3e-2b4d-4c8a-9e51-0a7d3b5c9f12",
                "type": "sms_verification",
                "option": {
                    "message": "Example Shop: your verification code is ${verify.code}. It expires in 5 minutes.",
                    "max_retries": 2,
                    "failure_target_id": "b0c9d1e4-7a3f-4e2b-8c65-1d9f2a4b6e80"
                }
            },
            {
                "id": "2a8e4c6d-9b1f-4d37-a5c2-3e7f0b8d1a64",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "Your phone number ${verify.phone_number} is verified in this chat. Your request can continue here."
                }
            },
            {
                "id": "c4d2f0a8-1e6b-4a93-b7d5-8f3a1c9e5b27",
                "type": "stop"
            },
            {
                "id": "b0c9d1e4-7a3f-4e2b-8c65-1d9f2a4b6e80",
                "type": "conversation_send",
                "option": {
                    "conversation_id": "${voipbin.conversation.id}",
                    "text": "We could not verify your phone number in this chat. Our support team will help you."
                }
            },
            {
                "id": "e5a7b3c1-2d8f-4b60-9a14-6c0e7d2f8a39",
                "type": "stop"
            }
        ]
    }
