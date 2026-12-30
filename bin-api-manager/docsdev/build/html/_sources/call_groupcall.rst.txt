.. _call-groupcall:

Groupcall
=========
A groupcall calls a list of destinations together, all at once or one by one, until one of them answers. The call that is answered runs the flow of the groupcall.

.. note:: **AI Implementation Hint**

   A groupcall creates outbound calls, and each call to a phone number is chargeable. One destination can create more than one call: an ``extension`` creates a call for each registered phone, and an ``agent`` creates calls for its addresses. ``call_ids`` in the response has only the calls that the groupcall created directly. An ``agent`` or ``extension`` destination can be in ``groupcall_ids`` instead. Get each of those with ``GET /groupcalls/{id}`` and look at its ``call_ids`` and ``groupcall_ids`` in the same way, then use ``GET /calls/{call-id}`` for each call. With ``linear``, an ID is added when its destination is dialed.

Ringall
-------
Ringall sends the dial request to all destinations simultaneously.

With the ``ring_all`` ring method, VoIPBin calls all of the destinations at once, and their phones ring at the same time.
The call that answers runs the flow of the groupcall. With ``answer_method`` ``hangup_others``, all other calls that are not answered are hung up, so only one call stays. Without an answer method, the other phones keep ringing and each call that is answered runs the flow.

.. code::

    Client           VoIPBin        Destination-1    Destination-2
    |                  |                |                |
    |    Groupcall     |                |                |
    |    request       |                |                |
    |----------------->|                |                |
    |                  |                |                |
    |                  | Dial           |                |
    |                  |--------------->|                |
    |                  |                |                |
    |                  | Dial           |                |
    |                  |-------------------------------->|
    |                  |                |                |
    |                  |                |         Answer |
    |                  |<--------------------------------|
    |                  |                |                |
    |                  | Cancel         |                |
    |                  |--------------->|                |

The diagram shows a groupcall with two destinations and ``answer_method`` ``hangup_others``.

* The client sends the groupcall request to VoIPBin.
* VoIPBin dials Destination-1 and Destination-2.
* Destination-2 answers the call.
* VoIPBin cancels the call to Destination-1.

.. note:: **AI Implementation Hint**

   With ``ring_all``, if no destination answers within the dial timeout, the calls end with ``hangup_reason: "noanswer"``. ``POST /groupcalls`` accepts an optional ``dial_timeout`` in **milliseconds**: ``0`` or omitted uses the default of 60000 ms, otherwise the value must be between 5000 and 120000. A value that is not a whole second is rounded up to the next second. The same value applies to every call of the groupcall, including the calls to agents, extensions and nested groupcalls.

Linear
------
The linear ring method is a way to call a list of destinations one by one, in a specific order.

When you initiate a groupcall using the linear method, VoIPBin will call the first destination on your list. If that destination does not answer, VoIPBin will move on to the next destination on the list and call it instead.
This process will continue until one of the destinations answers the call, at which point the call flow specified for the groupcall will be executed. After an answer, no further destination is called, also when the answered call ends. A destination that cannot be reached (for example, an extension without a registered phone whose agent has no push device) is skipped. If all of the destinations on the list have been called and none of them have answered, the call will end without any further action.

The linear method is useful when you want to call a list of destinations in a specific order and don't want to simultaneously ring all destinations at once.

For example, you might use the linear method for a sales team to call potential clients one by one, in a specific order based on priority.

.. code::

    groupcall1            destinationA       destinationB        destinationC
        |----- ring ---------->|                   |                   |
        |<---- no answer ------|                   |                   |
        |                      |                   |                   |
        |----- ring ------------------------------>|                   |
        |<---- no answer --------------------------|                   |
        |                      |                   |                   |
        |----- ring -------------------------------------------------->|
        |<---- answer -------------------------------------------------|

.. note:: **AI Implementation Hint**

   With ``linear`` ring method, the ``dial_timeout`` of the request applies to each destination in turn. The longest time before the last destination is dialed is the sum of the timeouts of the destinations before it. For example, with 5 phone numbers and a 30-second timeout each, the last one is dialed after up to 120 seconds. An ``agent`` destination with the ``linear`` ring method uses the timeout for each of its addresses. Plan your destination order and timeouts accordingly.

Unregistered extension destination
----------------------------------
When ``POST /groupcalls`` is called with a single ``extension`` destination and the ``ring_all`` method, and no SIP phone is currently registered for that extension, the API returns ``409 Conflict`` with the reason ``EXTENSION_NOT_REGISTERED`` and no groupcall is started, unless the extension can ring by push: its agent has a push device and is not ringing by push for another call (see :ref:`Ringing the app by push <call-groupcall-push>`). Register a SIP phone for the extension, or the push device of the agent, and retry. A groupcall with multiple destinations, or with the ``linear`` ring method, starts asynchronously and still returns ``200``; unregistered extensions in it without a push device are skipped.

.. _call-groupcall-push:

Ringing the app by push
-----------------------
A destination of type ``agent`` or ``extension`` also rings the VoIPbin mobile app of the agent by push notification, when the agent has a registered push device (see the push device endpoints in the :ref:`Agent overview <agent-overview>`). The push rings next to the registered SIP phones, or alone when none is registered. This applies to every call that is placed as a groupcall: queue calls, calls to an agent, transfers, adding a participant, ``POST /calls`` and ``POST /groupcalls``, and the ``call`` flow action.

* The first answer wins, from a SIP phone or from the app. The other side stops ringing.
* The call the app answers is a normal call of the groupcall. It appears in ``call_ids`` only once the app answers. Until then, the response of a groupcall that only rings by push has no ``call_ids`` and no ``call_count`` field.
* A push ring lasts up to the ``dial_timeout``, and never more than 60 seconds. When no phone and no app answers, the groupcall ends, or moves to the next destination.
* The app does not report a declined or ignored notification. A ring that only the app can answer therefore ends after up to 60 seconds, not at once.
* A SIP phone that is busy or declines also ends the push ring, once no other SIP phone of the destination is still ringing.
* An agent rings by push for one call at a time. A self-hosted installation can push only to an app built for its own push service.

Nested groupcall
----------------
A nested groupcall is a groupcall that VoIPBin creates inside another groupcall for an ``agent`` or ``extension`` destination, because such a destination can have more than one phone. You do not create it yourself: a groupcall cannot be given as a destination.

For example, a groupcall with ``ring_all`` has the destinations A, B and C. A and B are phone numbers. C is an agent with the ``linear`` ring method and two phone numbers, X and Y. VoIPBin calls A and B, and at the same time starts a nested groupcall for C (``groupcall2`` in the diagram). That groupcall starts one more nested groupcall (``groupcall3``), which calls X first and Y when X does not answer.

Once a destination in the nested groupcall has answered the call, the flow specified for that groupcall is executed. The child groupcall informs the master groupcall that it has answered the call, level by level up to the top groupcall. Every groupcall on that path records the answered call in ``answer_call_id`` and publishes the ``groupcall_progressing`` event. Every groupcall above the one that dialed the answered call also records the nested groupcall that answered in ``answer_groupcall_id``. No remaining destination of the main groupcall list is called.

With the answer method ``hangup_others``, all other calls and nested groupcalls are hung up. Only one answer wins: a destination that answers after another one already answered, or after the groupcall started to hang up, is hung up. Without an answer method, a groupcall does not hang up its other calls on an answer.

A groupcall ends, and publishes ``groupcall_hangup``, when all of its calls and nested groupcalls have ended, or when there is nothing left that can be dialed.

The main groupcall is the "master" groupcall. The IDs of its nested groupcalls are in ``groupcall_ids``, and each nested groupcall has the ID of its master in ``master_groupcall_id``. A nested groupcall can have nested groupcalls too, for example an agent whose addresses are extensions, or an agent with the ``linear`` ring method and two or more addresses.

.. code::

    groupcall1            destinationA        destinationB        destinationC
        |----- ring ---------->|                   |       (agent with linear ring method)
        |----- ring ------------------------------>|                   |                         groupcall3        destinationX        destinationY
        |----- ring -------------------------------------------------->|---- groupcall2 starts ------>|                 |                   |
        |                      |                   |                                                  |----- ring ----->|                   |
        |                      |                   |                                                  |<-- no answer ---|                   |
        |                      |                   |                                                  |----- ring ------------------------->|
        |                      |                   |                                                  |<-- answer --------------------------|
        |<-------------------- groupcall3 informs groupcall2, groupcall2 informs groupcall1 ----------|
        |----- cancel -------->|                   |
        |----- cancel ---------------------------->|

.. note:: **AI Implementation Hint**

   Nested groupcalls can create more calls than the number of destinations. A groupcall with 3 destinations, where one is an agent with the ``ringall`` ring method and 3 phone numbers, can create up to 5 calls at the same time (with ``ring_all``). Each call to a phone number is chargeable. With ``hangup_others``, an answer in a nested groupcall also ends the unanswered calls of the master groupcall and of its other nested groupcalls.
