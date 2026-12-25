package aihandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/pkg/dbhandler"
)

// Test_vadConfigRejection_is400 verifies that create and update answer an
// invalid VAD value as an invalid argument with a reason, without any write.
func Test_vadConfigRejection_is400(t *testing.T) {
	confidence := 1.5
	vad := &ai.VADConfig{Confidence: &confidence}

	calls := map[string]func(h *aiHandler) error{
		"create": func(h *aiHandler) error {
			_, err := h.Create(context.Background(), uuid.Nil, "n", "d", ai.TypeNormal, ai.EngineModelOpenaiGPT5, nil, "", "", nil, uuid.Nil, "", ai.TTSTypeNone, "", ai.STTTypeNone, "", nil, vad, false, false)
			return err
		},
		"update": func(h *aiHandler) error {
			_, err := h.Update(context.Background(), uuid.Nil, "n", "d", ai.TypeNormal, ai.EngineModelOpenaiGPT5, nil, nil, "", nil, uuid.Nil, "", ai.TTSTypeNone, "", ai.STTTypeNone, "", nil, vad, false, false)
			return err
		},
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			err := call(&aiHandler{db: dbhandler.NewMockDBHandler(mc)})

			var ve *cerrors.VoipbinError
			if !errors.As(err, &ve) || ve.Status != cerrors.StatusInvalidArgument || ve.Reason != "INVALID_VAD_CONFIG" {
				t.Errorf("error = %v", err)
			}
		})
	}
}
