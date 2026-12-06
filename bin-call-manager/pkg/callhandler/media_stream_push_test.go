package callhandler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	gomock "go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/externalmedia"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/externalmediahandler"
	"monorepo/bin-call-manager/pkg/streamrelay"
)

// wsPair returns a websocket connection dialed by the code under test (client) and the
// server side held by the test, over a local httptest server (no external network).
func wsPair(t *testing.T, sendOnConnect string) (client, server *websocket.Conn) {
	t.Helper()

	serverCh := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{Subprotocols: []string{"media"}}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		if sendOnConnect != "" {
			_ = conn.WriteMessage(websocket.TextMessage, []byte(sendOnConnect))
		}
		serverCh <- conn
	}))
	t.Cleanup(srv.Close)

	d := websocket.Dialer{Subprotocols: []string{"media"}, HandshakeTimeout: 2 * time.Second}
	c, _, err := d.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil) //nolint:bodyclose // test
	if err != nil {
		t.Fatalf("could not dial the test server: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	select {
	case s := <-serverCh:
		t.Cleanup(func() { _ = s.Close() })
		return c, s
	case <-time.After(2 * time.Second):
		t.Fatal("test server did not accept")
		return nil, nil
	}
}

type pushFixture struct {
	h          *callHandler
	mockDB     *dbhandler.MockDBHandler
	mockUtil   *utilhandler.MockUtilHandler
	mockExtMed *externalmediahandler.MockExternalMediaHandler
	callID     uuid.UUID
	emID       uuid.UUID
}

func newPushFixture(t *testing.T) *pushFixture {
	t.Helper()
	mc := gomock.NewController(t)
	f := &pushFixture{
		mockDB:     dbhandler.NewMockDBHandler(mc),
		mockUtil:   utilhandler.NewMockUtilHandler(mc),
		mockExtMed: externalmediahandler.NewMockExternalMediaHandler(mc),
		callID:     uuid.FromStringOrNil("3ba00ae0-02f8-11ec-863a-abd78c8246c7"),
		emID:       uuid.FromStringOrNil("5ca1ab1e-02f8-11ec-863a-abd78c8246c7"),
	}
	f.h = &callHandler{db: f.mockDB, utilHandler: f.mockUtil, externalMediaHandler: f.mockExtMed}

	f.mockDB.EXPECT().CallGet(gomock.Any(), f.callID).Return(&call.Call{Identity: commonidentity.Identity{ID: f.callID}}, nil).AnyTimes()
	f.mockUtil.EXPECT().UUIDCreate().Return(f.emID).AnyTimes()
	return f
}

func (f *pushFixture) expectStart(em *externalmedia.ExternalMedia, err error) {
	f.mockExtMed.EXPECT().Start(gomock.Any(), f.emID, externalmedia.ReferenceTypeCall, f.callID, "INCOMING", externalmedia.EncapsulationNone, externalmedia.TransportWebsocket, "", "server", "slin", externalmedia.DirectionIn, externalmedia.DirectionOut).Return(em, err)
}

var pushTestConfig = mediaStreamPushConfig{
	url: "wss://example.com/s", mediaMode: "json", directionListen: "in", directionSpeak: "out",
}

func Test_runMediaStreamPush_externalMediaStartFailsClosesCustomer(t *testing.T) {
	f := newPushFixture(t)
	custClient, custServer := wsPair(t, "")
	f.h.mediaStreamDialCustomer = func(context.Context, string) (*websocket.Conn, error) { return custClient, nil }
	f.expectStart(nil, fmt.Errorf("boom"))

	f.h.runMediaStreamPush(context.Background(), f.callID, pushTestConfig)

	_ = custServer.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := custServer.ReadMessage(); err == nil {
		t.Error("the customer connection was left open after a failed setup")
	}
}

func Test_runMediaStreamPush_registerFailureStopsExternalMedia(t *testing.T) {
	f := newPushFixture(t)
	custClient, custServer := wsPair(t, "")
	f.h.mediaStreamDialCustomer = func(context.Context, string) (*websocket.Conn, error) { return custClient, nil }
	f.expectStart(&externalmedia.ExternalMedia{ID: f.emID, MediaURI: "ws://203.0.113.1/x"}, nil)
	f.mockDB.EXPECT().CallAddExternalMediaID(gomock.Any(), f.callID, f.emID).Return(fmt.Errorf("db down"))
	f.mockExtMed.EXPECT().Stop(gomock.Any(), f.emID).Return(&externalmedia.ExternalMedia{ID: f.emID}, nil)

	f.h.runMediaStreamPush(context.Background(), f.callID, pushTestConfig)

	_ = custServer.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := custServer.ReadMessage(); err == nil {
		t.Error("the customer connection was left open")
	}
}

func Test_runMediaStreamPush_asteriskDialFailureStopsWithFreshContext(t *testing.T) {
	f := newPushFixture(t)
	custClient, custServer := wsPair(t, "")
	f.h.mediaStreamDialCustomer = func(context.Context, string) (*websocket.Conn, error) { return custClient, nil }
	f.h.mediaStreamDialAsterisk = func(context.Context, string) (*websocket.Conn, error) { return nil, fmt.Errorf("refused") }
	f.expectStart(&externalmedia.ExternalMedia{ID: f.emID, MediaURI: "ws://203.0.113.1/x"}, nil)
	f.mockDB.EXPECT().CallAddExternalMediaID(gomock.Any(), f.callID, f.emID).Return(nil)

	// the setup context is already cancelled (an exhausted budget): the cleanup must still
	// run on a context that is not cancelled.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.mockExtMed.EXPECT().Stop(gomock.Any(), f.emID).DoAndReturn(func(c context.Context, _ uuid.UUID) (*externalmedia.ExternalMedia, error) {
		if c.Err() != nil {
			t.Errorf("the cleanup context is already done: %v", c.Err())
		}
		return &externalmedia.ExternalMedia{ID: f.emID}, nil
	})

	f.h.runMediaStreamPush(ctx, f.callID, pushTestConfig)

	_ = custServer.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := custServer.ReadMessage(); err == nil {
		t.Error("the customer connection was left open")
	}
}

func Test_runMediaStreamPush_stopsExternalMediaWhenStreamEnds(t *testing.T) {
	f := newPushFixture(t)
	custClient, custServer := wsPair(t, "")
	astClient, _ := wsPair(t, "MEDIA_START")
	f.h.mediaStreamDialCustomer = func(context.Context, string) (*websocket.Conn, error) { return custClient, nil }
	f.h.mediaStreamDialAsterisk = func(context.Context, string) (*websocket.Conn, error) { return astClient, nil }
	f.expectStart(&externalmedia.ExternalMedia{ID: f.emID, MediaURI: "ws://203.0.113.1/x"}, nil)
	f.mockDB.EXPECT().CallAddExternalMediaID(gomock.Any(), f.callID, f.emID).Return(nil)
	stopped := make(chan struct{})
	f.mockExtMed.EXPECT().Stop(gomock.Any(), f.emID).DoAndReturn(func(context.Context, uuid.UUID) (*externalmedia.ExternalMedia, error) {
		close(stopped)
		return &externalmedia.ExternalMedia{ID: f.emID}, nil
	})

	done := make(chan struct{})
	go func() {
		f.h.runMediaStreamPush(context.Background(), f.callID, pushTestConfig)
		close(done)
	}()

	// the customer receives the start message, then hangs up.
	_ = custServer.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, data, err := custServer.ReadMessage(); err != nil || !strings.Contains(string(data), `"event":"start"`) {
		t.Fatalf("expected a start message, got %q, err: %v", data, err)
	}
	_ = custServer.Close()

	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("the external media was not stopped after the stream ended")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("runMediaStreamPush did not return")
	}
}

func Test_runMediaStreamPush_noneDirectionsReachExternalMediaStart(t *testing.T) {
	tests := []struct {
		name       string
		listen     streamrelay.Direction
		speak      streamrelay.Direction
		wantListen externalmedia.Direction
		wantSpeak  externalmedia.Direction
	}{
		{"listen none", streamrelay.DirectionNone, streamrelay.DirectionOut, externalmedia.DirectionNone, externalmedia.DirectionOut},
		{"speak none", streamrelay.DirectionIn, streamrelay.DirectionNone, externalmedia.DirectionIn, externalmedia.DirectionNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newPushFixture(t)
			custClient, _ := wsPair(t, "")
			f.h.mediaStreamDialCustomer = func(context.Context, string) (*websocket.Conn, error) { return custClient, nil }
			f.mockExtMed.EXPECT().Start(gomock.Any(), f.emID, externalmedia.ReferenceTypeCall, f.callID, "INCOMING", externalmedia.EncapsulationNone, externalmedia.TransportWebsocket, "", "server", "slin", tt.wantListen, tt.wantSpeak).Return(nil, fmt.Errorf("stop here"))

			cfg := pushTestConfig
			cfg.directionListen = tt.listen
			cfg.directionSpeak = tt.speak
			f.h.runMediaStreamPush(context.Background(), f.callID, cfg)
		})
	}
}
