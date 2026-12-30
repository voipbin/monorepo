# bin-rag-manager

Multi-tenant RAG (Retrieval-Augmented Generation) service. Indexes document sources as vector embeddings and retrieves the most relevant chunks for AI query requests. Answer generation is done by `bin-ai-manager` — this service retrieves only.

> Cross-cutting rules (verification workflow, branch/commit format, worktrees, Alembic, RST sync) live in the root [CLAUDE.md](../CLAUDE.md). This file covers only what is specific to `bin-rag-manager`.

## Key facts

- **PostgreSQL + pgvector** (not MySQL). DSN via `POSTGRESQL_DSN`.
- **Google Gemini** (`gemini-embedding-001` on Vertex AI `us-east4`, 768-dim vectors). Auth via `GOOGLE_APPLICATION_CREDENTIALS` service account key file (mounted from the Compose secret `gcp_sa_json`) — no metadata-server fallback.
- **RabbitMQ queue**: `bin-manager.rag-manager.request`
- **No SubscribeHandler** — no event subscriptions.

## Package layout

| Package | Role |
|---------|------|
| `cmd/rag-manager` | Daemon entry point (Cobra/Viper) |
| `pkg/listenhandler` | RabbitMQ RPC router (regex dispatch) |
| `pkg/raghandler` | Business logic: CRUD, ingest pipeline, query, re-embed worker |
| `pkg/chunker` | Parsers for RST, Markdown, OpenAPI YAML, text, PDF, HTML, CSV, DOCX, JSON |
| `pkg/embedder` | Gemini embedding client |
| `pkg/dbhandler` | PostgreSQL reads/writes; pgvector nearest-neighbor |

## Request routing

| Pattern | Methods |
|---------|---------|
| `^/v1/rags(\?.*)?$` | GET (list), POST (create) |
| `^/v1/rags/<uuid>(\?.*)?$` | GET, PUT, DELETE |
| `^/v1/rags/<uuid>/sources(\?.*)?$` | POST |
| `^/v1/rags/<uuid>/sources/<uuid>(\?.*)?$` | DELETE |
| `^/v1/query$` | POST (embed query, return top-K chunks) |

## Embedding model and re-embedding

Vectors are stored in `rag_chunks.embedding_v2` together with the model that produced them (`embedding_v2_model`). Only vectors of the configured model are searched. A worker re-embeds every other live chunk; see [docs/operations.md](docs/operations.md). The old `embedding` column is not used.

## Common commands

```bash
go build -o ./bin/ ./cmd/...
go test ./...
go generate ./...
golangci-lint run -v --timeout 5m
```

## Configuration

| Env | Description | Default |
|-----|-------------|---------|
| `RABBITMQ_ADDRESS` | RabbitMQ server | required |
| `POSTGRESQL_DSN` | PostgreSQL + pgvector | required |
| `GCP_PROJECT_ID` | Vertex AI project | required |
| `GOOGLE_EMBEDDING_LOCATION` | Vertex AI location of the embedding model | `us-east4` |
| `GOOGLE_EMBEDDING_MODEL` | Embedding model | `gemini-embedding-001` |
| `RAG_TOP_K` | Read but not used; a query without `top_k` returns up to 5 chunks | `5` |
| `GCP_BUCKET_NAME_MEDIA` | GCS media bucket | required |
| `PROMETHEUS_LISTEN_ADDRESS` | Metrics port | `:2112` |

## Further reading

- [docs/architecture.md](docs/architecture.md)
- [docs/domain.md](docs/domain.md)
- [docs/dependencies.md](docs/dependencies.md)
- [docs/operations.md](docs/operations.md)
