.. _provider-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free. Providers are configuration records. Costs are incurred when calls are routed through the configured provider, not when creating the provider entry.
   * **Async:** No. ``POST https://api.voipbin.net/v1.0/providers`` returns immediately with the created provider.

VoIPBin's Provider API enables management of telecommunication service providers that handle external call routing. Providers are SIP trunking services that connect VoIPBin to the PSTN (Public Switched Telephone Network) and other external networks.

With the Provider API you can:

- Set up a carrier-backed SIP trunk in one step via ``POST /providers/setup``
- Configure SIP trunk providers manually
- Set technical parameters for call routing
- Add custom SIP headers to the calls sent to a provider
- Restrict the codecs offered to a provider
- Check the ``health_status`` of a provider
- Diagnose a provider that does not work with the deep diagnosis (see :ref:`Provider Diagnosis <provider-diagnosis-overview>`)


Easy Provider Setup
-------------------

``POST https://api.voipbin.net/v1.0/providers/setup`` lets a ProjectSuperAdmin submit a carrier API key and have VoIPBin automatically validate the key, create the carrier-side SIP credential connection, and create the VoIPBin provider record — all in a single request.

**Supported carriers:** ``telnyx``

**How it works:**

::

    +--------------------------------------------+
    |  POST /providers/setup                     |
    |                                            |
    |  1. Validate carrier API key               |
    |  2. Create carrier SIP credential conn.    |
    |  3. Create VoIPBin provider record         |
    |  Returns: provider (id, hostname, …)       |
    +--------------------------------------------+

.. note:: **AI Implementation Hint**

   Use ``POST /providers/setup`` instead of ``POST /providers`` when you have a carrier API key and want the platform to handle the SIP trunk creation automatically. If the API key is invalid or lacks the required permissions, the endpoint returns ``400`` with reason ``CARRIER_CREDENTIALS_REJECTED``. On success, the returned provider ``id`` can immediately be referenced in ``POST /routes`` to enable outbound call routing.


How Providers Work
------------------
Providers connect VoIPBin to external telephone networks.

**Provider Architecture**

::

    +-----------------------------------------------------------------------+
    |                         Provider System                               |
    +-----------------------------------------------------------------------+

    VoIPBin                         Provider                    External
       |                               |                           |
       | Outbound call                 |                           |
       +------------------------------>|                           |
       |                               | Route to PSTN             |
       |                               +-------------------------->|
       |                               |                           |
       |                               |        Call connects      |
       |<------------------------------|<--------------------------+
       |                               |                           |

    +-------------------+        +-------------------+        +-----------+
    |    VoIPBin        |        |     Provider      |        |   PSTN    |
    |    Platform       |<------>|   (SIP Trunk)     |<------>|  Network  |
    +-------------------+        +-------------------+        +-----------+
                                        |
                              +---------+---------+
                              |                   |
                              v                   v
                        +---------+         +---------+
                        | Telnyx  |         | Twilio  |
                        +---------+         +---------+

**Key Components**

- **Provider**: A SIP trunk service for external call routing
- **Hostname**: The SIP server address
- **Tech Prefix/Postfix**: Number formatting rules
- **Tech Headers**: Custom SIP headers added to every INVITE sent to the provider


Provider Configuration
----------------------
Configure providers with technical parameters.

**Provider Properties**

+-------------------+------------------------------------------------------------------+
| Property          | Description                                                      |
+===================+==================================================================+
| id                | Unique identifier for the provider                               |
+-------------------+------------------------------------------------------------------+
| name              | Display name of the provider                                     |
+-------------------+------------------------------------------------------------------+
| detail            | Description or notes                                             |
+-------------------+------------------------------------------------------------------+
| type              | Protocol type (e.g., "sip")                                      |
+-------------------+------------------------------------------------------------------+
| hostname          | SIP server address (e.g., sip.telnyx.com)                        |
+-------------------+------------------------------------------------------------------+
| tech_prefix       | Prefix to add to dialed numbers                                  |
+-------------------+------------------------------------------------------------------+
| tech_postfix      | Suffix to add to dialed numbers                                  |
+-------------------+------------------------------------------------------------------+
| tech_headers      | Custom SIP headers for the provider                              |
+-------------------+------------------------------------------------------------------+
| codecs            | Comma-separated codec preference list for PSTN outbound calls    |
+-------------------+------------------------------------------------------------------+
| metadata          | Carrier resource IDs stored by ``POST /providers/setup``         |
+-------------------+------------------------------------------------------------------+
| health_status     | Result of the last health check: unknown, healthy or unhealthy   |
+-------------------+------------------------------------------------------------------+
| result_code       | Raw result of the last health check (e.g., "200", "no-response") |
+-------------------+------------------------------------------------------------------+
| health_checked_at | Time of the last health check, or null                           |
+-------------------+------------------------------------------------------------------+
| tm_create         | Time the provider was created                                    |
+-------------------+------------------------------------------------------------------+
| tm_update         | Time of the last update                                          |
+-------------------+------------------------------------------------------------------+
| tm_delete         | Time the provider was deleted, or null                           |
+-------------------+------------------------------------------------------------------+

**Example Provider Configuration**

.. code::

    {
        "id": "4dbeabd6-f397-4375-95d2-a38411e07ed1",
        "type": "sip",
        "hostname": "sip.telnyx.com",
        "tech_prefix": "",
        "tech_postfix": "",
        "tech_headers": {
            "X-Custom-Header": "value"
        },
        "name": "Telnyx Production",
        "detail": "Primary outbound carrier",
        "metadata": {},
        "codecs": "",
        "health_status": "healthy",
        "health_checked_at": "2024-01-01T01:00:00Z",
        "result_code": "200",
        "tm_create": "2024-01-01T00:00:00Z",
        "tm_update": null,
        "tm_delete": null
    }


.. note:: **AI Implementation Hint**

   All provider endpoints require **ProjectSuperAdmin** permission. Customer accounts receive ``403``. The ``tech_prefix`` and ``tech_postfix`` fields modify the dialed number before sending to the provider. Most providers do not require these fields (leave as empty strings). The ``tech_headers`` field is an object of custom SIP headers sent with every call to this provider -- use it for a token or routing hint that the provider reads from a header. A provider has no username or password field, and VoIPBin does not answer a ``401`` or ``407`` challenge. The provider must accept the calls without SIP digest authentication.


Codec Configuration
-------------------

The ``codecs`` field controls which audio codecs VoIPBin offers during SDP negotiation for PSTN
outbound calls routed through this provider.

**How it works:**

When an outbound call is placed through a SIP provider, VoIPBin sends an SDP offer listing the
allowed codecs in the order specified. The provider (carrier) selects from that list during SDP
negotiation. Setting ``codecs`` restricts VoIPBin's offer to only the listed codecs.

**Codecs field rules:**

- **Format:** Comma-separated codec names (e.g., ``"PCMU,PCMA"``). No spaces around commas.
- **Empty string (``""``):** No restriction applied — VoIPBin offers its default list, ``PCMU`` and ``PCMA``.
- **PSTN outbound only:** This field only affects calls routed to the PSTN through this provider. SIP-to-SIP calls within VoIPBin are not affected.
- **Valid only for type ``sip``:** Ignored for other provider types.

**Commonly used codecs:**

+----------+------------------------------------------+
| Codec    | Description                              |
+==========+==========================================+
| PCMU     | G.711 µ-law (North America, standard)    |
+----------+------------------------------------------+
| PCMA     | G.711 A-law (Europe/international)       |
+----------+------------------------------------------+
| G729     | G.729 (compressed, lower bandwidth)      |
+----------+------------------------------------------+

**Setting codecs:**

- **At creation:** Pass ``"codecs"`` in the request body of ``POST /providers``.
- **After creation:** Update via ``PUT /providers/{id}`` with ``{"codecs": "PCMU,PCMA"}``.
- **After setup:** ``POST /providers/setup`` does **not** accept a ``codecs`` parameter.
  Set codec restrictions afterward using ``PUT /providers/{id}``.

.. note:: **AI Implementation Hint**

   The default offer is already ``PCMU,PCMA``. Set ``codecs`` when a carrier needs another codec,
   only one codec, or another order, for example ``"codecs": "PCMA"``. Leave ``codecs`` as an empty
   string (``""``) otherwise.

Provider Types
--------------
VoIPBin supports various provider configurations.

**SIP Provider**

::

    +--------------------------------------------+
    | SIP Provider                               |
    +--------------------------------------------+
    | Protocol: SIP (Session Initiation Protocol)|
    | Used for: Voice calls                      |
    | Example: Telnyx, Twilio, Bandwidth         |
    +--------------------------------------------+

    Outbound Call Flow:
    VoIPBin -> SIP INVITE -> Provider -> PSTN


Number Formatting
-----------------
Providers may require specific number formats.

**Tech Prefix/Postfix Usage**

::

    Original Number: +15551234567

    With Prefix "1":
    +--------------------------------------------+
    | Dialed: 1+15551234567                      |
    +--------------------------------------------+

    With Postfix "*9":
    +--------------------------------------------+
    | Dialed: +15551234567*9                     |
    +--------------------------------------------+

    With Both:
    +--------------------------------------------+
    | Dialed: 1+15551234567*9                    |
    +--------------------------------------------+

The request URI is ``sip:{tech_prefix}{number}{tech_postfix}@{hostname}``. Do not put a host name in ``tech_postfix``.


Common Scenarios
----------------

**Scenario 1: Primary Provider Setup**

Configure main outbound provider.

::

    Provider: "Main Carrier"
    +--------------------------------------------+
    | name: "Telnyx Production"                  |
    | hostname: "sip.telnyx.com"                 |
    | type: "sip"                                |
    |                                            |
    | Used for: All outbound calls               |
    +--------------------------------------------+

**Scenario 2: Multi-Provider Configuration**

Configure multiple providers for failover.

::

    Primary Provider: "Telnyx"
    +--------------------------------------------+
    | hostname: "sip.telnyx.com"                 |
    | Priority of its route: 1 (tried first)     |
    +--------------------------------------------+

    Secondary Provider: "Twilio"
    +--------------------------------------------+
    | hostname: "sip.twilio.com"                 |
    | Priority of its route: 2 (failover)        |
    +--------------------------------------------+

    Routing Logic:
    1. Try the primary provider
    2. If the provider fails before the call is answered,
       try the secondary

Busy, no answer and a rejected call do not start a failover. See :ref:`Route Failover <route-overview-route_failover>`.

**Scenario 3: Regional Providers**

Use different providers for different regions.

::

    US Provider: "Telnyx US"
    +--------------------------------------------+
    | Route target: +1                           |
    | Optimal routing for US calls               |
    +--------------------------------------------+

    EU Provider: "Telnyx EU"
    +--------------------------------------------+
    | One route each for target +44, +49, +33    |
    | Optimal routing for EU calls               |
    +--------------------------------------------+


Best Practices
--------------

**1. Provider Selection**

- Choose providers with good coverage for your regions
- Consider pricing, quality, and reliability
- Test providers before production use

**2. Configuration**

- Keep carrier API keys and secret ``tech_headers`` values secure
- Document provider-specific requirements
- Test number formatting thoroughly

**3. Failover**

- Configure multiple providers
- Set up proper failover routing
- Monitor provider health

**4. Monitoring**

- Track call success rates per provider
- Monitor latency and quality
- Set up alerts for provider issues


Troubleshooting
---------------

**Setup Endpoint Errors**

+---------------------------+------------------------------------------------+
| HTTP Status               | Cause and Fix                                  |
+===========================+================================================+
| 400 Bad Request           | Reason ``CARRIER_CREDENTIALS_REJECTED``: the   |
|                           | carrier API key is invalid or has too few      |
|                           | permissions. Verify the key in the carrier's   |
|                           | dashboard and try again.                       |
+---------------------------+------------------------------------------------+
| 400 Bad Request           | Reason ``INVALID_ARGUMENT``: a required field  |
|                           | is missing (``carrier``, ``name``,             |
|                           | ``credentials.api_key``), the carrier is not   |
|                           | supported, or another setup step failed.       |
+---------------------------+------------------------------------------------+
| 403 Forbidden             | The caller has no ProjectSuperAdmin permission.|
+---------------------------+------------------------------------------------+

**Connection Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Calls not connecting      | Verify the hostname; check that a route uses   |
|                           | the provider; check ``health_status``; run the |
|                           | :ref:`diagnosis <provider-diagnosis-overview>` |
+---------------------------+------------------------------------------------+
| Authentication failures   | VoIPBin does not answer a 401 or 407 challenge.|
|                           | Ask the provider to accept the calls without   |
|                           | SIP digest; check ``tech_headers`` if used     |
+---------------------------+------------------------------------------------+

**Routing Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Wrong number format       | Check tech_prefix and tech_postfix; verify     |
|                           | provider requirements                          |
+---------------------------+------------------------------------------------+
| Provider rejecting calls  | Check account status with provider; verify     |
|                           | number is allowed                              |
+---------------------------+------------------------------------------------+


Related Documentation
---------------------

- :ref:`Route Overview <route-overview>` - Call routing configuration
- :ref:`Trunk Overview <trunk-overview>` - SIP trunking
- :ref:`Call Overview <call-overview>` - Making calls

