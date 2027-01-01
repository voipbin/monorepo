.. _common-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low -- These are shared data structures and conventions used across all VoIPBin APIs. No API calls are specific to this section.
   * **Cost:** Free. Common structures are reference documentation only; no operations are performed.
   * **Async:** N/A. This section documents conventions, not API endpoints.

This section covers common data structures, patterns, and concepts used throughout the VoIPBin API. Understanding these foundational elements will help you work more effectively with all VoIPBin resources.

.. note:: **AI Implementation Hint**

   All timestamps in VoIPBin API responses use the RFC 3339 format in UTC. A ``tm_delete`` that is ``null`` or left out of the response means the resource has **not** been deleted. For the next page of a list, send the ``next_page_token`` of the response as the ``page_token`` query parameter.

Common Data Structures
----------------------

Address Structure
+++++++++++++++++
The Address structure is used throughout VoIPBin to represent communication endpoints, including phone numbers, SIP addresses, and extension numbers. See the detailed structure documentation at :ref:`here <common-struct-address-address>`.

Timestamp Format
++++++++++++++++
All timestamps in VoIPBin API responses follow the RFC 3339 format in UTC timezone.

Example: ``2022-05-01T15:10:38.78551Z``

UUID Format
+++++++++++
VoIPBin uses UUIDs (Universally Unique Identifiers) to identify resources. All resource IDs follow the standard UUID v4 format.

Example: ``d9d32881-12fd-4b19-a6b2-6d5b6b6acf76``

Empty UUID
++++++++++
The empty UUID ``00000000-0000-0000-0000-000000000000`` is used to represent null or unset references.

Common Patterns
---------------

Pagination
++++++++++
List endpoints support pagination using the ``next_page_token`` parameter. When a response includes a ``next_page_token`` field, pass this value in your next request to retrieve the next page of results.

**Response format:**

.. code::

    {
        "result": [
            { ... },
            { ... }
        ],
        "next_page_token": "2022-06-17T06:06:14.948432Z"
    }

**Fetching the next page:**

.. code::

    GET https://api.voipbin.net/v1.0/calls?page_token=2022-06-17T06%3A06%3A14.948432Z

The last page that has items also returns a ``next_page_token``. Request the next page until ``result`` is empty, which is also when ``next_page_token`` is empty. Use ``page_size`` to set the number of items per page (100 or less on most endpoints).

Filtering and Searching
++++++++++++++++++++++++
Most list endpoints accept only ``page_size`` and ``page_token``, and return the resources of your own customer account. Some endpoints have filters of their own, such as ``status`` on ``GET /contact_cases`` or ``reference_id`` on ``GET /transcribes``. There is no filter by creation time.

Check the specific endpoint documentation for available filter options.

Soft Deletion
+++++++++++++
VoIPBin uses soft deletion for most resources. Deleted resources have their ``tm_delete`` timestamp set to the deletion time. In non-deleted resources, ``tm_delete`` is ``null`` or left out of the response.

**Non-deleted resource:**

.. code::

    "tm_delete": null

**Deleted resource:**

.. code::

    "tm_delete": "2024-03-15T10:30:00Z"

HTTP Status Codes
-----------------

VoIPBin API uses standard HTTP status codes to indicate success or failure.

Success Codes
+++++++++++++

.. list-table::
   :header-rows: 1

   * - Code
     - Description
   * - 200 OK
     - Request succeeded. Response contains requested data.
   * - 201 Created
     - Resource created. Only some endpoints use it, such as ``POST /contacts`` and ``POST /speakings``. Most create requests return ``200``.
   * - 202 Accepted
     - Request accepted, and the work continues after the response (e.g., ``POST /aiaudits``).

Client Error Codes
++++++++++++++++++

.. list-table::
   :header-rows: 1

   * - Code
     - Description
   * - 400 Bad Request
     - Invalid request format or parameters.
   * - 401 Unauthorized
     - Missing or invalid authentication token.
   * - 402 Payment Required
     - The account balance is not enough for the request.
   * - 403 Forbidden
     - Valid token but insufficient permissions, a resource of another customer, or an account that is frozen or expired.
   * - 404 Not Found
     - Resource does not exist.
   * - 409 Conflict
     - Resource state conflict (e.g., duplicate creation).
   * - 422 Unprocessable Entity
     - Used only by ``POST /auth/delegate``. Other endpoints return ``400`` for invalid values.
   * - 429 Too Many Requests
     - Rate limit or usage limit exceeded. Wait for the ``Retry-After`` time if the header is present, otherwise read ``error.reason``.

Server Error Codes
++++++++++++++++++

.. list-table::
   :header-rows: 1

   * - Code
     - Description
   * - 500 Internal Server Error
     - Unexpected server error.
   * - 503 Service Unavailable
     - A service that the request needs did not answer in time, is unavailable, or is not configured. A create request may still have been applied: check with ``GET`` before you send it again.

Error Responses
---------------

All 4xx and 5xx responses of the ``/v1.0`` API share a single canonical
envelope shape. Many errors of the ``/auth`` endpoints have an empty body
(see :ref:`Auth <auth-overview>`). See
:ref:`error-response-envelope` in the RESTful API page for the field
definitions, status-to-HTTP mapping, and AI implementation hints.

The reason-code catalog grouped by originating manager is at
:doc:`restful_api_errors`.

Request/Response Formats
------------------------

API requests and responses use JSON format. The exceptions are file uploads (``POST /storage_files`` and ``POST /service_agents/files``), which use ``multipart/form-data``, and file downloads (e.g., ``GET /recordingfiles/{id}``), which redirect to the file.

**Request headers:**

.. code::

    Content-Type: application/json
    Authorization: Bearer <YOUR_ACCESS_TOKEN>

.. note:: **AI Implementation Hint**

   Besides the ``Authorization: Bearer <token>`` header, VoIPBin also accepts the token as a ``token`` query parameter (e.g., ``?token=<token>``, used throughout this documentation for ``curl`` examples and required for the WebSocket endpoint since it cannot send custom headers) or as a ``token`` cookie. An access key is not a token: send it as the ``accesskey`` query parameter (``?accesskey=<accesskey>``), not in the ``Authorization`` header.

**Single resource response:**

.. code::

    {
        "id": "d9d32881-12fd-4b19-a6b2-6d5b6b6acf76",
        "name": "Example Resource",
        "status": "active",
        "tm_create": "2022-05-01T15:10:38.78551Z",
        "tm_update": "2022-05-01T15:10:38.78551Z",
        "tm_delete": null
    }

**List response:**

.. code::

    {
        "result": [
            { ... },
            { ... }
        ],
        "next_page_token": "..."
    }

.. _rate-limiting:

Rate Limiting
-------------

VoIPBin applies two independent layers of rate limiting to API requests:

* A **per-client-IP** limit (in-memory, per server instance), enforced in three tiers:

  * Unauthenticated ``/auth/*`` endpoints (signup, login/boot, password reset, etc. — see :ref:`Auth <auth-main>` for the full list): up to approximately 10 requests/second, burst of 20.
  * Authenticated account-management endpoints (``/auth/unregister``, ``/auth/delegate``, ``/auth/boot/refresh``): up to approximately 10 requests/second, burst of 20.
  * The rest of the authenticated ``/v1.0/*`` API surface (calls, messages, and the rest of the platform API): up to approximately 200 requests/second, burst of 400.

* A **per-customer** global quota (Redis-backed, shared state across all server instances — not just an order-of-magnitude guide but an actual hard ceiling), enforced only on the authenticated ``/v1.0/*`` surface after your credentials are validated:

  * Agent and accesskey credentials for the same customer share one bucket: approximately 16.7 requests/second, burst of 33.
  * Direct (resource-scoped) tokens: approximately 50 requests/second, burst of 100.
  * Delegate tokens: approximately 8.3 requests/second, burst of 16.

The per-IP figures are per-server-instance, not an exact guaranteed ceiling — the effective limit for a given client can vary with backend scaling, so treat them as an order-of-magnitude guide. The per-customer figures, by contrast, are enforced against shared state and hold as a true global ceiling for your account regardless of which server instance handles the request. When either limit is exceeded, the API returns a ``429 Too Many Requests`` response using the same canonical error envelope described in :ref:`error-response-envelope`, with reason code ``RATE_LIMIT_EXCEEDED``, a ``Retry-After`` header (seconds to wait before retrying), and ``error.details[0].limited_by`` set to ``"ip"`` or ``"customer"`` depending on which layer rejected the request.

.. code::

    {
        "error": {
            "status": "RESOURCE_EXHAUSTED",
            "reason": "RATE_LIMIT_EXCEEDED",
            "message": "Too many requests. Please try again later.",
            "request_id": "req_ABCDEFGHIJKLMNOPQRSTUVWXYZ",
            "details": [
                { "limited_by": "customer" }
            ]
        }
    }

.. note:: **AI Implementation Hint**

   When one of these two limits rejects a request, the response includes a ``Retry-After: <seconds>`` header. Prefer waiting the exact number of seconds it specifies over blind exponential backoff. A ``429`` without this header comes from a limit of the endpoint or of your plan, such as the number of agents, trunks or running analyses. Read ``error.reason`` and see :ref:`error-reason-catalog`: some of these limits clear when a running job ends or after a time window, others only when you delete a resource.

**Handling rate limits:**

1. Detect the ``429`` status code and ``RATE_LIMIT_EXCEEDED`` reason
2. If the ``Retry-After`` header is present, wait that many seconds before retrying. Without it, the limit belongs to the endpoint: see ``RATE_LIMIT_EXCEEDED`` in :ref:`error-reason-catalog`
3. If ``error.details`` is present, inspect ``error.details[0].limited_by`` to distinguish an IP-level limit from a customer-level (account-wide) limit
4. Cache responses when possible to reduce API calls
