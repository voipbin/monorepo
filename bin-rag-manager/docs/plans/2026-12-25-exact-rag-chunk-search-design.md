# Exact RAG chunk search

## Problem

`ChunkSearchByRagID` orders by `embedding <=> $1::vector` directly on `rag_chunks`. The planner may answer this from the HNSW index, which is shared by all RAGs. The index returns a limited set of approximate candidates first and the `rag_id` filter runs afterwards, so a search returns fewer chunks than requested, or none, when chunks of other RAGs are closer to the query.

## Goals

1. A search returns the nearest chunks of the given RAG, ordered by distance, up to the requested number.
2. Chunks of other RAGs and soft-deleted chunks are never returned.
3. No session or server settings, and no behavior that depends on the pgvector version or on planner cost estimates.

## Non-goals

Schema, index and configuration changes. Approximate search options. Relevance thresholds. The function signature and callers stay as they are.

## Design

Always search exactly: compute the distance for every live chunk of the RAG, keep the nearest ones, then read their columns.

```sql
WITH scoped AS MATERIALIZED (
    SELECT id, embedding <=> $1::vector AS distance
    FROM rag_chunks
    WHERE rag_id = $2 AND tm_delete IS NULL
), nearest AS (
    SELECT id, distance FROM scoped ORDER BY distance LIMIT $3
)
SELECT c.id, c.document_id, c.rag_id, c.customer_id, c.chunk_index, c.text, c.section_title, c.token_count, c.tm_create,
       n.distance
FROM nearest n JOIN rag_chunks c ON c.id = n.id
ORDER BY n.distance
```

- The HNSW index can only serve an `ORDER BY <column> <operator> <value>` on the table itself. The `MATERIALIZED` CTE has no `ORDER BY`, and the sort runs on the CTE result, so the index cannot be chosen.
- The CTE holds only ids and distances, so chunk texts are read only for the returned rows.
- `scoped` can use the partial index on `rag_id`.

## Alternatives

- A materialized CTE with all columns: copies every chunk text of the RAG and spills to disk for large RAGs.
- `ORDER BY (embedding <=> $1) + 0`: avoids the index but computes the distance twice per row.
- A subquery with `OFFSET 0`: works, but relies on an idiom that does not state its intent.

## Cost and risk

Search time grows linearly with the number of chunks in the RAG. Revisit the approach (approximate search with a fallback) when a single RAG exceeds 10,000 chunks. The HNSW index is no longer used by this query; it is left in place.

An exact scan also sees rows that the HNSW index leaves out, when a RAG has fewer live chunks with a finite distance than requested. A zero vector has a `NaN` distance, which the response cannot encode. A `NULL` embedding cannot be read as a score. The write path always stores a vector, and a zero vector from the embedding model is very unlikely, so neither is handled here.

A search can now return chunks where it previously returned none. There is no relevance threshold, so some of them may be weakly related to the question.

## Verification

- Unit test: the sqlmock expectation matches the query text exactly, so returning to the previous query fails. `Test_ChunkSearchByRagID_QueryFormat` only checks a string declared inside the test, still describes the previous query, and is removed.
- Manual, against a real pgvector database with synthetic vectors: results compared with a brute-force calculation, including closer chunks in other RAGs, many identical vectors, soft-deleted chunks and fewer chunks than requested; the query plan does not use the HNSW index.

## Rollback

Revert the commit. No data or schema changes.
