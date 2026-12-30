.. _contact-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free (contacts are organizational records with no per-operation charges)
   * **Async:** No. All contact CRUD operations are synchronous and return the result immediately.

VoIPBin's Contact API provides CRM-style contact management for organizing and enriching communication workflows. Each contact can hold multiple phone numbers, email addresses, and tags, enabling caller ID enrichment, routing decisions, and integration with external CRM systems.

With the Contact API you can:

- Create and manage contacts with structured personal and company information
- Store multiple phone numbers and email addresses per contact
- Look up contacts by phone number (E.164) or email address
- Assign tags for categorization and routing
- Track contact origin and link to external CRM systems


How Contacts Work
-----------------
Contacts act as the central identity record for people your platform communicates with.

**Contact Architecture**

::

    +-----------------------------------------------------------------------+
    |                        Contact System                                 |
    +-----------------------------------------------------------------------+

    +-------------------+
    |     Contact       |
    |  (identity record)|
    +--------+----------+
             |
             | has many
             v
    +--------+----------+--------+----------+--------+----------+
    |                   |                   |                   |
    v                   v                   v                   v
    +----------+   +----------+   +----------+   +----------+
    |  Phone   |   |  Email   |   |   Tags   |   | External |
    | Numbers  |   | Addrs    |   |          |   |   ID     |
    +----------+   +----------+   +----------+   +----------+
         |              |              |              |
         v              v              v              v
    +---------+   +---------+   +---------+   +-----------+
    | Lookup  |   | Lookup  |   | Label   |   | CRM       |
    | by phone|   | by email|   | & group |   | reference |
    +---------+   +---------+   +---------+   +-----------+

**Key Components**

- **Contact**: A person or entity with name, company, and job title
- **Addresses**: A unified list of phone numbers and email addresses per contact. Each address has a ``type`` of either ``tel`` (E.164-normalized phone number) or ``email``, an optional free-form ``name`` label (e.g. "Mobile", "Work") and ``detail`` note, and an ``is_primary`` flag. There is no fixed enum of address sub-types beyond ``tel``/``email`` — labels like "mobile" or "work" are just optional free text, not a constrained category.
- **Tags**: Labels for categorization. They are returned as ``tag_ids`` and are not used to select queue agents
- **Source**: A label for how the contact was created (manual, import, api, sync). The caller sets it on creation; it is ``manual`` when omitted
- **External ID**: Reference to an external CRM record. VoIPBin stores it and does not check it for duplicates


Contact Lookup
--------------
Find contacts by phone number or email address. This is useful for enriching incoming calls or messages with caller identity.

**Lookup by Phone Number**

::

    Incoming Call: +15551234567
         |
         v
    +--------------------------------------------+
    | GET https://api.voipbin.net/v1.0/contacts/lookup?phone=%2B15551234567 |
    +--------------------------------------------+
         |
         v
    +--------------------------------------------+
    | Contact Found:                             |
    |   Name: John Smith                         |
    |   Company: Acme Corp                       |
    |   tag_ids: [<vip-tag-id>]                  |
    +--------------------------------------------+
         |
         v
    Route to VIP queue / display caller info

**Lookup by Email**

::

    Incoming Email: john@acme.com
         |
         v
    +--------------------------------------------+
    | GET https://api.voipbin.net/v1.0/contacts/lookup?email=john@acme.com |
    +--------------------------------------------+
         |
         v
    Contact matched → enrich conversation context

Phone numbers are matched in E.164 format for reliable international matching. Email addresses are matched case-insensitively.

.. note:: **AI Implementation Hint**

   When using phone number lookup, the ``+`` character must be URL-encoded as ``%2B``. For example: ``GET https://api.voipbin.net/v1.0/contacts/lookup?phone=%2B15551234567``. Omitting this encoding will result in the ``+`` being interpreted as a space and the lookup will fail.


.. _contact-overview-starred:

Starred Contacts
----------------
An agent can star the contacts it works with often. A star is private to the agent: other agents of the same customer never see it. Stars exist only on the agent surface (``/service_agents/*``).

+--------+---------------------------------------------+------------------------------------------------------------------------------------------+
| Method | Endpoint                                    | Description                                                                              |
+========+=============================================+==========================================================================================+
| PUT    | ``/service_agents/contacts/{id}/star``      | Star the contact. Idempotent: an already starred contact returns the existing star.      |
+--------+---------------------------------------------+------------------------------------------------------------------------------------------+
| DELETE | ``/service_agents/contacts/{id}/star``      | Remove the star. Idempotent: a contact that is not starred also returns ``200``.         |
+--------+---------------------------------------------+------------------------------------------------------------------------------------------+
| GET    | ``/service_agents/contacts?starred=true``   | The contacts the calling agent has starred, in the same schema as the contact list.      |
+--------+---------------------------------------------+------------------------------------------------------------------------------------------+
| GET    | ``/service_agents/contact_stars``           | The calling agent's stars as ``contact_id`` entries, newest star first.                  |
+--------+---------------------------------------------+------------------------------------------------------------------------------------------+

**Star a contact**

.. code::

    $ curl -X PUT 'https://api.voipbin.net/v1.0/service_agents/contacts/<contact-id>/star?token=<token>'

    {
        "contact_id": "b2c3d4e5-f6a7-8901-bcde-f12345678901",
        "starred": true,
        "tm_create": "2026-11-02T09:15:30.123456Z"
    }

Removing the star returns ``{"contact_id": "<contact-id>", "starred": false}`` without ``tm_create``. A contact that does not exist, was deleted, or belongs to another customer returns ``404``.

**List the starred contacts**

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/service_agents/contacts?starred=true&page_size=50&token=<token>'

The response has the same shape as the plain contact list. The order and the page token are also the same: the contact's ``tm_create``, newest first, and the next page token is the ``tm_create`` of the last returned contact. The list is **not** ordered by the time the contact was starred. ``starred=false`` or omitting the parameter returns every contact. Starred contacts that were deleted are left out.

**List the star entries**

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/service_agents/contact_stars?page_size=100&token=<token>'

Returns ``{"result": [{"contact_id": "...", "starred": true, "tm_create": "..."}], "next_page_token": "..."}``, newest star first. The page token is the ``tm_create`` of the last star. Use it to mark the starred rows of a contact list or a contact detail screen without fetching the contacts again.

.. note:: **AI Implementation Hint**

   The agent a star belongs to always comes from the authentication token. There is no ``agent_id`` parameter, so an agent cannot read or change another agent's stars. Use ``GET /service_agents/contacts?starred=true`` for a "Starred" tab (one call returns the contact objects), and ``GET /service_agents/contact_stars`` to decorate an already loaded list.


Source Tracking
---------------
Each contact has a ``source`` label that tells how it was created. The caller sets it in ``POST /contacts``. VoIPBin does not detect it, and stores ``manual`` when it is omitted.

**Source Values**

+----------+------------------------------------------------------------------+
| Source   | Description                                                      |
+==========+==================================================================+
| manual   | Created by a user. The default when ``source`` is omitted        |
+----------+------------------------------------------------------------------+
| import   | Set by your import tool for bulk-loaded contacts                 |
+----------+------------------------------------------------------------------+
| api      | Set by your integration for contacts created by a program        |
+----------+------------------------------------------------------------------+
| sync     | Set by your integration for contacts copied from a CRM           |
+----------+------------------------------------------------------------------+


External CRM Integration
-------------------------
The ``external_id`` field links a contact to its record in an external CRM system such as Salesforce, HubSpot, or Zoho. VoIPBin stores the value and returns it. Your integration does the synchronization.

**Integration Pattern**

::

    External CRM                     VoIPBin
    +-------------------+            +-------------------+
    | Salesforce        |            | Contact           |
    | Contact ID:       |   sync     | external_id:      |
    | 003Dn00000X1234   |----------->| 003Dn00000X1234   |
    | Name: John Smith  |            | source: sync      |
    +-------------------+            +-------------------+

**Use Cases**

- **Record Mapping**: Find the CRM record of a VoIPBin contact from its ``external_id``
- **Synchronization by Your Integration**: Your code copies changes between VoIPBin and your CRM. VoIPBin does not contact the CRM
- **Duplicate Check by Your Integration**: Keep the CRM ID and the contact ``id`` in your system. ``external_id`` is not unique, and contacts cannot be searched by it


.. _contact-overview-key_features:

Key Features and Use Cases
--------------------------
Contacts support various communication and organizational workflows.

**Caller ID Enrichment**

::

    Incoming Call
         |
         v
    Lookup contact by phone number
         |
         v
    +--------------------------------------------+
    | Display to agent:                          |
    |   Caller: John Smith                       |
    |   Company: Acme Corp                       |
    |   Tags: enterprise, vip                    |
    |   Previous interactions: 12                |
    +--------------------------------------------+

**Contact-Based Routing**

::

    Incoming Call from known contact
         |
         v
    Lookup contact → check tags
         |
         v
    +--------------------------------------------+
    | Contact Tags: [enterprise, spanish]        |
    |                                            |
    | Route to: Enterprise Spanish Support Queue |
    +--------------------------------------------+

.. note:: **Two independent tag mechanisms**

   Flows have no action or variable that reads a contact's tags. To route as shown above, let your own server decide: use a ``fetch`` action, read the caller number with ``GET /calls/{id}`` using the ``reference_id`` of the request, look up the caller with ``GET /contacts/lookup``, and return the actions that join the *specific queue*, each with its own ``id`` (UUID). Once the call reaches a queue, agent selection is a separate step that filters by *agent* tags against the *queue's* ``tag_ids`` (see :ref:`Agent Searching <queue-overview>`) -- contact tags themselves are not consulted at agent-selection time. To guarantee skill-matched agents, use one queue per skill combination with a single tag for that combination. A queue with several tags accepts an agent who has any one of them.

**Multi-Channel Contact History**

::

    Contact: John Smith
    +--------------------------------------------+
    | Addresses:                                  |
    |   +15551234567 (tel, "Mobile", primary)    |
    |   +15559876543 (tel, "Work")               |
    |   john@acme.com (email, "Work")            |
    |   john.smith@gmail.com (email, "Personal") |
    |                                            |
    | All channels linked to one identity        |
    +--------------------------------------------+


Best Practices
--------------

**1. Phone Number Format**

- Always provide phone numbers in E.164 format (e.g., +15551234567)
- The system removes spaces and punctuation from numbers. It does not add a missing ``+`` or country code
- ``is_primary`` marks the main address. A contact has one primary address across phone numbers and emails, and VoIPBin does not choose it automatically for outbound calls or messages

**2. Contact Organization**

- Use tags to categorize contacts (e.g., vip, enterprise, partner)
- Set ``source`` accurately to track where contacts originate
- Use ``external_id`` when integrating with external CRM systems

**3. Lookup Best Practices**

- Use phone lookup for incoming call enrichment
- Use email lookup for incoming message enrichment
- A phone number or email address belongs to at most one contact per customer, so a lookup returns that contact or ``404``

**4. Data Quality**

- Keep display names consistent (first + last name)
- Use the address ``name`` label (e.g. "Work", "Personal") to help distinguish multiple addresses of the same ``type``
- Remove outdated phone numbers and emails regularly


Troubleshooting
---------------

* **Phone number lookup returns no results:**
    * **Cause:** The phone number is not in E.164 format, or the ``+`` is not URL-encoded as ``%2B``.
    * **Fix:** Ensure the number starts with ``+`` followed by country code and subscriber number (e.g., ``+15551234567``). URL-encode the ``+`` as ``%2B`` in the query string.

* **Duplicate contacts created during re-import:**
    * **Cause:** VoIPBin does not compare ``external_id``. Contacts with the same ``external_id`` can be created more than once.
    * **Fix:** Before you create a contact, look it up with ``GET /contacts/lookup`` by phone number or email, or keep the CRM ID and the contact ``id`` in your system. A contact whose phone number or email already belongs to another contact is rejected with ``409`` (reason ``ADDRESS_ALREADY_EXISTS``).

* **Contact lookup by email returns wrong contact:**
    * **Cause:** The email address is registered on a different contact than you expect. An address belongs to one contact per customer.
    * **Fix:** Remove the address from that contact with ``DELETE /contacts/{id}/addresses/{address_id}`` and add it to the right one, or use the contact ID directly if you know the specific record.

* **404 Not Found when accessing a contact:**
    * **Cause:** The contact UUID does not exist or the contact was deleted. A contact of another customer returns ``403`` (reason ``PERMISSION_DENIED``).
    * **Fix:** Verify the UUID was obtained from a recent ``GET https://api.voipbin.net/v1.0/contacts`` list call with your authentication token.


Related Documentation
---------------------

- :ref:`Contact Addresses Overview <contact-address-overview>` - Standalone address resource: unresolved addresses, cross-contact search, and claiming
- :ref:`Contact Cases Overview <contact-case-overview>` - Case management for grouping and tracking related interactions with a contact
- :ref:`Peer Events Overview <contact-peer-event-overview>` - Raw interaction/activity log for a contact's addresses
- :ref:`Tag Overview <tag-overview>` - Tag management for contact categorization
- :ref:`Agent Overview <agent-overview>` - Agents that interact with contacts
- :ref:`Queue Overview <queue-overview>` - Routing based on contact attributes
- :ref:`Conversation Overview <conversation-overview>` - Conversations with contacts
