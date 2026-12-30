.. _trunk-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low. A trunk is a single, standalone resource: create it with a domain name and authentication, then point your SIP device or PBX at it.
   * **Cost:** Free to create and manage. Your carrier charges you for outbound calls to phone numbers.
   * **Async:** No. ``POST https://api.voipbin.net/v1.0/trunks`` returns immediately with the created trunk.

VoIPBin's Trunk API lets you connect your own SIP device or PBX to VoIPBin as a SIP trunk, so it can place outbound calls to the PSTN through VoIPBin. Creating a trunk reserves a dedicated SIP domain address (``{domain_name}.trunk.voipbin.net``) and configures how VoIPBin authenticates INVITE requests arriving at that address.

The Trunk API provides:

- A dedicated SIP domain address for outbound trunking, built from the ``domain_name`` you choose
- Basic authentication (SIP username/password)
- Standard CRUD management (create, list, retrieve, update, delete)

A trunk is a standalone resource. It does not require a :ref:`Provider <provider-overview>`, :ref:`Route <route-overview>`, or :ref:`Extension <extension-overview>` to be created first, and it is not used to configure any of those resources. See `Trunking vs Other Resources`_ below for how it relates to them.


How Trunks Work
---------------
A trunk lets an external SIP device authenticate against VoIPBin and place outbound calls through it.

**Trunk Architecture**

::

    +-----------------------------------------------------------------------+
    |                          Trunk System                                 |
    +-----------------------------------------------------------------------+

    +-------------------+
    |   Your SIP Device |
    |   or PBX (UA)      |
    +--------+----------+
             |
             | INVITE to {domain_name}.trunk.voipbin.net
             | (authenticated via username/password)
             v
    +-------------------+
    |     VoIPBin       |
    |   Trunk Endpoint  |
    +--------+----------+
             |
             v
    +-------------------+
    |       PSTN         |
    |  (Phone Network)   |
    +-------------------+

**Key Components**

- **Trunk**: The resource that defines the SIP domain and authentication for your device
- **Domain name**: The unique subdomain, reachable at ``{domain_name}.trunk.voipbin.net``
- **Auth types**: Use ``basic`` (username/password). ``ip`` and ``allowed_ips`` are accepted and stored, but a source IP does not replace the credentials: every new INVITE needs them
- **PSTN**: Public Switched Telephone Network, reached once the INVITE is authenticated


Trunking vs Other Resources
----------------------------
"SIP trunking" appears in several related but independent VoIPBin resources. A trunk is not built from these other resources, and they are not built from a trunk.

+-----------------------+---------------------------------------------+------------------------------------------------+
| Resource              | Direction                                   | Purpose                                        |
+=======================+=============================================+================================================+
| Trunk (this API)      | Your device -> VoIPBin -> PSTN              | Lets your own SIP device/PBX                   |
|                       | (outbound)                                  | authenticate into VoIPBin and place            |
|                       |                                             | outbound calls                                 |
+-----------------------+---------------------------------------------+------------------------------------------------+
| Provider              | VoIPBin -> Carrier -> PSTN                  | Configures the upstream carrier                |
|                       | (outbound)                                  | VoIPBin itself uses to place                   |
|                       |                                             | outbound calls                                 |
+-----------------------+---------------------------------------------+------------------------------------------------+
| Route                 | VoIPBin -> Provider selection               | Chooses which Provider handles an              |
|                       |                                             | outbound call, with failover                   |
+-----------------------+---------------------------------------------+------------------------------------------------+
| Extension             | PSTN <-> VoIPBin <-> your device            | Registers your SIP device to receive           |
|                       | (inbound and outbound)                      | inbound calls. A registered device can also    |
|                       |                                             | dial phone numbers                             |
+-----------------------+---------------------------------------------+------------------------------------------------+

See :ref:`Trunk Overview <trunk-overview-trunking>` for the authentication and call-handling details of this Trunk API.


.. note:: **AI Implementation Hint**

   A trunk is created with a single call to ``POST https://api.voipbin.net/v1.0/trunks``. There is no separate provider, route, or extension setup required. Set ``auth_types: ["basic"]``, supply ``username`` and ``password``, and send ``"allowed_ips": []``. A trunk with only ``["ip"]`` cannot place calls without credentials.


Managing Trunks
----------------
Trunks are managed through the ``/v1.0/trunks`` endpoints.

**Get list of trunks**

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/trunks?token=<YOUR_AUTH_TOKEN>'

    {
        "result": [
            {
                "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "name": "Primary Carrier",
                "detail": "Main PSTN trunk for outbound calls",
                "domain_name": "carrier.example.com",
                "auth_types": ["basic"],
                "username": "trunk_user",
                "password": "trunk_pass",
                "allowed_ips": [],
                "tm_create": "2024-03-01T10:00:00.000000Z",
                "tm_update": "2024-03-01T10:00:00.000000Z",
                "tm_delete": null
            }
        ],
        "next_page_token": "2024-03-01T10:00:00.000000Z"
    }

**Get trunk detail**

.. code::

    $ curl -k --location --request GET 'https://api.voipbin.net/v1.0/trunks/a1b2c3d4-e5f6-7890-abcd-ef1234567890?token=<YOUR_AUTH_TOKEN>'

**Create a trunk**

``name``, ``detail``, ``domain_name``, ``auth_types``, ``username``, ``password``, and ``allowed_ips`` are all required.

.. code::

    $ curl -k --location --request POST 'https://api.voipbin.net/v1.0/trunks?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data '{
            "name": "Primary Carrier",
            "detail": "Main PSTN trunk for outbound calls",
            "domain_name": "carrier.example.com",
            "auth_types": ["basic"],
            "username": "trunk_user",
            "password": "trunk_pass",
            "allowed_ips": []
        }'

    {
        "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "Primary Carrier",
        "detail": "Main PSTN trunk for outbound calls",
        "domain_name": "carrier.example.com",
        "auth_types": ["basic"],
        "username": "trunk_user",
        "password": "trunk_pass",
        "allowed_ips": [],
        "tm_create": "2024-03-01T10:00:00.000000Z",
        "tm_update": null,
        "tm_delete": null
    }

**Update a trunk**

Every field is optional. An omitted field keeps its current value. The ``domain_name`` cannot be changed after creation.

.. code::

    $ curl -k --location --request PUT 'https://api.voipbin.net/v1.0/trunks/a1b2c3d4-e5f6-7890-abcd-ef1234567890?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data '{
            "name": "Primary Carrier (updated)",
            "detail": "Main PSTN trunk for outbound calls",
            "auth_types": ["basic"],
            "username": "trunk_user",
            "password": "trunk_pass",
            "allowed_ips": []
        }'

**Delete a trunk**

.. code::

    $ curl -k --location --request DELETE 'https://api.voipbin.net/v1.0/trunks/a1b2c3d4-e5f6-7890-abcd-ef1234567890?token=<YOUR_AUTH_TOKEN>'


Common Scenarios
----------------

**Scenario 1: PBX with basic authentication**

Point an on-premise PBX at VoIPBin using a username and password.

::

    Configuration:
    +--------------------------------------------+
    | Trunk: "Office PBX"                        |
    | domain_name: office-pbx.example.com        |
    | auth_types: ["basic"]                      |
    | username / password: PBX SIP credentials   |
    +--------------------------------------------+

    Call Flow:
    +--------------------------------------------+
    | PBX sends INVITE with credentials          |
    |   -> office-pbx.example.com.trunk.voipbin.net |
    |   -> VoIPBin authenticates and connects    |
    |      the call to the PSTN                  |
    +--------------------------------------------+


Best Practices
--------------

**1. Authentication**

- Use strong, unique passwords for basic authentication
- Use a separate trunk for each device or site, so one password can be changed without affecting the others
- Rotate credentials periodically

**2. Domain Naming**

- Choose a ``domain_name`` that is easy to identify in logs (e.g. per office or per device)
- Remember ``domain_name`` cannot be changed after creation; delete and recreate the trunk if it must change

**3. Monitoring**

- Track call success/failure rates on calls placed through the trunk
- Check authentication failures on your SIP device. An INVITE that fails authentication creates no call, so it does not appear in ``GET /calls``


Troubleshooting
---------------

+---------------------------+--------------------------------------------------+
| Symptom                   | Solution                                         |
+===========================+==================================================+
| 407 loop / auth failure   | Confirm the SIP client sends credentials in      |
|                           | response to the 407 challenge; verify            |
|                           | username/password match the trunk                |
+---------------------------+--------------------------------------------------+
| INVITE rejected           | Send the username and password. A source IP in   |
|                           | ``allowed_ips`` does not replace them            |
+---------------------------+--------------------------------------------------+
| Calls not connecting      | Confirm the ``domain_name`` in the INVITE        |
|                           | request-URI matches the trunk's domain; dial the |
|                           | destination in E.164 format (``+`` and country   |
|                           | code); send an active normal number of your      |
|                           | account as the caller ID (From user), not a      |
|                           | virtual number (``+899``), or set a default      |
|                           | outgoing source number                           |
+---------------------------+--------------------------------------------------+
| No audio / one-way audio  | Check RTP ports, NAT traversal, and that both    |
|                           | endpoints can send/receive media                 |
+---------------------------+--------------------------------------------------+


Related Documentation
---------------------

- :ref:`Trunk Overview <trunk-overview-trunking>` - Authentication and call handling details
- :ref:`Domain name <trunk-overview-domain_name>` - How the SIP domain address works
- :ref:`Provider Overview <provider-overview>` - VoIPBin's own outbound carrier configuration
- :ref:`Route Overview <route-overview>` - Call routing and failover between providers
- :ref:`Extension Overview <extension-overview>` - SIP endpoint registration for inbound calls
- :ref:`Call Overview <call-overview>` - Making and receiving calls
