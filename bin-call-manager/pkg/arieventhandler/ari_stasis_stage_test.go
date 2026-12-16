package arieventhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/pkg/callhandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/confbridgehandler"
)

// VOIP-1794: the top level stages of call_manager_stasis_start_stage_seconds that EventHandlerStasisStart observes.

func stageSnapshot(t *testing.T) map[string]uint64 {
	t.Helper()

	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("Could not gather the metrics. err: %v", err)
	}

	res := map[string]uint64{}
	for _, family := range families {
		if family.GetName() != "call_manager_stasis_start_stage_seconds" {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "stage" {
					res[label.GetValue()] = metric.GetHistogram().GetSampleCount()
				}
			}
		}
	}

	return res
}

func Test_EventHandlerStasisStart_stages(t *testing.T) {
	errTest := errors.New("test error")

	callCh := &channel.Channel{ID: "ch-1", StasisData: map[channel.StasisDataType]string{channel.StasisDataTypeContextType: string(channel.ContextTypeCall)}}
	confCh := &channel.Channel{ID: "ch-1", StasisData: map[channel.StasisDataType]string{channel.StasisDataTypeContextType: string(channel.ContextTypeConference)}}
	otherCh := &channel.Channel{ID: "ch-1", StasisData: map[channel.StasisDataType]string{channel.StasisDataTypeContextType: "no-such-type"}}

	tests := []struct {
		name string

		getErr       error
		updateResp   *channel.Channel
		updateErr    error
		handlerErr   error
		hangingUpErr error // the error of the channel hangup after a context handler failure

		expectStages map[string]uint64
		expectErr    bool
	}{
		{
			name:         "call context",
			updateResp:   callCh,
			expectStages: map[string]uint64{"channel_get": 1, "channel_update": 1, "context_start": 1},
		},
		{
			name:         "conference context",
			updateResp:   confCh,
			expectStages: map[string]uint64{"channel_get": 1, "channel_update": 1, "context_start": 1},
		},
		{
			name:         "channel is not in the database",
			getErr:       errTest,
			expectStages: map[string]uint64{"channel_get": 1, "error_hangup": 1},
			expectErr:    true,
		},
		{
			name:         "channel update fails",
			updateErr:    errTest,
			expectStages: map[string]uint64{"channel_get": 1, "channel_update": 1, "error_hangup": 1},
			expectErr:    true,
		},
		{
			name:         "context handler fails, the hangup succeeds",
			updateResp:   callCh,
			handlerErr:   errTest,
			expectStages: map[string]uint64{"channel_get": 1, "channel_update": 1, "context_start": 1, "error_hangup": 1},
			expectErr:    true,
		},
		{
			name:         "context handler fails, the hangup fails and the fail-safe request is one error_hangup",
			updateResp:   callCh,
			handlerErr:   errTest,
			hangingUpErr: errTest,
			expectStages: map[string]uint64{"channel_get": 1, "channel_update": 1, "context_start": 1, "error_hangup": 1},
			expectErr:    true,
		},
		{
			name:         "context type without a handler makes no context_start observation",
			updateResp:   otherCh,
			expectStages: map[string]uint64{"channel_get": 1, "channel_update": 1, "error_hangup": 1},
			expectErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockCall := callhandler.NewMockCallHandler(mc)
			mockConf := confbridgehandler.NewMockConfbridgeHandler(mc)

			h := &eventHandler{
				channelHandler:    mockChannel,
				callHandler:       mockCall,
				confbridgeHandler: mockConf,
			}

			ctx := context.Background()
			e := &ari.StasisStart{Event: ari.Event{AsteriskID: "ast-1"}, Channel: ari.Channel{ID: "ch-1"}}

			switch {
			case tt.getErr != nil:
				mockChannel.EXPECT().Get(ctx, "ch-1").Return(nil, tt.getErr)
				mockChannel.EXPECT().HangingUpWithAsteriskID(ctx, "ast-1", "ch-1", ari.ChannelCauseInterworking).Return(nil)

			case tt.updateErr != nil:
				mockChannel.EXPECT().Get(ctx, "ch-1").Return(&channel.Channel{ID: "ch-1"}, nil)
				mockChannel.EXPECT().ARIStasisStart(ctx, e).Return(nil, tt.updateErr)
				mockChannel.EXPECT().HangingUpWithAsteriskID(ctx, "ast-1", "ch-1", ari.ChannelCauseInterworking).Return(nil)

			default:
				mockChannel.EXPECT().Get(ctx, "ch-1").Return(&channel.Channel{ID: "ch-1"}, nil)
				mockChannel.EXPECT().ARIStasisStart(ctx, e).Return(tt.updateResp, nil)

				switch tt.updateResp {
				case callCh:
					mockCall.EXPECT().ARIStasisStart(ctx, tt.updateResp).Return(tt.handlerErr)
				case confCh:
					mockConf.EXPECT().ARIStasisStart(ctx, tt.updateResp).Return(tt.handlerErr)
				}

				if tt.expectErr {
					mockChannel.EXPECT().HangingUp(ctx, "ch-1", ari.ChannelCauseNoRouteDestination).Return(nil, tt.hangingUpErr)
					if tt.hangingUpErr != nil {
						mockChannel.EXPECT().HangingUpWithAsteriskID(ctx, "ast-1", "ch-1", ari.ChannelCauseNoRouteDestination).Return(nil)
					}
				}
			}

			before := stageSnapshot(t)

			err := h.EventHandlerStasisStart(ctx, e)
			if (err != nil) != tt.expectErr {
				t.Errorf("Wrong match. expect err: %v, got: %v", tt.expectErr, err)
			}

			after := stageSnapshot(t)
			got := map[string]uint64{}
			for stage, count := range after {
				if delta := count - before[stage]; delta != 0 {
					got[stage] = delta
				}
			}

			if len(got) != len(tt.expectStages) {
				t.Fatalf("Wrong match.\nexpect: %v\ngot:    %v", tt.expectStages, got)
			}
			for stage, count := range tt.expectStages {
				if got[stage] != count {
					t.Errorf("Wrong match.\nexpect: %v\ngot:    %v", tt.expectStages, got)
				}
			}
		})
	}
}
