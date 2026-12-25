package raghandler

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres" // migration driver
	_ "github.com/golang-migrate/migrate/v4/source/file"       // migration source
	_ "github.com/lib/pq"                                      // database driver
	"google.golang.org/genai"

	cerrors "monorepo/bin-common-handler/models/errors"

	dbchunk "monorepo/bin-rag-manager/models/chunk"
	"monorepo/bin-rag-manager/pkg/dbhandler"
	"monorepo/bin-rag-manager/pkg/embedder"
)

// The test below runs against a real PostgreSQL with pgvector. It drops and recreates the tables
// of rag-manager, so point RAG_TEST_POSTGRESQL_DSN at a throwaway database only.
const envTestDSN = "RAG_TEST_POSTGRESQL_DSN"

// pgEmbedder returns deterministic vectors and records the texts it was asked to embed.
type pgEmbedder struct {
	model string

	mu     sync.Mutex
	calls  map[string]int
	reject map[string]bool
	hook   func(text string) error
}

func newPGEmbedder(model string) *pgEmbedder {
	return &pgEmbedder{model: model, calls: map[string]int{}, reject: map[string]bool{}}
}

func (e *pgEmbedder) Model() string { return e.model }

func (e *pgEmbedder) vector(text string) []float32 {
	res := make([]float32, embedder.Dimension)
	res[0] = 1
	res[1] = float32(len(text)) / 100
	return res
}

func (e *pgEmbedder) EmbedText(_ context.Context, text string) ([]float32, error) {
	return e.vector(text), nil
}

func (e *pgEmbedder) EmbedTexts(_ context.Context, texts []string) ([][]float32, error) {
	text := texts[0]

	e.mu.Lock()
	e.calls[text]++
	reject, hook := e.reject[text], e.hook
	e.mu.Unlock()

	if reject {
		return nil, genai.APIError{Code: 400, Status: "INVALID_ARGUMENT"}
	}
	if hook != nil {
		if err := hook(text); err != nil {
			return nil, err
		}
	}

	return [][]float32{e.vector(text)}, nil
}

func (e *pgEmbedder) count(text string) int {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.calls[text]
}

type pgFixture struct {
	t   *testing.T
	db  *sql.DB
	dsn string
}

func (f *pgFixture) exec(query string, args ...any) {
	f.t.Helper()

	if _, err := f.db.Exec(query, args...); err != nil {
		f.t.Fatalf("could not execute %q: %v", query, err)
	}
}

func (f *pgFixture) scalar(query string, args ...any) int {
	f.t.Helper()

	var res int
	if err := f.db.QueryRow(query, args...).Scan(&res); err != nil {
		f.t.Fatalf("could not query %q: %v", query, err)
	}

	return res
}

// handler returns a handler with its own connection pool, like a separate replica.
func (f *pgFixture) handler(emb embedder.Embedder) *ragHandler {
	f.t.Helper()

	db, err := sql.Open("postgres", f.dsn)
	if err != nil {
		f.t.Fatalf("could not open: %v", err)
	}
	f.t.Cleanup(func() { _ = db.Close() })

	h := NewRagHandler(emb, dbhandler.NewHandler(db), nil, nil, "").(*ragHandler)
	h.reembed.batchSize = 3

	return h
}

func (f *pgFixture) rag() (uuid.UUID, uuid.UUID) {
	f.t.Helper()

	ragID, docID := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
	f.exec(`INSERT INTO rag_rags (id, customer_id, name) VALUES ($1, $1, 'r')`, ragID)
	f.exec(`INSERT INTO rag_documents (id, customer_id, rag_id, name, status) VALUES ($1, $2, $2, 'd', 'ready')`, docID, ragID)

	return ragID, docID
}

// oldChunk inserts a chunk the way the previous version does.
func (f *pgFixture) oldChunk(ragID, docID uuid.UUID, text string) uuid.UUID {
	f.t.Helper()

	id := uuid.Must(uuid.NewV4())
	vector := "[" + strings.Repeat("0.5,", embedder.Dimension-1) + "0.5]"
	f.exec(`INSERT INTO rag_chunks (id, document_id, rag_id, customer_id, text, embedding) VALUES ($1, $2, $3, $3, $4, $5::vector)`, id, docID, ragID, text, vector)

	return id
}

func pass(t *testing.T, h *ragHandler, state *reembedState) int {
	t.Helper()

	embedded, err := h.reembedRun(context.Background(), state)
	if err != nil {
		t.Fatalf("the pass failed: %v", err)
	}

	return embedded
}

func expectInProgress(t *testing.T, h *ragHandler, ragID uuid.UUID) {
	t.Helper()

	_, err := h.QueryRag(context.Background(), ragID, "question", 10)
	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) || ve.Reason != "RAG_EMBEDDING_IN_PROGRESS" {
		t.Fatalf("expect the in progress error, got: %v", err)
	}
}

func expectTexts(t *testing.T, h *ragHandler, ragID uuid.UUID, texts ...string) {
	t.Helper()

	res, err := h.QueryRag(context.Background(), ragID, "question", 10)
	if err != nil {
		t.Fatalf("expect a result, got: %v", err)
	}
	got := map[string]bool{}
	for _, s := range res.Sources {
		got[s.Text] = true
	}
	if len(got) != len(texts) {
		t.Fatalf("expect texts %v, got: %v", texts, got)
	}
	for _, text := range texts {
		if !got[text] {
			t.Fatalf("expect texts %v, got: %v", texts, got)
		}
	}
}

func Test_reembed_postgresql(t *testing.T) {
	dsn := os.Getenv(envTestDSN)
	if dsn == "" {
		t.Skipf("%s is not set", envTestDSN)
	}

	m, err := migrate.New("file://../../migrations", dsn)
	if err != nil {
		t.Fatalf("could not open the migrations: %v", err)
	}
	t.Cleanup(func() { _, _ = m.Close() })
	step := func(name string, run func() error) {
		if errRun := run(); errRun != nil && !errors.Is(errRun, migrate.ErrNoChange) {
			t.Fatalf("migration %s failed: %v", name, errRun)
		}
		version, dirty, _ := m.Version()
		t.Logf("migration %s. version: %d, dirty: %v", name, version, dirty)
	}
	step("reset", m.Down)
	step("up", m.Up)
	step("down", m.Down)
	step("up again", m.Up)
	step("back to the previous schema", func() error { return m.Migrate(2) })

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("could not open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f := &pgFixture{t: t, db: db, dsn: dsn}

	// data written by the previous version
	ragA, docA := f.rag()
	textsA := []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8"}
	for _, text := range textsA {
		f.oldChunk(ragA, docA, text)
	}
	ragB, docB := f.rag()
	f.oldChunk(ragB, docB, "b1")
	deleted := f.oldChunk(ragB, docB, "b-deleted")
	f.exec(`UPDATE rag_chunks SET tm_delete = now() WHERE id = $1`, deleted)
	// a live chunk left under a deleted document
	_, docGone := f.rag()
	f.oldChunk(ragB, docGone, "b-orphan")
	f.exec(`UPDATE rag_documents SET tm_delete = now() WHERE id = $1`, docGone)

	step("upgrade", m.Up)

	emb := newPGEmbedder("model-m")
	h := f.handler(emb)

	t.Run("old vectors only", func(t *testing.T) {
		expectInProgress(t, h, ragA)
		expectInProgress(t, h, ragB)
		expectTexts(t, h, uuid.Must(uuid.NewV4()))
	})

	t.Run("interrupted and resumed", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var mu sync.Mutex
		calls := 0
		emb.hook = func(string) error {
			mu.Lock()
			defer mu.Unlock()
			calls++
			if calls > 4 {
				cancel()
				return context.Canceled
			}
			return nil
		}
		_, errRun := h.reembedRun(ctx, newReembedState())
		if errRun == nil {
			t.Fatalf("expect the interrupted pass to report it")
		}
		emb.hook = nil

		done := f.scalar(`SELECT count(*) FROM rag_chunks WHERE embedding_v2_model = 'model-m'`)
		if done == 0 || done >= 9 {
			t.Fatalf("expect a partial conversion, got: %d", done)
		}

		already := map[string]int{}
		rows, errQuery := db.Query(`SELECT text FROM rag_chunks WHERE embedding_v2_model = 'model-m'`)
		if errQuery != nil {
			t.Fatalf("query: %v", errQuery)
		}
		for rows.Next() {
			var text string
			_ = rows.Scan(&text)
			already[text] = emb.count(text)
		}
		_ = rows.Close()

		// a restarted replica
		pass(t, f.handler(emb), newReembedState())
		for text, count := range already {
			if emb.count(text) != count {
				t.Errorf("converted chunk %s was embedded again", text)
			}
		}
		expectTexts(t, h, ragA, textsA...)
		expectTexts(t, h, ragB, "b1")
		if emb.count("b-deleted") != 0 || emb.count("b-orphan") != 0 {
			t.Errorf("deleted chunks must not be embedded")
		}
		if marked := f.scalar(`SELECT count(*) FROM rag_rags WHERE embedding_ready_model = 'model-m'`); marked != 2 {
			t.Errorf("expect 2 marked rags, got: %d", marked)
		}
	})

	t.Run("chunk inserted by the previous version into a converted rag", func(t *testing.T) {
		f.oldChunk(ragB, docB, "b2-old")
		// still searchable, without the new chunk
		expectTexts(t, h, ragB, "b1")
		pass(t, h, newReembedState())
		expectTexts(t, h, ragB, "b1", "b2-old")
	})

	t.Run("ingestion after the switch", func(t *testing.T) {
		c := &dbchunk.Chunk{ID: uuid.Must(uuid.NewV4()), DocumentID: docB, RagID: ragB, CustomerID: ragB, Text: "b3-new", EmbeddingModel: emb.Model()}
		if errCreate := h.dbHandler.ChunkCreateBatch(context.Background(), []*dbchunk.Chunk{c}, [][]float32{emb.vector(c.Text)}); errCreate != nil {
			t.Fatalf("create: %v", errCreate)
		}
		expectTexts(t, h, ragB, "b1", "b2-old", "b3-new")
		if emb.count("b3-new") != 0 {
			t.Errorf("a new chunk must not be embedded again")
		}
	})

	t.Run("a rag without chunks is not marked", func(t *testing.T) {
		ragC, docC := f.rag()
		pass(t, h, newReembedState())
		f.oldChunk(ragC, docC, "c1-old")
		expectInProgress(t, h, ragC)
		pass(t, h, newReembedState())
		expectTexts(t, h, ragC, "c1-old")
	})

	t.Run("two replicas embed each chunk once", func(t *testing.T) {
		ragD, docD := f.rag()
		texts := []string{"d01", "d02", "d03", "d04", "d05", "d06", "d07", "d08", "d09", "d10", "d11", "d12"}
		for _, text := range texts {
			f.oldChunk(ragD, docD, text)
		}

		replicas := []*ragHandler{f.handler(emb), f.handler(emb)}
		wg := sync.WaitGroup{}
		for _, r := range replicas {
			wg.Add(1)
			go func() {
				defer wg.Done()
				state := newReembedState()
				for range 3 {
					if _, errRun := r.reembedRun(context.Background(), state); errRun != nil {
						t.Errorf("pass: %v", errRun)
					}
				}
			}()
		}
		wg.Wait()

		for _, text := range texts {
			if got := emb.count(text); got != 1 {
				t.Errorf("expect %s embedded once, got: %d", text, got)
			}
		}
		expectTexts(t, h, ragD, texts[:10]...)
	})

	t.Run("chunk deleted during the fill", func(t *testing.T) {
		ragE, docE := f.rag()
		gone := f.oldChunk(ragE, docE, "e-gone")
		f.oldChunk(ragE, docE, "e-kept")
		emb.hook = func(text string) error {
			if text == "e-gone" {
				f.exec(`DELETE FROM rag_chunks WHERE id = $1`, gone)
			}
			return nil
		}
		pass(t, h, newReembedState())
		emb.hook = nil
		expectTexts(t, h, ragE, "e-kept")
	})

	t.Run("advisory lock", func(t *testing.T) {
		other := f.handler(emb)
		release, ok, errLock := h.dbHandler.EmbeddingWorkerLock(context.Background())
		if errLock != nil || !ok {
			t.Fatalf("expect the lock: %v, %v", ok, errLock)
		}
		if _, ok2, _ := other.dbHandler.EmbeddingWorkerLock(context.Background()); ok2 {
			t.Fatalf("the lock must be exclusive")
		}
		release()
		release2, ok2, errLock2 := other.dbHandler.EmbeddingWorkerLock(context.Background())
		if errLock2 != nil || !ok2 {
			t.Fatalf("expect the released lock: %v, %v", ok2, errLock2)
		}
		release2()
	})

	t.Run("later model change with a chunk that cannot be embedded", func(t *testing.T) {
		next := newPGEmbedder("model-n")
		next.reject["b1"] = true
		hn := f.handler(next)

		expectInProgress(t, hn, ragB)

		state := newReembedState()
		for i := range 5 {
			pass(t, hn, state)
			if i < 4 {
				expectInProgress(t, hn, ragB)
			}
		}
		// given up: the rag opens without it, although a vector of the earlier model existed
		expectTexts(t, hn, ragB, "b2-old", "b3-new")
		if got := f.scalar(`SELECT count(*) FROM rag_chunks WHERE text = 'b1' AND embedding_v2 IS NULL AND embedding_v2_model = 'model-n'`); got != 1 {
			t.Errorf("expect the chunk marked failed, got: %d", got)
		}
		if got := f.scalar(`SELECT count(*) FROM rag_rags WHERE embedding_ready_model = 'model-m'`); got != 0 {
			t.Errorf("expect the marks of the earlier model cleared, got: %d", got)
		}

		// operator recovery
		f.exec(`UPDATE rag_chunks SET embedding_v2_model = NULL WHERE embedding_v2_model = 'model-n' AND embedding_v2 IS NULL AND tm_delete IS NULL`)
		next.reject["b1"] = false
		expectTexts(t, hn, ragB, "b2-old", "b3-new")
		pass(t, hn, state)
		expectTexts(t, hn, ragB, "b1", "b2-old", "b3-new")

		// the previous model is refused until it converts again
		expectInProgress(t, h, ragB)
	})
}
