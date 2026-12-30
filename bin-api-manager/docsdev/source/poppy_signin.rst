.. _poppy-signin:

Sign-in
=======

.. note:: **AI Context**

   * **Complexity:** High -- two OAuth grants with browser pages that VoIPBin hosts.
   * **Cost:** Each sign-in code is a text message or an email. Your messaging or email provider charges you for it.
   * **Async:** Device Sign-In is completed by polling the token endpoint.

With sign-in, the user of a personal agent can let the agent act for their account with your company. VoIPBin hosts the pages: the user proves a mobile phone number with a code sent by text message, or an email address with a code sent by email, reads the permissions the agent asks for and approves or declines all of them. The page also tells the user that the verified phone number or email address is shared with your company.

Turn sign-in on
---------------
A Poppy has two sign-in methods, each with its own switch. Set them when you create the Poppy with ``POST /poppies``, or later with ``PUT /poppies/{id}``. Sign-in is off when you set none. When both are on, the user chooses one on the page.

* ``sign_in_email_enabled``: ``true`` to send codes by email. No source number is needed. The codes are sent from ``service@voipbin.net``. Email works on a self-hosted installation with your own email provider, which has to accept this sender, and a verified customer (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`); else sign-in is announced but no code can be sent.
* ``sign_in_phone_enabled``: ``true`` to send codes by text message. It needs ``sign_in_source_number``.
* ``sign_in_source_number``: a normal number of yours that sends the text message codes, obtained from ``GET /numbers``. Each code is an SMS. SMS works on a self-hosted installation with your own messaging provider (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`).
* ``sign_in_scopes``: your own permissions. Set them with ``PUT /poppies/{id}``; ``POST /poppies`` ignores this field. The ``description`` is what your user reads, and ``scope_hints`` adds the labels "Can't be undone", "Makes changes" and "Personal data". Every Poppy with sign-in also offers the platform permission ``voipbin:history`` ("Read your previous conversations with this company.") after yours.
* ``sign_in_enabled``: the master switch. In a response it is ``true`` while any method is on. ``true`` alone turns phone sign-in on when both methods are off, and ``false`` turns both off.

A switch that equals the current value counts as omitted, so you can send a response back with one change. As a consequence, on a Poppy with both methods off a ``PUT`` with ``sign_in_enabled: true`` and ``sign_in_phone_enabled: false`` turns phone sign-in on, because the ``false`` equals the current value; leave ``sign_in_enabled`` out, or name the method you want as ``true``. ``sign_in_enabled: false`` together with a method newly set to ``true`` is refused with ``POPPY_SIGN_IN_METHOD_CONFLICT``.

.. code::

    $ curl --request POST 'https://api.voipbin.net/v1.0/poppies?token=<your-token>' \
        --header 'Content-Type: application/json' \
        --data '{"name": "Acme support agent access", "sign_in_email_enabled": true}'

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
            "sign_in_phone_enabled": true
        }'

Direct Sign-In
--------------
The agent opens ``/poppies/{id}/authorize`` in the browser of the user with ``response_type=code``, ``client_id``, ``redirect_uri``, ``scope``, ``state``, ``code_challenge`` and ``code_challenge_method=S256``.

* ``client_id`` is the ``https`` URL of the client metadata of the agent, at most 512 characters.
* ``redirect_uri`` has to be listed in ``redirect_uris`` of that document. It is an ``https`` URL on the host of the ``client_id``, or ``http://127.0.0.1`` or ``http://[::1]``, where only the port may differ.
* ``state`` is at most 1024 characters.

The user chooses a method when both are on, types a mobile number or an email address, then the code, and approves. The browser returns to ``redirect_uri`` with ``code``, ``state`` and ``iss``, and the agent exchanges the code at the token endpoint. On a decline it returns with ``error=access_denied``. When ``client_id`` or ``redirect_uri`` is not accepted, the page does not return to the agent.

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

The user opens the page, enters or confirms the code, reads the request, enters a mobile number or an email address and approves with the code of the text message or email. Opening the link approves nothing. The agent polls the token endpoint with the ``device_code``.

Errors are ``invalid_request``, ``invalid_client`` (also for a blocked agent), ``invalid_scope``, ``invalid_target``, ``unauthorized_client`` (sign-in is off) and ``temporarily_unavailable``. Over a limit the answer is ``429`` with ``Retry-After``.

Codes and limits
----------------
A code has 6 digits, is valid for 5 minutes and allows 3 tries. The text message is ``<code> is your sign-in code. It expires in 5 minutes. Do not share it.``. The email has the subject ``Your sign-in code`` and the plain text:

.. code::

    <code> is your sign-in code for <organization name>.

    It expires in 5 minutes. Do not share it.
    If you did not ask for this code, you can ignore this email.

The organization name is cut to 64 characters. When it looks like a link, the email has the same text as the text message. When the name ends with a period, the email does not add another one. Neither the message nor the email is stored with the code. An email is sent in the background: the page can not tell whether it arrives, and asks the user to check the spam folder.

A deployment you host yourself sends these emails only when its email service is allowed to send from ``service@voipbin.net``.

.. list-table::
   :header-rows: 1
   :widths: 60 40

   * - Limit
     - Value
   * - Codes for one request
     - 3, at least 30 seconds apart
   * - Messages to one phone number
     - 5 per hour, 10 per day
   * - Emails to one address (a ``+`` part is not counted as another address)
     - 5 per hour, 10 per day
   * - Codes to one client address, by both methods
     - 10 per hour, 30 per day
   * - Codes of one Poppy, by both methods
     - ``sign_in_daily_send_limit`` per day (UTC)
   * - Sign-in starts from one client address
     - 60 per 10 minutes
   * - User code entries
     - 30 per 10 minutes per client address, 300 per 10 minutes per Poppy
   * - Device authorizations
     - 600 per 10 minutes per agent, 3000 per 10 minutes per Poppy

The destinations of your customer's outbound configuration apply to text message codes: a number that may not be texted is refused on the page.

A phone sign-in and an email sign-in are separate accounts of your user: the conversations and the history of one are not visible to the other, also when both belong to the same person.

What ends a sign-in in progress
-------------------------------
Turning sign-in off, blocking the ``client_id`` of the agent or removing a requested scope ends the requests that are open. Turning one method off while the other stays on sends an open request on to the other method. An access token of a method that is off is refused by the conversation endpoint; a refresh token keeps working and its new access tokens are accepted again when the method is turned on. Use ``revoke`` to end sign-ins for good.
