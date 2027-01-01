.. _rag-overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free. On a self-hosted installation, your AI and storage providers charge you for document processing.
   * **Async:** Yes. Document processing runs asynchronously after sources are added. Check the ``sources`` array in the RAG response for per-document status.

A **RAG** (Retrieval-Augmented Generation) is a knowledge base that lets your AI agents answer questions using your own content. Instead of relying solely on the LLM's training data, the AI retrieves relevant passages from your uploaded documents and URLs at query time, grounding its responses in your authoritative content.

.. note:: **AI Implementation Hint**

   A RAG is a configuration resource, not a runtime entity. You create a RAG via ``POST https://api.voipbin.net/v1.0/rags`` with ``storage_file_ids`` and/or ``source_urls`` to provide initial documents (at least one of them is required). You can add more sources later via ``POST https://api.voipbin.net/v1.0/rags/{id}/sources``. Then reference the RAG's ``id`` in an AI configuration (``rag_id`` field on ``POST https://api.voipbin.net/v1.0/ais`` or ``PUT https://api.voipbin.net/v1.0/ais/{id}``). The AI's ``tool_names`` must also include ``search_knowledge`` or ``all``. The RAG itself does not answer questions — it provides the knowledge base that the AI agent queries during conversations.

How it works
============

Architecture
------------

::

    +-----------------------------------------------------------------------+
    |                     RAG Architecture                                  |
    +-----------------------------------------------------------------------+

    1. SETUP (design-time)

       User creates a RAG
       +---------------------+
       |       RAG            |
       | name: "Product KB"   |
       | id: <rag-uuid>       |
       +----------+----------+
                  |
                  | Add documents
                  v
       +---------------------+     +---------------------+
       |   Document A         |     |   Document B         |
       |   type: url          |     |   type: uploaded      |
       |   source_url: https: |     |   storage_file_id:    |
       |     //docs.example.. |     |     <file-uuid>       |
       +----------+----------+     +----------+----------+
                  |                            |
                  v                            v
       +-------------------------------------------------------+
       |              Document Processing Pipeline              |
       |                                                        |
       |   1. Fetch/read content                                |
       |   2. Parse into text                                   |
       |   3. Chunk into passages                               |
       |   4. Generate embeddings (vectorize)                   |
       |   5. Store chunks in vector database                   |
       +-------------------------------------------------------+

    2. RUNTIME (during a conversation)

       Caller asks a question
            |
            v
       AI extracts query from conversation
            |
            v
       Query embedding generated
            |
            v
       Vector DB searched for similar chunks
            |
            v
       Top-k relevant passages retrieved
            |
            v
       Passages injected into LLM context
            |
            v
       AI responds with grounded answer

Document Processing
-------------------
When you add a document to a RAG, the system processes it asynchronously through a pipeline:

1. **Fetch** — For ``url`` documents, the system fetches the content from ``source_url``, connecting to public addresses only, also after a redirect. For ``uploaded`` documents, it reads the file from storage (``storage_file_id``). The file must belong to your own customer.
2. **Parse** — The raw content is converted to plain text. Supported formats include PDF, HTML, plain text, and common document formats.
3. **Chunk** — The text is split into passages (chunks) for retrieval. The target size is about 512 tokens per chunk, and chunks do not overlap.
4. **Embed** — Each chunk is converted to a vector embedding using an embedding model.
5. **Store** — The chunk text and its embedding are stored in a vector database, indexed by the RAG's ``id``.

Document Lifecycle
------------------
Documents progress through a status lifecycle during processing:

* ``pending`` — Document created but processing has not started yet, or a failed attempt is waiting for a retry.
* ``processing`` — Document is being fetched, parsed, chunked, and embedded.
* ``ready`` — Processing complete. Chunks are stored and available for retrieval.
* ``error`` — Processing failed after 3 attempts. Check ``status_message`` for the error reason.

::

    +-----------------------------------------------------------------------+
    |                     Document Status Lifecycle                         |
    +-----------------------------------------------------------------------+

    Source added via POST /rags or POST /rags/{id}/sources
         |
         v
    +-----------+       +--------------+       +-----------+
    | pending   | ----> | processing   | ----> |   ready   |
    +-----------+       +--------------+       +-----------+
                              |
                              | (failure after 3 attempts)
                              v
                        +-----------+
                        |   error   |
                        +-----------+

.. note:: **AI Implementation Hint**

   After adding sources via ``POST https://api.voipbin.net/v1.0/rags`` or ``POST https://api.voipbin.net/v1.0/rags/{id}/sources``, poll ``GET https://api.voipbin.net/v1.0/rags/{id}`` to check the RAG's ``status`` field. Each entry in the ``sources`` array shows per-document ``status``, and ``status_message`` when the processing failed. Do not assume documents are ready for queries immediately — processing can take seconds to minutes depending on document size. Only documents with ``status: ready`` contribute to RAG query results.

Use Cases
=========

* **Customer support knowledge base** — Upload FAQ documents, support articles, and troubleshooting guides. The AI agent retrieves relevant answers during live support calls.
* **Product documentation** — Add product manuals, API docs, and feature guides. The AI answers customer questions with accurate, up-to-date product information.
* **Internal training** — Build knowledge bases from training materials, SOPs, and policy documents for AI-assisted employee onboarding calls.
* **Sales enablement** — Upload pricing sheets, competitive analysis, and product comparisons. The AI assists sales agents with accurate data during prospect calls.

Troubleshooting
===============

* **400 Bad Request on ``POST https://api.voipbin.net/v1.0/rags``:**
    * **Cause:** The required ``name`` field is missing, or both ``storage_file_ids`` and ``source_urls`` are missing or empty.
    * **Fix:** Send ``name`` and at least one item in ``storage_file_ids`` or ``source_urls``.

* **400 Bad Request with reason** ``INVALID_SOURCE_URL``:
    * **Cause:** An item of ``source_urls`` is not an ``http`` or ``https`` URL, or names an IP address that is not public. The whole request is refused.
    * **Fix:** Use URLs of publicly reachable servers.

* **Document stuck in ``processing`` status:**
    * **Cause:** The document is large or the processing pipeline is under load.
    * **Fix:** Poll ``GET https://api.voipbin.net/v1.0/rags/{id}`` and check the ``sources`` array. Processing can take seconds to minutes. A document that makes no progress for at least 5 minutes is returned to ``pending`` and retried automatically. After 3 attempts its status becomes ``error``.

* **Document in ``error`` status:**
    * **Cause:** The source URL is unreachable, the uploaded file format is unsupported, or the file is corrupted.
    * **Fix:** Check the ``status_message`` field in the source entry for the specific error. Re-upload or provide a corrected URL via ``POST https://api.voipbin.net/v1.0/rags/{id}/sources``.

* **Knowledge search fails although the RAG status is** ``ready``:
    * **Cause:** The platform is re-indexing the knowledge base after a change of the embedding model.
    * **Fix:** No action is needed. The search works again once the re-indexing is complete.

* **AI does not use RAG knowledge during calls:**
    * **Cause:** The RAG is not linked to the AI configuration, the AI's ``tool_names`` does not include ``search_knowledge``, or all documents are still in ``pending``/``processing`` status.
    * **Fix:** Verify the AI resource has ``rag_id`` set to your RAG's UUID and ``search_knowledge`` or ``all`` in ``tool_names`` via ``GET https://api.voipbin.net/v1.0/ais/{ai-id}``. Verify at least one source has ``status: ready`` via ``GET https://api.voipbin.net/v1.0/rags/{id}``.

* **403 Forbidden:**
    * **Cause:** The RAG belongs to a different customer, or the caller does not have customer admin permission.
    * **Fix:** Use the token of a customer admin and a RAG from ``GET https://api.voipbin.net/v1.0/rags``.

* **404 Not Found:**
    * **Cause:** The RAG UUID does not exist or the RAG was deleted.
    * **Fix:** Verify the UUID was obtained from ``GET https://api.voipbin.net/v1.0/rags`` or ``POST https://api.voipbin.net/v1.0/rags``.


Related Documentation
=====================

- :ref:`AI Configuration <ai-overview>` — How AI voice conversations work and how to reference a RAG in an AI configuration
- :ref:`Team <team-overview>` — Multi-agent conversations that can leverage RAG-backed AI members
- :ref:`Storage <storage-main>` — File storage for uploaded documents (``storage_file_id``)
