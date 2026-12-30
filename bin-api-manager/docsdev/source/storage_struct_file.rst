.. _storage-struct-file:

File
=========

.. _storage-struct-file-file:

File
---------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "owner_type": "<string>",
        "owner_id": "<string>",
        "reference_type": "<string>",
        "reference_id": "<string>",
        "type": "<string>",
        "name": "<string>",
        "detail": "<string>",
        "filename": "<string>",
        "filesize": <number>,
        "uri_download": "<string>",
        "tm_download_expire": "<string>",
        "tm_create": "<string>",
        "tm_update": "<string>",
        "tm_delete": "<string>"
    }

* ``id`` (UUID): The file's unique identifier. Returned when uploading a file via ``POST /storage_files`` or listing via ``GET /storage_files``.
* ``customer_id`` (UUID): The customer who owns this file. Obtained from ``GET /customer``.
* ``owner_type`` (enum string): The type of owner for this file. Always ``agent``, also for a recording file and a file uploaded with an access key.
* ``owner_id`` (UUID): The agent who uploaded this file, obtained from ``GET /agents``. For a file uploaded with an access key it is the access key ID. Set to ``00000000-0000-0000-0000-000000000000`` for a recording file and for a media file of a received message.
* ``reference_type`` (enum string): The type of resource this file is associated with. See :ref:`Reference Type <storage-struct-file-reference-type>`.
* ``reference_id`` (UUID): The ID of the associated resource. Depending on ``reference_type``, obtained from ``GET /recordings`` or other endpoints. Set to ``00000000-0000-0000-0000-000000000000`` if no reference.
* ``type`` (enum string): The file type. See :ref:`File Type <storage-struct-file-type>`.
* ``name`` (String): A human-readable name for the file. May be empty if not explicitly set.
* ``detail`` (String): A longer description of the file's purpose or content. May be empty.
* ``filename`` (String): The original filename of the uploaded file (e.g., ``screenshot.png``, ``call_recording.wav``).
* ``filesize`` (Integer): The file size in bytes.
* ``uri_download`` (String): A time-limited signed URL for downloading the file. Check ``tm_download_expire`` before using. If expired, call ``GET /storage_files/{id}/file``, which redirects to a valid URL.
* ``tm_download_expire`` (string, ISO 8601): Expiration time of the ``uri_download``. After this time, the URL is no longer valid.
* ``tm_create`` (string, ISO 8601): Timestamp when the file was created.
* ``tm_update`` (string, ISO 8601, nullable): Timestamp of the last update to any file property. ``null`` if never updated.
* ``tm_delete`` (string, ISO 8601, nullable): Timestamp when the file was deleted. ``null`` if not deleted.

.. note:: **AI Implementation Hint**

   ``tm_update`` and ``tm_delete`` are ``null`` when the event has not yet occurred. For example, a ``null`` ``tm_delete`` means the file has not been deleted. The ``uri_download`` is a time-limited signed URL; always check ``tm_download_expire`` before using it. If expired, call ``GET /storage_files/{id}/file``, which redirects to a valid URL.

Example
+++++++

.. code::

    {
        "id": "0c0c305c-7a55-4395-85a8-ae4860f01393",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "owner_type": "agent",
        "owner_id": "62005165-7592-4ff7-9076-55bf491023f2",
        "reference_type": "",
        "reference_id": "00000000-0000-0000-0000-000000000000",
        "type": "",
        "name": "",
        "detail": "",
        "filename": "Screenshot from 2024-05-26 21-58-51.png",
        "filesize": 110881,
        "uri_download": "https://example.com/storage_url",
        "tm_download_expire": "2034-05-25T07:55:16.115684Z",
        "tm_create": "2024-05-27T07:55:16.515315Z",
        "tm_update": null,
        "tm_delete": null
    }

.. _storage-struct-file-reference-type:

Reference Type
--------------

All possible values for the ``reference_type`` field:

============== ==============================
Reference Type Description
============== ==============================
(empty)        The file has no associated resource. Typically for manually uploaded files. The ``reference_id`` will be ``00000000-0000-0000-0000-000000000000``.
normal         The file is associated with a normal (non-recording) resource.
recording      The file is associated with a recording. The ``reference_id`` is a recording ID from ``GET /recordings``.
============== ==============================

.. _storage-struct-file-type:

File Type
---------

All possible values for the ``type`` field:

========= ==============================
Type      Description
========= ==============================
(empty)   No specific type assigned.
rag       A file used for RAG (Retrieval-Augmented Generation) knowledge base.
talk      A file associated with talk/conversation context.
recording A recording file.
media     A file uploaded to be attached to a message (MMS). Only a file of this type can be listed in ``medias`` of ``POST /messages``.
========= ==============================
