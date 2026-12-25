package pipecatcallhandler

import (
	"context"
	"testing"

	amai "monorepo/bin-ai-manager/models/ai"
	amaicall "monorepo/bin-ai-manager/models/aicall"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-pipecat-manager/models/pipecatcall"
	"monorepo/bin-pipecat-manager/pkg/toolhandler"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	gomock "go.uber.org/mock/gomock"
)

// Test_runnerStartScript_vadSettings verifies that the VAD settings of the
// aicall reach the python runner.
func Test_runnerStartScript_vadSettings(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockTool := toolhandler.NewMockToolHandler(mc)
	mockPython := NewMockPythonRunner(mc)
	h := &pipecatcallHandler{requestHandler: mockReq, toolHandler: mockTool, pythonRunner: mockPython}

	aicallID := uuid.FromStringOrNil("9b000000-0000-0000-0000-000000000001")
	assistanceID := uuid.FromStringOrNil("9b000000-0000-0000-0000-000000000002")
	pc := &pipecatcall.Pipecatcall{
		Identity:      commonidentity.Identity{ID: uuid.FromStringOrNil("9b000000-0000-0000-0000-000000000003")},
		ReferenceType: pipecatcall.ReferenceTypeAICall,
		ReferenceID:   aicallID,
	}

	confidence := 0.5
	vad := &amai.VADConfig{Confidence: &confidence}
	mockReq.EXPECT().AIV1AIcallGet(gomock.Any(), aicallID).Return(&amaicall.AIcall{
		Identity:           commonidentity.Identity{ID: aicallID},
		AssistanceType:     amaicall.AssistanceTypeAI,
		AssistanceID:       assistanceID,
		AIVADConfig:        vad,
		AISmartTurnEnabled: true,
	}, nil)
	mockReq.EXPECT().AIV1AIGet(gomock.Any(), assistanceID).Return(nil, errors.New("not needed"))

	mockPython.EXPECT().Start(
		gomock.Any(), pc.ID, gomock.Any(), gomock.Any(), gomock.Any(),
		gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		gomock.Any(), gomock.Any(), vad, true, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(nil)

	se := &pipecatcall.Session{Ctx: context.Background(), LLMRunnerType: "openai.gpt-5"}
	if err := h.runnerStartScript(pc, se); err != nil {
		t.Fatalf("runnerStartScript() error = %v", err)
	}
}
