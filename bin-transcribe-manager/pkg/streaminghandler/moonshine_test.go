package streaminghandler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	"github.com/prometheus/client_golang/prometheus/testutil"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/notifyhandler"

	"monorepo/bin-transcribe-manager/models/transcribe"
	"monorepo/bin-transcribe-manager/models/transcript"
	"monorepo/bin-transcribe-manager/pkg/transcripthandler"
)

// fakeSidecar is a fake of the local STT sidecar.
type fakeSidecar struct {
	srv *httptest.Server

	// refuseStatus, when not 0, is the HTTP status that the stream endpoint answers instead of an upgrade.
	refuseStatus int

	// health is the body of /healthz.
	health string

	// script runs the server side of a stream after the upgrade.
	script func(conn *websocket.Conn)

	streams  atomic.Int32
	language atomic.Value
}

func newFakeSidecar(t *testing.T, script func(conn *websocket.Conn)) *fakeSidecar {
	t.Helper()

	f := &fakeSidecar{script: script, health: `{"status":"ok","languages":["en","es"],"free_slots":2}`}
	upgrader := websocket.Upgrader{}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(f.health))
	})
	mux.HandleFunc("/v1/stream", func(w http.ResponseWriter, r *http.Request) {
		f.streams.Add(1)
		f.language.Store(r.URL.Query().Get("language"))
		if f.refuseStatus != 0 {
			http.Error(w, "refused", f.refuseStatus)
			return
		}

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		f.script(conn)
	})

	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)

	return f
}

func (f *fakeSidecar) endpoint() string { return f.srv.URL }

// sendReady sends the ready message.
func sendReady(conn *websocket.Conn) {
	_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"ready"}`))
}

// drain reads and discards the client messages until the connection ends.
func drain(conn *websocket.Conn) {
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

// transcriptRecorder collects the texts of the transcripts that the result processor creates.
type transcriptRecorder struct {
	mu    sync.Mutex
	texts []string
}

func (r *transcriptRecorder) add(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.texts = append(r.texts, text)
}

func (r *transcriptRecorder) get() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]string(nil), r.texts...)
}

// newMoonshineSession returns a handler that uses the sidecar, and a session whose frames the test
// feeds itself (no media websocket).
func newMoonshineSession(t *testing.T, mc *gomock.Controller, endpoint string, language string) (*streamingHandler, *sttSession, *transcriptRecorder) {
	t.Helper()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

	rec := &transcriptRecorder{}
	mockTranscript := transcripthandler.NewMockTranscriptHandler(mc)
	mockTranscript.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _, _ any, _ transcript.Direction, text string, _ int64) (*transcript.Transcript, error) {
			rec.add(text)
			return &transcript.Transcript{}, nil
		}).AnyTimes()

	h := &streamingHandler{
		notifyHandler:     mockNotify,
		transcriptHandler: mockTranscript,
		stall:             fastStallConfig(),
		localSTTEndpoint:  endpoint,
	}

	st := newFakeSTTStreaming(language, transcript.DirectionIn)
	sess := h.newSTTSession(st)

	return h, sess, rec
}

// endTestSession ends the media of a session that has no media websocket, as readMedia does.
func endTestSession(sess *sttSession) {
	sess.mediaClosed.Store(true)
	close(sess.frames)
	close(sess.mediaDone)
}

func shortenMoonshineTimeouts(t *testing.T) {
	t.Helper()

	r, e := moonshineReadyTimeout, moonshineEndFlushTimeout
	moonshineReadyTimeout, moonshineEndFlushTimeout = 200*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { moonshineReadyTimeout, moonshineEndFlushTimeout = r, e })
}

func Test_moonshineRun_deliversInterimAndFinal(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	shortenMoonshineTimeouts(t)

	var gotFrame atomic.Bool
	fake := newFakeSidecar(t, func(conn *websocket.Conn) {
		sendReady(conn)
		// the first audio frame arrives unchanged
		msgType, data, err := conn.ReadMessage()
		if err == nil && msgType == websocket.BinaryMessage && len(data) == 320 {
			gotFrame.Store(true)
		}
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"interim","text":"hello wor"}`))
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"final","text":"hello world"}`))
		drain(conn)
	})

	h, sess, rec := newMoonshineSession(t, mc, fake.endpoint(), "en-US")

	done := make(chan error, 1)
	go func() { done <- h.moonshineRun(context.Background(), sess) }()

	sess.frames <- make([]byte, 320)

	waitFor(t, "the final text was delivered", func() bool { return len(rec.get()) == 1 })
	if got := rec.get(); got[0] != "hello world" {
		t.Errorf("Wrong match. expect: hello world, got: %v", got)
	}
	if !gotFrame.Load() {
		t.Errorf("Wrong match. expect: the 320 byte frame at the sidecar")
	}
	if l, _ := fake.language.Load().(string); l != "en" {
		t.Errorf("Wrong match. expect: language en, got: %s", l)
	}

	// the media ends: the sidecar is told, the stream ends with nil
	close(sess.frames)
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Wrong match. expect: nil, got: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. moonshineRun did not return")
	}
}

func Test_moonshineRun_endMessageFlushesTheLastFinal(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	shortenMoonshineTimeouts(t)

	fake := newFakeSidecar(t, func(conn *websocket.Conn) {
		sendReady(conn)
		for {
			msgType, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if msgType == websocket.TextMessage && strings.Contains(string(data), `"end"`) {
				_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"final","text":"adios"}`))
				_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
				return
			}
		}
	})

	h, sess, rec := newMoonshineSession(t, mc, fake.endpoint(), "es-ES")
	done := make(chan error, 1)
	go func() { done <- h.moonshineRun(context.Background(), sess) }()

	sess.frames <- make([]byte, 320)
	close(sess.frames)

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Wrong match. expect: nil, got: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. moonshineRun did not return")
	}

	if got := rec.get(); len(got) != 1 || got[0] != "adios" {
		t.Errorf("Wrong match. expect: [adios], got: %v", got)
	}
}

func Test_moonshineRun_startFailures(t *testing.T) {
	shortenMoonshineTimeouts(t)

	tests := []struct {
		name string

		language string
		refuse   int
		script   func(conn *websocket.Conn)

		expectStreams int32
	}{
		{"language that the local provider does not serve is not even dialled", "ko-KR", 0, func(conn *websocket.Conn) { sendReady(conn); drain(conn) }, 0},
		{"language gate looks at the base language only", "fr-FR", 0, func(conn *websocket.Conn) { sendReady(conn); drain(conn) }, 0},
		{"503 at the upgrade", "en-US", http.StatusServiceUnavailable, nil, 1},
		{"400 at the upgrade", "es-ES", http.StatusBadRequest, nil, 1},
		{"no ready message", "en-US", 0, func(conn *websocket.Conn) { drain(conn) }, 1},
		{"a first message that is not ready", "en-US", 0, func(conn *websocket.Conn) {
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"final","text":"x"}`))
			drain(conn)
		}, 1},
		{"closed before ready", "en-US", 0, func(conn *websocket.Conn) {}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			fake := newFakeSidecar(t, tt.script)
			fake.refuseStatus = tt.refuse

			h, sess, _ := newMoonshineSession(t, mc, fake.endpoint(), tt.language)

			if err := h.moonshineRun(context.Background(), sess); err == nil {
				t.Errorf("Wrong match. expect: an error, got: nil")
			}
			if got := fake.streams.Load(); got != tt.expectStreams {
				t.Errorf("Wrong match. expect: %d stream requests, got: %d", tt.expectStreams, got)
			}
		})
	}
}

func Test_moonshineRun_connectionRefusedAndNoEndpoint(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	// a server that is gone
	srv := httptest.NewServer(http.NotFoundHandler())
	endpoint := srv.URL
	srv.Close()

	h, sess, _ := newMoonshineSession(t, mc, endpoint, "en-US")
	if err := h.moonshineRun(context.Background(), sess); err == nil {
		t.Errorf("Wrong match. expect: an error for a refused connection, got: nil")
	}

	h.localSTTEndpoint = ""
	if err := h.moonshineRun(context.Background(), sess); err == nil {
		t.Errorf("Wrong match. expect: an error for no endpoint, got: nil")
	}
}

func Test_moonshineRun_serverCloseAndMalformedMessage(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	shortenMoonshineTimeouts(t)

	fake := newFakeSidecar(t, func(conn *websocket.Conn) {
		sendReady(conn)
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`not json`))
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"unknown"}`))
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"final","text":"still works"}`))
		// the service ends the stream while the media runs
	})

	h, sess, rec := newMoonshineSession(t, mc, fake.endpoint(), "en-US")
	if err := h.moonshineRun(context.Background(), sess); err != nil {
		t.Errorf("Wrong match. expect: nil after the ready message, got: %v", err)
	}
	if got := rec.get(); len(got) != 1 || got[0] != "still works" {
		t.Errorf("Wrong match. expect: the malformed messages are skipped, got: %v", got)
	}
}

func Test_moonshineRun_ctxCancelEndsTheStream(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	fake := newFakeSidecar(t, func(conn *websocket.Conn) { sendReady(conn); drain(conn) })
	h, sess, _ := newMoonshineSession(t, mc, fake.endpoint(), "en-US")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.moonshineRun(ctx, sess) }()

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Wrong match. expect: nil, got: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. moonshineRun did not return after the cancel")
	}
}

// A cancel while the stream waits for the ready message ends the run at once, not after the ready timeout.
func Test_moonshineRun_ctxCancelWhileWaitingForReady(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	release := make(chan struct{})
	defer close(release)
	fake := newFakeSidecar(t, func(conn *websocket.Conn) { <-release })
	h, sess, _ := newMoonshineSession(t, mc, fake.endpoint(), "en-US")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.moonshineRun(ctx, sess) }()

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(moonshineReadyTimeout / 2):
		t.Fatalf("Wrong match. moonshineRun did not return soon after the cancel")
	}
}

// A sidecar that sends an interim and the text final does not trigger a replacement.
func Test_superviseSTT_moonshineInterimWithFinalIsNotStalled(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	shortenMoonshineTimeouts(t)

	fake := newFakeSidecar(t, func(conn *websocket.Conn) {
		sendReady(conn)
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"interim","text":"hola"}`))
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"final","text":"hola"}`))
		drain(conn)
	})

	h, sess, rec := newMoonshineSession(t, mc, fake.endpoint(), "es-ES")
	h.stall = fastStallConfig()
	sess = h.newSTTSession(sess.st)
	sess.st.ConnAst = nil

	other := &fakeProvider{name: STTProviderGCP, onStart: idleStream}
	handlers := []sttHandler{{provider: STTProviderMoonshine, run: h.moonshineRun}, other.handler()}

	done := runSupervisor(h, sess, handlers)
	waitFor(t, "the text arrived", func() bool { return len(rec.get()) == 1 })

	// longer than the stall timeout: the stream is not replaced
	time.Sleep(400 * time.Millisecond)
	if other.startCount() != 0 {
		t.Errorf("Wrong match. expect: no replacement, got starts: %d", other.startCount())
	}
	if fake.streams.Load() != 1 {
		t.Errorf("Wrong match. expect: one stream, got: %d", fake.streams.Load())
	}

	endTestSession(sess)
	waitDone(t, done)
}

// A sidecar that sends an interim and never a final is replaced by the next provider (the intended
// fallback to the cloud), and the replacement is counted by the metric.
func Test_superviseSTT_moonshineInterimWithoutFinalIsReplaced(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	shortenMoonshineTimeouts(t)

	fake := newFakeSidecar(t, func(conn *websocket.Conn) {
		sendReady(conn)
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"interim","text":"hola"}`))
		drain(conn)
	})

	h, sess, _ := newMoonshineSession(t, mc, fake.endpoint(), "es-ES")
	before := testutil.ToFloat64(promSTTStreamRunTotal.WithLabelValues(string(STTProviderMoonshine), "false", "stalled"))

	other := &fakeProvider{name: STTProviderGCP, onStart: idleStream}
	handlers := []sttHandler{{provider: STTProviderMoonshine, run: h.moonshineRun}, other.handler()}

	done := runSupervisor(h, sess, handlers)
	waitFor(t, "the cloud provider took over", func() bool { return other.startCount() == 1 })

	after := testutil.ToFloat64(promSTTStreamRunTotal.WithLabelValues(string(STTProviderMoonshine), "false", "stalled"))
	if after != before+1 {
		t.Errorf("Wrong match. expect: the stalled run counted once, before: %v, after: %v", before, after)
	}

	endTestSession(sess)
	waitDone(t, done)
}

// Voiced audio and no result at all: the stream is replaced (as for the cloud providers).
func Test_superviseSTT_moonshineSilentSidecarIsReplaced(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	shortenMoonshineTimeouts(t)

	fake := newFakeSidecar(t, func(conn *websocket.Conn) { sendReady(conn); drain(conn) })
	h, sess, _ := newMoonshineSession(t, mc, fake.endpoint(), "en-US")

	other := &fakeProvider{name: STTProviderAWS, onStart: idleStream}
	handlers := []sttHandler{{provider: STTProviderMoonshine, run: h.moonshineRun}, other.handler()}

	done := runSupervisor(h, sess, handlers)

	// voiced audio for longer than the stall timeout
	loud := pcmFrame(8000)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			sess.det.observeAudio(time.Now(), loud)
			time.Sleep(10 * time.Millisecond)
		}
	}()
	defer close(stop)

	waitFor(t, "the silent local stream was replaced", func() bool { return other.startCount() == 1 })

	endTestSession(sess)
	waitDone(t, done)
}

// With the local provider as the only handler a stalled stream is started again on the same provider.
func Test_superviseSTT_moonshineOnlyHandlerRestarts(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	shortenMoonshineTimeouts(t)

	fake := newFakeSidecar(t, func(conn *websocket.Conn) {
		sendReady(conn)
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"interim","text":"x"}`))
		drain(conn)
	})
	h, sess, _ := newMoonshineSession(t, mc, fake.endpoint(), "en-US")

	done := runSupervisor(h, sess, []sttHandler{{provider: STTProviderMoonshine, run: h.moonshineRun}})
	waitFor(t, "the local stream was opened again", func() bool { return fake.streams.Load() >= 2 })

	endTestSession(sess)
	waitDone(t, done)
}

func Test_localSTTAvailable(t *testing.T) {
	tests := []struct {
		name string

		health   string
		language string
		endpoint string

		expectRes bool
	}{
		{"served and a free slot", `{"status":"ok","languages":["en","es"],"free_slots":1}`, "es-ES", "", true},
		{"language not listed", `{"status":"ok","languages":["en"],"free_slots":1}`, "es-ES", "", false},
		{"no free slot", `{"status":"ok","languages":["en","es"],"free_slots":0}`, "en-US", "", false},
		{"not en or es", `{"status":"ok","languages":["en","es"],"free_slots":3}`, "ko-KR", "", false},
		{"not json", `oops`, "en-US", "", false},
		{"endpoint not configured", `{"status":"ok","languages":["en"],"free_slots":1}`, "en-US", "-", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeSidecar(t, nil)
			fake.health = tt.health

			h := &streamingHandler{localSTTEndpoint: fake.endpoint()}
			if tt.endpoint == "-" {
				h.localSTTEndpoint = ""
			}

			if res := h.localSTTAvailable(context.Background(), tt.language); res != tt.expectRes {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRes, res)
			}
		})
	}

	// a dead sidecar
	srv := httptest.NewServer(http.NotFoundHandler())
	endpoint := srv.URL
	srv.Close()
	if (&streamingHandler{localSTTEndpoint: endpoint}).localSTTAvailable(context.Background(), "en-US") {
		t.Errorf("Wrong match. expect: a dead sidecar is not available")
	}
}

// A deployment with no cloud provider refuses a request before it creates anything, unless it
// names the local provider, a language that the sidecar serves, and the sidecar answers.
func Test_Start_localOnly(t *testing.T) {
	tests := []struct {
		name string

		provider transcribe.Provider
		language string
		health   string
		dead     bool

		expectRefused bool
	}{
		{"no provider named", transcribe.ProviderEmpty, "en-US", "", false, true},
		{"gcp named", transcribe.ProviderGCP, "en-US", "", false, true},
		{"moonshine and a language outside en and es", transcribe.ProviderMoonshine, "ko-KR", "", false, true},
		{"moonshine and a language the sidecar does not serve", transcribe.ProviderMoonshine, "es-ES", `{"status":"ok","languages":["en"],"free_slots":1}`, false, true},
		{"moonshine and a dead sidecar", transcribe.ProviderMoonshine, "en-US", "", true, true},
		{"moonshine and a full sidecar", transcribe.ProviderMoonshine, "en-US", `{"status":"ok","languages":["en","es"],"free_slots":0}`, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			fake := newFakeSidecar(t, nil)
			if tt.health != "" {
				fake.health = tt.health
			}
			endpoint := fake.endpoint()
			if tt.dead {
				fake.srv.Close()
			}

			// the mocks have no expectation: nothing may be created
			h, _ := newResolveHandler(mc)
			h.localSTTEndpoint = endpoint

			res, err := h.Start(context.Background(), uuid.Nil, uuid.Nil, transcribe.ReferenceTypeCall, uuid.Nil, tt.language, transcript.DirectionIn, tt.provider)
			if tt.expectRefused && (res != nil || !isReason(err, ErrSTTNotConfiguredReason)) {
				t.Errorf("Wrong match. expect: STT_NOT_CONFIGURED, got: %v %v", res, err)
			}
			if len(h.mapStreaming) != 0 {
				t.Errorf("Wrong match. expect: no streaming record, got: %d", len(h.mapStreaming))
			}
		})
	}
}

func Test_localOnlyUsable_acceptsAServedLanguage(t *testing.T) {
	fake := newFakeSidecar(t, nil)
	h := &streamingHandler{localSTTEndpoint: fake.endpoint()}

	if !h.localOnlyUsable(context.Background(), "MoonShine", "es-MX") {
		t.Errorf("Wrong match. expect: usable for moonshine (case-insensitive) and es")
	}
	if h.localOnlyUsable(context.Background(), transcribe.ProviderAWS, "es-MX") {
		t.Errorf("Wrong match. expect: not usable for another provider")
	}
}

// The local provider is opt-in only: it is not in the default order, and it is built only when the
// endpoint is configured.
func Test_localProviderIsOptIn(t *testing.T) {
	for _, p := range defaultProviderOrder {
		if p == STTProviderMoonshine {
			t.Errorf("Wrong match. expect: the default order has no local provider, got: %v", defaultProviderOrder)
		}
	}
	if len(defaultProviderOrder) != 2 || defaultProviderOrder[0] != STTProviderGCP || defaultProviderOrder[1] != STTProviderAWS {
		t.Errorf("Wrong match. expect: [GCP AWS], got: %v", defaultProviderOrder)
	}

	h := &streamingHandler{}
	if fn := h.getProviderFunc(STTProviderMoonshine, nil); fn != nil {
		t.Errorf("Wrong match. expect: nil without an endpoint")
	}
	h.localSTTEndpoint = "http://localstt:8080"
	if fn := h.getProviderFunc(STTProviderMoonshine, nil); fn == nil {
		t.Errorf("Wrong match. expect: a handler with an endpoint")
	}

	// without a provider the cloud order is used: GCP is first and a local one is not added
	got, err := validateProvider(" Moonshine ")
	if err != nil || got != STTProviderMoonshine {
		t.Errorf("Wrong match. expect: MOONSHINE, got: %v %v", got, err)
	}
}

// The local provider is only reachable when it is named and the endpoint is set: it is not in the
// default order, and without an endpoint there is no handler function for it.
func Test_getProviderFunc_moonshine(t *testing.T) {
	for _, p := range defaultProviderOrder {
		if p == STTProviderMoonshine {
			t.Fatalf("Wrong match. the default order must not contain %s", p)
		}
	}

	mc := gomock.NewController(t)
	defer mc.Finish()

	h, _ := newResolveHandler(mc)
	if fn := h.getProviderFunc(STTProviderMoonshine, nil); fn != nil {
		t.Errorf("Wrong match. expect: nil without an endpoint, got a handler")
	}

	h.localSTTEndpoint = "http://localstt:8080"
	if fn := h.getProviderFunc(STTProviderMoonshine, nil); fn == nil {
		t.Errorf("Wrong match. expect: a handler with an endpoint, got nil")
	}
	for _, p := range defaultProviderOrder {
		if fn := h.getProviderFunc(p, nil); fn != nil {
			t.Errorf("Wrong match. the cloud provider %s must stay uninitialized in this fixture", p)
		}
	}
}

func Test_localSTTURLs(t *testing.T) {
	tests := []struct {
		endpoint string
		lang     string

		expectBase   string
		expectStream string
	}{
		{"localstt:8080", "en", "http://localstt:8080", "ws://localstt:8080/v1/stream?language=en"},
		{"http://localstt:8080/", "es", "http://localstt:8080", "ws://localstt:8080/v1/stream?language=es"},
		{"https://stt.example.com", "en", "https://stt.example.com", "wss://stt.example.com/v1/stream?language=en"},
		{"ws://localstt:8080", "en", "http://localstt:8080", "ws://localstt:8080/v1/stream?language=en"},
	}
	for _, tt := range tests {
		if got := localSTTBaseURL(tt.endpoint); got != tt.expectBase {
			t.Errorf("Wrong match. expect: %s, got: %s", tt.expectBase, got)
		}
		if got := localSTTStreamURL(tt.endpoint, tt.lang); got != tt.expectStream {
			t.Errorf("Wrong match. expect: %s, got: %s", tt.expectStream, got)
		}
	}
}

func Test_baseLanguage(t *testing.T) {
	tests := map[string]string{"en-US": "en", "ES_mx": "es", " ko-KR ": "ko", "en": "en", "": ""}
	for in, expect := range tests {
		if got := baseLanguage(in); got != expect {
			t.Errorf("Wrong match. input: %q, expect: %q, got: %q", in, expect, got)
		}
	}
}
