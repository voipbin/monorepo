.. _poppy-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low -- one resource (Poppy) with plain create, read, update and delete operations. Authenticated with the login token (``token``) of an agent with Customer Admin or Customer Manager permission, or with an access key (``accesskey``).
   * **Cost:** No charge for managing Poppy configurations.
   * **Async:** All operations are synchronous.

A Poppy is the configuration a company keeps with VoIPBin to be reachable by the personal AI agents of its customers, following the `Personal Agent Protocol <https://personalagentprotocol.org/>`_. One Poppy describes one company: who it is, which domains it publishes the protocol documents from, and which Flows run when a personal agent starts or continues a conversation.

This page describes how to manage the configuration. Saving a configuration does not put anything on your domain. You publish the documents there, as downloaded copies or through a proxy that fetches them from VoIPBin (see :ref:`Publishing <poppy-publishing>`).

Create a Poppy
--------------
.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/poppies?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "name": "Acme support agent access",
            "organization_name": "Acme Corporation",
            "agent_description": "Ask about orders, returns and opening hours.",
            "domains": ["www.example.com"],
            "session_flow_id": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
            "message_flow_id": "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
        }'

    {
        "id": "550e8400-e29b-41d4-a716-446655440000",
        "customer_id": "7c4d2f3a-1b8e-4f5c-9a6d-3e2f1a0b4c5d",
        "name": "Acme support agent access",
        "status": "active",
        "organization_name": "Acme Corporation",
        "agent_description": "Ask about orders, returns and opening hours.",
        "domains": ["www.example.com"],
        "session_flow_id": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
        "message_flow_id": "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb",
        "domain_status": "unverified",
        "blocked_client_ids": [],
        "sign_in_enabled": false,
        "sign_in_phone_enabled": false,
        "sign_in_email_enabled": false,
        "sign_in_source_number": "",
        "sign_in_scopes": [],
        "sign_in_daily_send_limit": 300,
        "tm_create": "2026-01-15T09:30:00.000000Z"
    }

Only ``name`` is required. A new Poppy starts ``active`` with the domain status ``unverified``. Timestamps that have no value yet (``tm_domain_check``, ``tm_update`` and ``tm_delete``) are omitted from the response. The other fields are always present: a flow that is not set is the nil UUID, and an empty text or list is ``""`` or ``[]``.

The ``id`` of the Poppy is part of its issuer address, ``https://poppy.voipbin.net/poppies/550e8400-e29b-41d4-a716-446655440000``. The management API stays on ``api.voipbin.net``.

Domains are host names in lowercase, without scheme, port or path, with at least two labels. At most 10 are accepted and duplicates are refused.

``session_flow_id`` and ``message_flow_id`` are optional. The flow must belong to your own customer. A flow of another customer is refused with ``403`` and an unknown flow with ``404``. A value that is not a UUID is refused with ``400`` and the reason ``INVALID_FLOW_ID``; the nil UUID (``00000000-0000-0000-0000-000000000000``), ``null`` and an omitted field all mean no flow.

List, get and delete
--------------------
.. code::

    $ curl --request GET 'https://api.voipbin.net/v1.0/poppies?token=<your-token>&page_size=20'
    $ curl --request GET 'https://api.voipbin.net/v1.0/poppies/550e8400-e29b-41d4-a716-446655440000?token=<your-token>'
    $ curl --request DELETE 'https://api.voipbin.net/v1.0/poppies/550e8400-e29b-41d4-a716-446655440000?token=<your-token>'

The list returns the Poppies of your customer, newest first, without the deleted ones. ``page_size`` is 1 to 100 and a value outside that range is corrected to 100. Pass the ``next_page_token`` of a response as ``page_token`` to read the next page; a token that is not a valid timestamp is refused with the reason ``POPPY_PAGE_TOKEN_INVALID``.

Delete returns the deleted record once, with ``tm_delete`` set. A later read, update or delete of the same ID is answered with ``404``.

A Poppy of another customer, a deleted Poppy and an unknown ID are all answered with ``404``. The API is always scoped to the customer of the caller, including for a project super admin.

Update a Poppy
--------------
.. code::

    $ curl --request PUT 'https://api.voipbin.net/v1.0/poppies/550e8400-e29b-41d4-a716-446655440000?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "name": "Acme support agent access",
            "organization_name": "Acme Corporation",
            "domains": ["www.example.com"],
            "status": "inactive"
        }'

``PUT`` follows these rules:

* The descriptive fields ``name``, ``organization_name``, ``agent_description``, ``domains``, ``session_flow_id`` and ``message_flow_id`` are replaced as a whole. A field you omit, or send as ``null``, is cleared: text becomes empty, ``domains`` becomes an empty list and a flow is removed. ``name`` is always required. A change of ``domains``, or of the organization name or description the published documents carry (``name`` is used when ``organization_name`` is empty), resets ``domain_status`` to ``unverified``, so send the current values when you edit other fields.
* ``status`` and ``blocked_client_ids`` keep their stored value when you omit them or send ``null``, so editing the descriptive fields cannot reactivate, deactivate or unblock by accident. ``status`` is ``active`` or ``inactive``. A ``blocked_client_ids`` list holds at most 100 client ids; send an empty list to clear it.
* The sign-in settings ``sign_in_enabled``, ``sign_in_phone_enabled``, ``sign_in_email_enabled``, ``sign_in_source_number``, ``sign_in_scopes`` and ``sign_in_daily_send_limit`` keep their stored value when you omit them or send ``null``. An empty string clears the source number and an empty list clears the scopes. ``POST /poppies`` ignores ``sign_in_scopes`` and ``sign_in_daily_send_limit``: a new Poppy starts with no scopes and a limit of 300, so set them with ``PUT``.

Sign-in has two methods, a code by text message and a code by email, that you can set when you create the Poppy or later. Phone sign-in can be turned on only with a source number. The number has to be an active number of your own, otherwise the request is refused with ``400`` and the reason ``SOURCE_NOT_OWNED``. A Poppy offers sign-in to personal agents while email sign-in is on, or phone sign-in is on and a source number is set (see :ref:`Poppy sign-in <poppy-signin>`). Publish ``poppy.json`` again after you change these settings, so that agents read the change. A domain that proxies the documents needs no new publication.

Read-only fields such as ``id``, ``customer_id``, ``domain_status`` and ``tm_domain_check``, and keys the API does not know, are ignored if you send them.

Rotate the signing key
----------------------
The issuer signs access tokens with a signing key that the Poppy gets when a sign-in method is turned on. Replace it with:

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/poppies/550e8400-e29b-41d4-a716-446655440000/signing_key_rotate?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data '{"revoke_previous": false}'

    {"kid": "NzbLsXh8uDCcd-6MNwXF4W_7noWXFZAfHkxZsRGC9Xs"}

* The new key signs at once. A verifier that meets an unknown ``kid`` has to read the key set again.
* Without ``revoke_previous`` the earlier key stays in the key set for 25 hours, so tokens signed with it keep verifying. A Poppy holds at most 10 keys this way.
* With ``"revoke_previous": true`` the earlier keys are removed at once. Use it when a key has leaked. Tokens signed with a removed key no longer verify against the key set; a verifier that caches the key set can accept them until its cache expires. Refresh tokens stay valid, so an agent gets a new access token with its next refresh.

Keys are not rotated on a schedule. The request body is optional. The call works while the Poppy is inactive. If a call with ``revoke_previous`` fails, send it again: the earlier keys can still be published.

End every sign-in
-----------------
.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/poppies/550e8400-e29b-41d4-a716-446655440000/grants_revoke?token=<your-token>'

    {"revoked": 12}

``revoked`` is the number of sign-ins ended. From the next request on, their refresh tokens are refused, and so is a code that was not exchanged yet. An access token that was already issued is a valid JWT until it expires, at most one hour. The call changes no setting, so while sign-in is on a user can sign in again: turn sign-in off first and then revoke.

.. list-table::
   :header-rows: 1
   :widths: 28 24 24 24

   * -
     - ``sign_in_enabled: false``
     - ``status: inactive``
     - ``grants_revoke``
   * - New sign-in
     - refused
     - refused
     - possible while sign-in is on
   * - Refresh of an existing sign-in
     - keeps working
     - refused
     - refused
   * - Token, revocation and key set routes
     - answer
     - ``404``
     - answer
   * - Existing sign-ins
     - kept
     - kept, they work again after ``active``
     - ended for good

What you publish on your own domain
-----------------------------------
A personal agent finds your company through two documents on your own domain:

* the Poppy document, ``/.well-known/poppy.json``
* the protected resource metadata, ``/.well-known/oauth-protected-resource``

Publish downloaded copies, or let a proxy on the domain fetch them from VoIPBin (see :ref:`Publishing <poppy-publishing>`). Both must be reachable over public TLS on port 443 on every host listed in ``domains``. A deployment you host yourself works only when the Poppy host (the API host unless a separate address is configured) is exposed on public TLS port 443 as well, because the issuer address and the endpoints use port 443 only.

.. note:: **AI Implementation Hint**

   ``POST /poppies`` and ``PUT /poppies/{id}`` accept flows only from your own customer. Create the Flows first with ``POST /flows`` and pass their ``id`` here. The ``/poppies`` endpoints cannot be used with a widget-scoped or other direct-token JWT; they need the login token of an agent with Customer Admin or Customer Manager permission, or an access key.

Errors
------
Besides the common errors, these reasons are returned:

* ``INVALID_JSON_BODY`` (400): the body is empty, is not a JSON object, or a field has the wrong type.
* ``INVALID_FLOW_ID`` (400): a flow id is not a UUID.
* ``POPPY_NAME_INVALID``, ``POPPY_ORGANIZATION_NAME_INVALID``, ``POPPY_AGENT_DESCRIPTION_INVALID``, ``POPPY_DOMAINS_INVALID``, ``POPPY_STATUS_INVALID``, ``POPPY_BLOCKED_CLIENT_IDS_INVALID`` (400): the value of the named field is not accepted.
* ``POPPY_SIGN_IN_SOURCE_REQUIRED``, ``POPPY_SIGN_IN_SCOPES_INVALID``, ``POPPY_SIGN_IN_DAILY_SEND_LIMIT_INVALID`` (400): a sign-in setting is not accepted, or phone sign-in would be on without a source number.
* ``POPPY_SIGN_IN_METHOD_CONFLICT`` (400): the request turns sign-in off and a method on, or a ``POST`` sends ``sign_in_enabled`` ``true`` with a method switch ``false`` and none ``true``.
* ``SOURCE_NOT_OWNED`` (400): the source number is not an active ``normal`` number of your own.
* ``POPPY_SIGN_IN_NOT_CONFIGURED`` (409): sign-in is not available on this deployment, so it can not be turned on and the signing key can not be rotated.
* ``POPPY_SIGNING_KEY_NOT_FOUND`` (409): the Poppy has no signing key to rotate. It gets one when sign-in is turned on.
* ``POPPY_SIGNING_KEY_LIMIT`` (409): the Poppy holds 10 signing keys. Rotate with ``revoke_previous``, or wait until earlier keys are removed.
* ``POPPY_UPDATE_CONFLICT`` (503): the Poppy was changed at the same time. Send the request again.
* ``POPPY_PAGE_TOKEN_INVALID`` (400): the ``page_token`` is not a valid timestamp.
