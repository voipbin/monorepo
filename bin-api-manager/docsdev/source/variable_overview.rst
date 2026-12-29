.. _variable-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free -- Variables are part of flow execution and do not incur separate charges.
   * **Async:** No. Variables are resolved synchronously at the time each flow action executes. There is no separate API endpoint for variables; they are used within flow action definitions.

VoIPBin provides a powerful feature called Variables, enabling users to define, manipulate, and reference dynamic values throughout the lifecycle of a flow execution. Variables act as flexible placeholders for data that may change over time—such as user input, call metadata, or results from other applications—and can be injected into any compatible action in the flow.

This mechanism introduces contextual awareness and reactivity to flow logic, allowing users to build intelligent, data-driven call and messaging workflows that adapt in real time to current conditions and external inputs.

.. note:: **AI Implementation Hint**

   Variable syntax is ``${voipbin.<category>.<field>}`` for system variables and ``${<custom_key>}`` for user-defined variables. If a variable does not exist or is null, the placeholder is replaced with an empty string. Variables are scoped to the current activeflow instance and do not persist after the flow ends.

.. image:: _static/images/variable_overview_action.png
   :alt: Variable substitution
   :width: 300px
   :align: center


.. _variable-overview-variable_use:

Using Variables in Flows
========================

Variables can be used within flow actions by referencing them using the following syntax:

.. code::

    Hello, ${voipbin.call.destination.name}.

    -> Hello, Batman.

At runtime, VoIPBin resolves this placeholder and replaces it with the actual value stored in the variable. This process occurs at the time the action is executed, ensuring that the most up-to-date value is used—even if the variable was set earlier or modified by another action.

.. image:: _static/images/variable_overview_substitute.png
   :alt: Variable substitution
   :width: 100%
   :align: center

Variables can be used in any field that supports templating. For example:

* Setting dynamic text in TTS or message actions
* Referencing phone numbers or user identifiers for routing or lookup
* Embedding values in external API calls via webhooks
* Controlling logic in conditional (branch) or fork actions

VoIPBin supports nested variables and safely resolves deep paths like:

.. code::

    Hello, ${voipbin.invalid.variable}.

    -> Hello, .

If a variable does not exist or is null, the placeholder will be replaced with an empty string unless otherwise specified.

.. _variable-overview-dynamic_values:

Capturing and Setting Dynamic Values
====================================

Variables can be populated in several ways:

Automatically by the system 
---------------------------

VoIPBin injects key metadata about the call or message, such as:

* voipbin.call.source.name
* voipbin.call.destination.number
* voipbin.message.source.number

By actions within the flow
--------------------------

Certain actions can store values as variables based on runtime results:

* transcribe can store transcription results
* recording can store the recording info
* queueing can store the queueed call info.

Manually via variable_set action
--------------------------------

Developers can explicitly define or override values in the flow.

.. code::

    {
        "type": "variable_set",
        "option": {
            "key": "user_selected_option",
            "value": "some_value"
        }
    }

Variables set during execution are scoped to the current flow instance, meaning they persist only during the lifetime of that flow unless explicitly passed elsewhere.

At creation time via the API
----------------------------

When you start a new flow through the API, you can seed custom variables directly in the request body using the optional ``variables`` field. This is the recommended way to pass per-request context (campaign IDs, customer names, tracking tokens) into a flow without hard-coding them into the flow definition.

The ``variables`` field is a flat key-value object. Each value must be a string, and each key becomes referenceable inside the flow as ``${<key>}``:

.. code::

    {
        "source": { "type": "tel", "target": "+155****4567" },
        "destinations": [ { "type": "tel", "target": "+155****6543" } ],
        "flow_id": "<your-flow-id>",
        "variables": {
            "campaign_id": "summer-2026",
            "customer_name": "Jane Doe"
        }
    }

Inside the flow, ``${customer_name}`` resolves to ``Jane Doe`` for that activeflow instance.

The ``variables`` field is currently accepted on:

* ``POST /calls`` - seeds variables into the call's activeflow.
* ``POST /activeflows`` - seeds variables into the created activeflow.

.. note:: **Limits and reserved keys**

   * Values are strings only. Non-string values are rejected.
   * Maximum 100 keys, 64KB total (keys + values), 32KB per individual value. The total is measured after reserved and empty keys are dropped.
   * Keys beginning with ``voipbin.`` or ``verify.`` are reserved for system variables and are silently ignored if supplied. Use your own namespace (e.g. ``campaign_id``, not ``voipbin.campaign_id``).
   * If a size or count limit is exceeded, the entire ``variables`` injection is discarded (all keys, not just the offending one). The call or activeflow is still created, but with no externally supplied variables. Reserved keys, by contrast, are dropped individually.

.. note:: **Keys beginning with** ``voipbin.poppy.``

   Keys beginning with ``voipbin.poppy.`` (compared after trimming spaces and ignoring case) can be written only by the platform. The ``variable_set`` action, the reset of a ``branch`` action and the AI ``set_variables`` tool do not write them: a ``variable_set`` action or a ``branch`` reset on such a key is skipped and the flow goes on, and ``set_variables`` returns a failed tool result and sets none of the given variables. Reading them with ``${...}`` is allowed. Use your own namespace for your variables.

.. note:: **Keys beginning with** ``verify.``

   Keys beginning with ``verify.`` (compared after trimming spaces and ignoring case) are written by the platform only. A ``variable_set`` action on such a key is skipped and the flow goes on, a key that is given when a call or an activeflow is created is dropped, and the AI ``set_variables`` tool returns a failed tool result and sets none of the given variables. Reading them with ``${...}`` is allowed. See :ref:`Variables <variable-variable>`.

Integration with Applications
=============================

Each application in VoIPBin can expose its own set of variables, which can be used by other parts of the flow. For example:

* Call Application: Sets variables like caller name, number, codec, and session info.
* SMS Application: Sets sender/receiver numbers and message content.
* AI and Chatbot Actions: Store extracted entities, intent, and raw responses.

Email, Recording, or Summary Services: Can expose post-processing data such as email status or transcription content.

Variables act as a shared communication layer between applications. This allows, for example, a transcription result to be emailed after a call ends, all within the same flow logic.

.. _variable-overview-best_practices:

Best Practices and Considerations
=================================

* Always validate input: Use branch or conditional logic to handle cases where variables may be missing or malformed.
* Avoid name collisions: Prefer namespaced keys (e.g., user.profile.email) to reduce risk of overwriting important data.
* Debugging: Use logging or flow monitoring to inspect variable states at different stages.
* Data persistence: Variables do not persist beyond a single flow execution unless saved externally (e.g., via webhook or external DB).

Troubleshooting
===============

* **Variable placeholder appears as literal text in output:**
    * **Cause:** Incorrect variable syntax (e.g., missing ``$`` prefix or curly braces).
    * **Fix:** Use the exact format ``${voipbin.<category>.<field>}`` for system variables or ``${<custom_key>}`` for user-defined variables. Verify the variable name is spelled correctly.

* **Variable resolves to an empty string:**
    * **Cause:** The variable does not exist, has not been set yet, or the referenced field is null.
    * **Fix:** Ensure the variable is set before the action that references it. Use a ``variable_set`` action earlier in the flow, or verify the system variable path is valid. Use branch/conditional logic to handle cases where the variable may be missing.

* **Custom variable value not persisting across actions:**
    * **Cause:** Variables are scoped to the current activeflow instance. If the flow restarts or a new activeflow is created, previous variables are lost.
    * **Fix:** Use a webhook or external storage to persist values that must survive across flow executions.

In conclusion, VoIPBin's Variable system is a core feature that enables dynamic, data-aware flows. By using variables effectively, developers can create tailored communication experiences that respond intelligently to the context of each interaction—whether through voice, messaging, or external integrations.
