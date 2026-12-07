package streaminghandler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-tts-manager/models/message"
	"monorepo/bin-tts-manager/models/streaming"
)

// fakeTTS is a fake of the local TTS sidecar.
type fakeTTS struct {
	srv *httptest.Server

	mu       sync.Mutex
	requests []map[string]string

	status int
	audio  []byte
	delay  time.Duration
}

func newFakeTTS(t *testing.T, status int, audio []byte) *fakeTTS {
	t.Helper()

	f := &fakeTTS{status: status, audio: audio}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.requests = append(f.requests, body)
		f.mu.Unlock()

		if r.URL.Path != "/v1/synthesize" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if f.delay > 0 {
			time.Sleep(f.delay)
		}
		if f.status != http.StatusOK {
			http.Error(w, "the text must not be echoed", f.status)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(f.audio)
	}))
	t.Cleanup(f.srv.Close)

	return f
}

func (f *fakeTTS) got() []map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]map[string]string(nil), f.requests...)
}

func newTestPiperConfig(language, voice string) *PiperConfig {
	ctx, cancel := context.WithCancel(context.Background())

	return &PiperConfig{
		Streaming: &streaming.Streaming{
			Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("8d3e2f00-0000-4000-8000-0000000000a1")},
			Language: language,
			VoiceID:  voice,
		},
		Ctx:     ctx,
		Cancel:  cancel,
		Message: &message.Message{},
		audioCh: make(chan []byte, defaultPiperAudioChBuffer),
	}
}

func newTestPiperHandler(endpoint string) *piperHandler {
	return NewPiperHandler(nil, nil, endpoint).(*piperHandler)
}

func drainChunks(cf *PiperConfig) []byte {
	var out []byte
	for {
		select {
		case c, ok := <-cf.audioCh:
			if !ok {
				return out
			}
			out = append(out, c...)
		default:
			return out
		}
	}
}

func Test_piperHandler_SayAdd(t *testing.T) {
	audio := make([]byte, 6401) // an odd length: the last byte is dropped
	for i := range audio {
		audio[i] = byte(i)
	}
	fake := newFakeTTS(t, http.StatusOK, audio)

	h := newTestPiperHandler(fake.srv.URL)
	cf := newTestPiperConfig("es-MX", "es_MX-claude-high")

	if err := h.SayAdd(cf, "hola"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	got := fake.got()
	if len(got) != 1 || got[0]["text"] != "hola" || got[0]["language"] != "es-MX" || got[0]["voice"] != "es_MX-claude-high" {
		t.Errorf("Wrong request. got: %v", got)
	}

	out := drainChunks(cf)
	if len(out) != 6400 {
		t.Errorf("Wrong audio length. expect: 6400, got: %d", len(out))
	}
	if cf.Message.TotalMessage != "hola" || cf.Message.TotalCount != 1 {
		t.Errorf("Wrong message. got: %q %d", cf.Message.TotalMessage, cf.Message.TotalCount)
	}
}

func Test_piperHandler_SayAdd_failures(t *testing.T) {
	tests := []struct {
		name string

		status int
		delay  time.Duration
		dead   bool
	}{
		{"unknown voice", http.StatusBadRequest, 0, false},
		{"inference failure", http.StatusInternalServerError, 0, false},
		{"busy", http.StatusServiceUnavailable, 0, false},
		{"connection refused", 0, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status := tt.status
			if status == 0 {
				status = http.StatusOK
			}
			fake := newFakeTTS(t, status, []byte{1, 2})
			endpoint := fake.srv.URL
			if tt.dead {
				fake.srv.Close()
			}

			h := newTestPiperHandler(endpoint)
			cf := newTestPiperConfig("en-US", "")

			err := h.SayAdd(cf, "secret text")
			if err == nil {
				t.Fatalf("Wrong match. expect: an error, got: nil")
			}
			if strings.Contains(err.Error(), "secret text") || strings.Contains(err.Error(), "must not be echoed") {
				t.Errorf("Wrong match. the error must not carry the text or the body: %v", err)
			}
			if len(drainChunks(cf)) != 0 {
				t.Errorf("Wrong match. expect: no audio queued")
			}
			if cf.Message.TotalCount != 0 {
				t.Errorf("Wrong match. expect: the message is not counted")
			}
		})
	}
}

func Test_piperHandler_SayAdd_slowResponseTimesOut(t *testing.T) {
	fake := newFakeTTS(t, http.StatusOK, []byte{1, 2})
	fake.delay = 300 * time.Millisecond

	h := newTestPiperHandler(fake.srv.URL)
	h.client.Timeout = 50 * time.Millisecond

	if err := h.SayAdd(newTestPiperConfig("en-US", ""), "hi"); err == nil {
		t.Errorf("Wrong match. expect: a timeout error, got: nil")
	}
}

func Test_piperHandler_SayAdd_tooLongAudio(t *testing.T) {
	fake := newFakeTTS(t, http.StatusOK, make([]byte, piperMaxAudioBytes+10))
	h := newTestPiperHandler(fake.srv.URL)

	if err := h.SayAdd(newTestPiperConfig("en-US", ""), "hi"); err == nil {
		t.Errorf("Wrong match. expect: an error for an audio over the limit, got: nil")
	}
}

func Test_piperHandler_Init(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishEvent(gomock.Any(), message.EventTypeInitiated, gomock.Any())

	h := NewPiperHandler(requesthandler.NewMockRequestHandler(mc), mockNotify, "http://localtts:8080")
	st := &streaming.Streaming{Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4())}}

	res, err := h.Init(context.Background(), st)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	cf, ok := res.(*PiperConfig)
	if !ok || cf.Streaming != st {
		t.Errorf("Wrong match. got: %T", res)
	}
	cf.Cancel()

	// no endpoint
	noEndpoint := NewPiperHandler(nil, nil, "")
	if _, errInit := noEndpoint.Init(context.Background(), st); errInit == nil {
		t.Errorf("Wrong match. expect: an error without an endpoint")
	}
}

func Test_piperHandler_invalidVendorConfig(t *testing.T) {
	h := &piperHandler{}

	var typedNil *PiperConfig
	for name, cfg := range map[string]any{"wrong type": &GCPConfig{}, "untyped nil": nil, "typed nil": typedNil} {
		t.Run(name, func(t *testing.T) {
			if err := h.Run(cfg); err == nil {
				t.Error("Run: expected an error")
			}
			if err := h.SayAdd(cfg, "text"); err == nil {
				t.Error("SayAdd: expected an error")
			}
			if err := h.SayFlush(cfg); err == nil {
				t.Error("SayFlush: expected an error")
			}
			if err := h.SayStop(cfg); err == nil {
				t.Error("SayStop: expected an error")
			}
			if err := h.SayFinish(cfg); err == nil {
				t.Error("SayFinish: expected an error")
			}
		})
	}
}

// The audio goes out to Asterisk in 640 byte slin16 frames, and SayFinish plays the queued audio
// out before the session ends.
func Test_piperHandler_framesAndFinishDrains(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	var mu sync.Mutex
	var frames [][]byte
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			_, data, errRead := conn.ReadMessage()
			if errRead != nil {
				return
			}
			mu.Lock()
			frames = append(frames, data)
			mu.Unlock()
		}
	}))
	defer srv.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("could not dial: %v", err)
	}
	defer func() { _ = conn.Close() }()

	audio := make([]byte, 640*5)
	fake := newFakeTTS(t, http.StatusOK, audio)

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishEvent(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

	h := NewPiperHandler(nil, mockNotify, fake.srv.URL).(*piperHandler)
	cf := newTestPiperConfig("en-US", "")
	cf.ConnAst = conn
	cf.ConnAstDone = make(chan struct{})

	runDone := make(chan error, 1)
	go func() { runDone <- h.Run(cf) }()

	if err := h.SayAdd(cf, "hello"); err != nil {
		t.Fatalf("Wrong match. SayAdd: %v", err)
	}
	if err := h.SayFinish(cf); err != nil {
		t.Fatalf("Wrong match. SayFinish: %v", err)
	}

	select {
	case <-runDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. Run did not return after the audio was played out")
	}

	// Run returning does not mean that the fake server has read the last frame yet.
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(frames)
		mu.Unlock()
		if n >= 5 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(frames) != 5 {
		t.Fatalf("Wrong match. expect: 5 frames, got: %d", len(frames))
	}
	for _, f := range frames {
		if len(f) != frameSizeSlin16 {
			t.Errorf("Wrong frame size. expect: %d, got: %d", frameSizeSlin16, len(f))
		}
	}
	if !cf.Message.Finish {
		t.Errorf("Wrong match. expect: Finish set")
	}

	// a second finish and a late SayAdd do not panic
	_ = h.SayFinish(cf)
	if err := h.SayAdd(cf, "late"); err == nil {
		t.Errorf("Wrong match. expect: an error after the session ended")
	}
}

func Test_piperHandler_SayStopAndFlush(t *testing.T) {
	h := &piperHandler{}
	cf := newTestPiperConfig("en-US", "")
	cf.audioCh <- []byte{1, 2}
	cf.audioCh <- []byte{3, 4}

	if err := h.SayFlush(cf); err != nil {
		t.Errorf("Wrong match. SayFlush: %v", err)
	}
	if len(cf.audioCh) != 0 {
		t.Errorf("Wrong match. expect: the queue is drained, got: %d", len(cf.audioCh))
	}

	if err := h.SayStop(cf); err != nil {
		t.Errorf("Wrong match. SayStop: %v", err)
	}
	if cf.Ctx.Err() == nil {
		t.Errorf("Wrong match. expect: the session is cancelled")
	}
}

func Test_ResolveProvider(t *testing.T) {
	tests := []struct {
		name string

		endpoint string
		provider string
		language string

		expectProvider string
		expectFellBack bool
	}{
		{"piper en", "http://localtts:8080", "piper", "en-US", "piper", false},
		{"piper es", "http://localtts:8080", "piper", "es-ES", "piper", false},
		{"piper es underscore", "http://localtts:8080", "piper", "es_MX", "piper", false},
		{"piper with another language", "http://localtts:8080", "piper", "ko-KR", "elevenlabs", true},
		{"piper without a language", "http://localtts:8080", "piper", "", "elevenlabs", true},
		{"piper without an endpoint", "", "piper", "en-US", "elevenlabs", true},
		{"empty provider is untouched", "http://localtts:8080", "", "en-US", "", false},
		{"elevenlabs is untouched", "", "elevenlabs", "ko-KR", "elevenlabs", false},
		{"gcp is untouched", "", "gcp", "ko-KR", "gcp", false},
		{"unknown is untouched", "", "something", "ko-KR", "something", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &streamingHandler{localEndpoint: tt.endpoint}

			got, fellBack := h.ResolveProvider(tt.provider, tt.language)
			if got != tt.expectProvider || fellBack != tt.expectFellBack {
				t.Errorf("Wrong match. expect: %q %v, got: %q %v", tt.expectProvider, tt.expectFellBack, got, fellBack)
			}

			// a second call on the effective value changes nothing
			again, fellBackAgain := h.ResolveProvider(got, tt.language)
			if again != got || fellBackAgain {
				t.Errorf("Wrong match. expect: the resolved value is stable, got: %q %v", again, fellBackAgain)
			}
		})
	}
}

func Test_ResolveProvider_countsTheFallback(t *testing.T) {
	h := &streamingHandler{localEndpoint: "http://localtts:8080"}
	before := testutil.ToFloat64(promProviderFallbackTotal.WithLabelValues("piper", "language"))

	h.ResolveProvider("piper", "fr-FR")

	if after := testutil.ToFloat64(promProviderFallbackTotal.WithLabelValues("piper", "language")); after != before+1 {
		t.Errorf("Wrong match. expect: counted once, before: %v, after: %v", before, after)
	}
}

// createWithID resolves the provider before the record exists, so that the format of the external
// media matches the vendor that runs, and the voice of the local provider is dropped on a fallback.
func Test_createWithID_resolvesTheProvider(t *testing.T) {
	tests := []struct {
		name string

		endpoint string
		language string
		provider string
		voiceID  string

		expectProvider string
		expectVoice    string
		expectFormat   string
	}{
		{"piper kept", "http://localtts:8080", "en-US", "piper", "en_US-ljspeech-medium", "piper", "en_US-ljspeech-medium", formatSlin16},
		{"piper with another language", "http://localtts:8080", "ko-KR", "piper", "en_US-ljspeech-medium", "elevenlabs", "", formatSlin16},
		{"piper without an endpoint", "", "en-US", "piper", "v", "elevenlabs", "", formatSlin16},
		{"gcp stays gcp", "", "ko-KR", "gcp", "v", "gcp", "v", formatUlaw},
		{"empty stays empty", "", "ko-KR", "", "", "", "", formatSlin16},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockNotify.EXPECT().PublishEvent(gomock.Any(), streaming.EventTypeStreamingCreated, gomock.Any())

			h := &streamingHandler{
				notifyHandler: mockNotify,
				mapStreaming:  make(map[uuid.UUID]*streaming.Streaming),
				localEndpoint: tt.endpoint,
			}

			res, err := h.createWithID(context.Background(), uuid.Must(uuid.NewV4()), uuid.Nil, uuid.Nil, streaming.ReferenceTypeCall, uuid.Nil, tt.language, streaming.GenderNeutral, tt.provider, tt.voiceID, streaming.DirectionIncoming)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.Provider != tt.expectProvider || res.VoiceID != tt.expectVoice {
				t.Errorf("Wrong match. expect: %q %q, got: %q %q", tt.expectProvider, tt.expectVoice, res.Provider, res.VoiceID)
			}
			if got := formatForProvider(res.Provider); got != tt.expectFormat {
				t.Errorf("Wrong format. expect: %s, got: %s", tt.expectFormat, got)
			}
		})
	}
}

// Without a provider nothing changes: the default vendor is elevenlabs with slin16, and no local
// vendor is reachable by default.
func Test_defaultProviderIsNotLocal(t *testing.T) {
	h := &streamingHandler{localEndpoint: "http://localtts:8080"}

	for _, provider := range []string{"", "unknown"} {
		if _, name := h.getStreamerByProvider(provider); name != streaming.VendorNameElevenlabs {
			t.Errorf("Wrong match. provider %q: expect: elevenlabs, got: %s", provider, name)
		}
		if got := formatForProvider(provider); got != formatSlin16 {
			t.Errorf("Wrong match. provider %q: expect: slin16, got: %s", provider, got)
		}
		if got, fellBack := h.ResolveProvider(provider, "en-US"); got != provider || fellBack {
			t.Errorf("Wrong match. provider %q is changed: %q %v", provider, got, fellBack)
		}
	}
}
