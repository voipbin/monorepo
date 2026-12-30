.. _route-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free. Routes are configuration rules with no per-unit charges.
   * **Async:** No. ``POST https://api.voipbin.net/v1.0/routes`` returns immediately with the created route.
   * **Access:** Platform administrators only (**ProjectSuperAdmin**). Customer users and access keys receive ``403``.

VoIPBin's Route API provides intelligent SIP routing with automatic failover capabilities. Routes determine which provider handles outbound calls and define fallback strategies when primary routes fail.

With the Route API you can:

- Define routing rules for outbound calls
- Configure provider failover sequences
- Limit a route to one customer or one country calling code
- Customize routing per customer
- Optimize call delivery success rates


How Routes Work
---------------
Routes determine which provider handles each outbound call.

**Route Architecture**

::

    +-----------------------------------------------------------------------+
    |                         Routing System                                |
    +-----------------------------------------------------------------------+

    Outbound Call Request
          |
          v
    +-------------------+
    |   Route Engine    |
    +--------+----------+
             |
             | Evaluate routes
             v
    +--------+----------+--------+----------+
    |                   |                   |
    v                   v                   v
    +----------+   +----------+   +----------+
    | Route 1  |   | Route 2  |   | Route 3  |
    | Priority |   | Priority |   | Priority |
    |    1     |   |    2     |   |    3     |
    +----+-----+   +----+-----+   +----+-----+
         |              |              |
         v              v              v
    +---------+    +---------+    +---------+
    |Provider |    |Provider |    |Provider |
    |    A    |    |    B    |    |    C    |
    +---------+    +---------+    +---------+

**Key Components**

- **Route**: A rule that maps calls to providers
- **Priority**: Order in which routes are attempted. Routes are tried from the lowest priority number to the highest. Always send ``priority`` in ``POST /routes``: a request without it stores ``0``, which is tried first. For the same priority, routes with a matching country code are tried before ``all`` routes, then newest first. Routes of the customer are always tried before the system default routes.
- **Failover**: Automatic retry with different provider on failure
- **Target**: The country calling code the route applies to (``+82``), or ``all``


.. _route-overview-route_failover:

Route Failover
--------------
Routes support automatic failover when providers fail. Failover applies to outbound calls to phone numbers, while the call is still ``dialing`` or ``ringing``.

**Failover Flow**

::

    Outbound Call
          |
          v
    +-------------------+
    | Try Route 1       |
    | (Provider A)      |
    +--------+----------+
             |
             +--------> Success? --> Call connected
             |
             v Failure (see Failover Triggers)
    +-------------------+
    | Try Route 2       |
    | (Provider B)      |
    +--------+----------+
             |
             +--------> Success? --> Call connected
             |
             v Failure
    +-------------------+
    | Try Route 3       |
    | (Provider C)      |
    +--------+----------+
             |
             +--------> Success? --> Call connected
             |
             v All failed
    +-------------------+
    | Call ends         |
    | (hangup)          |
    +-------------------+

**Failover Triggers**

+-------------------+------------------------------------------------------------------+
| SIP Response      | Description                                                      |
+===================+==================================================================+
| 404, 408, 488     | Number, timeout or media problem - try the next route            |
+-------------------+------------------------------------------------------------------+
| 5xx               | Server error - provider issue, try the next route                |
+-------------------+------------------------------------------------------------------+
| 403, 480, 486,    | No failover. The call was rejected, not answered, or the called  |
| 603               | party is busy. The call ends with ``noanswer`` or ``busy``       |
+-------------------+------------------------------------------------------------------+


.. _route-overview-dynamic_routing_decisions:

Dynamic Routing Decisions
-------------------------
A route is selected by the customer of the call and the country calling code of the destination.

**Routing Criteria**

::

    +-------------------+
    | Outbound Call     |
    | Destination: +1...|
    +--------+----------+
             |
             v
    +-------------------+
    | Check criteria:   |
    | o Customer        |
    | o Country code    |
    +--------+----------+
             |
             v
    +-------------------+
    | Try in priority   |
    | order             |
    +-------------------+

**Routing Options**

+---------------------+----------------------------------------------------------------+
| Criteria            | Description                                                    |
+=====================+================================================================+
| Default Route       | Tried for every customer, after the customer's own routes      |
+---------------------+----------------------------------------------------------------+
| Customer Route      | Routes of one customer. Tried first                            |
+---------------------+----------------------------------------------------------------+
| Destination Route   | Routes for one country calling code (``target``)               |
+---------------------+----------------------------------------------------------------+


.. note:: **AI Implementation Hint**

   A ``customer_id`` of ``00000000-0000-0000-0000-000000000001`` is the system-wide default. Routes with this customer ID apply to all customers. They are tried after the customer's own routes, and a default route whose provider was already in the customer's routes is skipped. A ``target`` of ``"all"`` matches every destination. For country-specific routing, use only the country calling code (e.g., ``+82`` for South Korea, ``+1`` for US/Canada). A longer prefix such as ``+1415`` never matches.

Route Configuration
-------------------
Configure routes with priorities and providers.

**Create a Route**

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/routes?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "customer_id": "00000000-0000-0000-0000-000000000001",
            "name": "US Primary Route",
            "detail": "Primary route for US outbound calls",
            "provider_id": "provider-uuid-123",
            "priority": 1,
            "target": "+1"
        }'

**Route Configuration Example**

::

    Route: "US Outbound"
    +--------------------------------------------+
    | name: "US Primary Route"                   |
    | provider_id: provider-uuid-telnyx          |
    | priority: 1                                |
    +--------------------------------------------+

    Route: "US Backup"
    +--------------------------------------------+
    | name: "US Backup Route"                    |
    | provider_id: provider-uuid-twilio          |
    | priority: 2                                |
    +--------------------------------------------+


Common Scenarios
----------------

**Scenario 1: Simple Failover**

Two providers with automatic failover.

::

    Route Configuration:
    +--------------------------------------------+
    | Route 1: Telnyx (priority 1)               |
    |   -> Primary for all calls                 |
    |                                            |
    | Route 2: Twilio (priority 2)               |
    |   -> Used if Telnyx fails                  |
    +--------------------------------------------+

    Call Flow:
    1. Call attempt via Telnyx
    2. If Telnyx returns 503 -> try Twilio
    3. If Twilio succeeds -> call connected

**Scenario 2: Cost-Based Routing**

VoIPBin does not compare prices. Choose the provider for each country code yourself. Create one route per country code, and give the ``all`` route a higher ``priority`` number so it is tried last.

::

    Route Configuration:
    +--------------------------------------------+
    | US Calls (+1):                             |
    |   Provider A (lowest US rates)             |
    |                                            |
    | EU Calls (one route each: +44, +49, +33):  |
    |   Provider B (best EU coverage)            |
    |                                            |
    | Default (target "all"):                    |
    |   Provider C (global coverage)             |
    +--------------------------------------------+

**Scenario 3: Customer-Specific Routes**

Different routes for different customers.

::

    Customer A: Enterprise (priority routing)
    +--------------------------------------------+
    | Primary: Premium Provider (quality focus)  |
    | Backup: Standard Provider                  |
    +--------------------------------------------+

    Customer B: Startup (cost-focused)
    +--------------------------------------------+
    | Primary: Budget Provider (cost focus)      |
    | Backup: Standard Provider                  |
    +--------------------------------------------+


Best Practices
--------------

**1. Failover Configuration**

- Always configure at least 2 routes
- Order routes by reliability, then cost
- Test failover regularly

**2. Provider Selection**

- Choose providers with complementary coverage
- Consider quality vs. cost tradeoffs
- Monitor success rates per provider

**3. Route Organization**

- Use descriptive route names
- Document routing logic
- Review and optimize periodically

**4. Monitoring**

- Track route usage and success rates
- Set up alerts for high failure rates
- Analyze failover patterns


Troubleshooting
---------------

**Routing Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Calls not routing         | Check route exists; verify provider is         |
|                           | configured; check priority order               |
+---------------------------+------------------------------------------------+
| Wrong provider selected   | Review route priorities; check for customer-   |
|                           | specific overrides                             |
+---------------------------+------------------------------------------------+
| Failover not working      | Verify backup routes exist; check failover     |
|                           | conditions are met                             |
+---------------------------+------------------------------------------------+

**Provider Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| All routes failing        | Check the provider's ``health_status``; verify |
|                           | the hostname and the carrier's allowlist       |
+---------------------------+------------------------------------------------+
| High failover rate        | Check primary provider health; consider        |
|                           | changing route priorities                      |
+---------------------------+------------------------------------------------+


Related Documentation
---------------------

- :ref:`Provider Overview <provider-overview>` - Provider configuration
- :ref:`Call Overview <call-overview>` - Making outbound calls
- :ref:`Trunk Overview <trunk-overview>` - SIP trunking setup

