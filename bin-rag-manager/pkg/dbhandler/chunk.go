package dbhandler

import (
	"context"
	"fmt"
	"strings"

	sq "github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"

	"monorepo/bin-rag-manager/models/chunk"
)

const tableRagChunks = "rag_chunks"

// formatEmbedding converts a []float32 slice to the pgvector string format: [0.1,0.2,0.3]
func formatEmbedding(embedding []float32) string {
	parts := make([]string, len(embedding))
	for i, v := range embedding {
		parts[i] = fmt.Sprintf("%g", v)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// chunkColumns returns the column names for the rag_chunks table (excluding embedding).
func chunkColumns() []string {
	return []string{
		"id",
		"document_id",
		"rag_id",
		"customer_id",
		"chunk_index",
		"text",
		"section_title",
		"token_count",
		"tm_create",
		"tm_delete",
	}
}

// ChunkCreate inserts a new chunk with its embedding vector.
// Timestamps are set in Go so the caller's struct is populated after insert.
func (h *handler) ChunkCreate(ctx context.Context, c *chunk.Chunk, embedding []float32) error {
	c.TMCreate = h.utilHandler.TimeNow()

	embStr := formatEmbedding(embedding)

	q := psql.Insert(tableRagChunks).
		Columns(
			"id",
			"document_id",
			"rag_id",
			"customer_id",
			"chunk_index",
			"text",
			"section_title",
			"embedding_v2",
			"embedding_v2_model",
			"token_count",
			"tm_create",
		).
		Values(
			c.ID,
			c.DocumentID,
			c.RagID,
			c.CustomerID,
			c.ChunkIndex,
			c.Text,
			c.SectionTitle,
			// pgvector accepts a string literal cast to vector type
			sq.Expr("?::vector", embStr),
			c.EmbeddingModel,
			c.TokenCount,
			c.TMCreate,
		)

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("could not build chunk insert query: %w", err)
	}

	_, err = h.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return fmt.Errorf("could not execute chunk insert: %w", err)
	}

	return nil
}

// ChunkCreateBatch inserts multiple chunks with their embedding vectors within a transaction
func (h *handler) ChunkCreateBatch(ctx context.Context, chunks []*chunk.Chunk, embeddings [][]float32) error {
	if len(chunks) != len(embeddings) {
		return fmt.Errorf("chunks and embeddings length mismatch: %d != %d", len(chunks), len(embeddings))
	}

	if len(chunks) == 0 {
		return nil
	}

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("could not begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	for i, c := range chunks {
		c.TMCreate = h.utilHandler.TimeNow()

		embStr := formatEmbedding(embeddings[i])

		q := psql.Insert(tableRagChunks).
			Columns(
				"id",
				"document_id",
				"rag_id",
				"customer_id",
				"chunk_index",
				"text",
				"section_title",
				"embedding_v2",
				"embedding_v2_model",
				"token_count",
				"tm_create",
			).
			Values(
				c.ID,
				c.DocumentID,
				c.RagID,
				c.CustomerID,
				c.ChunkIndex,
				c.Text,
				c.SectionTitle,
				sq.Expr("?::vector", embStr),
				c.EmbeddingModel,
				c.TokenCount,
				c.TMCreate,
			)

		sqlStr, args, err := q.ToSql()
		if err != nil {
			return fmt.Errorf("could not build chunk batch insert query for index %d: %w", i, err)
		}

		_, err = tx.ExecContext(ctx, sqlStr, args...)
		if err != nil {
			return fmt.Errorf("could not execute chunk batch insert for index %d: %w", i, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("could not commit chunk batch insert: %w", err)
	}

	return nil
}

// ChunkSearchByRagID performs an exact vector similarity search within a rag.
// Only the vectors produced by the given model are compared.
// It returns the matching chunks and their relevance scores (1 - cosine_distance).
// Raw SQL is used here because squirrel cannot express the pgvector <=> (cosine distance) operator.
func (h *handler) ChunkSearchByRagID(ctx context.Context, ragID uuid.UUID, model string, queryEmbedding []float32, topK int) ([]*chunk.Chunk, []float64, error) {
	embStr := formatEmbedding(queryEmbedding)

	// The HNSW index is shared by all rags and returns its candidates before the rag_id filter,
	// which loses results. The materialized CTE keeps the distance sort away from that index, so
	// every live chunk of the rag is compared. Only ids and distances are materialized.
	query := `WITH scoped AS MATERIALIZED (
                  SELECT id, embedding_v2 <=> $1::vector AS distance
                  FROM rag_chunks
                  WHERE rag_id = $2 AND tm_delete IS NULL
                    AND embedding_v2_model = $4 AND embedding_v2 IS NOT NULL
              ), nearest AS (
                  SELECT id, distance FROM scoped ORDER BY distance LIMIT $3
              )
              SELECT c.id, c.document_id, c.rag_id, c.customer_id, c.chunk_index, c.text, c.section_title, c.token_count, c.tm_create,
                     n.distance
              FROM nearest n JOIN rag_chunks c ON c.id = n.id
              ORDER BY n.distance`

	rows, err := h.db.QueryContext(ctx, query, embStr, ragID, topK, model)
	if err != nil {
		return nil, nil, fmt.Errorf("could not execute chunk search query: %w", err)
	}
	defer func() { _ = rows.Close() }()

	chunks := []*chunk.Chunk{}
	scores := []float64{}

	for rows.Next() {
		var c chunk.Chunk
		var distance float64

		err := rows.Scan(
			&c.ID,
			&c.DocumentID,
			&c.RagID,
			&c.CustomerID,
			&c.ChunkIndex,
			&c.Text,
			&c.SectionTitle,
			&c.TokenCount,
			&c.TMCreate,
			&distance,
		)
		if err != nil {
			return nil, nil, fmt.Errorf("could not scan chunk search row: %w", err)
		}

		chunks = append(chunks, &c)
		scores = append(scores, 1-distance)
	}

	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("could not iterate chunk search rows: %w", err)
	}

	return chunks, scores, nil
}

// ChunkDeleteByDocumentID hard-deletes all chunks for a document
func (h *handler) ChunkDeleteByDocumentID(ctx context.Context, documentID uuid.UUID) error {
	q := psql.Delete(tableRagChunks).
		Where(sq.Eq{"document_id": documentID})

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("could not build chunk delete by document query: %w", err)
	}

	_, err = h.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return fmt.Errorf("could not execute chunk delete by document: %w", err)
	}

	return nil
}

// ChunkDeleteByRagID hard-deletes all chunks for a rag
func (h *handler) ChunkDeleteByRagID(ctx context.Context, ragID uuid.UUID) error {
	q := psql.Delete(tableRagChunks).
		Where(sq.Eq{"rag_id": ragID})

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("could not build chunk delete by rag query: %w", err)
	}

	_, err = h.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return fmt.Errorf("could not execute chunk delete by rag: %w", err)
	}

	return nil
}

// ChunkSoftDeleteByDocumentID soft-deletes all chunks for a document
func (h *handler) ChunkSoftDeleteByDocumentID(ctx context.Context, documentID uuid.UUID) error {
	now := h.utilHandler.TimeNow()

	q := psql.Update(tableRagChunks).
		Set("tm_delete", now).
		Where(sq.Eq{"document_id": documentID}).
		Where("tm_delete IS NULL")

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("could not build chunk soft delete by document query: %w", err)
	}

	_, err = h.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return fmt.Errorf("could not execute chunk soft delete by document: %w", err)
	}

	return nil
}

// ChunkSoftDeleteByRagID soft-deletes all chunks for a rag
func (h *handler) ChunkSoftDeleteByRagID(ctx context.Context, ragID uuid.UUID) error {
	now := h.utilHandler.TimeNow()

	q := psql.Update(tableRagChunks).
		Set("tm_delete", now).
		Where(sq.Eq{"rag_id": ragID}).
		Where("tm_delete IS NULL")

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("could not build chunk soft delete by rag query: %w", err)
	}

	_, err = h.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return fmt.Errorf("could not execute chunk soft delete by rag: %w", err)
	}

	return nil
}
