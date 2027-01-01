.. _rag-struct-rag:

RAG
========

.. _rag-struct-rag-rag:

RAG
--------

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "name": "<string>",
        "description": "<string>",
        "status": "<string>",
        "sources": [<object>],
        "tm_create": "<string>",
        "tm_update": "<string>"
    }

* ``id`` (UUID): The RAG's unique identifier. Returned when creating a RAG via ``POST /rags`` or when listing RAGs via ``GET /rags``.
* ``customer_id`` (UUID): The customer that owns this RAG. Obtained from the ``id`` field of ``GET /customer``.
* ``name`` (String, Required): A human-readable name for the knowledge base (e.g., ``"Product Documentation KB"``).
* ``description`` (String, Optional): A description of the RAG's purpose or the type of content it contains (e.g., ``"Contains all customer-facing product documentation and FAQs"``).
* ``status`` (String enum): The aggregate processing status derived from all source documents. One of:

  * ``pending``: The RAG has no documents, for example after its last source was removed. A RAG whose documents all wait for processing shows ``processing``.
  * ``processing`` — At least one document is still being processed (pending or in-progress).
  * ``ready`` — At least one document processed successfully. Individual source errors are visible in the ``sources`` list.
  * ``error`` — All documents failed processing. Check individual ``sources`` for details.

* ``sources`` (Array of :ref:`Source <rag-struct-rag-source>`): List of document sources with their individual ingestion status. Each source corresponds to a file or URL provided when creating or adding sources to the RAG.
* ``tm_create`` (String, ISO 8601): Timestamp when the RAG was created.
* ``tm_update`` (String, ISO 8601): Timestamp when the name or the description was last updated. Adding or removing a source does not change it.

.. note:: **AI Implementation Hint**

   The ``status`` field is computed from the individual document statuses:

   * If **any** document is ``pending`` or ``processing``, the RAG status is ``processing``.
   * If **all** documents are terminal (``ready`` or ``error``) and at least one is ``ready``, the RAG status is ``ready``.
   * Only when **all** documents have ``error`` status does the RAG show ``error``.

   Poll ``GET /rags/{id}`` to check ingestion progress. When ``status`` becomes ``ready``, an AI whose ``rag_id`` is this RAG can search it with the ``search_knowledge`` tool. There is no API to query a RAG directly. A source that fails is tried 3 times in all, a few minutes apart, and shows ``pending`` between the tries, so ``error`` can take about 10 minutes to appear.

   While the platform re-indexes a knowledge base (after a change of the embedding model), a query can fail temporarily although ``status`` is ``ready``. It works again without any action once the re-indexing is complete.

Example
+++++++

.. code::

    {
        "id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
        "name": "Product Documentation KB",
        "description": "Knowledge base containing product manuals, API docs, and FAQ articles",
        "status": "ready",
        "sources": [
            {
                "id": "f1a2b3c4-d5e6-7890-abcd-ef1234567891",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "storage_file_id": "d4e5f6a7-b8c9-0123-defa-456789012345",
                "status": "ready"
            },
            {
                "id": "f1a2b3c4-d5e6-7890-abcd-ef1234567892",
                "customer_id": "5e4a0680-804e-11ec-8477-2fea5968d85b",
                "source_url": "https://docs.example.com/faq",
                "status": "ready"
            }
        ],
        "tm_create": "2026-03-15T09:00:00Z",
        "tm_update": "2026-03-15T09:00:00Z"
    }

.. _rag-struct-rag-source:

Source
--------

Each source represents a document that was provided to the RAG for ingestion.

.. code::

    {
        "id": "<string>",
        "customer_id": "<string>",
        "storage_file_id": "<string>",
        "source_url": "<string>",
        "status": "<string>",
        "status_message": "<string>"
    }

* ``id`` (UUID): The unique identifier of this source (document). Use this ID with ``DELETE /rags/{rag-id}/sources/{source-id}`` to remove the source from the RAG.
* ``customer_id`` (UUID): The customer that owns this source. Obtained from the ``id`` field of ``GET /customer``.
* ``storage_file_id`` (UUID, Optional): The storage file ID if the source is an uploaded file. Obtained from the ``id`` field of ``POST /storage_files``. Present only for uploaded file sources.
* ``source_url`` (String URI, Optional): The URL if the source is a web document. Present only for URL sources.
* ``status`` (String enum): The processing status of this individual source. One of: ``pending``, ``processing``, ``ready``, ``error``.
* ``status_message`` (String): The failure reason. Present only when ``status`` is ``error``. For a URL source that could not be downloaded it starts with ``could not acquire file:`` and then tells the HTTP status or the size limit, ``the URL address is not allowed`` for a URL that leads to a non-public address, ``could not fetch the URL`` for a network failure, or a short text about an invalid URL or a failed storage of the content.
