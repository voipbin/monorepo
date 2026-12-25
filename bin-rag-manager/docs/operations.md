# bin-rag-manager Operations

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|-----------|
| Embedding calls fail / timeout | GCP credential file missing/invalid, or Vertex AI quota exhausted | Verify `GOOGLE_APPLICATION_CREDENTIALS` points to a valid service account key file; verify `GCP_PROJECT_ID` and `GCP_REGION` |
| "missing go.sum entry" at Docker build | `go mod tidy` not run after dependency change | Run full verification workflow |
| pgvector extension missing | PostgreSQL instance provisioned without pgvector | Run `CREATE EXTENSION IF NOT EXISTS vector` on the database |
| Query returns 0 chunks | The RAG has no live chunks (no indexed sources, or all deleted) | Verify documents were successfully ingested; count rows in `rag_chunks` for the `rag_id` with `tm_delete IS NULL` |
| Source ingestion fails silently | Unsupported file format or corrupted file in GCS | Check `pkg/chunker` format detection; verify source file is readable |
| RabbitMQ connection refused | RABBITMQ_ADDRESS misconfigured | Verify network policy and secret value in k8s |

## Debugging Guide

```bash
# Check pod logs
kubectl logs -n voipbin -l app=rag-manager --tail=100

# Verify the mounted service account key file is present and readable
kubectl exec -n voipbin <pod> -- cat /var/secrets/google/service-account.json | head -c 100

# Check pgvector extension
psql $POSTGRESQL_DSN -c "SELECT extname FROM pg_extension WHERE extname='vector';"

# Count indexed chunks for a customer
psql $POSTGRESQL_DSN -c "SELECT COUNT(*) FROM chunks WHERE customer_id='<uuid>';"

# Build locally
cd bin-rag-manager && go build -o ./bin/ ./cmd/...

# Run tests
go test ./...

# Run with race detector
go test -race ./...
```

## Configuration

Environment variables (sourced from the `voipbin` k8s secret via `secretKeyRef`):

| Flag / Env | Description | Default |
|-----------|-------------|---------|
| `RABBITMQ_ADDRESS` | RabbitMQ connection string | required |
| `POSTGRESQL_DSN` | PostgreSQL connection (secret key: `DATABASE_DSN_POSTGRES`) | required |
| `GCP_PROJECT_ID` | GCP project ID for Vertex AI | required |
| `GCP_REGION` | GCP region for Vertex AI | required |
| `GOOGLE_EMBEDDING_MODEL` | Gemini embedding model name | `text-embedding-004` |
| `RAG_TOP_K` | Number of chunks returned per query | `5` |
| `GCP_BUCKET_NAME_MEDIA` | GCS bucket for media/source files | required |
| `PROMETHEUS_ENDPOINT` | Metrics path | `/metrics` |
| `PROMETHEUS_LISTEN_ADDRESS` | Metrics listen address | `:2112` |

## Prometheus Metrics

Metrics are served at `PROMETHEUS_LISTEN_ADDRESS` (default `:2112`) on `PROMETHEUS_ENDPOINT` (default `/metrics`).

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `rag_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request processing duration |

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
