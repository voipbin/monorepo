.. _activeflow-struct-activeflow:

Activeflow
==========

.. _activeflow-struct-activeflow-activeflow:

Activeflow
----------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "flow_id": "<string>",
        "status": "<string>",
        "reference_type": "<string>",
        "reference_id": "<string>",
        "reference_activeflow_id": "<string>",
        "on_complete_flow_id": "<string>",
        "webhook_uri": "<string>",
        "webhook_method": "<string>",
        "current_action": {
            ...
        },
        "forward_action_id": "<string>",
        "executed_actions": [
            ...
        ],
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The activeflow's unique identifier. Returned when listing via ``GET /activeflows`` or ``GET /activeflows/{id}``.
* ``customer_id`` (UUID): The customer who owns this activeflow. Obtained from ``GET /customer``.
* ``flow_id`` (UUID): The flow template this activeflow was created from. Obtained from ``GET /flows``.
* ``status`` (enum string): The activeflow's current status. See detail :ref:`here <activeflow-struct-activeflow-status>`.
* ``reference_type`` (enum string): The resource type that triggered this activeflow. See detail :ref:`here <activeflow-struct-activeflow-reference-type>`.
* ``reference_id`` (UUID): The ID of the resource that triggered this activeflow (e.g., a call ID if ``reference_type`` is ``call``). Obtained from the corresponding resource endpoint (e.g., ``GET /calls/{id}``).
* ``reference_activeflow_id`` (UUID): The ID of the activeflow that this one follows: this activeflow was started by its ``on_complete_flow_id``, or by the ``on_end_flow_id`` of a recording, transcription or AI summary made in it. Obtained from ``GET /activeflows``. Set to ``00000000-0000-0000-0000-000000000000`` if there is none.
* ``on_complete_flow_id`` (UUID): Flow to execute when this activeflow completes. Obtained from the ``id`` field of ``GET /flows``. Set to ``00000000-0000-0000-0000-000000000000`` if no completion flow is assigned.
* ``webhook_uri`` (String, optional): Per-activeflow webhook destination URI. When set (at creation via ``POST /activeflows``), events whose ``data`` has this activeflow's ID in ``activeflow_id`` (for example call and recording events) are delivered to this URI in addition to the customer-level webhook destination. ``activeflow_created``, ``activeflow_updated`` and ``activeflow_deleted`` go only to the customer-level webhook. Omitted if no per-activeflow webhook is configured.
* ``webhook_method`` (enum string, optional): HTTP method used to deliver the per-activeflow webhook. One of ``POST``, ``GET``, ``PUT`` or ``DELETE``. See detail :ref:`here <activeflow-struct-activeflow-webhook-method>`. Omitted if no method is configured.
* ``current_action`` (Object): The action currently being executed. See detail :ref:`here <flow-struct-action-action>`.
* ``forward_action_id`` (UUID): The ID of the next action to execute. Set to ``00000000-0000-0000-0000-000000000000`` if sequential (next in array).
* ``executed_actions`` (Array of Object): The actions that have run in this activeflow, in order. While a call is in a queue, an action is added only while the list has fewer than 100 entries, so later actions of a long wait are missing. Omitted while the list is empty. Each element is an action object. See detail :ref:`here <flow-struct-action-action>`.
* ``tm_create`` (String, ISO 8601): Timestamp when the activeflow was created.
* ``tm_update`` (String, ISO 8601): Timestamp of the last state change.
* ``tm_delete`` (String, ISO 8601): Timestamp when the activeflow was deleted. ``null`` if not deleted.

.. note:: **AI Implementation Hint**

   Activeflows are typically created automatically when a flow is triggered (e.g., by an incoming call). You can also create one directly via ``POST /activeflows`` (the server sets ``reference_type`` to ``api``), optionally supplying ``webhook_uri`` and ``webhook_method`` to receive the events of the resources in this activeflow at a per-activeflow destination, in addition to the customer-level webhook. You can list them (``GET /activeflows``), inspect them (``GET /activeflows/{id}``), or stop them (``POST /activeflows/{id}/stop``). A timestamp is ``null`` while its event has not occurred.

Example
+++++++

.. code::

    {
        "id": "6f18ae1c-ddf8-413b-9572-ad30574604ef",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "flow_id": "93993ae1-0408-4639-ad5f-1288aa8d4325",
        "status": "ended",
        "reference_type": "call",
        "reference_id": "fd581a20-2606-47fd-a7e8-6bba7c294170",
        "reference_activeflow_id": "00000000-0000-0000-0000-000000000000",
        "on_complete_flow_id": "00000000-0000-0000-0000-000000000000",
        "webhook_uri": "https://example.com/webhooks/activeflow",
        "webhook_method": "POST",
        "current_action": {
            "id": "93ebcadb-ecae-4291-8d49-ca81a926b8b3",
            "next_id": "00000000-0000-0000-0000-000000000000",
            "type": "digits_receive",
            "option": {
                "length": 1,
                "duration": 5000
            },
            "tm_execute": null
        },
        "forward_action_id": "00000000-0000-0000-0000-000000000000",
        "executed_actions": [
            {
                "id": "00000000-0000-0000-0000-000000000001",
                "next_id": "00000000-0000-0000-0000-000000000000",
                "tm_execute": null
            }
        ],
        "tm_create": "2023-04-06T14:53:12.569073Z",
        "tm_update": "2023-04-06T14:54:24.652558Z",
        "tm_delete": null
    }

.. _activeflow-struct-activeflow-status:

Status
------
Activeflow's status.

=========== ============
Status      Description
=========== ============
``""``      Not set. A new activeflow starts in ``running``, so this value is not returned.
running     Activeflow is running.
ended       Activeflow has stopped.
=========== ============

.. _activeflow-struct-activeflow-reference-type:

Reference type
--------------
The resource type that triggered the activeflow execution.

============ ================================================
Type         Description
============ ================================================
call         Incoming or outgoing call triggered the flow.
conversation A message in a conversation (SMS, chat, etc.) triggered the flow.
api          Flow started via API call.
campaign     Outbound campaign triggered the flow.
transcribe   Transcription service triggered the flow.
recording    Not used at the moment. A flow started by ``on_end_flow_id`` of a recording has no ``reference_type`` in the response.
ai           AI service triggered the flow.
============ ================================================

.. _activeflow-struct-activeflow-webhook-method:

Webhook method
--------------
HTTP method used to deliver the per-activeflow webhook. Applies only when ``webhook_uri`` is set.

=========== ============
Method      Description
=========== ============
``""``      No method configured. If ``webhook_uri`` is set, the webhook is sent with HTTP GET, so set ``POST`` explicitly.
POST        Deliver the webhook using an HTTP POST request.
GET         Deliver the webhook using an HTTP GET request.
PUT         Deliver the webhook using an HTTP PUT request.
DELETE      Deliver the webhook using an HTTP DELETE request.
=========== ============

.. note:: **Additive per-activeflow webhook**

   When ``webhook_uri`` and ``webhook_method`` are supplied at creation (``POST /activeflows``), events whose ``data`` has this activeflow's ID in ``activeflow_id`` are delivered to that destination in addition to the customer-level webhook destination. The per-activeflow webhook does not replace the customer-level webhook. The ``activeflow_created``, ``activeflow_updated`` and ``activeflow_deleted`` events have no ``activeflow_id`` and go only to the customer-level webhook.

.. warning:: **Do not embed secrets in ``webhook_uri``**

   The activeflow ``webhook_uri`` is included in the activeflow lifecycle webhook payloads that are delivered to your customer-level webhook endpoint. This is your own data delivered to your own endpoint (intended behavior), but you MUST NOT embed secrets, tokens, or credentials in the ``webhook_uri`` query string, since they would be exposed in those payloads and in logs.

