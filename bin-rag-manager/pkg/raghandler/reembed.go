package raghandler

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	dbchunk "monorepo/bin-rag-manager/models/chunk"
	"monorepo/bin-rag-manager/pkg/embedder"
)

// reembedProbeText is embedded after a chunk failed, to tell a problem of that chunk from a
// problem of the provider or its configuration.
const reembedProbeText = "ping"

// reembedSettings holds the limits of the re-embed worker.
type reembedSettings struct {
	concurrency int
	batchSize   int

	interval   time.Duration // between passes
	backoffMin time.Duration // after a pass that failed
	backoffMax time.Duration

	callTimeout time.Duration
	retryDelay  time.Duration // first delay between two calls, doubled for each retry
	maxRetries  int

	maxFailures     int           // counted passes before a chunk is marked failed
	transientWindow time.Duration // additional age of the first failure for errors that may pass

	now func() time.Time
}

func defaultReembedSettings() reembedSettings {
	return reembedSettings{
		concurrency: 5,
		batchSize:   100,

		interval:   30 * time.Second,
		backoffMin: 10 * time.Second,
		backoffMax: 5 * time.Minute,

		callTimeout: 30 * time.Second,
		retryDelay:  time.Second,
		maxRetries:  5,

		maxFailures:     5,
		transientWindow: time.Hour,

		now: time.Now,
	}
}

type reembedFailure struct {
	count int
	first time.Time
}

// reembedState is what the worker remembers. The goroutines of a pass share it.
type reembedState struct {
	mu            sync.Mutex
	failures      map[uuid.UUID]*reembedFailure
	cooldownUntil time.Time
}

func newReembedState() *reembedState {
	return &reembedState{failures: map[uuid.UUID]*reembedFailure{}}
}

// reembedPass holds the progress of one pass.
type reembedPass struct {
	mu       sync.Mutex
	embedded int
	failed   int
	err      error
	cancel   context.CancelFunc
}

// abort ends the pass with its first error.
func (p *reembedPass) abort(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.err == nil {
		p.err = err
		p.cancel()
	}
}

func (p *reembedPass) add(embedded, failed int) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.embedded += embedded
	p.failed += failed
}

func (p *reembedPass) result() (embedded int, failed int, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.embedded, p.failed, p.err
}

// RunReembedWorker embeds every live chunk that does not have a vector of the current model,
// until ctx ends. It runs a pass at once and then periodically.
func (h *ragHandler) RunReembedWorker(ctx context.Context) {
	log := logrus.WithField("func", "RunReembedWorker")

	state := newReembedState()
	backoff := time.Duration(0)
	delay := time.Duration(0)

	for {
		if !sleepContext(ctx, delay) {
			log.Infof("Re-embed worker stopped")
			return
		}

		embedded, err := h.reembedRun(ctx, state)
		if ctx.Err() != nil {
			continue
		}
		backoff, delay = h.reembed.schedule(backoff, embedded, err)
		if err == nil {
			continue
		}
		log.Warnf("Re-embedding pass failed. embedded: %d, retry_in: %s, err: %s", embedded, delay, embedder.Describe(err))
	}
}

// schedule returns the backoff to remember and the wait before the next pass. The backoff
// grows with each failed pass and starts over after a pass that embedded something.
func (s reembedSettings) schedule(backoff time.Duration, embedded int, err error) (time.Duration, time.Duration) {
	if err == nil {
		return 0, s.interval
	}

	if embedded > 0 {
		backoff = 0
	}
	backoff = nextBackoff(backoff, s.backoffMin, s.backoffMax)

	return backoff, backoff
}

func nextBackoff(current, minimum, maximum time.Duration) time.Duration {
	if current <= 0 {
		return minimum
	}

	return min(current*2, maximum)
}

// sleepContext waits for d and reports false when ctx ended.
func sleepContext(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if d <= 0 {
		return true
	}

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// reembedRun runs one pass if this replica gets the worker lock. It returns the number of chunks
// embedded and the error that ended the pass early.
func (h *ragHandler) reembedRun(ctx context.Context, state *reembedState) (int, error) {
	log := logrus.WithField("func", "reembedRun")

	release, ok, err := h.dbHandler.EmbeddingWorkerLock(ctx)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, nil
	}
	defer release()

	model := h.embedder.Model()

	// marking does not depend on the provider, so it happens before any embedding
	if err := h.dbHandler.RagEmbeddingClearOtherMarks(ctx, model); err != nil {
		return 0, err
	}
	if err := h.dbHandler.RagEmbeddingMarkReady(ctx, model); err != nil {
		return 0, err
	}

	pending, err := h.dbHandler.ChunkCountPendingEmbedding(ctx, model)
	if err != nil {
		return 0, err
	}
	if pending == 0 {
		return 0, nil
	}
	log.Infof("Re-embedding chunks. model: %s, pending: %d", model, pending)

	passCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	pass := &reembedPass{cancel: cancel}

	afterRagID, afterID := uuid.Nil, uuid.Nil
	for passCtx.Err() == nil {
		chunks, errGets := h.dbHandler.ChunkGetsPendingEmbedding(passCtx, model, afterRagID, afterID, h.reembed.batchSize)
		if errGets != nil {
			pass.abort(errGets)
			break
		}
		if len(chunks) == 0 {
			break
		}
		last := chunks[len(chunks)-1]
		afterRagID, afterID = last.RagID, last.ID

		h.reembedBatch(passCtx, state, pass, model, chunks)

		// the batch may have completed a rag even if the pass was ended
		if errMark := h.dbHandler.RagEmbeddingMarkReady(ctx, model); errMark != nil {
			pass.abort(errMark)
		}
		if embedded, failed, errPass := pass.result(); errPass == nil {
			log.Infof("Re-embedding in progress. embedded: %d, failed: %d, pending_at_start: %d", embedded, failed, pending)
		}
	}

	embedded, failed, errPass := pass.result()
	if errPass != nil {
		return embedded, errPass
	}
	if ctx.Err() != nil {
		return embedded, ctx.Err()
	}

	remaining, err := h.dbHandler.ChunkCountPendingEmbedding(ctx, model)
	if err != nil {
		return embedded, err
	}
	log.Infof("Re-embedding pass finished. embedded: %d, failed: %d, pending: %d", embedded, failed, remaining)

	return embedded, nil
}

// reembedBatch handles the chunks with limited concurrency and waits for them.
func (h *ragHandler) reembedBatch(ctx context.Context, state *reembedState, pass *reembedPass, model string, chunks []*dbchunk.Chunk) {
	sem := make(chan struct{}, h.reembed.concurrency)
	wg := sync.WaitGroup{}

	for _, c := range chunks {
		sem <- struct{}{}
		if ctx.Err() != nil {
			break
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()

			h.reembedChunk(ctx, state, pass, model, c)
		}()
	}

	wg.Wait()
}

// reembedChunk embeds one chunk and stores the result.
func (h *ragHandler) reembedChunk(ctx context.Context, state *reembedState, pass *reembedPass, model string, c *dbchunk.Chunk) {
	log := logrus.WithFields(logrus.Fields{
		"func":     "reembedChunk",
		"chunk_id": c.ID,
		"rag_id":   c.RagID,
	})

	vector, err := h.reembedCall(ctx, state, c.Text)
	if ctx.Err() != nil {
		// the pass or the worker is ending: not a failure of the chunk
		return
	}
	if err == nil {
		if errSet := h.dbHandler.ChunkSetEmbedding(ctx, c.ID, model, vector); errSet != nil {
			pass.abort(errSet)
			return
		}
		state.forget(c.ID)
		pass.add(1, 0)
		promReembedChunkTotal.WithLabelValues(reembedResultEmbedded).Inc()
		return
	}

	if _, errProbe := h.reembedCall(ctx, state, reembedProbeText); errProbe != nil {
		if ctx.Err() == nil {
			pass.abort(fmt.Errorf("could not embed the probe text: %w", errProbe))
		}
		return
	}
	if embedder.IsRateLimited(err) {
		return
	}

	count, age := state.countFailure(c.ID, h.reembed.now())
	log.Debugf("Could not embed the chunk. count: %d, err: %s", count, embedder.Describe(err))
	if count < h.reembed.maxFailures || (!embedder.IsRequestError(err) && age < h.reembed.transientWindow) {
		return
	}

	if errSet := h.dbHandler.ChunkSetEmbeddingFailed(ctx, c.ID, model); errSet != nil {
		pass.abort(errSet)
		return
	}
	state.forget(c.ID)
	pass.add(0, 1)
	promReembedChunkTotal.WithLabelValues(reembedResultFailed).Inc()
	log.Errorf("Gave up embedding the chunk. It is left out of search results. model: %s, err: %s", model, embedder.Describe(err))
}

// reembedCall embeds one text as a document, retrying errors that may pass.
func (h *ragHandler) reembedCall(ctx context.Context, state *reembedState, text string) ([]float32, error) {
	delay := h.reembed.retryDelay

	for attempt := 0; ; attempt++ {
		if !state.waitCooldown(ctx) {
			return nil, ctx.Err()
		}

		callCtx, cancel := context.WithTimeout(ctx, h.reembed.callTimeout)
		vectors, err := h.embedder.EmbedTexts(callCtx, []string{text})
		cancel()

		if err == nil {
			if len(vectors) != 1 {
				return nil, fmt.Errorf("%w: expected 1 vector, got %d", embedder.ErrUnusableResponse, len(vectors))
			}
			return vectors[0], nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if embedder.IsRateLimited(err) {
			state.setCooldown(delay)
		}
		if attempt >= h.reembed.maxRetries || !embedder.IsRetryable(err) {
			return nil, err
		}
		if !sleepContext(ctx, delay) {
			return nil, ctx.Err()
		}
		delay *= 2
	}
}

// setCooldown holds back every call of the worker for d.
func (s *reembedState) setCooldown(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if until := time.Now().Add(d); until.After(s.cooldownUntil) {
		s.cooldownUntil = until
	}
}

// waitCooldown waits until the cool down is over and reports false when ctx ended.
func (s *reembedState) waitCooldown(ctx context.Context) bool {
	for {
		s.mu.Lock()
		wait := time.Until(s.cooldownUntil)
		s.mu.Unlock()

		if wait <= 0 {
			return ctx.Err() == nil
		}
		if !sleepContext(ctx, wait) {
			return false
		}
	}
}

// countFailure counts a failed pass of the chunk and returns the count and the age of the first one.
func (s *reembedState) countFailure(id uuid.UUID, now time.Time) (int, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()

	f, ok := s.failures[id]
	if !ok {
		f = &reembedFailure{first: now}
		s.failures[id] = f
	}
	f.count++

	return f.count, now.Sub(f.first)
}

func (s *reembedState) forget(id uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.failures, id)
}
