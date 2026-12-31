.. _conversation-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Medium
   * **Cost:** Free (conversations are organizational containers; message delivery costs apply per channel)
   * **Async:** Yes. Messages sent within a conversation are delivered asynchronously. Use webhooks to receive inbound messages and status changes. The delivery receipts of an SMS arrive in the ``message_updated`` event of the message, not in the conversation message.

.. note:: **Recent change (additive, non-breaking)**

   As of this release, ``owner_type`` and ``owner_id`` in conversation webhook payloads will start carrying real values for conversations that have been explicitly assigned to an agent. Unassigned conversations have an empty ``owner_type`` and the nil UUID in ``owner_id``, so no client-side change is required. See :ref:`Assigning a Conversation to an Agent <conversation-overview-assigning-conversation-to-agent>`.

VoIPBin's Conversation API gives you one API for messages on several channels: SMS/MMS, LINE, WhatsApp, KakaoTalk, email, webchat and Poppy. Each conversation holds the messages between two addresses on one channel.

With the Conversation API you can:

- Read and answer messages of every channel with the same endpoints
- Track the message history of each conversation
- Assign a conversation to an agent
- Receive real-time updates via webhooks


How Conversations Work
----------------------
VoIPBin keeps a separate conversation for each pair of addresses on each channel. For WhatsApp, LINE and KakaoTalk, each conversation account also has its own conversations, even when the two addresses are the same. You read and answer all of them through the same API.

**Conversation Architecture**

::

    +-----------+      +---------------------+      +----------------+
    | SMS/MMS   |<---->| Conversation A      |<---->| phone number   |
    +-----------+      | type: message       |      +----------------+
                       +---------------------+

    +-----------+      +---------------------+      +----------------+
    | WhatsApp  |<---->| Conversation B      |<---->| WhatsApp user  |
    +-----------+      | type: whatsapp      |      +----------------+
                       +---------------------+

    +-----------+      +---------------------+      +----------------+
    | Email     |----->| Conversation C      |----->| email address  |
    +-----------+      | type: email         |      +----------------+
                       +---------------------+

    Every conversation sends its events to your webhook.

**Key Components**

- **Conversation**: The messages between two addresses on one channel
- **Self**: Your address in the conversation, for example your phone number
- **Peer**: The address of the other party, for example the phone number of the customer
- **Message**: Content sent or received in the conversation
- **Channel**: The communication method. It is the ``type`` of the conversation and does not change

**Message Flow**

::

    Customer                 VoIPBin                      Your App
      |                        |                            |
      | SMS: "Hello"           |                            |
      +----------------------->| Find or create the         |
      |                        | conversation of the two    |
      |                        | phone numbers              |
      |                        |                            |
      |                        | conversation_message_      |
      |                        | created                    |
      |                        +--------------------------->|
      |                        |                            |
      |                        | POST /conversations/       |
      |                        |   {id}/messages            |
      |                        |<---------------------------+
      | SMS: "Hi there"        |                            |
      |<-----------------------+                            |
      |                        |                            |


Channel Types
-------------
VoIPBin supports the channels below. A conversation uses exactly one of them.

**Supported Channels**

.. list-table::
   :header-rows: 1

   * - Channel
     - Description
   * - message
     - SMS/MMS text messages to mobile phones
   * - line
     - LINE messaging platform. Text messages in and out
   * - whatsapp
     - WhatsApp Business messaging via Meta Cloud API
   * - email
     - Emails that you send. Replies of the recipient are not received
   * - kakaotalk
     - KakaoTalk counseling talk (text messages in an open counseling session)
   * - webchat
     - Conversations originating from an embedded webchat widget session
   * - poppy
     - Conversations started by a personal agent through a :ref:`Poppy <poppy-conversations>`


**Channel Selection**

VoIPBin does not choose a channel. A message always goes out on the channel of its conversation. To reach the same person on another channel, use the conversation of that channel. It has its own ``id`` and its own history.

Only SMS conversations can send attachments. The other channels send the text only.


Conversation Lifecycle
----------------------
A conversation is created automatically. The time depends on the channel:

- SMS/MMS: with the first message sent or received between the two numbers
- WhatsApp and KakaoTalk: with the first message of the user
- LINE: when the user adds your LINE account as a friend, or with the first message of the user. Group and multi-person chats do not create a new conversation
- Email: with the first email sent to the address
- Webchat: with the session of the visitor

An incoming LINE text message runs the flow of the ``message_flow_id`` of the conversation account, unless the conversation is assigned to an agent. A LINE message that is not text (for example an image or a sticker) is recorded without content and runs no flow. Reply with ``POST /conversations/{id}/messages``.

Conversations do not expire. There is no endpoint to close or delete a conversation.

**Conversation Message States**

An outgoing message moves through the states below. An incoming message is stored with the status ``done``.

::

    Message sent
           |
           v
    +--------------+
    | progressing  |
    +------+-------+
           |
      +----+----+
      |         |
      v         v
    +------+ +--------+
    | done | | failed |
    +------+ +--------+

**Message Status Descriptions**

.. list-table::
   :header-rows: 1

   * - Status
     - What's happening
   * - progressing
     - The message is being sent
   * - done
     - Incoming: the message was received. Outgoing: VoIPBin or the channel provider accepted the message for sending. Only for email does it mean that the provider reported the delivery. For an SMS, read the delivery result from the target status of the message (see :ref:`Message Overview <message-overview>`)
   * - failed
     - The message could not be sent, or the email bounced or was dropped



Conversation Rooms
------------------
VoIPBin adds each message to the conversation of its two addresses. For WhatsApp, LINE and KakaoTalk, that is the conversation of the conversation account which received or sent the message.

**Room Matching Logic**

::

    New message arrives
           |
           v
    +--------------------+
    | Check self, peer,  |
    | channel (account)  |
    +--------+-----------+
             |
             v
    +--------------------+     Yes    +--------------------+
    | Match existing     |----------->| Add message to     |
    | conversation?      |            | existing room      |
    +--------+-----------+            +--------------------+
             |
             | No
             v
    +--------------------+
    | Create new         |
    | conversation room  |
    +--------------------+

**Room Benefits**

- Messages between the same two addresses stay together (for WhatsApp, LINE and KakaoTalk, within one conversation account)
- No manual conversation management needed
- The history is kept for each channel separately


How Conversations Are Created
-----------------------------
VoIPBin creates conversations automatically (see `Conversation Lifecycle`_). You can list existing conversations with ``GET https://api.voipbin.net/v1.0/conversations``.

.. note:: **AI Implementation Hint**

   There is no ``POST /conversations`` endpoint. Conversations are created automatically. To start an SMS conversation, send a message with ``POST /messages``. To view conversations, use ``GET https://api.voipbin.net/v1.0/conversations``. Each conversation links a ``self`` address (your number) to a ``peer`` address (the external party). The ``type`` field is the channel: ``message`` (SMS/MMS), ``line``, ``whatsapp``, ``email``, ``webchat``, ``kakaotalk`` or ``poppy``.


Sending Messages
----------------
Send a message to a conversation. VoIPBin sends it to the ``peer`` address on the channel of the conversation.

**Send Message Flow**

::

    Your App                    VoIPBin                    Peer
        |                          |                         |
        | POST /conversations/     |                         |
        |   {id}/messages          |                         |
        +------------------------->|                         |
        |                          | Send on the channel     |
        |                          | of the conversation     |
        |                          +------------------------>|
        |  conversation message    |                         |
        |<-------------------------+                         |
        |                          |                         |

**Send Message Example**

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/conversations/<conversation-id>/messages?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{
            "text": "Your order has been shipped!"
        }'

An admin or manager uses this endpoint. The assigned agent uses ``POST /service_agents/conversations/<conversation-id>/messages`` with the same body.

A reply in an email conversation is sent without a subject. To set a subject or attachments, use ``POST /emails``.

.. _conversation-overview-mms:

Sending attachments (MMS)
+++++++++++++++++++++++++

A conversation that sends SMS (a conversation of the SMS channel) can send files as an MMS. Upload each file first with ``POST /storage_files`` using ``type=media``, then list the returned file ids in ``medias`` when you send the message. Each item of ``medias`` carries the file id in ``id``:

.. code::

    {
        "text": "Here is the photo you asked for.",
        "medias": [
            {"id": "3f2b1c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"}
        ]
    }

* Without ``medias`` (missing or an empty list) a text of one segment is sent as an SMS and a longer text as an MMS (see :ref:`Long texts <message-overview-long-text>`).
* The limits, the owner check, and the delivery behavior are the same as for ``POST /messages``. See :ref:`Sending an MMS <message-overview-mms>`.
* An item without a valid ``id`` is rejected with the reason ``MEDIA_ID_REQUIRED`` and nothing is sent. A file that is unknown, belongs to another account or was not uploaded with ``type=media`` is rejected with the reason returned by the message service (see the error table of :ref:`Sending an MMS <message-overview-mms>`).
* A request that is rejected for a missing ``id`` creates no message. A file that the message service rejects leaves the message in the conversation with the status ``failed``; check the conversation messages before you retry.
* Conversations of other channels (for example WhatsApp) do not send attachments. They ignore ``medias`` and send the text only.

Receiving Messages
------------------
VoIPBin delivers inbound messages to your application via webhooks.

**Webhook Delivery**

::

    Participant             VoIPBin                      Your App
         |                     |                            |
         | SMS reply           |                            |
         +-------------------->|                            |
         |                     | Match to conversation      |
         |                     |                            |
         |                     | POST /your-webhook         |
         |                     | {conversation_message}     |
         |                     +--------------------------->|
         |                     |                            |
         |                     |            200 OK          |
         |                     |<---------------------------+
         |                     |                            |

**Inbound Message Webhook**

.. code::

    {
        "type": "conversation_message_created",
        "data": {
            "id": "msg-xyz-789",
            "customer_id": "cust-1111-3333",
            "conversation_id": "conv-abc-123",
            "direction": "incoming",
            "status": "done",
            "reference_type": "message",
            "reference_id": "msg-xyz-789",
            "source": {
                "type": "tel",
                "target": "+155****6543"
            },
            "destination": {
                "type": "tel",
                "target": "+155****0000"
            },
            "text": "Thanks for the update!",
            "tm_create": "2024-01-15T10:30:00Z"
        }
    }

The ``source`` and ``destination`` fields are absolute: ``source`` is always the
sending party and ``destination`` is always the receiving party, regardless of
direction. To recover the remote (counterpart) party from a single message: for
an ``incoming`` message the remote party is the ``source``; for an ``outgoing``
message the remote party is the ``destination``.

For an SMS or MMS, ``reference_id`` is the id of the message in ``GET /messages/{id}``. The attachments of a
received MMS are not in the conversation message. Read them from ``medias`` of that message.


.. _conversation-overview-assigning-conversation-to-agent:

Assigning a Conversation to an Agent
------------------------------------
A conversation can be explicitly assigned to a specific agent so that inbound messages on that conversation are routed to the agent for manual handling instead of running through the registered flow. Assignment is an additive feature: conversations that have never been assigned continue to behave exactly as before.

**How assignment works**

Assignment is performed via a partial-update on the conversation. This operation requires admin or manager permission:

.. code:: bash

    PUT https://api.voipbin.net/v1.0/conversations/<conversation-id>?token=<admin-or-manager-token>
    Content-Type: application/json

    {
        "owner_id": "<agent-uuid>"
    }

The server derives ``owner_type`` from ``owner_id``: when ``owner_id`` is a real agent UUID, ``owner_type`` is set to ``agent``; when ``owner_id`` is the nil UUID, ``owner_type`` is cleared to an empty string. Do not send ``owner_type``. When the request has ``owner_id``, the server replaces any ``owner_type`` value.

**How unassignment works**

There are two ways to unassign a conversation:

1. **Admin/manager**: Use ``PUT /v1.0/conversations/<id>`` with ``owner_id`` set to the nil UUID.
2. **Owning agent** (or admin/manager): Use the dedicated ``POST /v1.0/conversations/<id>/unassign`` endpoint. No request body is needed.

.. code:: bash

    # Option 1: Admin/manager via PUT (also works for reassignment)
    PUT https://api.voipbin.net/v1.0/conversations/<conversation-id>?token=<admin-or-manager-token>
    Content-Type: application/json

    {
        "owner_id": "00000000-0000-0000-0000-000000000000"
    }

.. code:: bash

    # Option 2: Owning agent (or admin/manager) via dedicated unassign endpoint
    POST https://api.voipbin.net/v1.0/conversations/<conversation-id>/unassign?token=<agent-or-admin-token>

The ``POST /unassign`` endpoint takes no request body and returns the updated conversation object.

**Permission Semantics**

.. list-table::
   :header-rows: 1

   * - Caller
     - Permitted operations
   * - Customer admin / manager
     - ``PUT /v1.0/conversations/<id>``: assign, reassign, or unassign the conversation. All fields (owner, name, detail) may be updated. ``POST /v1.0/conversations/<id>/unassign``: unassign the conversation (no body required).
   * - Owning agent
     - ``POST /v1.0/conversations/<id>/unassign`` only — self-unassign without a request body. ``PUT /v1.0/conversations/<id>`` is **not** permitted for agents (returns 403 even for the owning agent).
   * - Any other agent
     - No assignment-related changes permitted. 403 returned.


.. note:: **Breaking Change**

   As of this release, ``PUT /v1.0/conversations/<id>`` requires **admin or manager** permission. Owning agents that previously used this endpoint to self-unassign (by sending the nil UUID) **must migrate** to ``POST /v1.0/conversations/<id>/unassign`` instead. The ``/unassign`` endpoint is the supported path for agent-initiated unassignment.

**Service-Agents Surface**

Agents use the endpoints under the ``/service_agents/`` path prefix. They need the token of a signed-in agent; an access key is rejected with ``401``:

* ``GET https://api.voipbin.net/v1.0/service_agents/conversations``: an agent gets the conversations assigned to them. An admin or manager gets all conversations of the customer.
* ``GET`` and ``POST https://api.voipbin.net/v1.0/service_agents/conversations/<id>/messages``: read and send messages. Admin, manager or the owning agent.
* ``PUT https://api.voipbin.net/v1.0/service_agents/conversations/<id>``: same as ``PUT /v1.0/conversations/<id>``. Admin or manager only.
* ``POST https://api.voipbin.net/v1.0/service_agents/conversations/<id>/unassign``: same as ``POST /v1.0/conversations/<id>/unassign``. Admin, manager or the owning agent.

**Error Responses**

* **403 Forbidden:**
    * **Cause (PUT):** Caller is not an admin or manager. Agents (including the owning agent) are not permitted to call ``PUT /v1.0/conversations/<id>``.
    * **Cause (POST /unassign):** Caller is neither an admin/manager nor the current owner of the conversation.
    * **Fix:** Use a customer admin or manager token for ``PUT``. For unassignment, use ``POST /conversations/<id>/unassign`` with the owning agent's token or any admin/manager token.

* **400 Bad Request:**
    * **Cause:** ``owner_id`` is not a valid agent. The reason is ``AGENT_NOT_FOUND`` when the agent does not exist, and ``AGENT_CUSTOMER_MISMATCH`` when the agent belongs to another customer.
    * **Fix:** Verify the agent UUID via ``GET https://api.voipbin.net/v1.0/agents`` under the same customer and retry.

**Behavior Change for Inbound Messages**

When a conversation is assigned (``owner_id`` is a real agent UUID):

* New inbound messages do **not** trigger the conversation's registered flow. No new activeflow is created.
* Sending messages continues to work. The assigned agent replies with ``POST /v1.0/service_agents/conversations/<id>/messages``. ``POST /v1.0/conversations/<id>/messages`` requires admin or manager permission and returns ``403`` for the assigned agent.
* Any activeflow that was already running before the assignment continues to run to completion; assignment does not interrupt in-flight flows.

When a conversation is unassigned (``owner_id`` is the nil UUID or empty):

* The next inbound message resumes the standard behavior and triggers the registered flow as usual.

.. note:: **AI Implementation Hint**

   To unassign a conversation as the owning agent, use ``POST https://api.voipbin.net/v1.0/conversations/<id>/unassign`` with no request body. Do **not** use ``PUT /conversations/<id>`` — that endpoint now requires admin or manager permission and will return 403 for agent callers. Admin and manager callers may use either endpoint.

**Listing Conversations by Owner**

Filter conversations by their currently assigned agent using the ``owner_id`` query parameter on ``GET https://api.voipbin.net/v1.0/conversations``:

.. code:: bash

    GET https://api.voipbin.net/v1.0/conversations?token=<agent-token>&owner_id=<agent-uuid>

This is the supported way to build a "my conversations" view for an agent.

Permission rule: an agent caller (non-admin, non-manager) MUST set ``owner_id`` to their own agent UUID; otherwise the request is rejected with ``403 Forbidden``. Admin and manager callers may pass any ``owner_id`` or omit the filter entirely. Omitting the filter — or passing the nil UUID — disables the filter and returns all conversations the caller can see.

**Webhook Updates**

When a conversation is assigned or unassigned, a ``conversation_updated`` event fires with the new ``owner_type`` and ``owner_id`` values. See :ref:`Conversation <conversation-struct-conversation>` for the field definitions.


Cross-Channel Continuity
------------------------
A conversation does not move to another channel. When a customer writes to you by SMS and you answer by email, the two messages are in two conversations.

**Cross-Channel Example**

::

    +------------------------------------+   +------------------------------------+
    | Conversation A (type: message)     |   | Conversation B (type: email)       |
    +------------------------------------+   +------------------------------------+
    | [10:00] Customer:                  |   | [10:05] You:                       |
    |   "When will my order arrive?"     |   |   "Your order arrives on Friday."  |
    | [10:06] You:                       |   |                                    |
    |   "I sent you an email."           |   |                                    |
    +------------------------------------+   +------------------------------------+

To find the conversations of one case or order again, store their ids in your application, or set the same reference in the ``name`` of each conversation with ``PUT /conversations/<id>``.


Event Types
-----------
VoIPBin sends webhook events for conversation activities.

.. list-table::
   :header-rows: 1

   * - Event
     - When it fires
   * - conversation_created
     - New conversation started
   * - conversation_updated
     - Conversation metadata changed
   * - conversation_message_created
     - New message created in conversation
   * - conversation_message_updated
     - Message status changed
   * - conversation_message_deleted
     - Message deleted from conversation
   * - conversation_handoff_updated
     - The request for a person or the responder of a ``poppy`` conversation changed



Common Scenarios
----------------

**Scenario 1: Customer Support Ticket**

Answer a customer by SMS and hand the conversation over to an agent.

::

    Customer: SMS "Having login issues"
         |
         v
    +---------------------------+
    | VoIPBin creates the       |
    | conversation and runs the |
    | message flow of the       |
    | number                    |
    +---------------------------+
         |
         v
    Admin assigns the conversation to an agent
    (PUT /conversations/{id} with owner_id)
         |
         v
    Agent and customer continue by SMS
    (new messages run no flow)
         |
         v
    Issue resolved: agent unassigns the conversation
    (POST /conversations/{id}/unassign)

**Scenario 2: Order Notifications**

Order updates by SMS and email. Send the SMS with ``POST /messages`` and the email with ``POST /emails``. Each channel has its own conversation.

::

    +--------------------------------------------+
    | Order placed                               |
    | -> SMS: "Order confirmed! #12345"          |
    +--------------------------------------------+
                       |
                       v
    +--------------------------------------------+
    | Order shipped                              |
    | -> Email: Tracking details + invoice       |
    | -> SMS: "Your order shipped!"              |
    +--------------------------------------------+
                       |
                       v
    +--------------------------------------------+
    | Out for delivery                           |
    | -> SMS: "Arriving today by 5pm"            |
    +--------------------------------------------+
                       |
                       v
    +--------------------------------------------+
    | Delivered                                  |
    | -> SMS: "Delivered! Rate your experience"  |
    +--------------------------------------------+

**Scenario 3: Appointment Reminders**

Escalating reminders across channels.

::

    3 days before:
        Email -> Detailed appointment info

    1 day before:
        SMS -> "Reminder: Appointment tomorrow at 2pm"

    2 hours before:
        SMS -> "Your appointment is in 2 hours"

    Customer replies by SMS
        -> The reply is in the SMS conversation
           (replies to the email are not received)


Auto-Generated Titles
---------------------

When a conversation is created, the platform generates a ``name`` and ``detail`` using the peer's identity
and the channel type.

**Format**

* ``name``: ``{channel} · {peer}`` — the middle dot (·) is U+00B7.
* ``detail``: ``{channel} conversation``
* ``{channel}``: ``SMS``, ``LINE``, ``WhatsApp``, ``Webchat``, ``KakaoTalk``, ``Poppy`` or ``email``

**Examples**

.. list-table::
   :header-rows: 1

   * - Scenario
     - name
     - detail
   * - SMS sent with ``target_name`` in the destination
     - ``SMS · Alice (+14155551234)``
     - ``SMS conversation``
   * - Inbound SMS
     - ``SMS · +14155551234``
     - ``SMS conversation``
   * - Inbound SMS, no peer information available
     - ``SMS · Unknown``
     - ``SMS conversation``
   * - LINE follow event or first message, display name known
     - ``LINE · Alice``
     - ``LINE conversation``
   * - LINE follow event or first message, no display name
     - ``LINE · Uabcdef1234567890``
     - ``LINE conversation``


.. note:: **AI Implementation Hint**

   When the peer has a name, only human-readable identifiers (phone numbers, email addresses, SIP URIs,
   extension numbers) appear in parentheses after it. Opaque identifiers such as LINE user IDs
   (e.g., ``Uabcdef1234567890``) are left out. When the peer has no name, the title shows the identifier
   itself, also for LINE and KakaoTalk.

   The ``name`` field can be updated at any time via ``PUT https://api.voipbin.net/v1.0/conversations/{id}``.
   There is no ``POST /conversations`` endpoint, so every new conversation starts with an auto-generated title.


Best Practices
--------------

**1. Channel Selection**

- Use SMS for urgent, short notifications
- Use email (``POST /emails``) for detailed information with attachments
- Use webchat, WhatsApp, LINE or KakaoTalk for interactive conversations
- Answer on the channel that the customer used

**2. Conversation Organization**

- Use descriptive conversation names
- Assign conversations to agents and filter the list by ``owner_id``

**3. Message Content**

- Keep messages channel-appropriate
- Include context when you write on another channel: it is another conversation
- Use consistent tone across channels
- Avoid duplicate notifications

**4. Addresses and Failures**

- A conversation has exactly two addresses, ``self`` and ``peer``. They cannot be changed
- Check messages with the status ``failed`` before you send again


Troubleshooting
---------------

**Message Issues**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Message not delivered
     - Check the ``peer`` address and the status of the conversation message. For an SMS, also check the target status with ``GET /messages/{id}``, using the ``reference_id`` of the conversation message
   * - Message went out on the wrong channel
     - Check the ``type`` of the conversation. Each channel has its own conversation
   * - Duplicate messages
     - Check your retry logic. Each ``POST`` sends a new message, so read the conversation messages before you send again


**Conversation Issues**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Messages in wrong conversation
     - Check the ``self`` and ``peer`` addresses: messages between the same two addresses share one conversation. For WhatsApp, LINE and KakaoTalk, also check the ``account_id``: each conversation account has its own conversations
   * - New conversation created unexpectedly
     - Conversations do not time out. Check whether the customer used another address or wrote to another number. For WhatsApp, LINE and KakaoTalk, a message through another conversation account, including an account which was deleted and created again, starts another conversation
   * - The other party does not receive messages
     - Check the ``peer`` address and the status of the conversation messages. For KakaoTalk, a message can be sent only while the counseling session is open


**Webhook Issues**

.. list-table::
   :header-rows: 1

   * - Symptom
     - Solution
   * - Missing events
     - Verify webhook URL configuration; check that the endpoint responds within 15 seconds and does not return a ``5xx`` status
   * - Delayed events
     - Check webhook endpoint performance; return 200 OK right away and process the event afterwards



Setting Up a WhatsApp Conversation Account
------------------------------------------

To receive and send WhatsApp messages through VoIPBin, you must create a ``whatsapp`` conversation account and configure Meta Business Manager to forward events to VoIPBin's webhook endpoint.

**Prerequisites**

- A Meta Business Manager account with a WhatsApp Business App set up.
- A Meta system user access token with ``whatsapp_business_messaging`` and ``whatsapp_business_management`` permissions.
- The phone number ID for the WhatsApp Business phone number you want to use. Found in Meta Business Manager under **WhatsApp → Phone numbers**.
- The Meta app secret for your app. Found in Meta Business Manager under **App settings → Basic**.

**Step 1 — Create the conversation account**

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/conversation_accounts?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data '{
            "type": "whatsapp",
            "name": "My WhatsApp Account",
            "detail": "WhatsApp Business account for customer support",
            "token": "<META_SYSTEM_USER_ACCESS_TOKEN>",
            "secret": "<YOUR_WEBHOOK_VERIFY_TOKEN>",
            "provider_data": {
                "phone_number_id": "<META_PHONE_NUMBER_ID>",
                "app_secret": "<META_APP_SECRET>"
            }
        }'

    {
        "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "type": "whatsapp",
        "name": "My WhatsApp Account",
        "detail": "WhatsApp Business account for customer support",
        "provider_data": {
            "phone_number_id": "<META_PHONE_NUMBER_ID>"
        },
        "message_flow_id": "00000000-0000-0000-0000-000000000000",
        "tm_create": "2026-01-15T09:30:00.000000Z",
        "tm_update": null,
        "tm_delete": null
    }

Note that ``token``, ``secret`` and ``provider_data.app_secret`` are write-only fields and are **not** returned in any response. ``provider_data.phone_number_id`` is returned. When you update the account with ``PUT``, a ``provider_data`` key that you omit keeps its stored value and a key sent as an empty string is removed.

**Step 2 — Note the account ID**

Copy the ``id`` from the response (e.g., ``a1b2c3d4-e5f6-7890-abcd-ef1234567890``). You will use it to construct your webhook URL.

**Step 3 — Configure the webhook in Meta Business Manager**

In Meta Business Manager, navigate to your WhatsApp app's **Webhooks** settings and configure:

- **Callback URL**: ``https://hook.voipbin.net/v1.0/conversation/accounts/<account_id>``
  (replace ``<account_id>`` with the ``id`` from Step 2)
- **Verify token**: The value you set in the ``secret`` field when creating the account.
- **Webhook fields to subscribe**: ``messages``

Meta will send a ``GET`` request to the callback URL to verify ownership. VoIPBin handles this automatically using the ``secret`` you configured.

**Step 4 — Verify the setup**

Send a test WhatsApp text message to your configured phone number. VoIPBin will:

1. Receive the inbound webhook from Meta.
2. Validate the ``X-Hub-Signature-256`` signature using the ``app_secret`` from ``provider_data``.
3. Create (or match) a conversation of this account with ``dialog_id`` equal to the sender's ``wa_id`` (E.164 number without ``+``).
4. Send a ``conversation_message_created`` webhook event to your application.
5. Run the flow of the account when ``message_flow_id`` is set and the conversation is not assigned to an agent.

Only text messages are supported. VoIPBin ignores images, audio and other message types.

.. note:: **AI Implementation Hint**

   The ``provider_data`` field is a JSON object. Set it on create/update; responses carry only its ``phone_number_id``. On ``PUT``, omitted keys are kept and empty strings remove keys. The ``secret`` field stores the Meta webhook verify token (not the app secret — that lives inside ``provider_data.app_secret``) and is write-only. The ``token`` field stores the Meta system user access token used for outbound API calls and is also write-only.

   For :ref:`type field values <conversation-struct-account-type>` and additional WhatsApp-specific field details, see the :ref:`Account struct reference <conversation-struct-account>`.


Setting Up a KakaoTalk Conversation Account
-------------------------------------------

To receive and send KakaoTalk counseling talk messages through VoIPBin, create a ``kakaotalk`` conversation account and register its webhook URL at your counseling talk provider. Only text messages inside an open counseling session are supported. A business cannot start a counseling talk, so the first message always comes from the user.

**Prerequisites**

- A KakaoTalk channel with the counseling talk service enabled at a counseling talk provider, and the API key of the provider.
- The sender profile key of the channel.
- The IP address of the platform registered at the provider for the API key.

**Step 1 — Create the conversation account**

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/conversation_accounts?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data '{
            "type": "kakaotalk",
            "name": "KakaoTalk Counseling",
            "detail": "KakaoTalk counseling talk channel for support",
            "token": "<PROVIDER_API_KEY>",
            "secret": "<LONG_RANDOM_WEBHOOK_SECRET>",
            "provider_data": {
                "sender_key": "<KAKAOTALK_SENDER_PROFILE_KEY>"
            }
        }'

    {
        "id": "d4e5f6a7-b8c9-0123-def0-234567890123",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "type": "kakaotalk",
        "name": "KakaoTalk Counseling",
        "detail": "KakaoTalk counseling talk channel for support",
        "message_flow_id": "00000000-0000-0000-0000-000000000000",
        "tm_create": "2026-01-15T09:30:00.000000Z",
        "tm_update": null,
        "tm_delete": null
    }

``token``, ``secret`` and ``provider_data`` are write-only and are **not** returned in any response.

**Step 2 — Register the webhook URL at the provider**

Register ``https://hook.voipbin.net/v1.0/conversation/accounts/<account_id>/<secret>`` as the webhook URL of the channel. The URL is a credential: do not share it.

**Step 3 — Verify the setup**

Send a message from KakaoTalk to the channel. VoIPBin will create (or match) a conversation whose ``dialog_id`` is the user key of the provider, store the message, and run the flow of the account when ``message_flow_id`` is set and the conversation is not assigned to an agent. Reply with ``POST /conversations/{id}/messages`` while the session is open.

.. note:: **AI Implementation Hint**

   ``token``, ``secret`` and ``provider_data`` are write-only for the ``kakaotalk`` type. ``secret`` is part of the webhook URL (not a signature key), so change it together with the URL registered at the provider. A send without an open counseling session is rejected before anything is sent.

   For field details see the :ref:`KakaoTalk account fields <conversation-struct-account-kakaotalk>`.


Related Documentation
---------------------

- :ref:`Message Overview <message-overview>` - SMS/MMS messaging
- :ref:`Email Overview <email-overview>` - Email integration
- :ref:`Webchat Overview <webchat-overview>` - Embedded chat widget integration
- :ref:`Talk Overview <talk-overview>` - Internal team messaging
- :ref:`Webhook Overview <webhook-overview>` - Webhook configuration
- :ref:`Using AI in Conversations <ai-overview-conversation-ai>` - Run an AI agent inside an SMS, LINE, WhatsApp, KakaoTalk or webchat conversation via the ``ai_talk`` flow action

