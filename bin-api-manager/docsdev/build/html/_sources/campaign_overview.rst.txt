.. _campaign-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** High -- Campaigns coordinate multiple resources (outdials, outplans, queues) and run your ``actions``. Set up the outdial and the outplan, and a queue if agents take the calls, before you start a campaign.
   * **Cost:** Running a campaign makes real calls and messages. Your carrier and your messaging provider charge you for each of them.
   * **Async:** Yes. ``POST /campaigns`` creates the campaign in ``stop`` status. Set ``status`` to ``run`` via ``PUT /campaigns/{id}/status`` to start dialing. Poll ``GET /campaigns/{id}`` to monitor campaign state and progress.

VoIPBin's Campaign API provides a comprehensive platform for managing large-scale outbound communication campaigns. A campaign calls every target of a list, or runs a flow once for every target, and retries failed attempts.

With the Campaign API you can:

- Execute mass outbound calling campaigns
- Run a flow once for each target
- Configure intelligent retry strategies
- Monitor campaign progress in real-time
- Integrate with agent queues for live connections


How Campaigns Work
------------------
A campaign coordinates multiple resources to execute outbound communications efficiently.

**Campaign Architecture**

::

    +-----------------------------------------------------------------------+
    |                         Campaign System                               |
    +-----------------------------------------------------------------------+

    +-------------------+
    |     Campaign      |
    |  (orchestrator)   |
    +--------+----------+
             |
             | controls
             v
    +--------+----------+--------+----------+--------+----------+
    |                   |                   |                   |
    v                   v                   v                   v
    +----------+   +----------+   +----------+   +----------+
    |  Outdial |   |  Outplan |   |   Queue  |   |   Flow   |
    |  (who)   |   |  (how)   |   |  (agents)|   |  (what)  |
    +----------+   +----------+   +----------+   +----------+
         |              |              |              |
         v              v              v              v
    +---------+    +---------+    +---------+    +---------+
    | Targets |    | Retry   |    | Agent   |    | Actions |
    | to dial |    | rules   |    | pool    |    | to run  |
    +---------+    +---------+    +---------+    +---------+

**Key Components**

- **Campaign**: The orchestrator that manages the entire outbound operation
- **Outdial**: Contains the list of target destinations (phone numbers, SIP URIs)
- **Outplan**: Defines the dialing strategy (timing, retries, intervals)
- **Queue**: Groups agents who handle answered calls
- **Flow**: Specifies what happens for each reached target. VoIPBin builds it from the campaign's ``actions``, so you do not create a flow first

.. note:: **AI Implementation Hint**

   ``POST /campaigns`` takes ``actions``, not a ``flow_id``. VoIPBin builds the campaign's flow from ``actions``. A ``flow_id`` in the request body is ignored without an error, and that flow does not run. To run a flow you already have, add a :ref:`fetch_flow <flow-struct-action-fetch_flow>` action to ``actions``.

   If ``queue_id`` is set, a ``call`` campaign sends the answered call to that queue after the last action. Do not add a ``queue_join`` action for it. A call that an action ends, for example ``hangup``, does not reach the queue.

   A campaign needs an ``outplan_id`` and an ``outdial_id`` to dial. ``queue_id`` and ``next_campaign_id`` are optional: send ``00000000-0000-0000-0000-000000000000`` for none. Without a ``queue_id``, the campaign dials without waiting for available agents. ``POST /campaigns`` refuses any of these four IDs if it does not exist, was deleted or belongs to another account. It also refuses an outdial that is already used by another campaign. Deleting that campaign does not release the outdial: release it with ``PUT /outdials/{id}/campaign_id`` and a ``campaign_id`` of ``00000000-0000-0000-0000-000000000000``.

   A campaign has no ``source`` field. The caller ID comes from the ``source`` of the outplan.


Campaign Lifecycle
------------------
Campaigns progress through predictable states.

**Campaign States**

::

    POST /campaigns (status: stop)
           |
           v
    +------------+
    |    stop    |<-----------------+
    +-----+------+                  |
          |                         |
          | start (set to "run")    | stopping -> stop
          v                         |
    +------------+                  |
    |    run     |------------------+
    +-----+------+
          |
          | stop requested
          v
    +------------+
    |  stopping  |
    +------------+

**State Descriptions**

+-------------+------------------------------------------------------------------+
| State       | What's happening                                                 |
+=============+==================================================================+
| stop        | Campaign created but not active; no dialing occurring            |
+-------------+------------------------------------------------------------------+
| run         | Campaign actively dialing targets based on outplan               |
+-------------+------------------------------------------------------------------+
| stopping    | Campaign is preparing to stop; in-progress calls finishing up    |
+-------------+------------------------------------------------------------------+

A campaign stays in ``stopping`` until every ongoing campaigncall is ``done``. In a campaign of type ``call``, a campaigncall is done when its call hangs up. In a campaign of type ``flow``, a campaigncall is done when the activeflow which the campaigncall started ends, or when it could not be started.

.. _campaign-overview-finish:

When a Campaign Finishes
~~~~~~~~~~~~~~~~~~~~~~~~
A campaign with ``end_handle`` set to ``stop`` finishes by itself, and goes from ``run`` to ``stop``, when no target of its outdial is left to dial and no campaigncall is ongoing. A target is not left to dial when its status is ``done`` or its attempts are used up. A target whose attempts are used up stays ``idle``. An empty outdial also finishes the campaign. A ``flow`` campaign stays in ``run`` until the activeflow of its last campaigncall ends, and targets added to the outdial while it runs are dialed too.

A campaign with ``end_handle`` set to ``continue`` does not finish by itself.

**Starting the next campaign**

If ``next_campaign_id`` is set, VoIPBIN starts that campaign once, right after this campaign finished by itself. The next campaign starts dialing without any request from you, and its calls are charged as usual.

The next campaign is **not** started when:

- the campaign was stopped by a request, or because of an error,
- the campaign has no outdial, or its outdial was deleted or could not be read,
- the next campaign was deleted, is not in ``stop`` status, or one of its resources is not valid,
- the chain of next campaigns loops.

The start is not retried. Start the next campaign with ``PUT /campaigns/{id}/status`` if it did not start.

When you set ``next_campaign_id``, it must be a campaign of your own account. A chain which leads back to a campaign of the same chain, including the campaign itself, is refused with the reason ``CAMPAIGN_CHAIN_LOOP``. An empty value or ``00000000-0000-0000-0000-000000000000`` removes the next campaign.


Dialing Process
---------------
The campaign dialer processes targets according to the outplan strategy.

**Dialing Flow**

::

    Campaign Running
          |
          v
    +-------------------+
    | Get next target   |
    | from outdial      |
    +--------+----------+
             |
             v
    +-------------------+
    | Apply outplan     |
    | (timing, rules)   |
    +--------+----------+
             |
             v
    +-------------------+     Success     +-------------------+
    | Dial target       |---------------->| Execute flow      |
    |                   |                 | (connect to agent)|
    +--------+----------+                 +-------------------+
             |
             | Failed (busy, no answer, etc.)
             v
    +-------------------+     Yes         +-------------------+
    | Retry available?  |---------------->| Schedule retry    |
    |                   |                 | per outplan       |
    +--------+----------+                 +-------------------+
             |
             | No retries left
             v
    +-------------------+
    | Target stays idle |
    | Go on with next   |
    +-------------------+


Refused Dials
-------------
A dial can be refused before any call is placed. What happens next depends on whether the reason concerns only that destination or every dial of the campaign.

+----------------------------------------------+---------------------------------------------------------------+
| Reason of the refusal                        | What the campaign does                                        |
+==============================================+===============================================================+
| ``DESTINATION_NOT_WHITELISTED``              | Only this target fails. The campaign goes on with the next    |
|                                              | target.                                                       |
+----------------------------------------------+---------------------------------------------------------------+
| ``NO_ROUTE_AVAILABLE``                       | Only this target fails. The campaign goes on with the next    |
|                                              | target.                                                       |
+----------------------------------------------+---------------------------------------------------------------+
| Destination type other than ``sip`` or       | Only this target fails. The campaign goes on with the next    |
| ``tel`` in a ``call`` campaign               | target.                                                       |
+----------------------------------------------+---------------------------------------------------------------+
| Anything else, for example insufficient      | The campaign stops dialing. Its status becomes ``stop``, or   |
| balance, identity verification required,     | ``stopping`` while calls are still in progress. Fix the cause |
| customer not active, a source number         | and set the status to ``run`` again.                          |
| problem, or a temporary system error         |                                                               |
+----------------------------------------------+---------------------------------------------------------------+

A refused dial creates a campaigncall with result ``fail`` and counts as one try. The target is dialed again after the ``try_interval`` of the outplan. A destination that reached its ``max_try_count_N`` is not dialed again. The first attempt counts too.

.. note:: **AI Implementation Hint**

   Because a refused target no longer stops the campaign, a campaign dials every remaining target of the outdial. Check the outdial before you start the campaign: your carrier charges you for each call to a phone number.


Calls Whose End Was Not Received
--------------------------------
The result of a campaigncall normally follows from the end of its call or activeflow. If that signal is missed, the platform checks the call or activeflow periodically and finishes the campaigncall, usually within about 15 minutes:

- The call has ended: the result follows from its hangup reason, as usual.
- In a ``flow`` campaign, the activeflow has ended or was deleted: the result is ``success``.
- The call or activeflow does not exist: the result is ``fail``.
- The call or activeflow is still running: nothing changes.

A campaign in ``stopping`` status changes to ``stop`` once no campaigncall is in progress.


Deleting the Outdial of a Campaign
----------------------------------
Targets of a deleted outdial are not dialed any more. Calls that are already in progress are not hung up. A campaign with ``end_handle`` set to ``stop`` then stops after its calls have ended. A campaign with ``end_handle`` set to ``continue`` stays in ``run`` status without dialing until you stop it.


5W1H Framework
--------------
The campaign system follows the 5W1H principle for clarity.

::

    +-----------------------------------------------------------------------+
    |                        5W1H Campaign Framework                        |
    +-----------------------------------------------------------------------+

    +-----------+------------------+----------------------------------------+
    | Question  | Component        | Purpose                                |
    +===========+==================+========================================+
    | WHY/WHAT  | Campaign + Flow  | Purpose of calling and actions         |
    |           |                  | to take after connection               |
    +-----------+------------------+----------------------------------------+
    | WHO       | Queue + Agents   | People who handle answered calls       |
    +-----------+------------------+----------------------------------------+
    | WHERE     | Outdial          | Target destinations to reach           |
    +-----------+------------------+----------------------------------------+
    | HOW/WHEN  | Outplan          | Dialing strategy and timing            |
    +-----------+------------------+----------------------------------------+


Creating a Campaign
-------------------
Create a campaign by defining its components.

**Create Campaign Example**

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/campaigns?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "name": "Customer Survey Q1",
            "detail": "Quarterly satisfaction survey",
            "type": "call",
            "service_level": 100,
            "end_handle": "stop",
            "actions": [
                {
                    "type": "talk",
                    "option": {
                        "text": "Hello. This is a short customer survey. Please wait while we connect you to an agent.",
                        "language": "en-US"
                    }
                }
            ],
            "outplan_id": "<outplan-id>",
            "outdial_id": "00000000-0000-0000-0000-000000000000",
            "queue_id": "<queue-id>",
            "next_campaign_id": "00000000-0000-0000-0000-000000000000"
        }'

When a target answers, this campaign plays the message and then sends the call to the queue.

The example has no outdial yet, because ``POST /outdials`` requires the ID of the campaign. Create the outdial with that ID, add targets and set ``outdial_id`` via ``PUT /campaigns/{id}/resource_info`` before you start the campaign. The :ref:`Campaign tutorial <campaign-tutorial>` shows the requests.

**Run an Existing Flow**

To run a flow you already have, send this as the ``actions`` of the campaign. Only the actions of the flow run, not its ``on_complete_flow_id``. They are read when the action runs, so later changes to the flow apply too. Deleting the flow does not stop the campaign from running it.

.. code::

    "actions": [
        {
            "type": "fetch_flow",
            "option": {
                "flow_id": "<flow-id>"
            }
        }
    ]

.. note:: **AI Implementation Hint**

   ``POST /campaigns`` does not check the ``flow_id`` inside ``fetch_flow``. If that flow does not exist or belongs to another account, every answered call is hung up at that action, can still be charged, and counts as ``success``, so it is not retried. Check the ID with ``GET /flows/{id}`` first.

   If the flow already sends the call to a queue or an agent, the call can enter the campaign's queue afterwards. To prevent that, add a ``hangup`` action after ``fetch_flow`` in the campaign's ``actions`` and keep the campaign's ``queue_id``. The ``hangup`` runs when the flow has ended, also for a call that no agent answered. The campaign waits for available agents of its own ``queue_id``, so if the flow uses a queue, set the same one. Do not clear ``queue_id`` for this: the campaign then dials without waiting for available agents, and each call is chargeable.

**Start Campaign**

.. code::

    $ curl -X PUT 'https://api.voipbin.net/v1.0/campaigns/<campaign-id>/status?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "status": "run"
        }'


Campaign Types
--------------
VoIPBin supports different campaign types for various communication needs.

+------------+------------------------------------------------------------------+
| Type       | Description                                                      |
+============+==================================================================+
| call       | Voice calls to phone numbers, with optional agent connection     |
+------------+------------------------------------------------------------------+
| flow       | Run a flow for each target without a call. Call actions such as  |
|            | ``talk`` are skipped. The destination is not passed to the flow  |
+------------+------------------------------------------------------------------+

**Call Campaign Flow**

::

    Campaign dials target
           |
           v
    +-------------------+
    | Target answers    |
    +--------+----------+
             |
             v
    +-------------------+
    | Execute flow      |
    | (IVR, AI, etc.)   |
    +--------+----------+
             |
             v
    +-------------------+
    | Connect to agent  |
    | from queue        |
    +-------------------+


Common Scenarios
----------------

**Scenario 1: Telemarketing Campaign**

Outbound sales calls with agent connection.

::

    Setup:
    1. Outdial: 10,000 customer phone numbers
    2. Outplan: max 3 attempts. Start and stop the campaign to keep
       business hours
    3. Queue: Sales team (20 agents)
    4. Actions: Play intro, end the call unless 1 is pressed

    Execution:
    +--------------------------------------------+
    | Campaign dials customer                    |
    | -> Customer answers                        |
    | -> Flow plays: "Special offer from..."    |
    | -> Press 1 to speak with representative   |
    | -> Connected to sales agent               |
    +--------------------------------------------+

**Scenario 2: Appointment Reminders**

Automated reminder calls with AI.

::

    Setup:
    1. Outdial: Tomorrow's appointments
    2. Outplan: 2 attempts. Start the campaign 24 hours before
    3. Actions: AI confirms appointment details

    Execution:
    +--------------------------------------------+
    | Campaign dials patient                     |
    | -> AI: "This is a reminder for your       |
    |    appointment tomorrow at 2pm."          |
    | -> AI: "Press 1 to confirm, 2 to cancel"  |
    | -> Response saved via set_variables       |
    +--------------------------------------------+

**Scenario 3: Emergency Notifications**

High-priority mass notifications.

::

    Setup:
    1. Outdial: All affected customers
    2. Outplan: Immediate, aggressive retry (5x)
    3. Actions: Play recorded message

    Execution:
    +--------------------------------------------+
    | Campaign dials the targets one after       |
    | another without waiting for calls to end   |
    | -> Play: "Important service notification" |
    | -> Retry unanswered every 15 minutes      |
    | -> Mark as reached when answered          |
    +--------------------------------------------+


Best Practices
--------------

**1. Target List Management**

- Validate phone numbers before adding to outdial
- Remove duplicates and invalid entries
- Segment targets for better campaign control
- Update lists based on previous campaign results

**2. Dialing Strategy**

- Match outplan to campaign type (sales vs. notification)
- Respect time zones and business hours
- Set ``max_try_count_N`` to fit the campaign (3-5 for sales, 1-2 for reminders). The first attempt counts too
- Choose one interval for all retries. ``try_interval`` does not change between attempts

**3. Agent Coordination**

- Ensure enough agents before starting campaign
- Monitor queue wait times during campaign
- Plan for peak call volume periods
- Have backup agents available

**4. Compliance**

- Honor do-not-call lists
- Follow local regulations (TCPA, GDPR)
- Provide opt-out options
- Keep accurate calling records


Troubleshooting
---------------

**Campaign Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Campaign not dialing      | Check status is "run"; verify that outdial_id  |
|                           | is set and the outdial has targets with        |
|                           | attempts left; check try_interval              |
+---------------------------+------------------------------------------------+
| Campaign stopped before   | The dial was refused for a reason that concerns|
| all targets were dialed   | every target (see Refused Dials). Check the    |
|                           | balance, account state and source number       |
+---------------------------+------------------------------------------------+
| Low answer rate           | Review calling times; check source number      |
|                           | reputation; verify target number quality       |
+---------------------------+------------------------------------------------+
| High abandon rate         | Add more agents to queue; lower service_level; |
|                           | check flow execution time                      |
+---------------------------+------------------------------------------------+

**Agent Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Agents not receiving      | Check agent status is available; verify queue  |
| calls                     | assignment; check queue routing                |
+---------------------------+------------------------------------------------+
| Long wait times           | Add more agents; lower service_level;          |
|                           | optimize flow execution                        |
+---------------------------+------------------------------------------------+

**Target Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Many failed calls         | Validate phone numbers; check carrier routing; |
|                           | review dial timeout settings                   |
+---------------------------+------------------------------------------------+
| Retries not happening     | Check outplan max_try_count; verify retry      |
|                           | interval settings                              |
+---------------------------+------------------------------------------------+


Related Documentation
---------------------

- :ref:`Outdial Overview <outdial-overview>` - Managing dial targets
- :ref:`Outplan Overview <outplan-overview>` - Dialing strategy configuration
- :ref:`Queue Overview <queue-overview>` - Agent queue management
- :ref:`Flow Overview <flow-overview>` - Call flow configuration

