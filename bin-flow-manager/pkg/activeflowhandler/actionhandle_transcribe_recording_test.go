package activeflowhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	cmcall "monorepo/bin-call-manager/models/call"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
)

// a recording whose transcription cannot be started does not stop the others.
func Test_actionHandleTranscribeRecording_continuesAfterAFailure(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &activeflowHandler{reqHandler: mockReq}
	ctx := context.Background()

	callID := uuid.FromStringOrNil("66e928da-9b42-11eb-8da0-3783064961f6")
	first := uuid.FromStringOrNil("01e4c8a0-82a3-11ed-b30e-8f633f969f44")
	second := uuid.FromStringOrNil("021e88e2-82a3-11ed-a3de-fba809f8b728")
	startErr := errors.New("start failed")
	af := &activeflow.Activeflow{
		Identity:      commonidentity.Identity{CustomerID: uuid.FromStringOrNil("321089b0-8795-11ec-907f-0bae67409ef6")},
		ReferenceType: activeflow.ReferenceTypeCall,
		ReferenceID:   callID,
		CurrentAction: action.Action{
			Type:   action.TypeTranscribeRecording,
			Option: map[string]any{"language": "en-US"},
		},
	}

	mockReq.EXPECT().CallV1CallGet(ctx, callID).Return(&cmcall.Call{RecordingIDs: []uuid.UUID{first, second}}, nil)
	expect := func(recordingID uuid.UUID) *gomock.Call {
		return mockReq.EXPECT().TranscribeV1TranscribeStartAsync(ctx, uuid.Nil, af.CustomerID, af.ID, uuid.Nil,
			tmtranscribe.ReferenceTypeRecording, recordingID, "en-US", tmtranscribe.DirectionBoth, tmtranscribe.Provider(""), 30000)
	}
	expect(first).Return(nil, startErr)
	expect(second).Return(&tmtranscribe.Transcribe{}, nil)

	if err := h.actionHandleTranscribeRecording(ctx, af); !errors.Is(err, startErr) {
		t.Errorf("Wrong match. expect: the start error, got: %v", err)
	}
}
