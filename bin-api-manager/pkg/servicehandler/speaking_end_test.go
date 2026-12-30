package servicehandler

import (
	"context"
	"errors"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/dbhandler"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	tmspeaking "monorepo/bin-tts-manager/models/speaking"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

// A stop whose instance does not answer is ended through the shared queue.
func Test_SpeakingStop_instanceGone(t *testing.T) {
	customerID := uuid.Must(uuid.NewV4())
	id := uuid.Must(uuid.NewV4())
	agent := auth.NewAgentIdentity(&amagent.Agent{
		Identity:   commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: customerID},
		Permission: amagent.PermissionCustomerAdmin,
	})
	errStop := errors.New("no response")

	tests := []struct {
		name      string
		podID     string
		endErr    error
		expectErr error
	}{
		{name: "ended through the shared queue", podID: "tts-pod-1"},
		{name: "no instance recorded", podID: ""},
		{name: "both fail", podID: "tts-pod-1", endErr: errors.New("end failed"), expectErr: errStop},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq, dbHandler: dbhandler.NewMockDBHandler(mc)}
			ctx := context.Background()

			spk := &tmspeaking.Speaking{Identity: commonidentity.Identity{ID: id, CustomerID: customerID}, PodID: tt.podID}
			mockReq.EXPECT().TTSV1SpeakingGet(ctx, id).Return(spk, nil)
			mockReq.EXPECT().TTSV1SpeakingStop(ctx, tt.podID, id).Return(nil, errStop)
			mockReq.EXPECT().TTSV1SpeakingEnd(ctx, id).Return(spk, tt.endErr)

			res, err := h.SpeakingStop(ctx, agent, id)
			if !errors.Is(err, tt.expectErr) || (tt.expectErr == nil) != (res != nil) {
				t.Errorf("Wrong result. res: %v, err: %v", res, err)
			}
		})
	}
}
