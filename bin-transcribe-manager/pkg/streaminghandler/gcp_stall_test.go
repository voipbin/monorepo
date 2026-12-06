package streaminghandler

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/speech/apiv1/speechpb"
	"github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/notifyhandler"

	"monorepo/bin-transcribe-manager/models/transcribe"
	"monorepo/bin-transcribe-manager/models/transcript"
)

func countWarnings(hook *logrustest.Hook, contains string) int {
	res := 0
	for _, e := range hook.AllEntries() {
		if e.Level <= logrus.WarnLevel && strings.Contains(e.Message, contains) {
			res++
		}
	}

	return res
}

func Test_gcpProcessResult_endLogLevel(t *testing.T) {
	tests := []struct {
		name string

		cancelFirst bool
		mediaClosed bool

		expectWarn int
	}{
		{"the service ended the stream while the media runs", false, false, 1},
		{"the stream is closed on our side", true, false, 0},
		{"the media ended", false, true, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &streamingHandler{}
			sess := h.newSTTSession(newFakeSTTStreaming("es-ES", transcript.DirectionIn))
			if tt.mediaClosed {
				sess.mediaClosed.Store(true)
			}

			ctx, cancel := context.WithCancel(context.Background())
			var streamClient speechpb.Speech_StreamingRecognizeClient = newMockGCPStreamClient(nil) // Recv answers io.EOF at once
			if tt.cancelFirst {
				// Recv fails after the stream is cancelled
				streamClient = &cancellingStreamClient{mockGCPStreamClient: *newMockGCPStreamClient(nil), cancel: cancel}
			}

			hook := logrustest.NewGlobal()
			defer hook.Reset()

			h.gcpProcessResult(ctx, cancel, sess, streamClient)

			if got := countWarnings(hook, "ended unexpectedly"); got != tt.expectWarn {
				t.Errorf("Wrong match. expect warnings: %d, got: %d", tt.expectWarn, got)
			}
		})
	}
}

// cancellingStreamClient cancels the stream and then fails, as a stream does that is closed.
type cancellingStreamClient struct {
	mockGCPStreamClient

	cancel func()
}

func (c *cancellingStreamClient) Recv() (*speechpb.StreamingRecognizeResponse, error) {
	c.cancel()
	return c.mockGCPStreamClient.Recv()
}

// Test_runSTT_gcpStreamThatNeverAnswers drives the real GCP code against a fake service that
// hears a speech, never gives a text and stays open. The stream must be replaced by a new GCP
// stream (there is no other provider), inside the same streaming, without any event that ends the
// streaming.
func Test_runSTT_gcpStreamThatNeverAnswers(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	// PublishEvent (streaming_started, streaming_stopped) is not expected: gomock fails on a call

	client, fake, streamCalls := newFakeStreamingSpeech(t, []*speechpb.StreamingRecognizeResponse{gcpInterimResponse("hola")}, false)
	fake.hold = true
	h := &streamingHandler{gcpClient: client, notifyHandler: mockNotify, stall: fastStallConfig()}

	st := newFakeSTTStreaming("es-ES", transcript.DirectionIn)
	st.ConnAst = connectTestMedia(t, func(conn net.Conn) { serverWaitClosed(conn) })

	hook := logrustest.NewGlobal()
	defer hook.Reset()

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.runSTT(st, transcribe.ProviderEmpty, nil)
	}()

	waitFor(t, "the stalled stream was replaced", func() bool { return streamCalls.Load() >= 2 })

	_ = st.ConnAst.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. runSTT did not return after the media ended")
	}

	if countWarnings(hook, "has stalled") < 1 || countWarnings(hook, "Replacing the stalled") < 1 {
		t.Errorf("Wrong match. expect: warnings for the stall and the replacement")
	}

	// closing the media is a normal end: no warning about an unexpected end of a result stream
	if got := countWarnings(hook, "ended unexpectedly"); got != 0 {
		t.Errorf("Wrong match. expect: no unexpected end warning, got: %d", got)
	}

}
