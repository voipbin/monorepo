package callhandler

import (
	"context"
	"fmt"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	fmaction "monorepo/bin-flow-manager/models/action"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/streamrelay"
)

func Test_parseMediaStreamStartOption(t *testing.T) {
	tests := []struct {
		name    string
		option  fmaction.OptionMediaStreamStart
		wantErr bool

		wantMediaMode       streamrelay.MediaMode
		wantDirectionListen streamrelay.Direction
		wantDirectionSpeak  streamrelay.Direction
	}{
		{
			name:                "defaults",
			option:              fmaction.OptionMediaStreamStart{URL: "wss://example.com/stream"},
			wantMediaMode:       streamrelay.MediaModeJSON,
			wantDirectionListen: streamrelay.DirectionIn,
			wantDirectionSpeak:  streamrelay.DirectionOut,
		},
		{
			name: "explicit binary and both none rejected",
			option: fmaction.OptionMediaStreamStart{
				URL:             "wss://example.com/stream",
				MediaMode:       "binary",
				DirectionListen: "none",
				DirectionSpeak:  "none",
			},
			wantErr: true,
		},
		{
			name: "explicit values",
			option: fmaction.OptionMediaStreamStart{
				URL:             "wss://example.com/stream",
				MediaMode:       "binary",
				DirectionListen: "both",
				DirectionSpeak:  "none",
			},
			wantMediaMode:       streamrelay.MediaModeBinary,
			wantDirectionListen: streamrelay.DirectionBoth,
			wantDirectionSpeak:  streamrelay.DirectionNone,
		},
		{
			name:    "invalid url scheme",
			option:  fmaction.OptionMediaStreamStart{URL: "ws://example.com/stream"},
			wantErr: true,
		},
		{
			name:    "invalid url ssrf",
			option:  fmaction.OptionMediaStreamStart{URL: "wss://127.0.0.1/stream"},
			wantErr: true,
		},
		{
			name:    "invalid media_mode",
			option:  fmaction.OptionMediaStreamStart{URL: "wss://example.com/stream", MediaMode: "bogus"},
			wantErr: true,
		},
		{
			name:    "invalid direction",
			option:  fmaction.OptionMediaStreamStart{URL: "wss://example.com/stream", DirectionListen: "bogus"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMediaStreamStartOption(tt.option)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.mediaMode != tt.wantMediaMode || got.directionListen != tt.wantDirectionListen || got.directionSpeak != tt.wantDirectionSpeak {
				t.Fatalf("unexpected config: %+v", got)
			}
		})
	}
}

func Test_actionExecuteMediaStreamStart_invalidOption(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	h := &callHandler{}

	c := &call.Call{
		Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("3ba00ae0-02f8-11ec-863a-abd78c8246c5")},
		Action: fmaction.Action{
			Type: fmaction.TypeMediaStreamStart,
			Option: map[string]any{
				"url": "ws://not-wss.example.com", // wrong scheme
			},
		},
	}

	if err := h.actionExecuteMediaStreamStart(context.Background(), c); err == nil {
		t.Fatal("expected an error for an invalid option, got nil")
	}
}

func Test_actionExecuteMediaStreamStart_limitReached(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)

	h := &callHandler{db: mockDB}

	callID := uuid.FromStringOrNil("3ba00ae0-02f8-11ec-863a-abd78c8246c6")
	existing := &call.Call{
		Identity:         commonidentity.Identity{ID: callID},
		ExternalMediaIDs: []uuid.UUID{uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())},
	}
	c := &call.Call{
		Identity: commonidentity.Identity{ID: callID},
		Action: fmaction.Action{
			Type:   fmaction.TypeMediaStreamStart,
			Option: map[string]any{"url": "wss://example.com/stream"},
		},
	}

	mockDB.EXPECT().CallGet(context.Background(), callID).Return(existing, nil)

	if err := h.actionExecuteMediaStreamStart(context.Background(), c); err == nil {
		t.Fatal("expected a limit-reached error, got nil")
	}
}

func Test_actionExecuteMediaStreamStart_success_movesFlowOnAndRunsSetupInBackground(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	mockReq := requesthandler.NewMockRequestHandler(mc)

	dialed := make(chan struct{}, 1)

	h := &callHandler{
		db:          mockDB,
		reqHandler:  mockReq,
		utilHandler: utilhandler.NewUtilHandler(),
		mediaStreamDialCustomer: func(ctx context.Context, rawURL string) (*websocket.Conn, error) {
			dialed <- struct{}{}
			// fail fast and hermetically: no external media or asterisk mock call should follow.
			return nil, fmt.Errorf("simulated dial failure, no real network used")
		},
	}

	callID := uuid.FromStringOrNil("3ba00ae0-02f8-11ec-863a-abd78c8246c7")
	c := &call.Call{
		Identity: commonidentity.Identity{ID: callID},
		Action: fmaction.Action{
			Type:   fmaction.TypeMediaStreamStart,
			Option: map[string]any{"url": "wss://example.com/stream"},
		},
	}

	mockDB.EXPECT().CallGet(context.Background(), callID).Return(c, nil)
	mockReq.EXPECT().CallV1CallActionNext(context.Background(), callID, false).Return(nil)

	if err := h.actionExecuteMediaStreamStart(context.Background(), c); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	select {
	case <-dialed:
	case <-time.After(2 * time.Second):
		t.Fatal("the background setup never called the customer dialer")
	}
}
