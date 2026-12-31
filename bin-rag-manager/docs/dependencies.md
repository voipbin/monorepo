# bin-rag-manager Dependencies

## Upstream Services (consumed via RabbitMQ RPC)

| Service | Purpose |
|---------|---------|
| `bin-storage-manager` | File record of a document source (`StorageV1FileGet`) |

## Infrastructure Dependencies

| Dependency | Use |
|-----------|-----|
| RabbitMQ | Listens on `bin-manager.rag-manager.request` for RPC requests |
| PostgreSQL + pgvector | Stores RAG configs, document metadata, and 768-dim embedding vectors |
| Google Vertex AI (Gemini) | `gemini-embedding-001` model (location `us-east4`) for chunk and query embedding; authenticated with the service account key file named by `GOOGLE_APPLICATION_CREDENTIALS` |
| GCS (`gcp_bucket_name_media`) | Source document files are read directly from this bucket; `bin-storage-manager` gives the file path |

## Monorepo Module Dependencies

This service declares `replace` directives in `go.mod` for most of the other `bin-*` modules in the monorepo (see `go.mod` for the complete list). At compile time only the packages actually imported are linked; the full list of replace directives allows cross-service type sharing.

Key local imports:
- `monorepo/bin-common-handler` — sockhandler, requesthandler, utilhandler
- `monorepo/bin-storage-manager` — file retrieval models

## Reverse Dependencies

`bin-ai-manager` calls this service to retrieve relevant chunks before generating AI responses. `bin-api-manager` calls it for the RAG CRUD and source APIs.
