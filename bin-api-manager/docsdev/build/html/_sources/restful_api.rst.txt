.. _restful-api:

**********************************************
RESTful API(Application Programming Interface)
**********************************************
The VoIPBin RESTful API offers a robust set of endpoints designed to facilitate seamless Voice over IP (VoIP) communications. By leveraging the OpenAPI specification, the API ensures a standardized, well-documented, and comprehensive interface for developers. This allows for easy integration and interaction with the VoIPBin service, enabling efficient management of VoIP functionalities and services.

API Reference Documentation
============================

For complete API endpoint documentation including request/response schemas, authentication requirements, and interactive examples, see:

* **ReDoc (Recommended)**: https://api.voipbin.net/redoc/index.html
* **Swagger UI**: https://api.voipbin.net/swagger/index.html

Getting Started with the API
=============================

Authentication
--------------
All API requests must be authenticated using either:

* **JWT Token**: Include in ``Authorization: Bearer <token>`` header
* **Access Key**: Include as ``?accesskey=<key>`` query parameter

For details, see :ref:`Authentication <quickstart-authentication>`.

Base URL
--------
All API endpoints are prefixed with::

    https://api.voipbin.net/v1.0/

API Conventions
===============

Request Format
--------------
* POST and PUT requests with a body must use ``Content-Type: application/json``, except file uploads (``POST /storage_files`` and ``POST /service_agents/files``), which use ``multipart/form-data``
* Request bodies must be valid JSON
* URL parameters must be URL-encoded

Response Format
---------------
All API responses return JSON with consistent structure:

Success Response (2xx)::

    {
        "id": "resource-id",
        "field1": "value1",
        ...
    }

List Response::

    {
        "result": [...],
        "next_page_token": "token-for-next-page"   // Pass as ?page_token= to get the next page
    }

.. note:: **AI Implementation Hint**

   List endpoints return paginated results. Pass ``next_page_token`` as the ``page_token`` query parameter to get the next page. The last page that has items also returns a ``next_page_token``, so request the next page until ``result`` is empty.

Error Response (4xx, 5xx):
    See :ref:`Error Response Envelope <error-response-envelope>` below for the canonical error
    envelope shape returned by all ``api.voipbin.net/v1.0/...`` endpoints.

Common HTTP Status Codes
------------------------

.. note:: **AI Implementation Hint**

   When an API call returns an error, parse the JSON response body. ``error.reason`` is the code to branch on, and ``error.message`` is a human-readable description. Use the HTTP status code to determine the error category (4xx = client error, 5xx = server error).

* **200 OK**: Request succeeded. Response body contains the requested resource.
* **201 Created**: Resource created successfully. Only some endpoints return it, such as ``POST /contacts`` and ``POST /speakings``. Most create endpoints return ``200``, so treat any 2xx as success. The response body contains the new resource with its assigned ``id`` (UUID).
* **202 Accepted**: The request was accepted and is processed in the background, for example ``POST /aiaudits``.
* **400 Bad Request**: Invalid request parameters. Check request body JSON syntax, required fields, and value formats (E.164 for phone numbers, UUID for IDs).
    * **Common causes:** Missing required fields, invalid phone number format, malformed UUID, invalid enum value.
    * **Fix:** Validate all required fields and data types before sending the request.
* **401 Unauthorized**: Missing or invalid authentication token.
    * **Cause:** JWT token expired (older than 7 days), malformed token, or missing ``Authorization`` header.
    * **Fix:** Generate a new token via ``POST /auth/login`` or use a valid accesskey.
* **402 Payment Required**: Insufficient account balance for the requested operation.
    * **Cause:** The account has no tokens left to start a call, or its plan does not cover an MMS with media.
    * **Fix:** Check the balance via ``GET /billing_account``. Virtual number calls and calls to extensions work again after the monthly token refill (``tm_next_topup``). PSTN calls, SMS, MMS and email do not use tokens: for them, run VoIPBin on your own server. On a self-hosted installation, the operator changes the plan of the customer (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
* **403 Forbidden**: Insufficient permissions for the requested resource.
    * **Cause:** The resource belongs to a different customer account, or the agent lacks the required permission level.
    * **Fix:** Verify the resource belongs to your account. Check agent permission level (admin vs. manager).
* **404 Not Found**: Resource does not exist or has been deleted.
    * **Cause:** No resource has this UUID, or the resource was deleted. A resource of another customer usually returns ``403``.
    * **Fix:** Verify the UUID was obtained from a recent ``GET`` list call.
* **429 Too Many Requests**: Rate limit or usage limit exceeded.
    * **Fix:** If the response has a ``Retry-After`` header, wait that number of seconds, then retry. See :ref:`Rate Limiting <rate-limiting>` in the common overview for tier details. Without the header, a limit of the endpoint or of your plan was reached, so read ``error.reason``. ``RATE_LIMIT_EXCEEDED`` without the header: retry after a running job ends, or after 1 minute when you re-analyze an activeflow. ``RESOURCE_LIMIT_EXCEEDED``: the plan allows no more agents or trunks, and a retry fails until you delete one.
* **500 Internal Server Error**: Server-side error.
    * **Fix:** Retry ``GET`` requests. Before you repeat a create request, check with a ``GET`` list call that the resource was not already created. If the error persists, contact support with the ``error.request_id``.

For detailed endpoint documentation, parameter descriptions, and response schemas, visit the API reference documentation linked above.

.. _error-response-envelope:

Error Response Envelope
=======================

.. note:: **AI Context**

   Almost every 4xx/5xx response from the VoIPBin API (v1.0 paths under ``api.voipbin.net``) contains a JSON error envelope with a canonical ``status``, a specific ``reason``, a human-readable ``message``, and a ``request_id`` for support correlation. Branch on ``error.reason`` for debugging; ``error.status`` maps 1:1 to the HTTP status code.

Errors emitted by ``https://api.voipbin.net/v1.0/...`` carry the same envelope shape:

.. code:: json

   {
     "error": {
       "status": "PERMISSION_DENIED",
       "reason": "PERMISSION_DENIED",
       "message": "You do not have permission to access this resource.",
       "request_id": "req_01HXYZ..."
     }
   }

Fields
------

* ``status`` (enum string, required): Canonical error status. One of:
  ``INVALID_ARGUMENT``, ``UNAUTHENTICATED``, ``PAYMENT_REQUIRED``, ``PERMISSION_DENIED``, ``NOT_FOUND``, ``ALREADY_EXISTS``, ``FAILED_PRECONDITION``, ``RESOURCE_EXHAUSTED``, ``UNAVAILABLE``, ``INTERNAL``.
* ``reason`` (string, required): Specific VoIPBin reason code, in ``UPPER_SNAKE`` except a few of the provider diagnosis. Open-ended — see :ref:`error-reason-catalog` for the common reasons.
* ``message`` (string, required): Human-readable message for debugging. Do not parse or display this to end users verbatim — use ``reason`` for programmatic branching and craft user-facing text based on ``reason``.
* ``request_id`` (string, required): Request correlation ID. It is also in the ``X-Request-Id`` response header. Include it in support tickets with the request time and the resource ID.
* ``details`` (array of object, optional): Structured error detail. A ``429`` rate limit response carries ``[{"limited_by": "customer"}]`` or ``[{"limited_by": "ip"}]``. Omitted when there is no detail.

Status to HTTP Mapping
----------------------

.. list-table::
   :header-rows: 1
   :widths: 25 15 60

   * - Canonical Status
     - HTTP
     - When
   * - ``INVALID_ARGUMENT``
     - 400
     - Malformed request, invalid field, unparseable id.
   * - ``UNAUTHENTICATED``
     - 401
     - Missing or invalid JWT / access key.
   * - ``PAYMENT_REQUIRED``
     - 402
     - Insufficient balance, suspended billing account.
   * - ``PERMISSION_DENIED``
     - 403
     - Authenticated but not authorized for the resource.
   * - ``NOT_FOUND``
     - 404
     - Resource doesn't exist or was deleted.
   * - ``ALREADY_EXISTS``
     - 409
     - Duplicate create (explicit construction only).
   * - ``FAILED_PRECONDITION``
     - 409
     - Resource in wrong state (default 409 tie-breaker).
   * - ``RESOURCE_EXHAUSTED``
     - 429
     - Rate limit or quota exceeded.
   * - ``UNAVAILABLE``
     - 503
     - A backend service did not answer in time, or a service or provider that the request needs is unavailable or not configured.
   * - ``INTERNAL``
     - 500
     - Unclassified failure, panic recovery.

Self-Correcting Error Handling
------------------------------

Use the ``reason`` field to branch. See :ref:`error-reason-catalog` for per-reason cause + fix pairs.

.. note:: **AI Implementation Hint**

   When handling a VoIPBin API response, check the HTTP status code first for branching on the canonical class (4xx vs 5xx), then inspect ``error.reason`` for the specific cause. Include ``error.request_id``, the request time and the resource ID in any support escalation.

