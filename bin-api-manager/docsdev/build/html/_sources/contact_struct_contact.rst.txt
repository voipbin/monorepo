.. _contact-struct-contact:

Structures
==========

.. _contact-struct-contact-contact:

Contact
-------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "first_name": "<string>",
        "last_name": "<string>",
        "display_name": "<string>",
        "company": "<string>",
        "job_title": "<string>",
        "source": "<string>",
        "external_id": "<string>",
        "notes": "<string>",
        "addresses": [<Address>, ...],
        "tag_ids": ["<string>", ...],
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The contact's unique identifier. Returned when creating via ``POST /contacts`` or listing via ``GET /contacts``.
* ``customer_id`` (UUID): The customer who owns this contact. Obtained from ``GET /customer``.
* ``first_name`` (String): Contact's first name.
* ``last_name`` (String): Contact's last name.
* ``display_name`` (String): Contact's display name, typically "First Last".
* ``company`` (String): Contact's company or organization name.
* ``job_title`` (String): Contact's job title or role.
* ``source`` (enum string): How the contact was created. The value is set by the caller of ``POST /contacts`` and defaults to ``manual`` when omitted, also for contacts created via the API. See :ref:`Source <contact-struct-contact-source>`.
* ``external_id`` (String): Reference ID in an external CRM system (Salesforce, HubSpot, Zoho, etc.). VoIPBin only stores the value. It does not deduplicate or sync contacts by it.
* ``notes`` (String): Free-form notes about the contact. May include call summaries, preferences, or special instructions. Empty string if not set.
* ``addresses`` (Array of Object): Array of addresses (tel or email) associated with this contact. See :ref:`Address <contact-struct-contact-address>`.
* ``tag_ids`` (Array of UUID): Array of tag UUIDs assigned to this contact. Each tag ID is obtained from ``GET /tags``.
* ``tm_create`` (string, ISO 8601): Timestamp when the contact was created.
* ``tm_update`` (string, ISO 8601): Timestamp of the last update. ``null`` if never updated.
* ``tm_delete`` (string, ISO 8601): Timestamp of deletion (soft delete). ``null`` if not deleted.

.. _contact-struct-contact-source:

Source
------
How the contact was created.

+----------+------------------------------------------------------------------+
| Value    | Description                                                      |
+==========+==================================================================+
| manual   | Created by a user. The default when ``source`` is omitted        |
+----------+------------------------------------------------------------------+
| import   | Set by your import tool for bulk-loaded contacts                 |
+----------+------------------------------------------------------------------+
| api      | Set by your integration for contacts created by a program        |
+----------+------------------------------------------------------------------+
| sync     | Set by your integration for contacts copied from a CRM           |
+----------+------------------------------------------------------------------+

.. _contact-struct-contact-address:

Address
-------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "contact_id": "<string>",
        "type": "<string>",
        "target": "<string>",
        "target_name": "<string>",
        "name": "<string>",
        "detail": "<string>",
        "is_primary": <boolean>,
        "tm_create": "<string>"
    }

* ``id`` (UUID): The address entry's unique identifier. Returned when adding via ``POST /contacts/{id}/addresses``.
* ``customer_id`` (UUID): The customer who owns this address.
* ``contact_id`` (UUID): The contact this address belongs to.
* ``type`` (enum string): Address type. See :ref:`AddressType <contact-struct-contact-addresstype>`.
* ``target`` (String): The address value. E.164 format for ``tel`` (e.g., ``+155****4567``); email address for ``email`` (e.g., ``user@example.com``).
* ``target_name`` (String): Optional display name associated with the address (e.g., a caller-ID name reported by the network). Omitted if not set.
* ``name`` (String): Optional human-readable label for this address (e.g., "Main Office"). Omitted if not set. There is no fixed enum of sub-types (no "mobile"/"work"/"home"/"fax"/"personal" classification) — ``name`` is a free-form label, not a typed category.
* ``detail`` (String): Optional free-form notes about this address. Omitted if not set.
* ``is_primary`` (Boolean): Whether this is the primary address of the contact. A contact has one primary address across all types. Marking another address primary clears the previous one; when a create request marks several, the last one wins.
* ``tm_create`` (string, ISO 8601): Timestamp when the address was added.

.. _contact-struct-contact-addresstype:

AddressType
^^^^^^^^^^^

+----------+------------------------------------------------------------------+
| Value    | Description                                                      |
+==========+==================================================================+
| tel      | Phone number in E.164 format                                     |
+----------+------------------------------------------------------------------+
| email    | Email address                                                    |
+----------+------------------------------------------------------------------+
