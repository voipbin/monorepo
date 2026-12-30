.. _poppy-struct-poppy:

Poppy
=====

.. _poppy-struct-poppy-poppy:

Poppy
-----
Poppy struct

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "name": "<string>",
        "status": "<string>",
        "organization_name": "<string>",
        "agent_description": "<string>",
        "domains": ["<string>"],
        "session_flow_id": "<string>",
        "message_flow_id": "<string>",
        "domain_status": "<string>",
        "tm_domain_check": "<string>",
        "blocked_client_ids": ["<string>"],
        "sign_in_enabled": true,
        "sign_in_phone_enabled": false,
        "sign_in_email_enabled": true,
        "sign_in_source_number": "<string>",
        "sign_in_scopes": [
            {
                "name": "<string>",
                "description": "<string>",
                "risk": "low",
                "scope_hints": {
                    "changes": "<string>",
                    "personal_data": false
                }
            }
        ],
        "sign_in_daily_send_limit": 300,
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The Poppy's unique identifier. Returned when creating a Poppy via ``POST /poppies`` or when listing via ``GET /poppies``. It is part of the issuer address.
* ``customer_id`` (UUID): The customer who owns this Poppy. Obtained from the ``id`` field of ``GET /customer``.
* ``name`` (String): Human-readable name of the configuration, 1 to 255 characters.
* ``status`` (enum string): See :ref:`Status <poppy-struct-poppy-status>`.
* ``organization_name`` (String): The company name used in the documents you publish, at most 255 characters.
* ``agent_description`` (String): A short description of what a personal agent can do with your company, at most 1024 characters.
* ``domains`` (Array of String): The host names you publish the documents from, in lowercase. Always an array; empty when none are set.
* ``session_flow_id`` (UUID): The flow triggered once per conversation. Obtained from the ``id`` field of ``GET /flows``. The nil UUID (``00000000-0000-0000-0000-000000000000``) means no flow is set.
* ``message_flow_id`` (UUID): The flow triggered on an inbound message that has text, data or extensions, except while a person answers the conversation. The first message of a conversation runs the Session Flow instead when one is set. Obtained from the ``id`` field of ``GET /flows``. The nil UUID means no flow is set.
* ``domain_status`` (enum string): See :ref:`Domain status <poppy-struct-poppy-domain-status>`. Read-only.
* ``tm_domain_check`` (String, ISO 8601 timestamp, optional): When the domains were last checked. Omitted when they were never checked. Read-only.
* ``blocked_client_ids`` (Array of String): The client ids you block. Always an array; empty when none are blocked.
* ``sign_in_enabled`` (Boolean): Whether any sign-in method is turned on. See :ref:`Poppy sign-in <poppy-signin>`.
* ``sign_in_phone_enabled`` (Boolean): Whether sign-in with a code by text message is on. It is offered when ``sign_in_source_number`` is set as well.
* ``sign_in_email_enabled`` (Boolean): Whether sign-in with a code by email is on.
* ``sign_in_source_number`` (String): The number that sends the sign-in codes, in E.164 format. An active number of your own of type ``normal`` (not a virtual number), obtained from the ``number`` field of ``GET /numbers``. Empty when none is set.
* ``sign_in_scopes`` (Array of :ref:`Scope <poppy-struct-poppy-scope>`): What a personal agent can ask your user to allow. Always an array; empty when none are set.
* ``sign_in_daily_send_limit`` (Integer): The largest number of sign-in codes per day, by text message and email together, 1 to 1000. The default is 300.
* ``tm_create`` (String, ISO 8601 timestamp): Timestamp when the Poppy was created.
* ``tm_update`` (String, ISO 8601 timestamp): Timestamp when the Poppy was last updated. Omitted if never updated.
* ``tm_delete`` (String, ISO 8601 timestamp): Timestamp when the Poppy was deleted. Omitted while it exists.

.. _poppy-struct-poppy-scope:

Scope
-----
One permission a personal agent can ask for. A configuration holds at most 50.

* ``name`` (String): An OAuth scope token of at most 128 characters, unique in the list. Names starting with ``poppy:`` or ``voipbin:`` are reserved.
* ``description`` (String): What the user is asked to allow, 1 to 256 characters.
* ``risk`` (enum string): ``low``. A ``high`` risk scope is refused when it is saved.
* ``scope_hints.changes`` (enum string): ``none``, ``reversible`` or ``irreversible``.
* ``scope_hints.personal_data`` (Boolean): Whether the scope gives access to personal data.

.. _poppy-struct-poppy-status:

Status
------
Poppy status

=========== ===========
Status      Description
=========== ===========
active      The configuration is in use.
inactive    The configuration is kept but hidden from the public routes.
=========== ===========

.. _poppy-struct-poppy-domain-status:

Domain status
-------------
Result of the last domain check. A change of ``domains``, or of the organization name or description that the published documents carry, resets it to ``unverified``.

=========== ===========
Status      Description
=========== ===========
unverified  The domains were not checked, or the domains or the published details were changed since the last check.
verified    The last domain check succeeded.
failed      The last domain check failed.
=========== ===========
