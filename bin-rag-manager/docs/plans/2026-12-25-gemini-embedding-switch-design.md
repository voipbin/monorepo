# Switch rag-manager embeddings to gemini-embedding-001

## Problem

Chunks and queries are embedded with `text-embedding-004`, which barely separates Korean questions against English documents and is scheduled for retirement. Vectors of different models cannot be compared, so every existing chunk has to be embedded again, and a query must never be compared with a vector of another model.

## Goals

1. Documents and queries are embedded with `gemini-embedding-001` in `us-east4`, 768 dimensions.
2. Existing chunks are re-embedded by the service itself after deployment, resumable, without duplicate work between replicas.
3. A RAG that has not been converted answers with a distinct error, never with results from a mixed or partial set.
4. A converted RAG stays searchable while new sources are ingested.
5. One chunk that can never be embedded does not block its RAG forever.
6. No configuration change is required anywhere.

## Non-goals

Running several models side by side. Approximate search. Removing the old column or its HNSW index. Changing the API or response format. Retrying in the ingestion path. Changing chunk sizes.

## Decisions

### D1. Storage: a new vector column with a model mark

`rag_chunks` gets `embedding_v2 vector(768)` and `embedding_v2_model TEXT`. `rag_rags` gets `embedding_ready_model TEXT`. All are nullable without default (additive, metadata-only).

A live chunk (chunk and its document not deleted) is in one of three states for the configured model M:

| State | `embedding_v2_model` | `embedding_v2` |
|---|---|---|
| pending | not M (NULL or another model) | any |
| converted | M | set |
| failed | M | NULL |

New code writes only the new columns and searches only rows with `embedding_v2_model = M` and a vector. The old `embedding` column is no longer read or written. Changing the model later makes every chunk pending again, and the same worker re-embeds it; no schema change is needed while the dimension stays 768.

### D2. When a RAG may be searched

A RAG may be searched if `embedding_ready_model = M`, or it has no pending chunk. Otherwise the query fails with a typed `Unavailable` error, reason `RAG_EMBEDDING_IN_PROGRESS`.

The check runs before the query is embedded, so a blocked RAG reports the distinct error even when the provider is unavailable, and again after the search, so a later model change that starts between the two cannot produce a partial answer.

`embedding_ready_model` is what keeps a converted RAG searchable. New code inserts a chunk together with its vector in one transaction, so it never creates pending chunks. A replica of the previous version that is still running during the replacement does. Without the mark such a chunk would block a converted RAG again. With the mark, the chunk is simply not searchable until the worker embeds it, the same as a document that is still being ingested.

The worker sets the mark on a live RAG that has at least one converted or failed chunk and no pending chunk. A RAG without chunks is never marked: its first document may still be on the way from a replica of the previous version, and that document must block the RAG until it is embedded. Marking does not depend on the provider; it runs at the start of every pass and after every batch. At the start of a pass the worker also clears marks that name another model, so that after a later model change no RAG is treated as converted while its chunks are being replaced.

### D3. One worker, elected by a PostgreSQL advisory lock

Each replica runs a re-embed loop. A pass starts by taking a session advisory lock (a fixed key) on a dedicated connection; a replica that cannot take it does nothing until the next tick. The pass ends by releasing the lock on the same connection; if the release fails the connection is discarded, so the lock cannot stay behind in the pool. A dead holder loses the lock with its connection.

The lock holder embeds pending chunks with a concurrency of 5 and writes each result immediately, so progress survives a restart. Updates target one row by id and only while it is still pending for the model, so a chunk deleted meanwhile is a no-op, and a worker that lost its lock connection cannot overwrite what another worker already wrote.

The loop runs at startup and then every 30 seconds, which also picks up chunks inserted by the previous version during the replacement.

During a later model change, replicas of the two versions disagree about which rows are pending, and the lock holder converts towards its own model. Nothing is mixed, affected RAGs answer with the error, and the state converges once the previous version is gone. A model change therefore needs the replacement to complete.

Alternative: claiming rows with `FOR UPDATE SKIP LOCKED` or a lease column. It lets both replicas work in parallel, but needs a transaction held across a remote call or a lease with expiry. The provider quota is shared between replicas, so a single worker is enough.

### D4. Errors, retries and the permanently failed chunk

- Documents, queries and the probe all request 768 output dimensions, and a response with another length, without a vector, or with a zero or non-finite value is an error.
- Each embedding call of the worker has a 30 second timeout. HTTP 429, 5xx and transport errors are retried up to 5 times with exponential backoff (1 to 16 seconds). After a 429 all concurrent calls of the worker wait, not only the one that received it, so the worker does not push queries and ingestion out of the shared quota.
- When a chunk still fails, the worker embeds a fixed probe text the same way. If the probe fails, the problem is not this chunk (credentials, project, location, model, quota, outage): the pass stops, nothing is recorded against any chunk, and the next pass waits longer: instead of the 30 second tick, 10 seconds doubling up to 5 minutes, starting over after a pass that embedded something. One warning per failed pass is logged. A database error also stops the pass without counting.
- If the probe succeeds and the error is not 429, the failure is counted against the chunk. The chunk is marked failed (D1) after 5 counted passes when the error says the request itself is wrong (4xx other than 408, 429 and 499, or an unusable response). For 5xx, timeouts and transport errors it additionally takes at least one hour since the first counted failure, so a partial outage cannot discard chunks within minutes. Counts are kept in memory per replica; a restart, or the lock moving to the other replica, only means more attempts. The counts of a chunk are dropped when it is embedded or marked failed.
- A failed chunk no longer blocks its RAG. It is left out of search results, logged once as an error with its id, and counted in a metric. Recovery: remove and add the source again, or (operator) set `embedding_v2_model` of the row back to NULL; the worker then tries it again while the RAG stays searchable without it.

### D5. Configuration

New setting `GOOGLE_EMBEDDING_LOCATION`, default `us-east4`. The default model becomes `gemini-embedding-001`, and `k8s/deployment.yml`, which pins the model, is updated to it. A deployment that sets `GOOGLE_EMBEDDING_MODEL` itself keeps that model; chunks are then converted to that model, still without mixing. `GCP_REGION` was only used for embeddings, so the setting and its required check are removed; deployments that still pass it are unaffected.

A missing or invalid credential behaves as before at startup. When there is nothing pending the worker makes no calls.

### D6. Observability

Progress is logged per batch and on completion. A histogram records the query embedding time. A counter records re-embedded and failed chunks. `docs/operations.md` holds a query that counts pending and failed live chunks. Chunk text, queries and credentials are not logged. The embedder returns errors without the provider message, which may repeat the input, so ingestion and query errors are safe to log and store.

## Impact analysis (schema change)

1. Destructive operations: none. `ADD COLUMN` three times, nullable, no default. No DROP, type change, rename or constraint. The application writes only the new columns of existing rows. The down migration drops the new columns (the vectors can be computed again).
2. Rolling replacement compatibility: the previous version selects explicit column lists (`chunkColumns`, `ragColumns`, `documentColumns`), so added columns do not affect it. Old code on the new schema: works, but chunks written by new code have no old vector, so during the replacement an old replica leaves them out of its results, or fails a search when such a row reaches the top K. New code on the old schema: does not happen, migrations run before the service starts.
3. Lock and duration: adding a nullable column without default changes only the catalog; the exclusive lock is momentary.
4. Rollback: an older image cannot start after the migration (the migration tool does not find the applied version in its files). Roll back by a forward fix that keeps the migration file.
5. Data loss: none. Old vectors are kept.

Deployment effect: searches of a RAG fail until its chunks are re-embedded, for a time that grows with the number of chunks. New ingestion shares the provider quota with the re-embedding during that time and may need its own retries. Scores change because the model changes. Embedding requests are processed in the US.

## Implementation plan

### Files

| File | Change |
|---|---|
| `migrations/000003_add_chunk_embedding_v2.up.sql` / `.down.sql` | `ALTER TABLE ... ADD COLUMN IF NOT EXISTS` for `rag_chunks.embedding_v2 vector(768)`, `rag_chunks.embedding_v2_model TEXT`, `rag_rags.embedding_ready_model TEXT`; down drops the three columns |
| `internal/config/config.go`, `cmd/rag-manager/main.go` | add `google_embedding_location` / `GOOGLE_EMBEDDING_LOCATION` (default `us-east4`), default model `gemini-embedding-001`, remove `gcp_region`; start `RunReembedWorker` |
| `pkg/embedder` | `Model()`; `OutputDimensionality` 768; response validation; `ErrUnusableResponse`, `IsRateLimited`, `IsRetryable`, `IsRequestError`, `Describe` (status and code only for API errors) |
| `models/chunk/main.go` | `EmbeddingModel` |
| `pkg/dbhandler/chunk.go`, new `reembed.go`, `main.go`, mock | write and search the new columns; readiness, marks, pending rows, result updates, advisory lock |
| `pkg/raghandler/query.go`, `document.go`, new `reembed.go`, `main.go`, mock | readiness gate, model on new chunks, worker, metrics |
| `komodo/docker-compose.yml`, `k8s/deployment.yml` | drop `GCP_REGION`; model value in `k8s/deployment.yml` |
| `CLAUDE.md`, `README.md` if affected, `docs/{architecture,domain,dependencies,operations}.md` | model, location, state, progress query, recovery |
| Tests | `pkg/raghandler/coverage_test.go` and `pkg/embedder/embedder_test.go` (test doubles gain `Model()`, new search argument and readiness calls), `pkg/embedder/google_test.go` (768 values, Vertex request shape), `pkg/dbhandler/chunk_sqlmock_test.go` and a new `reembed_sqlmock_test.go`, `internal/config/config_test.go`, `cmd/rag-manager/main_test.go` (no region requirement), new `pkg/raghandler/reembed_test.go` and `reembed_integration_test.go` |

The flags are defined twice (`cmd/rag-manager/main.go` `init()` and `config.Bootstrap`); both change, and so does `config.InitConfig`.

### Database operations

"Live pending" below means `c.tm_delete IS NULL AND d.tm_delete IS NULL AND c.embedding_v2_model IS DISTINCT FROM $model`, with `rag_documents d` joined on `d.id = c.document_id`.

- `ChunkCreate`, `ChunkCreateBatch`: write `embedding_v2`, `embedding_v2_model` instead of `embedding`.
- `ChunkSearchByRagID(ctx, ragID, model, embedding, topK)`: the existing materialized CTE with `embedding_v2`, plus `embedding_v2_model = $model AND embedding_v2 IS NOT NULL`.
- `RagEmbeddingReady(ctx, ragID, model)`: the mark equals the model, or no live pending chunk of the RAG exists. The mark is compared with `IS NOT DISTINCT FROM` inside `EXISTS`, so a NULL mark yields false, not NULL. A RAG that does not exist has no chunks and is reported ready; the search then returns nothing, as today.
- `RagEmbeddingClearOtherMarks(ctx, model)`: set the mark to NULL where it names another model.
- `RagEmbeddingMarkReady(ctx, model)`: set the mark on live RAGs whose mark is distinct from the model, that have a live chunk with `embedding_v2_model = $model` and no live pending chunk.
- `ChunkCountPendingEmbedding(ctx, model)`, `ChunkGetsPendingEmbedding(ctx, model, afterRagID, afterID, limit)`: keyset on `(rag_id, id)`, returning id, RAG id and text. A chunk that fails therefore does not come back within the same pass.
- `ChunkSetEmbedding(ctx, id, model, embedding)`, `ChunkSetEmbeddingFailed(ctx, id, model)`: update one row where `tm_delete IS NULL AND embedding_v2_model IS DISTINCT FROM $model`. The failed variant sets `embedding_v2 = NULL`, so a vector left from an earlier model can never be searched under the new mark.
- `EmbeddingWorkerLock(ctx)`: `pg_try_advisory_lock` with a constant key on a `db.Conn`; the returned release function unlocks with a context that is not canceled, closes, and discards the connection (`conn.Raw` returning `driver.ErrBadConn`) if unlocking fails or returns false.

### Worker

`RunReembedWorker(ctx)` runs a pass at once and then after the tick or the backoff until the context ends. A pass: lock, clear other marks, mark ready, count pending, then batches of 100 with 5 goroutines, marking ready and logging progress after each batch, and a completion line with the number embedded, failed, and still pending. The first pass level error cancels the other goroutines of the pass; canceled calls are never counted. Delays, the clock and the limits are fields of the handler so tests can shorten them.

A chunk: embed with a 30 second timeout per call and retries for `IsRetryable` errors (1, 2, 4, 8, 16 seconds; a 429 sets a cool down that every goroutine waits for); on success store it; otherwise embed the probe the same way (same timeout, retries and cool down), stop the pass if the probe fails, ignore a 429, count the failure and mark failed as described in D4. Chunks and probe are embedded with `EmbedTexts` (one text, task type `RETRIEVAL_DOCUMENT`), never with `EmbedText`.

The failure counts and the cool down are shared by the goroutines and guarded by a mutex. Every wait returns as soon as the context ends. A call that timed out counts as a failure; a call canceled because the parent context ended does not, which is told apart by the parent's `ctx.Err()`.

### Query

`QueryRag`: `RagEmbeddingReady` (error `Unavailable` / `RAG_EMBEDDING_IN_PROGRESS` when false), embed (duration observed in `bin_rag_manager_query_embedding_process_time`), search, `RagEmbeddingReady` again.

### Verification

- Embedder: a fake Vertex endpoint checks model and location in the path, task types, 768 dimensions; 429, 5xx, 400, wrong length, empty, zero vector; constructor location and behavior with a missing and a dummy credential file.
- Worker and query: gomock tests for each branch of D2 to D4, including: nothing recorded when the probe fails; backoff growing and starting over; a 429 cool down seen by all goroutines; the one hour rule for 5xx with a fake clock; ready before and not ready after the search; chunks and probe sent as documents. All run with `-race`.
- `dbhandler` sqlmock tests run in CI for every new statement.
- Configuration: defaults, and only `GCP_REGION` set.
- PostgreSQL with pgvector (local container, synthetic values), in a test that runs when `RAG_TEST_POSTGRESQL_DSN` is set: migration up, down, up; RAG with old vectors only fails, filled RAG answers; restart in the middle resumes; two concurrent workers embed each chunk once; chunk deleted during the fill; chunk inserted the old way; ingestion after the switch; a model change from M to N clears the marks and converts again, and a chunk that fails under N is not returned; the advisory lock is taken by one connection at a time and can be taken again after release. This test is skipped without the variable, so it is run locally against a container before the pull request and its output is recorded.
