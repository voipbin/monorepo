package subscribehandler

import (
	"context"
	"monorepo/bin-ai-manager/pkg/aicallhandler"
	"monorepo/bin-ai-manager/pkg/messagehandler"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	pmpipecatcall "monorepo/bin-pipecat-manager/models/pipecatcall"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"
)

func Test_processEventPMPipecatcallInitialized(t *testing.T) {

	tests := []struct {
		name  string
		event *sock.Event

		expectedEvent *pmpipecatcall.Pipecatcall
	}{
		{
			name: "normal",

			event: &sock.Event{
				Publisher: "pipecat-manager",
				Type:      pmpipecatcall.EventTypeInitialized,
				DataType:  "application/json",
				Data:      []byte(`{"id":"cbfc5f0e-cb5c-11f0-80f1-23452c78fe7c"}`),
			},

			expectedEvent: &pmpipecatcall.Pipecatcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("cbfc5f0e-cb5c-11f0-80f1-23452c78fe7c"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			mockAIcall := aicallhandler.NewMockAIcallHandler(mc)

			h := subscribeHandler{
				sockHandler:   mockSock,
				aicallHandler: mockAIcall,
			}

			mockAIcall.EXPECT().EventPMPipecatcallInitialized(gomock.Any(), tt.expectedEvent)

			h.processEvent(tt.event)

			time.Sleep(100 * time.Millisecond)
		})
	}
}

func Test_processEventPMPipecatcallTerminated(t *testing.T) {

	tests := []struct {
		name  string
		event *sock.Event

		expectedEvent *pmpipecatcall.Pipecatcall
	}{
		{
			name: "normal",

			event: &sock.Event{
				Publisher: "pipecat-manager",
				Type:      pmpipecatcall.EventTypePipecatcallTerminated,
				DataType:  "application/json",
				Data:      []byte(`{"id":"d1ea9b4c-cb5c-11f0-b1c4-3744a2c2f8a6"}`),
			},

			expectedEvent: &pmpipecatcall.Pipecatcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("d1ea9b4c-cb5c-11f0-b1c4-3744a2c2f8a6"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)
			mockAIcall := aicallhandler.NewMockAIcallHandler(mc)

			h := subscribeHandler{
				sockHandler:    mockSock,
				messageHandler: mockMessage,
				aicallHandler:  mockAIcall,
			}

			// the voice aicall handler runs detached, so wait for it before the controller finishes.
			done := make(chan struct{})
			mockAIcall.EXPECT().EventPMPipecatcallTerminated(gomock.Any(), tt.expectedEvent).Do(func(_ context.Context, _ *pmpipecatcall.Pipecatcall) { close(done) })
			mockMessage.EXPECT().EventPMPipecatcallTerminated(gomock.Any(), tt.expectedEvent).Return(nil)

			if err := h.processEventPMPipecatcallTerminated(context.Background(), tt.event); err != nil {
				t.Errorf("Wrong match. expected: ok, got: %v", err)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("the voice aicall handler was not called")
			}
		})
	}
}
