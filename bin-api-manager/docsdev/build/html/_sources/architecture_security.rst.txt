.. _architecture-security:

Security Architecture
=====================

.. note:: **AI Context**

   This page describes VoIPBin's security architecture: the security layers (edge, API gateway, internal services, data), JWT and Access Key authentication, RBAC authorization model, transport security (HTTPS, SIP over TLS, DTLS-SRTP), service credentials, input validation, rate limiting, request tracking, and data deletion. Relevant when an AI agent needs to understand authentication flows, permission models, or security controls.

VoIPBin applies security controls at each layer, from API authentication to data access. This section details the security architecture, authentication flows, and protection mechanisms.

Security Overview
-----------------

.. code::

    Security Layers:

    +------------------------------------------------------------------+
    |                      External Clients                            |
    +------------------------------------------------------------------+
                                |
                                v
    +------------------------------------------------------------------+
    | Layer 1: Edge Security                                           |
    |  o HTTPS (TLS) for the API                                       |
    +------------------------------------------------------------------+
                                |
                                v
    +------------------------------------------------------------------+
    | Layer 2: API Gateway (bin-api-manager)                           |
    |  o JWT/AccessKey authentication                                  |
    |  o Authorization checks                                          |
    |  o Rate limiting                                                 |
    |  o Input validation                                              |
    +------------------------------------------------------------------+
                                |
                                v
    +------------------------------------------------------------------+
    | Layer 3: Internal Services                                       |
    |  o Requests arrive through the message queue                     |
    |  o Service-to-service trust                                      |
    |  o No public REST API                                            |
    +------------------------------------------------------------------+
                                |
                                v
    +------------------------------------------------------------------+
    | Layer 4: Data Layer                                              |
    |  o Passwords and access keys stored as hashes                    |
    |  o Deleted resources left out of lists                           |
    +------------------------------------------------------------------+

Authentication Architecture
---------------------------

VoIPBin supports two authentication methods: JWT tokens and Access Keys.

**Authentication Flow:**

.. code::

    JWT Authentication Flow:

    Client                  API Gateway              Auth Service
       |                        |                         |
       | POST /auth/login       |                         |
       | (username, password)   |                         |
       +----------------------->|                         |
       |                        |                         |
       |                        | Validate Credentials    |
       |                        +------------------------>|
       |                        |                         |
       |                        |<------------------------+
       |                        | User Valid + Permissions|
       |                        |                         |
       |                        | Generate JWT Token      |
       |                        | (HS256 signed)          |
       |                        |                         |
       |<-----------------------+                         |
       | { "token": "eyJ..." }  |                         |
       |                        |                         |
       |                        |                         |
       | GET /v1.0/calls        |                         |
       | Authorization: Bearer eyJ...                     |
       +----------------------->|                         |
       |                        |                         |
       |                        | Validate JWT:           |
       |                        | 1. Verify signature     |
       |                        | 2. Check expiration     |
       |                        | 3. Extract claims       |
       |                        |                         |
       |                        | Route to call-manager   |
       |                        | (with customer_id)      |
       |                        |                         |
       |<-----------------------+                         |
       | { result: [...] }      |                         |
       |                        |                         |

**JWT Token Structure:**

.. code::

    JWT Token Claims:

    Header:
    {
      "alg": "HS256",
      "typ": "JWT"
    }

    Payload (login token):
    {
      "type": "agent",               // Token type
      "agent": {                     // Agent who logged in
        "id": "uuid",                // Agent UUID
        "customer_id": "uuid",       // Customer UUID
        "permission": 32,            // Permission bitmask (32: customer admin)
        ...
      },
      "expire": "2026-01-27T12:00:00.000000Z"   // Expires (7 days)
    }

    Signature:
    HMACSHA256(
      base64UrlEncode(header) + "." +
      base64UrlEncode(payload),
      secret
    )

.. note:: **AI Implementation Hint**

   For server-to-server integrations, use an access key (``?accesskey=<your-accesskey>``) instead of a JWT. You set the lifetime of an access key when you create it, while a JWT expires after 7 days, so access keys are better suited for automation. Create an access key via ``POST https://api.voipbin.net/v1.0/accesskeys``. For interactive user sessions (web/mobile apps), use a JWT from ``POST https://api.voipbin.net/auth/login``.

**Access Key Authentication:**

.. code::

    Access Key Flow:

    Client                  API Gateway
       |                        |
       | GET /v1.0/calls        |
       |   ?accesskey=vb_...    |
       +----------------------->|
       |                        |
       |                        | Lookup Access Key:
       |                        | 1. Find in database
       |                        | 2. Verify not expired
       |                        | 3. Get customer_id
       |                        | 4. Apply customer admin permission
       |                        |
       |                        | Route to call-manager
       |                        | (with customer_id)
       |                        |
       |<-----------------------+
       | { result: [...] }      |
       |                        |

**Access Key Structure:**

.. code::

    Access Key:
    +------------------------------------------+
    | Format:  vb_<32 random characters>       |
    | Example: vb_a1b2c3d4... (35 characters)  |
    +------------------------------------------+

    Database Record:
    +------------------------------------------+
    | id:           UUID                       |
    | customer_id:  UUID                       |
    | name:         Name                       |
    | detail:       Description                |
    | token_hash:   SHA256 hash of key         |
    | token_prefix: First 11 characters        |
    | tm_expire:    Expiration timestamp       |
    | tm_create:    Creation timestamp         |
    | tm_update:    Last update timestamp      |
    | tm_delete:    Deletion timestamp         |
    +------------------------------------------+

Authorization Model
-------------------

VoIPBin uses role-based access control (RBAC):

**Permission Hierarchy:**

.. code::

    Permission Structure:

    Customer Level:
    +------------------------------------------+
    | customer_admin                           |
    |  o Full access to all customer resources|
    |  o Can manage agents and access keys    |
    |  o Can view billing                     |
    +------------------------------------------+

    Manager Level:
    +------------------------------------------+
    | customer_manager                         |
    |  o Most customer operations             |
    |  o Cannot access billing                |
    |  o Cannot delete customer               |
    +------------------------------------------+

    Agent Level:
    +------------------------------------------+
    | customer_agent                           |
    |  o Uses the /service_agents/* endpoints  |
    |  o Can handle own calls and chats        |
    |  o Can use the contacts of the customer  |
    +------------------------------------------+

**Authorization Check Flow:**

.. code::

    Authorization in API Gateway:

    Request Arrives
         |
         v
    +------------------+
    | Read Credentials |
    | (JWT/access key) |
    +--------+---------+
             |
             v
    +------------------+
    | Validate Token   |
    | Extract Claims   |
    +--------+---------+
             |
             v
    +------------------+
    | Get Resource     |
    | from Backend     |
    +--------+---------+
             |
             v
    +------------------+
    | Check Permission:|
    | resource.customer_id
    | == token.customer_id?
    +--------+---------+
             |
        +----+----+
        |         |
        v         v
     Allowed   Forbidden
     (200 OK)  (403)

**CRITICAL: Auth at Gateway Only**

.. code::

    Authentication Boundary:

    External                 API Gateway            Internal Services
       |                         |                        |
       |  With Auth Token        |                        |
       +------------------------>|                        |
       |                         | Validate               |
       |                         | Token                  |
       |                         |                        |
       |                         | RPC (no token)         |
       |                         +----------------------->|
       |                         |                        |
       |                         | Internal services      |
       |                         | TRUST API Gateway      |
       |                         |                        |
       |                         |<-----------------------+
       |                         | Response               |
       |<------------------------+                        |
       |                         |                        |

    IMPORTANT:
    +------------------------------------------------+
    | o JWT validation happens ONLY in api-manager   |
    | o Internal services DO NOT validate tokens     |
    | o Internal services TRUST customer_id from RPC |
    | o This simplifies internal service logic       |
    +------------------------------------------------+

Transport Security
------------------

VoIPBin supports these encrypted transports:

**API and Webhooks:**

.. code::

    TLS Usage:

    REST API and WebSocket (api.voipbin.net):
    +------------------------------------------+
    | REST API:     HTTPS                      |
    | WebSocket:    WSS                        |
    +------------------------------------------+

    Outbound Connections to Your Servers:
    +------------------------------------------+
    | HTTPS webhook:       TLS 1.2 or later    |
    | WSS media stream:    TLS 1.2 or later    |
    +------------------------------------------+

**Voice:**

.. code::

    Voice Encryption:

    WebRTC Calls:
    +------------------------------------------+
    | Signaling:    SIP over WSS               |
    | Media:        SRTP (DTLS-SRTP)           |
    +------------------------------------------+

    SIP TLS Calls:
    +------------------------------------------+
    | Signaling:    SIP over TLS               |
    +------------------------------------------+

Secrets Management
------------------

Services read their credentials from environment variables or command-line flags at startup.

**Customer Credentials:**

.. code::

    Stored Credentials:
    +------------------------------------------+
    | Agent password:  bcrypt hash             |
    | Access key:      SHA-256 hash            |
    +------------------------------------------+

**Base64 Encoding:**

.. code::

    CLI Flag Pattern:

    Some services accept base64-encoded secrets via CLI:
    +------------------------------------------+
    | --ssl_cert_base64=<base64-cert>          |
    | --ssl_privkey_base64=<base64-key>        |
    +------------------------------------------+

    Why Base64:
    +------------------------------------------+
    | o Allows passing binary data via env vars|
    | o Avoids special character issues        |
    | o Decoded at runtime in application      |
    +------------------------------------------+

Network Security
----------------

Client API requests enter through the API gateway:

.. code::

    Request Path:

    Client                 API Gateway             Internal Services
       |                        |                         |
       | HTTPS / WSS            |                         |
       +----------------------->|                         |
       |                        | Authenticate            |
       |                        | Authorize               |
       |                        |                         |
       |                        | RPC (message queue)     |
       |                        +------------------------>|
       |                        |                         |

* **Single API Entry Point**: Clients call only the API gateway
* **Internal Services**: They receive requests from the message queue, not from clients

Input Validation
----------------

All inputs validated at API boundary:

**Validation Layers:**

.. code::

    Input Validation Stack:

    1. Request Parsing (generated from the OpenAPI schema):
    +------------------------------------------+
    | - Body is valid JSON                     |
    | - Field types correct (string, int, etc) |
    | - Required query parameters present      |
    +------------------------------------------+

    2. Business Logic Validation:
    +------------------------------------------+
    | - Phone number format (+E.164)           |
    | - UUID format                            |
    | - Resource exists                        |
    | - Sufficient balance                     |
    +------------------------------------------+

    3. SQL Injection Prevention:
    +------------------------------------------+
    | - Parameterized queries only             |
    | - No string concatenation for SQL        |
    | - ORM with escaping (Squirrel)           |
    +------------------------------------------+

**Parameterized Query Example:**

.. code::

    Safe Query Pattern:

    // CORRECT - Parameterized
    query := sq.Select("*").
        From("calls").
        Where(sq.Eq{"customer_id": customerID}).
        Where(sq.Eq{"id": callID})

    // Generated SQL:
    // SELECT * FROM calls
    // WHERE customer_id = ? AND id = ?
    // Parameters: [customerID, callID]

    // WRONG - String concatenation (NEVER DO THIS)
    // query := "SELECT * FROM calls WHERE id = '" + callID + "'"

Rate Limiting
-------------

Protect against abuse with two independent layers: a per-client-IP layer (in-memory, per server instance) and a per-customer layer (Redis-backed, global across all server instances).

**Rate Limit Configuration (as implemented):**

.. code::

    Rate Limiting Strategy:

    Per-client-IP limits (in-memory token bucket, per server instance):
    +------------------+-------------------------------------+-------------+
    | Tier             | Routes                              | Limit       |
    +------------------+-------------------------------------+-------------+
    | auth_public      | Unauthenticated /auth/*             | 10 req/s,   |
    |                  | (login, signup, password reset,     | burst 20    |
    |                  | email-verify, boot)                 |             |
    +------------------+-------------------------------------+-------------+
    | auth_protected   | /auth/unregister, /auth/delegate,   | 10 req/s,   |
    |                  | /auth/boot/refresh                  | burst 20    |
    +------------------+-------------------------------------+-------------+
    | v1               | Full authenticated v1.0 API         | 200 req/s,  |
    |                  | surface                             | burst 400   |
    +------------------+-------------------------------------+-------------+

    Per-customer limits (Redis-backed GCRA, global across all server
    instances -- applies only to the authenticated v1.0 API surface,
    keyed by customer_id after authentication):
    +------------------------+-------------------------------------+-------------+
    | Tier                   | Applies to                          | Limit       |
    +------------------------+-------------------------------------+-------------+
    | v1_customer            | Agent and accesskey identities      | 17 req/s,   |
    |                        | (shared bucket per customer_id)     | burst 33    |
    +------------------------+-------------------------------------+-------------+
    | v1_customer_direct     | Direct (resource-scoped) identities | 50 req/s,   |
    |                        |                                      | burst 100   |
    +------------------------+-------------------------------------+-------------+
    | v1_customer_delegate   | Delegate (superadmin-issued)        | 8 req/s,    |
    |                        | identities                          | burst 16    |
    +------------------------+-------------------------------------+-------------+

    Response on Limit:
    +------------------------------------------+
    | Status: 429 Too Many Requests            |
    | Header: Retry-After: <seconds>           |
    | Body: canonical error envelope with      |
    |   status=RESOURCE_EXHAUSTED              |
    |   reason=RATE_LIMIT_EXCEEDED             |
    |   details[0].limited_by = "ip" |         |
    |     "customer"                           |
    | (see restful_api_errors.rst)             |
    +------------------------------------------+

.. note::

   The per-IP tiers are per-server-instance limits, not a hard global ceiling -- a client's effective per-IP limit can scale with backend replica count. The per-customer tiers, in contrast, are enforced against shared Redis state and therefore hold as a true global ceiling regardless of how many server instances are running. Agent and accesskey identities for the same customer intentionally share one bucket (``v1_customer``) so a customer cannot double their effective quota by using both credentials at once; direct and delegate identities use their own independent buckets because they represent different trust levels and traffic profiles, not because of a uniform per-customer cap. The per-customer layer applies only to the authenticated ``v1.0`` API surface (not ``/auth/unregister`` or ``/auth/delegate``) and fails open on Redis errors or timeouts -- it is an abuse-protection safety valve, not a billing or entitlement enforcement mechanism.

Audit Logging
-------------

Use request IDs and timeline events to trace what happened:

* **Request ID**: Every API response carries an ``X-Request-Id`` header. Include this ID when you report a problem.
* **Timeline Events**: ``GET https://api.voipbin.net/v1.0/timelines/{resource_type}/{resource_id}/events`` returns the events of a resource. ``resource_type`` is ``calls``, ``conferences``, ``flows`` or ``activeflows``. See :ref:`Timeline Overview <timeline-overview>`.

Data Protection
---------------

Protecting sensitive data:

**Data Classification:**

.. code::

    Data Sensitivity Levels:

    Public:
    +------------------------------------------+
    | o API documentation                      |
    | o Service status                         |
    +------------------------------------------+

    Internal:
    +------------------------------------------+
    | o Call metadata (IDs, timestamps)        |
    | o Flow definitions                       |
    | o Configuration                          |
    +------------------------------------------+

    Confidential:
    +------------------------------------------+
    | o Customer PII (names, emails)           |
    | o Phone numbers                          |
    | o Call recordings                        |
    | o Chat transcripts                       |
    +------------------------------------------+

    Restricted:
    +------------------------------------------+
    | o Passwords (hashed, never stored plain) |
    | o API keys                               |
    | o JWT signing keys                       |
    | o Database credentials                   |
    +------------------------------------------+

**Data Deletion:**

.. code::

    Soft Delete (most resources):
    +------------------------------------------+
    | tm_delete set to deletion time           |
    | List endpoints leave the record out      |
    +------------------------------------------+

    Call Recordings:
    +------------------------------------------+
    | No automatic expiry                      |
    | DELETE /recordings/{id} deletes the      |
    | recording and its files                  |
    +------------------------------------------+

Security Best Practices
-----------------------

Follow these practices in your integration:

**Credentials:**

* Store the access key when you create it. The full key is returned only once.
* Set ``expire`` to the shortest lifetime that fits your use, and replace the key before ``tm_expire``.
* Delete a key that you no longer use with ``DELETE https://api.voipbin.net/v1.0/accesskeys/{id}``.
* Give each agent only the permission that the agent needs.

**Webhooks:**

* Use an ``https://`` URL for ``webhook_uri``.
* Verify the ``X-VoIPBIN-Signature`` header before you process an event.

