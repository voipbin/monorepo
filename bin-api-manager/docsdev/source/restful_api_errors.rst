.. _error-reason-catalog:

Error Reason Codes
==================

.. note:: **AI Context**

   Every 4xx/5xx response from the VoIPBin API contains an ``error.reason`` field in ``UPPER_SNAKE`` that identifies the specific cause. This page catalogues all published reasons. Clients should branch on ``reason`` for self-healing behavior. ``status`` maps 1:1 to HTTP (see :doc:`restful_api`).

   The error envelope contains ``status`` / ``reason`` / ``message`` / ``request_id`` (and an optional ``details`` array). Reason codes are append-only once published — adding a new reason does not require a schema version bump; removing or renaming one does and triggers a deprecation window.

   Reasons are organized below into two groups:

   * **Generic / Cross-cutting Reasons** apply across every endpoint regardless of resource (authentication, authorization, validation, transport, billing pre-checks, generic state errors, generic not-found).
   * **Resource-Prefixed Reasons** carry an explicit resource prefix (``CALL_*``, ``FLOW_*``, ``RECORDING_*``, …) and only fire on endpoints that operate on that resource.

Generic / Cross-cutting Reasons
-------------------------------

These reasons are not tied to a specific resource and may be returned by any endpoint. They cover authentication, authorization, validation, transport-layer failures, and generic fallback reasons (``RESOURCE_NOT_FOUND``, ``STATE_INVALID``, ``INSUFFICIENT_BALANCE``, ``SERVICE_UNAVAILABLE``) that surface when the underlying condition does not carry a more specific resource-prefixed reason. Treat this group as the baseline catch-all for client error handling.

.. list-table::
   :header-rows: 1
   :widths: 30 10 60

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``AUTHENTICATION_REQUIRED``
     - 401
     - No token or access key was supplied. Send a valid JWT in the ``Authorization: Bearer ...`` header, or a valid access key in the ``accesskey`` query parameter. Most ``/service_agents`` endpoints also return this reason for an access key; use the token of a signed-in agent there.
   * - ``INVALID_CREDENTIALS``
     - 401
     - The supplied token or access key is invalid or expired. Refresh the token via ``POST https://api.voipbin.net/auth/login`` and retry.
   * - ``ACCOUNT_DELETED``
     - 403
     - The customer account has already been deleted. This is unrecoverable; the credentials used to authenticate can no longer be used. Contact support if this is unexpected. Also returned by ``POST /auth/login``.
   * - ``ACCOUNT_EXPIRED``
     - 403
     - The customer account expired because its email address was never verified. Call ``error.details[0].recovery_endpoint`` (``POST /auth/email-verify-resend``) to request a new verification email (possible for at least 30 days after the account expired, after which the account is deleted); if that is refused, contact support. Also returned by ``POST /auth/login`` for the same account, so a client can handle both identically.
   * - ``ACCOUNT_FROZEN``
     - 403
     - The customer account is frozen (typically because unregister was scheduled). Inspect ``error.details[0].recovery_endpoint`` and call it to restore the account, or wait past ``deletion_effective_at``.
   * - ``PERMISSION_DENIED``
     - 403
     - The authenticated user does not have permission for this resource.
   * - ``DIRECT_ACCESS_NOT_SUPPORTED``
     - 403
     - The endpoint does not accept a direct token (issued by ``POST /auth/boot``). Use a JWT from ``POST /auth/login``, or an access key if the endpoint accepts one. Creating or deleting a case note under ``/service_agents`` also returns this reason for an access key.
   * - ``RATE_LIMIT_EXCEEDED``
     - 429
     - Client exceeded the rate limit for this endpoint. The response carries a ``Retry-After: <seconds>`` header and ``error.details[0].limited_by`` is either ``"ip"`` (per-client-IP tier) or ``"customer"`` (per-customer tier, authenticated ``v1.0`` routes only). Back off for at least ``Retry-After`` seconds and retry.
   * - ``RESOURCE_NOT_FOUND``
     - 404
     - The requested resource does not exist or does not belong to the authenticated customer. Verify the UUID was obtained from a recent ``GET`` list call. Returned when the upstream condition does not carry a more specific resource-prefixed not-found reason.
   * - ``ROUTE_NOT_FOUND``
     - 404
     - The requested HTTP endpoint does not exist (wrong path or typo). Verify the URL against the API reference; check API version prefix (``/v1.0/``) and resource name.
   * - ``INVALID_ARGUMENT``
     - 400
     - The request body or a path/query parameter failed handler-level validation (e.g. a manually-parsed UUID typed as ``string`` in the OpenAPI spec). Inspect ``error.message`` for details. Distinct from ``INVALID_REQUEST_PARAMETER``/``MISSING_REQUEST_PARAMETER`` below, which fire earlier, at the wrapper/binding stage, for parameters typed with a specific OpenAPI format (e.g. ``uuid``).
   * - ``INVALID_JSON_BODY``
     - 400
     - The request body is not valid JSON. Ensure ``Content-Type`` is ``application/json`` and the payload parses as a JSON object or array.
   * - ``INVALID_ID``
     - 400
     - A path or body parameter is not a valid UUID. Verify the ID was obtained from a recent ``GET`` list call and has the form ``a1b2c3d4-e5f6-7890-abcd-ef1234567890``.
   * - ``INVALID_REQUEST_PARAMETER``
     - 400
     - A path or query parameter typed with a specific OpenAPI format (e.g. ``uuid``, integer) was present but its value failed to parse, caught at the wrapper/binding stage before any handler code ran. Inspect ``error.message`` for the offending parameter name.
   * - ``MISSING_REQUEST_PARAMETER``
     - 400
     - A required path or query parameter was absent entirely, caught at the same wrapper/binding stage as ``INVALID_REQUEST_PARAMETER``. **Fix:** Add the parameter named in ``error.message``.
   * - ``STATE_INVALID``
     - 409
     - The target resource is in a state that does not allow the requested operation. Check the current state via the resource's ``GET`` endpoint and retry only when the state matches the operation's prerequisite. Returned when the upstream condition does not carry a more specific resource-prefixed state reason.
   * - ``INSUFFICIENT_BALANCE``
     - 402
     - The balance of the customer is not enough for the operation. Returned when a call is created (for example ``POST /calls``), and for an MMS with media (for example ``POST /messages``). **Fix:** Check the balance via ``GET /billing_account``. Virtual number calls and calls to extensions work again after the monthly token refill (``tm_next_topup``). PSTN calls, SMS, MMS and email do not use tokens: for them, run VoIPBin on your own server. On a self-hosted installation, the operator changes the plan of the customer (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
   * - ``REQUEST_TIMEOUT``
     - 503
     - Upstream manager did not respond within the deadline. Retry with the same idempotency key after a short delay.
   * - ``REQUEST_CANCELED``
     - 503
     - The request was canceled before completion (typically the client disconnected). Usually safe to ignore; the server did not finish processing.
   * - ``SERVICE_UNAVAILABLE``
     - 503
     - An upstream manager service is temporarily unavailable. Retry the request with the same idempotency key after a short delay (exponential backoff).
   * - ``INTERNAL``
     - 500
     - Unexpected server error. Include ``error.request_id`` when opening a support ticket.

Resource-Prefixed Reasons
-------------------------

These reasons carry an explicit resource prefix in the reason code (e.g., ``CALL_NOT_FOUND``, ``FLOW_STATE_INVALID``) and only surface on endpoints that operate on that resource. Branch on the reason code's prefix to scope your client-side error handling to the right resource.

Call Reasons
^^^^^^^^^^^^

Reasons fired by call endpoints (``/calls``, ``/calls/{id}*``, ``/groupcalls``, ``/service_agents/calls*``).

.. list-table::
   :header-rows: 1
   :widths: 30 10 60

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``CALL_NOT_FOUND``
     - 404
     - Call ID does not exist or belongs to another customer. Verify the ID was obtained from a recent ``GET /calls`` list call.
   * - ``CALL_ALREADY_HANGUP``
     - 409
     - Operation invalid because the call has already ended. Check current status via ``GET /calls/{id}`` before retrying.
   * - ``CALL_STATE_INVALID``
     - 409
     - Operation invalid for the current call state (e.g., transfer from a call that is not yet progressing). Check ``status`` via ``GET /calls/{id}`` and retry when the state matches the operation's prerequisite.
   * - ``EXTENSION_NOT_REGISTERED``
     - 409
     - The destination extension has no registered SIP phone and cannot ring by push (its agent has no push device, or is already ringing by push for another call), so the call cannot be placed. Register a phone for the extension, or the push device of the agent, and retry. Returned by ``POST /calls`` when every destination fails and at least one of them failed this way, and by ``POST /groupcalls`` for a single ``extension`` destination with ``ringall``.
   * - ``DESTINATION_NOT_WHITELISTED``
     - 403
     - The destination country is not allowed for outbound calls of the customer: it is not in ``destination_whitelist``, the whitelist is empty, the customer has no OutboundConfig, or the country of the number could not be determined. Returned by ``POST /calls`` for ``tel`` destinations, and by ``POST /messages`` for every destination of an SMS or MMS (the whole request is refused when one destination is not allowed). **Fix:** Check the number and add the country code via ``PUT /outbound_config`` (see the OutboundConfig overview).
   * - ``IDENTITY_VERIFICATION_REQUIRED``
     - 403
     - Customer identity verification is required. Returned by ``POST /calls`` for ``tel`` destinations when the customer's ``identity_verification_status`` is not ``verified``, in addition to ``POST /numbers`` (see Number Reasons).
   * - ``CUSTOMER_NOT_ACTIVE``
     - 403
     - The customer account is not active, so the outgoing call is refused.
   * - ``INSUFFICIENT_BALANCE``
     - 402
     - The balance of the customer is not enough for the call. Returned by ``POST /calls`` (see the Generic Reasons table).
   * - ``NO_ROUTE_AVAILABLE``
     - 409
     - No provider route exists for the destination country, neither for the customer nor as a system default. **Fix:** Create a provider and a route for the country. Returned by ``POST /calls`` when every destination fails and at least one of them failed this way.
   * - ``SOURCE_NOT_OWNED``
     - 403
     - The ``source`` is not an active normal number of the customer and no default outgoing source number can replace it. Returned by ``POST /calls`` with HTTP 403 (``POST /messages`` also uses this name with 403, the contact case send uses it with 400).
   * - ``SOURCE_REQUIRED``
     - 400
     - No ``source`` was given and the customer has no ``default_outgoing_source_number_id``. **Fix:** Pass a ``source`` or set the default source number in the OutboundConfig.
   * - ``DEFAULT_SOURCE_INVALID``
     - 409
     - The ``default_outgoing_source_number_id`` of the OutboundConfig is not an active normal number of the customer. **Fix:** Update the OutboundConfig.
   * - ``SOURCE_LOOKUP_FAILED``
     - 500
     - The number lookup of the source check failed. Retry later.
   * - ``OUTBOUND_CONFIG_UNAVAILABLE``
     - 503
     - The OutboundConfig of the customer could not be read, so the call is refused. Retry after a short delay.
   * - ``BILLING_UNAVAILABLE``
     - 503
     - The balance of the customer could not be checked, so the call is refused. Retry after a short delay.
   * - ``GROUPCALL_NOT_FOUND``
     - 404
     - Groupcall ID does not exist or belongs to another customer. Verify via ``GET /groupcalls``.

Recording Reasons
^^^^^^^^^^^^^^^^^

Reasons fired by recording endpoints (``/recordings``, ``/calls/{id}/recording-*``).

.. list-table::
   :header-rows: 1
   :widths: 30 10 60

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``RECORDING_NOT_FOUND``
     - 404
     - Recording ID does not exist or belongs to another customer. Verify via ``GET /recordings``.
   * - ``RECORDING_ALREADY_ACTIVE``
     - 409
     - A recording is already in progress on this call. Stop the existing recording with ``POST /calls/{id}/recording-stop`` before starting a new one.
   * - ``RECORDING_NOT_ACTIVE``
     - 409
     - No recording is active on this call. Start one with ``POST /calls/{id}/recording-start`` before attempting to stop.

Flow / Activeflow Reasons
^^^^^^^^^^^^^^^^^^^^^^^^^

Reasons fired by flow and activeflow endpoints (``/flows``, ``/flows/{id}``, ``/activeflows``, ``/activeflows/{id}*``).

.. note::

   ``POST /activeflows/{id}/stop`` is idempotent in production today — stopping an already-stopped activeflow returns 200 (no-op). The 409 ``ACTIVEFLOW_ALREADY_STOPPED`` response declared in the OpenAPI spec is forward-compatible for clients that prefer opt-in idempotency-aware semantics.

.. list-table::
   :header-rows: 1
   :widths: 30 10 60

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``FLOW_NOT_FOUND``
     - 404
     - Flow ID does not exist or belongs to another customer. Verify the ID was obtained from a recent ``GET /flows`` list call.
   * - ``ACTIVEFLOW_NOT_FOUND``
     - 404
     - Activeflow ID does not exist or belongs to another customer. Verify via ``GET /activeflows``.
   * - ``FLOW_STATE_INVALID``
     - 409
     - Operation invalid for the current activeflow state (e.g., stop on an already-stopped activeflow). Check current status via ``GET /activeflows/{id}`` before retrying.
   * - ``ACTIVEFLOW_ALREADY_STOPPED``
     - 409
     - Stop requested on an activeflow that has already terminated. Idempotent — treat as success or check status before retrying.

Billing Reasons
^^^^^^^^^^^^^^^

Reasons fired by billing endpoints (``/billings/{id}``, ``/billing_accounts/{id}*``). The cross-cutting ``INSUFFICIENT_BALANCE`` (402) reason is documented in the Generic / Cross-cutting Reasons table above.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``BILLING_NOT_FOUND``
     - 404
     - Billing record ID does not exist or belongs to another customer. Fired by ``GET /billings/{billing_id}``. **Fix:** Verify the ID was obtained from a recent ``GET /billings`` list call.
   * - ``BILLING_ACCOUNT_NOT_FOUND``
     - 404
     - Billing account ID does not exist or belongs to another customer. Fired by the ``/billing_accounts/{id}*`` admin endpoints. **Fix:** Verify the ID was obtained from a recent ``GET /billing_accounts`` list call.

Number Reasons
^^^^^^^^^^^^^^

Reasons fired by number endpoints (``/numbers``, ``/numbers/{id}``, ``/numbers/renew``).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``NUMBER_NOT_FOUND``
     - 404
     - Number ID does not exist or belongs to another customer. Verify the ID was obtained from a recent ``GET /numbers`` list call.
   * - ``NO_PROVIDER_AVAILABLE``
     - 409
     - No number provider is configured, so the number cannot be purchased. Fired by ``POST /numbers`` for non-virtual purchases. **Fix:** Configure a number provider, or register a number that you already own (self-hosted installations: the ``number register`` command of ``number-control``).
   * - ``PROVIDER_CREDENTIAL_NOT_CONFIGURED``
     - 409
     - The number provider has no credential, so the number search is not available. Fired by ``GET /available_numbers``. **Fix:** Configure the credential of the number provider.
   * - ``IDENTITY_VERIFICATION_REQUIRED``
     - 403
     - Customer identity verification is required for this operation. Fired by ``POST /numbers`` for non-virtual purchases when the customer's ``identity_verification_status`` is not ``verified``. **Fix:** On a self-hosted installation, the operator sets the identity verification status of the customer. Virtual numbers do not require verification. To use a normal number, run VoIPBin on your own server with your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).

Trunk / Provider Reasons
^^^^^^^^^^^^^^^^^^^^^^^^

Admin-only reasons fired by the provisioning surfaces (``/providers``, ``/providers/setup``, ``/providercalls``, ``/trunks``, ``/routes`` and their sub-paths). Non-admin callers receive ``403 PERMISSION_DENIED``.

.. list-table::
   :header-rows: 1
   :widths: 30 10 60

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``PROVIDER_NOT_FOUND``
     - 404
     - Provider ID does not exist. Verify the ID was obtained from a recent ``GET /providers`` list call. Admin-only resource.
   * - ``TRUNK_NOT_FOUND``
     - 404
     - Trunk ID does not exist. Verify via ``GET /trunks``. Admin-only resource.
   * - ``PROVIDERCALL_NOT_FOUND``
     - 404
     - Provider-call ID does not exist. Verify via ``GET /providercalls``. Admin-only resource.

Storage Reasons
^^^^^^^^^^^^^^^

Reasons fired by storage endpoints (``/storage-accounts/{id}``, ``/storage_files``, ``/storage_files/{id}*``, ``/recordingfiles/{id}``, and their ``/service_agents/files*`` agent-surface counterparts).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``ACCOUNT_NOT_FOUND``
     - 404
     - Storage account ID does not exist or belongs to another customer. Fired by ``GET /storage-accounts/{id}`` and ``DELETE /storage-accounts/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /storage-accounts`` list call.
   * - ``FILE_NOT_FOUND``
     - 404
     - Storage file ID does not exist or belongs to another customer. Fired by ``GET /storage_files/{id}``, ``DELETE /storage_files/{id}``, ``GET /storage_files/{id}/file``, and the agent-surface counterparts ``GET /service_agents/files/{id}``, ``DELETE /service_agents/files/{id}``, and ``GET /service_agents/files/{id}/file``. **Fix:** Verify the ID was obtained from a recent ``GET /storage_files`` (admin) or ``GET /service_agents/files`` (agent) list call.
   * - ``SIGNING_NOT_CONFIGURED``
     - 503
     - The storage service instance has no credential for signing download URLs, so no downloadable link can be produced. Fired only by the endpoints that resolve a signed URL: ``GET /storage_files/{id}/file``, its agent-surface counterpart ``GET /service_agents/files/{id}/file``, and ``GET /recordingfiles/{id}``. Metadata and list endpoints are unaffected and still return ``200`` — a file created while signing was unavailable is stored normally but its ``uri_download`` comes back empty until a signing credential is restored. **Fix:** Operational; retry later or contact support. Listing, retrieving metadata, and deleting files continue to work.

Conversation Reasons
^^^^^^^^^^^^^^^^^^^^

Reasons fired by conversation endpoints (``/conversation-accounts/{id}``, ``/conversations/{id}*``, ``/service-agents/conversations/{id}*``).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``CONVERSATION_ACCOUNT_NOT_FOUND``
     - 404
     - Conversation account ID does not exist or belongs to another customer. Fired by ``GET /conversation-accounts/{id}``, ``PUT /conversation-accounts/{id}``, and ``DELETE /conversation-accounts/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /conversation-accounts`` list call.
   * - ``CONVERSATION_NOT_FOUND``
     - 404
     - Conversation ID does not exist or belongs to another customer. Fired by ``GET /conversations/{id}``, ``PUT /conversations/{id}``, ``GET /conversations/{id}/messages``, ``POST /conversations/{id}/messages``, and the ``/service-agents/conversations/{id}*`` agent-surface endpoints. **Fix:** Verify the ID was obtained from a recent ``GET /conversations`` list call.

Message Reasons
^^^^^^^^^^^^^^^

Reasons fired by SMS message endpoints (``/messages``, ``/messages/{id}``). The balance is checked before a message is sent; for an MMS with media the reason is ``INSUFFICIENT_BALANCE`` (see the Generic / Cross-cutting Reasons table above).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``MESSAGE_NOT_FOUND``
     - 404
     - Message ID does not exist or belongs to another customer. Fired by ``GET /messages/{id}`` and ``DELETE /messages/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /messages`` list call.
   * - ``SOURCE_REQUIRED``
     - 400
     - ``POST /messages`` without a ``source`` and the account has no default outgoing source number. **Fix:** Send a ``source``, or set ``default_outgoing_source_number_id`` in the outbound config.
   * - ``SOURCE_INVALID``
     - 400
     - The message ``source`` is not a phone number in E.164 format. **Fix:** Use a number you own in the form ``+`` followed by 7 to 15 digits.
   * - ``SOURCE_NOT_OWNED``
     - 403
     - The message ``source`` is not a normal, active number of the account. **Fix:** Use a number from ``GET /numbers``.
   * - ``DEFAULT_SOURCE_INVALID``
     - 409
     - The message has no ``source`` and the default outgoing source number of the outbound config is not an active number of the account. **Fix:** Update ``default_outgoing_source_number_id``.
   * - ``SOURCE_LOOKUP_FAILED``
     - 500
     - The message source could not be verified. **Fix:** Retry the request.
   * - ``DESTINATION_NOT_WHITELISTED``
     - 403
     - The country of a destination is not in the ``destination_whitelist`` of the outbound config, the whitelist is empty, the account has no outbound config, or the country of the number could not be determined. The whole request is refused when one destination is not allowed, and nothing is created, sent or charged. Fired by ``POST /messages`` for SMS and MMS, also when the message is sent from a conversation or a case. **Fix:** Check the destination numbers and add the country code via ``PUT /outbound_config`` (see the OutboundConfig overview).
   * - ``DESTINATION_TYPE_INVALID``
     - 400
     - A destination of the message has a ``type`` other than ``tel``. **Fix:** Send phone numbers with ``type`` ``tel``.
   * - ``DESTINATION_INVALID``
     - 400
     - A destination of the message is not a phone number in E.164 format. **Fix:** Use the form ``+`` followed by 7 to 15 digits.
   * - ``DESTINATION_LOOKUP_FAILED``
     - 500
     - The outbound config of the account could not be read to check the destinations. **Fix:** Retry the request.

Email Reasons
^^^^^^^^^^^^^

Reasons fired by email endpoints (``/emails``, ``/emails/{id}``). The balance is checked before an email is sent, and the request is refused when it is not enough.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``EMAIL_NOT_FOUND``
     - 404
     - Email ID does not exist or belongs to another customer. Fired by ``GET /emails/{id}`` and ``DELETE /emails/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /emails`` list call.

AI Reasons
^^^^^^^^^^

Reasons fired by AI endpoints (``/aimessages``, ``/ais``, ``/aicalls``, ``/aisummaries``, ``/teams``).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``MESSAGE_NOT_FOUND``
     - 404
     - AI message ID does not exist or the message was deleted. Fired by ``GET /aimessages/{id}`` and ``DELETE /aimessages/{id}``. A message of another customer is refused with ``403`` instead. **Fix:** Verify the ID was obtained from a recent ``GET /aimessages`` list call.
   * - ``AI_NOT_FOUND``
     - 404
     - AI configuration ID does not exist or belongs to another customer. Fired by ``GET /ais/{id}``, ``PUT /ais/{id}``, ``DELETE /ais/{id}``, and ``POST /ais/{id}/direct_hash_regenerate``. **Fix:** Verify the ID was obtained from a recent ``GET /ais`` list call.
   * - ``AICALL_NOT_FOUND``
     - 404
     - AI call ID does not exist or belongs to another customer. Fired by ``GET /aicalls/{id}`` and ``DELETE /aicalls/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /aicalls`` list call.
   * - ``SUMMARY_NOT_FOUND``
     - 404
     - AI summary ID does not exist or belongs to another customer. Fired by ``GET /aisummaries/{id}`` and ``DELETE /aisummaries/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /aisummaries`` list call.
   * - ``TEAM_NOT_FOUND``
     - 404
     - Team ID does not exist or belongs to another customer. Fired by ``GET /teams/{id}``, ``PUT /teams/{id}``, ``DELETE /teams/{id}``, and ``POST /teams/{id}/direct_hash_regenerate``. **Fix:** Verify the ID was obtained from a recent ``GET /teams`` list call.

RAG Reasons
^^^^^^^^^^^

Reasons fired by RAG endpoints (``/rags``, ``/rags/{id}*``).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``RAG_NOT_FOUND``
     - 404
     - RAG knowledge-base ID does not exist or belongs to another customer. Fired by ``GET /rags/{id}``, ``PUT /rags/{id}``, ``DELETE /rags/{id}``, ``POST /rags/{id}/sources``, and ``DELETE /rags/{id}/sources/{source_id}``. **Fix:** Verify the ID was obtained from a recent ``GET /rags`` list call.
   * - ``DOCUMENT_NOT_FOUND``
     - 404
     - RAG document/source ID does not exist or belongs to another customer. Fired by ``DELETE /rags/{id}/sources/{source_id}`` when the source is missing. **Fix:** Verify the source ID was obtained from a recent ``GET /rags/{id}`` response.

.. _restful-api-errors-mcp-server:

MCP Server Reasons
^^^^^^^^^^^^^^^^^^

Reasons fired by MCP server endpoints (``/mcpservers``, ``/mcpservers/{id}``, ``/mcpservers/oauth/*``) and by the ``mcp_server_ids`` field on ``/ais``.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``MCP_SERVER_NOT_FOUND``
     - 404
     - MCP server ID does not exist, belongs to another customer, or has already been deleted. A deleted server keeps returning its record from ``GET``, but every write that changes it refuses, so this is the expected result of editing a server that is already gone. ``DELETE /mcpservers/{id}`` is the exception and is idempotent: a repeat delete returns 200 with the record, publishing no second ``mcp_server_deleted`` event. **Fix:** Verify the ID against a recent ``GET /mcpservers`` list, which omits deleted servers. A deleted server cannot be restored; register a new one.
   * - ``INVALID_MCP_SERVER_URL``
     - 400
     - The ``url`` is not a valid ``https://`` MCP endpoint. Plain ``http://``, a missing host, and addresses that resolve into private or link-local ranges are all refused, because VoIPBin calls this URL from its own network. The reserved host ``carrier.invalid`` is accepted only as one of the carrier URLs of :ref:`Package Tracking <ai-tutorial-carrier-tracking>` (exact form, no trailing slash, port or query); any other URL on that host is refused, and the message lists the accepted URLs. On ``PUT`` the carrier URL check applies only when the ``url`` changes. **Fix:** Publish the server on a public ``https://`` address, or use a listed carrier URL.
   * - ``INVALID_MCP_SERVER_SECRET``
     - 400
     - The ``secret`` does not have the format that the carrier URL of the server needs, for example, for a carrier that needs ``CLIENT_ID:CLIENT_SECRET``, a secret without the colon or with an empty part, a value over 512 characters, or a value with inner spaces or non-ASCII characters. Checked on ``POST``, and on ``PUT`` when a ``secret`` is sent, only when the server's resulting ``auth_type`` is ``bearer`` or ``api_key`` and its ``url`` is a carrier URL. The message does not repeat the value. **Fix:** Send the secret in the format of the carrier, see :ref:`Package Tracking <ai-tutorial-carrier-tracking>`.
   * - ``INVALID_MCP_SERVER_STATUS``
     - 400
     - The ``status`` is not one of ``active`` or ``disabled``. **Fix:** Send one of those two values, or omit the field to leave it unchanged.
   * - ``INVALID_MCP_SERVER_AUTH_TYPE``
     - 400
     - Three conditions share this reason. The value is not one of ``""``, ``bearer``, ``api_key`` or ``oauth`` (both ``POST`` and ``PUT``); or ``POST /mcpservers`` sent ``oauth``, which a create can never carry because there is no completed flow behind it; or ``PUT /mcpservers/{id}`` tried to move a server INTO ``oauth``, which is entered only by completing the OAuth authorization flow. Re-sending ``oauth`` on a server that is already connected is accepted, so the third condition fires only on a real transition. **Fix:** For an unknown value, send a supported one. To put a server on OAuth, call ``POST /mcpservers/oauth/start`` with ``mcp_server_id`` set to it and complete the flow, rather than setting the field.
   * - ``MCP_SERVER_OAUTH_URL_IMMUTABLE``
     - 400
     - ``PUT /mcpservers/{id}`` tried to change ``url`` on a server whose ``auth_type`` is ``oauth``. The OAuth flow, not this field, wrote the URL to the vendor's own fixed MCP endpoint (e.g. GitHub's); accepting an edit would send the stored vendor access/refresh tokens to whatever address the request supplies next. Re-sending the current ``url`` unchanged is accepted, so a client that resends every field on every save is never rejected. **Fix:** Omit ``url``, or move ``auth_type`` out of ``oauth`` first (which erases the stored OAuth tokens) if the endpoint genuinely needs to change.
   * - ``INVALID_MCP_SERVER_ID``
     - 400
     - An entry in an AI's ``mcp_server_ids`` is not a usable server: it does not exist, is owned by another customer, or has been deleted. Fired by ``POST /ais`` and ``PUT /ais/{id}``, before the AI is written, so a rejected list leaves the AI unchanged. An ID already stored on the AI is exempt from the deleted check, so an AI holding a stale ID stays saveable. **Fix:** Submit ``mcp_server_ids`` without the offending ID.
   * - ``INVALID_MCP_OAUTH_VENDOR``
     - 400
     - The ``vendor`` is not one of the supported OAuth vendors. **Fix:** See ``POST /mcpservers/oauth/start`` for the current list.
   * - ``MCP_OAUTH_VENDOR_UNAVAILABLE``
     - 500
     - The flow was started against a vendor that is no longer configured on the platform, so the pending authorization can no longer be completed. This is a platform-side condition, not a malformed request. **Fix:** Start the flow again with a currently supported vendor; if it recurs, contact support@voipbin.net.
   * - ``MCP_OAUTH_VENDOR_NOT_CONFIGURED``
     - 500
     - ``POST /mcpservers/oauth/start`` or ``POST /mcpservers/oauth/complete`` was called for a vendor whose OAuth app is not stored on the platform (the client ID and client secret are both required), so the connection can neither start nor complete. Nothing is created: no authorization URL is returned, and a pending authorization is kept. This is a platform-side condition, not a malformed request. **Fix:** Try again later or choose another vendor; if it persists, contact support@voipbin.net.
   * - ``MCP_OAUTH_CREDENTIALS_UNAVAILABLE``
     - 500
     - The OAuth app of the vendor could not be read, or is stored incompletely, so the connection can neither start nor complete. This is a platform-side condition, not a malformed request. **Fix:** Retry; if it recurs, contact support@voipbin.net.
   * - ``MCP_OAUTH_STATE_NOT_FOUND``
     - 404
     - The ``state`` (the ``link_token`` from ``POST /mcpservers/oauth/start``) is not usable. It is deliberately indistinguishable between unknown, already used, expired, and belonging to another customer, so that the token cannot be probed. A token is single-use and expires 10 minutes after it is issued, so a consent screen left open past that window ends here. **Fix:** Call ``POST /mcpservers/oauth/start`` again for a fresh token and complete the flow without a long pause.

Speaking Reasons
^^^^^^^^^^^^^^^^

Reasons fired by TTS speaking endpoints (``/speakings``, ``/speakings/{id}*``). ``POST /speakings/{id}/stop`` is idempotent today — stopping an already-stopped speaking session returns success (no-op).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``SPEAKING_NOT_FOUND``
     - 404
     - Speaking session ID does not exist or belongs to another customer. Fired by ``GET /speakings/{id}``, ``DELETE /speakings/{id}``, ``POST /speakings/{id}/flush``, ``POST /speakings/{id}/say``, and ``POST /speakings/{id}/stop``. **Fix:** Verify the ID was obtained from a recent ``GET /speakings`` list call or from the response of ``POST /speakings``.

Transcribe Reasons
^^^^^^^^^^^^^^^^^^

Reasons fired by STT transcribe endpoints (``/transcribes``, ``/transcribes/{id}*``). ``POST /transcribes/{id}/stop`` is idempotent today — stopping an already-stopped transcription returns success (no-op).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``TRANSCRIBE_NOT_FOUND``
     - 404
     - Transcribe ID does not exist or belongs to another customer. Fired by ``GET /transcribes/{id}``, ``DELETE /transcribes/{id}``, and ``POST /transcribes/{id}/stop``. **Fix:** Verify the ID was obtained from a recent ``GET /transcribes`` list call or from the response of ``POST /transcribes``.

Agent Reasons
^^^^^^^^^^^^^

Reasons fired by agent endpoints (``/agents``, ``/agents/{id}*``, ``/service_agents/agents*``). Agent write surfaces are admin-gated; non-admin callers receive ``403 PERMISSION_DENIED``.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``AGENT_NOT_FOUND``
     - 404
     - Agent ID does not exist or belongs to another customer. Fired by ``GET /agents/{id}``, ``PUT /agents/{id}``, ``DELETE /agents/{id}``, ``PUT /agents/{id}/addresses``, ``PUT /agents/{id}/tag_ids``, ``PUT /agents/{id}/status``, ``PUT /agents/{id}/permission``, ``PUT /agents/{id}/password``, and ``POST /agents/{id}/direct_hash_regenerate``. **Fix:** Verify the ID was obtained from a recent ``GET /agents`` list call.
   * - ``AGENT_LAST_ADMIN``
     - 409
     - The agent is the only admin of the customer and cannot be removed or demoted. Fired by ``DELETE /agents/{id}`` and ``PUT /agents/{id}/permission`` (when the new permission is not customer admin). **Fix:** Grant admin permission to another agent with ``PUT /agents/{id}/permission`` first, then retry.
   * - ``AGENT_GUEST_IMMUTABLE``
     - 400
     - The guest agent is built in and cannot be changed or deleted. Fired by ``DELETE /agents/{id}`` and ``PUT /agents/{id}/permission``. **Fix:** Use a regular agent ID obtained from ``GET /agents``.

Tag Reasons
^^^^^^^^^^^

Reasons fired by tag endpoints (``/tags``, ``/tags/{id}``, ``/service_agents/tags*``). Tag write surfaces are admin-gated; non-admin callers receive ``403 PERMISSION_DENIED``.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``TAG_NOT_FOUND``
     - 404
     - Tag ID does not exist or belongs to another customer. Fired by ``GET /tags/{id}``, ``PUT /tags/{id}``, and ``DELETE /tags/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /tags`` list call.

Customer / Accesskey Reasons
^^^^^^^^^^^^^^^^^^^^^^^^^^^^

Reasons fired by customer and access-key endpoints (``/customers/{id}``, ``/accesskeys``, ``/accesskeys/{id}``). Access-key write surfaces and admin customer endpoints are admin-gated; non-admin callers receive ``403 PERMISSION_DENIED``.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``ACCESSKEY_NOT_FOUND``
     - 404
     - Access-key ID does not exist or belongs to another customer. Fired by ``GET /accesskeys/{id}``, ``PUT /accesskeys/{id}``, and ``DELETE /accesskeys/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /accesskeys`` list call.
   * - ``CUSTOMER_NOT_FOUND``
     - 404
     - Customer ID does not exist. Fired by admin endpoints ``GET /customers/{id}``, ``PUT /customers/{id}``, and ``DELETE /customers/{id}``. **Fix:** Verify the customer ID was obtained from a recent ``GET /customers`` list call.

Campaign Reasons
^^^^^^^^^^^^^^^^

Reasons fired by campaign, campaign-call, and outplan endpoints (``/campaigns``, ``/campaigns/{id}*``, ``/campaigncalls``, ``/outplans``, ``/outplans/{id}*``). Campaign state-transition operations are idempotent today — for example, stopping an already-stopped campaign returns success (no-op).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``CAMPAIGN_NOT_FOUND``
     - 404
     - Campaign ID does not exist or belongs to another customer. Fired by ``GET /campaigns/{id}``, ``PUT /campaigns/{id}``, ``DELETE /campaigns/{id}``, ``PUT /campaigns/{id}/status``, ``PUT /campaigns/{id}/service_level``, ``PUT /campaigns/{id}/actions``, ``PUT /campaigns/{id}/resource_info``, ``PUT /campaigns/{id}/next_campaign_id``, and ``GET /campaigns/{id}/campaigncalls``. **Fix:** Verify the ID was obtained from a recent ``GET /campaigns`` list call.
   * - ``CAMPAIGN_CHAIN_LOOP``
     - 400
     - The ``next_campaign_id`` leads back to a campaign of the same chain, or to the campaign itself. Fired by ``POST /campaigns``, ``PUT /campaigns/{id}/resource_info``, and ``PUT /campaigns/{id}/next_campaign_id``. **Fix:** Choose a next campaign whose chain of next campaigns does not come back, or set it to empty.
   * - ``CAMPAIGNCALL_NOT_FOUND``
     - 404
     - Campaign-call ID does not exist or belongs to another customer. Fired by ``GET /campaigncalls/{id}`` and ``DELETE /campaigncalls/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /campaigncalls`` list call or from the response of ``GET /campaigns/{id}/campaigncalls``.
   * - ``OUTPLAN_NOT_FOUND``
     - 404
     - Outplan ID does not exist or belongs to another customer. Fired by ``GET /outplans/{id}``, ``PUT /outplans/{id}``, ``DELETE /outplans/{id}``, and ``PUT /outplans/{id}/dial_info``. **Fix:** Verify the ID was obtained from a recent ``GET /outplans`` list call.
   * - ``CAMPAIGN_NOT_STOPPED``
     - 409
     - Campaign is not in ``stop`` status. Fired by ``DELETE /campaigns/{id}`` — a campaign must be stopped before it can be deleted. **Fix:** Set the campaign to ``stop`` via ``PUT /campaigns/{id}/status`` first, then retry the delete.

Outdial Reasons
^^^^^^^^^^^^^^^

Reasons fired by outdial endpoints (``/outdials``, ``/outdials/{id}*``, ``/outdials/{id}/targets*``).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``OUTDIAL_NOT_FOUND``
     - 404
     - Outdial ID does not exist or belongs to another customer. Fired by ``GET /outdials/{id}``, ``PUT /outdials/{id}``, ``DELETE /outdials/{id}``, ``PUT /outdials/{id}/campaign_id``, ``PUT /outdials/{id}/data``, ``GET /outdials/{id}/targets``, and ``POST /outdials/{id}/targets``. **Fix:** Verify the ID was obtained from a recent ``GET /outdials`` list call.
   * - ``OUTDIAL_TARGET_NOT_FOUND``
     - 404
     - Outdial-target ID does not exist or does not belong to the supplied outdial. Fired by ``GET /outdials/{id}/targets/{target_id}`` and ``DELETE /outdials/{id}/targets/{target_id}``. **Fix:** Verify the target ID was obtained from a recent ``GET /outdials/{id}/targets`` list call against the same outdial.

Conference Reasons
^^^^^^^^^^^^^^^^^^

Reasons fired by conference endpoints (``/conferences``, ``/conferences/{id}*``, ``/conferencecalls``, ``/conferencecalls/{id}``). Conference state-mutation operations are idempotent today — stopping an already-stopped recording or transcription returns success (no-op).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``CONFERENCE_NOT_FOUND``
     - 404
     - Conference ID does not exist or belongs to another customer. Fired by ``GET /conferences/{id}``, ``PUT /conferences/{id}``, ``DELETE /conferences/{id}``, ``POST /conferences/{id}/recording_start``, ``POST /conferences/{id}/recording_stop``, ``POST /conferences/{id}/transcribe_start``, ``POST /conferences/{id}/transcribe_stop``, ``GET /conferences/{id}/media_stream``, and ``POST /conferences/{id}/direct_hash_regenerate``. **Fix:** Verify the ID was obtained from a recent ``GET /conferences`` list call.
   * - ``CONFERENCECALL_NOT_FOUND``
     - 404
     - Conference-call ID does not exist or belongs to another customer. Fired by ``GET /conferencecalls/{id}`` and ``DELETE /conferencecalls/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /conferencecalls`` list call.

Queue Reasons
^^^^^^^^^^^^^

Reasons fired by queue endpoints (``/queues``, ``/queues/{id}*``, ``/queuecalls``, ``/queuecalls/{id}*``). Queue-call kick operations are idempotent today — kicking an already-ended queue-call returns success (no-op).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``QUEUE_NOT_FOUND``
     - 404
     - Queue ID does not exist or belongs to another customer. Fired by ``GET /queues/{id}``, ``PUT /queues/{id}``, ``DELETE /queues/{id}``, ``PUT /queues/{id}/tag_ids``, ``PUT /queues/{id}/routing_method``, and ``POST /queues/{id}/direct_hash_regenerate``. **Fix:** Verify the ID was obtained from a recent ``GET /queues`` list call.
   * - ``QUEUECALL_NOT_FOUND``
     - 404
     - Queue-call ID (or reference ID) does not exist or belongs to another customer. Fired by ``GET /queuecalls/{id}``, ``DELETE /queuecalls/{id}``, ``POST /queuecalls/{id}/kick``, and ``POST /queuecalls/reference_id/{id}/kick``. **Fix:** Verify the ID was obtained from a recent ``GET /queuecalls`` list call.

Contact Reasons
^^^^^^^^^^^^^^^

Reasons fired by contact endpoints (``/contacts``, ``/contacts/{id}*`` and the ``/service_agents/contacts*`` agent-surface counterparts) and their nested phone-number, email, and tag sub-resources.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``CONTACT_NOT_FOUND``
     - 404
     - Contact ID does not exist or belongs to another customer. Fired by ``GET /contacts/{id}``, ``PUT /contacts/{id}``, ``DELETE /contacts/{id}``, ``GET /contacts/lookup``, ``POST /contacts/{id}/phone-numbers``, ``PUT /contacts/{id}/phone-numbers/{phone_number_id}``, ``DELETE /contacts/{id}/phone-numbers/{phone_number_id}``, ``POST /contacts/{id}/emails``, ``PUT /contacts/{id}/emails/{email_id}``, ``DELETE /contacts/{id}/emails/{email_id}``, ``POST /contacts/{id}/tags``, and ``DELETE /contacts/{id}/tags/{tag_id}``. **Fix:** Verify the ID was obtained from a recent ``GET /contacts`` list call.
   * - ``CONTACT_PHONE_NUMBER_NOT_FOUND``
     - 404
     - Phone-number ID does not exist on the supplied contact. Fired by ``PUT /contacts/{id}/phone-numbers/{phone_number_id}`` and ``DELETE /contacts/{id}/phone-numbers/{phone_number_id}``. **Fix:** Verify the phone-number ID was obtained from a recent ``GET /contacts/{id}`` response against the same contact.
   * - ``CONTACT_EMAIL_NOT_FOUND``
     - 404
     - Email ID does not exist on the supplied contact. Fired by ``PUT /contacts/{id}/emails/{email_id}`` and ``DELETE /contacts/{id}/emails/{email_id}``. **Fix:** Verify the email ID was obtained from a recent ``GET /contacts/{id}`` response against the same contact.
   * - ``CONTACT_TAG_NOT_FOUND``
     - 404
     - Tag ID is not currently associated with the supplied contact. Fired by ``DELETE /contacts/{id}/tags/{tag_id}``. **Fix:** Verify the tag ID is present in the ``tag_ids`` field of a recent ``GET /contacts/{id}`` response against the same contact.

Extension Reasons
^^^^^^^^^^^^^^^^^

Reasons fired by extension endpoints (``/extensions``, ``/extensions/{id}*``, ``/service_agents/extensions*``).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``EXTENSION_NOT_FOUND``
     - 404
     - Extension ID does not exist or belongs to another customer. Fired by ``GET /extensions/{id}``, ``PUT /extensions/{id}``, ``DELETE /extensions/{id}``, and ``POST /extensions/{id}/direct_hash_regenerate``. Also fired by ``GET /service_agents/extensions/{id}``, where an unknown ID, a deleted extension and an extension of another customer are deliberately indistinguishable. **Fix:** Verify the ID was obtained from a recent ``GET /extensions`` (or ``GET /service_agents/extensions``) list call.

Talk Reasons
^^^^^^^^^^^^

Reasons fired by the agent-scoped talk surface (chats, channels, messages, participants, reactions) under ``/service_agents/talk_chats*``, ``/service_agents/talk_channels``, and ``/service_agents/talk_messages*``. The talk surface is internal agent collaboration only — it does not deduct balance.

.. note::

   ``TALK_MESSAGE_NOT_FOUND`` is intentionally distinct from ``MESSAGE_NOT_FOUND`` in the **Message Reasons** section above (which covers SMS messages under ``/messages``) and from the ``MESSAGE_NOT_FOUND`` of AI messages under ``/aimessages``; talk messages share no code path despite the similar shape.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``CHAT_NOT_FOUND``
     - 404
     - Chat ID does not exist or belongs to another customer. Fired by ``GET /service_agents/talk_chats/{id}``, ``PUT /service_agents/talk_chats/{id}``, ``DELETE /service_agents/talk_chats/{id}``, ``POST /service_agents/talk_chats/{id}/join``, ``GET /service_agents/talk_chats/{id}/participants``, ``POST /service_agents/talk_chats/{id}/participants``, ``DELETE /service_agents/talk_chats/{id}/participants/{participant_id}``, and ``GET /service_agents/talk_messages?chat_id={chat_id}``. **Fix:** Verify the ID was obtained from a recent ``GET /service_agents/talk_chats`` or ``GET /service_agents/talk_channels`` list call.
   * - ``TALK_MESSAGE_NOT_FOUND``
     - 404
     - Talk message ID does not exist or belongs to another customer. Fired by ``GET /service_agents/talk_messages/{id}``, ``DELETE /service_agents/talk_messages/{id}``, and ``POST /service_agents/talk_messages/{id}/reactions``. **Fix:** Verify the ID was obtained from a recent ``GET /service_agents/talk_messages?chat_id={chat_id}`` list call. Distinct from ``MESSAGE_NOT_FOUND`` (SMS messages).
   * - ``MESSAGE_DELETED``
     - 409
     - The talk message was deleted and takes no reaction. Fired by ``POST /service_agents/talk_messages/{id}/reactions``. **Fix:** Refresh the message list and do not offer reactions on a message that has a ``tm_delete`` value.
   * - ``PARTICIPANT_NOT_FOUND``
     - 404
     - Participant ID is not currently associated with the supplied chat. Fired by ``DELETE /service_agents/talk_chats/{id}/participants/{participant_id}``. **Fix:** Verify the participant ID was obtained from a recent ``GET /service_agents/talk_chats/{id}/participants`` response against the same chat.

Timeline Reasons
^^^^^^^^^^^^^^^^

Reasons fired by the timeline gateway endpoints: ``GET /aggregated-events``, ``GET /timelines/{resource_type}/{resource_id}/events``, ``GET /timelines/calls/{call_id}/sip-analysis``, and ``GET /timelines/calls/{call_id}/pcap``. These endpoints do not yet emit timeline-specific not-found reasons of their own — generic not-found, permission, and validation conditions surface as the cross-cutting reasons (``RESOURCE_NOT_FOUND``, ``PERMISSION_DENIED``, ``INVALID_ARGUMENT``, ``INTERNAL``) documented in the Generic / Cross-cutting Reasons table above.

The aggregated-events and resource-events endpoints additionally emit ``INVALID_ARGUMENT`` with the following resource-specific sub-reasons for syntactically invalid query-param or path-enum input:

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``INVALID_ACTIVEFLOW_ID``
     - 400
     - The ``activeflow_id`` query parameter on ``GET /aggregated-events`` is not a valid UUID. **Fix:** Verify the ID has the form ``a1b2c3d4-e5f6-7890-abcd-ef1234567890``.
   * - ``INVALID_CALL_ID``
     - 400
     - The ``call_id`` query parameter on ``GET /aggregated-events`` is not a valid UUID. **Fix:** Verify the ID has the form ``a1b2c3d4-e5f6-7890-abcd-ef1234567890``.
   * - ``INVALID_RESOURCE_TYPE``
     - 400
     - The ``{resource_type}`` path parameter on ``GET /timelines/{resource_type}/{resource_id}/events`` is not a recognized resource-type enum value. **Fix:** Use one of the documented resource-type enum values.
