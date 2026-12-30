.. _outdial-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low-Medium
   * **Cost:** Free. Creating outdials and targets is free. Costs are incurred when a campaign dials the targets.
   * **Async:** No. ``POST /outdials`` and ``POST /outdials/{id}/targets`` return immediately with the created resource.

VoIPBin's Outdial API provides a scalable solution for managing outbound call destinations. An outdial is a collection of targets (phone numbers, SIP URIs) that a campaign dials. With built-in retry tracking and status management, the Outdial API handles large-scale outbound operations efficiently.

With the Outdial API you can:

- Create and manage dial target lists
- Track dial attempts and outcomes
- Limit the dial attempts per destination (via the :ref:`Outplan <outplan-overview>` of the campaign)
- Monitor target status in real-time
- Add targets one at a time via repeated ``POST /outdials/{id}/targets`` calls (there is no bulk-import endpoint)


How Outdials Work
-----------------
Outdials serve as the "who to contact" component of campaigns.

**Outdial Architecture**

::

    +-----------------------------------------------------------------------+
    |                         Outdial System                                |
    +-----------------------------------------------------------------------+

    +-------------------+
    |      Outdial      |
    |  (target list)    |
    +--------+----------+
             |
             | contains
             v
    +--------+----------+--------+----------+--------+----------+
    |                   |                   |                   |
    v                   v                   v                   v
    +----------+   +----------+   +----------+   +----------+
    | Target 1 |   | Target 2 |   | Target 3 |   | Target N |
    | +1555... |   | +1666... |   | +1777... |   |   ...    |
    +----+-----+   +----+-----+   +----+-----+   +----+-----+
         |              |              |              |
         v              v              v              v
    +---------+    +---------+    +---------+    +---------+
    | Status  |    | Status  |    | Status  |    | Status  |
    | Tries   |    | Tries   |    | Tries   |    | Tries   |
    +---------+    +---------+    +---------+    +---------+

**Key Components**

- **Outdial**: A container that groups multiple dial targets together
- **Outdial Target**: One contact to reach, with up to 5 destination addresses and a try count for each address
- **Address**: The destination (phone number or SIP URI)
- **Try Count**: Number of dial attempts already made, counted for each destination of the target

.. note:: **AI Implementation Hint**

   Outdialtargets support up to 5 destination addresses (``destination_0`` through ``destination_4``). Each destination has its own independent try count. The campaign dials ``destination_0`` first, and when its attempts are used up, moves to ``destination_1``, and so on. A target cannot be updated: delete it and create a new one. Targets added while the campaign is in ``run`` status are dialed too.


Target Lifecycle
----------------
Each outdial target progresses through states as dial attempts occur.

**Target States**

::

    POST /outdials/{id}/targets
           |
           v
    +-------------+
    |    idle     |<-----------------+
    +------+------+                  |
           |                         |
           | campaign dials target   | any other result
           v                         |
    +-------------+                  |
    | progressing |------------------+
    +------+------+
           |
           | call ended normally
           v
    +-------------+
    |    done     |
    +-------------+

A target whose attempts are all used stays ``idle`` and is not dialed again.

**State Descriptions**

+-------------+------------------------------------------------------------------+
| State       | What's happening                                                 |
+=============+==================================================================+
| idle        | Target created, or the last attempt failed. It is dialed again   |
|             | only while attempts are left                                     |
+-------------+------------------------------------------------------------------+
| progressing | A campaigncall is active, until the call or the flow ends        |
+-------------+------------------------------------------------------------------+
| done        | The call ended normally, or the flow of a flow campaign ended    |
+-------------+------------------------------------------------------------------+


Managing Outdials
-----------------
Create outdials and add targets via the API.

``POST /outdials`` requires the ID of a campaign, so create the campaign first without an outdial. After you added the targets, set the outdial on the campaign via ``PUT /campaigns/{id}/resource_info``, or the campaign does not dial it. See the :ref:`Campaign tutorial <campaign-tutorial>` for the whole order.

**Create an Outdial**

``campaign_id``, ``name``, ``detail`` and ``data`` are required and must not be empty.

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/outdials?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "campaign_id": "<campaign-id>",
            "name": "January Leads",
            "detail": "Sales leads for Q1 campaign",
            "data": "q1-sales"
        }'

**Add a Target to Outdial**

``name``, ``detail``, ``data`` and at least one destination are required. ``name``, ``detail`` and ``data`` must not be empty.

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/outdials/<outdial-id>/targets?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "name": "John Smith",
            "detail": "Sales lead",
            "data": "lead-1001",
            "destination_0": {
                "type": "tel",
                "target": "+15551234567"
            },
            "destination_1": {
                "type": "tel",
                "target": "+15559876543"
            },
            "destination_2": null,
            "destination_3": null,
            "destination_4": null
        }'

**Get Outdial Targets**

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/outdials/<outdial-id>/targets?token=<token>'


Deleting an Outdial
-------------------
Deleting an outdial stops further dialing of its targets, also for campaigns that are running. Calls that are already in progress are not hung up. See :ref:`Campaign Overview <campaign-overview>` for what the campaign does afterwards.


Retry Mechanism
---------------
Outdial targets count the dial attempts per destination automatically, including the first one. Each target has up to 5 destination addresses (``destination_0`` through ``destination_4``), each with its own try count (``try_count_0`` through ``try_count_4``). The maximum number of dial attempts per destination, including the first one, is controlled by the :ref:`Outplan <outplan-overview>` (``max_try_count_0`` through ``max_try_count_4``).

**Retry Flow**

::

    Campaign dials destination_0
    (try_count_0 += 1)
         |
         v
    +-------------------+  ended normally  +-------------------+
    | Call ends         |----------------->| Mark as done      |
    +--------+----------+                  +-------------------+
             |
             | any other result
             v
    +-------------------+
    | Back to idle      |
    +--------+----------+
             |
             v
    +-------------------+     Yes          +-------------------+
    | try_count_0 <     |----------------->| Dial again after  |
    | max_try_count_0?  |                  | try_interval      |
    +--------+----------+                  +-------------------+
             |
             | No (all attempts of this destination used)
             v
    +-------------------+
    | Dial destination_1|
    | after try_interval|
    | (repeat process)  |
    +--------+----------+
             |
             | no destination with attempts left
             v
    +-------------------+
    | Stays idle, not   |
    | dialed again      |
    +-------------------+

**Retry Configuration**

+---------------------+------------------------------------------------------------------+
| Field               | Description                                                      |
+=====================+==================================================================+
| try_count_0..4      | Current attempt count for each destination (read-only)           |
+---------------------+------------------------------------------------------------------+
| max_try_count_0..4  | Max attempts per destination (set on the outplan)                |
+---------------------+------------------------------------------------------------------+

The retry timing and intervals are controlled by the :ref:`Outplan <outplan-overview>`.


Target Types
------------
A ``call`` campaign can dial the following destination types. An attempt with any other type fails.

+------------+------------------------------------------------------------------+
| Type       | Description                                                      |
+============+==================================================================+
| tel        | Phone number in E.164 format (+15551234567)                      |
+------------+------------------------------------------------------------------+
| sip        | SIP URI (sip:user@domain.com)                                    |
+------------+------------------------------------------------------------------+

**Tel Target Example**

.. code::

    {
        "name": "Phone target",
        "detail": "Sales lead",
        "data": "lead-1001",
        "destination_0": {
            "type": "tel",
            "target": "+15551234567"
        },
        "destination_1": null,
        "destination_2": null,
        "destination_3": null,
        "destination_4": null
    }

**SIP Target Example**

.. code::

    {
        "name": "SIP target",
        "detail": "Company PBX",
        "data": "lead-1001",
        "destination_0": {
            "type": "sip",
            "target": "sip:user@pbx.company.com"
        },
        "destination_1": null,
        "destination_2": null,
        "destination_3": null,
        "destination_4": null
    }


Common Scenarios
----------------

**Scenario 1: Sales Lead List**

Import and manage a sales prospect list.

::

    1. Create a campaign with the sales outplan and no outdial,
       then create the outdial "Q1 Sales Leads" with the campaign ID

    2. Add targets one by one (repeated POST /outdials/{id}/targets calls):
       +--------------------------------------------+
       | +15551234567 | John Smith   | 3 attempts  |
       | +15552345678 | Jane Doe     | 3 attempts  |
       | +15553456789 | Bob Johnson  | 3 attempts  |
       | ... (1000 more targets)                   |
       +--------------------------------------------+

    3. Set the outdial on the campaign and start the campaign

    4. Monitor progress:
       - 800 done (the call ended normally)
       - 150 idle, all attempts used
       - 50 idle, waiting for the next attempt

**Scenario 2: Appointment Confirmations**

Daily appointment reminder targets.

::

    Daily Process:
    +--------------------------------------------+
    | 1. Create a new campaign and an outdial    |
    |    for tomorrow's date                     |
    |    "Appointments 2024-01-16"               |
    |                                            |
    | 2. Add patients with appointments:         |
    |    - The outplan allows 2 attempts         |
    |    - Keep the appointment ID in "data"     |
    |      (it is not passed to the call flow)   |
    |                                            |
    | 3. Set the outdial on the campaign         |
    |                                            |
    | 4. Campaign runs. Targets whose call ended |
    |    normally become "done"                  |
    +--------------------------------------------+

**Scenario 3: Emergency Contact List**

Critical notifications requiring high delivery.

::

    Setup:
    +--------------------------------------------+
    | Outdial: "Emergency Contacts"              |
    | - All employees/customers                  |
    | - Outplan with up to 5 attempts            |
    | - Multiple contact methods per person      |
    +--------------------------------------------+

    Target Priority:
    1. Primary mobile: +15551234567 (max_try_count_0: 5)
    2. Secondary mobile: +15559876543 (max_try_count_1: 5)
    3. Office phone: +15551111111 (max_try_count_2: 3)


Best Practices
--------------

**1. Target Quality**

- Validate phone numbers before import
- Use E.164 format for all phone numbers
- Remove duplicates before you add the targets. VoIPBin does not check for them
- Keep target lists focused and segmented

**2. Retry Configuration**

- Set ``max_try_count_0``..``max_try_count_4`` (on the outplan) based on campaign urgency
- Sales: 3-5 attempts over multiple days
- Reminders: 1-2 attempts within hours
- Emergencies: 5+ attempts with short intervals

**3. List Management**

- Keep completed outdials for reporting. There is no archive function
- Add targets to a running campaign only if they are to be dialed right away
- Create new outdials for recurring campaigns
- Use descriptive names with dates

**4. Performance**

- Break large lists into multiple outdials
- Monitor target status during campaigns
- Remove invalid targets proactively
- Track delivery rates for optimization


Troubleshooting
---------------

**Target Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Target not being dialed   | Check that the target status is "idle" and     |
|                           | that a try_count_N is below max_try_count_N;   |
|                           | verify that outdial_id of the running campaign |
|                           | is this outdial                                |
+---------------------------+------------------------------------------------+
| All targets failing       | Validate phone number format; check carrier    |
|                           | routing; verify source number                  |
+---------------------------+------------------------------------------------+
| Retries not happening     | Check try_count_N < max_try_count_N (outplan); |
|                           | verify outplan retry settings                  |
+---------------------------+------------------------------------------------+

**Outdial Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Can't add targets         | Check outdial exists; verify API permissions;  |
|                           | send name, detail and data with a value        |
+---------------------------+------------------------------------------------+
| Targets missing           | Check pagination in GET request; verify        |
|                           | targets were created successfully              |
+---------------------------+------------------------------------------------+
| Wrong target count        | Duplicates are not filtered; check that every  |
|                           | POST request returned 200                      |
+---------------------------+------------------------------------------------+


Related Documentation
---------------------

- :ref:`Campaign Overview <campaign-overview>` - Using outdials in campaigns
- :ref:`Outplan Overview <outplan-overview>` - Retry timing and strategy
- :ref:`Queue Overview <queue-overview>` - Agent routing for answered calls
- :ref:`Call Overview <call-overview>` - Call handling details

