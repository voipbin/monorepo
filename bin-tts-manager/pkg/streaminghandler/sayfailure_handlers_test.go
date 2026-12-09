package streaminghandler

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/polly"
	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-tts-manager/internal/ttsconfig"
	"monorepo/bin-tts-manager/models/message"
	"monorepo/bin-tts-manager/models/streaming"
)

var (
	sayFailureMessageA = uuid.FromStringOrNil("6b2d41ae-0000-4000-8000-0000000000a1")
	sayFailureMessageB = uuid.FromStringOrNil("6b2d41ae-0000-4000-8000-0000000000b2")
)

// ===== ElevenLabs runProcess =====

func sayFailureFrame(t *testing.T, server *websocket.Conn, code string) {
	t.Helper()

	data, err := json.Marshal(map[string]string{"error": code})
	if err != nil {
		t.Fatalf("could not marshal: %v", err)
	}
	if errWrite := server.WriteMessage(websocket.TextMessage, data); errWrite != nil {
		t.Fatalf("could not write the error frame: %v", errWrite)
	}
}

func sayFailureClose(server *websocket.Conn, code int, text string) {
	_ = server.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(code, text))
}

// waitSayFailures waits until the counters changed as wanted.
func waitSayFailures(t *testing.T, before map[string]float64, want map[string]float64) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for {
		after := snapshotSayFailures()
		ok := true
		for key, b := range before {
			if after[key]-b != want[key] {
				ok = false
			}
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			expectSayFailures(t, before, want)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func Test_elevenlabsHandler_runProcess_sayFailure(t *testing.T) {
	const quotaText = "This request exceeds your quota limit"

	tests := []struct {
		name string

		messageID uuid.UUID
		hasText   bool
		drive     func(t *testing.T, server *websocket.Conn)

		want map[string]float64
	}{
		{
			name:      "error frame and the close that follows count once (message id)",
			messageID: sayFailureMessageA,
			drive: func(t *testing.T, s *websocket.Conn) {
				sayFailureFrame(t, s, "quota_exceeded")
				sayFailureClose(s, websocket.ClosePolicyViolation, quotaText)
			},
			want: map[string]float64{"elevenlabs/quota_exceeded": 1},
		},
		{
			name:      "error frame and the close that follows count once (nil message id)",
			messageID: uuid.Nil,
			drive: func(t *testing.T, s *websocket.Conn) {
				sayFailureFrame(t, s, "quota_exceeded")
				sayFailureClose(s, websocket.ClosePolicyViolation, quotaText)
			},
			want: map[string]float64{"elevenlabs/quota_exceeded": 1},
		},
		{
			name:      "two error frames of one message count once",
			messageID: sayFailureMessageA,
			drive: func(t *testing.T, s *websocket.Conn) {
				sayFailureFrame(t, s, "invalid_api_key")
				sayFailureFrame(t, s, "invalid_api_key")
				sayFailureClose(s, websocket.CloseNormalClosure, "")
			},
			want: map[string]float64{"elevenlabs/auth_failed": 1},
		},
		{
			name:      "two error frames of a nil message count twice",
			messageID: uuid.Nil,
			drive: func(t *testing.T, s *websocket.Conn) {
				sayFailureFrame(t, s, "system_busy")
				sayFailureFrame(t, s, "system_busy")
				sayFailureClose(s, websocket.CloseNormalClosure, "")
			},
			want: map[string]float64{"elevenlabs/unavailable": 2},
		},
		{
			name:      "error frame with an unknown code",
			messageID: sayFailureMessageA,
			drive: func(t *testing.T, s *websocket.Conn) {
				sayFailureFrame(t, s, "something the server made up")
				sayFailureClose(s, websocket.CloseNormalClosure, "")
			},
			want: map[string]float64{"elevenlabs/other": 1},
		},
		{
			name:      "quota close without a frame, before any text",
			messageID: sayFailureMessageA,
			drive: func(t *testing.T, s *websocket.Conn) {
				sayFailureClose(s, websocket.ClosePolicyViolation, quotaText)
			},
			want: map[string]float64{"elevenlabs/quota_exceeded": 1},
		},
		{
			name:      "policy violation with an unknown text",
			messageID: sayFailureMessageA,
			drive: func(t *testing.T, s *websocket.Conn) {
				sayFailureClose(s, websocket.ClosePolicyViolation, "Maximum simultaneous contexts exceeded")
			},
			want: map[string]float64{"elevenlabs/other": 1},
		},
		{
			name:      "internal error close before any text",
			messageID: sayFailureMessageA,
			drive: func(t *testing.T, s *websocket.Conn) {
				sayFailureClose(s, websocket.CloseInternalServerErr, "")
			},
			want: map[string]float64{"elevenlabs/unavailable": 1},
		},
		{
			name:      "abrupt disconnect before any text is an idle drop",
			messageID: sayFailureMessageA,
			drive:     func(t *testing.T, s *websocket.Conn) { _ = s.Close() },
			want:      map[string]float64{},
		},
		{
			name:      "abrupt disconnect after real text",
			messageID: sayFailureMessageA,
			hasText:   true,
			drive:     func(t *testing.T, s *websocket.Conn) { _ = s.Close() },
			want:      map[string]float64{"elevenlabs/unavailable": 1},
		},
		{
			name:      "no status close before any text is an idle drop",
			messageID: sayFailureMessageA,
			drive: func(t *testing.T, s *websocket.Conn) {
				_ = s.WriteMessage(websocket.CloseMessage, []byte{})
			},
			want: map[string]float64{},
		},
		{
			name:      "normal closure",
			messageID: sayFailureMessageA,
			hasText:   true,
			drive:     func(t *testing.T, s *websocket.Conn) { sayFailureClose(s, websocket.CloseNormalClosure, "bye") },
			want:      map[string]float64{},
		},
		{
			name:      "going away",
			messageID: sayFailureMessageA,
			hasText:   true,
			drive:     func(t *testing.T, s *websocket.Conn) { sayFailureClose(s, websocket.CloseGoingAway, "") },
			want:      map[string]float64{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			before := snapshotSayFailures()

			env := newElevenlabsProcessEnv(t, mc)
			env.cf.Streaming.SetMessageID(tt.messageID)
			env.cf.hasText.Store(tt.hasText)

			tt.drive(t, env.elevenServer)
			env.runAndWait(t)

			expectSayFailures(t, before, tt.want)
		})
	}
}

func Test_elevenlabsHandler_runProcess_sayFailure_cancelled(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	before := snapshotSayFailures()

	env := newElevenlabsProcessEnv(t, mc)
	env.cf.hasText.Store(true)

	// the session is torn down (SayStop, hang-up) before the connection fails
	env.cf.Cancel()
	_ = env.elevenServer.Close()
	env.runAndWait(t)

	expectSayFailures(t, before, map[string]float64{})
}

func Test_elevenlabsHandler_runProcess_sayFailure_nextMessage(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	before := snapshotSayFailures()

	env := newElevenlabsProcessEnv(t, mc)
	env.cf.Streaming.SetMessageID(sayFailureMessageA)
	go env.h.runProcess(env.cf)

	// an error frame does not end the session: the next message fails on its own
	sayFailureFrame(t, env.elevenServer, "quota_exceeded")
	waitSayFailures(t, before, map[string]float64{"elevenlabs/quota_exceeded": 1})

	env.cf.Streaming.SetMessageID(sayFailureMessageB)
	sayFailureFrame(t, env.elevenServer, "quota_exceeded")
	waitSayFailures(t, before, map[string]float64{"elevenlabs/quota_exceeded": 2})

	sayFailureClose(env.elevenServer, websocket.CloseNormalClosure, "")
	select {
	case <-env.finished:
	case <-time.After(5 * time.Second):
		t.Fatal("runProcess did not finish in time")
	}

	expectSayFailures(t, before, map[string]float64{"elevenlabs/quota_exceeded": 2})
}

func Test_elevenlabsHandler_sayFailure_afterTeardown(t *testing.T) {
	before := snapshotSayFailures()

	client, _ := newLocalWSPair(t)
	cf := newTestElevenlabsConfig(client)
	h := &elevenlabsHandler{}

	// the session was torn down by the failure: the later calls of the message find no connection
	h.terminate(cf)
	if err := h.SayAdd(cf, "text"); err == nil {
		t.Errorf("SayAdd: expect an error")
	}
	if err := h.SayFlush(cf); err == nil {
		t.Errorf("SayFlush: expect an error")
	}
	if err := h.SayFinish(cf); err != nil {
		t.Errorf("SayFinish: expect: nil, got: %v", err)
	}

	expectSayFailures(t, before, map[string]float64{})
}

func Test_elevenlabsHandler_SayAdd_hasText(t *testing.T) {
	client, _ := newLocalWSPair(t)
	cf := newTestElevenlabsConfig(client)
	h := &elevenlabsHandler{}

	// the keepalive sends a blank
	if err := h.SayAdd(cf, " "); err != nil {
		t.Fatalf("SayAdd: expect: nil, got: %v", err)
	}
	if cf.hasText.Load() {
		t.Errorf("Wrong match. a blank must not set hasText")
	}

	if err := h.SayAdd(cf, "hello"); err != nil {
		t.Fatalf("SayAdd: expect: nil, got: %v", err)
	}
	if !cf.hasText.Load() {
		t.Errorf("Wrong match. real text must set hasText")
	}
}

// ===== ElevenLabs connect and Init =====

// useLocalElevenlabsHandshake points the dialer at a local TLS server that answers the handshake with
// the status and body (no upgrade), or never answers when wait is set. handshakeTimeout bounds the
// handshake of the dialer.
func useLocalElevenlabsHandshake(t *testing.T, statusCode int, body string, wait time.Duration, handshakeTimeout time.Duration) {
	t.Helper()

	release := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wait > 0 {
			select {
			case <-time.After(wait):
			case <-release:
			}
			return
		}

		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(body))
	}))

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	addr := srv.Listener.Addr().String()

	original := websocket.DefaultDialer
	websocket.DefaultDialer = &websocket.Dialer{
		NetDialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
		TLSClientConfig:  &tls.Config{RootCAs: pool, ServerName: "example.com", MinVersion: tls.VersionTLS12},
		HandshakeTimeout: handshakeTimeout,
	}

	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	t.Cleanup(func() { websocket.DefaultDialer = original })
}

func newSayFailureInitHandler(mc *gomock.Controller) *streamingHandler {
	return &streamingHandler{
		elevenlabsHandler: NewElevenlabsHandler(nil, notifyhandler.NewMockNotifyHandler(mc), fixedKey("fake-api-key")),
	}
}

func newSayFailureInitStreaming(provider string, messageID uuid.UUID) *streaming.Streaming {
	st := &streaming.Streaming{
		Provider: provider,
		// an explicit voice avoids the activeflow variable lookup
		VoiceID: "fake-voice-0000000001",
	}
	st.SetMessageID(messageID)

	return st
}

func Test_runStreamer_sayFailure_elevenlabsHandshake(t *testing.T) {
	tests := []struct {
		name string

		status int
		body   string
		want   map[string]float64
	}{
		{"401 with the quota code in the body", http.StatusUnauthorized, `{"detail":{"status":"quota_exceeded","message":"text"}}`, map[string]float64{"elevenlabs/quota_exceeded": 1}},
		{"401 with the key code in the body", http.StatusUnauthorized, `{"detail":{"status":"invalid_api_key"}}`, map[string]float64{"elevenlabs/auth_failed": 1}},
		{"401 without a body", http.StatusUnauthorized, ``, map[string]float64{"elevenlabs/auth_failed": 1}},
		{"403 with a detail string", http.StatusForbidden, `{"detail":"Not allowed"}`, map[string]float64{"elevenlabs/auth_failed": 1}},
		{"429", http.StatusTooManyRequests, ``, map[string]float64{"elevenlabs/quota_exceeded": 1}},
		{"503", http.StatusServiceUnavailable, `<html>down</html>`, map[string]float64{"elevenlabs/unavailable": 1}},
		{"422 with a detail array", http.StatusUnprocessableEntity, `{"detail":[{"msg":"x"}]}`, map[string]float64{"elevenlabs/other": 1}},
		{"404", http.StatusNotFound, ``, map[string]float64{"elevenlabs/other": 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			useLocalElevenlabsHandshake(t, tt.status, tt.body, 0, 5*time.Second)
			before := snapshotSayFailures()

			h := newSayFailureInitHandler(mc)
			st := newSayFailureInitStreaming("elevenlabs", sayFailureMessageA)

			if err := h.runStreamer(context.Background(), st); err == nil {
				t.Fatalf("Wrong match. expect: an error, got: nil")
			}

			expectSayFailures(t, before, tt.want)
		})
	}
}

func Test_runStreamer_sayFailure_initOnce(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	useLocalElevenlabsHandshake(t, http.StatusTooManyRequests, ``, 0, 5*time.Second)
	before := snapshotSayFailures()

	h := newSayFailureInitHandler(mc)
	st := newSayFailureInitStreaming("elevenlabs", sayFailureMessageA)

	// the caller retries SayInit for the same message: one failed message
	for i := 0; i < 3; i++ {
		if err := h.runStreamer(context.Background(), st); err == nil {
			t.Fatalf("Wrong match. expect: an error, got: nil")
		}
	}
	expectSayFailures(t, before, map[string]float64{"elevenlabs/quota_exceeded": 1})

	// the next message counts again
	st.SetMessageID(sayFailureMessageB)
	_ = h.runStreamer(context.Background(), st)
	expectSayFailures(t, before, map[string]float64{"elevenlabs/quota_exceeded": 2})
}

func Test_runStreamer_sayFailure_vendorLabel(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	useLocalElevenlabsHandshake(t, http.StatusServiceUnavailable, ``, 0, 5*time.Second)

	// an empty or an unknown provider is served by elevenlabs, and the label is the vendor, never the
	// string of the request
	for _, provider := range []string{"", "no-such-provider"} {
		before := snapshotSayFailures()

		h := newSayFailureInitHandler(mc)
		st := newSayFailureInitStreaming(provider, uuid.Nil)
		_ = h.runStreamer(context.Background(), st)

		expectSayFailures(t, before, map[string]float64{"elevenlabs/unavailable": 1})
	}
}

func Test_runStreamer_sayFailure_networkAndContext(t *testing.T) {
	t.Run("unreachable server", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		original := websocket.DefaultDialer
		websocket.DefaultDialer = &websocket.Dialer{
			NetDialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return nil, &net.OpError{Op: "dial", Err: errors.New("connection refused")}
			},
		}
		t.Cleanup(func() { websocket.DefaultDialer = original })

		before := snapshotSayFailures()
		_ = newSayFailureInitHandler(mc).runStreamer(context.Background(), newSayFailureInitStreaming("elevenlabs", sayFailureMessageA))

		expectSayFailures(t, before, map[string]float64{"elevenlabs/unavailable": 1})
	})

	t.Run("handshake that times out with a live context", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		useLocalElevenlabsHandshake(t, 0, "", 2*time.Second, 100*time.Millisecond)
		before := snapshotSayFailures()

		_ = newSayFailureInitHandler(mc).runStreamer(context.Background(), newSayFailureInitStreaming("elevenlabs", sayFailureMessageA))

		expectSayFailures(t, before, map[string]float64{"elevenlabs/unavailable": 1})
	})

	t.Run("canceled request", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		useLocalElevenlabsHandshake(t, http.StatusServiceUnavailable, ``, 0, 5*time.Second)
		before := snapshotSayFailures()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_ = newSayFailureInitHandler(mc).runStreamer(ctx, newSayFailureInitStreaming("elevenlabs", sayFailureMessageA))

		expectSayFailures(t, before, map[string]float64{})
	})

	t.Run("request past its deadline", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		useLocalElevenlabsHandshake(t, http.StatusServiceUnavailable, ``, 0, 5*time.Second)
		before := snapshotSayFailures()

		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		_ = newSayFailureInitHandler(mc).runStreamer(ctx, newSayFailureInitStreaming("elevenlabs", sayFailureMessageA))

		expectSayFailures(t, before, map[string]float64{})
	})
}

func Test_runStreamer_sayFailure_otherVendors(t *testing.T) {
	t.Run("half aws key pair", func(t *testing.T) {
		before := snapshotSayFailures()

		creds := func(ctx context.Context) (string, string, error) {
			return "", "", errors.Join(ttsconfig.ErrKeyUnavailable, ttsconfig.ErrAWSPairIncomplete)
		}
		h := &streamingHandler{awsHandler: NewAWSHandler(nil, nil, creds)}

		if err := h.runStreamer(context.Background(), newSayFailureInitStreaming("aws", sayFailureMessageA)); err == nil {
			t.Fatalf("Wrong match. expect: an error, got: nil")
		}

		expectSayFailures(t, before, map[string]float64{"aws/auth_failed": 1})
	})

	t.Run("piper without an endpoint", func(t *testing.T) {
		before := snapshotSayFailures()

		h := &streamingHandler{piperHandler: NewPiperHandler(nil, nil, "")}
		if err := h.runStreamer(context.Background(), newSayFailureInitStreaming("piper", sayFailureMessageA)); err == nil {
			t.Fatalf("Wrong match. expect: an error, got: nil")
		}

		expectSayFailures(t, before, map[string]float64{"piper/other": 1})
	})
}

// ===== Piper =====

func Test_piperHandler_SayAdd_sayFailure(t *testing.T) {
	tests := []struct {
		name string

		status int
		dead   bool
		want   map[string]float64
	}{
		{"unknown voice", http.StatusBadRequest, false, map[string]float64{"piper/unavailable": 1}},
		{"busy", http.StatusServiceUnavailable, false, map[string]float64{"piper/unavailable": 1}},
		{"inference failure", http.StatusInternalServerError, false, map[string]float64{"piper/unavailable": 1}},
		{"connection refused", 0, true, map[string]float64{"piper/unavailable": 1}},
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
			before := snapshotSayFailures()

			h := newTestPiperHandler(endpoint)
			cf := newTestPiperConfig("en-US", "")
			if err := h.SayAdd(cf, "text"); err == nil {
				t.Fatalf("Wrong match. expect: an error, got: nil")
			}

			expectSayFailures(t, before, tt.want)
		})
	}
}

func Test_piperHandler_SayAdd_sayFailure_timeoutAndSize(t *testing.T) {
	t.Run("provider call times out", func(t *testing.T) {
		fake := newFakeTTS(t, http.StatusOK, []byte{1, 2})
		fake.delay = 300 * time.Millisecond
		before := snapshotSayFailures()

		h := newTestPiperHandler(fake.srv.URL)
		h.client.Timeout = 50 * time.Millisecond
		_ = h.SayAdd(newTestPiperConfig("en-US", ""), "hi")

		expectSayFailures(t, before, map[string]float64{"piper/unavailable": 1})
	})

	t.Run("audio over the bound", func(t *testing.T) {
		fake := newFakeTTS(t, http.StatusOK, make([]byte, piperMaxAudioBytes+10))
		before := snapshotSayFailures()

		_ = newTestPiperHandler(fake.srv.URL).SayAdd(newTestPiperConfig("en-US", ""), "hi")

		expectSayFailures(t, before, map[string]float64{"piper/other": 1})
	})
}

func Test_piperHandler_SayAdd_sayFailure_perMessage(t *testing.T) {
	fake := newFakeTTS(t, http.StatusServiceUnavailable, nil)
	h := newTestPiperHandler(fake.srv.URL)

	t.Run("one message, many failed SayAdd", func(t *testing.T) {
		before := snapshotSayFailures()
		cf := newTestPiperConfig("en-US", "")
		cf.Streaming.SetMessageID(sayFailureMessageA)

		for i := 0; i < 3; i++ {
			_ = h.SayAdd(cf, "text")
		}
		expectSayFailures(t, before, map[string]float64{"piper/unavailable": 1})

		// the same config serves the next message, which fails on its own
		cf.Streaming.SetMessageID(sayFailureMessageB)
		_ = h.SayAdd(cf, "text")
		expectSayFailures(t, before, map[string]float64{"piper/unavailable": 2})
	})

	t.Run("nil message counts every failed SayAdd", func(t *testing.T) {
		before := snapshotSayFailures()
		cf := newTestPiperConfig("en-US", "")

		_ = h.SayAdd(cf, "text")
		_ = h.SayAdd(cf, "text")

		expectSayFailures(t, before, map[string]float64{"piper/unavailable": 2})
	})
}

func Test_piperHandler_SayAdd_sayFailure_notCounted(t *testing.T) {
	t.Run("session cancelled by SayStop", func(t *testing.T) {
		fake := newFakeTTS(t, http.StatusServiceUnavailable, nil)
		before := snapshotSayFailures()

		h := newTestPiperHandler(fake.srv.URL)
		cf := newTestPiperConfig("en-US", "")
		if err := h.SayStop(cf); err != nil {
			t.Fatalf("SayStop: %v", err)
		}
		if err := h.SayAdd(cf, "text"); err == nil {
			t.Fatalf("Wrong match. expect: an error, got: nil")
		}

		expectSayFailures(t, before, map[string]float64{})
	})

	t.Run("queue closed by SayFinish", func(t *testing.T) {
		fake := newFakeTTS(t, http.StatusOK, make([]byte, 2000))
		before := snapshotSayFailures()

		h := newTestPiperHandler(fake.srv.URL)
		cf := newTestPiperConfig("en-US", "")
		if err := h.SayFinish(cf); err != nil {
			t.Fatalf("SayFinish: %v", err)
		}
		if err := h.SayAdd(cf, "text"); err == nil {
			t.Fatalf("Wrong match. expect: an error, got: nil")
		}

		expectSayFailures(t, before, map[string]float64{})
	})
}

// ===== AWS =====

// newFakePolly answers every request with the status, and the error type header when set.
func newFakePolly(t *testing.T, statusCode int, errorType string) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if errorType != "" {
			w.Header().Set("X-Amzn-Errortype", errorType)
		}
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(`{"message":"text of the server"}`))
	}))
	t.Cleanup(srv.Close)

	return srv
}

func Test_awsHandler_SayAdd_sayFailure(t *testing.T) {
	tests := []struct {
		name string

		status    int
		errorType string
		want      map[string]float64
	}{
		{"throttling", http.StatusBadRequest, "ThrottlingException", map[string]float64{"aws/quota_exceeded": 1}},
		{"access denied", http.StatusForbidden, "AccessDeniedException", map[string]float64{"aws/auth_failed": 1}},
		{"service failure", http.StatusInternalServerError, "ServiceFailureException", map[string]float64{"aws/unavailable": 1}},
		{"http 500 without a code", http.StatusInternalServerError, "", map[string]float64{"aws/unavailable": 1}},
		{"http 403 without a code", http.StatusForbidden, "", map[string]float64{"aws/auth_failed": 1}},
		{"unknown error", http.StatusBadRequest, "TextLengthExceededException", map[string]float64{"aws/other": 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakePolly(t, tt.status, tt.errorType)
			before := snapshotSayFailures()

			h := &awsHandler{}
			cf := newTestAWSConfig(newLocalPollyClient(srv.URL))
			if err := h.SayAdd(cf, "text"); err == nil {
				t.Fatalf("Wrong match. expect: an error, got: nil")
			}

			expectSayFailures(t, before, tt.want)
		})
	}
}

func Test_awsHandler_SayAdd_sayFailure_connectionAndCredentials(t *testing.T) {
	t.Run("endpoint down", func(t *testing.T) {
		srv := newFakePolly(t, http.StatusOK, "")
		srv.Close()
		before := snapshotSayFailures()

		_ = (&awsHandler{}).SayAdd(newTestAWSConfig(newLocalPollyClient(srv.URL)), "text")

		expectSayFailures(t, before, map[string]float64{"aws/unavailable": 1})
	})

	t.Run("no key configured", func(t *testing.T) {
		srv := newFakePolly(t, http.StatusOK, "")
		before := snapshotSayFailures()

		client := polly.New(polly.Options{
			BaseEndpoint: aws.String(srv.URL),
			Region:       "test-region-1",
			Credentials:  credentials.NewStaticCredentialsProvider("", "", ""),
			Retryer:      aws.NopRetryer{},
		})
		if err := (&awsHandler{}).SayAdd(newTestAWSConfig(client), "text"); err == nil {
			t.Fatalf("Wrong match. expect: an error, got: nil")
		}

		expectSayFailures(t, before, map[string]float64{"aws/auth_failed": 1})
	})

	t.Run("audio stream breaks in the middle", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "audio/pcm")
			_, _ = w.Write([]byte{1, 2, 3, 4})
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}))
		defer srv.Close()
		before := snapshotSayFailures()

		_ = (&awsHandler{}).SayAdd(newTestAWSConfig(newLocalPollyClient(srv.URL)), "text")

		expectSayFailures(t, before, map[string]float64{"aws/unavailable": 1})
	})
}

func Test_awsHandler_SayAdd_sayFailure_perMessageAndCancel(t *testing.T) {
	srv := newFakePolly(t, http.StatusBadRequest, "ThrottlingException")
	h := &awsHandler{}

	t.Run("one message, many failed SayAdd", func(t *testing.T) {
		before := snapshotSayFailures()
		cf := newTestAWSConfig(newLocalPollyClient(srv.URL))
		cf.Streaming.SetMessageID(sayFailureMessageA)

		_ = h.SayAdd(cf, "text")
		_ = h.SayAdd(cf, "text")
		expectSayFailures(t, before, map[string]float64{"aws/quota_exceeded": 1})

		cf.Streaming.SetMessageID(sayFailureMessageB)
		_ = h.SayAdd(cf, "text")
		expectSayFailures(t, before, map[string]float64{"aws/quota_exceeded": 2})
	})

	t.Run("session cancelled", func(t *testing.T) {
		before := snapshotSayFailures()
		cf := newTestAWSConfig(newLocalPollyClient(srv.URL))
		cf.Cancel()

		if err := h.SayAdd(cf, "text"); err == nil {
			t.Fatalf("Wrong match. expect: an error, got: nil")
		}

		expectSayFailures(t, before, map[string]float64{})
	})
}

// ===== GCP =====

func runGCPRecvOnce(t *testing.T, cf *GCPConfig, stream *fakeGCPRecvStream, result gcpRecvResult) {
	t.Helper()

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishEvent(gomock.Any(), message.EventTypePlayStarted, gomock.Any())
	mockNotify.EXPECT().PublishEvent(gomock.Any(), message.EventTypePlayFinished, gomock.Any())

	h := &gcpHandler{notifyHandler: mockNotify}
	done := make(chan struct{})
	go func() {
		h.runProcess(cf)
		close(done)
	}()

	stream.waitEntered(t)
	stream.recvCh <- result

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("runProcess did not return")
	}
}

func Test_gcpHandler_runProcess_sayFailure(t *testing.T) {
	grpcErr := func(code codes.Code) error { return status.Error(code, "text of the server") }

	tests := []struct {
		name string
		err  error
		want map[string]float64
	}{
		{"resource exhausted", grpcErr(codes.ResourceExhausted), map[string]float64{"gcp/quota_exceeded": 1}},
		{"permission denied", grpcErr(codes.PermissionDenied), map[string]float64{"gcp/auth_failed": 1}},
		{"unauthenticated", grpcErr(codes.Unauthenticated), map[string]float64{"gcp/auth_failed": 1}},
		{"idle end of the stream", grpcErr(codes.Aborted), map[string]float64{}},
		{"unavailable is not a refusal on recv", grpcErr(codes.Unavailable), map[string]float64{}},
		{"end of the stream", errors.New("EOF"), map[string]float64{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := snapshotSayFailures()

			stream := newFakeGCPRecvStream()
			cf := newTestGCPConfig(&stream.fakeGCPStream)
			cf.Stream = stream
			cf.Streaming.SetMessageID(sayFailureMessageA)

			runGCPRecvOnce(t, cf, stream, gcpRecvResult{err: tt.err})

			expectSayFailures(t, before, tt.want)
		})
	}
}

func Test_gcpHandler_runProcess_sayFailure_cancelled(t *testing.T) {
	before := snapshotSayFailures()

	stream := newFakeGCPRecvStream()
	cf := newTestGCPConfig(&stream.fakeGCPStream)
	cf.Stream = stream
	cf.Streaming.SetMessageID(sayFailureMessageA)

	mc := gomock.NewController(t)
	defer mc.Finish()
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishEvent(gomock.Any(), gomock.Any(), gomock.Any()).Times(2)

	h := &gcpHandler{notifyHandler: mockNotify}
	done := make(chan struct{})
	go func() {
		h.runProcess(cf)
		close(done)
	}()

	// the stream is flushed while the call is in progress; the error is the result of the cancel
	stream.waitEntered(t)
	cf.StreamCancel()
	stream.recvCh <- gcpRecvResult{err: status.Error(codes.ResourceExhausted, "")}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("runProcess did not return")
	}

	expectSayFailures(t, before, map[string]float64{})
}

func Test_gcpHandler_sayFailure_perMessage(t *testing.T) {
	refusal := gcpRecvResult{err: status.Error(codes.ResourceExhausted, "")}

	t.Run("two messages of one session count twice, a repeat of one message once", func(t *testing.T) {
		before := snapshotSayFailures()

		st := &streaming.Streaming{}
		run := func(messageID uuid.UUID) {
			stream := newFakeGCPRecvStream()
			cf := newTestGCPConfig(&stream.fakeGCPStream)
			cf.Stream = stream
			cf.Streaming = st
			st.SetMessageID(messageID)

			runGCPRecvOnce(t, cf, stream, refusal)
		}

		run(sayFailureMessageA)
		run(sayFailureMessageA)
		expectSayFailures(t, before, map[string]float64{"gcp/quota_exceeded": 1})

		run(sayFailureMessageB)
		expectSayFailures(t, before, map[string]float64{"gcp/quota_exceeded": 2})
	})

	t.Run("recv refusal and the failed SayAdd of the same message count once", func(t *testing.T) {
		setMissingGCPCredentials(t)
		before := snapshotSayFailures()

		stream := newFakeGCPRecvStream()
		cf := newTestGCPConfig(&stream.fakeGCPStream)
		cf.Stream = stream
		cf.VoiceID = "en-US-Chirp3-HD-Charon"
		cf.LangCode = "en-US"
		cf.Streaming.SetMessageID(sayFailureMessageA)
		t.Cleanup(cf.Cancel)

		runGCPRecvOnce(t, cf, stream, refusal)
		expectSayFailures(t, before, map[string]float64{"gcp/quota_exceeded": 1})

		// the stream is gone; the next SayAdd of the message tries to reconnect and fails
		h := &gcpHandler{}
		if err := h.SayAdd(cf, "text"); err == nil {
			t.Fatalf("Wrong match. expect: an error, got: nil")
		}
		expectSayFailures(t, before, map[string]float64{"gcp/quota_exceeded": 1})
	})
}

func Test_gcpHandler_SayAdd_sayFailure(t *testing.T) {
	t.Run("reconnect fails, counted once per message", func(t *testing.T) {
		setMissingGCPCredentials(t)
		before := snapshotSayFailures()

		cf := newGCPReconnectConfig(nil)
		t.Cleanup(cf.Cancel)
		cf.Streaming.SetMessageID(sayFailureMessageA)
		h := &gcpHandler{}

		if err := h.SayAdd(cf, "text"); err == nil {
			t.Fatalf("Wrong match. expect: an error, got: nil")
		}
		if err := h.SayAdd(cf, "text"); err == nil {
			t.Fatalf("Wrong match. expect: an error, got: nil")
		}

		expectSayFailures(t, before, map[string]float64{"gcp/other": 1})

		// the stream lock is free again after the report
		if !cf.muStream.TryLock() {
			t.Fatal("the stream lock must be released after the failure")
		}
		cf.muStream.Unlock()
	})

	t.Run("session cancelled", func(t *testing.T) {
		setMissingGCPCredentials(t)
		before := snapshotSayFailures()

		cf := newGCPReconnectConfig(nil)
		cf.processDone = make(chan struct{}) // the process is still running
		cf.Cancel()

		if err := (&gcpHandler{}).SayAdd(cf, "text"); err == nil {
			t.Fatalf("Wrong match. expect: an error, got: nil")
		}

		expectSayFailures(t, before, map[string]float64{})
	})

	t.Run("a send that fails with a refusal reports its code", func(t *testing.T) {
		before := snapshotSayFailures()

		stream := &fakeGCPStream{sendErr: status.Error(codes.ResourceExhausted, "")}
		cf := newTestGCPConfig(stream)
		cf.Streaming.SetMessageID(sayFailureMessageA)
		t.Cleanup(cf.Cancel)

		// the reconnect after the failed send cannot succeed here (no credentials): the error that is
		// returned is the reconnect error, which is not a gRPC status
		setMissingGCPCredentials(t)
		close(cf.processDone)
		cf.VoiceID, cf.LangCode = "en-US-Chirp3-HD-Charon", "en-US"

		if err := (&gcpHandler{}).SayAdd(cf, "text"); err == nil {
			t.Fatalf("Wrong match. expect: an error, got: nil")
		}

		expectSayFailures(t, before, map[string]float64{"gcp/other": 1})
	})
}

func Test_elevenlabsHandler_countFailure_tornDownSession(t *testing.T) {
	// The branches are called directly: in runProcess the session context and the error channel can
	// both be ready, and which one the select takes is not deterministic.
	before := snapshotSayFailures()

	client, _ := newLocalWSPair(t)
	cf := newTestElevenlabsConfig(client)
	cf.Streaming.SetMessageID(sayFailureMessageA)
	cf.hasText.Store(true)
	h := &elevenlabsHandler{}

	cf.Cancel()

	if h.countErrorFrame(cf, "quota_exceeded") {
		t.Errorf("Wrong match. an error frame of a torn down session must not be counted")
	}
	h.countReadFailure(cf, &websocket.CloseError{Code: websocket.ClosePolicyViolation, Text: "quota"}, false)
	h.countReadFailure(cf, errors.New("read: connection reset by peer"), false)

	expectSayFailures(t, before, map[string]float64{})
}

func Test_elevenlabsHandler_countFailure_liveSession(t *testing.T) {
	before := snapshotSayFailures()

	client, _ := newLocalWSPair(t)
	cf := newTestElevenlabsConfig(client)
	cf.Streaming.SetMessageID(sayFailureMessageA)
	t.Cleanup(cf.Cancel)
	h := &elevenlabsHandler{}

	if !h.countErrorFrame(cf, "quota_exceeded") {
		t.Errorf("Wrong match. an error frame of a live session must be counted")
	}
	expectSayFailures(t, before, map[string]float64{"elevenlabs/quota_exceeded": 1})

	// the close of the same message is not counted again
	h.countReadFailure(cf, &websocket.CloseError{Code: websocket.ClosePolicyViolation, Text: "quota"}, true)
	expectSayFailures(t, before, map[string]float64{"elevenlabs/quota_exceeded": 1})

	// a nil message has no identity: the close that follows a counted frame is told by the flag
	cf.Streaming.SetMessageID(uuid.Nil)
	h.countReadFailure(cf, &websocket.CloseError{Code: websocket.ClosePolicyViolation, Text: "quota"}, true)
	expectSayFailures(t, before, map[string]float64{"elevenlabs/quota_exceeded": 1})
	h.countReadFailure(cf, &websocket.CloseError{Code: websocket.ClosePolicyViolation, Text: "quota"}, false)
	expectSayFailures(t, before, map[string]float64{"elevenlabs/quota_exceeded": 2})
}

func Test_awsHandler_SayAdd_sayFailure_readErrorAfterCancel(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/pcm")
		_, _ = w.Write([]byte{1, 2, 3, 4})
		w.(http.Flusher).Flush()
		<-release
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	before := snapshotSayFailures()
	cf := newTestAWSConfig(newLocalPollyClient(srv.URL))

	done := make(chan error, 1)
	go func() { done <- (&awsHandler{}).SayAdd(cf, "text") }()

	// the first chunk is queued: SayAdd is now reading the rest of the stream. The session is torn
	// down, then the stream breaks.
	deadline := time.Now().Add(5 * time.Second)
	for len(cf.audioCh) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the first audio chunk was never queued")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cf.Cancel()
	close(release)

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Wrong match. expect: a stream read error, got: nil")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SayAdd did not return")
	}

	expectSayFailures(t, before, map[string]float64{})
}

func Test_piperHandler_SayAdd_sayFailure_requestAndBody(t *testing.T) {
	t.Run("request that cannot be built keeps its text and counts other", func(t *testing.T) {
		before := snapshotSayFailures()

		h := newTestPiperHandler("bad host")
		err := h.SayAdd(newTestPiperConfig("en-US", ""), "text")
		if err == nil || !strings.Contains(err.Error(), "could not create the synthesize request") {
			t.Fatalf("Wrong match. expect: the request error, got: %v", err)
		}

		expectSayFailures(t, before, map[string]float64{"piper/other": 1})
	})

	t.Run("body that breaks in the middle counts unavailable", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "100000")
			_, _ = w.Write([]byte{1, 2, 3, 4})
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}))
		defer srv.Close()
		before := snapshotSayFailures()

		err := newTestPiperHandler(srv.URL).SayAdd(newTestPiperConfig("en-US", ""), "text")
		if err == nil || !strings.Contains(err.Error(), "could not read the local TTS audio") {
			t.Fatalf("Wrong match. expect: the read error, got: %v", err)
		}

		expectSayFailures(t, before, map[string]float64{"piper/unavailable": 1})
	})
}

func Test_piperRequestError(t *testing.T) {
	inner := errors.New("could not create the synthesize request: parse error")
	err := &piperRequestError{err: inner}

	if err.Error() != inner.Error() {
		t.Errorf("Wrong match. expect: %q, got: %q", inner.Error(), err.Error())
	}
	if !errors.Is(err, inner) {
		t.Errorf("Wrong match. expect: the wrapped error is reachable")
	}
}
