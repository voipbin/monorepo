package pipecatcallhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	"go.uber.org/mock/gomock"

	"monorepo/bin-pipecat-manager/models/pipecatcall"
)

func Test_RunnerWebsocketHandleOutput_cancelsVoiceSession(t *testing.T) {
	tests := []struct {
		name string

		asteriskStreamingID uuid.UUID
		expectCancelled     bool
	}{
		{
			name:                "voice session is cancelled when the output websocket ends",
			asteriskStreamingID: uuid.FromStringOrNil("a1b2c3d4-3001-4000-8000-000000000001"),
			expectCancelled:     true,
		},
		{
			name:                "chat or task session is left as it is",
			asteriskStreamingID: uuid.Nil,
			expectCancelled:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			env := newOutputTestEnv(mc)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			se, _ := env.h.SessionGet(env.id)
			se.Ctx = ctx
			se.Cancel = cancel
			se.AsteriskStreamingID = tt.asteriskStreamingID

			conn := newRunnerTestConn(t)
			env.expectConnected(conn)
			env.mockWS.EXPECT().ReadMessage(conn).Return(0, nil, errors.New("runner gone"))

			if err := env.h.RunnerWebsocketHandleOutput(env.id, runnerTestGinContext(env.id, "output")); err != nil {
				t.Fatalf("expected nil, got: %v", err)
			}

			if got := ctx.Err() != nil; got != tt.expectCancelled {
				t.Errorf("Wrong cancelled state. expect: %v, got: %v", tt.expectCancelled, got)
			}
		})
	}
}

func Test_RunnerWebsocketHandleInput_cancelsVoiceSession(t *testing.T) {
	tests := []struct {
		name string

		asteriskStreamingID uuid.UUID
		expectCancelled     bool
	}{
		{name: "voice session", asteriskStreamingID: uuid.FromStringOrNil("a1b2c3d4-3001-4000-8000-000000000002"), expectCancelled: true},
		{name: "chat or task session", asteriskStreamingID: uuid.Nil, expectCancelled: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			env := newOutputTestEnv(mc)
			mockPF := NewMockPipecatframeHandler(mc)
			env.h.pipecatframeHandler = mockPF

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			se, _ := env.h.SessionGet(env.id)
			se.Ctx = ctx
			se.Cancel = cancel
			se.AsteriskStreamingID = tt.asteriskStreamingID

			conn := newRunnerTestConn(t)
			env.mockWS.EXPECT().Upgrade(gomock.Any(), gomock.Any(), gomock.Any()).Return(conn, nil)
			// the receiver goroutine reads once and ends; the sender returns as the writes fail.
			env.mockWS.EXPECT().ReadMessage(conn).Return(0, nil, errors.New("closed")).AnyTimes()
			mockPF.EXPECT().RunSender(se, conn).Do(func(_ *pipecatcall.Session, _ *websocket.Conn) {})

			if err := env.h.RunnerWebsocketHandleInput(env.id, runnerTestGinContext(env.id, "input")); err != nil {
				t.Fatalf("expected nil, got: %v", err)
			}

			if got := ctx.Err() != nil; got != tt.expectCancelled {
				t.Errorf("Wrong cancelled state. expect: %v, got: %v", tt.expectCancelled, got)
			}
		})
	}
}
