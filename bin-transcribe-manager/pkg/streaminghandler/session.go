package streaminghandler

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	"monorepo/bin-transcribe-manager/models/streaming"
)

// mediaFrameBuffer is how many media frames (20 ms each) wait for the provider stream. The buffer
// carries the audio over the short gap in which one provider stream is replaced by the next.
const mediaFrameBuffer = 50

// resumeMaxRounds is how many rounds of candidates are tried to replace a stalled stream. The pause
// between the rounds starts at stallConfig.resumeBackoff and doubles.
const resumeMaxRounds = 5

// promSTTStreamRunTotal counts the provider streams by provider, whether the stream replaced a
// stalled one, and how the run ended (ended, start_failed, stalled).
var promSTTStreamRunTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Namespace: "transcribe_manager",
		Name:      "stt_stream_run_total",
		Help:      "Total number of STT provider streams by provider, switch and result.",
	},
	[]string{"provider", "switch", "result"},
)

func init() {
	prometheus.MustRegister(promSTTStreamRunTotal)
}

// sttHandler is one provider that can run a stream of a streaming.
type sttHandler struct {
	provider STTProvider

	// run runs one provider stream until it ends. It returns an error only when the stream could
	// not be started. It returns after every goroutine that it started has finished, and it ends
	// when ctx is cancelled.
	run func(ctx context.Context, sess *sttSession) error
}

// sttSession is what the provider streams of one streaming share. The websocket of the streaming
// has exactly one reader (readMedia) for the whole life of the streaming; the provider streams get
// the audio from frames. The result processor is shared too, so the speech events, the offsets and
// the speaking state continue over a replacement of the provider stream.
type sttSession struct {
	st *streaming.Streaming

	frames      chan []byte   // closed when the media has ended
	mediaDone   chan struct{} // closed when the media has ended
	mediaClosed atomic.Bool

	rp  *resultProcessor
	det *stallDetector
}

// stallCfg returns the stall thresholds of the handler.
func (h *streamingHandler) stallCfg() stallConfig {
	if h.stall.timeout == 0 {
		return defaultStallConfig()
	}

	return h.stall
}

// newSTTSession creates the session of a streaming.
func (h *streamingHandler) newSTTSession(st *streaming.Streaming) *sttSession {
	det := newStallDetector(h.stallCfg())

	rp := newResultProcessor(st, h.notifyHandler, h.transcriptHandler)
	rp.det = det

	return &sttSession{
		st:        st,
		frames:    make(chan []byte, mediaFrameBuffer),
		mediaDone: make(chan struct{}),
		rp:        rp,
		det:       det,
	}
}

// isMediaClosed tells whether the media of the streaming has ended (call end, stop).
func (s *sttSession) isMediaClosed() bool {
	return s.mediaClosed.Load()
}

// readMedia is the only reader of the websocket to Asterisk. It runs until the connection ends. A
// frame that finds the buffer full is dropped, so a missing or slow consumer never blocks the
// reader (the reader must keep reading: it also answers the control frames of the connection).
func (s *sttSession) readMedia() {
	log := logrus.WithFields(logrus.Fields{
		"func":          "readMedia",
		"streaming_id":  s.st.ID,
		"transcribe_id": s.st.TranscribeID,
	})

	defer func() {
		s.mediaClosed.Store(true)
		close(s.frames)
		close(s.mediaDone)
	}()

	if s.st.ConnAst == nil {
		return
	}

	dropping := false
	for {
		msgType, data, err := s.st.ConnAst.ReadMessage()
		if err != nil {
			log.Infof("WebSocket connection has closed. err: %v", err)
			return
		}

		if msgType != websocket.BinaryMessage || len(data) == 0 {
			continue
		}

		s.det.observeAudio(time.Now(), data)

		select {
		case s.frames <- data:
			dropping = false
		default:
			// log once for a burst of dropped frames. The frames are dropped while no stream runs
			// too (a replacement in progress), so this is not a warning.
			if !dropping {
				dropping = true
				log.Info("The media frames are not taken. Dropping them.")
			}
		}
	}
}

// runStreamLoops runs the result loop and the media loop of one provider stream until ctx is done,
// and returns only after both have returned. The next stream shares the result processor with
// these loops, so none of them may still run when it starts.
func runStreamLoops(ctx context.Context, result func(), media func()) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		result()
	}()
	go func() {
		defer wg.Done()
		media()
	}()

	<-ctx.Done()
	wg.Wait()
}

// runOutcome is how a provider run ended.
type runOutcome int

const (
	runEnded       runOutcome = iota // the stream ended by itself or the media ended
	runStartFailed                   // the stream could not be started
	runStalled                       // the stream was stopped because it stalled
)

// runProvider runs one provider stream and watches it for a stall. It returns after the stream and
// all of its goroutines have finished. When the stream stalled, the kind of the evidence is returned.
func (h *streamingHandler) runProvider(sess *sttSession, hd sttHandler, isSwitch bool) (runOutcome, string, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "runProvider",
		"streaming_id":  sess.st.ID,
		"transcribe_id": sess.st.TranscribeID,
		"provider":      hd.provider,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	started := time.Now()
	sess.det.reset(started, isSwitch)

	log.Infof("Starting the STT stream. switch: %t", isSwitch)

	// the outcome is counted with the provider that ran, so that a fallback or a replacement
	// shows which vendor a streaming really used
	result := "ended"
	defer func() {
		promSTTStreamRunTotal.WithLabelValues(string(hd.provider), strconv.FormatBool(isSwitch), result).Inc()
	}()

	done := make(chan error, 1)
	go func() { done <- hd.run(ctx, sess) }()

	ticker := time.NewTicker(h.stallCfg().checkInterval)
	defer ticker.Stop()

	for {
		select {
		case err := <-done:
			if err != nil {
				result = "start_failed"
				return runStartFailed, "", err
			}
			return runEnded, "", nil

		case <-ticker.C:
			now := time.Now()
			stalled, kind, age := sess.det.stalled(now)
			if !stalled || sess.isMediaClosed() {
				continue
			}

			log.Warnf("The STT stream has stalled. No final text for the speech evidence. evidence: %s, evidence_age: %s, stream_age: %s",
				kind, age.Round(time.Millisecond), now.Sub(started).Round(time.Millisecond))
			cancel()
			<-done

			result = "stalled"
			return runStalled, kind, nil
		}
	}
}

// superviseSTT runs the handlers for a streaming.
//
// At the start the handlers are tried in order until one starts. When the stream of a handler
// stalls, the stream is replaced inside the same streaming: the next handler in the order (wrapping
// around) is started, and when it can not be started (no credential, no support of the language),
// the stalled handler is started again. The streaming record, the external media and the websocket
// stay as they are, and no streaming_stopped event is published. When no stream can be started in
// resumeMaxRounds rounds the streaming is kept without a stream and one warning is logged.
//
// A stream that ends by itself (the service ended it, the media ended) is not recovered here.
func (h *streamingHandler) superviseSTT(sess *sttSession, handlers []sttHandler) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "superviseSTT",
		"streaming_id":  sess.st.ID,
		"transcribe_id": sess.st.TranscribeID,
	})

	queue := make([]int, 0, len(handlers))
	for i := range handlers {
		queue = append(queue, i)
	}

	resuming := false // false: the first stream of the streaming has not started yet
	rounds := 0
	backoff := h.stallCfg().resumeBackoff
	stalledIdx := -1

	for {
		// once the first stream has run, a media that has ended ends the supervision too; before
		// that the first start is made as it always was
		if resuming && sess.isMediaClosed() {
			return
		}

		if len(queue) == 0 {
			if !resuming {
				log.Warn("No handler executed successfully")
				return
			}

			rounds++
			if rounds >= resumeMaxRounds {
				log.Warnf("Could not resume the STT stream. The streaming is kept without a stream. tried_rounds: %d", rounds)
				return
			}

			select {
			case <-time.After(backoff):
			case <-sess.mediaDone:
				return
			}
			backoff *= 2
			queue = resumeCandidates(stalledIdx, len(handlers))
			continue
		}

		idx := queue[0]
		queue = queue[1:]

		outcome, kind, err := h.runProvider(sess, handlers[idx], resuming)
		switch outcome {
		case runEnded:
			if resuming && !sess.isMediaClosed() {
				log.Infof("The replacement STT stream has ended. The streaming is kept without a stream. provider: %s", handlers[idx].provider)
			}
			return

		case runStartFailed:
			log.Errorf("Handler execution failed: %v", err)
			continue

		case runStalled:
			if sess.isMediaClosed() {
				return
			}

			sess.det.noteRecovery(kind)

			// a speech that was open on the old stream is closed, so the events stay in pairs
			sess.rp.closeSpeech(context.Background())

			resuming = true
			rounds = 0
			backoff = h.stallCfg().resumeBackoff
			stalledIdx = idx
			queue = resumeCandidates(idx, len(handlers))
			log.Warnf("Replacing the stalled STT stream. from: %s, candidates: %d", handlers[idx].provider, len(queue))
		}
	}
}

// resumeCandidates returns the handlers to try after the stream of handler idx stalled: the next
// handler (wrapping around) first, the stalled handler as the last choice.
func resumeCandidates(idx int, n int) []int {
	if n <= 1 {
		return []int{idx}
	}

	return []int{(idx + 1) % n, idx}
}
