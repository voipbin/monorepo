.. _variable-variable:

Variable
========

.. note:: **AI Implementation Hint**

   System variables use the ``voipbin.`` or ``verify.`` prefix and are written by the platform. Do not use these prefixes for your own variables: ``variable_set`` can overwrite a ``voipbin.`` variable, except those that begin with ``voipbin.poppy.``. Use the ``${voipbin.<category>.<field>}`` syntax to reference them in flow action text fields, webhook URLs, and conditional expressions.

Activeflow
----------
* ``voipbin.activeflow.id`` (UUID): The activeflow's unique identifier. Obtained from the current flow execution context.
* ``voipbin.activeflow.reference_type`` (String): The type of resource that triggered this flow (e.g., ``"call"``, ``"conversation"``).
* ``voipbin.activeflow.reference_id`` (UUID): The ID of the resource that triggered this flow (e.g., the call ID or conversation ID).
* ``voipbin.activeflow.reference_activeflow_id`` (UUID): The ID of the activeflow that this one follows: this activeflow was started by its ``on_complete_flow_id``, or by the ``on_end_flow_id`` of a recording, transcription or AI summary made in it. ``00000000-0000-0000-0000-000000000000`` if there is none.
* ``voipbin.activeflow.flow_id`` (UUID): The flow template ID used for this execution. Obtained from ``GET /flows``.
* ``voipbin.activeflow.complete_count`` (Integer): How many activeflows come before this one in its chain. ``0`` for the first one. An activeflow started by ``on_complete_flow_id`` or ``on_end_flow_id`` gets the value of the activeflow it follows plus ``1``. The highest value is ``4``: a chain has at most 5 activeflows, including the first one.

Flow
----
* ``voipbin.flow.reference_data`` (String): The call or conversation that triggered the flow, as a JSON string in the same format as ``GET /calls/{id}`` or ``GET /conversations/{id}``. It is read when the action runs. Empty for other reference types.

Call
----
* ``voipbin.call.id`` (UUID): The call's unique identifier. Obtained from ``GET /calls``.

Source address
++++++++++++++
* ``voipbin.call.source.name`` (String): Source address's display name.
* ``voipbin.call.source.detail`` (String): Source address's detail information.
* ``voipbin.call.source.target`` (String): Source address's target (e.g., phone number in E.164 format like ``+15551234567``).
* ``voipbin.call.source.target_name`` (String): Source address's target name.
* ``voipbin.call.source.type`` (String): Source address's type (e.g., ``"tel"``, ``"sip"``).

Destination address
+++++++++++++++++++
* ``voipbin.call.destination.name`` (String): Destination address's display name.
* ``voipbin.call.destination.detail`` (String): Destination address's detail information.
* ``voipbin.call.destination.target`` (String): Destination address's target (e.g., phone number in E.164 format).
* ``voipbin.call.destination.target_name`` (String): Destination address's target name.
* ``voipbin.call.destination.type`` (String): Destination address's type (e.g., ``"tel"``, ``"sip"``).

Others
++++++
* ``voipbin.call.direction`` (enum string): Call's direction (``"incoming"`` or ``"outgoing"``).
* ``voipbin.call.master_call_id`` (UUID): The master call's ID in a call chain. ``00000000-0000-0000-0000-000000000000`` if there is none.
* ``voipbin.call.digits`` (String): DTMF digits of the call. ``digits_receive`` adds each digit to the current value. During any other action, a digit replaces the value, except a digit that a verification in an AI call uses: it is not written. A ``branch`` action on this variable empties it.

Conversation
------------
Set when a flow is triggered by a message in a conversation or by the start of a webchat session (``reference_type`` is ``conversation``). At the start of a session there is no message, so the ``voipbin.conversation_message.*`` variables are empty.

Self address
++++++++++++
* ``voipbin.conversation.self.name`` (String): Self address's display name.
* ``voipbin.conversation.self.detail`` (String): Self address's detail information.
* ``voipbin.conversation.self.target`` (String): Self address's target (e.g., phone number in E.164 format).
* ``voipbin.conversation.self.target_name`` (String): Self address's target name.
* ``voipbin.conversation.self.type`` (String): Self address's type (e.g., ``"tel"``).

Peer address
++++++++++++
* ``voipbin.conversation.peer.name`` (String): Peer address's display name.
* ``voipbin.conversation.peer.detail`` (String): Peer address's detail information.
* ``voipbin.conversation.peer.target`` (String): Peer address's target (e.g., phone number in E.164 format).
* ``voipbin.conversation.peer.target_name`` (String): Peer address's target name.
* ``voipbin.conversation.peer.type`` (String): Peer address's type (e.g., ``"tel"``).

Conversation info
+++++++++++++++++
* ``voipbin.conversation.id`` (UUID): The conversation's unique identifier.
* ``voipbin.conversation.owner_id`` (UUID): The ID of the agent that the conversation is assigned to. ``00000000-0000-0000-0000-000000000000`` if it is not assigned.

Message
+++++++
* ``voipbin.conversation_message.id`` (UUID): The message's unique identifier.
* ``voipbin.conversation_message.text`` (String): The message's text content.
* ``voipbin.conversation_message.direction`` (enum string): The message's direction (e.g., ``"incoming"`` or ``"outgoing"``).

Webchat verification
---------------------
These variables are for the flows that run in a conversation. See ``sms_code_issue``, ``sms_code_verify`` and ``sms_verification`` in :ref:`Flow actions <flow-struct-action-sms_code_issue>`; ``sms_verification`` is described in :ref:`SMS verification <flow-struct-action-sms_verification>`, ``phone_number_collect`` in :ref:`Phone number collect <flow-struct-action-phone_number_collect>` and ``verification_check`` in :ref:`Verification check <flow-struct-action-verification_check>`. :ref:`visitor_verification <flow-struct-action-visitor_verification>` writes the variables of its method: the ones below for ``sms`` and the email variables for ``email``.

* ``verify.state`` (enum string): ``none``, ``pending`` (a code was sent and waits for the check) or ``verified``. Set when the activeflow is created and by the actions. A conversation whose verification failed is ``none``: the failure is not a state; ``verification_check`` reads it and sends the visitor to its ``pending_target_id``.
* ``verify.expire_at`` (String): When the code (``pending``) or the verified state (``verified``) expires, RFC 3339 in UTC.
* ``verify.phone_number`` (String): The verified phone number in E.164 format. Only when ``verify.state`` is ``verified``.
* ``verify.result`` (enum string): The result of ``sms_code_verify`` and of the check of a verification action.
* ``verify.remaining_attempts`` (Integer): The wrong tries that are left after ``sms_code_verify`` or the check of a verification action.
* ``verify.issue_result`` (enum string): ``sent`` or ``failed``. The result of ``sms_code_issue`` and of a verification action that sends a code or cannot complete.
* ``verify.issue_reason`` (enum string): The reason of a ``failed`` result of ``sms_code_issue`` and of a verification that ``sms_verification``, ``email_verification`` or ``visitor_verification`` cannot complete. ``retries_exhausted`` and ``code_expired`` are only for these actions.
* ``verify.sender_note`` (String): A note on how the sender number is shown at the destination.

* ``voipbin.collect.phone_number`` (String): The phone number that ``phone_number_collect`` found in the message of the visitor, in E.164 format. It is set only in the run of that message and is an empty string in the next run. It is not written to the logs of the platform.

These variables are about the email verification (``email_verification``, :ref:`Email verification <flow-struct-action-email_verification>`). They are separate from the variables above: ``verify.state`` and ``verify.phone_number`` are about the SMS verification only.

* ``verify.email_state`` (enum string): ``none``, ``pending`` or ``verified``.
* ``verify.email`` (String): The verified email address. Only when ``verify.email_state`` is ``verified``.
* ``verify.email_expire_at`` (String): When the code or the verified state expires, RFC 3339 in UTC.
* ``voipbin.collect.email`` (String): The address that ``email_collect`` found in the message of the visitor. It is set only in the run of that message.

``verify.result``, ``verify.remaining_attempts``, ``verify.issue_result`` and ``verify.issue_reason`` are also written by ``email_verification``; ``invalid_email`` is a reason of it.

All keys that begin with ``verify.`` are written by the platform only. A ``variable_set`` action for such a key is skipped, a variable with such a key that is given when a call or an activeflow is created is dropped, and an AI ``set_variables`` call with such a key is refused.

``verify.code`` is not a variable. It is a placeholder that is used only inside the ``message`` of ``sms_code_issue``, where it is replaced by the issued code; it is never stored as a variable, and in any other place it is an empty string. The ``message`` of ``sms_verification`` and ``visitor_verification`` and the ``subject`` and ``message`` of ``email_verification`` and ``visitor_verification`` use the same placeholder.

.. _variable-poppy:

Poppy sign-in
-------------
A message of the user of a :ref:`Poppy conversation <poppy-conversations>` that runs a flow starts a new activeflow, and these variables describe the sign-in of that message. They can not be set or deleted by a flow or through the API. A flow that is still running keeps them.

An AI conversation that spans several messages keeps the AI and the instructions it started with, also when a later branch of the flow names another AI. Its ``get_variables`` tool reads the variables of the current activeflow, so it sees a sign-in that happened during the conversation.

* ``voipbin.poppy.signed_in`` (String): ``true`` or ``false``.
* ``voipbin.poppy.scope`` (String): The scopes of the sign-in, space separated and sorted. Empty when signed out.
* ``voipbin.poppy.sign_in_method`` (String): ``phone`` or ``email``. Empty when signed out.
* ``voipbin.poppy.phone_number`` (String): The phone number the user signed in with. Empty when signed out or signed in by email.
* ``voipbin.poppy.email`` (String): The email address the user signed in with, in lowercase. Empty when signed out or signed in by phone.
* ``voipbin.poppy.history`` (String): Only with the scope ``voipbin:history``, else empty. A JSON array, oldest first, of ``{"role", "text", "created_at"}``: the newest messages with a text of the user and of the company in the other conversations of this Poppy that use the same account, at most 20 messages and 8 KB.
* ``voipbin.poppy.authorization_granted`` (String): Set by :ref:`poppy_authorization_request <flow-struct-action-poppy_authorization_request>`.

Queue
-----

The ``voipbin.queue.*`` and ``voipbin.queuecall.*`` variables are set when the call enters the queue and removed when the queuecall ends.

Queue info
++++++++++
* ``voipbin.queue.id`` (UUID): The entered queue's unique identifier. Obtained from ``GET /queues``.
* ``voipbin.queue.name`` (String): The entered queue's name.
* ``voipbin.queue.detail`` (String): The entered queue's detail description.

Queuecall info
++++++++++++++
* ``voipbin.queuecall.id`` (UUID): The created queuecall's unique identifier.
* ``voipbin.queuecall.timeout_wait`` (Integer): The queuecall's wait timeout in milliseconds.
* ``voipbin.queuecall.timeout_service`` (Integer): The queuecall's service timeout in milliseconds.

AI Call
-------
* ``voipbin.aicall.id`` (UUID): The created AI call's unique identifier.
* ``voipbin.aicall.ai_id`` (UUID): The ID of the AI configuration or team used. Obtained from ``GET /ais`` or ``GET /teams``.
* ``voipbin.aicall.ai_engine_model`` (String): The AI engine model name (e.g., ``"openai.gpt-5"``).
* ``voipbin.aicall.confbridge_id`` (UUID): The conference bridge ID hosting the AI call.
* ``voipbin.aicall.stt_language`` (String): The AI call's speech-to-text language (e.g., ``"en-US"``).
* ``voipbin.aicall.pipecatcall_id`` (UUID): The underlying Pipecat call's unique identifier.

AI Summary
----------
* ``voipbin.ai_summary.id`` (UUID): The created AI summary's unique identifier.
* ``voipbin.ai_summary.reference_type`` (String): The type of resource summarized (e.g., ``"call"``).
* ``voipbin.ai_summary.reference_id`` (UUID): The ID of the resource that was summarized.
* ``voipbin.ai_summary.language`` (String): The language of the summary (e.g., ``"en-US"``).
* ``voipbin.ai_summary.content`` (String): The generated summary text content.

Recording
---------
* ``voipbin.recording.id`` (UUID): The created recording's unique identifier. Obtained from ``GET /recordings``.
* ``voipbin.recording.reference_type`` (String): The type of resource being recorded (e.g., ``"call"``).
* ``voipbin.recording.reference_id`` (UUID): The ID of the resource being recorded (e.g., the call ID).
* ``voipbin.recording.format`` (String): The recording format. Always ``"wav"``.
* ``voipbin.recording.recording_name`` (String): The recording's name.
* ``voipbin.recording.filenames`` (String): The recording's file names, separated by commas.

Transcribe
----------
* ``voipbin.transcribe.id`` (UUID): The created transcribe's unique identifier. Obtained from ``GET /transcribes``.
* ``voipbin.transcribe.language`` (String): The transcription language (e.g., ``"en-US"``).
* ``voipbin.transcribe.direction`` (enum string): The transcription direction (``"in"``, ``"out"``, or ``"both"``).

Custom Variables
----------------
Custom variables can be set using the ``variable_set`` action. These variables are scoped to the current activeflow. A flow started by ``on_complete_flow_id`` or ``on_end_flow_id`` gets a copy of them.

Example of setting a custom variable:

.. code::

    {
        "type": "variable_set",
        "option": {
            "key": "user.selected_option",
            "value": "premium"
        }
    }

The variable can then be referenced as ``${user.selected_option}`` in subsequent actions.