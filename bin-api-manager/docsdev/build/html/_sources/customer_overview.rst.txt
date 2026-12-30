.. _customer-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free (customer management operations incur no charges)
   * **Async:** No. All customer operations are synchronous and return immediately.

VoIPBin's Customer API provides account-level management for your organization within the platform. A customer represents a tenant account that owns resources like agents, numbers, flows, and billing. The Customer API enables you to view and update the account information, the webhook destination, and the debug flag of the account.

With the Customer API you can:

- View and update customer account information
- Set the webhook destination of the account
- Turn RTP capture on or off for debugging
- Change the default billing account
- Delete the account, or cancel its deletion


How Customers Work
------------------
A customer is the top-level organizational unit in VoIPBin that owns all other resources.

**Customer Architecture**

::

    +-----------------------------------------------------------------------+
    |                         Customer Account                              |
    +-----------------------------------------------------------------------+

    +-------------------+
    |     Customer      |
    |  (organization)   |
    +--------+----------+
             |
             | owns
             v
    +--------+----------+--------+----------+--------+----------+
    |                   |                   |                   |
    v                   v                   v                   v
    +----------+   +----------+   +----------+   +----------+
    |  Agents  |   | Numbers  |   |  Flows   |   | Billing  |
    +----------+   +----------+   +----------+   +----------+
         |              |              |              |
         v              v              v              v
    +---------+    +---------+    +---------+    +---------+
    | Users   |    | Phone   |    | Call    |    | Account |
    | Skills  |    | Lines   |    | Logic   |    | Balance |
    +---------+    +---------+    +---------+    +---------+

**Key Components**

- **Customer**: The tenant account that owns all resources
- **Agents**: Users who handle calls and messages
- **Numbers**: Phone numbers provisioned for the account
- **Flows**: Call and message handling logic
- **Billing**: Plan and token balance


Customer Properties
-------------------
Key properties of a customer account.

**Core Properties**

.. list-table::
   :header-rows: 1

   * - Property
     - Description
   * - id
     - (UUID) Unique identifier for the customer account
   * - name
     - (String) Display name of the organization
   * - detail
     - (String) Additional description or notes
   * - email
     - (String) Email address associated with the account
   * - phone_number
     - (String) Phone number associated with the account
   * - address
     - (String) Physical or mailing address
   * - webhook_method
     - (enum string) HTTP method for webhooks: POST, GET, PUT, DELETE
   * - webhook_uri
     - (String) URI for webhook event notifications
   * - billing_account_id
     - (UUID) Default billing account. From ``GET /billing_account``
   * - metadata
     - (Object) Configuration flags. Contains ``rtp_debug`` (Boolean)
   * - email_verified
     - (Boolean) Whether the email address has been verified
   * - status
     - (enum string) Account status: initial, active, frozen, deleted, expired
   * - identity_verification\_ status
     - (enum string) Identity verification state: none, pending, verified, rejected


**Timestamps**

.. list-table::
   :header-rows: 1

   * - Property
     - Description
   * - tm_deletion_scheduled
     - (ISO 8601, nullable) When the deletion was requested. The account is permanently deleted 30 days after this time
   * - tm_create
     - (ISO 8601) When the account was created
   * - tm_update
     - (ISO 8601) When the account was last modified
   * - tm_delete
     - (ISO 8601, nullable) When the account was deleted



Managing Customers
------------------
Access and update customer account information.

**Get Customer Information**

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/customer?token=<token>'

**Response:**

.. code::

    {
        "id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "Acme Corporation",
        "detail": "Enterprise customer account",
        "email": "admin@acme-corp.com",
        "phone_number": "+15551234567",
        "address": "123 Main St, San Francisco, CA 94105",
        "webhook_method": "POST",
        "webhook_uri": "https://webhooks.acme-corp.com/voipbin",
        "billing_account_id": "a1b2c3d4-5678-90ab-cdef-1234567890ab",
        "metadata": {
            "rtp_debug": false
        },
        "email_verified": true,
        "status": "active",
        "identity_verification_status": "none",
        "tm_deletion_scheduled": null,
        "tm_create": "2024-01-01T00:00:00Z",
        "tm_update": "2024-01-15T10:30:00Z",
        "tm_delete": null
    }

**Update Customer Information**

.. code::

    $ curl -X PUT 'https://api.voipbin.net/v1.0/customer?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "name": "Acme Corporation Inc.",
            "detail": "Updated enterprise account"
        }'

**Update Customer Metadata**

Update configuration flags for your customer account. Requires CustomerAdmin permission.

.. code::

    $ curl -X PUT 'https://api.voipbin.net/v1.0/customer/metadata?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "rtp_debug": true
        }'

.. note:: **AI Implementation Hint**

   The ``rtp_debug`` flag enables RTP packet capture (PCAP) for the new incoming and outgoing calls of this customer. This is useful for debugging audio quality issues such as one-way audio, codec mismatches, or jitter. Enabling this increases storage usage — disable it after debugging is complete by setting ``rtp_debug`` to ``false``.

**Default Outgoing Source Number**

The default caller ID used for outgoing PSTN calls when no explicit source number is specified in the call request is now managed via the OutboundConfig API. See the :ref:`OutboundConfig Overview <outbound-config-overview>` for details.

**Update Default Billing Account**

Change the billing account used to fund the customer's usage. Requires CustomerAdmin permission. The target billing account must already exist and belong to your customer account.

.. code::

    $ curl -X PUT 'https://api.voipbin.net/v1.0/customer/billing_account_id?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "billing_account_id": "b8c9d0e1-f2a3-4567-8901-23456789abcd"
        }'

**Admin-Only Customer Management**

VoIPBin staff with ``ProjectSuperAdmin`` permission can manage any customer account via the plural ``/customers`` endpoints (list, create, get by ID, update, delete, freeze, recover, and manage another customer's billing account ID or metadata). Regular customer accounts always receive ``403 Permission Denied`` on these endpoints and should use the singular ``/customer`` endpoints documented above instead. See the :ref:`Customer Tutorial <customer-tutorial>` for admin endpoint examples.


Account Deletion Lifecycle
--------------------------
Customer accounts follow a defined status lifecycle that governs account creation, verification, and deletion.

**Status Lifecycle**

::

    Signup              Email Verified         Unregister          Grace Period
    +----------+       +----------+           +----------+       +----------+
    | initial  | ----> |  active  | --------> |  frozen  | ----> | deleted  |
    +----------+       +----------+           +----------+       +----------+
         |                  ^                      |
         | no verify        | POST /auth/email-    |
         | within 72h       | verify-resend,       | (cancel unregister)
         |                  | then email-verify    |
         v                  |                      v
    +----------+            |                 +----------+
    | expired  |------------+                 |  active  |
    +----------+                              +----------+
         |
         | not verified for at
         | least 30 days
         v
    +----------+
    | deleted  |
    +----------+

**Status Values**

.. list-table::
   :header-rows: 1

   * - Status
     - Description
   * - initial
     - Account created, pending email verification.
   * - active
     - Normal operation, fully verified. All features available.
   * - frozen
     - Deletion scheduled, 30-day grace period (or immediate deletion in progress). Active calls are hung up. ``/v1.0`` API requests are rejected with ``403 ACCOUNT_FROZEN``.
   * - deleted
     - Permanently deleted. The name and contact fields of the account are anonymized, and the resources listed under "What Happens on Permanent Deletion" removed.
   * - expired
     - Unverified signup expired. The account was never activated, but it is **not** a terminal state: requesting a new verification link via ``POST /auth/email-verify-resend`` and following it returns the account to ``active``. This is possible for at least 30 days after the account expired; an account that is still not verified after that is moved to ``deleted`` and its personal data is anonymized. See :ref:`Auth — Email Verify Resend <auth-overview>`.


**Self-Service Unregistration**

A customer can request account deletion via the unregister endpoint. This freezes the account and schedules permanent deletion after a 30-day grace period.

.. code::

    $ curl -X POST 'https://api.voipbin.net/auth/unregister' \
        --header 'Content-Type: application/json' \
        --header 'Authorization: Bearer <token>' \
        --data '{
            "password": "yourPassword"
        }'

When an account is frozen:

- Active calls are hung up
- Every ``/v1.0`` API request, including ``GET``, is rejected with ``403 ACCOUNT_FROZEN``. ``/auth/login`` and ``/auth/unregister`` keep working
- The ``tm_deletion_scheduled`` field is set to the time of the request. The permanent deletion follows 30 days later
- The ``status`` changes to ``frozen``

**Immediate Deletion**

To skip the 30-day grace period and delete the account immediately, include ``"immediate": true``. Immediate deletion is also available to an account that never verified its email (``initial`` or ``expired`` status); the 30-day unregistration without ``immediate`` requires an ``active`` account. An ``expired`` account cannot use the ``password`` method (login is refused), so it uses ``confirmation_phrase`` with an existing token or access key. ``password`` and ``confirmation_phrase`` are mutually exclusive -- provide exactly one: ``password`` with a token, or ``confirmation_phrase`` set to ``"DELETE"`` with a token or an access key. With an access key, leave out the ``Authorization`` header and add ``?accesskey=<your-accesskey>`` to the URL.

.. code::

    $ curl -X POST 'https://api.voipbin.net/auth/unregister' \
        --header 'Content-Type: application/json' \
        --header 'Authorization: Bearer <token>' \
        --data '{
            "confirmation_phrase": "DELETE",
            "immediate": true
        }'

.. note:: **AI Implementation Hint**

   Immediate deletion cannot be undone. These customer resources are cascade-deleted: agents, numbers, flows, queues, trunks, extensions, files, billing accounts, tags, transcriptions, contacts, calls, activeflows, schedules, outbound configuration, and direct hashes. The name and contact fields of the account are anonymized. Do not call this endpoint unless the user has explicitly confirmed they want permanent, irreversible deletion.

**Cancel Unregistration (Recover Account)**

During the 30-day grace period, a frozen account can be recovered by cancelling the unregistration.

.. code::

    $ curl -X DELETE 'https://api.voipbin.net/auth/unregister' \
        --header 'Authorization: Bearer <token>'

This restores the account to ``active`` status, clears the ``tm_deletion_scheduled`` field, and re-enables all operations. A frozen account whose email was never verified cannot be recovered this way.

**What Happens on Permanent Deletion**

When the grace period expires (or immediate deletion is requested), the following resources are cascade-deleted:

- Agents
- Numbers
- Flows
- Queues
- Trunks
- Extensions
- Files
- Billing accounts
- Tags
- Transcriptions
- Contacts
- Calls and activeflows
- Schedules
- Outbound configuration
- Direct hashes

The ``name`` and ``email`` of the account are replaced with generated values, ``phone_number``, ``address`` and ``webhook_uri`` are cleared, and the account status transitions to ``deleted``.


Resource Ownership
------------------
All resources in VoIPBin are scoped to a customer.

**Resource Hierarchy**

::

    Customer: "Acme Corp"
    +-----------------------------------------------------------------------+
    |                                                                       |
    |  Agents (10)                                                          |
    |  +-- John Smith (agent-001)                                          |
    |  +-- Jane Doe (agent-002)                                            |
    |  +-- ... (8 more)                                                    |
    |                                                                       |
    |  Numbers (5)                                                          |
    |  +-- +15551234567 (main line)                                        |
    |  +-- +15559876543 (support)                                          |
    |  +-- ... (3 more)                                                    |
    |                                                                       |
    |  Flows (8)                                                            |
    |  +-- IVR Main Menu                                                   |
    |  +-- Support Queue Router                                            |
    |  +-- ... (6 more)                                                    |
    |                                                                       |
    |  Queues (3)                                                           |
    |  +-- Sales Queue                                                     |
    |  +-- Support Queue                                                   |
    |  +-- Billing Queue                                                   |
    |                                                                       |
    +-----------------------------------------------------------------------+

**Resource Isolation**

::

    +-------------------+        +-------------------+
    |   Customer A      |        |   Customer B      |
    +-------------------+        +-------------------+
    | Agents: A1, A2    |        | Agents: B1, B2    |
    | Numbers: +1555... |        | Numbers: +1666... |
    | Flows: Flow-A     |        | Flows: Flow-B     |
    +-------------------+        +-------------------+
           |                            |
           |  ISOLATED                  |
           |  (cannot access            |
           |   each other's resources)  |
           +----------------------------+


Default Admin Agent
-------------------
Every customer account automatically has a default admin agent.

::

    Customer Created
           |
           v
    +-------------------+
    | Auto-create       |
    | Admin Agent       |
    +--------+----------+
             |
             v
    +-------------------+
    | Properties:       |
    | o Admin permission|
    | o Username is the |
    |   customer email  |
    +-------------------+

You can delete this agent or change its password like any other agent. Deleting or demoting the last admin of a customer is rejected with ``409 AGENT_LAST_ADMIN``.

.. note:: **AI Implementation Hint**

   The customer ``id`` is the top-level scoping identifier for all resources in VoIPBin. When creating agents, numbers, flows, or any other resource, they are automatically associated with the customer of the authenticated user. You do not need to pass ``customer_id`` explicitly in most creation requests -- it is derived from the authentication token.


Common Scenarios
----------------

**Scenario 1: Account Setup**

Initial configuration of a new customer account.

::

    1. Customer account created
       +--------------------------------------------+
       | Customer: "New Company LLC"               |
       | Status: active (after email verification) |
       | Admin agent: auto-created                 |
       +--------------------------------------------+

    2. Create additional agents
       POST /agents { "username": "admin@..." }

    3. Create numbers (virtual numbers are free)
       POST /numbers { "number": "+899...", "type": "virtual" }

    4. Create flows
       POST /flows { "name": "Main IVR" }

    5. Configure resources
       Link numbers to flows, agents to queues

**Scenario 2: Multi-Department Setup**

Organize resources by department.

::

    Customer: "Enterprise Corp"
    +--------------------------------------------+
    |                                            |
    | Sales Department:                          |
    | - Agents: sales-1, sales-2, sales-3       |
    | - Queue: Sales Queue (tags: sales)        |
    | - Number: +18005551111                    |
    |                                            |
    | Support Department:                        |
    | - Agents: support-1, support-2            |
    | - Queue: Support Queue (tags: support)    |
    | - Number: +18005552222                    |
    |                                            |
    | Billing Department:                        |
    | - Agents: billing-1                       |
    | - Queue: Billing Queue (tags: billing)    |
    | - Number: +18005553333                    |
    |                                            |
    +--------------------------------------------+

**Scenario 3: Account Review**

Periodic review of account resources.

::

    Review Checklist:
    +--------------------------------------------+
    | 1. Check active agents                     |
    |    GET /agents -> count, statuses          |
    |                                            |
    | 2. Review provisioned numbers              |
    |    GET /numbers -> count, status           |
    |                                            |
    | 3. Audit flows                             |
    |    GET /flows -> names, last updated       |
    |                                            |
    | 4. Check billing status                    |
    |    GET /billing_account -> balance         |
    +--------------------------------------------+


Best Practices
--------------

**1. Account Organization**

- Use descriptive customer names
- Document account purpose in detail field
- Keep resource naming consistent

**2. Security**

- Limit admin permissions to necessary agents
- Regularly audit agent access
- Use strong passwords for all agents

**3. Resource Management**

- Clean up unused numbers and flows
- Monitor agent activity
- Archive inactive resources

**4. Monitoring**

- Track account usage metrics
- Set up alerts for unusual activity
- Review billing regularly


Troubleshooting
---------------

**Access Issues**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Cannot access customer data
     - Verify API token is valid. ``GET /customer`` needs an admin or manager permission, ``PUT /customer`` needs admin
   * - Resources not visible
     - Ensure accessing correct customer ID; verify resource exists


**Account Issues**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Account frozen
     - Account has deletion scheduled. Cancel with ``DELETE /auth/unregister`` to recover
   * - Cannot update account
     - Verify admin permission. A ``frozen`` or ``expired`` account rejects every API request with ``403``, including reads



Related Documentation
---------------------

- :ref:`Agent Overview <agent-overview>` - Managing agents
- :ref:`Billing Account Overview <billing-account-overview>` - Account billing
- :ref:`Number Overview <number-overview>` - Phone number management
- :ref:`Flow Overview <flow-overview>` - Call flow configuration
