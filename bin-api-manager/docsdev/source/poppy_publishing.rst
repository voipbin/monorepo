.. _poppy-publishing:

Publishing and public routes
============================

.. note:: **AI Context**

   * **Complexity:** Low -- two read-only download endpoints for the management API, and four public routes that need no credentials.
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
These routes are served on the API host and need no credentials. They have no ``/v1.0`` prefix. ``{slug}`` is the slug of the Poppy.

.. list-table::
   :header-rows: 1
   :widths: 10 50 40

   * - Method
     - Path
     - Answer
   * - GET
     - ``/.well-known/oauth-authorization-server/poppies/{slug}``
     - ``200`` with the issuer metadata (RFC 8414).
   * - POST
     - ``/poppies/{slug}/token``
     - ``400``, always an OAuth error answer (see below).
   * - POST
     - ``/poppies/{slug}/revoke``
     - ``200`` with an empty body.
   * - GET
     - ``/.well-known/oauth-protected-resource/poppies/{slug}/conversations``
     - ``404``. The conversation endpoint publishes no metadata.

The issuer of a Poppy is ``https://<api host>/poppies/{slug}``.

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

Token and revocation endpoints
++++++++++++++++++++++++++++++
The Poppy answers with ``auth.disabled``: it issues no tokens. The token endpoint takes a form body (``Content-Type: application/x-www-form-urlencoded``, at most 8 KiB) and answers ``400`` with ``{"error": "<code>"}``:

* ``invalid_grant``: ``grant_type=refresh_token``. No refresh token has ever been issued.
* ``unsupported_grant_type``: any other ``grant_type``.
* ``invalid_request``: the body is not a form, ``grant_type`` is missing, empty or given more than once. A ``grant_type`` in the URL query is ignored.

The revocation endpoint answers ``200`` with an empty body to every request, and does not read the body.

Answers for a Poppy that is not served
++++++++++++++++++++++++++++++++++++++
A slug that does not exist, a Poppy that is ``inactive``, a Poppy whose domains are unverified or whose verification is out of date, and a slug that is not a valid slug are all answered with the same ``404`` ``RESOURCE_NOT_FOUND`` on every public route, so the answer does not tell which case it is. The conversation routes (see :ref:`poppy-conversations`) answer a Poppy that is not served the same way, before they read any header. Every answer that a handler of these routes writes carries ``Cache-Control: no-store``.

Rate limit
++++++++++
The issuer routes are limited per client IP address, with one shared budget for all of them. The default is 10 requests per second with a burst of 20. The conversation routes have a budget of their own (default 30 requests per second with a burst of 60). A request over the limit is answered with ``429`` and ``RATE_LIMIT_EXCEEDED``, and a ``Retry-After`` header tells how many seconds to wait.

.. note:: **AI Implementation Hint**

   Publish the documents on every domain in ``domains``, then wait for the next domain check: ``domain_status`` of the Poppy becomes ``verified`` and the public routes start to answer. Until then they answer ``404``.
