package streaminghandler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cmexternalmedia "monorepo/bin-call-manager/models/externalmedia"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	"go.uber.org/mock/gomock"
)

func releaseTestConn(t *testing.T) *websocket.Conn {
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _, _ = conn.ReadMessage()
	}))
	t.Cleanup(srv.Close)

	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("could not dial: %v", err)
	}
	_ = resp.Body.Close()
	return conn
}

func Test_Release(t *testing.T) {
	tests := []struct {
		name    string
		stopErr error
	}{
		{name: "external media stopped"},
		{name: "external media already stopped", stopErr: errors.New("not found")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			id := uuid.Must(uuid.NewV4())
			conn := releaseTestConn(t)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockNotify.EXPECT().PublishEvent(gomock.Any(), streaming.EventTypeStreamingDeleted, gomock.Any())
			h := &streamingHandler{requestHandler: mockReq, notifyHandler: mockNotify, mapStreaming: map[uuid.UUID]*streaming.Streaming{id: {ConnAst: conn}}}

			// once: the second release finds nothing
			mockReq.EXPECT().CallV1ExternalMediaStop(gomock.Any(), id).Return(&cmexternalmedia.ExternalMedia{}, tt.stopErr)

			for range 2 {
				if err := h.Release(context.Background(), id); err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
			}
			if _, ok := h.mapStreaming[id]; ok {
				t.Errorf("the streaming must be removed")
			}
			if err := conn.WriteMessage(websocket.TextMessage, []byte("x")); err == nil {
				t.Errorf("the websocket must be closed")
			}
		})
	}
}

// The close ends the vendor goroutines, which write the streaming that the removal reads.
func Test_Release_removesBeforeClose(t *testing.T) {
	mc := gomock.NewController(t)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	id := uuid.Must(uuid.NewV4())
	conn := releaseTestConn(t)
	h := &streamingHandler{requestHandler: mockReq, notifyHandler: mockNotify, mapStreaming: map[uuid.UUID]*streaming.Streaming{id: {ConnAst: conn}}}

	mockReq.EXPECT().CallV1ExternalMediaStop(gomock.Any(), id).Return(&cmexternalmedia.ExternalMedia{}, nil)
	mockNotify.EXPECT().PublishEvent(gomock.Any(), streaming.EventTypeStreamingDeleted, gomock.Any()).Do(func(context.Context, string, any) {
		if err := conn.WriteMessage(websocket.TextMessage, []byte("x")); err != nil {
			t.Errorf("the websocket must still be open while the streaming is removed. err: %v", err)
		}
	})

	if err := h.Release(context.Background(), id); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

// A streaming that is still starting is left to the request that starts it.
func Test_Release_notConnected(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	h := &streamingHandler{mapStreaming: map[uuid.UUID]*streaming.Streaming{id: {}}}

	for _, target := range []uuid.UUID{id, uuid.Must(uuid.NewV4())} {
		if err := h.Release(context.Background(), target); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	}
	if _, ok := h.mapStreaming[id]; !ok {
		t.Errorf("the starting streaming must stay")
	}
}
