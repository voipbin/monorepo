.. _tag-struct-tag:

Tag
======

.. _tag-struct-tag-tag:

Tag
---

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "name": "<string>",
        "detail": "<string>",
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The tag's unique identifier. Returned when creating via ``POST /tags`` or listing via ``GET /tags``.
* ``customer_id`` (UUID): The customer who owns this tag. Obtained from the ``id`` field of ``GET /customer``.
* ``name`` (String): Human-readable name for the tag. Not checked for uniqueness. Queues match agents by the tag ``id``, not by the name.
* ``detail`` (String): Detailed description of what this tag represents.
* ``tm_create`` (string, ISO 8601): Timestamp when the tag was created.
* ``tm_update`` (string, ISO 8601, nullable): Timestamp of the last update to any tag property. ``null`` if never updated.
* ``tm_delete`` (string, ISO 8601, nullable): Timestamp when the tag was deleted. ``null`` if not deleted.

.. note:: **AI Implementation Hint**

   Tag names are not checked for uniqueness, so two tags can have the same name. When assigning tags to agents via ``PUT /agents/{id}/tag_ids``, use the tag's ``id`` (UUID), not the tag name. ``tm_delete`` is ``null`` when the tag has **not** been deleted.

