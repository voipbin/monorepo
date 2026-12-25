package aicallhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/pkg/dbhandler"
)

// Test_Create_vadSettings verifies that the VAD settings stored on the AI are
// frozen into the aicall, which the pipecat runner reads.
func Test_Create_vadSettings(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	h := &aicallHandler{db: mockDB, utilHandler: mockUtil}

	confidence := 0.5
	c := &ai.AI{VADConfig: &ai.VADConfig{Confidence: &confidence}, SmartTurnEnabled: true}

	var got *aicall.AIcall
	stop := errors.New("stop after the write")
	mockUtil.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil("9a000000-0000-0000-0000-000000000001"))
	mockDB.EXPECT().AIcallCreate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, a *aicall.AIcall) error {
		got = a
		return stop
	})

	_, err := h.Create(context.Background(), uuid.Nil, c, aicall.AssistanceTypeAI, uuid.Nil, uuid.Nil, aicall.ReferenceTypeCall, uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil, nil, nil)
	if !errors.Is(err, stop) {
		t.Fatalf("Create() error = %v", err)
	}
	if got.AIVADConfig != c.VADConfig || !got.AISmartTurnEnabled {
		t.Errorf("aicall vad: %v, smart turn: %v", got.AIVADConfig, got.AISmartTurnEnabled)
	}
}
