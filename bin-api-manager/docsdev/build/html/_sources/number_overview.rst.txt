.. _number-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low-Medium
   * **Cost:** Virtual numbers (+899 prefix) are free, up to the limit of the plan. Your number provider or carrier charges you for normal numbers. To use a normal number, run VoIPBin on your own server with your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
   * **Async:** No. ``POST https://api.voipbin.net/v1.0/numbers`` returns the created number. A virtual number is ``active`` at once. A normal number has the status that the number provider returns, usually ``active``.

VoIPBin's Number API enables you to provision, manage, and configure phone numbers for your communication applications. Numbers serve as the entry points for inbound calls and messages, and can be configured with custom flows for automated handling.

With the Number API you can:

- Search and provision phone numbers from available inventory
- Configure call and message handling flows
- Manage number settings and metadata
- Release numbers when no longer needed

Which carrier a normal number is purchased from is a platform setting managed by administrators. See :ref:`Number Provider <number-provider-main>`.


How Numbers Work
----------------
Numbers connect external callers to your VoIPBin applications through configurable flows.

**Number Architecture**

::

    +-----------------------------------------------------------------------+
    |                         Number System                                 |
    +-----------------------------------------------------------------------+

    External World                    VoIPBin                    Your Application
         |                               |                              |
         | Inbound call/SMS              |                              |
         | to +15551234567               |                              |
         +------------------------------>|                              |
         |                               |                              |
         |                        +------+------+                       |
         |                        |   Number    |                       |
         |                        | +1555123... |                       |
         |                        +------+------+                       |
         |                               |                              |
         |                   +-----------+-----------+                  |
         |                   |                       |                  |
         |                   v                       v                  |
         |            +------------+          +------------+            |
         |            | call_flow  |          | msg_flow   |            |
         |            +------+-----+          +------+-----+            |
         |                   |                       |                  |
         |                   v                       v                  |
         |            Execute flow            Execute flow              |
         |            (IVR, AI,               (auto-reply,              |
         |             queue, etc.)            forward, etc.)           |
         |                   |                       |                  |
         |                   +--------->+<-----------+                  |
         |                              |                               |
         |                              v                               |
         |                       +-----------+                          |
         |                       |  Webhook  |------------------------->|
         |                       +-----------+                          |

**Key Components**

- **Number**: A phone number provisioned in VoIPBin
- **Call Flow**: Actions to execute when a call arrives
- **Message Flow**: Actions to execute when an SMS/MMS arrives
- **Webhook**: Notifications sent to your application


Number Lifecycle
----------------
Numbers progress through predictable states from provisioning to release.

**Number States**

::

    Search available numbers
           |
           v
    GET /available_numbers
           |
           | POST /numbers (provision)
           v
    +------------+
    |   active   |
    +-----+------+
          |
          | DELETE /numbers/{id}
          v
    +------------+
    |  deleted   |
    +------------+

**State Descriptions**

.. list-table::
   :header-rows: 1

   * - State
     - What's happening
   * - active
     - Number is provisioned and ready to receive calls/messages
   * - deleted
     - Number has been released and is no longer active



Provisioning Numbers
--------------------
Provision numbers through a two-step process: search, then provision.

.. note:: **AI Implementation Hint**

   A normal number is ordered from a real number provider, which charges you for it. This is for a self-hosted installation with your own number provider. For development and testing, use virtual numbers (``type=virtual``) which are free and instantly available. Search with ``GET https://api.voipbin.net/v1.0/available_numbers?type=virtual`` and provision with ``POST https://api.voipbin.net/v1.0/numbers`` using a ``+899`` prefixed number and ``"type": "virtual"`` in the body.

**Step 1: Search Available Numbers**

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/available_numbers?token=<token>&country_code=US'

**Response:**

.. code::

    {
        "result": [
            {
                "number": "+15551234567",
                "country": "US",
                "region": "CA",
                "postal_code": "",
                "features": ["voice", "sms"]
            },
            {
                "number": "+15551234568",
                "country": "US",
                "region": "CA",
                "postal_code": "",
                "features": ["voice", "sms", "mms"]
            }
        ]
    }

**Step 2: Provision the Number**

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/numbers?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "number": "+15551234567"
        }'


.. _number-overview-flow_execution:

Flow Execution
--------------
VoIPBin's Number resource allows you to associate multiple flows with a single number for handling different types of communications.

**Flow Configuration**

::

    +-----------------------------------------------------------------------+
    |                    Number Flow Configuration                          |
    +-----------------------------------------------------------------------+

    Number: +15551234567
    +-----------------------------------------------------------------------+
    |                                                                       |
    |  call_flow_id: "<call-flow-id>"                                       |
    |  +---------------------------+                                        |
    |  | Inbound Call Flow         |                                        |
    |  | 1. Play greeting          |                                        |
    |  | 2. Collect DTMF           |                                        |
    |  | 3. Route to queue         |                                        |
    |  +---------------------------+                                        |
    |                                                                       |
    |  message_flow_id: "<message-flow-id>"                                 |
    |  +---------------------------+                                        |
    |  | Inbound Message Flow      |                                        |
    |  | 1. Parse keywords         |                                        |
    |  | 2. Auto-reply             |                                        |
    |  | 3. Create a case          |                                        |
    |  +---------------------------+                                        |
    |                                                                       |
    +-----------------------------------------------------------------------+

.. image:: _static/images/number-flow_execution.png

.. note:: **AI Implementation Hint**

   A ``call_flow_id`` or ``message_flow_id`` set to ``00000000-0000-0000-0000-000000000000`` means no flow is assigned. A call to a number without a call flow ends at once. A message to a number without a message flow is saved and sent to your webhook, but no flow runs. Create a flow via ``POST https://api.voipbin.net/v1.0/flows`` first, then assign it to the number via ``PUT https://api.voipbin.net/v1.0/numbers/{id}/flow_ids``. Flow IDs must be UUIDs. ``PUT`` refuses any other value with ``400``. ``POST /numbers`` saves such a value as no flow, so check the flow IDs in the response.

**Configure Flows**

.. code::

    $ curl -X PUT 'https://api.voipbin.net/v1.0/numbers/<number-id>/flow_ids?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "call_flow_id": "<call-flow-id>",
            "message_flow_id": "<message-flow-id>"
        }'


Number Types
------------
VoIPBin supports two number types.

.. list-table::
   :header-rows: 1

   * - Type
     - Description
   * - normal
     - A standard phone number purchased from a provider (Telnyx or Twilio). Routed via PSTN. The provider's own inventory may include geographic (local), toll-free, or mobile numbers -- VoIPBin does not distinguish between these sub-categories itself.
   * - virtual
     - Virtual numbers with +899 prefix. No provider purchase required. Receives SIP calls to ``sip:<number>@sip.voipbin.net``, for example from a SIP or WebRTC client. It does not receive SMS or MMS. A call to a virtual number with a ``tel`` destination, or dialed from a registered extension, is handled as a call to a real phone number and is refused.


**Normal vs Virtual Number Routing**

Calls to normal numbers come from the PSTN through an external provider (Telnyx/Twilio). Calls to virtual numbers come over SIP, without any provider.

::

    Normal Number (e.g. +15551234567)
    ==================================

      PSTN/Mobile                                                   Your Application
           |                                                                |
           | Outbound call from PSTN                                        |
           | to +15551234567                                                |
           +------------>  Telnyx/Twilio (provider)                         |
                                |                                           |
                                v                                           |
                          +-----------+                                     |
                          | Kamailio  |                                     |
                          +-----+-----+                                     |
                                |                                           |
                                v                                           |
                          +-----------+     +----------+     +-----------+  |
                          | Asterisk  |---->| Number   |---->| Call Flow |--+-->
                          +-----------+     | Lookup   |     | Execution |  |
                                            +----------+     +-----------+  |
                                            type: normal                    |
                                            provider: telnyx                |


      Virtual Number (e.g. +899123456789)
      ====================================

      Non-PSTN Caller                                                Your Application
      (SIP, WebRTC)                                                         |
           |                                                                |
           | SIP call                                                       |
           | to sip:+899123456789@sip.voipbin.net                           |
           +--------------- No Provider needed                              |
                                |                                           |
                                v                                           |
                          +-----------+                                     |
                          | Kamailio  |                                     |
                          +-----+-----+                                     |
                                |                                           |
                                v                                           |
                          +-----------+     +----------+     +-----------+  |
                          | Asterisk  |---->| Number   |---->| Call Flow |--+-->
                          +-----------+     | Lookup   |     | Execution |  |
                                            +----------+     +-----------+  |
                                            type: virtual                   |
                                            provider: none                  |

**Comparison**

.. list-table::
   :header-rows: 1

   * - Aspect
     - Normal Number
     - Virtual Number
   * - Format
     - E.164 (e.g. +15551234567)
     - +899 prefix (+899XXXXXXXXX)
   * - Provider
     - Telnyx or Twilio (SMS and MMS are received only on Telnyx numbers)
     - None (internal only)
   * - Inbound routing
     - PSTN -> Provider -> VoIPBin
     - SIP caller -> VoIPBin
   * - Flow execution
     - ``call_flow_id`` for calls, ``message_flow_id`` for messages
     - ``call_flow_id`` for calls only
   * - Best for
     - Production, external callers
     - Development, testing, calls over SIP


For billing and cost details, see :ref:`Billing Account <billing-account-overview>`.

**Virtual Number Tier Limits**

Virtual numbers are free to create but subject to tier-based limits. When the limit is reached, further virtual number creation is denied. See :ref:`Plan Tiers <billing-account-overview>` for tier limits and billing details.


Common Scenarios
----------------
Scenarios 1, 2 and 4 need a normal number. To use a normal number, run VoIPBin on your own server with your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).

**Scenario 1: Customer Service Hotline**

Set up a number for inbound customer calls.

::

    1. Search for an available number
       GET /available_numbers?country_code=US

    2. Provision the number
       POST /numbers { "number": "+18005551234" }

    3. Create IVR flow
       - Greeting message
       - Menu options (1=Sales, 2=Support, 3=Billing)
       - Route to appropriate queue

    4. Assign flow to number
       PUT /numbers/{id}/flow_ids { "call_flow_id": "...", "message_flow_id": "00000000-0000-0000-0000-000000000000" }

    Result:
    +--------------------------------------------+
    | Caller dials 1-800-555-1234               |
    | -> Hears: "Welcome to Company X..."        |
    | -> Press 1 for Sales                       |
    | -> Connected to sales queue                |
    +--------------------------------------------+

**Scenario 2: SMS Auto-Responder**

Configure automatic SMS responses.

::

    1. Provision local number for SMS
       POST /numbers { "number": "+15551234567" }

    2. Create message flow
       - Check for keywords (HOURS, HELP, STOP)
       - Send appropriate auto-reply
       - Create a case for other messages

    3. Assign message flow
       PUT /numbers/{id}/flow_ids { "call_flow_id": "00000000-0000-0000-0000-000000000000", "message_flow_id": "..." }

    Result:
    +--------------------------------------------+
    | Customer texts "HOURS"                     |
    | -> Auto-reply: "We're open Mon-Fri 9-5"    |
    +--------------------------------------------+

**Scenario 3: Virtual Number for Testing**

Create a virtual number for development and testing without purchasing from a provider.

::

    1. Search for available virtual numbers
       GET https://api.voipbin.net/v1.0/available_numbers?type=virtual&page_size=5

    2. Provision the virtual number
       POST /numbers { "number": "+899100000001", "type": "virtual" }

    3. Assign a call flow for testing
       PUT /numbers/{id}/flow_ids { "call_flow_id": "...", "message_flow_id": "00000000-0000-0000-0000-000000000000" }

    Result:
    +--------------------------------------------+
    | Virtual number +899100000001 is active    |
    | -> No provider charges                     |
    | -> Ready for development/testing           |
    +--------------------------------------------+

**Scenario 4: Multi-Purpose Number**

Use one number for both calls and messages.

::

    Number: +15551234567
    +--------------------------------------------+
    | call_flow_id: IVR with queue routing       |
    | message_flow_id: SMS keyword handler       |
    +--------------------------------------------+

    Inbound call -> Execute call flow
    Inbound SMS  -> Execute message flow


Best Practices
--------------

**1. Number Selection**

- Choose local numbers for regional presence
- Use toll-free for national customer service
- Consider number memorability for marketing

**2. Flow Configuration**

- Always configure both call and message flows
- Test flows before going live
- Use variables to personalize responses

**3. Number Management**

- Document what each number is used for
- Set up monitoring for call/message volumes
- Review and update flows regularly

**4. Compliance**

- Follow local regulations for number usage
- Include opt-out options for SMS
- Maintain records of number provisioning


Troubleshooting
---------------

**Provisioning Issues**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Number not available
     - Search again with ``GET /available_numbers`` and choose another number; the number may have been provisioned by another customer. The search takes ``country_code`` and ``type`` only, not a region
   * - Provisioning failed
     - A normal number needs a configured number provider, a verified customer and a plan without limits. To use a normal number, run VoIPBin on your own server with your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`). For a virtual number, check the plan limit and the number format


**Call/Message Issues**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Calls not connecting
     - Check flow is assigned; verify flow is valid; test flow in isolation
   * - Messages not received
     - Check that the number is a normal number bought from Telnyx: VoIPBin does not receive messages for virtual numbers or for numbers bought from Twilio
   * - Message flow does not run
     - Check that ``message_flow_id`` is set. The flow does not run while the conversation is assigned to an agent
   * - Wrong flow executing
     - Verify correct flow ID is assigned to number; check for flow execution errors



Related Documentation
---------------------

- :ref:`Flow Overview <flow-overview>` - Creating call and message flows
- :ref:`Queue Overview <queue-overview>` - Routing calls to agents
- :ref:`Message Overview <message-overview>` - SMS/MMS messaging
- :ref:`Webhook Overview <webhook-overview>` - Event notifications

