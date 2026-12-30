.. _tag-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free. Creating and managing tags incurs no charges.
   * **Async:** No. ``POST https://api.voipbin.net/v1.0/tags`` returns immediately with the created tag.
   * **Access:** Requires ``PermissionCustomerAdmin`` or ``PermissionCustomerManager`` on the tag's customer account. An access key also works. Direct tokens (issued by ``POST /auth/boot``) are not supported.

VoIPBin's Tag API provides a flexible labeling system for organizing and categorizing resources. Tags are primarily used for skill-based routing in queues, but can also categorize agents by teams, departments, languages, or any custom attribute.

With the Tag API you can:

- Create and manage tags for categorization
- Assign tags to agents for skill-based routing
- Configure queue requirements based on tags
- Filter and organize resources by tags
- Build flexible routing strategies


How Tags Work
-------------
Tags create a matching system between agents and queues.

**Tag Architecture**

::

    +-----------------------------------------------------------------------+
    |                           Tag System                                  |
    +-----------------------------------------------------------------------+

    +-------------------+
    |       Tags        |
    |  (skill labels)   |
    +--------+----------+
             |
             | assigned to
             v
    +--------+----------+--------+----------+
    |                   |                   |
    v                   v                   v
    +----------+   +----------+   +----------+
    |  Agents  |   |  Queues  |   |  Other   |
    |  (have)  |   | (require)|   | resources|
    +----+-----+   +----+-----+   +----------+
         |              |
         v              v
    +---------+    +---------+
    | Skills  |    | Filter  |
    | Match   |--->| Agents  |
    +---------+    +---------+

**Key Components**

- **Tag**: A label representing a skill, team, or category
- **Agent Tags**: Skills/attributes an agent possesses
- **Queue Tags**: Requirements for agents to handle calls
- **Tag Matching**: Process of finding qualified agents

.. note:: **AI Implementation Hint**

   Queue tag matching uses **OR logic**: an agent is eligible when it has **at least one** of the tags in the queue's ``tag_ids``. If a queue lists ``[english, billing]``, an agent with only ``[english]`` matches. A queue without tags accepts every agent of the customer. Tag names are not checked for duplicates, so refer to a tag by its ``id``.


Tag Matching
------------
Queue routing uses tags to find qualified agents.

**Matching Rules**

::

    Queue Requirements:          Agent Skills:
    +-------------------+        +-------------------+
    | Tags:             |        | Tags:             |
    | o english         |        | o english         |
    | o billing         |        | o billing         |
    +-------------------+        | o vip_support     |
              |                  +-------------------+
              |                          |
              v                          v
         +------------------------------------------+
        |  MATCH: Agent has AT LEAST ONE queue tag |
        |  (extra tags like vip_support are OK)    |
         +------------------------------------------+
                          |
                          v
                  Agent is eligible!

**Matching Examples**

::

    Example 1: MATCH
    +--------------------------------------------+
    | Queue tags: [english, billing]             |
    | Agent has: [english, billing, spanish]     |
    | Result: MATCH (shares both tags)           |
    +--------------------------------------------+

    Example 2: MATCH
    +--------------------------------------------+
    | Queue tags: [english, billing]             |
    | Agent has: [english, tech_support]         |
    | Result: MATCH (shares "english")           |
    +--------------------------------------------+

    Example 3: NO MATCH
    +--------------------------------------------+
    | Queue tags: [english]                      |
    | Agent has: [spanish, french]               |
    | Result: NO MATCH (no shared tag)           |
    +--------------------------------------------+


Creating and Managing Tags
--------------------------
Create tags to define skills and categories.

**Create a Tag**

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/tags?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "name": "billing",
            "detail": "Agent can handle billing inquiries"
        }'

**List Tags**

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/tags?token=<token>'

**Assign Tags to Agent**

.. code::

    $ curl -X PUT 'https://api.voipbin.net/v1.0/agents/<agent-id>/tag_ids?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "tag_ids": [
                "uuid-for-english-tag",
                "uuid-for-billing-tag"
            ]
        }'


.. _tag-overview-key_features_and_use_cases:

Key Features and Use Cases
--------------------------
Tags enable various organizational and routing strategies.

**Agent Skills**

::

    Agent: John Smith
    +--------------------------------------------+
    | Skills (Tags):                             |
    | o english - Can communicate in English    |
    | o spanish - Can communicate in Spanish    |
    | o billing - Trained on billing issues     |
    | o tier2   - Senior support level          |
    +--------------------------------------------+

**Team Assignment**

::

    Team Structure:
    +--------------------------------------------+
    | Sales Team:     tag = "sales"             |
    | Support Team:   tag = "support"           |
    | Billing Team:   tag = "billing"           |
    | VIP Team:       tag = "vip"               |
    +--------------------------------------------+

**Language Routing**

::

    Language Tags:
    +--------------------------------------------+
    | english  | spanish  | french  | german   |
    | japanese | korean   | chinese | hindi    |
    +--------------------------------------------+

    Queue: Spanish Support
    Queue Tags: [spanish_support]
    -> Routes to agents with the spanish_support tag

**Skill-Based Routing**

::

    Incoming Call: Technical Issue (Spanish)
         |
         v
    Queue: Tech Support Spanish
    Queue Tags: [spanish_tech_support]
         |
         v
    +--------------------------------------------+
    | Available Agents:                          |
    | Agent A: [english, tech_support] - NO      |
    | Agent B: [spanish, sales] - NO             |
    | Agent C: [spanish_tech_support] - YES      |
    +--------------------------------------------+
         |
         v
    Route to Agent C


Tag Categories
--------------
Organize tags into logical categories.

**Recommended Tag Structure**

::

    +-----------------------------------------------------------------------+
    |                        Tag Categories                                 |
    +-----------------------------------------------------------------------+

    Language Skills:
    +-------------------+-------------------+-------------------+
    | lang_english      | lang_spanish      | lang_french       |
    | lang_german       | lang_japanese     | lang_korean       |
    +-------------------+-------------------+-------------------+

    Department/Team:
    +-------------------+-------------------+-------------------+
    | team_sales        | team_support      | team_billing      |
    | team_technical    | team_retention    | team_vip          |
    +-------------------+-------------------+-------------------+

    Skill Level:
    +-------------------+-------------------+-------------------+
    | tier_1            | tier_2            | tier_3            |
    | supervisor        | manager           |                   |
    +-------------------+-------------------+-------------------+

    Product Knowledge:
    +-------------------+-------------------+-------------------+
    | product_basic     | product_premium   | product_enterprise|
    +-------------------+-------------------+-------------------+


Common Scenarios
----------------

**Scenario 1: Multilingual Support Center**

Route calls based on language preference.

::

    Setup:
    +--------------------------------------------+
    | Tags: english_support, spanish_support,    |
    |       french_support                       |
    |                                            |
    | Queues:                                    |
    | - English Support: [english_support]       |
    | - Spanish Support: [spanish_support]       |
    | - French Support:  [french_support]        |
    |                                            |
    | Agents get the tag of each queue they serve|
    +--------------------------------------------+

    Flow:
    IVR: "Press 1 for English, 2 for Spanish..."
         |
         v
    Route to appropriate language queue

**Scenario 2: Tiered Support System**

Escalate based on skill level.

::

    Tier Structure:
    +--------------------------------------------+
    | Tier 1: Basic issues                       |
    |   Queue requires: [tier_1]                 |
    |                                            |
    | Tier 2: Complex issues                     |
    |   Queue requires: [tier_2]                 |
    |                                            |
    | Tier 3: Escalations                        |
    |   Queue tags: [tier_3]                     |
    +--------------------------------------------+

    Escalation:
    Tier 1 agent can't resolve
         |
         v
    Transfer to Tier 2 queue
         |
         v
    Agent with [tier_2] handles

**Scenario 3: VIP Customer Routing**

Priority routing for VIP customers.

::

    VIP Detection:
    +--------------------------------------------+
    | Customer identified as VIP                 |
    |   (via caller ID or account lookup)        |
    |                                            |
    | Route to VIP Queue                         |
    |   Queue tags: [vip_senior]                 |
    |                                            |
    | Only experienced agents handle VIP calls   |
    +--------------------------------------------+


Best Practices
--------------

**1. Naming Conventions**

- Use consistent naming (lowercase, underscores)
- Group by category (``lang_``, ``team_``, ``skill_``)
- Keep names short but descriptive
- Document what each tag means

**2. Tag Assignment**

- Assign only relevant tags to agents
- Review and update tags regularly
- Train agents before assigning skill tags
- Remove tags when no longer applicable

**3. Queue Configuration**

- Each tag added to a queue lets more agents in, because one shared tag is enough
- To require a combination of skills, create one tag for the combination (for example ``spanish_billing``)
- A queue without tags accepts every agent of the customer

**4. Organization**

- Create a tag taxonomy document
- Review tag usage periodically
- Consolidate similar tags
- Archive unused tags


Troubleshooting
---------------

**Routing Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| No agents matched         | Check that an agent has at least one of the    |
|                           | queue's tags and is available                  |
+---------------------------+------------------------------------------------+
| Wrong agents receiving    | Verify agent tag assignments; check queue      |
| calls                     | tag requirements                               |
+---------------------------+------------------------------------------------+
| Agent not getting calls   | Ensure the agent has at least one of the       |
| from queue                | queue's tags and its status is "available"     |
+---------------------------+------------------------------------------------+

**Tag Management Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Tag assignment failed     | Verify the agent ID and API permissions. Tag   |
|                           | IDs are not checked for existence              |
+---------------------------+------------------------------------------------+
| Two tags have the same    | Tag names are not checked for duplicates; use  |
| name                      | the tag ``id`` and delete the extra tag        |
+---------------------------+------------------------------------------------+


Related Documentation
---------------------

- :ref:`Agent Overview <agent-overview>` - Agent tag assignment
- :ref:`Queue Overview <queue-overview>` - Queue tag requirements
- :ref:`Customer Overview <customer-overview>` - Resource organization

