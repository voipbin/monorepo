.. _webhook-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free -- Webhook delivery does not incur charges. Events are pushed to your configured endpoint at no cost.
   * **Async:** No. Webhook configuration is set on the customer resource via ``PUT https://api.voipbin.net/v1.0/customer`` (fields ``webhook_uri`` and ``webhook_method``). Event delivery to your endpoint happens asynchronously as events occur.

Webhooks, a robust feature offered by VoIPBin, empower users to receive real-time event data for their calls and associated resources directly on their servers. By establishing custom endpoints, users can seamlessly configure their servers to receive timely notifications and updates related to VoIPBin resources, thereby enhancing control, customization, and real-time visibility within their communication workflows.

Notification Mechanism
----------------------
Webhook events act as notifications sent by VoIPBin, triggering when specific events or actions unfold within the system, such as call events, message events, or changes to resources like conferences or agents. Configured webhook endpoints receive these events, ensuring users promptly receive pertinent data related to their VoIPBin resources.

.. image:: _static/images/webhook_overview_notification.png

Types of Webhooks
-----------------
VoIPBin tailors webhooks for each resource type, ensuring users receive granular progress and updates for various events. This resource-specific approach allows users to monitor their VoIPBin resources with precision, obtaining notifications and data tailored to each resource type. For instance, call-specific webhook events furnish details on the call status, the timestamps, and the source and destination, while message-specific events offer insights into SMS or MMS messages, including content, sender ID, and delivery status.

Custom Endpoints
----------------
To harness webhooks, users must configure custom webhook endpoints on their servers. These endpoints, serving as URLs, dictate where VoIPBin transmits webhook events. Upon an event occurrence, VoIPBin initiates an HTTP request to the configured endpoint, incorporating relevant data in the payload. This empowers users to process and respond to events according to their unique requirements.

.. note:: **AI Implementation Hint**

   VoIPBin tries each delivery up to 3 times in total, 1 second apart. It tries again when the connection fails, when no response starts within 15 seconds, or when your endpoint returns a ``5xx`` status; any other response (including ``4xx``) is treated as delivered and is not retried. One attempt takes at most 30 seconds. A repeated delivery has exactly the same body, so deduplicate on the whole body (for example its hash). Do not use only the event type and the resource ID: one resource sends the same event type, such as ``call_updated``, many times. Events can also arrive out of order; compare ``tm_update`` in ``data`` when the order matters.

Webhook Event Types
-------------------
VoIPBin sends webhook events for various resource types. Each event includes the resource type, event type, and the full resource data.

========================= ======================================================
Resource Type             Events
========================= ======================================================
``call``                  Call status changes (dialing, ringing, progressing, hangup)
``groupcall``             Groupcall status changes
``conference``            Conference lifecycle events
``message``               Message sent/received/delivered events
``email``                 Email created/status-updated/deleted events
``webchat``               Webchat message created and session ended events
``conversation``          Conversation and conversation-message created/updated
``recording``             Recording started/finished events
``transcribe``            Created, progressing, done, and speech events
``transcript``            Transcribed text created events
``queuecall``             Waiting, connecting, serviced, done, abandoned events
``activeflow``            Flow execution events
``campaign``              Campaign status changes
``number``                Number provisioning events
``mcpserver``             MCP server created/updated/deleted events
========================= ======================================================

.. note:: **MCP Server Implementation Hint**

   The ``mcp_server_created``, ``mcp_server_updated``, and ``mcp_server_deleted`` events carry the same MCP server payload as the REST API (see :ref:`mcpserver-struct-mcpserver`), which means the secret is never included -- only ``has_secret``. Treat ``mcp_server_deleted`` as a revocation signal: the stored credentials are erased when the server is deleted, so any tooling that cached them must drop them.

Payload Structure
-----------------
Every webhook delivered to your endpoint is a JSON object with a common two-field envelope:

* ``type`` (string): The event type, for example ``"call_hangup"`` or ``"activeflow_updated"``. Use this field to decide how to parse ``data``.
* ``data`` (object): The full resource payload. Its shape matches the resource that the event belongs to (call, message, activeflow, and so on).

.. code::

    {
        "type": "call_hangup",
        "data": {
            "id": "5371e9db-d035-4db6-a8d6-0994d33e744e",
            "flow_id": "d157ce07-0360-4cad-9007-c8ab89fccf9c",
            "status": "hangup",
            "...": "remaining resource fields"
        }
    }

.. note:: **AI Implementation Hint**

   Resource-specific fields always live one level deep, inside ``data``. Read ``payload["type"]`` first, then parse ``payload["data"]`` against the matching resource struct (see :ref:`Webhook struct reference <webhook-struct-webhook>`). Do not expect resource fields such as ``id``, ``status``, ``flow_id``, or ``activeflow_id`` at the top level of the payload. They are nested inside ``data``.

The ``activeflow_id`` field, when present on a resource, is part of that resource and therefore appears at ``data.activeflow_id``, not at the top level of the envelope.

Benefits of Webhooks
--------------------
Webhooks deliver a range of advantages for VoIPBin users:

* **Real-Time Updates**: Offering immediate event notifications, webhooks keep users abreast of real-time changes to their VoIPBin resources.
* **Customization**: Users can tailor webhook endpoints and process data as per their specific needs, facilitating the creation of customized workflows and integrations.
* **Automated Actions**: Webhooks enable users to automate actions based on event data, such as record updates, notifications, or the initiation of additional processes.
* **Enhanced Monitoring**: Providing a proactive monitoring solution, webhooks empower users to track and respond promptly to changes within the VoIPBin system, ensuring informed decision-making.

Troubleshooting
---------------

* **Webhooks not being received:**
    * **Cause:** Your webhook endpoint URL is incorrect or unreachable, no response starts within 15 seconds, or your endpoint returns a ``5xx`` status.
    * **Fix:** Verify the endpoint URL via ``GET https://api.voipbin.net/v1.0/customer`` (check ``webhook_uri`` field). Ensure your server is publicly accessible and does not return a ``5xx`` status.

* **Duplicate webhook events:**
    * **Cause:** VoIPBin tries a delivery again (up to 3 attempts in total) when the connection fails, no response starts within 15 seconds, or your endpoint returns a ``5xx`` status.
    * **Fix:** Implement idempotent processing. A repeated delivery has exactly the same body, so deduplicate on the whole body (for example its hash). Do not use only ``id`` and ``status``: events with the same ``status`` can carry different changes.

* **The webhook configuration is saved but no event arrives:**
    * **Cause:** VoIPBin does not check ``webhook_uri`` when you save it, so a wrong URL is accepted with ``200``. The delivery is skipped when the URL is not ``http`` or ``https``, its host cannot be resolved, or it resolves to a private IP address.
    * **Fix:** Set ``webhook_uri`` to a public ``https`` URL and ``webhook_method`` to ``POST`` with ``PUT https://api.voipbin.net/v1.0/customer``. Then trigger an event to test it.


Related Documentation
---------------------

- :ref:`Customer Overview <customer-overview>` - Configuring webhook URL and method on your customer account
- :ref:`WebSocket Overview <websocket-overview>` - Alternative real-time event delivery via persistent connection
- :ref:`Call Overview <call-overview>` - Call events that trigger webhooks
- :ref:`Message Overview <message-overview>` - Message events that trigger webhooks
