.. _poppy-publishing:

Publishing and public routes
============================

.. note:: **AI Context**

   * **Complexity:** Low -- two read-only download endpoints for the management API, and the public routes. They take no VoIPBin credentials.
   * **Cost:** No charge.
   * **Async:** All operations are synchronous.

This page describes how to get the two documents you publish for a Poppy, and which public routes VoIPBin serves for it. Create the Poppy first (see :ref:`Poppy overview <poppy-overview>`).

Download the documents
----------------------
For every domain of a Poppy, VoIPBin generates the two documents you publish on that domain. The documents contain the issuer address of the Poppy and the organization details you configured. Download them and publish them unchanged.

.. code::

    $ curl --request GET 'https://api.voipbin.net/v1.0/poppies/550e8400-e29b-41d4-a716-446655440000/domains/www.example.com/documents?token=<your-token>'

    {
        "domain": "www.example.com",
        "poppy_json": "{ ... }\n",
        "oauth_protected_resource": "{ ... }\n"
    }

``poppy_json`` is the exact text to publish at ``/.well-known/poppy.json`` and ``oauth_protected_resource`` is the exact text to publish at ``/.well-known/oauth-protected-resource`` on the domain.

To download one document as a file with the exact bytes, name it in the path. ``name`` is ``poppy.json`` or ``oauth-protected-resource``.

.. code::

    $ curl --request GET 'https://api.voipbin.net/v1.0/poppies/550e8400-e29b-41d4-a716-446655440000/domains/www.example.com/documents/poppy.json?token=<your-token>' \
        --output poppy.json

The response has ``Content-Type: application/json; charset=utf-8``, ``Content-Disposition: attachment`` with the file name, ``Cache-Control: no-store`` and ``X-Content-Type-Options: nosniff``.

The ``domain`` must be one of the ``domains`` of the Poppy. A Poppy of another customer, a deleted Poppy and an unknown ``id`` are all answered with ``404``. Only a customer JWT with Customer Admin or Customer Manager permission can download the documents.

Besides the common errors, these reasons are returned:

* ``POPPY_DOMAIN_NOT_FOUND`` (400): the ``domain`` is not one of the domains of the Poppy.
* ``POPPY_ISSUER_UNAVAILABLE`` (409): the issuer address cannot be built from the API address of the deployment, so the documents cannot be generated.
* ``INVALID_REQUEST_PARAMETER`` (400): the ``id`` is not a UUID, the ``name`` is not one of the two names, or the ``domain`` is longer than 253 characters.

Public routes
-------------
These routes are served on the API host and take no VoIPBin credentials. Once sign-in was turned on, the token and revocation endpoints authenticate the personal agent (see below). They have no ``/v1.0`` prefix. ``{slug}`` is the slug of the Poppy.

.. list-table::
   :header-rows: 1
   :widths: 10 50 40

   * - Method
     - Path
     - Answer
   * - GET
     - ``/.well-known/oauth-authorization-server/poppies/{slug}``
     - ``200`` with the issuer metadata (RFC 8414).
   * - GET
     - ``/poppies/{slug}/jwks.json``
     - ``200`` with the public keys that sign the access tokens of the issuer.
   * - POST
     - ``/poppies/{slug}/token``
     - ``200`` with tokens, or an OAuth error answer (see below).
   * - POST
     - ``/poppies/{slug}/revoke``
     - ``200`` with an empty body, or an OAuth error answer.
   * - GET, POST
     - ``/poppies/{slug}/authorize``
     - The pages of Direct Sign-In (see :ref:`Poppy sign-in <poppy-signin>`).
   * - POST
     - ``/poppies/{slug}/device_authorization``
     - ``200`` with a device code and a user code, or an OAuth error answer.
   * - GET, POST
     - ``/poppies/{slug}/device``
     - The verification pages of Device Sign-In.
   * - GET
     - ``/.well-known/oauth-protected-resource/poppies/{slug}/conversations``
     - ``404``. The conversation endpoint publishes no metadata.

The issuer of a Poppy is ``https://<api host>/poppies/{slug}``.

The key set can hold more than one key. A new key signs as soon as the customer rotates it, so a verifier that meets an unknown ``kid`` has to read the key set again.

Issuer metadata
+++++++++++++++
.. code::

    $ curl --request GET 'https://api.voipbin.net/.well-known/oauth-authorization-server/poppies/acme-support'

    {
        "issuer": "https://api.voipbin.net/poppies/acme-support",
        "token_endpoint": "https://api.voipbin.net/poppies/acme-support/token",
        "revocation_endpoint": "https://api.voipbin.net/poppies/acme-support/revoke",
        "grant_types_supported": ["refresh_token"],
        "response_types_supported": [],
        "protected_resources": ["https://www.example.com"]
    }

``protected_resources`` lists ``https://<domain>`` for every domain of the Poppy. The metadata is served only while the domains of the Poppy are verified.

While the Poppy offers sign-in, the metadata also carries ``authorization_endpoint``, ``device_authorization_endpoint``, ``grant_types_supported`` with ``authorization_code`` and ``urn:ietf:params:oauth:grant-type:device_code``, ``response_types_supported`` ``["code"]``, ``code_challenge_methods_supported`` ``["S256"]``, ``scopes_supported``, ``authorization_response_iss_parameter_supported`` and, for the token and revocation endpoints, ``private_key_jwt`` with ``ES256`` and ``PS384``.

Changing the sign-in settings
+++++++++++++++++++++++++++++
Without sign-in, ``poppy.json`` carries ``auth.disabled`` ``true``. While the Poppy offers sign-in it carries ``disabled`` ``false``, ``scopes`` (name and description) and ``scope_hints``:

.. code::

    "auth": {
      "disabled": false,
      "issuer": "https://api.voipbin.net/poppies/acme-support",
      "scopes": {
        "orders:read": "See your orders",
        "voipbin:history": "Read your previous conversations with this company."
      },
      "scope_hints": {
        "orders:read": {"changes": "none", "personal_data": true},
        "voipbin:history": {"changes": "none", "personal_data": true}
      }
    }

Download the document again after you turn sign-in on or off or edit a scope, and publish it. The domain check does not compare ``auth.disabled``, ``auth.scopes`` and ``auth.scope_hints``, so your Poppy stays verified until you do. What a sign-in allows is decided by the settings of the Poppy, not by the published document.

Token and revocation endpoints
++++++++++++++++++++++++++++++
Both endpoints take a form body (``Content-Type: application/x-www-form-urlencoded``, at most 8 KiB). Values in the URL query are ignored. An error is answered with ``{"error": "<code>"}``.

A Poppy on which sign-in was never turned on has issued no token, and asks for no client authentication:

* The token endpoint answers ``400``: ``invalid_grant`` for ``grant_type=refresh_token``, ``unsupported_grant_type`` for any other grant, and ``invalid_request`` when the body is not a form or ``grant_type`` is missing, empty or given more than once.
* The revocation endpoint answers ``200`` with an empty body to every request, and does not read the body.

Once sign-in was turned on, also after it is turned off again, both endpoints authenticate the personal agent with a client assertion (``private_key_jwt``):

* ``client_assertion_type`` is ``urn:ietf:params:oauth:client-assertion-type:jwt-bearer``.
* ``client_assertion`` is a JWT signed with ``ES256`` or ``PS384`` by a key of the ``jwks_uri`` of the agent. ``iss`` and ``sub`` are the ``client_id`` of the agent, ``aud`` is the issuer as one string, ``iat``, ``exp`` and ``jti`` are required, ``exp`` is at most 5 minutes after ``iat``, and a ``jti`` is accepted once. A ``client_id`` parameter, when you send it, has to match.

.. list-table::
   :header-rows: 1
   :widths: 40 60

   * - ``grant_type``
     - Parameters
   * - ``authorization_code``
     - ``code``, ``redirect_uri``, ``code_verifier`` (PKCE ``S256``)
   * - ``urn:ietf:params:oauth:grant-type:device_code``
     - ``device_code``
   * - ``refresh_token``
     - ``refresh_token``, optionally ``scope`` to ask for fewer scopes

``resource`` is optional. The values it accepts are ``https://<domain>`` of the domains of the Poppy.

A successful answer:

.. code::

    {
        "access_token": "eyJhbGciOiJSUzI1NiIs...",
        "token_type": "Bearer",
        "expires_in": 3600,
        "refresh_token": "3yZkL0m1x7Qe...",
        "scope": "orders:read"
    }

The access token is a JWT (``RS256``, ``typ`` ``at+jwt``) with ``iss`` and ``aud`` of the issuer, ``sub`` (the id of the sign-in, not the phone number of the user), ``client_id``, ``scope``, ``iat``, ``exp`` and ``jti``. It lives one hour at most, and never longer than the sign-in.

A refresh token is used once: each refresh returns a new one. A refresh token expires 30 days after it was issued, and a sign-in ends 90 days after its code was exchanged. When the answer of a refresh does not arrive, send the same refresh token again within 60 seconds, with a new client assertion; the answer holds the same new refresh token. A second use after those 60 seconds, or after the new refresh token was used, ends the sign-in.

Error codes of the token endpoint:

* ``invalid_request``: the request is malformed, or a parameter is missing or repeated (``resource`` may be repeated).
* ``invalid_client``: the client assertion is missing or not valid, the agent can not be verified, or it is blocked.
* ``invalid_grant``, ``invalid_scope``: the code or token, or the scope, is not accepted.
* ``invalid_target``: a ``resource`` that the Poppy does not serve.
* ``unauthorized_client``: sign-in is off and the grant would start a new sign-in.
* ``unsupported_grant_type``.
* ``authorization_pending``, ``slow_down``, ``access_denied``, ``expired_token``: device code grant (RFC 8628).
* ``temporarily_unavailable`` (``503``, with ``Retry-After``): the request could not be handled now. Keep the refresh token and send the request again after the time in ``Retry-After``, with a new client assertion. Send a refresh again within 60 seconds of the first attempt: the new refresh token may already be issued, and a later repeat ends the sign-in. A code of the other two grants is single use: when sending it again is answered with ``invalid_grant``, start the sign-in again.

The revocation endpoint takes ``token`` with the client assertion and ends the sign-in of that refresh token. A value that is not a refresh token, an access token included, is answered with ``200`` too. A refresh token of another agent or of another Poppy is ``invalid_grant``. The endpoint also answers ``invalid_request``, ``invalid_client`` and ``temporarily_unavailable`` as the token endpoint does.

Answers for a Poppy that is not served
++++++++++++++++++++++++++++++++++++++
A slug that does not exist, a Poppy that is ``inactive``, a Poppy whose domains are unverified or whose verification is out of date, and a slug that is not a valid slug are all answered with the same ``404`` ``RESOURCE_NOT_FOUND`` on every public route, so the answer does not tell which case it is. The conversation routes (see :ref:`poppy-conversations`) answer a Poppy that is not served the same way, before they read any header. Every answer that a handler of these routes writes carries ``Cache-Control: no-store``.

Rate limit
++++++++++
The issuer routes are limited per client IP address, with one shared budget for all of them. The default is 10 requests per second with a burst of 20. The conversation routes have a budget of their own (default 30 requests per second with a burst of 60). A request over the limit is answered with ``429`` and ``RATE_LIMIT_EXCEEDED``, and a ``Retry-After`` header tells how many seconds to wait.

.. note:: **AI Implementation Hint**

   Publish the documents on every domain in ``domains``, then wait for the next domain check: ``domain_status`` of the Poppy becomes ``verified`` and the public routes start to answer. Until then they answer ``404``.
