# bin-rag-manager Domain

## Domain Entities

### RAG Configuration
Per-customer settings for a knowledge base instance. Controls which documents belong to the knowledge base.

### Document Source
A source file added to a RAG configuration. A storage file or a URL. Supported formats: RST (Sphinx-style), Markdown, OpenAPI YAML, text, PDF, HTML, CSV, DOCX, JSON. On ingestion the document is parsed by `pkg/chunker`, split into semantic chunks, each chunk is embedded by `pkg/embedder`, and the resulting vectors are stored in PostgreSQL.

### Chunk
A semantically meaningful slice of a document. Stored with its 768-dimension embedding vector (`embedding_v2`) and the model that produced it (`embedding_v2_model`). Chunks are the retrieval unit — query results return ranked chunks, not whole documents.

### Embedding
A 768-dimension floating-point vector produced by Google Gemini `gemini-embedding-001`. Embeddings are computed by `pkg/embedder` using the service account key file named by `GOOGLE_APPLICATION_CREDENTIALS`; no API key is used.

## Key Business Rules

- **Customer isolation.** All RAG configurations and their documents are scoped to a `customer_id`. A query searches only the RAG named by its `rag_id`.
- **Storage dependency.** For a storage file the file record is read from `bin-storage-manager` and the content from GCS before parsing. A URL source is downloaded directly.
- **top_k is per query.** The `top_k` of the query request sets the number of chunks returned, 5 when it is omitted. `RAG_TOP_K` is read but not used, and a RAG has no setting for it.
- **One model per search.** A query is compared only with vectors of the model that embedded the query. A RAG that has chunks without such a vector is not searched at all, until it has been converted once (`rag_rags.embedding_ready_model`); after that, chunks still waiting for their vector are left out. A chunk that cannot be embedded is marked failed (model set, vector empty) and left out.
- **Exact chunk search.** A query compares every live chunk of the RAG with the query embedding and returns the nearest ones. It does not use the approximate HNSW index, which is shared by all RAGs and can drop results. Search time grows with the number of chunks in the RAG.
- **No answer generation here.** This service returns ranked chunks only. The calling service (`bin-ai-manager`) is responsible for sending those chunks along with the original query to a language model.
- **pgvector, not MySQL.** This service is the only one in the monorepo that uses PostgreSQL with the pgvector extension. Use `POSTGRESQL_DSN` (not `DATABASE_DSN`) in configuration.
- **Chunker format detection.** The `pkg/chunker` selects the parser by the file extension, or by the content type when the name has no extension. An unknown format is read as text. Adding a new document format requires a new parser implementation in `pkg/chunker`.

## Source URLs

- `POST /v1/rags` and `POST /v1/rags/{id}/sources` refuse the whole request with `400 INVALID_SOURCE_URL` when a source URL is not http or https, or names a non-public IP address.
- The download connects to public addresses only (also after redirects) and uses no proxy.
- `status_message` is read by the customer, so a network failure is a fixed text: `the URL address is not allowed` or `could not fetch the URL`. The HTTP status and the size limit are reported.
