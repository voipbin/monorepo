package raghandler

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/genai"

	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-rag-manager/models/chunk"
	"monorepo/bin-rag-manager/pkg/dbhandler"
)

var (
	reembedChunkID1 = uuid.FromStringOrNil("eeeeeeee-0001-4eee-8eee-eeeeeeeeeeee")
	reembedChunkID2 = uuid.FromStringOrNil("eeeeeeee-0002-4eee-8eee-eeeeeeeeeeee")

	errRateLimit   = genai.APIError{Code: 429, Status: "RESOURCE_EXHAUSTED"}
	errServer      = genai.APIError{Code: 503, Status: "UNAVAILABLE"}
	errBadRequest  = genai.APIError{Code: 400, Status: "INVALID_ARGUMENT"}
	errCredentials = errors.New("could not fetch a token")
)

// scriptedEmbedder answers each document text from a queue of errors; an empty queue succeeds.
type scriptedEmbedder struct {
	mu     sync.Mutex
	script map[string][]error
	always map[string]error
	calls  map[string]int
	times  []time.Time
}

func newScriptedEmbedder() *scriptedEmbedder {
	return &scriptedEmbedder{script: map[string][]error{}, always: map[string]error{}, calls: map[string]int{}}
}

func (e *scriptedEmbedder) Model() string { return fakeModel }

func (e *scriptedEmbedder) EmbedText(context.Context, string) ([]float32, error) {
	return nil, errors.New("the worker must embed documents, not queries")
}

func (e *scriptedEmbedder) EmbedTexts(_ context.Context, texts []string) ([][]float32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	text := texts[0]
	e.calls[text]++
	e.times = append(e.times, time.Now())
	if err, ok := e.always[text]; ok {
		return nil, err
	}
	if q := e.script[text]; len(q) > 0 {
		e.script[text] = q[1:]
		return nil, q[0]
	}

	return [][]float32{{1}}, nil
}

func (e *scriptedEmbedder) count(text string) int {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.calls[text]
}

func newReembedHandler(t *testing.T) (*ragHandler, *dbhandler.MockDBHandler, *scriptedEmbedder) {
	t.Helper()

	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)
	mockDB := dbhandler.NewMockDBHandler(mc)
	emb := newScriptedEmbedder()

	settings := defaultReembedSettings()
	settings.retryDelay = time.Millisecond
	settings.interval = time.Millisecond
	settings.backoffMin = time.Millisecond
	settings.backoffMax = 4 * time.Millisecond

	return &ragHandler{dbHandler: mockDB, embedder: emb, reembed: settings}, mockDB, emb
}

// expectPass expects a pass that finds the given chunks pending.
func expectPass(mockDB *dbhandler.MockDBHandler, chunks []*chunk.Chunk) {
	mockDB.EXPECT().EmbeddingWorkerLock(gomock.Any()).Return(func() {}, true, nil)
	mockDB.EXPECT().RagEmbeddingClearOtherMarks(gomock.Any(), fakeModel).Return(nil)
	mockDB.EXPECT().RagEmbeddingMarkReady(gomock.Any(), fakeModel).Return(nil).MinTimes(1)
	mockDB.EXPECT().ChunkCountPendingEmbedding(gomock.Any(), fakeModel).Return(len(chunks), nil).MinTimes(1)
	first := mockDB.EXPECT().ChunkGetsPendingEmbedding(gomock.Any(), fakeModel, uuid.Nil, uuid.Nil, 100).Return(chunks, nil)
	last := chunks[len(chunks)-1]
	mockDB.EXPECT().ChunkGetsPendingEmbedding(gomock.Any(), fakeModel, last.RagID, last.ID, 100).Return(nil, nil).After(first).MaxTimes(1)
}

func pendingChunks() []*chunk.Chunk {
	return []*chunk.Chunk{
		{ID: reembedChunkID1, RagID: covRagID, Text: "one"},
		{ID: reembedChunkID2, RagID: covRagID, Text: "two"},
	}
}

func Test_reembedRun_embedsPendingChunks(t *testing.T) {
	h, mockDB, _ := newReembedHandler(t)

	released := false
	mockDB.EXPECT().EmbeddingWorkerLock(gomock.Any()).Return(func() { released = true }, true, nil)
	mockDB.EXPECT().RagEmbeddingClearOtherMarks(gomock.Any(), fakeModel).Return(nil)
	mockDB.EXPECT().RagEmbeddingMarkReady(gomock.Any(), fakeModel).Return(nil).Times(2)
	mockDB.EXPECT().ChunkCountPendingEmbedding(gomock.Any(), fakeModel).Return(2, nil)
	mockDB.EXPECT().ChunkGetsPendingEmbedding(gomock.Any(), fakeModel, uuid.Nil, uuid.Nil, 100).Return(pendingChunks(), nil)
	mockDB.EXPECT().ChunkSetEmbedding(gomock.Any(), reembedChunkID1, fakeModel, []float32{1}).Return(nil)
	mockDB.EXPECT().ChunkSetEmbedding(gomock.Any(), reembedChunkID2, fakeModel, []float32{1}).Return(nil)
	mockDB.EXPECT().ChunkGetsPendingEmbedding(gomock.Any(), fakeModel, covRagID, reembedChunkID2, 100).Return(nil, nil)
	mockDB.EXPECT().ChunkCountPendingEmbedding(gomock.Any(), fakeModel).Return(0, nil)

	embedded, err := h.reembedRun(context.Background(), newReembedState())
	if err != nil || embedded != 2 || !released {
		t.Errorf("Wrong match. expect 2 embedded and the lock released, got: %d, %v, %v", embedded, err, released)
	}
}

func Test_reembedRun_nothingToDo(t *testing.T) {
	tests := []struct {
		name string

		locked bool
	}{
		{name: "the other replica holds the lock"},
		{name: "no pending chunk", locked: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockDB, emb := newReembedHandler(t)
			if tt.locked {
				mockDB.EXPECT().EmbeddingWorkerLock(gomock.Any()).Return(func() {}, true, nil)
				mockDB.EXPECT().RagEmbeddingClearOtherMarks(gomock.Any(), fakeModel).Return(nil)
				mockDB.EXPECT().RagEmbeddingMarkReady(gomock.Any(), fakeModel).Return(nil)
				mockDB.EXPECT().ChunkCountPendingEmbedding(gomock.Any(), fakeModel).Return(0, nil)
			} else {
				mockDB.EXPECT().EmbeddingWorkerLock(gomock.Any()).Return(nil, false, nil)
			}

			embedded, err := h.reembedRun(context.Background(), newReembedState())
			if err != nil || embedded != 0 || len(emb.times) != 0 {
				t.Errorf("Wrong match. expect no work and no call, got: %d, %v, %d", embedded, err, len(emb.times))
			}
		})
	}
}

func Test_reembedRun_retries(t *testing.T) {
	h, mockDB, emb := newReembedHandler(t)
	emb.script["one"] = []error{errRateLimit, errServer, errCredentials}

	chunks := pendingChunks()[:1]
	expectPass(mockDB, chunks)
	mockDB.EXPECT().ChunkSetEmbedding(gomock.Any(), reembedChunkID1, fakeModel, []float32{1}).Return(nil)

	if _, err := h.reembedRun(context.Background(), newReembedState()); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if got := emb.count("one"); got != 4 {
		t.Errorf("Wrong match. expect 4 calls, got: %d", got)
	}
	if got := emb.count(reembedProbeText); got != 0 {
		t.Errorf("Wrong match. expect no probe, got: %d", got)
	}
}

// a problem of the provider ends the pass and is never held against a chunk.
func Test_reembedRun_probeFailure(t *testing.T) {
	h, mockDB, emb := newReembedHandler(t)
	emb.always["one"] = errCredentials
	emb.always["two"] = errCredentials
	emb.always[reembedProbeText] = errCredentials

	expectPass(mockDB, pendingChunks())
	state := newReembedState()

	embedded, err := h.reembedRun(context.Background(), state)
	if !errors.Is(err, errCredentials) || embedded != 0 {
		t.Errorf("Wrong match. expect the pass to fail, got: %d, %v", embedded, err)
	}
	if len(state.failures) != 0 {
		t.Errorf("Wrong match. expect no counted failure, got: %d", len(state.failures))
	}
}

func Test_reembedRun_chunkFailures(t *testing.T) {
	tests := []struct {
		name string

		err     error
		passes  int
		elapsed time.Duration // clock step before the last pass

		expectFailed bool
	}{
		{name: "request error is given up after five passes", err: errBadRequest, passes: 5, expectFailed: true},
		{name: "request error is kept for four passes", err: errBadRequest, passes: 4},
		{name: "server error is kept within an hour", err: errServer, passes: 7},
		{name: "server error is given up after an hour", err: errServer, passes: 5, elapsed: time.Hour, expectFailed: true},
		{name: "server error needs five passes even after an hour", err: errServer, passes: 4, elapsed: time.Hour},
		{name: "rate limit is never counted", err: errRateLimit, passes: 7, elapsed: time.Hour},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _, emb := newReembedHandler(t)
			emb.always["one"] = tt.err

			now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			h.reembed.now = func() time.Time { return now }

			failed := 0
			state := newReembedState()
			for i := range tt.passes {
				if i == tt.passes-1 {
					now = now.Add(tt.elapsed)
				}

				// a fresh mock per pass, so the expectations of one pass cannot serve another
				mc := gomock.NewController(t)
				mockDB := dbhandler.NewMockDBHandler(mc)
				h.dbHandler = mockDB
				expectPass(mockDB, pendingChunks()[:1])
				mockDB.EXPECT().ChunkSetEmbeddingFailed(gomock.Any(), reembedChunkID1, fakeModel).DoAndReturn(
					func(context.Context, uuid.UUID, string) error { failed++; return nil },
				).MaxTimes(1)

				if _, err := h.reembedRun(context.Background(), state); err != nil {
					t.Fatalf("Wrong match. a chunk failure must not fail the pass: %v", err)
				}
				mc.Finish()
			}

			if (failed == 1) != tt.expectFailed || failed > 1 {
				t.Errorf("Wrong match. expect failed: %v, got: %d", tt.expectFailed, failed)
			}
			if tt.expectFailed && len(state.failures) != 0 {
				t.Errorf("Wrong match. the count of a given up chunk must be dropped")
			}
		})
	}
}

func Test_reembedRun_databaseErrors(t *testing.T) {
	dbErr := errors.New("database down")

	t.Run("lock", func(t *testing.T) {
		h, mockDB, _ := newReembedHandler(t)
		mockDB.EXPECT().EmbeddingWorkerLock(gomock.Any()).Return(nil, false, dbErr)

		if _, err := h.reembedRun(context.Background(), newReembedState()); !errors.Is(err, dbErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", dbErr, err)
		}
	})

	t.Run("store", func(t *testing.T) {
		h, mockDB, _ := newReembedHandler(t)
		h.reembed.concurrency = 1
		expectPass(mockDB, pendingChunks())
		mockDB.EXPECT().ChunkSetEmbedding(gomock.Any(), reembedChunkID1, fakeModel, gomock.Any()).Return(dbErr)

		state := newReembedState()
		if _, err := h.reembedRun(context.Background(), state); !errors.Is(err, dbErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", dbErr, err)
		}
		if len(state.failures) != 0 {
			t.Errorf("Wrong match. expect no counted failure")
		}
	})
}

// a rate limited call holds back the calls of the other goroutines too.
func Test_reembedCall_sharedCooldown(t *testing.T) {
	h, _, emb := newReembedHandler(t)
	h.reembed.retryDelay = 50 * time.Millisecond
	h.reembed.maxRetries = 0
	emb.script["one"] = []error{errRateLimit}
	state := newReembedState()

	if _, err := h.reembedCall(context.Background(), state, "one"); !errors.As(err, &genai.APIError{}) {
		t.Fatalf("Wrong match. expect the rate limit, got: %v", err)
	}
	start := time.Now()
	if _, err := h.reembedCall(context.Background(), state, "two"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if waited := time.Since(start); waited < 40*time.Millisecond {
		t.Errorf("Wrong match. expect the second call to wait, waited: %s", waited)
	}

	state.setCooldown(time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.reembedCall(ctx, state, "two"); !errors.Is(err, context.Canceled) {
		t.Errorf("Wrong match. expect the wait to end with the context, got: %v", err)
	}
}

func Test_nextBackoff(t *testing.T) {
	expect := []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second, 160 * time.Second, 300 * time.Second, 300 * time.Second}

	d := time.Duration(0)
	for i, e := range expect {
		d = nextBackoff(d, 10*time.Second, 5*time.Minute)
		if d != e {
			t.Errorf("Wrong match. step %d expect: %s, got: %s", i, e, d)
		}
	}
}

func Test_RunReembedWorker_runsUntilCancelled(t *testing.T) {
	h, mockDB, _ := newReembedHandler(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runs := 0
	mockDB.EXPECT().EmbeddingWorkerLock(gomock.Any()).DoAndReturn(func(context.Context) (func(), bool, error) {
		runs++
		switch runs {
		case 1:
			return nil, false, errors.New("boom")
		case 3:
			cancel()
		}
		return nil, false, nil
	}).MinTimes(3)

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.RunReembedWorker(ctx)
	}()

	select {
	case <-done:
	case <-time.After(dispatchWait):
		t.Fatal("the worker did not stop")
	}
}

func Test_QueryRag_embeddingNotReady(t *testing.T) {
	tests := []struct {
		name string

		before bool
	}{
		{name: "not converted"},
		{name: "a conversion started during the search", before: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockDB := dbhandler.NewMockDBHandler(mc)
			emb := &fakeEmbedder{}
			h := &ragHandler{dbHandler: mockDB, embedder: emb}

			if tt.before {
				first := mockDB.EXPECT().RagEmbeddingReady(gomock.Any(), covRagID, fakeModel).Return(true, nil)
				mockDB.EXPECT().ChunkSearchByRagID(gomock.Any(), covRagID, fakeModel, gomock.Any(), 3).Return([]*chunk.Chunk{{Text: "x"}}, []float64{1}, nil)
				mockDB.EXPECT().RagEmbeddingReady(gomock.Any(), covRagID, fakeModel).Return(false, nil).After(first)
			} else {
				mockDB.EXPECT().RagEmbeddingReady(gomock.Any(), covRagID, fakeModel).Return(false, nil)
			}

			res, err := h.QueryRag(context.Background(), covRagID, "q", 3)

			var ve *cerrors.VoipbinError
			if res != nil || !errors.As(err, &ve) || ve.Reason != "RAG_EMBEDDING_IN_PROGRESS" || ve.Status != cerrors.StatusUnavailable {
				t.Errorf("Wrong match. expect the in progress error, got: %v, %v", res, err)
			}
			if !tt.before && len(emb.queries) != 0 {
				t.Errorf("Wrong match. the query must not be embedded")
			}
		})
	}
}

func Test_QueryRag_readinessError(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockDB := dbhandler.NewMockDBHandler(mc)
	h := &ragHandler{dbHandler: mockDB, embedder: &fakeEmbedder{}}

	dbErr := errors.New("boom")
	mockDB.EXPECT().RagEmbeddingReady(gomock.Any(), covRagID, fakeModel).Return(false, dbErr)

	if _, err := h.QueryRag(context.Background(), covRagID, "q", 3); !errors.Is(err, dbErr) {
		t.Errorf("Wrong match. expect: %v, got: %v", dbErr, err)
	}
}

func Test_reembedSettings_schedule(t *testing.T) {
	s := defaultReembedSettings()
	errPass := errors.New("boom")

	tests := []struct {
		name string

		backoff  time.Duration
		embedded int
		err      error

		expectBackoff time.Duration
		expectDelay   time.Duration
	}{
		{"success", time.Minute, 3, nil, 0, 30 * time.Second},
		{"first failure", 0, 0, errPass, 10 * time.Second, 10 * time.Second},
		{"next failure", 40 * time.Second, 0, errPass, 80 * time.Second, 80 * time.Second},
		{"failure after progress", 80 * time.Second, 1, errPass, 10 * time.Second, 10 * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backoff, delay := s.schedule(tt.backoff, tt.embedded, tt.err)
			if backoff != tt.expectBackoff || delay != tt.expectDelay {
				t.Errorf("Wrong match. expect: %s, %s, got: %s, %s", tt.expectBackoff, tt.expectDelay, backoff, delay)
			}
		})
	}
}

// blockingEmbedder never answers: a call ends only with its context.
type blockingEmbedder struct{ scriptedEmbedder }

func (e *blockingEmbedder) EmbedTexts(ctx context.Context, _ []string) ([][]float32, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func Test_reembedCall_timeout(t *testing.T) {
	h := &ragHandler{embedder: &blockingEmbedder{}, reembed: defaultReembedSettings()}
	h.reembed.callTimeout = 10 * time.Millisecond
	h.reembed.maxRetries = 0

	ctx, cancel := context.WithTimeout(context.Background(), dispatchWait)
	defer cancel()

	if _, err := h.reembedCall(ctx, newReembedState(), "one"); !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Errorf("Wrong match. expect the call to time out by itself, got: %v", err)
	}
}

func Test_reembedRun_successDropsTheFailureCount(t *testing.T) {
	h, mockDB, _ := newReembedHandler(t)
	state := newReembedState()
	state.countFailure(reembedChunkID1, time.Now())

	expectPass(mockDB, pendingChunks()[:1])
	mockDB.EXPECT().ChunkSetEmbedding(gomock.Any(), reembedChunkID1, fakeModel, gomock.Any()).Return(nil)

	if _, err := h.reembedRun(context.Background(), state); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if len(state.failures) != 0 {
		t.Errorf("Wrong match. expect the count to be dropped, got: %d", len(state.failures))
	}
}
