# bin-rag-manager Operations

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|-----------|
| Embedding calls fail / timeout | GCP credential file missing/invalid, or Vertex AI quota exhausted | Verify `GOOGLE_APPLICATION_CREDENTIALS` points to a valid service account key file; verify `GCP_PROJECT_ID` and `GOOGLE_EMBEDDING_LOCATION` |
| "missing go.sum entry" at Docker build | `go mod tidy` not run after dependency change | Run full verification workflow |
| pgvector extension missing | PostgreSQL instance provisioned without pgvector | Run `CREATE EXTENSION IF NOT EXISTS vector` on the database |
| Query returns 0 chunks | The RAG has no live chunks (no indexed sources, or all deleted) | Verify documents were successfully ingested; count rows in `rag_chunks` for the `rag_id` with `tm_delete IS NULL` |
| Source ingestion fails | The file cannot be downloaded, parsed or embedded (an unknown file type is read as plain text) | Read `status` and `status_message` of the row in `rag_documents` (`error` after the retries) and the log line `Document ingestion failed` |
| Query fails with `RAG_EMBEDDING_IN_PROGRESS` | The RAG has chunks that are not embedded with the configured model yet | See "Re-embedding" below |
| RabbitMQ connection refused | RABBITMQ_ADDRESS misconfigured | Verify the value in the Komodo stack and that the container is on the `production` network |

## Re-embedding

After the embedding model changes (and after an upgrade to the version that introduced `embedding_v2`), the service embeds the existing chunks again by itself. Nothing has to be started. Until a RAG is complete, queries on it fail with `RAG_EMBEDDING_IN_PROGRESS`, although the RAG status is still `ready`. The duration grows with the number of chunks.

Progress and completion (live chunks only; replace the model name if `GOOGLE_EMBEDDING_MODEL` is set):

```sql
SELECT count(*) AS live,
       count(*) FILTER (WHERE c.embedding_v2_model IS DISTINCT FROM 'gemini-embedding-001') AS pending,
       count(*) FILTER (WHERE c.embedding_v2_model = 'gemini-embedding-001' AND c.embedding_v2 IS NULL) AS failed
FROM rag_chunks c
JOIN rag_documents d ON d.id = c.document_id
WHERE c.tm_delete IS NULL AND d.tm_delete IS NULL;
```

The conversion is complete when `pending` is 0. The log shows `Re-embedding chunks`, `Re-embedding in progress` and `Re-embedding pass finished`.

- `Re-embedding pass failed`: the provider or the database does not work (credential, project, location, model, quota, outage). Nothing is recorded against any chunk; the pass is repeated after 10 seconds, doubling up to 5 minutes. Fix the cause; no other action is needed.
- `Gave up embedding the chunk` (with `chunk_id`): one chunk could not be embedded although the provider works. It happens after 5 passes for a rejected request or an unusable answer, and after 5 passes and at least one hour for other errors. The RAG is searchable without this chunk.

Recovery of failed chunks: remove the source from the RAG and add it again. An operator with database access can instead make the worker try again:

```sql
UPDATE rag_chunks SET embedding_v2_model = NULL
WHERE embedding_v2_model = 'gemini-embedding-001' AND embedding_v2 IS NULL AND tm_delete IS NULL;
```

Rolling back: an older image cannot start once the schema is migrated. Fix forward with an image that keeps the migration files. When the model is changed later, the replacement of all replicas has to complete; while two models run, the affected RAGs answer with the error.

## Debugging Guide

```bash
# Check service logs
docker compose -p bin-rag-manager logs --tail=100 rag-manager

# Verify the mounted service account key file is present (lists the file, not its content)
docker cp bin-rag-manager-rag-manager-1:/run/secrets/google_service_account.json - | tar -tv

# Check pgvector extension
psql $POSTGRESQL_DSN -c "SELECT extname FROM pg_extension WHERE extname='vector';"

# Count indexed chunks for a customer
psql $POSTGRESQL_DSN -c "SELECT COUNT(*) FROM rag_chunks WHERE customer_id='<uuid>' AND tm_delete IS NULL;"

# Build locally
cd bin-rag-manager && go build -o ./bin/ ./cmd/...

# Run tests
go test ./...

# Run with race detector
go test -race ./...
```

## Configuration

Environment variables (set in `komodo/docker-compose.yml`, secret values from Komodo Variables):

| Flag / Env | Description | Default |
|-----------|-------------|---------|
| `RABBITMQ_ADDRESS` | RabbitMQ connection string | required |
| `POSTGRESQL_DSN` | PostgreSQL connection (Komodo Variable: `BIN_MANAGER__DATABASE_DSN_POSTGRES`) | required |
| `GCP_PROJECT_ID` | GCP project ID for Vertex AI | required |
| `GOOGLE_EMBEDDING_LOCATION` | Vertex AI location of the embedding model | `us-east4` |
| `GOOGLE_EMBEDDING_MODEL` | Gemini embedding model name | `gemini-embedding-001` |
| `RAG_TOP_K` | Read but not used; a query without `top_k` returns up to 5 chunks | `5` |
| `GCP_BUCKET_NAME_MEDIA` | GCS bucket for media/source files | required |
| `PROMETHEUS_ENDPOINT` | Metrics path | `/metrics` |
| `PROMETHEUS_LISTEN_ADDRESS` | Metrics listen address | `:2112` |

## Prometheus Metrics

Metrics are served at `PROMETHEUS_LISTEN_ADDRESS` (default `:2112`) on `PROMETHEUS_ENDPOINT` (default `/metrics`).

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `bin_rag_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request processing duration (ms) |
| `bin_rag_manager_query_embedding_process_time` | Histogram | | Time to embed a query (ms) |
| `bin_rag_manager_reembed_chunk_total` | Counter | `result` (`embedded`, `failed`) | Chunks handled by the re-embed worker |

## Deployment (Komodo)

Komodo-managed (VOIP-1359, Tier 5 - second of the 4 GCP-credential-file
services, same pattern as bin-storage-manager/VOIP-1358). Deployed via
`.circleci/scripts/render-image-tag.sh` + `.circleci/scripts/komodo-api-deploy.sh`
from `komodo/docker-compose.yml`.

**GCP credential file**: same Docker Compose environment-sourced `secrets:`
block as bin-storage-manager - see that service's docs/operations.md for
the full mechanism. `GCP_SA_JSON` comes from `komodo/environment.env`,
passed as `komodo-api-deploy.sh`'s 3rd argument.

**PostgreSQL, not MySQL**: `POSTGRESQL_DSN=[[BIN_MANAGER__DATABASE_DSN_POSTGRES]]`,
not the `DATABASE_DSN`/`DATABASE_DSN_BIN` most other services use.
`RAG_TOP_K` is a plain literal (`5`) in the compose file, not a Komodo
Variable - it is non-secret config, not a credential.

No healthcheck block: distroless (`gcr.io/distroless/static-debian12`),
same as every other distroless `bin-*-manager` service (VOIP-1342 pilot
established the fleet-standard `wget` healthcheck can never pass on this
image).
