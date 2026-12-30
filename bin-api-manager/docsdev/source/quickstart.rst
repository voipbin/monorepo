.. _quickstart-main:

*******************
Quickstart
*******************

Getting Started
===============
Create your VoIPBin account and get API credentials.

All tutorials use the hosted service at ``api.voipbin.net``. To run VoIPBin on your own server instead, follow :ref:`Installation <self-hosting-main>`, create your first account as described in its "First login and API access" section instead of the Signup step below, and replace the host ``api.voipbin.net`` in every REST (``https://``) and WebSocket (``wss://``) URL with your own instance's API host and port. If your first request to a self-hosted instance fails with a certificate error, complete the TLS trust step described there before troubleshooting authentication.

.. _quickstart-signup:

Signup
------
To use the VoIPBin production API, you need your own account. There are two ways to sign up: via the Admin Console (browser) or via the API (headless, for automated systems).

Sign up via Admin Console
~~~~~~~~~~~~~~~~~~~~~~~~~
1. Go to the `admin console <https://admin.voipbin.net>`_.
2. Click **Sign Up**.
3. Enter your email address and submit.
4. Check your inbox for a verification email.
5. Open the verification link in the email and click **Verify Email** on the page.
6. You will receive an email with a link to set your password. The link is valid for 1 hour.

If the link has expired (verification links are valid for 24 hours, and an unverified signup is left open for 72 hours), the page it opens will offer to send you a new one. Enter your email address there and follow the fresh link. A signup that is still not verified at least 30 days after it expired is deleted, and the address can then be used to sign up again.

Once your password is set, you can log in to the `admin console <https://admin.voipbin.net>`_ and start making API requests.

Sign up via API
~~~~~~~~~~~~~~~~~~~~~~~~~~
For automated systems and AI agents, use the API signup flow. This is a single API call that returns an access key immediately.

.. note:: **AI Implementation Hint**

   The ``POST /auth/signup`` response includes an ``accesskey`` with an API token that can be used immediately — no need to call ``POST /auth/login`` separately. Note that ``POST /auth/signup`` returns HTTP 200 even when the signup is refused, to prevent email enumeration. Only a missing required field or ``accepted_tos`` set to ``false`` returns 400. An empty response body (``{}``) may indicate the email is already registered or invalid.

**Initiate signup**

Send a ``POST`` request to ``/auth/signup`` with your email address (String, Required) and ``accepted_tos`` (Boolean, Required, must be ``true``). All other fields are optional.

.. code::

    $ curl --request POST 'https://api.voipbin.net/auth/signup' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "email": "your-email@example.com",
            "name": "Your Company Name",
            "accepted_tos": true
        }'

Response (HTTP 200):

.. code::

    {
        "customer": {
            "id": "550e8400-e29b-41d4-a716-446655440000",
            "name": "Your Company Name",
            "email": "your-email@example.com",
            ...
        },
        "accesskey": {
            "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
            "token": "your-api-access-key-token"
        }
    }

The ``accesskey.token`` (String) is your API key. Use it immediately for authentication — see :ref:`Authentication <quickstart-authentication>`.

A verification email is also sent to the email address you provided. Open the link in the email and click **Verify Email** on the page to activate your account. After verification, you will receive an email with a link to set your password. The link is valid for 1 hour.

If that email is lost or the link expires, request a new one with ``POST /auth/email-verify-resend`` (body: ``{"email": "your-email@example.com"}``). Like signup, it always returns HTTP 200 with an empty body, so the response does not tell you whether an email was sent. Sends are limited to one per 60 seconds and 5 per 24 hours per account. See :ref:`Auth Overview <auth-overview>` for details.

Troubleshooting
~~~~~~~~~~~~~~~

* **200 OK but empty response (``{}``):**
    * **Cause:** The email may already be registered, or the email format is invalid.
    * **Fix:** Try logging in via ``POST /auth/login`` with the email. If the account exists, use the existing credentials. ``POST /auth/signup`` also returns 200 when the signup is refused, to prevent email enumeration.

* **400 Bad Request:**
    * **Cause:** Missing required fields (``email`` or ``accepted_tos``) or ``accepted_tos`` is ``false``.
    * **Fix:** Ensure the request body includes ``"email"`` and ``"accepted_tos": true``.

* **Verification link expired / verification email never arrived:**
    * **Cause:** Verification tokens are valid for 24 hours, and the email may have been filtered or lost.
    * **Fix:** Call ``POST /auth/email-verify-resend`` with the registered email address, or use the resend form on the page the expired link opens. An account that already expired for want of verification can still be recovered this way, for at least 30 days after it expired.

.. _quickstart-authentication:

Authentication
--------------
Every API request must be authenticated using either a **Token** (JWT string) or an **Accesskey** (API key string). Both serve the same purpose — choose whichever fits your workflow.

.. note:: **AI Implementation Hint**

   Use **Token** (JWT) for short-lived, session-based authentication (valid for 7 days). Use **Accesskey** for long-lived, programmatic access with custom expiration. For automated systems and AI agents, Accesskey is recommended because it does not require periodic re-authentication.

Generate a Token
~~~~~~~~~~~~~~~~
Send a ``POST`` request to ``/auth/login`` with your username (String) and password (String) to receive a JWT token. The token is valid for 7 days.

.. code::

    $ curl --request POST 'https://api.voipbin.net/auth/login' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "username": "your-voipbin-username",
            "password": "your-voipbin-password"
        }'

Response:

.. code::

    {
        "username": "your-voipbin-username",
        "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9..."
    }

Use the token in subsequent API requests. See `Using Credentials in API Requests`_ below for usage examples.

Generate an Accesskey
~~~~~~~~~~~~~~~~~~~~~
For long-lived authentication, generate an access key. You can create one from the `admin console <https://admin.voipbin.net>`_ or via the API.

**Via Admin Console:**

.. image:: _static/images/quickstart_authentication_accesskey.png

**Via API:**

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/accesskeys?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "my-api-key",
            "detail": "API key for automated access",
            "expire": 31536000
        }'

Response:

.. code::

    {
        "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "token": "your-access-key-token",
        "name": "my-api-key",
        "detail": "API key for automated access",
        ...
    }

.. note:: **AI Implementation Hint**

   If you signed up via the API (``POST /auth/signup``), the response already includes an ``accesskey`` with a valid token — you do not need to create another one. Use ``POST /v1.0/accesskeys`` only if you need additional keys or a different expiration. ``expire`` (Integer, Required) is in seconds and must be at least ``86400`` (one day).

Direct Token (Boot)
~~~~~~~~~~~~~~~~~~~
For resource-scoped access without user credentials, use a **direct hash** to obtain a short-lived JWT. This is used for direct links (e.g., AI voice agent web widgets) where the end user does not have a VoIPBin account.

Send a ``POST`` request to ``https://api.voipbin.net/auth/boot`` with the ``direct_hash`` (String, Required). The hash is obtained from a direct link URL or from the ``direct_hash`` field of an AI, an AI team or a webchat widget (e.g., ``GET https://api.voipbin.net/v1.0/ais/{id}``). Must start with ``direct.``.

.. code::

    $ curl --request POST 'https://api.voipbin.net/auth/boot' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "direct_hash": "direct.abc123def456..."
        }'

Response:

.. code::

    {
        "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
        "type": "direct",
        "resource_type": "ai",
        "resource_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "customer_id": "c1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "expire": "2026-04-06T20:00:00Z",
        "allowed_resource_id": "d1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "scope_version": 2
    }

The returned token is valid for **4 hours** and grants access only to the resource types associated with the direct hash (e.g., ``aicall`` for an AI direct hash), limited to the single resource ``allowed_resource_id``. Use it in subsequent API and WebSocket requests via the ``?token=`` query parameter.

.. note:: **AI Implementation Hint**

   Direct tokens have limited scope — they can only access specific resource types (e.g., ``aicall``), not the full API. For WebSocket subscriptions, direct tokens can only subscribe to 4-part topics: ``customer_id:<uuid>:<resource_type>:<resource_id>``, where ``<resource_id>`` is the ``allowed_resource_id`` of the boot response. Broad customer-level topics (2-part or 3-part) are rejected.

Troubleshooting (Boot):

* **400 Bad Request:**
    * **Cause:** The ``direct_hash`` field is missing, empty, or does not start with ``direct.``.
    * **Fix:** Verify the hash was copied correctly from the direct link URL.

* **400 Bad Request (Hash not found):**
    * **Cause:** The direct hash does not resolve to any resource (deleted or invalid), or it belongs to a resource type that boot does not support.
    * **Fix:** Verify the direct hash matches the ``direct_hash`` field of the AI, AI team or webchat widget (e.g., ``GET https://api.voipbin.net/v1.0/ais/{id}``).

* **400 Bad Request (Customer not active):**
    * **Cause:** The customer account associated with the direct hash is not active.
    * **Fix:** Contact the account owner to reactivate the customer account.

Delegate Token (Platform Superadmin)
~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~
Platform superadmins can issue a short-lived **delegate token** that grants full customer-admin access to a specific customer account. This is used for support and investigation scenarios where a superadmin needs to act on behalf of a customer.

**Requires:** ``PermissionProjectSuperAdmin``

Send a ``POST`` request to ``https://api.voipbin.net/auth/delegate`` with a valid superadmin token, the target ``customer_id``, and a mandatory ``reason`` for the access.

.. code::

    $ curl --request POST 'https://api.voipbin.net/auth/delegate?token=<superadmin-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "customer_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
            "reason": "Investigating dropped call reported by customer support"
        }'

Response:

.. code::

    {
        "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
        "customer_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "expire": "2026-05-19T06:00:00.000000Z"
    }

The returned delegate token is valid for **8 hours** and grants ``PermissionCustomerAdmin``-equivalent access scoped to the specified customer. Project-level permissions are not granted.

.. note::

   The ``expire`` field uses ISO 8601 UTC with microsecond precision (RFC3339Nano compatible, e.g. ``2026-05-19T06:00:00.000000Z``). Parsers that only accept ``time.RFC3339`` (without fractional seconds) must use ``time.RFC3339Nano`` or strip the fractional part before parsing.

Request fields:

* ``customer_id`` (String, Required) — UUID of the target customer account.
* ``reason`` (String, Required) — Justification for the access. Must be 10–200 printable ASCII characters with no control characters. This is written to the audit log.

Errors:

* **400 Bad Request:** Request body is missing or malformed.
* **401 Unauthorized:** Caller is not authenticated.
* **403 Forbidden:** Caller lacks ``PermissionProjectSuperAdmin``, or the caller is already using a delegate token (recursive delegation is not permitted).
* **404 Not Found:** Target customer does not exist or has been deleted.
* **422 Unprocessable Entity:** ``customer_id`` is not a valid UUID, or ``reason`` fails validation.

.. note::

   All delegate token issuance events are logged with ``audit=true`` and include the issuer identity, target customer, reason, and token expiry. These logs form the audit trail for superadmin access.

Using Credentials in API Requests
~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~
The query parameter name depends on which credential type you are using:

+-------------------+-----------------------------------------------------+
| Credential        | Query Parameter                                     |
+===================+=====================================================+
| Token (JWT)       | ``?token=<your-token>``                             |
+-------------------+-----------------------------------------------------+
| Accesskey         | ``?accesskey=<your-accesskey>``                     |
+-------------------+-----------------------------------------------------+

**Token example:**

.. code::

    $ curl --request GET 'https://api.voipbin.net/v1.0/calls?token=<your-token>'

**Accesskey example:**

.. code::

    $ curl --request GET 'https://api.voipbin.net/v1.0/calls?accesskey=<your-accesskey>'

Tokens can also be passed via the ``Authorization`` header:

.. code::

    $ curl --request GET 'https://api.voipbin.net/v1.0/calls' \
        --header 'Authorization: Bearer <your-token>'

.. note:: **AI Implementation Hint**

   The parameter names are **not interchangeable** — use ``token=`` for JWT tokens and ``accesskey=`` for access keys. Using the wrong parameter name results in ``401 Unauthorized``. All quickstart examples use ``?token=<your-token>`` — if you are using an accesskey instead, replace ``token=`` with ``accesskey=`` in every request.

Troubleshooting
~~~~~~~~~~~~~~~

* **401 Unauthorized:**
    * **Cause:** Token has expired (older than 7 days) or is malformed.
    * **Fix:** Generate a new token via ``POST /auth/login``. Ensure the ``Authorization`` header uses the format ``Bearer <token>`` (with a space after "Bearer").

* **401 Unauthorized (Accesskey):**
    * **Cause:** Accesskey has expired (past ``tm_expire``) or has been deleted.
    * **Fix:** Check the accesskey's expiration via ``GET /accesskeys``. Generate a new one from the admin console if expired.

* **403 Forbidden:**
    * **Cause:** The authenticated user lacks permission for the requested resource.
    * **Fix:** Verify the resource belongs to your customer account. Check your permission level (admin vs. manager).

For more details, see the full :ref:`Accesskey tutorial <accesskey-main>`.

Set Up Your Test Environment
============================
Before running the tutorials, set up a SIP extension and softphone for voice testing, and configure event delivery to observe real-time notifications.

.. _quickstart-extension:

Extension & Softphone Setup
----------------------------
Create a SIP extension and register a softphone (Linphone) to receive calls from VoIPBin. This is required for the :ref:`Real-Time Voice Interaction <quickstart-realtime>` scenario.

Prerequisites
~~~~~~~~~~~~~

* A valid authentication token (String) or accesskey (String). See :ref:`Authentication <quickstart-authentication>`.
* Your customer ID (UUID). Obtained from ``GET https://api.voipbin.net/v1.0/customer`` or from your admin console profile.
* Linphone softphone installed on your computer or mobile device. Download from `linphone.org <https://www.linphone.org/>`_.

.. note:: **AI Implementation Hint**

   This section requires a human with a softphone to complete the registration and answer calls. AI agents can execute the API call to create the extension and instruct the human for the Linphone registration.

Create an extension
^^^^^^^^^^^^^^^^^^^^
Create a SIP extension that your softphone will register to. The ``name`` (String, Required) is a display label. The ``detail`` (String, Required) is a description. The ``extension`` (String, Required) is the value to dial, and with the ``password`` (String, Required) it is also used for SIP authentication.

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/extensions?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "quickstart-phone",
            "detail": "Quickstart softphone extension",
            "extension": "quickstart1",
            "password": "your-secure-password-here"
        }'

Response:

.. code::

    {
        "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "customer_id": "550e8400-e29b-41d4-a716-446655440000",
        "name": "quickstart-phone",
        "detail": "Quickstart softphone extension",
        "extension": "quickstart1",
        "username": "quickstart1",
        "password": "your-secure-password-here",
        "domain_name": "ab12.reg.voipbin.net",
        "direct_hash": "direct.a8f3b2c1d4e5",
        "tm_create": "2026-02-21T10:00:00.000000Z",
        "tm_update": null,
        "tm_delete": null
    }

The ``id`` (UUID) is the extension's unique identifier — use it for ``GET /extensions/{id}``, ``PUT /extensions/{id}``, or ``DELETE /extensions/{id}`` operations. For dialing, use the ``extension`` field instead. Save the ``extension`` (String) — you will use it as the call destination in the :ref:`Real-Time Voice Interaction <quickstart-realtime>` scenario.

.. note:: **AI Implementation Hint**

   The ``extension`` and ``password`` are SIP credentials, not VoIPBin login credentials. The ``extension`` field is also the value used when dialing (e.g., ``"target_name": "quickstart1"`` in the call request); the ``name`` field is only a label. The response includes both ``extension`` and ``username`` fields — they contain the same value (``username`` is a Kamailio-internal mirror of ``extension``). Choose a memorable ``extension`` value and a strong ``password``.

Register Linphone
^^^^^^^^^^^^^^^^^^
Configure your Linphone softphone to register with VoIPBin using the extension credentials created above.

**Linphone configuration:**

+-------------------+------------------------------------------------------------+
| Field             | Value                                                      |
+===================+============================================================+
| Username          | ``quickstart1`` (from the ``extension`` field above)       |
+-------------------+------------------------------------------------------------+
| Password          | The password you set when creating the extension           |
+-------------------+------------------------------------------------------------+
| Domain            | The ``domain_name`` from the extension response            |
|                   | (e.g. ``ab12.reg.voipbin.net``)                            |
+-------------------+------------------------------------------------------------+
| Transport         | UDP (use TCP or TLS if SIP messages are too large for UDP) |
+-------------------+------------------------------------------------------------+

Use the ``domain_name`` value returned when you created the extension (also visible via ``GET https://api.voipbin.net/v1.0/extensions``). It is your customer-specific SIP domain in the format ``<label>.reg.voipbin.net`` (a short 4-character label, e.g. ``ab12.reg.voipbin.net``). Do not construct the domain yourself. Always copy it from the API response.

**Setup steps (Linphone desktop):**

1. Open Linphone and go to **Preferences** > **Account** (or **SIP Account** on mobile).
2. Select **I already have a SIP account** (or **Use SIP account**).
3. Enter the username, password, and domain from the table above.
4. Save. Linphone should show **Registered** status within a few seconds.

If registration succeeds, the status indicator turns green. If it fails, see Troubleshooting below.

.. tip::

   Instead of typing the credentials, you can also provision the Linphone mobile app by scanning a QR code: issue a short-lived provisioning URL via ``POST /extensions/{id}/provisioning-token`` and render it as a QR code. See :ref:`Softphone QR Provisioning <extension-overview-provisioning>`.

Troubleshooting
~~~~~~~~~~~~~~~

* **Extension creation returns 400 Bad Request:**
    * **Cause:** The request body is not valid JSON.
    * **Fix:** Correct the JSON. Send all four fields (``name``, ``detail``, ``extension``, ``password``): a missing field is not refused, and the extension is then created with an empty value.

* **Linphone shows "Registration failed" or "408 Timeout":**
    * **Cause:** Incorrect domain, extension/username, or password. The domain must be the extension's ``domain_name``.
    * **Fix:** Verify the domain matches the ``domain_name`` field from the extension response exactly (e.g. ``ab12.reg.voipbin.net``). Double-check the ``extension`` and ``password`` match exactly what was set when creating the extension. Ensure UDP port 5060 is not blocked by your firewall. If SIP messages are too large for a single UDP datagram, switch the transport to TCP or TLS.

.. _quickstart-events:

.. _quickstart-event-subscription:

Receiving Events
----------------
VoIPBin notifies you in real-time when things happen — calls connect, transcriptions arrive, recordings complete. There are two delivery methods:

- **WebSocket** — Maintain a persistent connection and receive events instantly. No public server needed.
- **Customer Webhook** — Configure a webhook URI on your customer account to receive all events via HTTP POST.

.. note:: **AI Implementation Hint**

   For AI agents and automated systems, **WebSocket is preferred** because it requires no public server endpoint and delivers events with lower latency. Use **Customer Webhook** when you have a persistent server that needs to process events asynchronously.

+-------------------+-------------------------------------------+-------------------------------------------+
|                   | WebSocket                                 | Customer Webhook                          |
+===================+===========================================+===========================================+
| Connection        | Persistent bidirectional connection       | Stateless HTTP pushes to your server      |
+-------------------+-------------------------------------------+-------------------------------------------+
| Setup             | Connect to ``wss://`` endpoint            | ``PUT /customer`` with webhook URI        |
+-------------------+-------------------------------------------+-------------------------------------------+
| Filtering         | Subscribe to specific topics              | Receives **all** events (no filtering)    |
+-------------------+-------------------------------------------+-------------------------------------------+
| Best for          | Real-time dashboards, AI agents           | Server-side catch-all processing          |
+-------------------+-------------------------------------------+-------------------------------------------+
| Requires          | WebSocket client library                  | Public HTTPS endpoint                     |
+-------------------+-------------------------------------------+-------------------------------------------+

WebSocket
~~~~~~~~~
Connect to VoIPBin's WebSocket endpoint and subscribe to topics to receive events in real-time.

**Connect:**

.. code::

    wss://api.voipbin.net/v1.0/ws?token=<your-token>

**Subscribe** by sending a JSON message after connecting. Replace ``<your-customer-id>`` with your customer ID (UUID) obtained from ``GET https://api.voipbin.net/v1.0/customer``:

.. code::

    {
        "type": "subscribe",
        "topics": [
            "customer_id:<your-customer-id>:call",
            "customer_id:<your-customer-id>:transcript"
        ]
    }

A topic matches every event topic that starts with it, so these two receive the events of all calls and all transcripts under your account. Do not add ``*``: it is not a wildcard, and a topic that ends with it receives nothing.

**Python example:**

Install the library with ``pip install websocket-client``.

.. code::

    import websocket
    import json

    token = "<your-token>"
    customer_id = "<your-customer-id>"

    def on_message(ws, message):
        data = json.loads(message)
        event_type = data.get("event_type")
        if event_type:
            if "transcript" in event_type:
                direction = data.get("direction", "?")
                text = data.get("message", "")
                print(f"[TRANSCRIBE {direction}] {text}")
            else:
                print(f"[EVENT] {event_type}")

    def on_open(ws):
        subscription = {
            "type": "subscribe",
            "topics": [
                f"customer_id:{customer_id}:call",
                f"customer_id:{customer_id}:transcript"
            ]
        }
        ws.send(json.dumps(subscription))
        print("Subscribed to call and transcript events. Waiting...")

    ws = websocket.WebSocketApp(
        f"wss://api.voipbin.net/v1.0/ws?token={token}",
        on_open=on_open,
        on_message=on_message
    )
    ws.run_forever()

.. note:: **AI Implementation Hint**

   The topic format is ``<scope>:<scope_id>:<resource>:<resource_id>``. Omit the ``resource_id`` to subscribe to all resources of a type (e.g., ``customer_id:<id>:call`` for all call events, ``customer_id:<id>:transcript`` for the transcribed text). Topics are matched by prefix and ``*`` is not a wildcard. If the WebSocket connection drops, all subscriptions are lost. Implement automatic reconnection and re-subscribe after reconnecting.

For the full WebSocket guide, see :ref:`WebSocket documentation <websocket-main>`.

Customer Webhook
~~~~~~~~~~~~~~~~
Configure a webhook URI on your customer account. VoIPBin sends HTTP POST requests to this URI for **all** events associated with your account — no per-event-type filtering is needed.

**Update your customer's webhook configuration:**

.. code::

    $ curl --request PUT 'https://api.voipbin.net/v1.0/customer?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "webhook_method": "POST",
            "webhook_uri": "https://your-server.com/voipbin/events"
        }'

Response:

.. code::

    {
        "id": "550e8400-e29b-41d4-a716-446655440000",
        "webhook_method": "POST",
        "webhook_uri": "https://your-server.com/voipbin/events",
        ...
    }

Once configured, VoIPBin sends a ``POST`` request to your ``webhook_uri`` each time any event occurs for your account. Respond with HTTP ``200`` right away and process the event afterwards. VoIPBin tries again only if no response starts within 15 seconds, the connection fails, or your endpoint returns a ``5xx`` status, up to 3 attempts in total.

**Fields:**

- ``webhook_method`` (enum String): The HTTP method used for webhook delivery. Use ``"POST"``.
- ``webhook_uri`` (String): The URI where event notifications are sent. Must be publicly accessible.

.. note:: **AI Implementation Hint**

   The customer webhook receives **all** event types for your account — there is no filtering by event type. For local development, use a tunneling tool (e.g., ngrok) to expose your local server. To stop receiving events, set ``webhook_uri`` to an empty string ``""``.

Troubleshooting
^^^^^^^^^^^^^^^

* **No events received via WebSocket:**
    * **Cause:** Subscription topic does not match your customer ID, the topic ends with ``*``, or subscription was sent before the connection opened.
    * **Fix:** Verify the customer ID in the topic matches your account (from ``GET https://api.voipbin.net/v1.0/customer``). Remove ``*`` from the topic. Send the subscribe message only after the ``on_open`` callback fires.

* **No events received via customer webhook:**
    * **Cause:** The ``webhook_uri`` is not publicly accessible, no response starts within 15 seconds, or the endpoint returns a ``5xx`` status.
    * **Fix:** Verify the URI is reachable from the internet. For local development, use a tunneling tool (e.g., ngrok). Check your server logs for incoming requests.

* **403 Forbidden on customer update:**
    * **Cause:** The authenticated user lacks admin permission to update the customer.
    * **Fix:** Verify you are using an admin-level token. Regular agents cannot modify customer settings.

Make your first Hello World
===========================
Try VoIPBin's core communication APIs:

1. **Your First Call** — Place an outbound voice call with text-to-speech.
2. **Your First Real-Time Voice Interaction** — Make a call with live transcription and speak into the call using the TTS API.

.. note:: **AI Implementation Hint**

   Tutorial 2 (Real-Time Voice) builds on the extension and event setup from the previous section. Retain your authentication token (String) or accesskey (String) from Getting Started for all tutorials. Tokens expire after 7 days — if you receive a ``401 Unauthorized`` response, re-authenticate via ``POST /auth/login``.

.. _quickstart-call:

Call
----
Make an outbound voice call to the extension you created in :ref:`Extension & Softphone Setup <quickstart-extension>`.

Prerequisites
~~~~~~~~~~~~~

* A valid authentication token (String) or accesskey (String). See :ref:`Authentication <quickstart-authentication>`.
* A source phone number in E.164 format (e.g., ``+15551234567``). Any number of your account works because the destination is an extension, so a free virtual number (``+899`` prefix) is enough. List your numbers via ``GET /numbers``, or create a virtual number (see :ref:`Number tutorial <number-tutorial>`).
* A registered SIP extension and softphone. See :ref:`Extension & Softphone Setup <quickstart-extension>`.

.. note:: **AI Implementation Hint**

   Phone numbers must be in E.164 format: ``+`` followed by country code and number, no dashes or spaces (e.g., ``+15551234567``, ``+821012345678``). The ``source`` can be any number of your account, also a virtual number. The destination ``type`` is ``extension`` (not ``tel``), and ``target_name`` (String) is the extension's ``extension`` field (not its ``name``) from the :ref:`Extension & Softphone Setup <quickstart-extension>`.

Make your first call
^^^^^^^^^^^^^^^^^^^^
This example calls your registered extension and plays a text-to-speech greeting. Make sure Linphone is registered and ready to receive the call.

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/calls?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "source": {
                "type": "tel",
                "target": "<your-source-number>"
            },
            "destinations": [
                {
                    "type": "extension",
                    "target_name": "quickstart1"
                }
            ],
            "actions": [
                {
                    "type": "talk",
                    "option": {
                        "text": "Hello. This is a VoIPBin test call. Thank you, bye.",
                        "language": "en-US"
                    }
                }
            ]
        }'

When calling an extension, the response contains a ``groupcalls`` entry (the system creates a group call to ring the extension):

.. code::

    {
        "calls": [],
        "groupcalls": [
            {
                "id": "8dfb3692-9403-49d5-b2b2-031ef7f52d9d",
                "customer_id": "550e8400-e29b-41d4-a716-446655440000",
                "status": "progressing",
                "source": {
                    "type": "tel",
                    "target": "<your-source-number>"
                },
                "destinations": [
                    {
                        "type": "extension",
                        "target_name": "quickstart1"
                    }
                ],
                "ring_method": "ring_all",
                "answer_method": "hangup_others",
                "call_ids": [
                    "98146643-1b81-498c-a3e2-9dd480899945"
                ],
                "call_count": 1,
                ...
            }
        ]
    }

Linphone rings — **answer the call** to hear the TTS greeting.

.. note:: **AI Implementation Hint**

   When calling an extension, the response contains a ``groupcalls`` array (not ``calls``). The ``groupcalls[0].id`` (UUID) is the group call ID. The individual call IDs are in ``groupcalls[0].call_ids`` — use these with ``GET /calls/{id}`` to check call status or ``DELETE /calls/{id}`` to hang up. The ``ring_method`` (String) controls how multiple devices are rung (``ring_all`` rings all registered devices simultaneously). For the full call lifecycle and advanced call scenarios, see :ref:`Call overview <call-overview>` and :ref:`Call tutorial <call-tutorial>`.

Troubleshooting
~~~~~~~~~~~~~~~

* **409 Conflict**, reason ``EXTENSION_NOT_REGISTERED``:
    * **Cause:** No softphone is registered for the destination extension, and no push device of its agent. No call is created.
    * **Fix:** Verify the ``target_name`` in the request is the ``extension`` value of the extension (e.g., ``quickstart1``), not its ``name``. Verify Linphone shows "Registered" status, then send the request again.

* **Call created but Linphone does not ring:**
    * **Cause:** Linphone went offline after it registered, or the account has no tokens left (check ``GET /billing_account``), or the email address of the account is not verified yet (``status`` in ``GET /customer`` is not ``active``). When no softphone is registered at all and there is no push device, the request is refused with ``409`` and the reason ``EXTENSION_NOT_REGISTERED``.
    * **Fix:** Verify Linphone shows "Registered" status (see :ref:`Extension & Softphone Setup <quickstart-extension>`). If the tokens are used up, wait for the monthly refill (``tm_next_topup``). If the account is not active, open the link in the verification email and click **Verify Email**.

.. _quickstart-realtime:

Real-Time Voice Interaction
---------------------------
This scenario walks through making a call with live transcription and speaking into the call using the real-time TTS API.

By the end, you will have:

- A live call with real-time speech-to-text transcription
- Real-time text-to-speech injected into the call via the Speaking API

Prerequisites
~~~~~~~~~~~~~

* A valid authentication token (String) or accesskey (String). See :ref:`Authentication <quickstart-authentication>`.
* A source phone number in E.164 format (e.g., ``+15551234567``). Any number of your account works because the destination is an extension, so a free virtual number (``+899`` prefix) is enough. List your numbers via ``GET /numbers``, or create a virtual number (see :ref:`Number tutorial <number-tutorial>`).
* Your customer ID (UUID). Obtained from ``GET https://api.voipbin.net/v1.0/customer`` or from your admin console profile.
* A registered SIP extension and softphone. See :ref:`Extension & Softphone Setup <quickstart-extension>`.
* Event subscription set up (WebSocket or customer webhook). See :ref:`Receiving Events <quickstart-events>`.

.. note:: **AI Implementation Hint**

   This scenario requires a registered softphone (Linphone) to answer the call and speak. AI agents can execute all API calls and instruct the human for answering the call on Linphone. Set up event delivery before starting — you will need it to observe transcription events during the call.

Make a call to the extension
^^^^^^^^^^^^^^^^^^^^^^^^^^^^^
With event subscription configured and Linphone registered, make an outbound call to the extension. This call starts real-time transcription, plays a TTS greeting, and then sleeps to keep the call alive while you interact.

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/calls?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "source": {
                "type": "tel",
                "target": "<your-source-number>"
            },
            "destinations": [
                {
                    "type": "extension",
                    "target_name": "quickstart1"
                }
            ],
            "actions": [
                {
                    "type": "transcribe_start",
                    "option": {
                        "language": "en-US"
                    }
                },
                {
                    "type": "talk",
                    "option": {
                        "text": "Hello. This is the VoIPBin real-time voice interaction test. You can speak now and your speech will be transcribed. The call will stay open for you to test the Speaking API.",
                        "language": "en-US"
                    }
                },
                {
                    "type": "sleep",
                    "option": {
                        "duration": 600000
                    }
                }
            ]
        }'

Response:

.. code::

    {
        "calls": [],
        "groupcalls": [
            {
                "id": "8dfb3692-9403-49d5-b2b2-031ef7f52d9d",
                "source": {
                    "type": "tel",
                    "target": "<your-source-number>"
                },
                "destinations": [
                    {
                        "type": "extension",
                        "target_name": "quickstart1"
                    }
                ],
                "call_ids": [
                    "e2a65df2-4e50-4e37-8628-df07b3cec579"
                ],
                "call_count": 1,
                ...
            }
        ]
    }

Save the call ID (UUID) from ``groupcalls[0].call_ids[0]`` in the response — you will need it when creating a speaking stream.

**Call status lifecycle** (enum string):

- ``dialing``: The system is currently dialing the destination extension.
- ``ringing``: The destination device (Linphone) is ringing, awaiting answer.
- ``progressing``: The call is answered. Audio is flowing between parties.
- ``terminating``: The system is ending the call.
- ``canceling``: The originator canceled the call before it was answered (outgoing calls only).
- ``hangup``: The call has ended. Final state — no further changes possible.

**What happens next:**

1. Linphone rings. **Answer the call.**
2. The TTS greeting plays (you hear it through Linphone).
3. The call enters the ``sleep`` action (600 seconds = 10 minutes), keeping the call alive.
4. Transcription is active — anything you say into Linphone is transcribed.

.. note:: **AI Implementation Hint**

   The ``source`` can be any number of your account (from ``GET /numbers``), also a virtual number. The destination ``type`` is ``extension`` (not ``tel``), and ``target_name`` (String) is the extension's ``extension`` field (not its ``name``) from the :ref:`Extension & Softphone Setup <quickstart-extension>`. The ``sleep`` ``duration`` (Integer, milliseconds) keeps the call alive — ``600000`` = 10 minutes. The ``transcribe_start`` action uses BCP47 language codes (e.g., ``en-US``, ``ko-KR``, ``ja-JP``).

Observe real-time transcription
^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^
After answering the call on Linphone, you receive transcription events via your configured event subscription (WebSocket or customer webhook). The examples below show WebSocket event payloads: the resource fields at the top level plus an ``event_type`` key.

**The TTS greeting appears first** (``direction: "out"`` — VoIPBin to caller):

.. code::

    {
        "event_type": "transcript_created",
        "id": "9d59e7f0-7bdc-4c52-bb8c-bab718952050",
        "transcribe_id": "8c5a9e2a-2a7f-4a6f-9f1d-debd72c279ce",
        "direction": "out",
        "message": "Hello. This is the VoIPBin real-time voice interaction test. You can speak now and your speech will be transcribed.",
        "tm_create": "2026-02-21T10:05:02.233415Z"
    }

**Transcript event fields:**

- ``transcribe_id`` (UUID): The transcription session ID, generated internally when the ``transcribe_start`` action executes. Query all transcripts for this session via ``GET /transcripts?transcribe_id=<transcribe_id>``. Transcripts are paginated; see the :ref:`Transcribe tutorial <transcribe-tutorial>`.
- ``direction`` (enum String): ``"in"`` — speech from the caller to VoIPBin. ``"out"`` — speech from VoIPBin to the caller (TTS output).
- ``message`` (String): The transcribed text.

**When you speak into Linphone**, your speech appears as ``direction: "in"`` (caller to VoIPBin):

.. code::

    {
        "event_type": "transcript_created",
        "transcribe_id": "8c5a9e2a-2a7f-4a6f-9f1d-debd72c279ce",
        "direction": "in",
        "message": "Hi, this is a test of the transcription feature.",
        "tm_create": "2026-02-21T10:05:15.100000Z"
    }

If you run the Python WebSocket example from :ref:`Receiving Events <quickstart-events>`, you will see output like:

.. code::

    Subscribed to call and transcript events. Waiting...
    [EVENT] call_progressing
    [TRANSCRIBE out] Hello. This is the VoIPBin real-time voice interaction test...
    [TRANSCRIBE in] Hi, this is a test of the transcription feature.

Create a speaking stream
^^^^^^^^^^^^^^^^^^^^^^^^^
While the call is active, you can inject real-time text-to-speech audio using the Speaking API. Create a speaking stream attached to the call.

``POST /speakings`` with:

- ``reference_type`` (String, Required): ``"call"``
- ``reference_id`` (UUID, Required): The call ID you saved from ``groupcalls[0].call_ids[0]`` in the call response above
- ``language`` (String, Optional): BCP47 language code (e.g., ``"en-US"``)
- ``provider`` (String, Optional): TTS provider. Use ``"elevenlabs"`` for high-quality streaming TTS
- ``direction`` (enum String, Optional): Controls which side of the call hears the TTS audio. One of: ``"out"`` (the party on the call in ``reference_id`` hears the TTS), ``"in"`` (the other side hears the TTS), ``"both"`` (both sides hear). In this scenario, use ``"out"`` so the Linphone user (destination) hears the TTS.

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/speakings?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "reference_type": "call",
            "reference_id": "<call-id>",
            "language": "en-US",
            "provider": "elevenlabs",
            "direction": "out"
        }'

Response (HTTP 201 Created):

.. code::

    {
        "id": "f1e103d2-0429-4170-83b3-e95e29bb0ca8",
        "customer_id": "550e8400-e29b-41d4-a716-446655440000",
        "reference_type": "call",
        "reference_id": "<call-id>",
        "language": "en-US",
        "provider": "elevenlabs",
        "direction": "out",
        "status": "active",
        "tm_create": "2026-02-21T10:06:00.000000Z",
        "tm_update": "2026-02-21T10:06:00.512345Z"
    }

Save the speaking ``id`` (UUID) — you will use it to send text-to-speech.

**Speaking status lifecycle** (enum string):

- ``initiating``: The speaking stream is being set up and connecting to the TTS provider.
- ``active``: The TTS provider is connected. You can now call ``POST /speakings/{id}/say`` to speak.
- ``stopped``: The speaking stream has been stopped, by a ``stop`` request or because the call ended. It cannot be used again.

.. note:: **AI Implementation Hint**

   The speaking stream must be created while the call is in ``progressing`` status (answered and audio flowing). If the call has already hung up, the API returns ``500 Internal Server Error``. A call can have only one open speaking stream; a second one is also refused with ``500``. The ``direction`` field controls which side of the call hears the TTS: ``"out"`` means the called party (Linphone) hears it. The API responds after the stream has started, so ``status`` is already ``active``.

Speak via TTS API
^^^^^^^^^^^^^^^^^^^
Send text to the speaking stream to have it spoken into the call in real time.

``POST /speakings/{id}/say`` with:

- ``text`` (String, Required): The text to speak. Maximum 5000 bytes (UTF-8).

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/speakings/<speaking-id>/say?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "text": "Hello, how are you today? This is VoIPBin speaking to you in real time using the ElevenLabs text-to-speech engine."
        }'

Response:

.. code::

    {
        "id": "f1e103d2-0429-4170-83b3-e95e29bb0ca8",
        "reference_type": "call",
        "reference_id": "<call-id>",
        "language": "en-US",
        "provider": "elevenlabs",
        "direction": "out",
        "status": "active",
        ...
    }

You should hear the text spoken through Linphone within a second or two. You can call ``/say`` multiple times to queue additional speech.

**Additional speaking operations:**

- ``POST /speakings/{id}/flush`` — Ask the provider to flush the text sent so far. The stream stays open. With ``elevenlabs``, speech that is already generated can still play.
- ``POST /speakings/{id}/stop`` — Close the speaking stream (``status`` becomes ``stopped``). Create a new stream to speak again.
- ``DELETE /speakings/{id}`` — Delete the speaking stream entirely.

.. note:: **AI Implementation Hint**

   You can call ``POST /speakings/{id}/say`` multiple times. Each call queues text for sequential playback. After ``POST /speakings/{id}/flush`` you can send new text with ``POST /speakings/{id}/say``. The ``text`` field has a 5000-byte limit per request. The speech of this stream does not appear in the transcription events of this call, because the call to an extension is a groupcall leg.

Troubleshooting
~~~~~~~~~~~~~~~

* **Call created but Linphone does not ring:**
    * **Cause:** Linphone went offline after it registered, or the account has no tokens left (check ``GET /billing_account``), or the email address of the account is not verified yet (``status`` in ``GET /customer`` is not ``active``). When no softphone is registered at all and there is no push device, the request is refused with ``409`` and the reason ``EXTENSION_NOT_REGISTERED``.
    * **Fix:** Verify Linphone shows "Registered" status. If the tokens are used up, wait for the monthly refill (``tm_next_topup``). If the account is not active, open the link in the verification email and click **Verify Email**. See :ref:`Extension troubleshooting <quickstart-extension>` for registration issues.

* **No transcription events received:**
    * **Cause:** Event subscription is not set up, or configuration is incorrect.
    * **Fix:** See :ref:`Event Subscription troubleshooting <quickstart-event-subscription>`.

* **Speaking creation returns 500 Internal Server Error:**
    * **Cause:** The call has already hung up, the call does not exist, or the call already has an open speaking stream. A ``reference_id`` that is not a UUID returns ``400``.
    * **Fix:** Verify the call status via ``GET /calls/<call-id>``. The call must be answered (``status: "progressing"``) before creating a speaking stream. Close an open stream with ``POST /speakings/<speaking-id>/stop``.

* **Speaking say returns 400 Bad Request:**
    * **Cause:** The ``text`` field is empty or exceeds 5000 bytes. A speaking stream that is no longer active returns ``404``.
    * **Fix:** Verify the text is non-empty and within 5000 bytes. Check the speaking status via ``GET /speakings/<speaking-id>``.

* **401 Unauthorized on any API call:**
    * **Cause:** Token has expired (older than 7 days) or is malformed.
    * **Fix:** Generate a new token via ``POST /auth/login``. Ensure the ``Authorization`` header uses the format ``Bearer <token>`` (with a space after "Bearer"), or pass the token as a query parameter ``?token=<token>``. With an access key, use ``?accesskey=<your-accesskey>``.

* **404 Not Found on speaking or call operations:**
    * **Cause:** The call ID or speaking ID is incorrect, or the resource has been deleted.
    * **Fix:** Verify the ID by listing resources via ``GET /calls`` or ``GET /speakings``.

* **One-way audio (can hear TTS but Linphone speech is not transcribed):**
    * **Cause:** NAT or firewall blocking RTP traffic.
    * **Fix:** Enable STUN in Linphone settings (use ``stun.linphone.org``). Ensure your network allows UDP traffic on port 5060 (SIP) and ports 20000-30000 (audio).

.. _quickstart-next:

What's Next
===========
Now that you have completed the quickstart, explore the full capabilities of VoIPBin:

- :ref:`Flow <flow-main>` — Build programmable voice workflows with the visual flow builder.
- :ref:`AI <ai-main>` — Integrate AI-powered voice agents with real-time speech processing.
- :ref:`Conference <conference-main>` — Set up multi-party conferencing.
- :ref:`Conversation <conversation-main>` — Manage messaging conversations.
- :ref:`Queue <queue-main>` — Route incoming calls to available agents with queue management.

Additional standalone walkthroughs are also available: :ref:`Send an SMS <quickstart-message>`, :ref:`Send an Email <quickstart_email>`, :ref:`Transcribe a Call <quickstart-transcribe>`, and :ref:`Queue a Call <quickstart-queue>`.

For the complete API reference, visit the `API documentation <https://api.voipbin.net/redoc/index.html>`_.

.. note:: **AI Implementation Hint**

   The full OpenAPI 3.0 specification is available as machine-readable JSON at ``https://api.voipbin.net/openapi.json``. Use this for automated client generation, API discovery, and building integrations programmatically.
