.. _poppy-signin:

Sign-in
=======

.. note:: **AI Context**

   * **Complexity:** High -- two OAuth grants with browser pages that VoIPBin hosts.
   * **Cost:** Each sign-in code is a text message, charged like any other message of your customer.
   * **Async:** Device Sign-In is completed by polling the token endpoint.

With sign-in, the user of a personal agent can let the agent act for their account with your company. VoIPBin hosts the pages: the user proves a mobile phone number with a code sent by text message, reads the permissions the agent asks for and approves or declines all of them. The page also tells the user that the verified phone number is shared with your company.

Turn sign-in on
---------------
Set these on the Poppy with ``PUT /poppies/{id}``:

* ``sign_in_source_number``: a normal number of yours that sends the codes, obtained from ``GET /numbers``. Each code is an SMS and needs credit or the Unlimited plan. voipbin Cloud does not sell normal numbers or credit at the moment (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
* ``sign_in_scopes``: your own permissions. The ``description`` is what your user reads, and ``scope_hints`` adds the labels "Can't be undone", "Makes changes" and "Personal data". Every Poppy with sign-in also offers the platform permission ``voipbin:history`` ("Read your previous conversations with this company.") after yours.
* ``sign_in_enabled``: ``true``.

Then download ``poppy.json`` again and publish it (see :ref:`Publishing <poppy-publishing>`). A domain that proxies the documents needs no new publication.

.. code::

    $ curl --request PUT 'https://api.voipbin.net/v1.0/poppies/550e8400-e29b-41d4-a716-446655440000?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "name": "Acme support agent access",
            "domains": ["www.example.com"],
            "sign_in_source_number": "+15551234567",
            "sign_in_scopes": [
                {
                    "name": "orders:read",
                    "description": "See your orders",
                    "risk": "low",
                    "scope_hints": {"changes": "none", "personal_data": true}
                }
            ],
            "sign_in_enabled": true
        }'

Direct Sign-In
--------------
The agent opens ``/poppies/{id}/authorize`` in the browser of the user with ``response_type=code``, ``client_id``, ``redirect_uri``, ``scope``, ``state``, ``code_challenge`` and ``code_challenge_method=S256``.

* ``client_id`` is the ``https`` URL of the client metadata of the agent, at most 512 characters.
* ``redirect_uri`` has to be listed in ``redirect_uris`` of that document. It is an ``https`` URL on the host of the ``client_id``, or ``http://127.0.0.1`` or ``http://[::1]``, where only the port may differ.
* ``state`` is at most 1024 characters.

The user types a mobile number, then the code, and approves. The browser returns to ``redirect_uri`` with ``code``, ``state`` and ``iss``, and the agent exchanges the code at the token endpoint. On a decline it returns with ``error=access_denied``. When ``client_id`` or ``redirect_uri`` is not accepted, the page does not return to the agent.

Device Sign-In
--------------
The agent sends a form to ``/poppies/{id}/device_authorization`` with ``client_assertion_type``, ``client_assertion`` (``private_key_jwt``, as at the token endpoint) and ``scope``:

.. code::

    {
        "device_code": "...",
        "user_code": "KTRM-WBHZ",
        "verification_uri": "https://poppy.voipbin.net/poppies/550e8400-e29b-41d4-a716-446655440000/device",
        "verification_uri_complete": "https://poppy.voipbin.net/poppies/550e8400-e29b-41d4-a716-446655440000/device?user_code=KTRM-WBHZ",
        "expires_in": 600,
        "interval": 5
    }

The user opens the page, enters or confirms the code, reads the request, enters a mobile number and approves with the code of the text message. Opening the link approves nothing. The agent polls the token endpoint with the ``device_code``.

Errors are ``invalid_request``, ``invalid_client`` (also for a blocked agent), ``invalid_scope``, ``invalid_target``, ``unauthorized_client`` (sign-in is off) and ``temporarily_unavailable``. Over a limit the answer is ``429`` with ``Retry-After``.

Codes and limits
----------------
A code has 6 digits, is valid for 5 minutes and allows 3 tries. The message is ``<code> is your sign-in code. It expires in 5 minutes. Do not share it.`` and the code is not stored with the message.

.. list-table::
   :header-rows: 1
   :widths: 60 40

   * - Limit
     - Value
   * - Codes for one request
     - 3, at least 30 seconds apart
   * - Messages to one phone number
     - 5 per hour, 10 per day
   * - Messages from one client address
     - 10 per hour, 30 per day
   * - Messages of one Poppy
     - ``sign_in_daily_send_limit`` per day (UTC)
   * - Sign-in starts from one client address
     - 60 per 10 minutes
   * - User code entries
     - 30 per 10 minutes per client address, 300 per 10 minutes per Poppy
   * - Device authorizations
     - 600 per 10 minutes per agent, 3000 per 10 minutes per Poppy

The destinations of your customer's outbound configuration apply to the codes: a number that may not be texted is refused on the page.

What ends a sign-in in progress
-------------------------------
Turning sign-in off, blocking the ``client_id`` of the agent or removing a requested scope ends the requests that are open. Tokens that were issued follow the rules of the token endpoint.
