.. _tag-tutorial:

Tutorial
========

Prerequisites
+++++++++++++

Before working with tags, you need:

* An authentication token from ``POST /auth/login``, or an access key. Send an access key as the ``accesskey`` query parameter, not as ``token`` or in the ``Authorization`` header (see :ref:`Accesskey <accesskey-overview>`).

.. note:: **AI Implementation Hint**

   Tag names are not checked for duplicates, so two tags can have the same name. After creating a tag, use its ``id`` (UUID) when assigning it to agents via ``PUT /agents/{id}/tag_ids`` or when configuring queue requirements via ``POST /queues``. Tags by themselves have no effect until assigned to agents and referenced by queues.

Create a new tag
----------------

.. code::

    $ curl --location --request POST 'https://api.voipbin.net/v1.0/tags?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "test tag",
            "detail": "test tag example"
        }'

    {
        "id": "d7450dda-21e0-4611-b09a-8d771c50a5e6",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "test tag",
        "detail": "test tag example",
        "tm_create": "2022-10-22T16:16:16.874761Z",
        "tm_update": null,
        "tm_delete": null
    }

Get a list of tags
-------------------

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/tags?token=<YOUR_AUTH_TOKEN>'

    {
        "result": [
            {
                "id": "d7450dda-21e0-4611-b09a-8d771c50a5e6",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "name": "test tag",
                "detail": "test tag example",
                "tm_create": "2022-10-22T16:16:16.874761Z",
                "tm_update": null,
                "tm_delete": null
            }
        ],
        "next_page_token": "2022-10-22T16:16:16.874761Z"
    }

Get a specific tag
-------------------

.. code::

    $ curl --location --request GET 'https://api.voipbin.net/v1.0/tags/d7450dda-21e0-4611-b09a-8d771c50a5e6?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "d7450dda-21e0-4611-b09a-8d771c50a5e6",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "test tag",
        "detail": "test tag example",
        "tm_create": "2022-10-22T16:16:16.874761Z",
        "tm_update": null,
        "tm_delete": null
    }

Update a tag
------------

.. code::

    $ curl --location --request PUT 'https://api.voipbin.net/v1.0/tags/d7450dda-21e0-4611-b09a-8d771c50a5e6?token=<YOUR_AUTH_TOKEN>' \
        --header 'Content-Type: application/json' \
        --data-raw '{
            "name": "test tag updated",
            "detail": "test tag example updated"
        }'

    {
        "id": "d7450dda-21e0-4611-b09a-8d771c50a5e6",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "test tag updated",
        "detail": "test tag example updated",

        "tm_create": "2022-10-22T16:16:16.874761Z",
        "tm_update": "2022-10-22T16:20:16.874761Z",
        "tm_delete": null
    }

Delete a tag
------------

.. code::

    $ curl --location --request DELETE 'https://api.voipbin.net/v1.0/tags/d7450dda-21e0-4611-b09a-8d771c50a5e6?token=<YOUR_AUTH_TOKEN>'

    {
        "id": "d7450dda-21e0-4611-b09a-8d771c50a5e6",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "test tag updated",
        "detail": "test tag example updated",
        "tm_create": "2022-10-22T16:16:16.874761Z",
        "tm_update": "2022-10-22T16:25:16.874761Z",
        "tm_delete": "2022-10-22T16:25:16.874761Z"
    }
