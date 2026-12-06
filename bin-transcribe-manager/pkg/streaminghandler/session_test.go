package streaminghandler

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/notifyhandler"

	"monorepo/bin-transcribe-manager/models/streaming"
	"monorepo/bin-transcribe-manager/models/transcript"
	"monorepo/bin-transcribe-manager/pkg/transcripthandler"
)

// fastStallConfig is a stall detection that works in milliseconds.
func fastStallConfig() stallConfig {
	return stallConfig{
		timeout:           60 * time.Millisecond,
		interimQuiet:      120 * time.Millisecond,
		minSwitchInterval: 150 * time.Millisecond,
		voicedMin:         100 * time.Millisecond,
		voicedGap:         100 * time.Millisecond,
		rmsThreshold:      400,
		checkInterval:     10 * time.Millisecond,
		resumeBackoff:     5 * time.Millisecond,
	}
}

// fakeProvider counts the starts of its streams and lets the test script every stream.
type fakeProvider struct {
	name STTProvider

	mu     sync.Mutex
	starts int

	// onStart runs the stream number n (1 based). It returns the error of the start, or runs the
	// stream until ctx is cancelled and returns nil.
	onStart func(ctx context.Context, sess *sttSession, n int) error
}

func (f *fakeProvider) handler() sttHandler {
	return sttHandler{
		provider: f.name,
		run: func(ctx context.Context, sess *sttSession) error {
			f.mu.Lock()
			f.starts++
			n := f.starts
			f.mu.Unlock()

			return f.onStart(ctx, sess, n)
		},
	}
}

func (f *fakeProvider) startCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.starts
}

// waitEnd blocks until the stream is cancelled or the media ends, as a real stream does.
func waitEnd(ctx context.Context, sess *sttSession) {
	select {
	case <-ctx.Done():
	case <-sess.mediaDone:
	}
}

// speakWithoutFinal is a stream that hears a speech and never answers with a text.
func speakWithoutFinal(ctx context.Context, sess *sttSession, n int) error {
	sess.rp.process(ctx, sttResult{isFinal: false, message: "x"})
	waitEnd(ctx, sess)

	return nil
}

// idleStream is a stream that hears nothing and runs until it is cancelled.
func idleStream(ctx context.Context, sess *sttSession, n int) error {
	waitEnd(ctx, sess)

	return nil
}

// newSupervisedSession returns a handler with the fast thresholds, and a session whose media is a
// loopback websocket that stays open until the test closes it.
func newSupervisedSession(t *testing.T, notify notifyhandler.NotifyHandler, th transcripthandler.TranscriptHandler) (*streamingHandler, *sttSession) {
	t.Helper()

	h := &streamingHandler{notifyHandler: notify, transcriptHandler: th, stall: fastStallConfig()}

	st := newFakeSTTStreaming("es-ES", transcript.DirectionIn)
	st.ConnAst = connectTestMedia(t, func(conn net.Conn) { serverWaitClosed(conn) })

	sess := h.newSTTSession(st)
	go sess.readMedia()

	return h, sess
}

// closeMedia closes the connection to Asterisk and waits until the media reader has ended, so the
// reader does not log after the test (a later test may replace the logger).
func closeMedia(t *testing.T, sess *sttSession) {
	t.Helper()

	_ = sess.st.ConnAst.Close()
	select {
	case <-sess.mediaDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. the media reader did not end")
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("Wrong match. timed out waiting for: %s", what)
}

// runSupervisor runs superviseSTT in the background and returns a channel closed when it returns.
func runSupervisor(h *streamingHandler, sess *sttSession, handlers []sttHandler) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.superviseSTT(sess, handlers)
	}()

	return done
}

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. the supervisor did not return")
	}
}

func Test_superviseSTT_stallSwitchesToTheNextProvider(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockTranscript := transcripthandler.NewMockTranscriptHandler(mc)
	h, sess := newSupervisedSession(t, mockNotify, mockTranscript)
	st := sess.st

	var offsets []int64
	var muOffsets sync.Mutex
	mockTranscript.EXPECT().Create(gomock.Any(), st.CustomerID, st.TranscribeID, transcript.DirectionIn, "hola", gomock.Any()).DoAndReturn(
		func(_ context.Context, _, _ any, _ transcript.Direction, _ string, offsetMs int64) (*transcript.Transcript, error) {
			muOffsets.Lock()
			defer muOffsets.Unlock()
			offsets = append(offsets, offsetMs)
			return &transcript.Transcript{}, nil
		}).Times(2)

	// the first stream hears a speech and never finishes it: speech_started, speech_interim, and
	// then the replacement closes the speech with a speech_ended. The second stream answers.
	// No other event (no streaming_stopped, which would end an interpretation) is expected.
	var ended atomic.Bool
	gomock.InOrder(
		mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), st.CustomerID, streaming.EventTypeSpeechStarted, gomock.Any()),
		mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), st.CustomerID, streaming.EventTypeSpeechInterim, gomock.Any()),
		mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), st.CustomerID, streaming.EventTypeSpeechEnded, gomock.Any()).Do(
			func(context.Context, any, any, any) { ended.Store(true) }),
	)

	first := &fakeProvider{name: STTProviderGCP, onStart: func(ctx context.Context, sess *sttSession, n int) error {
		sess.rp.process(ctx, sttResult{isFinal: true, message: "hola"}) // a healthy turn first
		return speakWithoutFinal(ctx, sess, n)
	}}
	var endedBeforeSecond atomic.Bool
	second := &fakeProvider{name: STTProviderAWS, onStart: func(ctx context.Context, sess *sttSession, n int) error {
		// the open speech of the old stream is closed before the new stream starts, and by the
		// replacement itself (this stream sends no result that could close it)
		endedBeforeSecond.Store(ended.Load())
		sess.rp.process(ctx, sttResult{isFinal: true, message: "hola"})
		waitEnd(ctx, sess)
		return nil
	}}

	hook := logrustest.NewGlobal()
	defer hook.Reset()

	done := runSupervisor(h, sess, []sttHandler{first.handler(), second.handler()})

	waitFor(t, "the second provider started and delivered its transcript", func() bool {
		muOffsets.Lock()
		defer muOffsets.Unlock()
		return second.startCount() == 1 && len(offsets) == 2
	})

	if first.startCount() != 1 {
		t.Errorf("Wrong match. expect the first provider started once, got: %d", first.startCount())
	}
	if !endedBeforeSecond.Load() {
		t.Errorf("Wrong match. expect: speech_ended published before the second stream starts")
	}

	// the offsets continue over the replacement
	muOffsets.Lock()
	if len(offsets) != 2 || offsets[1] < offsets[0] {
		t.Errorf("Wrong match. expect: offsets that do not go back, got: %v", offsets)
	}
	muOffsets.Unlock()

	// the stall and the replacement are logged as warnings
	warns := 0
	for _, e := range hook.AllEntries() {
		if e.Level <= logrus.WarnLevel {
			warns++
		}
	}
	if warns < 2 {
		t.Errorf("Wrong match. expect: warnings for the stall and the replacement, got: %d", warns)
	}

	// the media ends: the supervisor ends and nothing is started again
	closeMedia(t, sess)
	waitDone(t, done)
	if second.startCount() != 1 || first.startCount() != 1 {
		t.Errorf("Wrong match. expect: no more starts, got: %d and %d", first.startCount(), second.startCount())
	}
}

func Test_superviseSTT_noNextProviderReopensTheSame(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	h, sess := newSupervisedSession(t, mockNotify, nil)

	only := &fakeProvider{name: STTProviderGCP, onStart: speakWithoutFinal}

	done := runSupervisor(h, sess, []sttHandler{only.handler()})

	waitFor(t, "the stalled stream was reopened", func() bool { return only.startCount() >= 2 })

	closeMedia(t, sess)
	waitDone(t, done)
}

func Test_superviseSTT_nextProviderStartFailsReopensTheSame(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	h, sess := newSupervisedSession(t, mockNotify, nil)

	first := &fakeProvider{name: STTProviderGCP, onStart: func(ctx context.Context, sess *sttSession, n int) error {
		if n == 1 {
			return speakWithoutFinal(ctx, sess, n)
		}
		return idleStream(ctx, sess, n)
	}}
	second := &fakeProvider{name: STTProviderAWS, onStart: func(ctx context.Context, sess *sttSession, n int) error {
		return errors.New("the language is not supported")
	}}

	// the first start works with the first provider; the replacement fails with the second
	done := runSupervisor(h, sess, []sttHandler{first.handler(), second.handler()})

	waitFor(t, "the stalled provider was started again", func() bool { return first.startCount() == 2 })
	if second.startCount() != 1 {
		t.Errorf("Wrong match. expect the second provider tried once, got: %d", second.startCount())
	}

	closeMedia(t, sess)
	waitDone(t, done)
}

func Test_superviseSTT_resumeGivesUpWithOneWarning(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	h, sess := newSupervisedSession(t, mockNotify, nil)

	only := &fakeProvider{name: STTProviderGCP, onStart: func(ctx context.Context, sess *sttSession, n int) error {
		if n == 1 {
			return speakWithoutFinal(ctx, sess, n)
		}
		return errors.New("unavailable")
	}}

	hook := logrustest.NewGlobal()
	defer hook.Reset()

	done := runSupervisor(h, sess, []sttHandler{only.handler()})
	waitDone(t, done)

	// the first stream plus one start per round
	if only.startCount() != 1+resumeMaxRounds {
		t.Errorf("Wrong match. expect: %d starts, got: %d", 1+resumeMaxRounds, only.startCount())
	}

	gaveUp := 0
	for _, e := range hook.AllEntries() {
		if e.Level == logrus.WarnLevel && e.Message[:min(len(e.Message), 30)] == "Could not resume the STT strea" {
			gaveUp++
		}
	}
	if gaveUp != 1 {
		t.Errorf("Wrong match. expect: one give-up warning, got: %d", gaveUp)
	}

	// the streaming is kept: its media is still read and nothing closed it
	if sess.isMediaClosed() {
		t.Errorf("Wrong match. expect: the media of the streaming kept open")
	}
	closeMedia(t, sess)
}

func Test_superviseSTT_noSwitchWithoutStall(t *testing.T) {
	tests := []struct {
		name string

		onStart func(ctx context.Context, sess *sttSession, n int) error
	}{
		{
			name:    "a stream with no speech",
			onStart: idleStream,
		},
		{
			name: "a long speech whose interim results keep coming",
			onStart: func(ctx context.Context, sess *sttSession, n int) error {
				ticker := time.NewTicker(5 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return nil
					case <-sess.mediaDone:
						return nil
					case <-ticker.C:
						sess.rp.process(ctx, sttResult{isFinal: false, message: "x"})
					}
				}
			},
		},
		{
			name: "speeches that end with a text",
			onStart: func(ctx context.Context, sess *sttSession, n int) error {
				ticker := time.NewTicker(10 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return nil
					case <-sess.mediaDone:
						return nil
					case <-ticker.C:
						sess.rp.process(ctx, sttResult{isFinal: false, message: "x"})
						sess.rp.process(ctx, sttResult{isFinal: true, message: "y"})
					}
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
			mockTranscript := transcripthandler.NewMockTranscriptHandler(mc)
			mockTranscript.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&transcript.Transcript{}, nil).AnyTimes()
			h, sess := newSupervisedSession(t, mockNotify, mockTranscript)

			first := &fakeProvider{name: STTProviderGCP, onStart: tt.onStart}
			second := &fakeProvider{name: STTProviderAWS, onStart: idleStream}

			done := runSupervisor(h, sess, []sttHandler{first.handler(), second.handler()})

			// several times the stall timeout
			time.Sleep(500 * time.Millisecond)

			if first.startCount() != 1 || second.startCount() != 0 {
				t.Errorf("Wrong match. expect: no switch, got first: %d, second: %d", first.startCount(), second.startCount())
			}

			closeMedia(t, sess)
			waitDone(t, done)
		})
	}
}

func Test_superviseSTT_normalEndsAreNotSwitched(t *testing.T) {
	tests := []struct {
		name string

		onStart func(ctx context.Context, sess *sttSession, n int) error
		closeAt string // "media": the media ends while the stream runs; "": the stream ends itself
	}{
		{
			name:    "the media ends in the middle of a speech",
			onStart: speakWithoutFinal,
			closeAt: "media",
		},
		{
			name: "the stream ends by itself after a speech without text",
			onStart: func(ctx context.Context, sess *sttSession, n int) error {
				sess.rp.process(ctx, sttResult{isFinal: false, message: "x"})
				return nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
			h, sess := newSupervisedSession(t, mockNotify, nil)

			first := &fakeProvider{name: STTProviderGCP, onStart: tt.onStart}
			second := &fakeProvider{name: STTProviderAWS, onStart: idleStream}

			done := runSupervisor(h, sess, []sttHandler{first.handler(), second.handler()})

			if tt.closeAt == "media" {
				time.Sleep(20 * time.Millisecond)
				closeMedia(t, sess)
			}
			waitDone(t, done)

			if first.startCount() != 1 || second.startCount() != 0 {
				t.Errorf("Wrong match. expect: no switch, got first: %d, second: %d", first.startCount(), second.startCount())
			}

			closeMedia(t, sess)
		})
	}
}

func Test_superviseSTT_startFailureFallsThroughAtTheStart(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	h, sess := newSupervisedSession(t, nil, nil)

	var order atomic.Int32
	first := &fakeProvider{name: STTProviderGCP, onStart: func(ctx context.Context, sess *sttSession, n int) error {
		order.Store(1)
		return errors.New("no credential")
	}}
	second := &fakeProvider{name: STTProviderAWS, onStart: func(ctx context.Context, sess *sttSession, n int) error {
		if order.Load() != 1 {
			t.Errorf("Wrong match. expect: the first provider tried first")
		}
		waitEnd(ctx, sess)
		return nil
	}}

	done := runSupervisor(h, sess, []sttHandler{first.handler(), second.handler()})
	waitFor(t, "the second provider started", func() bool { return second.startCount() == 1 })

	closeMedia(t, sess)
	waitDone(t, done)
}

func Test_superviseSTT_noProviderStarts(t *testing.T) {
	h, sess := newSupervisedSession(t, nil, nil)

	only := &fakeProvider{name: STTProviderGCP, onStart: func(ctx context.Context, sess *sttSession, n int) error {
		return errors.New("no credential")
	}}

	done := runSupervisor(h, sess, []sttHandler{only.handler()})
	waitDone(t, done)

	if only.startCount() != 1 {
		t.Errorf("Wrong match. expect: 1 start at the beginning, got: %d", only.startCount())
	}
	closeMedia(t, sess)
}

// Test_superviseSTT_noLogFloodWhenEveryStreamStalls checks that a provider that never answers
// does not make the supervisor spin or log without bound: the replacements are at least the
// minimum interval apart.
func Test_superviseSTT_noLogFloodWhenEveryStreamStalls(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	h, sess := newSupervisedSession(t, mockNotify, nil)

	only := &fakeProvider{name: STTProviderGCP, onStart: speakWithoutFinal}

	hook := logrustest.NewGlobal()
	defer hook.Reset()

	done := runSupervisor(h, sess, []sttHandler{only.handler()})
	time.Sleep(1200 * time.Millisecond)

	closeMedia(t, sess)
	waitDone(t, done)

	// 1.2 s with a replacement every 100 ms or more
	if only.startCount() > 13 {
		t.Errorf("Wrong match. expect: at most 13 starts, got: %d", only.startCount())
	}
	if len(hook.AllEntries()) > 60 {
		t.Errorf("Wrong match. expect: a bounded log, got: %d entries", len(hook.AllEntries()))
	}
}

func Test_readMedia_dropsInsteadOfBlocking(t *testing.T) {
	h := &streamingHandler{}
	st := newFakeSTTStreaming("en-US", transcript.DirectionIn)

	total := mediaFrameBuffer * 3
	st.ConnAst = connectTestMedia(t, func(conn net.Conn) {
		for i := 0; i < total; i++ {
			serverWriteFrame(conn, websocket.BinaryMessage, make([]byte, 100))
		}
		serverWaitClosed(conn)
	})

	sess := h.newSTTSession(st)
	go sess.readMedia()

	// nobody consumes the frames: the reader still reads them all and keeps the buffer bounded
	waitFor(t, "the buffer is full", func() bool { return len(sess.frames) == mediaFrameBuffer })
	time.Sleep(50 * time.Millisecond)
	if len(sess.frames) != mediaFrameBuffer {
		t.Errorf("Wrong match. expect: %d frames buffered, got: %d", mediaFrameBuffer, len(sess.frames))
	}

	_ = st.ConnAst.Close()
	select {
	case <-sess.mediaDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. the media reader did not end")
	}
}

// Test_runProvider_noStallAfterTheMediaEnded checks that a stall that is found while the media has
// ended is not acted on: a call end must not be reported or recovered as a stall.
func Test_runProvider_noStallAfterTheMediaEnded(t *testing.T) {
	h := &streamingHandler{stall: fastStallConfig()}
	st := newFakeSTTStreaming("es-ES", transcript.DirectionIn)
	sess := h.newSTTSession(st)

	// a media that has ended
	sess.mediaClosed.Store(true)

	release := make(chan struct{})
	p := &fakeProvider{name: STTProviderGCP, onStart: func(ctx context.Context, sess *sttSession, n int) error {
		// the unresolved evidence is old (the start of a stream forgets the earlier one)
		sess.det.observeFinal(time.Now().Add(-time.Minute), false)

		select {
		case <-ctx.Done():
			t.Errorf("Wrong match. expect: the stream is not cancelled as a stall")
		case <-release:
		}
		return nil
	}}

	hook := logrustest.NewGlobal()
	defer hook.Reset()

	done := make(chan runOutcome, 1)
	go func() {
		out, _, _ := h.runProvider(sess, p.handler(), false)
		done <- out
	}()

	time.Sleep(150 * time.Millisecond) // many check intervals
	close(release)

	select {
	case out := <-done:
		if out != runEnded {
			t.Errorf("Wrong match. expect: runEnded, got: %v", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. runProvider did not return")
	}
	if countWarnings(hook, "has stalled") != 0 {
		t.Errorf("Wrong match. expect: no stall warning after the media ended")
	}
}

// Test_runStreamLoops_waitsForBothLoops checks that the next stream is only started after the
// result and media loops of the cancelled one have finished: they share the result processor.
func Test_runStreamLoops_waitsForBothLoops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	entered := make(chan struct{})
	release := make(chan struct{})

	done := make(chan struct{})
	go func() {
		defer close(done)
		runStreamLoops(ctx,
			func() {
				close(entered)
				<-release // a result loop that does not return at the cancel
			},
			func() { cancel() }, // a media loop that ends first
		)
	}()

	<-entered
	select {
	case <-done:
		t.Fatalf("Wrong match. expect: runStreamLoops waits for the result loop that is still running")
	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. runStreamLoops did not return after the loops ended")
	}
}

// Test_superviseSTT_nextStreamStartsAfterTheOldRunEnded checks that a replacement waits until the
// run of the stalled stream has returned, also when it needs time to end.
func Test_superviseSTT_nextStreamStartsAfterTheOldRunEnded(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	h, sess := newSupervisedSession(t, mockNotify, nil)

	var oldEnded atomic.Bool
	var startedAfterEnd atomic.Bool
	first := &fakeProvider{name: STTProviderGCP, onStart: func(ctx context.Context, sess *sttSession, n int) error {
		sess.rp.process(ctx, sttResult{isFinal: false, message: "x"})
		<-ctx.Done()
		time.Sleep(100 * time.Millisecond) // the stream needs time to end
		oldEnded.Store(true)
		return nil
	}}
	second := &fakeProvider{name: STTProviderAWS, onStart: func(ctx context.Context, sess *sttSession, n int) error {
		startedAfterEnd.Store(oldEnded.Load())
		waitEnd(ctx, sess)
		return nil
	}}

	done := runSupervisor(h, sess, []sttHandler{first.handler(), second.handler()})
	waitFor(t, "the second provider started", func() bool { return second.startCount() == 1 })

	if !startedAfterEnd.Load() {
		t.Errorf("Wrong match. expect: the second stream starts after the first run returned")
	}

	closeMedia(t, sess)
	waitDone(t, done)
}

// Test_superviseSTT_voicedAudioFromTheMedia checks the whole path of an evidence that is only in
// the audio: the media reader feeds the detector, the supervisor replaces the stream, and the
// recovery counts as futile (the interval doubles).
func Test_superviseSTT_voicedAudioFromTheMedia(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

	h := &streamingHandler{notifyHandler: mockNotify, stall: fastStallConfig()}
	h.stall.minSwitchInterval = time.Hour // one replacement only, however slow the test runs
	st := newFakeSTTStreaming("es-ES", transcript.DirectionIn)

	loud := make([]byte, 100) // 50 samples
	for i := 0; i < 50; i++ {
		loud[2*i] = 0xb8 // 3000, little endian
		loud[2*i+1] = 0x0b
	}
	st.ConnAst = connectTestMedia(t, func(conn net.Conn) {
		// voiced audio all the time, as a call has it: the start of a stream forgets the evidence
		// seen before, so the audio must go on until the stream has been replaced
		for i := 0; i < 600; i++ {
			serverWriteFrame(conn, websocket.BinaryMessage, loud)
			time.Sleep(5 * time.Millisecond)
		}
		serverWaitClosed(conn)
	})
	sess := h.newSTTSession(st)
	go sess.readMedia()

	hook := logrustest.NewGlobal()
	defer hook.Reset()

	first := &fakeProvider{name: STTProviderGCP, onStart: idleStream}
	second := &fakeProvider{name: STTProviderAWS, onStart: idleStream}

	done := runSupervisor(h, sess, []sttHandler{first.handler(), second.handler()})
	waitFor(t, "the stream was replaced after the voiced audio", func() bool { return second.startCount() == 1 })

	if countWarnings(hook, "evidence: voiced_audio") != 1 {
		t.Errorf("Wrong match. expect: one stall warning with the voiced audio evidence")
	}
	sess.det.mu.Lock()
	futile := sess.det.futile
	sess.det.mu.Unlock()
	if futile != 1 {
		t.Errorf("Wrong match. expect: the recovery counted as futile, got: %d", futile)
	}

	closeMedia(t, sess)
	waitDone(t, done)
}

func Test_resultProcessor_feedsTheDetector(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	mockTranscript := transcripthandler.NewMockTranscriptHandler(mc)
	mockTranscript.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&transcript.Transcript{}, nil).AnyTimes()

	h := &streamingHandler{notifyHandler: mockNotify, transcriptHandler: mockTranscript}
	sess := h.newSTTSession(newFakeSTTStreaming("es-ES", transcript.DirectionIn))
	later := time.Now().Add(time.Hour)
	ctx := context.Background()

	if stalled, _, _ := sess.det.stalled(later); stalled {
		t.Fatalf("Wrong match. expect: nothing pending at the start")
	}

	sess.rp.process(ctx, sttResult{isFinal: false, message: "x"})
	if stalled, kind, _ := sess.det.stalled(later); !stalled || kind != evidenceInterim {
		t.Errorf("Wrong match. expect: an interim result is a pending evidence, got: %v %s", stalled, kind)
	}

	sess.rp.process(ctx, sttResult{isFinal: true, message: "hola"})
	if stalled, _, _ := sess.det.stalled(later); stalled {
		t.Errorf("Wrong match. expect: a final with text resolves the evidence")
	}

	sess.rp.process(ctx, sttResult{isFinal: true, message: ""})
	if stalled, kind, _ := sess.det.stalled(later); !stalled || kind != evidenceEmptyFinal {
		t.Errorf("Wrong match. expect: a final without text is a pending evidence, got: %v %s", stalled, kind)
	}
}

// Test_superviseSTT_resumeRoundsAndBackoff checks that every stall starts new rounds of attempts
// and that the pause between the rounds doubles.
func Test_superviseSTT_resumeRoundsAndBackoff(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	h, sess := newSupervisedSession(t, mockNotify, nil)
	h.stall.resumeBackoff = 40 * time.Millisecond

	var mu sync.Mutex
	var at []time.Time
	only := &fakeProvider{name: STTProviderGCP}
	only.onStart = func(ctx context.Context, sess *sttSession, n int) error {
		mu.Lock()
		at = append(at, time.Now())
		mu.Unlock()

		switch n {
		case 1, 4:
			return speakWithoutFinal(ctx, sess, n) // stalls
		case 2, 3, 5, 6, 7:
			return errors.New("unavailable")
		}
		waitEnd(ctx, sess)
		return nil
	}

	done := runSupervisor(h, sess, []sttHandler{only.handler()})

	// 2 failed rounds, a stream that stalls, 3 failed rounds: 5 failed rounds in all would give up
	// if the rounds were not counted again after the stall
	waitFor(t, "the eighth stream started", func() bool { return only.startCount() == 8 })

	mu.Lock()
	gap1, gap2 := at[2].Sub(at[1]), at[3].Sub(at[2]) // starts 2 to 4: before the second stall
	mu.Unlock()
	if gap1 < 35*time.Millisecond || gap2 < 2*35*time.Millisecond {
		t.Errorf("Wrong match. expect: pauses of 40 ms and 80 ms, got: %v and %v", gap1, gap2)
	}

	closeMedia(t, sess)
	waitDone(t, done)
}

func Test_superviseSTT_replacementThatEndsIsLogged(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	h, sess := newSupervisedSession(t, mockNotify, nil)

	first := &fakeProvider{name: STTProviderGCP, onStart: speakWithoutFinal}
	second := &fakeProvider{name: STTProviderAWS, onStart: func(ctx context.Context, sess *sttSession, n int) error {
		return nil // the stream ends at once
	}}

	hook := logrustest.NewGlobal()
	defer hook.Reset()

	done := runSupervisor(h, sess, []sttHandler{first.handler(), second.handler()})
	waitDone(t, done)

	found := false
	for _, e := range hook.AllEntries() {
		if strings.Contains(e.Message, "kept without a stream") && e.Level == logrus.InfoLevel {
			found = true
		}
	}
	if !found {
		t.Errorf("Wrong match. expect: an info line that the streaming is kept without a stream")
	}

	closeMedia(t, sess)
}
