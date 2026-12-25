package dbhandler

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-rag-manager/models/chunk"
)

// embeddingWorkerLockKey is the advisory lock key that lets one replica at a time re-embed.
const embeddingWorkerLockKey int64 = 0x7261672d656d62 // "rag-emb"

// A chunk is live when neither it nor its document is deleted, and pending when it has not been
// embedded with the given model ($1).
const (
	queryChunkPendingFrom = `FROM rag_chunks c
              JOIN rag_documents d ON d.id = c.document_id
              WHERE c.tm_delete IS NULL AND d.tm_delete IS NULL AND c.embedding_v2_model IS DISTINCT FROM $1`

	queryRagEmbeddingReady = `SELECT EXISTS (
                  SELECT 1 FROM rag_rags WHERE id = $2 AND embedding_ready_model IS NOT DISTINCT FROM $1
              ) OR NOT EXISTS (
                  SELECT 1 ` + queryChunkPendingFrom + ` AND c.rag_id = $2
              )`

	queryRagEmbeddingClearOtherMarks = `UPDATE rag_rags SET embedding_ready_model = NULL WHERE embedding_ready_model <> $1`

	// a rag without any chunk of the model is not marked: its first document may still be on
	// its way from a replica of the previous version.
	queryRagEmbeddingMarkReady = `UPDATE rag_rags r SET embedding_ready_model = $1
              WHERE r.tm_delete IS NULL AND r.embedding_ready_model IS DISTINCT FROM $1
                AND EXISTS (
                  SELECT 1 FROM rag_chunks m
                  JOIN rag_documents md ON md.id = m.document_id
                  WHERE m.rag_id = r.id AND m.tm_delete IS NULL AND md.tm_delete IS NULL AND m.embedding_v2_model = $1
                )
                AND NOT EXISTS (
                  SELECT 1 ` + queryChunkPendingFrom + ` AND c.rag_id = r.id
                )`

	queryChunkCountPendingEmbedding = `SELECT count(*) ` + queryChunkPendingFrom

	queryChunkGetsPendingEmbedding = `SELECT c.id, c.rag_id, c.text ` + queryChunkPendingFrom + `
                AND (c.rag_id, c.id) > ($2, $3)
              ORDER BY c.rag_id, c.id
              LIMIT $4`

	queryChunkSetEmbedding = `UPDATE rag_chunks SET embedding_v2 = $2::vector, embedding_v2_model = $1
              WHERE id = $3 AND tm_delete IS NULL AND embedding_v2_model IS DISTINCT FROM $1`

	// the vector is cleared so that one left from an earlier model is never searched as this model's.
	queryChunkSetEmbeddingFailed = `UPDATE rag_chunks SET embedding_v2 = NULL, embedding_v2_model = $1
              WHERE id = $2 AND tm_delete IS NULL AND embedding_v2_model IS DISTINCT FROM $1`
)

// RagEmbeddingReady reports whether the rag may be searched with vectors of the model.
func (h *handler) RagEmbeddingReady(ctx context.Context, ragID uuid.UUID, model string) (bool, error) {
	var res bool
	if err := h.db.QueryRowContext(ctx, queryRagEmbeddingReady, model, ragID).Scan(&res); err != nil {
		return false, fmt.Errorf("could not check the rag embedding state: %w", err)
	}

	return res, nil
}

// RagEmbeddingClearOtherMarks removes the ready marks that name another model.
func (h *handler) RagEmbeddingClearOtherMarks(ctx context.Context, model string) error {
	if _, err := h.db.ExecContext(ctx, queryRagEmbeddingClearOtherMarks, model); err != nil {
		return fmt.Errorf("could not clear rag embedding marks: %w", err)
	}

	return nil
}

// RagEmbeddingMarkReady marks the rags that have been converted to the model.
func (h *handler) RagEmbeddingMarkReady(ctx context.Context, model string) error {
	if _, err := h.db.ExecContext(ctx, queryRagEmbeddingMarkReady, model); err != nil {
		return fmt.Errorf("could not mark rags as ready: %w", err)
	}

	return nil
}

// ChunkCountPendingEmbedding returns the number of live chunks not yet embedded with the model.
func (h *handler) ChunkCountPendingEmbedding(ctx context.Context, model string) (int, error) {
	var res int
	if err := h.db.QueryRowContext(ctx, queryChunkCountPendingEmbedding, model).Scan(&res); err != nil {
		return 0, fmt.Errorf("could not count pending chunks: %w", err)
	}

	return res, nil
}

// ChunkGetsPendingEmbedding returns pending chunks ordered by (rag id, chunk id), starting after
// the given pair. Only the ID, RagID and Text fields are set.
func (h *handler) ChunkGetsPendingEmbedding(ctx context.Context, model string, afterRagID, afterID uuid.UUID, limit int) ([]*chunk.Chunk, error) {
	rows, err := h.db.QueryContext(ctx, queryChunkGetsPendingEmbedding, model, afterRagID, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("could not query pending chunks: %w", err)
	}
	defer func() { _ = rows.Close() }()

	res := []*chunk.Chunk{}
	for rows.Next() {
		var c chunk.Chunk
		if err := rows.Scan(&c.ID, &c.RagID, &c.Text); err != nil {
			return nil, fmt.Errorf("could not scan pending chunk: %w", err)
		}
		res = append(res, &c)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("could not iterate pending chunks: %w", err)
	}

	return res, nil
}

// ChunkSetEmbedding stores the vector of a chunk that is still pending for the model.
// A chunk that was deleted or already handled is left as it is.
func (h *handler) ChunkSetEmbedding(ctx context.Context, id uuid.UUID, model string, embedding []float32) error {
	if _, err := h.db.ExecContext(ctx, queryChunkSetEmbedding, model, formatEmbedding(embedding), id); err != nil {
		return fmt.Errorf("could not store the chunk embedding: %w", err)
	}

	return nil
}

// ChunkSetEmbeddingFailed records that a pending chunk cannot be embedded with the model.
func (h *handler) ChunkSetEmbeddingFailed(ctx context.Context, id uuid.UUID, model string) error {
	if _, err := h.db.ExecContext(ctx, queryChunkSetEmbeddingFailed, model, id); err != nil {
		return fmt.Errorf("could not mark the chunk embedding as failed: %w", err)
	}

	return nil
}

// EmbeddingWorkerLock takes the session advisory lock of the re-embed worker without waiting.
// When ok is true the caller must call release.
func (h *handler) EmbeddingWorkerLock(ctx context.Context) (release func(), ok bool, err error) {
	conn, err := h.db.Conn(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("could not get a connection: %w", err)
	}

	if errLock := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, embeddingWorkerLockKey).Scan(&ok); errLock != nil {
		// the lock may have been taken although the answer was lost
		discardConn(conn)
		return nil, false, fmt.Errorf("could not take the advisory lock: %w", errLock)
	}
	if !ok {
		_ = conn.Close()
		return nil, false, nil
	}

	// the release runs even when ctx has ended, so it does not use it
	release = func() { //nolint:contextcheck // see above
		unlocked := false
		err := conn.QueryRowContext(context.Background(), `SELECT pg_advisory_unlock($1)`, embeddingWorkerLockKey).Scan(&unlocked)
		if err != nil || !unlocked {
			logrus.WithField("func", "EmbeddingWorkerLock").Warnf("Could not release the advisory lock, discarding the connection. err: %v", err)
			discardConn(conn)
			return
		}
		_ = conn.Close()
	}

	return release, true, nil
}

// discardConn closes the underlying session instead of returning it to the pool, which ends
// every lock it holds.
func discardConn(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}
