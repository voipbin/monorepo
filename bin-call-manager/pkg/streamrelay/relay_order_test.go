package streamrelay

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type relayHarness struct {
	ast    *fakeAsterisk
	cust   *fakeCustomer
	relay  *Relay
	cancel context.CancelFunc
	done   chan struct{}
}

func startRelayHarness(t *testing.T, cfg Config) *relayHarness {
	t.Helper()
	h := &relayHarness{ast: newFakeAsterisk(t), cust: newFakeCustomer(t), done: make(chan struct{})}
	h.relay = New(h.ast.conn, h.cust.conn, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	t.Cleanup(cancel)

	go func() {
		h.relay.Run(ctx)
		close(h.done)
	}()

	var start StartMessage
	readJSONTimeout(t, h.cust.relaySide, 2*time.Second, &start)
	if start.Event != EventStart {
		t.Fatalf("expected start first, got %+v", start)
	}
	return h
}

func (h *relayHarness) sendJSON(t *testing.T, v interface{}) {
	t.Helper()
	data, _ := json.Marshal(v)
	if err := h.cust.relaySide.WriteMessage(websocket.TextMessage, data); err != nil {
		t.Fatalf("could not send: %v", err)
	}
}

func (h *relayHarness) sendAudio(t *testing.T, frames int) {
	t.Helper()
	for frames > 0 { // a message above 64 KiB is closed by the relay
		n := frames
		if n > 100 {
			n = 100
		}
		frames -= n
		pcm := make([]byte, n*FrameBytes)
		h.sendJSON(t, MediaMessage{Event: EventMedia, Payload: base64.StdEncoding.EncodeToString(pcm)})
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func baseCfg() Config {
	return Config{StreamID: "s", ReferenceType: ReferenceTypeCall, ReferenceID: "c", MediaMode: MediaModeJSON, DirectionListen: DirectionIn, DirectionSpeak: DirectionOut}
}

// Test_Relay_MarkIsWrittenAfterQueuedAudio checks that MARK_MEDIA reaches Asterisk only
// after every frame sent before the mark (the mark is queued behind the audio).
func Test_Relay_MarkIsWrittenAfterQueuedAudio(t *testing.T) {
	h := startRelayHarness(t, baseCfg())

	h.sendAudio(t, 10)
	h.sendJSON(t, MarkMessage{Event: EventMark, Name: "end-of-prompt"})

	waitFor(t, "MARK_MEDIA", func() bool {
		for _, e := range h.ast.eventLog() {
			if strings.HasPrefix(e, "TXT:"+astCmdMarkMedia) {
				return true
			}
		}
		return false
	})

	events := h.ast.eventLog()
	if len(events) != 11 || events[10] != "TXT:"+astCmdMarkMedia+" m1" {
		t.Fatalf("expected 10 frames then MARK_MEDIA m1, got %v", events)
	}
	for _, e := range events[:10] {
		if e != "BIN" {
			t.Fatalf("a non-frame event before the mark: %v", events)
		}
	}

	h.ast.sendText(t, astEvtMarkProcessed+" m1")
	var answer MarkMessage
	readJSONTimeout(t, h.cust.relaySide, 2*time.Second, &answer)
	if answer.Name != "end-of-prompt" {
		t.Fatalf("unexpected answer %+v", answer)
	}

	// a repeated event for the same id is not answered twice.
	h.ast.sendText(t, astEvtMarkProcessed+" m1")
	_ = h.cust.relaySide.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if _, _, err := h.cust.relaySide.ReadMessage(); err == nil {
		t.Fatal("a duplicate mark event was answered twice")
	}
}

// Test_Relay_ClearDiscardsQueuedAudioAndAnswersMarks checks that no frame sent before a
// clear is written after FLUSH_MEDIA, and that pending marks are answered by the clear.
func Test_Relay_ClearDiscardsQueuedAudioAndAnswersMarks(t *testing.T) {
	h := startRelayHarness(t, baseCfg())

	h.sendAudio(t, 200) // 4 seconds of audio, far more than the 100 ms lead
	h.sendJSON(t, MarkMessage{Event: EventMark, Name: "m-a"})
	waitFor(t, "first frames", func() bool { return h.ast.binaryCount() >= 3 })

	h.sendJSON(t, ClearMessage{Event: EventClear})

	var answer MarkMessage
	readJSONTimeout(t, h.cust.relaySide, 2*time.Second, &answer)
	if answer.Event != EventMark || answer.Name != "m-a" {
		t.Fatalf("expected the pending mark to be answered by clear, got %+v", answer)
	}

	waitFor(t, "FLUSH_MEDIA", func() bool {
		for _, e := range h.ast.eventLog() {
			if e == "TXT:"+astCmdFlushMedia {
				return true
			}
		}
		return false
	})
	time.Sleep(150 * time.Millisecond)

	events := h.ast.eventLog()
	flushAt := -1
	for i, e := range events {
		if e == "TXT:"+astCmdFlushMedia {
			flushAt = i
		}
	}
	if flushAt < 0 {
		t.Fatalf("no FLUSH_MEDIA in %d events", len(events))
	}
	if flushAt != len(events)-1 {
		t.Fatalf("%d events were written after FLUSH_MEDIA: an old frame or mark survived the clear", len(events)-1-flushAt)
	}
	if flushAt >= 40 {
		t.Fatalf("too many frames (%d) were written before the clear: pacing is not holding the audio back", flushAt)
	}

	// audio sent after the clear is played.
	h.sendAudio(t, 2)
	waitFor(t, "audio after clear", func() bool { return len(h.ast.eventLog()) >= flushAt+3 })
}

func Test_Relay_PacingStartsWithALeadThenRealTime(t *testing.T) {
	h := startRelayHarness(t, baseCfg())

	start := time.Now()
	h.sendAudio(t, 30) // 600 ms
	waitFor(t, "lead frames", func() bool { return h.ast.binaryCount() >= 5 })
	if time.Since(start) > 50*time.Millisecond { // 5 frames at one per 20 ms would take 80 ms without the lead
		t.Fatalf("the first frames were not sent at once: %v", time.Since(start))
	}
	time.Sleep(100 * time.Millisecond)
	if n := h.ast.binaryCount(); n > 12 {
		t.Fatalf("the writer ran ahead of real time: %d frames after ~100 ms", n)
	}
	waitFor(t, "all frames", func() bool { return h.ast.binaryCount() == 30 })
	if elapsed := time.Since(start); elapsed < 400*time.Millisecond {
		t.Fatalf("30 frames were written in %v, faster than real time with a lead", elapsed)
	}
}

func Test_Relay_StopReasons(t *testing.T) {
	t.Run("asterisk closes first: stop ended", func(t *testing.T) {
		h := startRelayHarness(t, baseCfg())
		_ = h.ast.asteriskSide.Close()
		var stop StopMessage
		readJSONTimeout(t, h.cust.relaySide, 2*time.Second, &stop)
		if stop.Event != EventStop || stop.Reason != StopReasonEnded {
			t.Fatalf("unexpected stop %+v", stop)
		}
		select {
		case <-h.done:
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not return")
		}
	})

	t.Run("queue overflow: stop error", func(t *testing.T) {
		h := startRelayHarness(t, baseCfg())
		// each message stays below the 64 KiB read limit; 20 x 40 KiB is above the 480 KiB queue.
		// the relay closes the connection once the queue overflows, so a later send may fail.
		payload, _ := json.Marshal(MediaMessage{Event: EventMedia, Payload: base64.StdEncoding.EncodeToString(make([]byte, 128*FrameBytes))})
		for i := 0; i < 20; i++ {
			if err := h.cust.relaySide.WriteMessage(websocket.TextMessage, payload); err != nil {
				break
			}
		}
		var stop StopMessage
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			_ = h.cust.relaySide.SetReadDeadline(deadline)
			_, data, err := h.cust.relaySide.ReadMessage()
			if err != nil {
				break
			}
			if json.Unmarshal(data, &stop) == nil && stop.Event == EventStop {
				break
			}
		}
		if stop.Event != EventStop || stop.Reason != StopReasonError {
			t.Fatalf("unexpected stop %+v", stop)
		}
	})

	t.Run("customer closes first: Run returns", func(t *testing.T) {
		h := startRelayHarness(t, baseCfg())
		_ = h.cust.relaySide.Close()
		select {
		case <-h.done:
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not return after the customer closed")
		}
	})
}

func Test_Relay_SpeakNoneIgnoresAudioAndAnswersMarkAtOnce(t *testing.T) {
	cfg := baseCfg()
	cfg.DirectionSpeak = DirectionNone
	h := startRelayHarness(t, cfg)

	h.sendAudio(t, 5)
	h.sendJSON(t, MarkMessage{Event: EventMark, Name: "x"})
	var answer MarkMessage
	readJSONTimeout(t, h.cust.relaySide, 2*time.Second, &answer)
	if answer.Name != "x" {
		t.Fatalf("unexpected answer %+v", answer)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(h.ast.eventLog()); n != 0 {
		t.Fatalf("expected nothing written to asterisk with speak=none, got %v", h.ast.eventLog())
	}
}

func Test_Relay_NoGoroutineLeakAfterRun(t *testing.T) {
	before := runtime.NumGoroutine()
	h := startRelayHarness(t, baseCfg())
	h.cancel()
	select {
	case <-h.done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return")
	}
	h.ast.srv.CloseClientConnections()
	h.ast.srv.Close()
	h.cust.srv.CloseClientConnections()
	h.cust.srv.Close()
	_ = h.cust.relaySide.Close()
	_ = h.ast.asteriskSide.Close()

	waitFor(t, "goroutines to settle", func() bool { return runtime.NumGoroutine() <= before+2 })
}
