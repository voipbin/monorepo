package streamhandler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	"go.uber.org/mock/gomock"

	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cmexternalmedia "monorepo/bin-call-manager/models/externalmedia"
	"monorepo/bin-call-manager/pkg/streamrelay"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
)

func Test_Start_externalMediaStartFails(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	h := &streamHandler{utilHandler: mockUtil, reqHandler: mockReq}

	ctx := context.Background()
	id := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000001")
	refID := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000002")

	mockUtil.EXPECT().UUIDCreate().Return(id)
	mockReq.EXPECT().CallV1ExternalMediaStart(ctx, id, cmexternalmedia.ReferenceTypeCall, refID, "INCOMING", string(cmexternalmedia.EncapsulationNone), string(cmexternalmedia.TransportWebsocket), "", "server", "slin", cmexternalmedia.DirectionIn, cmexternalmedia.DirectionOut).Return(nil, errors.New("boom"))

	res, err := h.Start(ctx, nil, cmexternalmedia.ReferenceTypeCall, refID, refID, streamrelay.MediaModeJSON, streamrelay.DirectionIn, streamrelay.DirectionOut)
	if err == nil || res != nil {
		t.Errorf("expected error and nil result, got res: %v, err: %v", res, err)
	}
}

func Test_Start_confbridge(t *testing.T) {
	id := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000001")
	confbridgeID := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000002")
	conferenceID := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000004")

	tests := []struct {
		name string

		startErr error
		getErr   error
		dialErr  error

		expectStop bool
		expectErr  bool
	}{
		{name: "dial fails, the external media is stopped", dialErr: errors.New("dial failed"), expectStop: true, expectErr: true},
		{name: "start rpc fails, the possibly started external media is stopped", startErr: errors.New("timeout"), expectStop: true, expectErr: true},
		{name: "get external media fails, the registered external media is stopped", getErr: errors.New("not found"), expectStop: true, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockUtil := utilhandler.NewMockUtilHandler(mc)
			h := &streamHandler{
				utilHandler: mockUtil,
				reqHandler:  mockReq,
				dialAsterisk: func(ctx context.Context, mediaURI string) (*websocket.Conn, error) {
					return nil, tt.dialErr
				},
			}
			ctx := context.Background()

			mockUtil.EXPECT().UUIDCreate().Return(id)
			// the pull of a conference registers the external media on the confbridge,
			// so the confbridge termination can stop it: it must not use the generic start.
			mockReq.EXPECT().CallV1ConfbridgeExternalMediaStart(ctx, confbridgeID, id, "INCOMING", string(cmexternalmedia.EncapsulationNone), string(cmexternalmedia.TransportWebsocket), "", "server", "slin").
				Return(&cmconfbridge.Confbridge{}, tt.startErr)
			if tt.startErr == nil {
				mockReq.EXPECT().CallV1ExternalMediaGet(ctx, id).Return(&cmexternalmedia.ExternalMedia{ID: id, MediaURI: "ws://203.0.113.1:8088/media/x"}, tt.getErr)
			}
			if tt.expectStop {
				mockReq.EXPECT().CallV1ExternalMediaStop(gomock.Any(), id).Return(nil, nil)
			}

			res, err := h.Start(ctx, nil, cmexternalmedia.ReferenceTypeConfbridge, confbridgeID, conferenceID, streamrelay.MediaModeBinary, streamrelay.DirectionBoth, streamrelay.DirectionBoth)
			if (err != nil) != tt.expectErr {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
			}
			if tt.expectErr && res != nil {
				t.Errorf("Wrong match. expect: nil result, got: %v", res)
			}
		})
	}
}

// Test_Start_confbridge_stopUsesDetachedContext checks that the cleanup stop still runs
// when the request context is already cancelled.
func Test_Start_confbridge_stopUsesDetachedContext(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	h := &streamHandler{utilHandler: mockUtil, reqHandler: mockReq}

	id := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000001")
	confbridgeID := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000002")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	mockUtil.EXPECT().UUIDCreate().Return(id)
	mockReq.EXPECT().CallV1ConfbridgeExternalMediaStart(gomock.Any(), confbridgeID, id, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil, errors.New("context canceled"))
	mockReq.EXPECT().CallV1ExternalMediaStop(gomock.Any(), id).DoAndReturn(func(stopCtx context.Context, _ uuid.UUID) (*cmexternalmedia.ExternalMedia, error) {
		if stopCtx.Err() != nil {
			t.Errorf("Wrong match. expect: a live context for the cleanup stop, got: %v", stopCtx.Err())
		}
		return nil, nil
	})

	if _, err := h.Start(ctx, nil, cmexternalmedia.ReferenceTypeConfbridge, confbridgeID, confbridgeID, streamrelay.MediaModeJSON, streamrelay.DirectionBoth, streamrelay.DirectionBoth); err == nil {
		t.Errorf("expected an error")
	}
}

// Test_Start_startMessageReferenceID checks the reference of the start message the customer
// receives: the id the customer connected with (call id or conference id), not the
// confbridge id that is used inside to start the external media.
func Test_Start_startMessageReferenceID(t *testing.T) {
	id := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000001")
	targetID := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000002")
	customerID := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000004")

	tests := []struct {
		name string

		referenceType     cmexternalmedia.ReferenceType
		streamReferenceID uuid.UUID

		expectType streamrelay.ReferenceType
	}{
		{"call", cmexternalmedia.ReferenceTypeCall, targetID, streamrelay.ReferenceTypeCall},
		{"conference", cmexternalmedia.ReferenceTypeConfbridge, customerID, streamrelay.ReferenceTypeConference},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockUtil := utilhandler.NewMockUtilHandler(mc)

			// the asterisk side: accepts and closes at once, which ends the relay.
			astServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err == nil {
					_ = c.Close()
				}
			}))
			defer astServer.Close()

			h := &streamHandler{
				utilHandler: mockUtil,
				reqHandler:  mockReq,
				dialAsterisk: func(ctx context.Context, mediaURI string) (*websocket.Conn, error) {
					c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(astServer.URL, "http"), nil)
					return c, err
				},
			}

			mockUtil.EXPECT().UUIDCreate().Return(id)
			em := &cmexternalmedia.ExternalMedia{ID: id, MediaURI: "ws://203.0.113.1:8088/media/x"}
			if tt.referenceType == cmexternalmedia.ReferenceTypeConfbridge {
				mockReq.EXPECT().CallV1ConfbridgeExternalMediaStart(gomock.Any(), targetID, id, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&cmconfbridge.Confbridge{}, nil)
				mockReq.EXPECT().CallV1ExternalMediaGet(gomock.Any(), id).Return(em, nil)
			} else {
				mockReq.EXPECT().CallV1ExternalMediaStart(gomock.Any(), id, tt.referenceType, targetID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(em, nil)
			}
			mockReq.EXPECT().CallV1ExternalMediaStop(gomock.Any(), id).Return(nil, nil)

			// the customer side: the stream handler runs on the server end of this connection.
			done := make(chan struct{})
			custServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer func() { _ = ws.Close() }()
				defer close(done)
				_, _ = h.Start(r.Context(), ws, tt.referenceType, targetID, tt.streamReferenceID, streamrelay.MediaModeJSON, streamrelay.DirectionBoth, streamrelay.DirectionBoth)
			}))
			defer custServer.Close()

			cust, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(custServer.URL, "http"), nil)
			if err != nil {
				t.Fatalf("could not dial the customer side. err: %v", err)
			}
			defer func() { _ = cust.Close() }()

			_ = cust.SetReadDeadline(time.Now().Add(5 * time.Second))
			var start streamrelay.StartMessage
			if errRead := cust.ReadJSON(&start); errRead != nil {
				t.Fatalf("could not read the start message. err: %v", errRead)
			}

			if start.Event != streamrelay.EventStart {
				t.Fatalf("Wrong match. expect: start, got: %s", start.Event)
			}
			if start.ReferenceType != tt.expectType {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectType, start.ReferenceType)
			}
			if start.ReferenceID != tt.streamReferenceID.String() {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.streamReferenceID, start.ReferenceID)
			}

			// wait for the stream handler to finish its cleanup before the mocks are checked.
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Errorf("the stream handler did not finish")
			}
		})
	}
}

func Test_pullReferenceType(t *testing.T) {
	if pullReferenceType(cmexternalmedia.ReferenceTypeConfbridge) != streamrelay.ReferenceTypeConference {
		t.Errorf("confbridge must map to conference")
	}
	if pullReferenceType(cmexternalmedia.ReferenceTypeCall) != streamrelay.ReferenceTypeCall {
		t.Errorf("call must map to call")
	}
}

func Test_Start_noneDirectionsReachExternalMediaStart(t *testing.T) {
	tests := []struct {
		name       string
		listen     streamrelay.Direction
		speak      streamrelay.Direction
		wantListen cmexternalmedia.Direction
		wantSpeak  cmexternalmedia.Direction
	}{
		{"listen none", streamrelay.DirectionNone, streamrelay.DirectionOut, cmexternalmedia.DirectionNone, cmexternalmedia.DirectionOut},
		{"speak none", streamrelay.DirectionIn, streamrelay.DirectionNone, cmexternalmedia.DirectionIn, cmexternalmedia.DirectionNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockUtil := utilhandler.NewMockUtilHandler(mc)
			h := &streamHandler{reqHandler: mockReq, utilHandler: mockUtil}
			id := uuid.FromStringOrNil("5ca1ab1e-02f8-11ec-863a-abd78c8246c7")
			refID := uuid.FromStringOrNil("3ba00ae0-02f8-11ec-863a-abd78c8246c7")
			mockUtil.EXPECT().UUIDCreate().Return(id)
			mockReq.EXPECT().CallV1ExternalMediaStart(gomock.Any(), id, cmexternalmedia.ReferenceTypeCall, refID, "INCOMING", string(cmexternalmedia.EncapsulationNone), string(cmexternalmedia.TransportWebsocket), "", "server", "slin", tt.wantListen, tt.wantSpeak).Return(nil, errors.New("stop here"))

			if _, err := h.Start(context.Background(), nil, cmexternalmedia.ReferenceTypeCall, refID, refID, streamrelay.MediaModeJSON, tt.listen, tt.speak); err == nil {
				t.Error("expected the stub error")
			}
		})
	}
}
