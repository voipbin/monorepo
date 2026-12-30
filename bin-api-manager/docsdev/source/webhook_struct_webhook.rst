.. _webhook-struct-webhook:

Webhook
=======

All webhook events follow a common envelope structure with two fields:

* ``type`` (enum string): The webhook event type indicating what occurred (e.g., ``"call_created"``, ``"activeflow_updated"``).
* ``data`` (Object): The resource-specific payload. Structure varies by event type and matches the corresponding resource struct.

.. note:: **AI Implementation Hint**

   A timestamp that has no value yet is ``null`` or omitted, depending on the resource. For example, a call payload has no ``tm_hangup`` while the call is in progress, and ``tm_delete`` of a queuecall is ``null``. Timestamps use the RFC 3339 format (``2026-01-20T12:00:00Z``). Use the ``type`` field to determine which resource struct to parse from the ``data`` field.

.. _webhook-struct-webhook-activeflow_created:

activeflow_created
------------------
The notification message for the activeflow create.

.. code::

    {
        "type": "activeflow_created",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"activeflow_created"``.
* ``data`` (Object): The detail of activeflow. See detail :ref:`here <activeflow-struct-activeflow>`.

Example
+++++++

.. code::

    {
        "type": "activeflow_created",
        "data": {
            "id": "74ac5405-7c70-4184-9388-1c9f8f8ce25f",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "flow_id": "d157ce07-0360-4cad-9007-c8ab89fccf9c",
            "status": "running",
            "reference_type": "call",
            "reference_id": "5371e9db-d035-4db6-a8d6-0994d33e744e",
            "reference_activeflow_id": "00000000-0000-0000-0000-000000000000",
            "on_complete_flow_id": "00000000-0000-0000-0000-000000000000",
            "current_action": {
                "id": "00000000-0000-0000-0000-000000000001",
                "next_id": "00000000-0000-0000-0000-000000000000",
                "tm_execute": null
            },
            "forward_action_id": "00000000-0000-0000-0000-000000000000",
            "tm_create": "2022-04-11T00:23:54.72462Z",
            "tm_update": null,
            "tm_delete": null
        }
    }

.. _webhook-struct-webhook-activeflow_updated:

activeflow_updated
------------------
The notification message for the activeflow update. It is sent when the current action changes and when the execution ends (``status`` is ``ended``).

.. code::

    {
        "type": "activeflow_updated",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"activeflow_updated"``.
* ``data`` (Object): The detail of activeflow. See detail :ref:`here <activeflow-struct-activeflow>`.

Example
+++++++

.. code::

    {
        "type": "activeflow_updated",
        "data": {
            "id": "74ac5405-7c70-4184-9388-1c9f8f8ce25f",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "flow_id": "d157ce07-0360-4cad-9007-c8ab89fccf9c",
            "status": "running",
            "reference_type": "call",
            "reference_id": "5371e9db-d035-4db6-a8d6-0994d33e744e",
            "reference_activeflow_id": "00000000-0000-0000-0000-000000000000",
            "on_complete_flow_id": "00000000-0000-0000-0000-000000000000",
            "current_action": {
                "id": "df25724f-e308-4c89-9325-cf56cd09249e",
                "next_id": "00000000-0000-0000-0000-000000000000",
                "type": "answer",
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
            "tm_create": "2022-04-11T00:23:54.72462Z",
            "tm_update": "2022-04-11T00:23:54.840938Z",
            "tm_delete": null
        }
    }

.. _webhook-struct-webhook-activeflow_deleted:

activeflow_deleted
------------------
The notification message for the activeflow delete.

.. code::

    {
        "type": "activeflow_deleted",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"activeflow_deleted"``.
* ``data`` (Object): The detail of activeflow. See detail :ref:`here <activeflow-struct-activeflow>`.

Example
+++++++

.. code::

    {
        "type": "activeflow_deleted",
        "data": {
            "id": "74ac5405-7c70-4184-9388-1c9f8f8ce25f",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "flow_id": "d157ce07-0360-4cad-9007-c8ab89fccf9c",
            "status": "ended",
            "reference_type": "call",
            "reference_id": "5371e9db-d035-4db6-a8d6-0994d33e744e",
            "reference_activeflow_id": "00000000-0000-0000-0000-000000000000",
            "on_complete_flow_id": "00000000-0000-0000-0000-000000000000",
            "current_action": {
                "id": "2e7ec294-fc66-4039-8446-6590b82ed54f",
                "next_id": "00000000-0000-0000-0000-000000000000",
                "type": "talk",
                "option": {
                    "text": "hello. welcome to voipbin. This is test message. Please enjoy the voipbin's service. thank you.",
                    "language": "en-US"
                },
                "tm_execute": null
            },
            "forward_action_id": "00000000-0000-0000-0000-000000000000",
            "executed_actions": [
                {
                    "id": "00000000-0000-0000-0000-000000000001",
                    "next_id": "00000000-0000-0000-0000-000000000000",
                    "tm_execute": null
                },
                {
                    "id": "df25724f-e308-4c89-9325-cf56cd09249e",
                    "next_id": "00000000-0000-0000-0000-000000000000",
                    "type": "answer",
                    "tm_execute": null
                }
            ],
            "tm_create": "2022-04-11T00:23:54.72462Z",
            "tm_update": "2022-04-11T00:23:55.1345Z",
            "tm_delete": "2022-04-11T00:23:55.1345Z"
        }
    }

.. _webhook-struct-webhook-call_created:

call_created
------------
The notification message for the call create.

.. code::

    {
        "type": "call_created",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"call_created"``.
* ``data`` (Object): The detail of call. See detail :ref:`here <call-struct-call>`.

Example
+++++++

.. code::

    {
        "type": "call_created",
        "data": {
            "id": "5371e9db-d035-4db6-a8d6-0994d33e744e",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "owner_type": "",
            "owner_id": "00000000-0000-0000-0000-000000000000",
            "flow_id": "d157ce07-0360-4cad-9007-c8ab89fccf9c",
            "activeflow_id": "74ac5405-7c70-4184-9388-1c9f8f8ce25f",
            "type": "flow",
            "master_call_id": "00000000-0000-0000-0000-000000000000",
            "recording_id": "00000000-0000-0000-0000-000000000000",
            "groupcall_id": "00000000-0000-0000-0000-000000000000",
            "source": {
                "type": "tel",
                "target": "+821100000002"
            },
            "destination": {
                "type": "tel",
                "target": "+821100000001"
            },
            "status": "ringing",
            "action": {
                "id": "00000000-0000-0000-0000-000000000001",
                "next_id": "00000000-0000-0000-0000-000000000000",
                "tm_execute": null
            },
            "direction": "incoming",
            "tm_create": "2022-04-11T00:23:53.636Z"
        }
    }

.. _webhook-struct-webhook-call_ringing:

call_ringing
-------------
The notification message for the call ringing.

.. code::

    {
        "type": "call_ringing",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"call_ringing"``.
* ``data`` (Object): The detail of call. See detail :ref:`here <call-struct-call>`.

Example
+++++++

.. code::

    {
        "type": "call_ringing",
        "data": {
            "id": "ad132775-1ab2-485e-856f-72c2e383cdc6",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "owner_type": "",
            "owner_id": "00000000-0000-0000-0000-000000000000",
            "flow_id": "6da52ef9-7d7d-48e4-8bca-921e7b78e47c",
            "activeflow_id": "74ac5405-7c70-4184-9388-1c9f8f8ce25f",
            "type": "flow",
            "master_call_id": "1fe1356f-3f7f-4ff9-9d33-08136b38f506",
            "recording_id": "00000000-0000-0000-0000-000000000000",
            "groupcall_id": "00000000-0000-0000-0000-000000000000",
            "source": {
                "type": "tel",
                "target": "+15559876543"
            },
            "destination": {
                "type": "tel",
                "target": "+15559876543"
            },
            "status": "ringing",
            "action": {
                "id": "00000000-0000-0000-0000-000000000001",
                "next_id": "00000000-0000-0000-0000-000000000000",
                "tm_execute": null
            },
            "direction": "outgoing",
            "tm_ringing": "2022-03-29T15:08:03.314Z",
            "tm_create": "2022-03-29T15:08:01.815004Z",
            "tm_update": "2022-03-29T15:08:03.421646Z"
        }
    }

.. _webhook-struct-webhook-call_progressing:

call_progressing
----------------
The notification message sent when the call is answered and enters the progressing state.

.. code::

    {
        "type": "call_progressing",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"call_progressing"``.
* ``data`` (Object): The detail of call. See detail :ref:`here <call-struct-call>`.

Example
+++++++

.. code::

    {
        "type": "call_progressing",
        "data": {
            "id": "5371e9db-d035-4db6-a8d6-0994d33e744e",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "owner_type": "",
            "owner_id": "00000000-0000-0000-0000-000000000000",
            "flow_id": "d157ce07-0360-4cad-9007-c8ab89fccf9c",
            "activeflow_id": "74ac5405-7c70-4184-9388-1c9f8f8ce25f",
            "type": "flow",
            "master_call_id": "00000000-0000-0000-0000-000000000000",
            "recording_id": "00000000-0000-0000-0000-000000000000",
            "groupcall_id": "00000000-0000-0000-0000-000000000000",
            "source": {
                "type": "tel",
                "target": "+821100000002"
            },
            "destination": {
                "type": "tel",
                "target": "+821100000001"
            },
            "status": "progressing",
            "action": {
                "id": "df25724f-e308-4c89-9325-cf56cd09249e",
                "next_id": "00000000-0000-0000-0000-000000000000",
                "type": "answer",
                "tm_execute": "2022-04-11T00:23:55.012416032Z"
            },
            "direction": "incoming",
            "tm_progressing": "2022-04-11T00:23:55.026Z",
            "tm_create": "2022-04-11T00:23:53.636Z",
            "tm_update": "2022-04-11T00:23:55.13019Z"
        }
    }

.. _webhook-struct-webhook-call_updated:

call_updated
------------
The notification message for a change of the call information, for example the current action, the recording or the mute direction. Status changes are sent as their own events, such as ``call_ringing`` and ``call_hangup``.

.. code::

    {
        "type": "call_updated",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"call_updated"``.
* ``data`` (Object): The detail of call. See detail :ref:`here <call-struct-call>`.

Example
+++++++

.. code::

    {
        "type": "call_updated",
        "data": {
            "id": "bf682a17-6b3f-412c-bbac-faa81fb9ada3",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "owner_type": "",
            "owner_id": "00000000-0000-0000-0000-000000000000",
            "flow_id": "70875796-0497-4ff9-acd0-e226a14495a9",
            "activeflow_id": "74ac5405-7c70-4184-9388-1c9f8f8ce25f",
            "type": "flow",
            "master_call_id": "00000000-0000-0000-0000-000000000000",
            "chained_call_ids": [
                "a876f057-bb20-4b87-824c-d7afa3e71af5"
            ],
            "recording_id": "00000000-0000-0000-0000-000000000000",
            "groupcall_id": "00000000-0000-0000-0000-000000000000",
            "source": {
                "type": "tel",
                "target": "test11"
            },
            "destination": {
                "type": "tel",
                "target": "+821100000004"
            },
            "status": "hangup",
            "action": {
                "id": "4aae4342-d702-4e23-9c14-64dc20d2075d",
                "next_id": "00000000-0000-0000-0000-000000000000",
                "type": "confbridge_join",
                "option": {
                    "confbridge_id": "821fc304-0ed8-4e93-8a0a-c23312c062be"
                },
                "tm_execute": "2022-03-29T14:10:06.409155828Z"
            },
            "direction": "incoming",
            "hangup_by": "remote",
            "hangup_reason": "normal",
            "tm_progressing": "2022-03-29T14:09:54.629Z",
            "tm_hangup": "2022-03-29T14:10:33.105Z",
            "tm_create": "2022-03-29T14:09:52.886Z",
            "tm_update": "2022-03-29T14:10:33.709605Z"
        }
    }

.. _webhook-struct-webhook-call_hangup:

call_hangup
-----------
The notification message for the call hangup.

.. code::

    {
        "type": "call_hangup",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"call_hangup"``.
* ``data`` (Object): The detail of call. See detail :ref:`here <call-struct-call>`.

Example
+++++++

.. code::

    {
        "type": "call_hangup",
        "data": {
            "id": "593555d2-787e-4b06-862f-407bb2e43be1",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "owner_type": "",
            "owner_id": "00000000-0000-0000-0000-000000000000",
            "flow_id": "d157ce07-0360-4cad-9007-c8ab89fccf9c",
            "activeflow_id": "74ac5405-7c70-4184-9388-1c9f8f8ce25f",
            "type": "flow",
            "master_call_id": "00000000-0000-0000-0000-000000000000",
            "recording_id": "00000000-0000-0000-0000-000000000000",
            "groupcall_id": "00000000-0000-0000-0000-000000000000",
            "source": {
                "type": "tel",
                "target": "+821100000002"
            },
            "destination": {
                "type": "tel",
                "target": "+821100000001"
            },
            "status": "hangup",
            "action": {
                "id": "2e7ec294-fc66-4039-8446-6590b82ed54f",
                "next_id": "00000000-0000-0000-0000-000000000000",
                "type": "talk",
                "option": {
                    "text": "hello. welcome to voipbin. This is test message. Please enjoy the voipbin's service. thank you.",
                    "language": "en-US"
                },
                "tm_execute": "2022-04-11T06:10:55.918010931Z"
            },
            "direction": "incoming",
            "hangup_by": "remote",
            "hangup_reason": "normal",
            "tm_progressing": "2022-04-11T06:10:55.765Z",
            "tm_hangup": "2022-04-11T06:10:58.431Z",
            "tm_create": "2022-04-11T06:10:54.788Z",
            "tm_update": "2022-04-11T06:10:58.431Z"
        }
    }

.. _webhook-struct-webhook-queue_created:

queue_created
-------------
This event is not sent to customers. No webhook is delivered when a queue is created. Use ``GET /queues`` to read the current queues, and the ``queuecall_*`` events below to follow the calls in a queue.

.. _webhook-struct-webhook-queue_updated:

queue_updated
-------------
This event is not sent to customers. No webhook is delivered when a queue is updated. Use ``GET /queues`` to read the current queues, and the ``queuecall_*`` events below to follow the calls in a queue.

.. _webhook-struct-webhook-queue_deleted:

queue_deleted
-------------
This event is not sent to customers. No webhook is delivered when a queue is deleted. Use ``GET /queues`` to read the current queues, and the ``queuecall_*`` events below to follow the calls in a queue.

.. _webhook-struct-webhook-queuecall_created:

queuecall_created
-----------------
The notification message for the queuecall create.

.. code::

    {
        "type": "queuecall_created",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"queuecall_created"``.
* ``data`` (Object): The detail of queuecall. See detail :ref:`here <queue-struct-queuecall>`.

Example
+++++++

.. code::

    {
        "type": "queuecall_created",
        "data": {
            "id": "c7c1e226-8c86-4b43-9606-2d5bb2059a09",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "reference_type": "call",
            "reference_id": "1fe1356f-3f7f-4ff9-9d33-08136b38f506",
            "status": "initiating",
            "service_agent_id": "00000000-0000-0000-0000-000000000000",
            "tm_create": "2022-03-29T15:07:46.111715Z",
            "tm_service": null,
            "tm_update": null,
            "tm_delete": null
        }
    }

.. _webhook-struct-webhook-queuecall_connecting:

queuecall_connecting
--------------------
Notification message for queuecall is connecting: an agent is being called. The caller is not connected yet. Sent once for each agent called, so one queuecall can send it several times.

.. code::

    {
        "type": "queuecall_connecting",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"queuecall_connecting"``.
* ``data`` (Object): The detail of queuecall. See detail :ref:`here <queue-struct-queuecall>`.

Example
+++++++

.. code::

    {
        "type": "queuecall_connecting",
        "data": {
            "id": "c7c1e226-8c86-4b43-9606-2d5bb2059a09",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "reference_type": "call",
            "reference_id": "1fe1356f-3f7f-4ff9-9d33-08136b38f506",
            "status": "connecting",
            "service_agent_id": "eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b",
            "tm_create": "2022-03-29T15:07:46.111715Z",
            "tm_service": null,
            "tm_update": "2022-03-29T15:08:02.233858Z",
            "tm_delete": null
        }
    }

.. _webhook-struct-webhook-queuecall_waiting:

queuecall_waiting
-----------------
The notification message for the queuecall is waiting for an agent. It is also sent each time a called agent does not answer and the queuecall returns to ``waiting``.

.. code::

    {
        "type": "queuecall_waiting",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"queuecall_waiting"``.
* ``data`` (Object): The detail of queuecall. See detail :ref:`here <queue-struct-queuecall>`.

Example
+++++++

.. code::

    {
        "type": "queuecall_waiting",
        "data": {
            "id": "c7c1e226-8c86-4b43-9606-2d5bb2059a09",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "reference_type": "call",
            "reference_id": "1fe1356f-3f7f-4ff9-9d33-08136b38f506",
            "status": "waiting",
            "service_agent_id": "00000000-0000-0000-0000-000000000000",
            "tm_create": "2022-03-29T15:07:46.111715Z",
            "tm_service": null,
            "tm_update": "2022-03-29T15:07:46.111715Z",
            "tm_delete": null
        }
    }


.. _webhook-struct-webhook-queuecall_serviced:

queuecall_serviced
------------------
The notification message for the queuecall is serviced: the agent has answered and the caller is connected to the agent.

.. code::

    {
        "type": "queuecall_serviced",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"queuecall_serviced"``.
* ``data`` (Object): The detail of queuecall. See detail :ref:`here <queue-struct-queuecall>`.

Example
+++++++

.. code::

    {
        "type": "queuecall_serviced",
        "data": {
            "id": "c7c1e226-8c86-4b43-9606-2d5bb2059a09",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "reference_type": "call",
            "reference_id": "1fe1356f-3f7f-4ff9-9d33-08136b38f506",
            "status": "service",
            "service_agent_id": "eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b",
            "duration_waiting": 18699,
            "tm_create": "2022-03-29T15:07:46.111715Z",
            "tm_service": "2022-03-29T15:08:04.811442Z",
            "tm_update": "2022-03-29T15:08:04.811442Z",
            "tm_delete": null
        }
    }

.. _webhook-struct-webhook-queuecall_done:

queuecall_done
-----------------
The notification message for the queuecall is done.

.. code::

    {
        "type": "queuecall_done",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"queuecall_done"``.
* ``data`` (Object): The detail of queuecall. See detail :ref:`here <queue-struct-queuecall>`.

Example
+++++++

.. code::

    {
        "type": "queuecall_done",
        "data": {
            "id": "c7c1e226-8c86-4b43-9606-2d5bb2059a09",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "reference_type": "call",
            "reference_id": "1fe1356f-3f7f-4ff9-9d33-08136b38f506",
            "status": "done",
            "service_agent_id": "eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b",
            "duration_waiting": 18699,
            "duration_service": 21003,
            "tm_create": "2022-03-29T15:07:46.111715Z",
            "tm_service": "2022-03-29T15:08:04.811442Z",
            "tm_update": "2022-03-29T15:08:25.814885Z",
            "tm_delete": null
        }
    }

.. _webhook-struct-webhook-queuecall_abandoned:

queuecall_abandoned
-------------------
The notification message for the queuecall is abandoned.

.. code::

    {
        "type": "queuecall_abandoned",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"queuecall_abandoned"``.
* ``data`` (Object): The detail of queuecall. See detail :ref:`here <queue-struct-queuecall>`.

.. _webhook-struct-webhook-agent_created:

agent_created
-------------
The notification message for the agent create.

.. code::

    {
        "type": "agent_created",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"agent_created"``.
* ``data`` (Object): The detail of agent. See detail :ref:`here <agent-struct-agent>`.

.. _webhook-struct-webhook-agent_updated:

agent_updated
-------------
The notification message sent when the agent's permission is changed. Changes of the name, detail, ring method, password, tags and addresses do not send this event. Status changes are sent as ``agent_status_updated``.

.. code::

    {
        "type": "agent_updated",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"agent_updated"``.
* ``data`` (Object): The detail of agent. See detail :ref:`here <agent-struct-agent>`.

.. _webhook-struct-webhook-agent_deleted:

agent_deleted
-------------
The notification message for the agent delete.

.. code::

    {
        "type": "agent_deleted",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"agent_deleted"``.
* ``data`` (Object): The detail of agent. See detail :ref:`here <agent-struct-agent>`.

.. _webhook-struct-webhook-agent_status_updated:

agent_status_updated
--------------------
The notification message for the agent's status update.

.. code::

    {
        "type": "agent_status_updated",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"agent_status_updated"``.
* ``data`` (Object): The detail of agent. See detail :ref:`here <agent-struct-agent>`.

Example
+++++++

.. code::

    {
        "type": "agent_status_updated",
        "data": {
            "id": "eb1ac5c0-ff63-47e2-bcdb-5da9c336eb4b",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "username": "agent@example.com",
            "name": "test agent 1",
            "detail": "test agent",
            "ring_method": "ringall",
            "status": "available",
            "permission": 16,
            "tag_ids": [
                "d7450dda-21e0-4611-b09a-8d771c50a5e6"
            ],
            "addresses": [
                {
                    "type": "tel",
                    "target": "+15559876543"
                }
            ],
            "direct_hash": "direct.a1b2c3d4e5f6",
            "tm_create": "2021-11-29T06:09:07.263846Z",
            "tm_update": "2022-03-29T15:08:00.8149Z"
        }
    }

.. _webhook-struct-webhook-message_created:

message_created
----------------
The notification message for a new SMS message (sent or received).

.. code::

    {
        "type": "message_created",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"message_created"``.
* ``data`` (Object): The detail of the message. See detail :ref:`here <message-struct-message>`.

Example
+++++++

.. code::

    {
        "type": "message_created",
        "data": {
            "id": "a5d2114a-8e84-48cd-8bb2-c406eeb08cd1",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "type": "sms",
            "source": {
                "type": "tel",
                "target": "+15551234567"
            },
            "targets": [
                {
                    "destination": {
                        "type": "tel",
                        "target": "+15559876543"
                    },
                    "status": "queued",
                    "parts": 1,
                    "tm_update": null
                }
            ],
            "text": "Hello, this is test message.",
            "direction": "outbound",
            "tm_create": "2022-03-13T15:11:05.235717Z",
            "tm_update": null,
            "tm_delete": null
        }
    }

.. _webhook-struct-webhook-message_updated:

message_updated
----------------
The notification message for an SMS message's delivery status update.

.. code::

    {
        "type": "message_updated",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"message_updated"``.
* ``data`` (Object): The detail of the message. See detail :ref:`here <message-struct-message>`.

.. _webhook-struct-webhook-email_created:

email_created
--------------
The notification message for a new outbound email. It is sent when the email is created, before the email is handed to the mail provider.

.. code::

    {
        "type": "email_created",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"email_created"``.
* ``data`` (Object): The detail of the email. See detail :ref:`here <email-struct-email>`.

Example
+++++++

.. code::

    {
        "type": "email_created",
        "data": {
            "id": "1f25e6c9-6709-44d1-b93e-a5f1c5f80411",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "source": {
                "type": "email",
                "target": "service@voipbin.net",
                "target_name": "voipbin service"
            },
            "destinations": [
                {
                    "type": "email",
                    "target": "recipient@example.com"
                }
            ],
            "status": "initiated",
            "subject": "Hello from VoIPBin",
            "content": "This is a test email sent via the VoIPBin API.",
            "attachments": [],
            "tm_create": "2025-03-14T19:04:01.16025Z",
            "tm_update": null,
            "tm_delete": null
        }
    }

.. _webhook-struct-webhook-email_updated:

email_updated
--------------
The notification message for an email's delivery status update (e.g. ``processed``, ``delivered``, ``bounce``).

.. code::

    {
        "type": "email_updated",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"email_updated"``.
* ``data`` (Object): The detail of the email. See detail :ref:`here <email-struct-email>`.

.. _webhook-struct-webhook-email_deleted:

email_deleted
--------------
The notification message for an email delete.

.. code::

    {
        "type": "email_deleted",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"email_deleted"``.
* ``data`` (Object): The detail of the email. See detail :ref:`here <email-struct-email>`.

.. _webhook-struct-webhook-webchat_message_created:

webchat_message_created
------------------------
The notification message for a new webchat message (inbound from the visitor or outbound from Flow/AI/an agent).

.. code::

    {
        "type": "webchat_message_created",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"webchat_message_created"``.
* ``data`` (Object): The detail of the webchat message. See detail :ref:`here <webchat-struct-message>`.

Example
+++++++

.. code::

    {
        "type": "webchat_message_created",
        "data": {
            "id": "b1c2d3e4-f5a6-7890-bcde-f12345678901",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "widget_id": "550e8400-e29b-41d4-a716-446655440000",
            "session_id": "7a1bcb1a-1b8e-4f5c-9a6d-3e2f1a0b4c5d",
            "direction": "inbound",
            "status": "sent",
            "sender_id": "00000000-0000-0000-0000-000000000000",
            "text": "Hi, I need help with my order",
            "tm_create": "2025-03-14T19:04:01.16025Z",
            "tm_delete": null
        }
    }

.. _webhook-struct-webhook-webchat_session_ended:

webchat_session_ended
-----------------------
The notification message for a webchat session that was ended via ``POST /webchat_sessions/{id}/end``.

.. code::

    {
        "type": "webchat_session_ended",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"webchat_session_ended"``.
* ``data`` (Object): The detail of the webchat session. See detail :ref:`here <webchat-struct-session>`.

.. _webhook-struct-webhook-conversation_created:

conversation_created
----------------------
The notification message for a new conversation.

.. code::

    {
        "type": "conversation_created",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"conversation_created"``.
* ``data`` (Object): The detail of the conversation. See detail :ref:`here <conversation-struct-conversation>`.

Example
+++++++

.. code::

    {
        "type": "conversation_created",
        "data": {
            "id": "bdc9d9f5-706c-4e2d-9be7-7dc1e5fd45a0",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "owner_type": "",
            "owner_id": "00000000-0000-0000-0000-000000000000",
            "account_id": "00000000-0000-0000-0000-000000000000",
            "name": "SMS · +673802",
            "detail": "SMS conversation",
            "type": "message",
            "self": {
                "type": "tel",
                "target": "+14703298699"
            },
            "peer": {
                "type": "tel",
                "target": "+673802"
            },
            "tm_create": "2022-06-23T05:05:40.950834Z",
            "tm_update": null,
            "tm_delete": null
        }
    }

.. _webhook-struct-webhook-conversation_updated:

conversation_updated
----------------------
The notification message for a conversation update (e.g. assignment to an agent).

.. code::

    {
        "type": "conversation_updated",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"conversation_updated"``.
* ``data`` (Object): The detail of the conversation. See detail :ref:`here <conversation-struct-conversation>`.

.. _webhook-struct-webhook-conversation_handoff_updated:

conversation_handoff_updated
--------------------------------
The notification message for a change of the request for a person or of the responder of a ``poppy`` conversation.

.. code::

    {
        "type": "conversation_handoff_updated",
        "data": {
            "id": "a7bc0fd4-1f5a-4f0b-9b61-0e6a7b1f4c2d",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "owner_type": "",
            "owner_id": "00000000-0000-0000-0000-000000000000",
            "type": "poppy",
            ...
            "handoff": "pending",
            "responder": "agent",
            "reason": "requested"
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"conversation_handoff_updated"``.
* ``data`` (Object): The detail of the conversation (see :ref:`here <conversation-struct-conversation>`) with these fields.

  * ``handoff`` (enum string): ``pending`` while a person is asked for, otherwise ``none``.
  * ``responder`` (enum string): ``human`` while an agent of the customer answers, otherwise ``agent``.
  * ``reason`` (enum string): What happened: ``requested``, ``assigned``, ``unassigned``, ``canceled``, ``expired`` or ``closed``. ``closed`` is sent only when a conversation with a pending request is closed.

.. _webhook-struct-webhook-conversation_message_created:

conversation_message_created
-------------------------------
The notification message for a new message within a conversation.

.. code::

    {
        "type": "conversation_message_created",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"conversation_message_created"``.
* ``data`` (Object): The detail of the conversation message. See detail :ref:`here <conversation-struct-message>`.

Example
+++++++

.. code::

    {
        "type": "conversation_message_created",
        "data": {
            "id": "cc46341b-f00a-452f-b527-19c85d030eaf",
            "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
            "conversation_id": "64558b45-40a8-43db-b814-9c0dbf6d47b5",
            "direction": "incoming",
            "status": "done",
            "reference_type": "line",
            "reference_id": "00000000-0000-0000-0000-000000000000",
            "source": {
                "type": "line",
                "target": "Ud871bcaf7c3ad13d2a0b0d78a42a287f"
            },
            "destination": {
                "type": "line"
            },
            "text": "안녕",
            "tm_create": "2022-06-24T04:28:51.558082Z",
            "tm_update": null,
            "tm_delete": null
        }
    }

.. _webhook-struct-webhook-conversation_message_updated:

conversation_message_updated
-------------------------------
The notification message for a conversation message's status update.

.. code::

    {
        "type": "conversation_message_updated",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"conversation_message_updated"``.
* ``data`` (Object): The detail of the conversation message. See detail :ref:`here <conversation-struct-message>`.

.. _webhook-struct-webhook-conversation_message_deleted:

conversation_message_deleted
-------------------------------
The notification message for a conversation message delete. The API has no endpoint that deletes a conversation message, so you do not receive this event through normal API use.

.. code::

    {
        "type": "conversation_message_deleted",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"conversation_message_deleted"``.
* ``data`` (Object): The detail of the conversation message. See detail :ref:`here <conversation-struct-message>`.

.. _webhook-struct-webhook-account_created:

account_created
-----------------
The notification message for a new conversation account.

.. code::

    {
        "type": "account_created",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"account_created"``.
* ``data`` (Object): The detail of the conversation account. See detail :ref:`here <conversation-struct-account>`.

.. _webhook-struct-webhook-account_updated:

account_updated
-----------------
The notification message for a conversation account update.

.. code::

    {
        "type": "account_updated",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"account_updated"``.
* ``data`` (Object): The detail of the conversation account. See detail :ref:`here <conversation-struct-account>`.

.. _webhook-struct-webhook-account_deleted:

account_deleted
-----------------
The notification message for a conversation account delete.

.. code::

    {
        "type": "account_deleted",
        "data": {
            ...
        }
    }

* ``type`` (enum string): The webhook type. Value: ``"account_deleted"``.
* ``data`` (Object): The detail of the conversation account. See detail :ref:`here <conversation-struct-account>`.
