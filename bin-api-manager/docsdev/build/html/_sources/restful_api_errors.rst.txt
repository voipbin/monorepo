.. _error-reason-catalog:

Error Reason Codes
==================

.. note:: **AI Context**

   Almost every 4xx/5xx response from the VoIPBin API contains an ``error.reason`` field that identifies the specific cause. Reasons are in ``UPPER_SNAKE``, except a few of the provider diagnosis (for example ``diagnosis_running``). The public Poppy routes can answer with the error format of their protocol instead (see :ref:`poppy-conversations`). This page lists the common reasons. An endpoint can return a reason that is not listed here, so handle an unknown reason by its ``status``. Clients should branch on ``reason`` for self-healing behavior. Each ``status`` maps to one HTTP code (``ALREADY_EXISTS`` and ``FAILED_PRECONDITION`` both map to 409) (see :doc:`restful_api`).

   The error envelope contains ``status`` / ``reason`` / ``message`` / ``request_id`` (and an optional ``details`` array). Reason codes are append-only once published — adding a new reason does not require a schema version bump; removing or renaming one does and triggers a deprecation window.

   Reasons are organized below into two groups:

   * **Generic / Cross-cutting Reasons** apply across every endpoint regardless of resource (authentication, authorization, validation, transport, billing pre-checks, generic state errors, generic not-found).
   * **Resource-Prefixed Reasons** fire on the endpoints of one resource. Most of them carry a resource prefix (``CALL_*``, ``FLOW_*``, ``RECORDING_*``, …).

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
     - The authenticated user does not have permission for this resource, or the resource belongs to another customer.
   * - ``DIRECT_ACCESS_NOT_SUPPORTED``
     - 403
     - The endpoint does not accept a direct token (issued by ``POST /auth/boot``). Use a JWT from ``POST /auth/login``, or an access key if the endpoint accepts one. Creating or deleting a case note under ``/service_agents`` also returns this reason for an access key.
   * - ``RATE_LIMIT_EXCEEDED``
     - 429
     - Client exceeded a request rate limit or a limit of this endpoint. For a request rate limit, the response carries a ``Retry-After: <seconds>`` header and ``error.details[0].limited_by`` is either ``"ip"`` (per-client-IP tier) or ``"customer"`` (per-customer tier, authenticated ``v1.0`` routes only). Back off for at least ``Retry-After`` seconds and retry. Without the header and ``error.details``, the limit belongs to the endpoint, for example the number of timeline analyses, AI audits or prompt proposals in progress. Retry after one of them ends, or 1 minute after the last update when you re-analyze an activeflow.
   * - ``RESOURCE_NOT_FOUND``
     - 404
     - The requested resource does not exist or was deleted. On most endpoints, a resource of another customer is refused with ``403 PERMISSION_DENIED`` instead. Verify the UUID was obtained from a recent ``GET`` list call. Returned when the upstream condition does not carry a more specific resource-prefixed not-found reason.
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
     - Upstream manager did not respond within the deadline. The API has no idempotency key. For a create request, check with ``GET`` whether the resource was created before you retry.
   * - ``REQUEST_CANCELED``
     - 503
     - The request was canceled before completion (typically the client disconnected). The server can still have finished the work. For a create request, check with ``GET`` whether the resource was created before you retry.
   * - ``SERVICE_UNAVAILABLE``
     - 503
     - An upstream manager service is temporarily unavailable. Retry after a short delay (exponential backoff). The API has no idempotency key, so for a create request, check with ``GET`` whether the resource was created before you retry.
   * - ``INTERNAL``
     - 500
     - Unexpected server error. Include ``error.request_id`` when opening a support ticket.
   * - ``DIRECT_SCOPE_VIOLATION``
     - 403
     - The direct token is not valid for this endpoint or for this resource. **Fix:** Use the token only for the resource it was issued for, or use a JWT from ``POST /auth/login``.
   * - ``AGENT_AUTH_REQUIRED``
     - 403
     - ``GET /me`` was called without the token of an agent, for example with an access key. **Fix:** Use a JWT from ``POST /auth/login``.

Resource-Prefixed Reasons
-------------------------

These reasons surface on the endpoints of one resource. Most carry a resource prefix (e.g., ``CALL_NOT_FOUND``, ``CAMPAIGN_NOT_STOPPED``), but some, such as ``SOURCE_REQUIRED`` and ``INVALID_PROVIDER``, do not, and the same name can appear for several resources. Branch on the endpoint that you called together with the reason code.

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
     - Call ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Verify the ID was obtained from a recent ``GET /calls`` list call.
   * - ``EXTENSION_NOT_REGISTERED``
     - 409
     - The destination extension has no registered SIP phone and cannot ring by push (its agent has no push device, or is already ringing by push for another call), so the call cannot be placed. Register a phone for the extension, or the push device of the agent, and retry. Returned by ``POST /calls`` when every destination fails and at least one of them failed this way, and by ``POST /groupcalls`` for a single ``extension`` destination with ``ring_all``.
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
     - Groupcall ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Verify via ``GET /groupcalls``.
   * - ``INVALID_DIAL_TIMEOUT``
     - 400
     - The ``dial_timeout`` is not ``0`` and not between 5000 and 120000 milliseconds. Fired by ``POST /calls``, ``POST /groupcalls``, ``POST /outplans`` and ``PUT /outplans/{id}/dial_info``. **Fix:** Send a value in the range, or omit it.
   * - ``INVALID_VARIABLES``
     - 400
     - The ``variables`` have more than 100 keys, a value over 32 KB, or a total size over 64 KB. Fired by ``POST /calls`` and ``POST /activeflows``. **Fix:** Send fewer or smaller variables.
   * - ``CHANNEL_NOT_FOUND``
     - 404
     - The channel of the call was not found, so the recording was not started. Fired by ``POST /calls/{id}/recording_start`` and ``POST /service_agents/calls/{id}/recording_start``. **Fix:** Check ``status`` with ``GET /calls/{id}``.
   * - ``CALL_NOT_JOINABLE``
     - 409
     - The call is not connected to another party. Fired by ``POST /service_agents/calls/{id}/participants``. **Fix:** Add the participant while the two parties are talking.
   * - ``INVALID_PARTICIPANT_ADDRESS``
     - 400
     - The address is not of type ``extension`` with an extension ID as the ``target``, or the extension was not found. Fired by ``POST /service_agents/calls/{id}/participants``. **Fix:** Use an ID from ``GET /service_agents/extensions``.
   * - ``PARTICIPANT_COUNT_INVALID``
     - 409
     - The call does not have exactly two parties. Fired by ``POST /service_agents/calls/{id}/participants``. **Fix:** Add a participant to a call of two parties only.
   * - ``PARTICIPANT_ADD_IN_PROGRESS``
     - 409
     - Another participant is being added to the call, or a ring that started less than 90 seconds ago still holds the call, even when the colleague declined or did not answer. Fired by ``POST /service_agents/calls/{id}/participants``. **Fix:** Wait up to 90 seconds or until the call state changes, then try again.
   * - ``TRANSFER_NO_PARTY``
     - 409
     - The call has no other party to transfer. Fired by ``POST /transfers`` and ``POST /service_agents/transfers`` for a blind transfer. **Fix:** Transfer only a call that is connected to another party.
   * - ``CALL_NOT_TRANSFERABLE``
     - 400
     - The call is not in progress or not connected to another party. Fired by ``POST /service_agents/transfers``. **Fix:** Check the call with ``GET /service_agents/calls/{id}``.
   * - ``INVALID_TRANSFER_TYPE``
     - 400
     - The ``transfer_type`` is not ``blind`` or ``attended``. Fired by ``POST /service_agents/transfers``. **Fix:** Send one of the two values.
   * - ``INVALID_TRANSFEREE_ADDRESS``
     - 400
     - The ``transferee_addresses`` is not exactly one address of type ``extension`` with an extension ID as the ``target``, or the extension was not found. Fired by ``POST /service_agents/transfers``. **Fix:** Use an ID from ``GET /service_agents/extensions``.
   * - ``OUTBOUND_CONFIG_NOT_FOUND``
     - 404
     - OutboundConfig ID does not exist. Fired by the ``/outbound_configs/{id}`` endpoints, which are for the platform administrator only. **Fix:** Use ``GET /outbound_config`` to read the OutboundConfig of your own customer.

RAG Reasons
^^^^^^^^^^^

Reasons fired by RAG endpoints (``/rags``, ``/rags/{id}/sources``).

.. list-table::
   :header-rows: 1
   :widths: 30 10 60

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``INVALID_SOURCE_URL``
     - 400
     - An item of ``source_urls`` is not an ``http`` or ``https`` URL, or names an IP address that is not public. The whole request is refused. Fired by ``POST /rags`` and ``POST /rags/{id}/sources``. **Fix:** Use URLs of publicly reachable servers.

Recording Reasons
^^^^^^^^^^^^^^^^^

Reasons fired by recording endpoints (``/recordings``, ``/calls/{id}/recording_start``, ``/calls/{id}/recording_stop``). Starting a recording while one is in progress, or stopping when none is in progress, returns ``500 INTERNAL``. Check ``recording_id`` via ``GET /calls/{id}`` first.

.. list-table::
   :header-rows: 1
   :widths: 30 10 60

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``RECORDING_NOT_FOUND``
     - 404
     - Recording ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Verify via ``GET /recordings``.
   * - ``INVALID_TRANSCRIBE_ID``
     - 400
     - The ``transcribe_id`` is not a valid UUID. Fired by ``GET /recordings/{id}/transcripts``. **Fix:** Use an ID from ``GET /recordings/{id}/transcribes``.

Flow / Activeflow Reasons
^^^^^^^^^^^^^^^^^^^^^^^^^

Reasons fired by flow and activeflow endpoints (``/flows``, ``/flows/{id}``, ``/activeflows``, ``/activeflows/{id}*``).

.. note::

   ``POST /activeflows/{id}/stop`` is idempotent. Stopping an activeflow that has already ended returns 200 with the activeflow.

.. list-table::
   :header-rows: 1
   :widths: 30 10 60

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``FLOW_NOT_FOUND``
     - 404
     - Flow ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Verify the ID was obtained from a recent ``GET /flows`` list call.
   * - ``ACTIVEFLOW_NOT_FOUND``
     - 404
     - Activeflow ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Verify via ``GET /activeflows``.
   * - ``INVALID_ACTIONS``
     - 400
     - The ``actions`` are missing or empty. Fired by ``PUT /flows/{id}``. **Fix:** Send the full list of actions.
   * - ``INVALID_ACTION_TYPE``
     - 400
     - An action has a ``type`` that does not exist. Fired by ``POST /flows``, ``PUT /flows/{id}`` and the other endpoints that take ``actions``, for example ``POST /calls`` and ``POST /activeflows``. **Fix:** Correct the type named in ``error.message``.
   * - ``INVALID_ANONYMOUS_VALUE``
     - 400
     - The ``anonymous`` option of a ``call`` or ``connect`` action is not a supported value. Fired by ``POST /flows``, ``PUT /flows/{id}`` and the other endpoints that take ``actions``, for example ``POST /calls`` and ``POST /activeflows``. **Fix:** Send a supported value or omit it.
   * - ``INVALID_SMS_CODE_LENGTH``
     - 400
     - The ``code_length`` of an ``sms_code_issue`` action is not valid. Fired by ``POST /flows``, ``PUT /flows/{id}`` and the other endpoints that take ``actions``, for example ``POST /calls`` and ``POST /activeflows``. **Fix:** See ``error.message``.
   * - ``INVALID_VERIFICATION_CHECK_OPTION``
     - 400
     - An option of a ``verification_check`` action is not valid. Fired by ``POST /flows``, ``PUT /flows/{id}`` and the other endpoints that take ``actions``, for example ``POST /calls`` and ``POST /activeflows``. **Fix:** See ``error.message``.
   * - ``INVALID_EMAIL_COLLECT_OPTION``
     - 400
     - An option of an ``email_collect`` action is not valid. Fired by ``POST /flows``, ``PUT /flows/{id}`` and the other endpoints that take ``actions``, for example ``POST /calls`` and ``POST /activeflows``. **Fix:** See ``error.message``.
   * - ``INVALID_EMAIL_VERIFICATION_OPTION``
     - 400
     - An option of an ``email_verification`` action is not valid. Fired by ``POST /flows``, ``PUT /flows/{id}`` and the other endpoints that take ``actions``, for example ``POST /calls`` and ``POST /activeflows``. **Fix:** See ``error.message``.
   * - ``INVALID_PHONE_NUMBER_COLLECT_OPTION``
     - 400
     - An option of a ``phone_number_collect`` action is not valid. Fired by ``POST /flows``, ``PUT /flows/{id}`` and the other endpoints that take ``actions``, for example ``POST /calls`` and ``POST /activeflows``. **Fix:** See ``error.message``.
   * - ``INVALID_VISITOR_VERIFICATION_OPTION``
     - 400
     - An option of a ``visitor_verification`` action is not valid. Fired by ``POST /flows``, ``PUT /flows/{id}`` and the other endpoints that take ``actions``, for example ``POST /calls`` and ``POST /activeflows``. **Fix:** See ``error.message``.
   * - ``INVALID_SMS_VERIFICATION_OPTION``
     - 400
     - An option of an ``sms_verification`` action is not valid. Fired by ``POST /flows``, ``PUT /flows/{id}`` and the other endpoints that take ``actions``, for example ``POST /calls`` and ``POST /activeflows``. **Fix:** See ``error.message``.
   * - ``INVALID_WEBHOOK_METHOD``
     - 400
     - The ``webhook_method`` is not ``POST``, ``GET``, ``PUT`` or ``DELETE``. Fired by ``POST /activeflows``. **Fix:** Send one of these values or omit it.
   * - ``INVALID_WEBHOOK_URI``
     - 400
     - The ``webhook_uri`` is not a valid ``http`` or ``https`` URL. Fired by ``POST /activeflows``. **Fix:** Send a full URL or omit it.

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
     - Billing record ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /billings/{billing_id}``. **Fix:** Verify the ID was obtained from a recent ``GET /billings`` list call.
   * - ``BILLING_ACCOUNT_NOT_FOUND``
     - 404
     - Billing account ID does not exist. Fired by the ``/billing_accounts/{id}*`` endpoints, which are for the platform administrator only. Customers use ``GET /billing_account``. **Fix:** Verify the ID was obtained from a recent ``GET /billing_accounts`` list call.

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
     - Number ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Verify the ID was obtained from a recent ``GET /numbers`` list call.
   * - ``NO_PROVIDER_AVAILABLE``
     - 409
     - No number provider is configured, so the number cannot be purchased. Fired by ``POST /numbers`` for non-virtual purchases. **Fix:** Configure a number provider, or register a number that you already own (self-hosted installations: the ``number register`` command of ``number-control``).
   * - ``PROVIDER_CREDENTIAL_NOT_CONFIGURED``
     - 409
     - The number provider has no credential, so the number search is not available. Fired by ``GET /available_numbers``. **Fix:** Configure the credential of the number provider.
   * - ``IDENTITY_VERIFICATION_REQUIRED``
     - 403
     - Customer identity verification is required for this operation. Fired by ``POST /numbers`` for non-virtual purchases when the customer's ``identity_verification_status`` is not ``verified``. **Fix:** On a self-hosted installation, the operator sets the identity verification status of the customer. Virtual numbers do not require verification. To use a normal number, run VoIPBin on your own server with your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
   * - ``INVALID_CALL_FLOW_ID``
     - 400
     - The ``call_flow_id`` is not a valid UUID. Fired by ``PUT /numbers/{id}`` and ``PUT /numbers/{id}/flow_ids``. **Fix:** Use an ID from ``GET /flows``.
   * - ``INVALID_MESSAGE_FLOW_ID``
     - 400
     - The ``message_flow_id`` is not a valid UUID. Fired by ``PUT /numbers/{id}`` and ``PUT /numbers/{id}/flow_ids``. **Fix:** Use an ID from ``GET /flows``.

Trunk / Provider Reasons
^^^^^^^^^^^^^^^^^^^^^^^^

Reasons fired by the provisioning surfaces. ``/providers``, ``/providers/setup``, ``/providercalls`` and ``/routes`` are for the platform administrator only. ``/trunks`` is for a customer admin or manager. Other callers receive ``403 PERMISSION_DENIED``.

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
     - Trunk ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Verify via ``GET /trunks``.
   * - ``INVALID_DOMAIN_NAME``
     - 400
     - The ``domain_name`` is missing or not valid. It has 2 to 31 characters, starts with a letter, and contains only letters, digits, ``-`` and ``.``. Fired by ``POST /trunks``. **Fix:** Send a valid name.
   * - ``DOMAIN_NAME_ALREADY_EXISTS``
     - 409
     - The ``domain_name`` is already in use. Domain names are unique across all customers. Fired by ``POST /trunks``. **Fix:** Use another name.
   * - ``RESOURCE_LIMIT_EXCEEDED``
     - 429
     - The customer has the maximum number of trunks of its plan. Fired by ``POST /trunks``. **Fix:** Delete a trunk that is not used.
   * - ``PROVIDERCALL_NOT_FOUND``
     - 404
     - Provider-call ID does not exist. Verify via ``GET /providercalls``. Admin-only resource.
   * - ``INVALID_CODECS``
     - 400
     - The ``codecs`` value is not valid. Fired by ``POST /providers`` and ``PUT /providers/{id}``. **Fix:** See ``error.message``.
   * - ``CARRIER_CREDENTIALS_REJECTED``
     - 400
     - The carrier rejected the given credentials. Fired by ``POST /providers/setup``. **Fix:** Check the API key at the carrier.
   * - ``INVALID_SCENARIO``
     - 400
     - A value of ``scenarios`` is not ``static``, ``signal``, ``inbound``, ``history``, ``invite_probe`` or ``real_call``. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Send only these values.
   * - ``DESTINATION_REQUIRED``
     - 400
     - The ``invite_probe`` and ``real_call`` scenarios need a ``destination``. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Send a phone number in E.164 format.
   * - ``INVALID_DESTINATION``
     - 400
     - The ``destination`` is not in E.164 format, is too short, or is a premium rate number. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Use an ordinary phone number.
   * - ``SOURCE_REQUIRED``
     - 400
     - The ``real_call`` scenario needs a ``source``. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Send a phone number in E.164 format.
   * - ``INVALID_SOURCE``
     - 400
     - The ``source`` is not in E.164 format. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Use the form ``+`` followed by the country code and the number.
   * - ``OBSERVE_NEEDS_INBOUND``
     - 400
     - The observation of an inbound call was requested without the ``inbound`` scenario. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Add ``inbound`` to ``scenarios``.
   * - ``INBOUND_NUMBER_REQUIRED``
     - 400
     - The observation of an inbound call was requested without an inbound number. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Send the ID of a number from ``GET /numbers``.
   * - ``INBOUND_NUMBER_NOT_FOUND``
     - 400
     - The inbound number does not exist or belongs to another customer. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Use an ID from ``GET /numbers``.
   * - ``diagnosis_running``
     - 409
     - A diagnosis of this provider is already running. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Follow it with ``GET /providers/{id}/diagnoses/latest``.
   * - ``rate_limit_invite_probe``
     - 429
     - The ``invite_probe`` scenario was used 5 times within one hour for the provider. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Wait, or leave the scenario out.
   * - ``rate_limit_real_call``
     - 429
     - The ``real_call`` scenario was used 5 times within one hour for the provider. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Wait, or leave the scenario out.
   * - ``NUMBER_LOOKUP_FAILED``
     - 503
     - The inbound number could not be read, so no diagnosis was started. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Send the request again later.
   * - ``LIMIT_STORE_UNAVAILABLE``
     - 503
     - The limits could not be checked, so no diagnosis was started. Fired by ``POST /providers/{id}/diagnoses``. **Fix:** Send the request again later.
   * - ``REPORT_STORE_UNAVAILABLE``
     - 503
     - The report could not be stored or read. Fired by the ``/providers/{id}/diagnoses*`` endpoints. **Fix:** Read the report again later. After ``POST /providers/{id}/diagnoses``, check ``GET /providers/{id}/diagnoses/latest`` first.
   * - ``DIAGNOSIS_NOT_FOUND``
     - 404
     - The diagnosis does not exist, or the provider has none. Fired by the endpoints that read a diagnosis. **Fix:** Start one with ``POST /providers/{id}/diagnoses``.
   * - ``DIAGNOSIS_RUNNING``
     - 409
     - The diagnosis has not finished. Fired by ``POST /providers/{id}/diagnoses/{diagnosis_id}/interpret``. **Fix:** Wait until its ``status`` is no longer ``running``.
   * - ``PROVIDER_HELPER_INVALID_ARGUMENT``
     - 400
     - The report or a setting of the provider cannot be interpreted, for example because it is too long. Fired by ``POST /providers/{id}/diagnoses/{diagnosis_id}/interpret``. **Fix:** See ``error.message``.
   * - ``PROVIDER_HELPER_BUSY``
     - 429
     - Too many reports are being interpreted. Fired by ``POST /providers/{id}/diagnoses/{diagnosis_id}/interpret``. **Fix:** Try again shortly.
   * - ``PROVIDER_HELPER_DAILY_LIMIT``
     - 429
     - The daily limit of the customer is reached. Fired by ``POST /providers/{id}/diagnoses/{diagnosis_id}/interpret``. **Fix:** Read the report itself, or try again the next day.
   * - ``PROVIDER_HELPER_RESPONSE_INVALID``
     - 503
     - The model gave an unusable answer. Fired by ``POST /providers/{id}/diagnoses/{diagnosis_id}/interpret``. **Fix:** Ask for the interpretation again.
   * - ``PROVIDER_HELPER_TIMEOUT``
     - 503
     - The model took too long. Fired by ``POST /providers/{id}/diagnoses/{diagnosis_id}/interpret``. **Fix:** Ask for the interpretation again.
   * - ``PROVIDER_HELPER_UNAVAILABLE``
     - 503
     - The interpretation is not available now. An unexpected failure has HTTP 500 with the same reason. Fired by ``POST /providers/{id}/diagnoses/{diagnosis_id}/interpret``. **Fix:** Ask for the interpretation again later.
   * - ``STEP_RUNNING``
     - 409
     - The step has not finished. Fired by ``GET /providers/{id}/diagnoses/{diagnosis_id}/steps/{step_id}/pcap``. **Fix:** Download the file when the step has finished.
   * - ``PCAP_NOT_APPLICABLE``
     - 404
     - The step sends no SIP packets, so it has no pcap file. Fired by ``GET /providers/{id}/diagnoses/{diagnosis_id}/steps/{step_id}/pcap``. **Fix:** Request a step that sends SIP packets.
   * - ``PCAP_NO_SIP_CALL_ID``
     - 404
     - Nothing was sent in the step, or the inbound call did not arrive. Fired by ``GET /providers/{id}/diagnoses/{diagnosis_id}/steps/{step_id}/pcap``. **Fix:** Read the result of the step in the report.
   * - ``PCAP_NO_PACKETS``
     - 404
     - The capture has no packets of the step: they are not collected yet, were not stored, or are past the retention period. Fired by ``GET /providers/{id}/diagnoses/{diagnosis_id}/steps/{step_id}/pcap``. **Fix:** Try again shortly after the diagnosis, or run a new one.

Storage Reasons
^^^^^^^^^^^^^^^

Reasons fired by storage endpoints (``/storage_accounts/{id}``, ``/storage_files``, ``/storage_files/{id}*``, ``/recordingfiles/{id}``, and their ``/service_agents/files*`` agent-surface counterparts).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``ACCOUNT_NOT_FOUND``
     - 404
     - Storage account ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /storage_accounts/{id}`` and ``DELETE /storage_accounts/{id}``. **Fix:** Use ``GET /storage_account`` to read the storage account of your own customer. The ``GET /storage_accounts`` list and the delete are for the platform administrator only.
   * - ``FILE_NOT_FOUND``
     - 404
     - Storage file ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /storage_files/{id}``, ``DELETE /storage_files/{id}``, ``GET /storage_files/{id}/file``, and the agent-surface counterparts ``GET /service_agents/files/{id}``, ``DELETE /service_agents/files/{id}``, and ``GET /service_agents/files/{id}/file``. **Fix:** Verify the ID was obtained from a recent ``GET /storage_files`` (admin) or ``GET /service_agents/files`` (agent) list call.
   * - ``SIGNING_NOT_CONFIGURED``
     - 503
     - The storage service instance has no credential for signing download URLs, so no downloadable link can be produced. Fired only by the endpoints that resolve a signed URL: ``GET /storage_files/{id}/file``, its agent-surface counterpart ``GET /service_agents/files/{id}/file``, and ``GET /recordingfiles/{id}``. Metadata and list endpoints are unaffected and still return ``200`` — a file created while signing was unavailable is stored normally but its ``uri_download`` comes back empty until a signing credential is restored. **Fix:** Operational; retry later or contact support. Listing, retrieving metadata, and deleting files continue to work.
   * - ``INVALID_FILE_UPLOAD``
     - 400
     - The ``file`` field of the form is missing, cannot be read, or is too large. Fired by ``POST /storage_files`` and ``POST /service_agents/files``. **Fix:** Send the file as ``multipart/form-data`` in the field ``file``.
   * - ``INVALID_FILE_TYPE``
     - 400
     - The ``type`` field of the form is missing or not supported. **Fix:** Send ``rag`` or ``media`` to ``POST /storage_files``, and ``talk`` to ``POST /service_agents/files``.

Conversation Reasons
^^^^^^^^^^^^^^^^^^^^

Reasons fired by conversation endpoints (``/conversation_accounts/{id}``, ``/conversations/{id}*``, ``/service_agents/conversations/{id}*``).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``CONVERSATION_ACCOUNT_NOT_FOUND``
     - 404
     - Conversation account ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /conversation_accounts/{id}``, ``PUT /conversation_accounts/{id}``, and ``DELETE /conversation_accounts/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /conversation_accounts`` list call.
   * - ``CONVERSATION_NOT_FOUND``
     - 404
     - Conversation ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /conversations/{id}``, ``PUT /conversations/{id}``, ``GET /conversations/{id}/messages``, ``POST /conversations/{id}/messages``, and the ``/service_agents/conversations/{id}*`` agent-surface endpoints. **Fix:** Verify the ID was obtained from a recent ``GET /conversations`` list call.
   * - ``INVALID_PROVIDER_DATA``
     - 400
     - The ``provider_data`` of a WhatsApp account is not a JSON object or misses a required field. Fired by ``POST /conversation_accounts`` and ``PUT /conversation_accounts/{id}``. **Fix:** See ``error.message``.
   * - ``KAKAOTALK_ACCOUNT_FIELD_INVALID``
     - 400
     - The ``token``, the ``secret`` or the ``sender_key`` in ``provider_data`` of a KakaoTalk account is missing or not valid. Fired by ``POST /conversation_accounts`` and ``PUT /conversation_accounts/{id}``. **Fix:** Correct the field named in ``error.message``.
   * - ``KAKAOTALK_ACCOUNT_INVALID``
     - 409
     - The KakaoTalk account of the conversation was deleted, or its token, secret or sender key is not valid. Fired by ``POST /conversations/{id}/messages`` and its ``/service_agents`` counterpart for a KakaoTalk conversation. **Fix:** Correct the account with ``PUT /conversation_accounts/{id}``. A deleted account cannot be used again: use a conversation of an active account.
   * - ``KAKAOTALK_SEND_REJECTED``
     - 409
     - The KakaoTalk dealer rejected the message. Fired by ``POST /conversations/{id}/messages`` and its ``/service_agents`` counterpart for a KakaoTalk conversation. **Fix:** Read the code in ``error.message``, and check the account and the conversation.
   * - ``KAKAOTALK_PROVIDER_UNAVAILABLE``
     - 503
     - The KakaoTalk dealer gave no usable answer, so the message can have been delivered. Fired by ``POST /conversations/{id}/messages`` and its ``/service_agents`` counterpart for a KakaoTalk conversation. **Fix:** The message is stored with the status ``failed`` even when it was delivered, so ``GET /conversations/{id}/messages`` cannot confirm the delivery. Sending it again can deliver it twice.
   * - ``KAKAOTALK_TEXT_INVALID``
     - 400
     - The text is not 1 to 1000 characters. Fired by ``POST /conversations/{id}/messages`` and its ``/service_agents`` counterpart for a KakaoTalk conversation. **Fix:** Shorten or split the text.
   * - ``KAKAOTALK_ACCOUNT_MISSING``
     - 409
     - The conversation has no account to send with. Fired by ``POST /conversations/{id}/messages`` and its ``/service_agents`` counterpart for a KakaoTalk conversation. **Fix:** Use a conversation that a KakaoTalk account created.
   * - ``KAKAOTALK_SESSION_NOT_OPEN``
     - 409
     - The user did not send a message in the last 30 days. Fired by ``POST /conversations/{id}/messages`` and its ``/service_agents`` counterpart for a KakaoTalk conversation. **Fix:** Wait until the user sends a message.
   * - ``MEDIA_ID_REQUIRED``
     - 400
     - A media of the message has no valid storage file ID in ``id``. Fired by ``POST /conversations/{id}/messages`` and its ``/service_agents`` counterpart for an SMS conversation. **Fix:** Upload the file with ``POST /storage_files`` and send its ID.
   * - ``AGENT_NOT_FOUND``
     - 400
     - The agent in ``owner_id`` was not found. Fired by ``PUT /conversations/{id}``. **Fix:** Use an ID from ``GET /agents``.
   * - ``AGENT_CUSTOMER_MISMATCH``
     - 400
     - The agent in ``owner_id`` belongs to another customer. Fired by ``PUT /conversations/{id}``. **Fix:** Use an ID from ``GET /agents``.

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
     - Message ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /messages/{id}`` and ``DELETE /messages/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /messages`` list call.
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
   * - ``TEXT_TOO_LONG``
     - 400
     - The text is over 2000 characters for a message with media, or over 10 SMS segments for a message without media. Fired by ``POST /messages``, also when the message is sent from a conversation or a case. **Fix:** Shorten or split the text.
   * - ``INVALID_MEDIA_ID``
     - 400
     - A media ID is not a valid UUID. Fired by ``POST /messages``. **Fix:** Use the ID of a file from ``POST /storage_files``.
   * - ``MEDIA_TOO_MANY``
     - 400
     - The message has more than 10 media. Fired by ``POST /messages`` for an MMS with media, also when it is sent from a conversation. **Fix:** Send at most 10.
   * - ``MEDIA_DUPLICATE``
     - 400
     - A media ID is listed more than once. Fired by ``POST /messages`` for an MMS with media, also when it is sent from a conversation. **Fix:** List each file once.
   * - ``MEDIA_NOT_FOUND``
     - 400
     - A media does not exist, was deleted, or belongs to another customer. Fired by ``POST /messages`` for an MMS with media, also when it is sent from a conversation. **Fix:** Use an ID from ``GET /storage_files``.
   * - ``MEDIA_FILE_TYPE_INVALID``
     - 400
     - The file was not uploaded with the ``type`` ``media``. Fired by ``POST /messages`` for an MMS with media, also when it is sent from a conversation. **Fix:** Upload it again with ``type`` ``media``.
   * - ``MEDIA_TYPE_UNSUPPORTED``
     - 400
     - The file name does not end with ``.jpg``, ``.jpeg``, ``.png``, ``.gif``, ``.mp3``, ``.wav`` or ``.pdf``. Fired by ``POST /messages`` for an MMS with media, also when it is sent from a conversation. **Fix:** Use one of these file types.
   * - ``MEDIA_TOO_LARGE``
     - 400
     - An image is over 900 KB, another file is over 600 KB, or all media together are over 900 KB. Fired by ``POST /messages`` for an MMS with media, also when it is sent from a conversation. **Fix:** Send smaller files.
   * - ``MEDIA_CHECK_TIMEOUT``
     - 503
     - The media could not be checked in time, so the message was not sent. Fired by ``POST /messages`` for an MMS with media, also when it is sent from a conversation. **Fix:** Send the request again later.

Email Reasons
^^^^^^^^^^^^^

Reasons fired by email endpoints (``/emails``, ``/emails/{id}``). The balance is checked before an email is sent, and the request is refused with ``400 INVALID_ARGUMENT`` when it is not enough. An invalid destination and a customer without identity verification are refused with the same reason.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``EMAIL_NOT_FOUND``
     - 404
     - Email ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /emails/{id}`` and ``DELETE /emails/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /emails`` list call.
   * - ``ATTACHMENT_REFERENCE_INVALID``
     - 400
     - The ``reference_id`` of an attachment is not valid, or its ``reference_type`` is not ``file`` or ``recording``. Fired by ``POST /emails``. **Fix:** Correct the reference.
   * - ``ATTACHMENT_TOO_MANY``
     - 400
     - The email has more than 5 attachments. Fired by ``POST /emails``. **Fix:** Send at most 5.
   * - ``ATTACHMENT_DUPLICATE``
     - 400
     - An attachment is listed more than once. Fired by ``POST /emails``. **Fix:** List each attachment once.
   * - ``ATTACHMENT_NOT_FOUND``
     - 404
     - An attachment does not exist, was deleted, or belongs to another customer. Fired by ``POST /emails``. **Fix:** Use an ID from ``GET /storage_files`` or ``GET /recordings``.
   * - ``ATTACHMENT_FILE_TYPE_INVALID``
     - 400
     - The file has a type that cannot be attached. Only ``talk``, ``media`` and ``recording`` files are accepted. Fired by ``POST /emails``. **Fix:** Upload the file with ``type`` ``media``.
   * - ``ATTACHMENT_TOO_LARGE``
     - 400
     - All attachments together are over 18 MiB, or a recording has too many files. Fired by ``POST /emails``. **Fix:** Attach less, or send a link.
   * - ``ATTACHMENT_CHECK_UNAVAILABLE``
     - 503
     - The attachments could not be checked, so the email was not created. Fired by ``POST /emails``. **Fix:** Send the request again.

AI Reasons
^^^^^^^^^^

Reasons fired by AI endpoints (``/aimessages``, ``/ais``, ``/aicalls``, ``/aisummaries``, ``/teams``, ``/ai_builder``, ``/flow_builder``).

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
     - AI configuration ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /ais/{id}``, ``PUT /ais/{id}``, ``DELETE /ais/{id}``, and ``POST /ais/{id}/direct-hash-regenerate``. **Fix:** Verify the ID was obtained from a recent ``GET /ais`` list call.
   * - ``AICALL_NOT_FOUND``
     - 404
     - AI call ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /aicalls/{id}`` and ``DELETE /aicalls/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /aicalls`` list call.
   * - ``TRANSCRIPTION_NOT_COMPLETED``
     - 409
     - The transcription of the recording is still in progress after 30 seconds, or it failed. No summary is written and an existing one is not changed. Fired by ``POST /aisummaries`` and ``POST /aisummaries/{id}/regenerate``. **Fix:** If a transcribe of the recording is ``progressing``, wait until it is ``done``. Then send the request again.
   * - ``SUMMARY_NOT_FOUND``
     - 404
     - AI summary ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /aisummaries/{id}`` and ``DELETE /aisummaries/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /aisummaries`` list call.
   * - ``TEAM_NOT_FOUND``
     - 404
     - Team ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /teams/{id}``, ``PUT /teams/{id}``, ``DELETE /teams/{id}``, and ``POST /teams/{id}/direct-hash-regenerate``. **Fix:** Verify the ID was obtained from a recent ``GET /teams`` list call.
   * - ``INVALID_ENGINE_MODEL``
     - 400
     - The ``engine_model`` is not supported or its model ID is not valid. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** Use a value from ``GET /ai_models``.
   * - ``ENGINE_KEY_REQUIRED``
     - 400
     - A custom OpenRouter model needs an ``engine_key``. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** Send the API key of the model provider.
   * - ``ENGINE_BASE_URL_REQUIRED``
     - 400
     - A ``customendpoint`` model needs an ``engine_base_url``. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** Send the URL of your endpoint.
   * - ``INVALID_ENGINE_BASE_URL``
     - 400
     - The ``engine_base_url`` is not an ``https`` URL in the accepted form. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** See ``error.message`` for the rules.
   * - ``ENGINE_BASE_URL_REJECTED``
     - 400
     - The host of the ``engine_base_url`` does not resolve to a public address. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** Use a host that is reachable from the internet.
   * - ``ENGINE_BASE_URL_NOT_ALLOWED``
     - 400
     - An ``engine_base_url`` was sent for a model that is not ``customendpoint``. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** Omit it.
   * - ``INVALID_ENGINE_BASE_KEY``
     - 400
     - The ``engine_base_key`` is not 1 to 512 printable ASCII characters without spaces. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** Correct the key.
   * - ``ENGINE_BASE_KEY_NOT_ALLOWED``
     - 400
     - An ``engine_base_key`` was sent for a model that is not ``customendpoint``. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** Omit it.
   * - ``INVALID_VAD_CONFIG``
     - 400
     - A value of ``vad_config`` is not valid. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** See ``error.message``.
   * - ``INVALID_TOOL_NAMES``
     - 400
     - A tool in ``tool_names`` is not allowed for the ``type`` of the AI. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** Remove the tools named in ``error.message``.
   * - ``INVALID_AI_TYPE``
     - 400
     - The ``type`` is not a supported AI type. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** Use ``normal`` or ``insight``.
   * - ``INVALID_TTS_TYPE``
     - 400
     - The ``tts_type`` is not a supported value. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** See ``error.message`` for the valid values.
   * - ``INVALID_STT_TYPE``
     - 400
     - The ``stt_type`` is not a supported value. Fired by ``POST /ais`` and ``PUT /ais/{id}``. **Fix:** See ``error.message`` for the valid values.
   * - ``INVALID_HISTORY_ID``
     - 400
     - The history ID is not a valid UUID. Fired by ``GET /ais/{id}/prompt_histories/{history_id}``. **Fix:** Use an ID from ``GET /ais/{id}/prompt_histories``.
   * - ``AI_NOT_INSIGHT_TYPE``
     - 400
     - The AI is not an Insight AI. Fired by ``POST /ais/{id}/activate_insight``. **Fix:** Use an AI with ``type`` ``insight``.
   * - ``AI_INSIGHT_ACTIVATION_CONFLICT``
     - 409
     - Another activation ran at the same time. Fired by ``POST /ais/{id}/activate_insight``. **Fix:** Send the request again.
   * - ``INVALID_START_MEMBER_ID``
     - 400
     - The ``start_member_id`` is missing, is not a valid UUID, or is not the ``id`` of a member. Fired by ``POST /teams`` and ``PUT /teams/{id}``. **Fix:** Use the ID of a member of the team.
   * - ``INVALID_TEAM_MEMBERS``
     - 400
     - The ``members`` array is empty. Fired by ``POST /teams`` and ``PUT /teams/{id}``. **Fix:** Send at least one member.
   * - ``INVALID_TEAM_MEMBER_ID``
     - 400
     - The ``id`` of a member is missing or is not a valid UUID. Fired by ``POST /teams`` and ``PUT /teams/{id}``. **Fix:** Give every member a UUID.
   * - ``DUPLICATE_TEAM_MEMBER_ID``
     - 400
     - Two members have the same ``id``. Fired by ``POST /teams`` and ``PUT /teams/{id}``. **Fix:** Use a different UUID for every member.
   * - ``INVALID_TEAM_MEMBER_NAME``
     - 400
     - The ``name`` of a member is empty. Fired by ``POST /teams`` and ``PUT /teams/{id}``. **Fix:** Name every member.
   * - ``INVALID_TEAM_MEMBER_AI_ID``
     - 400
     - The ``ai_id`` of a member is missing or is not a valid UUID. Fired by ``POST /teams`` and ``PUT /teams/{id}``. **Fix:** Use an ID from ``GET /ais``.
   * - ``INVALID_TRANSITION_FUNCTION_NAME``
     - 400
     - A transition ``function_name`` is empty, is the name of a built-in tool, or is used twice in one member. Fired by ``POST /teams`` and ``PUT /teams/{id}``. **Fix:** See ``error.message``.
   * - ``INVALID_NEXT_MEMBER_ID``
     - 400
     - A transition ``next_member_id`` is missing, is not a valid UUID, or is not the ``id`` of a member. Fired by ``POST /teams`` and ``PUT /teams/{id}``. **Fix:** Use the ID of a member of the team.
   * - ``INSIGHT_AI_NOT_ALLOWED``
     - 400
     - A member uses an AI with ``type`` ``insight``. Fired by ``POST /teams`` and ``PUT /teams/{id}``. **Fix:** Use an AI with ``type`` ``normal``.
   * - ``AICALL_ID_ALREADY_EXISTS``
     - 409
     - The direct token was already used to create an AI call. Fired by ``POST /aicalls``. **Fix:** Continue that AI call, or get a new token with ``POST /auth/boot``.
   * - ``PIPECATCALL_NOT_FOUND``
     - 404
     - The AI call has no voice session, for example because the session could not be started, so it takes no message. Fired by ``POST /aimessages`` and ``POST /service_agents/aimessages``. **Fix:** Start a new AI call.
   * - ``INVALID_REFERENCE_FILTER``
     - 400
     - Only one of ``reference_type`` and ``reference_id`` was sent. Fired by ``GET /aisummaries``, ``GET /service_agents/aicalls``, ``GET /transcribes`` and ``GET /service_agents/transcribes``. **Fix:** Send both or none.
   * - ``INVALID_DECISION``
     - 400
     - The ``decision`` is not ``approve`` or ``reject``. Fired by ``POST /service_agents/aimessages/draft-decision``. **Fix:** Send one of the two values.
   * - ``DRAFT_NOT_FOUND``
     - 404
     - The draft does not exist or was deleted. Fired by ``POST /service_agents/aimessages/draft-decision``. **Fix:** Use the IDs of the message that holds the draft.
   * - ``DRAFT_INVALID``
     - 400
     - The draft no longer passes the check, for example its recipient is not valid. Fired by ``POST /service_agents/aimessages/draft-decision``. **Fix:** Ask the AI for a new draft.
   * - ``DRAFT_EXPIRED``
     - 409
     - The draft is too old to be decided. Fired by ``POST /service_agents/aimessages/draft-decision``. **Fix:** Ask the AI for a new draft.
   * - ``DRAFT_ALREADY_DECIDED``
     - 409
     - The draft was already approved or rejected. Fired by ``POST /service_agents/aimessages/draft-decision``. **Fix:** Do not send the decision again.
   * - ``BUILDER_INPUT_TOO_LARGE``
     - 400
     - The request body is over 160 KB for the assistant builder or over 512 KB for the flow builder. Fired by ``POST /ai_builder/chat`` and ``POST /flow_builder/chat``. **Fix:** Send a shorter conversation.
   * - ``BUILDER_BUSY``
     - 429
     - The builder has too many requests. Fired by ``POST /ai_builder/chat`` and ``POST /flow_builder/chat``. **Fix:** Try again shortly.
   * - ``BUILDER_DAILY_LIMIT``
     - 429
     - The daily limit of the customer is reached. Fired by ``POST /ai_builder/chat`` and ``POST /flow_builder/chat``. **Fix:** Try again the next day.
   * - ``BUILDER_RESPONSE_INVALID``
     - 503
     - The model gave an unusable answer. Nothing is created by this endpoint. Fired by ``POST /ai_builder/chat`` and ``POST /flow_builder/chat``. **Fix:** Send the message again or word it differently.
   * - ``BUILDER_TIMEOUT``
     - 503
     - The model took too long. Nothing is created by this endpoint. Fired by ``POST /ai_builder/chat`` and ``POST /flow_builder/chat``. **Fix:** Send the message again.
   * - ``BUILDER_UNAVAILABLE``
     - 503
     - The builder is not available. An unexpected failure has HTTP 500 with the same reason. Fired by ``POST /ai_builder/chat`` and ``POST /flow_builder/chat``. **Fix:** Check ``GET /ai_builder/status`` for the assistant builder, and send the message again later.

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
     - RAG knowledge-base ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /rags/{id}``, ``PUT /rags/{id}``, ``DELETE /rags/{id}``, ``POST /rags/{id}/sources``, ``DELETE /rags/{id}/sources/{source_id}``, and by ``POST /ais`` and ``PUT /ais/{id}`` for the ``rag_id`` of the request. **Fix:** Verify the ID was obtained from a recent ``GET /rags`` list call.
   * - ``RESOURCE_NOT_FOUND``
     - 404
     - RAG source ID does not exist. Fired by ``DELETE /rags/{id}/sources/{source_id}`` when the source is missing. **Fix:** Verify the source ID was obtained from a recent ``GET /rags/{id}`` response.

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
     - MCP server ID does not exist or has already been deleted. ``POST /mcpservers/oauth/start`` also returns it for a server of another customer; ``/mcpservers/{id}`` refuses such a server with ``403 PERMISSION_DENIED``. A deleted server keeps returning its record from ``GET``, but every write that changes it refuses, so this is the expected result of editing a server that is already gone. ``DELETE /mcpservers/{id}`` is the exception and is idempotent: a repeat delete returns 200 with the record, publishing no second ``mcp_server_deleted`` event. **Fix:** Verify the ID against a recent ``GET /mcpservers`` list, which omits deleted servers. A deleted server cannot be restored; register a new one.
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

Reasons fired by TTS speaking endpoints (``/speakings``, ``/speakings/{id}*``). ``POST /speakings/{id}/stop`` is idempotent today — stopping an already-stopped speaking session returns success (no-op). ``POST /speakings`` with a ``reference_id`` that does not exist returns ``404`` with the reason ``CALL_NOT_FOUND`` or ``CONFBRIDGE_NOT_FOUND``, according to the ``reference_type``.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``RESOURCE_NOT_FOUND``
     - 404
     - Speaking session ID does not exist, or the request could not be done on the session. ``/say`` and ``/flush`` also return this reason when the session is not ``active`` or its audio stream is not available. ``/stop`` and ``DELETE`` also return it when the session is not ``stopped`` yet and its call or conference bridge could not be read. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /speakings/{id}``, ``DELETE /speakings/{id}``, ``POST /speakings/{id}/flush``, ``POST /speakings/{id}/say``, and ``POST /speakings/{id}/stop``. **Fix:** Check the session with ``GET /speakings/{id}``. If that also returns ``404``, verify the ID was obtained from a recent ``GET /speakings`` list call or from the response of ``POST /speakings``. If the session exists, send the ``/stop`` or ``DELETE`` request again. For ``/say`` and ``/flush``, create a new session when this one is ``stopped``.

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
     - Transcribe ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /transcribes/{id}``, ``DELETE /transcribes/{id}``, and ``POST /transcribes/{id}/stop``. **Fix:** Verify the ID was obtained from a recent ``GET /transcribes`` list call or from the response of ``POST /transcribes``.
   * - ``TRANSCRIBE_ALREADY_PROGRESSING``
     - 409
     - A live transcribe is already running for the same reference and language. Fired by ``POST /transcribes`` and ``POST /service_agents/transcribes``, and by ``POST /conferences/{id}/transcribe_start``. **Fix:** Stop it first, or use another language.
   * - ``TRANSCRIBE_ID_ALREADY_EXISTS``
     - 409
     - A transcribe with the given ``id`` already exists. Fired by ``POST /transcribes`` and ``POST /service_agents/transcribes``. **Fix:** Use another ``id`` or omit it.
   * - ``TRANSCRIBE_ALREADY_EXISTS_DIFFERENT_ID``
     - 409
     - The recording already has a transcribe in this language with another ID. Fired by ``POST /transcribes`` and ``POST /service_agents/transcribes`` when an ``id`` is given. **Fix:** Omit the ``id`` to get the existing transcribe.
   * - ``STT_NOT_CONFIGURED``
     - 503
     - No STT provider is available for a live transcribe. Fired by ``POST /transcribes`` and ``POST /service_agents/transcribes``, ``POST /conferences/{id}/transcribe_start`` and ``POST /aisummaries``. **Fix:** On a self-hosted installation, configure an STT provider. Otherwise contact support.
   * - ``INVALID_REFERENCE_TYPE``
     - 400
     - The transcribe of a recording cannot be stopped. Fired by ``POST /transcribes/{id}/stop``. **Fix:** Do not stop it; wait until its ``status`` is ``done`` or ``failed``.
   * - ``STREAMING_STOP_FAILED``
     - 409
     - The live transcribe could not be stopped completely and can still be running. Fired by ``POST /transcribes/{id}/stop`` and ``POST /conferences/{id}/transcribe_stop``. **Fix:** Send the stop request again.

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
     - Agent ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /agents/{id}``, ``PUT /agents/{id}``, ``DELETE /agents/{id}``, ``PUT /agents/{id}/addresses``, ``PUT /agents/{id}/tag_ids``, ``PUT /agents/{id}/status``, ``PUT /agents/{id}/permission``, ``PUT /agents/{id}/password``, and ``POST /agents/{id}/direct-hash-regenerate``. **Fix:** Verify the ID was obtained from a recent ``GET /agents`` list call.
   * - ``AGENT_LAST_ADMIN``
     - 409
     - The agent is the only admin of the customer and cannot be removed or demoted. Fired by ``DELETE /agents/{id}`` and ``PUT /agents/{id}/permission`` (when the new permission is not customer admin). **Fix:** Grant admin permission to another agent with ``PUT /agents/{id}/permission`` first, then retry.
   * - ``AGENT_GUEST_IMMUTABLE``
     - 400
     - The guest agent is built in and cannot be changed or deleted. Fired by ``DELETE /agents/{id}`` and ``PUT /agents/{id}/permission``. **Fix:** Use a regular agent ID obtained from ``GET /agents``.
   * - ``INVALID_USERNAME_FORMAT``
     - 400
     - The ``username`` is not an email address. Fired by ``POST /agents``. **Fix:** Use an email address.
   * - ``AGENT_ALREADY_EXISTS``
     - 409
     - An agent with this ``username`` already exists. Fired by ``POST /agents``. **Fix:** Use another email address.
   * - ``ADDRESS_ALREADY_ASSIGNED``
     - 409
     - One of the ``addresses`` belongs to another agent. Fired by ``POST /agents``. **Fix:** Omit the address, or remove it from the other agent first.
   * - ``INVALID_ADDRESS_TARGET``
     - 400
     - The ``target`` of one of the ``addresses`` is not valid. Fired by ``POST /agents``. **Fix:** See ``error.message``.
   * - ``RESOURCE_LIMIT_EXCEEDED``
     - 429
     - The customer has the maximum number of agents of its plan. Fired by ``POST /agents``. **Fix:** Delete an agent that is not used. ``POST /trunks`` uses the same reason for the trunk limit.
   * - ``BILLING_CHECK_FAILED``
     - 500
     - The agent limit of the customer could not be checked, so the agent was not created. Fired by ``POST /agents``. **Fix:** Send the request again later.
   * - ``INVALID_RING_METHOD``
     - 400
     - The ``ring_method`` is not ``ringall`` or ``linear``. Fired by ``POST /agents``, ``PUT /agents/{id}`` and ``PUT /service_agents/me``. **Fix:** Send one of the two values.
   * - ``INVALID_TAG_IDS``
     - 400
     - The ``tag_ids`` filter is empty or has a value that is not a valid UUID. Fired by ``GET /agents``. **Fix:** Use IDs from ``GET /tags``, or omit the filter.
   * - ``EXTENSION_ADDRESS_ADMIN_ONLY``
     - 403
     - An agent tried to add or change its own extension address. Fired by ``PUT /service_agents/me/addresses``. **Fix:** Send the existing extension addresses back unchanged. An administrator changes them with ``PUT /agents/{id}/addresses``.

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
     - Tag ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /tags/{id}``, ``PUT /tags/{id}``, and ``DELETE /tags/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /tags`` list call.

Customer / Accesskey Reasons
^^^^^^^^^^^^^^^^^^^^^^^^^^^^

Reasons fired by customer and access-key endpoints (``/customers/{id}``, ``/accesskeys``, ``/accesskeys/{id}``). Access-key write surfaces and admin customer endpoints are admin-gated; non-admin callers receive ``403 PERMISSION_DENIED``.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``RESOURCE_NOT_FOUND``
     - 404
     - The access key was deleted or belongs to another customer. An ID that never existed returns ``400 INVALID_ARGUMENT`` instead. Fired by ``GET /accesskeys/{id}``, ``PUT /accesskeys/{id}``, and ``DELETE /accesskeys/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /accesskeys`` list call.
   * - ``INVALID_ARGUMENT``
     - 400
     - Customer ID does not exist. Fired by the platform administrator endpoints ``GET /customers/{id}``, ``PUT /customers/{id}``, and ``DELETE /customers/{id}``. **Fix:** Verify the customer ID was obtained from a recent ``GET /customers`` list call.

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
     - Campaign ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /campaigns/{id}``, ``PUT /campaigns/{id}``, ``DELETE /campaigns/{id}``, ``PUT /campaigns/{id}/status``, ``PUT /campaigns/{id}/service_level``, ``PUT /campaigns/{id}/actions``, ``PUT /campaigns/{id}/resource_info``, ``PUT /campaigns/{id}/next_campaign_id``, and ``GET /campaigns/{id}/campaigncalls``. **Fix:** Verify the ID was obtained from a recent ``GET /campaigns`` list call.
   * - ``CAMPAIGN_CHAIN_LOOP``
     - 400
     - The ``next_campaign_id`` leads back to a campaign of the same chain, or to the campaign itself. Fired by ``POST /campaigns``, ``PUT /campaigns/{id}/resource_info``, and ``PUT /campaigns/{id}/next_campaign_id``. **Fix:** Choose a next campaign whose chain of next campaigns does not come back, or set it to empty.
   * - ``CAMPAIGNCALL_NOT_FOUND``
     - 404
     - Campaign-call ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /campaigncalls/{id}`` and ``DELETE /campaigncalls/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /campaigncalls`` list call or from the response of ``GET /campaigns/{id}/campaigncalls``.
   * - ``OUTPLAN_NOT_FOUND``
     - 404
     - Outplan ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /outplans/{id}``, ``PUT /outplans/{id}``, ``DELETE /outplans/{id}``, and ``PUT /outplans/{id}/dial_info``. **Fix:** Verify the ID was obtained from a recent ``GET /outplans`` list call.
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
     - Outdial ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /outdials/{id}``, ``PUT /outdials/{id}``, ``DELETE /outdials/{id}``, ``PUT /outdials/{id}/campaign_id``, ``PUT /outdials/{id}/data``, ``GET /outdials/{id}/targets``, and ``POST /outdials/{id}/targets``. **Fix:** Verify the ID was obtained from a recent ``GET /outdials`` list call.
   * - ``OUTDIAL_TARGET_NOT_FOUND``
     - 404
     - Outdial-target ID does not exist. A target of another outdial returns ``400 INVALID_ARGUMENT`` instead. Fired by ``GET /outdials/{id}/targets/{target_id}`` and ``DELETE /outdials/{id}/targets/{target_id}``. **Fix:** Verify the target ID was obtained from a recent ``GET /outdials/{id}/targets`` list call against the same outdial.

Conference Reasons
^^^^^^^^^^^^^^^^^^

Reasons fired by conference endpoints (``/conferences``, ``/conferences/{id}*``, ``/conferencecalls``, ``/conferencecalls/{id}``). Stopping a recording or transcription that is not in progress returns ``400 INVALID_ARGUMENT``.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``CONFERENCE_NOT_FOUND``
     - 404
     - Conference ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /conferences/{id}``, ``PUT /conferences/{id}``, ``DELETE /conferences/{id}``, ``POST /conferences/{id}/recording_start``, ``POST /conferences/{id}/recording_stop``, ``POST /conferences/{id}/transcribe_start``, ``POST /conferences/{id}/transcribe_stop``, ``GET /conferences/{id}/media_stream``, and ``POST /conferences/{id}/direct-hash-regenerate``. **Fix:** Verify the ID was obtained from a recent ``GET /conferences`` list call.
   * - ``CONFERENCECALL_NOT_FOUND``
     - 404
     - Conference-call ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /conferencecalls/{id}`` and ``DELETE /conferencecalls/{id}``. **Fix:** Verify the ID was obtained from a recent ``GET /conferencecalls`` list call.
   * - ``INVALID_PRE_FLOW_ID``
     - 400
     - The ``pre_flow_id`` is not a valid UUID. Fired by ``PUT /conferences/{id}``. **Fix:** Use an ID from ``GET /flows``.
   * - ``INVALID_POST_FLOW_ID``
     - 400
     - The ``post_flow_id`` is not a valid UUID. Fired by ``PUT /conferences/{id}``. **Fix:** Use an ID from ``GET /flows``.

Queue Reasons
^^^^^^^^^^^^^

Reasons fired by queue endpoints (``/queues``, ``/queues/{id}*``, ``/queuecalls``, ``/queuecalls/{id}*``). Kicking a queue-call that has already ended (``done`` or ``abandoned``) returns an error.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``QUEUE_NOT_FOUND``
     - 404
     - Queue ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /queues/{id}``, ``PUT /queues/{id}``, ``DELETE /queues/{id}``, ``PUT /queues/{id}/tag_ids``, ``PUT /queues/{id}/routing_method``, and ``POST /queues/{id}/direct-hash-regenerate``. **Fix:** Verify the ID was obtained from a recent ``GET /queues`` list call.
   * - ``QUEUECALL_NOT_FOUND``
     - 404
     - Queue-call ID (or reference ID) does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /queuecalls/{id}``, ``DELETE /queuecalls/{id}``, ``POST /queuecalls/{id}/kick``, and ``POST /queuecalls/reference_id/{id}/kick``. **Fix:** Verify the ID was obtained from a recent ``GET /queuecalls`` list call.
   * - ``INVALID_ROUTING_METHOD``
     - 400
     - The ``routing_method`` is not ``random``. Fired by ``POST /queues``. **Fix:** Send ``random``.
   * - ``INVALID_TAG_ID``
     - 400
     - One of the ``tag_ids`` is not a valid UUID. Fired by ``PUT /queues/{id}``. **Fix:** Use IDs from ``GET /tags``.
   * - ``INVALID_WAIT_FLOW_ID``
     - 400
     - The ``wait_flow_id`` is not a valid UUID. Fired by ``PUT /queues/{id}``. **Fix:** Use an ID from ``GET /flows``.

Contact Reasons
^^^^^^^^^^^^^^^

Reasons fired by contact endpoints (``/contacts``, ``/contacts/{id}*``, ``/contact_addresses*``, ``/contact_interactions``, ``/contact_peer_events`` and their ``/service_agents`` agent-surface counterparts) and their nested address and tag sub-resources.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``CONTACT_NOT_FOUND``
     - 404
     - Contact ID does not exist. An ID of another customer is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /contacts/{id}``, ``PUT /contacts/{id}``, ``DELETE /contacts/{id}``, ``GET /contacts/lookup``, ``POST /contacts/{id}/addresses``, ``PUT /contacts/{id}/addresses/{address_id}``, ``DELETE /contacts/{id}/addresses/{address_id}``, ``POST /contacts/{id}/tags``, and ``DELETE /contacts/{id}/tags/{tag_id}``. **Fix:** Verify the ID was obtained from a recent ``GET /contacts`` list call.
   * - ``ADDRESS_NOT_FOUND``
     - 404
     - The address belongs to a different contact. Fired by ``PUT /contacts/{id}/addresses/{address_id}`` and ``DELETE /contacts/{id}/addresses/{address_id}``. An address ID that does not exist returns ``RESOURCE_NOT_FOUND``. **Fix:** Verify the address ID was obtained from a recent ``GET /contacts/{id}`` response against the same contact.
   * - ``INVALID_ADDRESS_TYPE``
     - 400
     - An address has no ``type``, or a type other than ``tel`` or ``email``. Fired by ``POST /contacts`` and ``POST /service_agents/contacts``. **Fix:** Send ``tel`` or ``email``.
   * - ``INVALID_ADDRESS_TARGET``
     - 400
     - An address has no ``target``. Fired by ``POST /contacts`` and ``POST /service_agents/contacts``. **Fix:** Send a phone number or an email address.
   * - ``ADDRESS_TYPE_INVALID``
     - 400
     - The ``type`` is not ``tel``, ``email`` or ``web_session``. Fired by ``POST /contacts/{id}/addresses``, by ``POST /contact_addresses`` with a ``contact_id``, and by their ``/service_agents`` counterparts. **Fix:** Send one of these values.
   * - ``ADDRESS_TARGET_INVALID``
     - 400
     - The ``target`` is empty. Fired by ``POST`` and ``PUT`` on ``/contact_addresses``, ``/contacts/{id}/addresses`` and their ``/service_agents`` counterparts. **Fix:** Send a phone number or an email address.
   * - ``ADDRESS_FIELD_TOO_LONG``
     - 400
     - The ``target``, ``name`` or ``detail`` is over 255 characters. Fired by ``POST`` and ``PUT`` on ``/contact_addresses``, ``/contacts/{id}/addresses`` and their ``/service_agents`` counterparts, and by ``POST /contacts`` and ``POST /service_agents/contacts``. **Fix:** Shorten the value.
   * - ``ADDRESS_ALREADY_EXISTS``
     - 409
     - The customer already has an address with this ``type`` and ``target``. Fired by ``POST`` and ``PUT`` on ``/contact_addresses``, ``/contacts/{id}/addresses`` and their ``/service_agents`` counterparts, and by ``POST /contacts`` and ``POST /service_agents/contacts``. ``POST /contact_addresses`` returns it when a ``contact_id`` is sent. **Fix:** Find it with ``GET /contact_addresses``.
   * - ``ADDRESS_PRIMARY_INVALID``
     - 400
     - An address without a contact cannot be primary. Fired by ``PUT /contact_addresses/{id}`` and its ``/service_agents`` counterpart. **Fix:** Claim the address for a contact first.
   * - ``INVALID_IS_PRIMARY``
     - 400
     - ``is_primary`` was sent without a ``contact_id``. Fired by ``POST /contact_addresses`` and its ``/service_agents`` counterpart. **Fix:** Send a ``contact_id``, or omit ``is_primary``.
   * - ``INVALID_CONTACT_ID``
     - 400
     - The ``contact_id`` is missing or all zeros. Fired by ``POST /contact_addresses/{id}/claim`` and its ``/service_agents`` counterpart. **Fix:** Use an ID from ``GET /contacts``.
   * - ``ADDRESS_ALREADY_CLAIMED``
     - 409
     - The address belongs to another contact. Fired by ``POST /contact_addresses/{id}/claim`` and its ``/service_agents`` counterpart. **Fix:** Send ``force`` as ``true`` to ``POST /contact_addresses/{id}/claim`` to move it. The ``/service_agents`` counterpart does not accept ``force``.
   * - ``INVALID_FILTER``
     - 400
     - The number of filters is wrong. Fired by ``GET /contact_interactions``, ``GET /contact_peer_events`` and their ``/service_agents`` counterparts. **Fix:** Send one filter: ``contact_id``, ``peer_type`` with ``peer_target``, or, for interactions, ``address_id``.
   * - ``CONTACT_HAS_NO_ADDRESSES``
     - 400
     - The contact in ``contact_id`` has no address to search for. Fired by ``GET /contact_interactions`` and its ``/service_agents`` counterpart. **Fix:** Add an address to the contact.
   * - ``INVALID_PAGE_TOKEN``
     - 400
     - The ``page_token`` is not valid. Fired by ``GET /service_agents/contact_stars`` and by ``GET /service_agents/contacts`` for the starred contacts. **Fix:** Send the ``next_page_token`` of the previous response.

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
     - Extension ID does not exist. Fired by ``GET /extensions/{id}``, ``PUT /extensions/{id}``, ``DELETE /extensions/{id}``, and ``POST /extensions/{id}/direct-hash-regenerate``, which refuse an extension of another customer with ``403 PERMISSION_DENIED``. Also fired by ``GET /service_agents/extensions/{id}``, where an unknown ID, a deleted extension and an extension of another customer are deliberately indistinguishable. **Fix:** Verify the ID was obtained from a recent ``GET /extensions`` (or ``GET /service_agents/extensions``) list call.

Talk Reasons
^^^^^^^^^^^^

Reasons fired by the agent-scoped talk surface (chats, channels, messages, participants, reactions) under ``/service_agents/talk_chats*``, ``/service_agents/talk_channels``, ``/service_agents/talk_messages*``, and ``/service_agents/talk_pins*``. The talk surface is internal agent collaboration only — it does not deduct balance.

.. note::

   Talk messages, SMS messages (``/messages``) and AI messages (``/aimessages``) all use the reason ``MESSAGE_NOT_FOUND``. Use the endpoint that you called to tell them apart.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``CHAT_NOT_FOUND``
     - 404
     - Chat ID does not exist. Fired by ``POST /service_agents/talk_chats/{id}/join``. The other ``/service_agents/talk_chats/{id}*`` endpoints and ``GET /service_agents/talk_messages?chat_id={chat_id}`` return ``403 PERMISSION_DENIED`` for an unknown chat, the same as for a chat that you cannot access. **Fix:** Verify the ID was obtained from a recent ``GET /service_agents/talk_chats`` or ``GET /service_agents/talk_channels`` list call.
   * - ``MESSAGE_NOT_FOUND``
     - 404
     - Talk message ID does not exist. A message in a chat that you cannot access is refused with ``403 PERMISSION_DENIED`` instead. Fired by ``GET /service_agents/talk_messages/{id}``, ``DELETE /service_agents/talk_messages/{id}``, and ``POST /service_agents/talk_messages/{id}/reactions``. **Fix:** Verify the ID was obtained from a recent ``GET /service_agents/talk_messages?chat_id={chat_id}`` list call.
   * - ``MESSAGE_DELETED``
     - 409
     - The talk message was deleted and takes no reaction. Fired by ``POST /service_agents/talk_messages/{id}/reactions``. **Fix:** Refresh the message list and do not offer reactions on a message that has a ``tm_delete`` value.
   * - ``PIN_NOT_FOUND``
     - 404
     - The pin was not found. Fired by ``DELETE /service_agents/talk_pins/{id}``. **Fix:** Use an ID from ``GET /service_agents/talk_pins``.

Contact Case Reasons
^^^^^^^^^^^^^^^^^^^^

Reasons fired by contact case endpoints (``/contact_cases*`` and the ``/service_agents/contact_cases*`` agent-surface counterparts). The Message Reasons also apply to ``POST /contact_cases/{id}/messages``.

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``CASE_CLOSED``
     - 409
     - The case is closed. Fired by ``POST /contact_cases/{id}/messages`` and by the ``assign`` and ``unassign`` endpoints. **Fix:** Call ``POST /contact_cases/{id}/continue`` first and use the case of its response.
   * - ``DESTINATION_NOT_ASSOCIATED``
     - 400
     - The ``destination`` is not an address of the contact of the case, or not its peer when the case has no contact. Fired by ``POST /contact_cases/{id}/messages``. **Fix:** Use an address of the case.
   * - ``SOURCE_NOT_OWNED``
     - 400
     - The ``source`` is not an active number of the customer. Fired by ``POST /contact_cases/{id}/messages``. **Fix:** Use a number from ``GET /numbers``.
   * - ``POPPY_CREATE_PATH_ONLY``
     - 400
     - The case belongs to a Poppy conversation, which takes no message here. Fired by ``POST /contact_cases/{id}/messages``. **Fix:** Use ``POST /conversations/{id}/messages``.
   * - ``CASE_NOT_CLOSED``
     - 400
     - The case is still open. Fired by ``POST /contact_cases/{id}/continue``. **Fix:** Use the open case.
   * - ``CASE_CONTINUE_FORBIDDEN``
     - 403
     - The caller is not the owner of the case and was not accepted as an admin or manager. Fired by ``POST /contact_cases/{id}/continue``. **Fix:** Use an access key, or the JWT of a customer admin or manager from ``POST /auth/login``.
   * - ``INVALID_DISPOSITION``
     - 400
     - The ``disposition`` is not ``resolved``, ``unresolved``, ``follow_up_needed``, ``spam`` or ``other``. Fired by ``POST /service_agents/contact_cases/{id}/close``. **Fix:** Send one of these values.

Interpret Reasons
^^^^^^^^^^^^^^^^^

Reasons fired by interpretation endpoints (``/interprets*`` and ``/service_agents/interprets*``).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``INTERPRET_NOT_FOUND``
     - 404
     - Interpretation ID does not exist. **Fix:** Verify the ID was obtained from a recent ``GET /interprets`` list call.
   * - ``INVALID_CALL_ID``
     - 400
     - The ``call_id`` is missing or not a valid UUID. Fired by ``POST /interprets``, ``POST /service_agents/interprets`` and ``GET /service_agents/interprets``. **Fix:** Use an ID from ``GET /calls``.
   * - ``INVALID_LANGUAGE``
     - 400
     - The ``language`` or ``peer_language`` is not supported. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** See :ref:`the supported languages <interpret-overview-supported_languages>`.
   * - ``SAME_LANGUAGE``
     - 400
     - The ``language`` and ``peer_language`` are the same. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** Send two different languages.
   * - ``INVALID_DIRECTION``
     - 400
     - The ``direction`` is not ``in``, ``out`` or ``both``. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** Send one of these values.
   * - ``INVALID_PROVIDER``
     - 400
     - The ``provider`` is not ``elevenlabs``, ``gcp``, ``aws`` or ``piper``. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** Send one of these values.
   * - ``INVALID_STT_PROVIDER``
     - 400
     - The ``stt_provider`` is not ``gcp``, ``aws`` or ``moonshine``. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** Send one of these values.
   * - ``INVALID_VOICE``
     - 400
     - A voice ID is not valid, does not match the language, or is not used by the ``direction``. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** See ``error.message``.
   * - ``INVALID_ATTENUATION``
     - 400
     - The ``original_attenuation_db`` is out of range. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** Use the range in ``error.message``.
   * - ``CALL_NOT_FOUND``
     - 404
     - The call or its other party was not found. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** Use an ID from ``GET /calls``.
   * - ``CALL_NOT_READY``
     - 409
     - The two parties are not connected yet. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** Start the interpretation when both calls are ``progressing``.
   * - ``NOT_TWO_PARTY``
     - 409
     - The call is not a connected call of two parties of your customer. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** Interpret only a call that connects two parties.
   * - ``ALREADY_INTERPRETING``
     - 409
     - The call already has an interpretation, or the same flow of speech is already interpreted. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** Stop the running one first.
   * - ``TOO_MANY_SESSIONS``
     - 429
     - The customer has the maximum number of running interpretations. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** Stop one, or wait until one ends.
   * - ``TRANSLATE_NOT_CONFIGURED``
     - 503
     - The translation provider is not configured. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** On a self-hosted installation, configure it. Otherwise contact support.
   * - ``START_FAILED``
     - 503
     - The interpretation could not be started and was ended. Fired by ``POST /interprets`` and ``POST /service_agents/interprets``. **Fix:** Check with ``GET /interprets`` before you send the request again.
   * - ``INTERPRET_ACTIVE``
     - 409
     - The interpretation has not ended. Fired by ``DELETE /interprets/{id}``. **Fix:** Stop it with ``POST /interprets/{id}/stop`` and wait until its ``status`` is ``ended`` or ``failed``.

Webchat Reasons
^^^^^^^^^^^^^^^

Reasons fired by webchat endpoints (``/webchat_widgets*``, ``/webchat_sessions*``, ``/webchat_messages*``).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``INVALID_THEME_CONFIG``
     - 400
     - A value of ``theme_config`` is not valid, for example a color that is not in the form ``#1a2b3c``. Fired by ``POST /webchat_widgets`` and ``PUT /webchat_widgets/{id}``. **Fix:** Correct the field named in ``error.message``.
   * - ``INVALID_WIDGET_ID``
     - 400
     - The ``widget_id`` is not a valid UUID. Fired by ``POST /webchat_sessions``. **Fix:** Use an ID from ``GET /webchat_widgets``.
   * - ``INVALID_SESSION_ID``
     - 400
     - The ``session_id`` is not a valid UUID. Fired by ``POST /webchat_messages``. **Fix:** Use the ID from the response of ``POST /webchat_sessions``.
   * - ``SESSION_ID_ALREADY_EXISTS``
     - 409
     - The direct token was already used to create a session. Fired by ``POST /webchat_sessions``. **Fix:** Continue that session, or get a new token with ``POST /auth/boot``.

Push Notification Reasons
^^^^^^^^^^^^^^^^^^^^^^^^^

Reasons fired by the push endpoints of an agent (``/service_agents/push_devices*``, ``/service_agents/me/push_settings``, ``/service_agents/me/push_mutes/{chat_id}``).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``DEVICE_NOT_FOUND``
     - 404
     - The device was not found. Fired by ``DELETE /service_agents/push_devices/{id}``. **Fix:** Use the ID from the response of ``POST /service_agents/push_devices``.
   * - ``INVALID_KIND``
     - 400
     - A key of ``kinds`` cannot be changed. Fired by ``PUT /service_agents/me/push_settings``. **Fix:** Use only the kinds that ``GET /service_agents/me/push_settings`` returns.
   * - ``CHAT_NOT_FOUND``
     - 404
     - The chat was not found. Fired by ``PUT /service_agents/me/push_mutes/{chat_id}``. **Fix:** Use an ID from ``GET /service_agents/talk_chats``.

Poppy Reasons
^^^^^^^^^^^^^

Reasons fired by Poppy endpoints (``/poppies*``) and by the conversation endpoints for a Poppy conversation. The public Poppy routes answer most errors in the format of their protocol instead (see :ref:`poppy-conversations`).

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``INVALID_FLOW_ID``
     - 400
     - A flow ID is not a valid UUID. Fired by ``POST /poppies`` and ``PUT /poppies/{id}``. **Fix:** Use an ID from ``GET /flows``, or ``null`` for no flow.
   * - ``POPPY_NAME_INVALID``
     - 400
     - The ``name`` is missing or over 255 characters. Fired by ``POST /poppies`` and ``PUT /poppies/{id}``. **Fix:** Correct the name.
   * - ``POPPY_ORGANIZATION_NAME_INVALID``
     - 400
     - The ``organization_name`` is not accepted, for example because it is over 255 characters. Fired by ``POST /poppies`` and ``PUT /poppies/{id}``. **Fix:** Correct it.
   * - ``POPPY_AGENT_DESCRIPTION_INVALID``
     - 400
     - The ``agent_description`` is not accepted, for example because it is over 1024 characters. Fired by ``POST /poppies`` and ``PUT /poppies/{id}``. **Fix:** Correct it.
   * - ``POPPY_DOMAINS_INVALID``
     - 400
     - A value of ``domains`` is not a plain host name or is listed twice, or there are more than 10. Fired by ``POST /poppies`` and ``PUT /poppies/{id}``. **Fix:** Send host names without scheme, port or path.
   * - ``POPPY_STATUS_INVALID``
     - 400
     - The ``status`` is not ``active`` or ``inactive``. Fired by ``PUT /poppies/{id}``. **Fix:** Send one of the two values.
   * - ``POPPY_BLOCKED_CLIENT_IDS_INVALID``
     - 400
     - A blocked client ID is empty, over 512 characters or listed twice, or there are more than 100. Fired by ``PUT /poppies/{id}``. **Fix:** Correct the list.
   * - ``POPPY_SIGN_IN_METHOD_CONFLICT``
     - 400
     - The request turns sign-in off and a method on, or creates a Poppy with sign-in on and every method off. Fired by ``POST /poppies`` and ``PUT /poppies/{id}``. **Fix:** Send settings that agree.
   * - ``POPPY_SIGN_IN_SOURCE_REQUIRED``
     - 400
     - Phone sign-in needs a source number. Fired by ``POST /poppies`` and ``PUT /poppies/{id}``. **Fix:** Send ``sign_in_source_number``.
   * - ``SOURCE_NOT_OWNED``
     - 400
     - The ``sign_in_source_number`` is not an active normal number of the customer in E.164 format. Fired by ``POST /poppies`` and ``PUT /poppies/{id}``. **Fix:** Use a number from ``GET /numbers``.
   * - ``POPPY_SIGN_IN_SCOPES_INVALID``
     - 400
     - A sign-in scope is not accepted, or there are more than 50. Fired by ``PUT /poppies/{id}``. **Fix:** See ``error.message`` for the rules.
   * - ``POPPY_SIGN_IN_DAILY_SEND_LIMIT_INVALID``
     - 400
     - The daily send limit is not between 1 and 1000. Fired by ``PUT /poppies/{id}``. **Fix:** Send a value in the range.
   * - ``POPPY_SIGN_IN_NOT_CONFIGURED``
     - 409
     - Sign-in is not available on this deployment. Fired by ``POST /poppies``, ``PUT /poppies/{id}`` and ``POST /poppies/{id}/signing_key_rotate``. **Fix:** Leave sign-in off.
   * - ``POPPY_SIGNING_KEY_NOT_FOUND``
     - 409
     - The Poppy has no signing key. Fired by ``POST /poppies/{id}/signing_key_rotate``. **Fix:** Turn sign-in on first.
   * - ``POPPY_SIGNING_KEY_LIMIT``
     - 409
     - The Poppy has the maximum number of signing keys. Fired by ``POST /poppies/{id}/signing_key_rotate``. **Fix:** Send ``revoke_previous`` as ``true``, or wait until earlier keys are removed.
   * - ``POPPY_UPDATE_CONFLICT``
     - 503
     - The Poppy was changed at the same time. Fired by ``PUT /poppies/{id}``. **Fix:** Read the Poppy and send the update again.
   * - ``POPPY_PAGE_TOKEN_INVALID``
     - 400
     - The ``page_token`` is not valid. Fired by ``GET /poppies``. **Fix:** Send the ``next_page_token`` of the previous response.
   * - ``POPPY_DOMAIN_NOT_FOUND``
     - 400
     - The ``{domain}`` is not a domain of the Poppy. Fired by ``GET /poppies/{id}/domains/{domain}/documents*``. **Fix:** Use a value of ``domains``.
   * - ``POPPY_ISSUER_UNAVAILABLE``
     - 409
     - The public Poppy address of the deployment cannot be used in the documents. Fired by ``GET /poppies/{id}/domains/{domain}/documents*``. **Fix:** On a self-hosted installation, correct the public address. Otherwise contact support.
   * - ``POPPY_DATA_NOT_READY``
     - 503
     - Poppy is not available yet. Fired by the ``/poppies*`` endpoints. **Fix:** Send the request again later.
   * - ``SERVICE_BUSY``
     - 503
     - The service has too many open requests. Fired by the public conversation routes with a ``Retry-After`` header. **Fix:** Wait for that time and send the request with the same request ID.
   * - ``POPPY_TEXT_REQUIRED``
     - 400
     - The message has no text. Fired by ``POST /conversations/{id}/messages`` and its ``/service_agents`` counterpart. **Fix:** Send a ``text``.
   * - ``POPPY_CONVERSATION_CLOSED``
     - 409
     - The Poppy conversation is closed. Fired by ``POST /conversations/{id}/messages`` and its ``/service_agents`` counterpart, and by ``PUT /conversations/{id}``. **Fix:** Do not send to it or assign it.
   * - ``POPPY_CONVERSATION_NOT_FOUND``
     - 404
     - The state of the Poppy conversation was not found. Fired by ``POST /conversations/{id}/messages`` and its ``/service_agents`` counterpart, and by ``PUT /conversations/{id}``. **Fix:** Check the ID with ``GET /conversations``.
   * - ``POPPY_OWNER_CHANGE_UNSUPPORTED``
     - 409
     - The ``owner_type`` of a Poppy conversation was sent without an ``owner_id``. Fired by ``PUT /conversations/{id}``. **Fix:** Send ``owner_id``.
   * - ``POPPY_INTERNAL``
     - 500
     - The Poppy conversation could not be changed. Fired by ``POST /conversations/{id}/messages`` and its ``/service_agents`` counterpart, by ``PUT /conversations/{id}`` and by the public conversation routes. **Fix:** Read the conversation before you send the request again.

Timeline Reasons
^^^^^^^^^^^^^^^^

Reasons fired by the timeline gateway endpoints: ``GET /aggregated-events``, ``GET /timelines/{resource_type}/{resource_id}/events``, ``GET /timelines/calls/{call_id}/sip-analysis``, and ``GET /timelines/calls/{call_id}/pcap``. These endpoints do not yet emit timeline-specific not-found reasons of their own — generic not-found, permission, and validation conditions surface as the cross-cutting reasons (``RESOURCE_NOT_FOUND``, ``PERMISSION_DENIED``, ``INVALID_ARGUMENT``, ``INTERNAL``) documented in the Generic / Cross-cutting Reasons table above.

A malformed UUID in a path or query parameter of these endpoints returns ``INVALID_REQUEST_PARAMETER``. The resource-events endpoint also returns the following reason:

.. list-table::
   :header-rows: 1
   :widths: 35 10 55

   * - Reason
     - HTTP
     - Cause → Fix
   * - ``INVALID_RESOURCE_TYPE``
     - 400
     - The ``{resource_type}`` path parameter on ``GET /timelines/{resource_type}/{resource_id}/events`` is not a recognized resource-type enum value. **Fix:** Use one of the documented resource-type enum values.
