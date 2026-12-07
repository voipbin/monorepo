package streaminghandler

import (
	"testing"
	"time"

	"github.com/gorilla/websocket"
	gomock "go.uber.org/mock/gomock"
)

// feedLoudAudio feeds voiced frames to the stall detector of the session until stop is closed. It
// stands for a sound that is not a speech (a tone, music, a noise).
func feedLoudAudio(sess *sttSession, stop <-chan struct{}) {
	loud := pcmFrame(8000)
	for {
		select {
		case <-stop:
			return
		default:
		}
		sess.det.observeAudio(time.Now(), loud)
		time.Sleep(10 * time.Millisecond)
	}
}

// sendProgress sends a progress message every interval until the connection ends or the count is reached (0: no limit).
func sendProgress(conn *websocket.Conn, interval time.Duration, count int) {
	for i := 0; count == 0 || i < count; i++ {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"progress","text":""}`)); err != nil {
			return
		}
		time.Sleep(interval)
	}
}

// A sidecar that keeps answering with progress while the audio is a sound that no text follows is
// healthy: the stream is not replaced (VOIP-1762, tones before the speech).
func Test_superviseSTT_moonshineProgressKeepsNonSpeechStream(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	shortenMoonshineTimeouts(t)

	fake := newFakeSidecar(t, func(conn *websocket.Conn) {
		sendReady(conn)
		go drain(conn)
		sendProgress(conn, 20*time.Millisecond, 0)
	})
	h, sess, _ := newMoonshineSession(t, mc, fake.endpoint(), "en-US")

	other := &fakeProvider{name: STTProviderGCP, onStart: idleStream}
	handlers := []sttHandler{{provider: STTProviderMoonshine, run: h.moonshineRun}, other.handler()}

	done := runSupervisor(h, sess, handlers)

	stop := make(chan struct{})
	go feedLoudAudio(sess, stop)
	defer close(stop)

	// several times the stall timeout (60 ms)
	time.Sleep(600 * time.Millisecond)
	if other.startCount() != 0 {
		t.Errorf("Wrong match. expect: no replacement, got starts: %d", other.startCount())
	}
	if fake.streams.Load() != 1 {
		t.Errorf("Wrong match. expect: one stream, got: %d", fake.streams.Load())
	}

	endTestSession(sess)
	waitDone(t, done)
}

// A sidecar that stops sending progress while the audio goes on (stuck in the model) is replaced.
func Test_superviseSTT_moonshineProgressStopsIsReplaced(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	shortenMoonshineTimeouts(t)

	fake := newFakeSidecar(t, func(conn *websocket.Conn) {
		sendReady(conn)
		go drain(conn)
		sendProgress(conn, 20*time.Millisecond, 5)
		time.Sleep(5 * time.Second)
	})
	h, sess, _ := newMoonshineSession(t, mc, fake.endpoint(), "en-US")

	other := &fakeProvider{name: STTProviderGCP, onStart: idleStream}
	handlers := []sttHandler{{provider: STTProviderMoonshine, run: h.moonshineRun}, other.handler()}

	done := runSupervisor(h, sess, handlers)

	stop := make(chan struct{})
	go feedLoudAudio(sess, stop)
	defer close(stop)

	waitFor(t, "the stuck local stream was replaced", func() bool { return other.startCount() == 1 })

	endTestSession(sess)
	waitDone(t, done)
}

// A message of a type that the handler does not know is ignored (a newer sidecar).
func Test_superviseSTT_moonshineUnknownMessageTypeIsIgnored(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	shortenMoonshineTimeouts(t)

	fake := newFakeSidecar(t, func(conn *websocket.Conn) {
		sendReady(conn)
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"something_new","text":"x"}`))
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"interim","text":"hola"}`))
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"final","text":"hola"}`))
		drain(conn)
	})
	h, sess, rec := newMoonshineSession(t, mc, fake.endpoint(), "es-ES")

	other := &fakeProvider{name: STTProviderGCP, onStart: idleStream}
	handlers := []sttHandler{{provider: STTProviderMoonshine, run: h.moonshineRun}, other.handler()}

	done := runSupervisor(h, sess, handlers)
	waitFor(t, "the text arrived", func() bool { return len(rec.get()) == 1 })

	if other.startCount() != 0 {
		t.Errorf("Wrong match. expect: no replacement, got starts: %d", other.startCount())
	}

	endTestSession(sess)
	waitDone(t, done)
}

// A provider that never reports a progress (GCP, AWS) is stalled by the voiced audio as before,
// whatever a moonshine stream did before on the same session.
func Test_superviseSTT_providerWithoutProgressStallsOnVoicedAudio(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	h, sess, _ := newMoonshineSession(t, mc, "", "en-US")

	first := &fakeProvider{name: STTProviderGCP, onStart: idleStream}
	second := &fakeProvider{name: STTProviderAWS, onStart: idleStream}
	handlers := []sttHandler{first.handler(), second.handler()}

	done := runSupervisor(h, sess, handlers)

	stop := make(chan struct{})
	go feedLoudAudio(sess, stop)
	defer close(stop)

	waitFor(t, "the voiced audio stalled the stream", func() bool { return second.startCount() == 1 })

	endTestSession(sess)
	waitDone(t, done)
}
