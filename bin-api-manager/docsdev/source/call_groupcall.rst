.. _call-groupcall:

Groupcall
=========
The Groupcall feature in VoIPBin is a blast calling functionality that enables team members to communicate in real-time. When a Group Call is initiated, an alert is sent to all team members, allowing them to join the call with a single click. The feature uses VoIP technology to enable high-quality audio communication and offers benefits such as increased productivity, improved collaboration, and enhanced connectivity.

.. note:: **AI Implementation Hint**

   Groupcalls create multiple simultaneous outbound calls, each of which is individually chargeable. The number of calls created equals the number of destinations in the groupcall request. Use ``call_ids`` in the groupcall response to track the status of each individual call via ``GET /calls/{call-id}``.

Ringall
-------
Ringall sends the dial request to all destinations simultaneously.

The ringall ring method is a way to make calls to multiple destinations simultaneously. When you initiate a groupcall using the ringall method, VoIPBin will place calls to all of the destinations on your list at once.
This means that each destination's phone will start ringing simultaneously, and the person who answers first will begin executing the call flow specified for that groupcall, while all other destinations that have not yet been answered will be hung up immediately.
This ensures that only one call is active at a time and the call flow is executed by the person who answered first.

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

The diagram shows the sequence of events for a Group Call request in VoIPBin with two destination endpoints, Destination-1 and Destination-2.
* The Client initiates the Group Call request by sending a request message to the VoIPBin server.
* The server then sends a Dial message to Destination-1 and Destination-2 to establish the call.
* After Destination-2 answers the call, it sends an Answer message back to the server.
* The VoIPBin cancels the call to Destination-1 by sending a Cancel message to Destination-1.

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

   With ``linear`` ring method, the ``dial_timeout`` of the request applies to each destination in turn. The total time to reach the last destination is the sum of all individual dial timeouts. For example, with 5 destinations and a 30-second timeout each, the last destination will not be tried until up to 150 seconds have elapsed. Plan your destination order and timeouts accordingly.

Unregistered extension destination
----------------------------------
When ``POST /groupcalls`` is called with a single ``extension`` destination and the ``ringall`` method, and no SIP phone is currently registered for that extension, the API returns ``409 Conflict`` with the reason ``EXTENSION_NOT_REGISTERED`` and no groupcall is started, unless the extension can ring by push: its agent has a push device and is not ringing by push for another call (see :ref:`Ringing the app by push <call-groupcall-push>`). Register a SIP phone for the extension, or the push device of the agent, and retry. A groupcall with multiple destinations, or with the ``linear`` ring method, starts asynchronously and still returns ``200``; unregistered extensions in it without a push device are skipped.

.. _call-groupcall-push:

Ringing the app by push
-----------------------
A destination of type ``agent`` or ``extension`` also rings the VoIPbin mobile app of the agent by push notification, when the agent has a registered push device (see the push device endpoints in the :ref:`Agent overview <agent-overview>`). The push rings next to the registered SIP phones, or alone when none is registered. This applies to every call that is placed as a groupcall: queue calls, calls to an agent, transfers, adding a participant, ``POST /calls`` and ``POST /groupcalls``, and the ``call`` flow action.

* The first answer wins, from a SIP phone or from the app. The other side stops ringing.
* The call the app answers is a normal call of the groupcall. It appears in ``call_ids`` only once the app answers, so a groupcall that only rings by push has an empty ``call_ids`` and ``call_count`` of ``0`` while it is ``progressing``.
* A push ring lasts up to the ``dial_timeout``, and never more than 60 seconds. When no phone and no app answers, the groupcall ends, or moves to the next destination.
* The app does not report a declined or ignored notification. A ring that only the app can answer therefore ends after up to 60 seconds, not at once.
* A SIP phone that is busy or declines also ends the push ring, once no other SIP phone of the destination is still ringing.
* An agent rings by push for one call at a time. A self-hosted installation can push only to an app built for its own push service.

Nested groupcall
----------------
A nested groupcall is a groupcall that is included as one of the destinations in another groupcall. When a groupcall with a nested groupcall is initiated, the nested groupcall is also initiated, creating a "nested" groupcall within the main groupcall.

For example, let's say you have a groupcall with the following list of destinations: Destination A, Destination B, and Destination C. Destination C is a nested groupcall that includes its own list of destinations: Destination X and Destination Y.

When you initiate the main groupcall, VoIPBin will begin calling Destination A and Destination B simultaneously according to the ring method you've specified (either ringall or linear). When it reaches Destination C, the nested groupcall is initiated and VoIPBin will begin calling Destination X and Destination Y according to the ring method specified in the nested groupcall.

Once a destination in the nested groupcall has answered the call, the flow specified for that groupcall is executed. The child groupcall informs the master groupcall that it has answered the call, level by level up to the top groupcall. Every groupcall on that path records the answer in ``answer_groupcall_id`` and ``answer_call_id`` and publishes the ``groupcall_progressing`` event, and no remaining destination of the main groupcall list is called.

With the answer method ``hangup_others``, all other calls and nested groupcalls are hung up. Only one answer wins: a destination that answers after another one already answered, or after the groupcall started to hang up, is hung up. Without an answer method, a groupcall does not hang up its other calls on an answer.

A groupcall ends, and publishes ``groupcall_hangup``, when all of its calls and nested groupcalls have ended, or when there is nothing left that can be dialed.

In VoIPBin, the main groupcall is considered the "master" groupcall and the nested groupcall is considered a "chained" groupcall. Each chained groupcall is assigned a unique ID, and the IDs of all chained groupcalls are stored in a list within the master groupcall. This allows VoIPBin to keep track of all nested groupcalls and their current status within the main call.

It is also possible to have chained groupcalls within chained groupcalls, creating multiple levels of nesting. This means that a nested groupcall can itself include another groupcall as one of its destinations, forming a chain of groupcalls. The nested groupcalls can continue to be chained in a cascading manner, allowing for complex call flows and routing scenarios.

For example, the main groupcall may include a chained groupcall as one of its destinations, and that chained groupcall may, in turn, include another chained groupcall within it. This nesting can extend to multiple levels, providing a highly flexible and customizable approach to call routing and management.

By allowing nested and chained groupcalls, VoIPBin empowers users to design and implement intricate call flows that cater to their specific needs. This functionality opens up possibilities for applications such as multi-level call routing, call forwarding to different departments or teams, and advanced call handling scenarios.

The ability to include nested groupcalls within a main groupcall is a powerful feature that allows for more complex call flows and routing strategies. It can be used, for example, to create more sophisticated call routing trees that can handle a wide range of call scenarios and use cases.

.. code::

    groupcall1            destinationA        destinationB        destinationC
        |----- ring ---------->|                   |       (groupcall destination linear)
        |----- ring ------------------------------>|                   |                         groupcall2        destinationX        destinationY
        |----- ring -------------------------------------------------->|-- start a nested groupcall-->|                 |                   |
        |                      |                   |                                                  |----- ring ----->|                   |
        |                      |                   |                                                  |<-- no answer ---|                   |
        |                      |                   |                                                  |----- ring ------------------------->|
        |                      |                   |                                                  |<-- answer --------------------------|
        |<---------------------------------------- inform that groupcall2 got answered call ----------|
        |----- cancel -------->|                   |
        |----- cancel ---------------------------->|

.. note:: **AI Implementation Hint**

   Nested groupcalls multiply the number of outbound calls created. A master groupcall with 3 destinations, where one destination is a nested groupcall with 3 more destinations, can create up to 5 simultaneous calls (with ``ring_all``). Each call is individually chargeable. An agent or extension destination inside a groupcall with multiple destinations is also a nested groupcall. When the nested groupcall answers, the master cancels all remaining unanswered calls across all levels.
