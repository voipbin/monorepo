package callhandler

import (
	"context"
	"fmt"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

func Test_VolumeSet(t *testing.T) {
	id := uuid.FromStringOrNil("5a1d8a52-3b5c-4d0e-9a0e-7a3c1c9a0001")

	tests := []struct {
		name string

		rxGain float64

		responseCall       *call.Call
		responseCallReread *call.Call // the call after a failed set, nil when it is not read again
		responseSetErr     error

		expectValue string // empty when the channel is not touched
		expectError bool
	}{
		{
			name:         "divide by 4",
			rxGain:       -4,
			responseCall: &call.Call{Identity: commonidentity.Identity{ID: id}, ChannelID: "ch-1", Status: call.StatusProgressing},
			expectValue:  "-4",
		},
		{
			name:         "restore",
			rxGain:       0,
			responseCall: &call.Call{Identity: commonidentity.Identity{ID: id}, ChannelID: "ch-1", Status: call.StatusProgressing},
			expectValue:  "0",
		},
		{
			name:         "the value is rounded to an integer ratio",
			rxGain:       -3.6,
			responseCall: &call.Call{Identity: commonidentity.Identity{ID: id}, ChannelID: "ch-1", Status: call.StatusProgressing},
			expectValue:  "-4",
		},
		{
			name:         "hung up call is a success without a channel request",
			rxGain:       0,
			responseCall: &call.Call{Identity: commonidentity.Identity{ID: id}, ChannelID: "ch-1", Status: call.StatusHangup},
		},
		{
			name:         "a live call without a channel is an error: the original voice must not stay unmanaged",
			rxGain:       -4,
			responseCall: &call.Call{Identity: commonidentity.Identity{ID: id}, Status: call.StatusProgressing},
			expectError:  true,
		},
		{
			name:         "a hung up call without a channel is a success",
			rxGain:       -4,
			responseCall: &call.Call{Identity: commonidentity.Identity{ID: id}, Status: call.StatusHangup},
		},
		{
			name:               "set error and the call hung up meanwhile is a success",
			rxGain:             0,
			responseCall:       &call.Call{Identity: commonidentity.Identity{ID: id}, ChannelID: "ch-1", Status: call.StatusProgressing},
			responseCallReread: &call.Call{Identity: commonidentity.Identity{ID: id}, ChannelID: "ch-1", Status: call.StatusHangup},
			responseSetErr:     fmt.Errorf("already hungup"),
			expectValue:        "0",
		},
		{
			name:               "set error on a live call is an error",
			rxGain:             -4,
			responseCall:       &call.Call{Identity: commonidentity.Identity{ID: id}, ChannelID: "ch-1", Status: call.StatusProgressing},
			responseCallReread: &call.Call{Identity: commonidentity.Identity{ID: id}, ChannelID: "ch-1", Status: call.StatusProgressing},
			responseSetErr:     fmt.Errorf("ari error"),
			expectValue:        "-4",
			expectError:        true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)

			h := &callHandler{
				db:             mockDB,
				channelHandler: mockChannel,
			}
			ctx := context.Background()

			mockDB.EXPECT().CallGet(ctx, id).Return(tt.responseCall, nil)
			if tt.expectValue != "" {
				mockChannel.EXPECT().VariableSet(ctx, tt.responseCall.ChannelID, "VOLUME(RX)", tt.expectValue).Return(tt.responseSetErr)
				if tt.responseSetErr != nil {
					mockDB.EXPECT().CallGet(ctx, id).Return(tt.responseCallReread, nil)
				}
			}

			err := h.VolumeSet(ctx, id, tt.rxGain)
			if tt.expectError && err == nil {
				t.Errorf("Wrong match. expect: error, got: nil")
			} else if !tt.expectError && err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_VolumeSet_get_error(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	h := &callHandler{db: mockDB}
	ctx := context.Background()
	id := uuid.FromStringOrNil("5a1d8a52-3b5c-4d0e-9a0e-7a3c1c9a0002")

	mockDB.EXPECT().CallGet(ctx, id).Return(nil, fmt.Errorf("not found"))

	if err := h.VolumeSet(ctx, id, -4); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}
