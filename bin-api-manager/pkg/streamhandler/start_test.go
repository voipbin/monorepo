package streamhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	"go.uber.org/mock/gomock"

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

	res, err := h.Start(ctx, nil, cmexternalmedia.ReferenceTypeCall, refID, streamrelay.MediaModeJSON, streamrelay.DirectionIn, streamrelay.DirectionOut)
	if err == nil || res != nil {
		t.Errorf("expected error and nil result, got res: %v, err: %v", res, err)
	}
}

func Test_Start_dialFailsStopsExternalMedia(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	h := &streamHandler{
		utilHandler: mockUtil,
		reqHandler:  mockReq,
		dialAsterisk: func(ctx context.Context, mediaURI string) (*websocket.Conn, error) {
			return nil, errors.New("dial failed")
		},
	}

	ctx := context.Background()
	id := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000001")
	refID := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000002")
	emID := uuid.FromStringOrNil("a1b2c3d4-0000-4000-8000-000000000003")

	mockUtil.EXPECT().UUIDCreate().Return(id)
	mockReq.EXPECT().CallV1ExternalMediaStart(ctx, id, cmexternalmedia.ReferenceTypeConfbridge, refID, "INCOMING", gomock.Any(), gomock.Any(), "", "server", "slin", cmexternalmedia.DirectionBoth, cmexternalmedia.DirectionBoth).
		Return(&cmexternalmedia.ExternalMedia{ID: emID, MediaURI: "ws://203.0.113.1:8088/media/x"}, nil)
	mockReq.EXPECT().CallV1ExternalMediaStop(gomock.Any(), emID).Return(nil, nil)

	res, err := h.Start(ctx, nil, cmexternalmedia.ReferenceTypeConfbridge, refID, streamrelay.MediaModeBinary, streamrelay.DirectionBoth, streamrelay.DirectionBoth)
	if err == nil || res != nil {
		t.Errorf("expected error and nil result, got res: %v, err: %v", res, err)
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

			if _, err := h.Start(context.Background(), nil, cmexternalmedia.ReferenceTypeCall, refID, streamrelay.MediaModeJSON, tt.listen, tt.speak); err == nil {
				t.Error("expected the stub error")
			}
		})
	}
}
