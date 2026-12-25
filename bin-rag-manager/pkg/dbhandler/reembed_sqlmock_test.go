package dbhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

const testPendingFrom = `FROM rag_chunks c
              JOIN rag_documents d ON d.id = c.document_id
              WHERE c.tm_delete IS NULL AND d.tm_delete IS NULL AND c.embedding_v2_model IS DISTINCT FROM $1`

func Test_handler_RagEmbeddingReady(t *testing.T) {
	sqlStr := `SELECT EXISTS (
                  SELECT 1 FROM rag_rags WHERE id = $2 AND embedding_ready_model IS NOT DISTINCT FROM $1
              ) OR NOT EXISTS (
                  SELECT 1 ` + testPendingFrom + ` AND c.rag_id = $2
              )`
	dbErr := errors.New("boom")

	tests := []struct {
		name string

		ready bool
		err   error
	}{
		{name: "ready", ready: true},
		{name: "not ready"},
		{name: "query error", err: dbErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mock, _ := newTestHandler(t)
			exp := mock.ExpectQuery(sqlStr).WithArgs("m1", testID1)
			if tt.err != nil {
				exp.WillReturnError(tt.err)
			} else {
				exp.WillReturnRows(sqlmock.NewRows([]string{"ready"}).AddRow(tt.ready))
			}

			res, err := h.RagEmbeddingReady(context.Background(), testID1, "m1")
			if !errors.Is(err, tt.err) || res != tt.ready {
				t.Errorf("Wrong match. expect: %v, %v, got: %v, %v", tt.ready, tt.err, res, err)
			}
			assertMet(t, mock)
		})
	}
}

func Test_handler_RagEmbedding_marks(t *testing.T) {
	clearSQL := `UPDATE rag_rags SET embedding_ready_model = NULL WHERE embedding_ready_model <> $1`
	markSQL := `UPDATE rag_rags r SET embedding_ready_model = $1
              WHERE r.tm_delete IS NULL AND r.embedding_ready_model IS DISTINCT FROM $1
                AND EXISTS (
                  SELECT 1 FROM rag_chunks m
                  JOIN rag_documents md ON md.id = m.document_id
                  WHERE m.rag_id = r.id AND m.tm_delete IS NULL AND md.tm_delete IS NULL AND m.embedding_v2_model = $1
                )
                AND NOT EXISTS (
                  SELECT 1 ` + testPendingFrom + ` AND c.rag_id = r.id
                )`
	dbErr := errors.New("boom")

	for _, execErr := range []error{nil, dbErr} {
		h, mock, _ := newTestHandler(t)
		for _, sqlStr := range []string{clearSQL, markSQL} {
			exp := mock.ExpectExec(sqlStr).WithArgs("m1")
			if execErr != nil {
				exp.WillReturnError(execErr)
			} else {
				exp.WillReturnResult(sqlmock.NewResult(0, 1))
			}
		}

		if err := h.RagEmbeddingClearOtherMarks(context.Background(), "m1"); !errors.Is(err, execErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", execErr, err)
		}
		if err := h.RagEmbeddingMarkReady(context.Background(), "m1"); !errors.Is(err, execErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", execErr, err)
		}
		assertMet(t, mock)
	}
}

func Test_handler_ChunkPendingEmbedding(t *testing.T) {
	h, mock, _ := newTestHandler(t)

	mock.ExpectQuery(`SELECT count(*) ` + testPendingFrom).WithArgs("m1").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`SELECT c.id, c.rag_id, c.text `+testPendingFrom+`
                AND (c.rag_id, c.id) > ($2, $3)
              ORDER BY c.rag_id, c.id
              LIMIT $4`).WithArgs("m1", testID1, testID2, 10).
		WillReturnRows(sqlmock.NewRows([]string{"id", "rag_id", "text"}).AddRow(testID3.String(), testID4.String(), "body"))

	count, err := h.ChunkCountPendingEmbedding(context.Background(), "m1")
	if err != nil || count != 2 {
		t.Errorf("Wrong match. expect: 2, got: %d, %v", count, err)
	}

	res, err := h.ChunkGetsPendingEmbedding(context.Background(), "m1", testID1, testID2, 10)
	if err != nil || len(res) != 1 || res[0].ID != testID3 || res[0].RagID != testID4 || res[0].Text != "body" {
		t.Errorf("Wrong match. unexpected chunks: %+v, %v", res, err)
	}
	assertMet(t, mock)
}

func Test_handler_ChunkSetEmbedding(t *testing.T) {
	setSQL := `UPDATE rag_chunks SET embedding_v2 = $2::vector, embedding_v2_model = $1
              WHERE id = $3 AND tm_delete IS NULL AND embedding_v2_model IS DISTINCT FROM $1`
	failedSQL := `UPDATE rag_chunks SET embedding_v2 = NULL, embedding_v2_model = $1
              WHERE id = $2 AND tm_delete IS NULL AND embedding_v2_model IS DISTINCT FROM $1`
	dbErr := errors.New("boom")

	for _, execErr := range []error{nil, dbErr} {
		h, mock, _ := newTestHandler(t)

		set := mock.ExpectExec(setSQL).WithArgs("m1", "[1,2]", testID1)
		failed := mock.ExpectExec(failedSQL).WithArgs("m1", testID1)
		if execErr != nil {
			set.WillReturnError(execErr)
			failed.WillReturnError(execErr)
		} else {
			set.WillReturnResult(sqlmock.NewResult(0, 0))
			failed.WillReturnResult(sqlmock.NewResult(0, 1))
		}

		if err := h.ChunkSetEmbedding(context.Background(), testID1, "m1", []float32{1, 2}); !errors.Is(err, execErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", execErr, err)
		}
		if err := h.ChunkSetEmbeddingFailed(context.Background(), testID1, "m1"); !errors.Is(err, execErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", execErr, err)
		}
		assertMet(t, mock)
	}
}

func Test_handler_EmbeddingWorkerLock(t *testing.T) {
	const (
		lockSQL   = `SELECT pg_try_advisory_lock($1)`
		unlockSQL = `SELECT pg_advisory_unlock($1)`
	)

	t.Run("taken and released", func(t *testing.T) {
		h, mock, _ := newTestHandler(t)
		mock.ExpectQuery(lockSQL).WithArgs(embeddingWorkerLockKey).WillReturnRows(sqlmock.NewRows([]string{"ok"}).AddRow(true))
		mock.ExpectQuery(unlockSQL).WithArgs(embeddingWorkerLockKey).WillReturnRows(sqlmock.NewRows([]string{"ok"}).AddRow(true))

		release, ok, err := h.EmbeddingWorkerLock(context.Background())
		if err != nil || !ok {
			t.Fatalf("Wrong match. expect the lock, got: %v, %v", ok, err)
		}
		release()
		assertMet(t, mock)
	})

	t.Run("held by another replica", func(t *testing.T) {
		h, mock, _ := newTestHandler(t)
		mock.ExpectQuery(lockSQL).WithArgs(embeddingWorkerLockKey).WillReturnRows(sqlmock.NewRows([]string{"ok"}).AddRow(false))

		release, ok, err := h.EmbeddingWorkerLock(context.Background())
		if err != nil || ok || release != nil {
			t.Errorf("Wrong match. expect no lock, got: %v, %v", ok, err)
		}
		assertMet(t, mock)
	})

	t.Run("query error discards the connection", func(t *testing.T) {
		h, mock, _ := newTestHandler(t)
		dbErr := errors.New("boom")
		mock.ExpectQuery(lockSQL).WithArgs(embeddingWorkerLockKey).WillReturnError(dbErr)
		mock.ExpectClose()

		_, ok, err := h.EmbeddingWorkerLock(context.Background())
		if ok || !errors.Is(err, dbErr) {
			t.Errorf("Wrong match. expect the error, got: %v, %v", ok, err)
		}
		assertMet(t, mock)
	})

	t.Run("failed release discards the connection", func(t *testing.T) {
		h, mock, _ := newTestHandler(t)
		mock.ExpectQuery(lockSQL).WithArgs(embeddingWorkerLockKey).WillReturnRows(sqlmock.NewRows([]string{"ok"}).AddRow(true))
		mock.ExpectQuery(unlockSQL).WithArgs(embeddingWorkerLockKey).WillReturnRows(sqlmock.NewRows([]string{"ok"}).AddRow(false))
		mock.ExpectClose()

		release, ok, err := h.EmbeddingWorkerLock(context.Background())
		if err != nil || !ok {
			t.Fatalf("Wrong match. expect the lock, got: %v, %v", ok, err)
		}
		release()
		assertMet(t, mock)
	})
}
