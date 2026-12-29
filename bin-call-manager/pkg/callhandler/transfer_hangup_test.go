package callhandler

import (
	"context"
	"errors"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/pkg/bridgehandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

func Test_Hangup_transfer(t *testing.T) {
	idA := uuid.FromStringOrNil("a0000000-0000-0000-0000-000000000001") // the transferer
	idB := uuid.FromStringOrNil("b0000000-0000-0000-0000-000000000001") // the original other party
	idC := uuid.FromStringOrNil("c0000000-0000-0000-0000-000000000001") // the transfer target
	idP := uuid.FromStringOrNil("d0000000-0000-0000-0000-000000000001") // a chained call outside the confbridge
	confbridgeID := uuid.FromStringOrNil("e0000000-0000-0000-0000-000000000001")
	flowID := uuid.FromStringOrNil("f0000000-0000-0000-0000-000000000001")
	otherFlowID := uuid.FromStringOrNil("f0000000-0000-0000-0000-000000000002")

	mark := func(transferType string) map[call.DataType]string {
		return map[call.DataType]string{
			call.DataType("transfer_type"):          transferType,
			call.DataType("transfer_confbridge_id"): confbridgeID.String(),
			call.DataType("transfer_flow_id"):       flowID.String(),
		}
	}
	participant := func(id uuid.UUID, status call.Status, flow uuid.UUID) *call.Call {
		return &call.Call{
			Identity: commonidentity.Identity{ID: id},
			Status:   status,
			FlowID:   flow,
		}
	}
	connect := func(ids ...uuid.UUID) *confbridge.Confbridge {
		res := &confbridge.Confbridge{
			Identity:       commonidentity.Identity{ID: confbridgeID},
			Type:           confbridge.TypeConnect,
			ChannelCallIDs: map[string]uuid.UUID{},
		}
		for _, id := range ids {
			res.ChannelCallIDs["channel-"+id.String()] = id
		}
		return res
	}
	b := participant(idB, call.StatusProgressing, uuid.Nil)
	c := participant(idC, call.StatusProgressing, flowID)

	tests := []struct {
		name string

		data          map[call.DataType]string
		chained       []uuid.UUID
		errCall       error
		confbridge    *confbridge.Confbridge
		errConfbridge error
		participants  []*call.Call
		errCalls      map[uuid.UUID]error

		expectHangup []uuid.UUID
	}{
		{
			name:         "not a transferer",
			data:         map[call.DataType]string{},
			chained:      []uuid.UUID{idB, idC},
			expectHangup: []uuid.UUID{idB, idC},
		},
		{
			name:         "blind transfer keeps the other party",
			data:         mark("blind"),
			chained:      []uuid.UUID{idB},
			confbridge:   connect(idA, idB),
			participants: []*call.Call{b},
		},
		{
			name:         "attended transfer keeps the other party when the target is in the confbridge",
			data:         mark("attended"),
			chained:      []uuid.UUID{idB},
			confbridge:   connect(idA, idB, idC),
			participants: []*call.Call{b, c},
		},
		{
			name:         "attended transfer without the target in the confbridge",
			data:         mark("attended"),
			chained:      []uuid.UUID{idB},
			confbridge:   connect(idA, idB),
			participants: []*call.Call{b},
			expectHangup: []uuid.UUID{idB},
		},
		{
			name:         "attended transfer whose target is not answered",
			data:         mark("attended"),
			chained:      []uuid.UUID{idB},
			confbridge:   connect(idA, idB, idC),
			participants: []*call.Call{b, participant(idC, call.StatusRinging, flowID)},
			expectHangup: []uuid.UUID{idB},
		},
		{
			name:         "attended mark of another transfer",
			data:         mark("attended"),
			chained:      []uuid.UUID{idB},
			confbridge:   connect(idA, idB, idC),
			participants: []*call.Call{b, participant(idC, call.StatusProgressing, otherFlowID)},
			expectHangup: []uuid.UUID{idB},
		},
		{
			name:         "a chained call outside the confbridge is hung up",
			data:         mark("blind"),
			chained:      []uuid.UUID{idB, idP},
			confbridge:   connect(idA, idB),
			participants: []*call.Call{b},
			expectHangup: []uuid.UUID{idP},
		},
		{
			name:         "a chained call in the confbridge which is not answered is hung up",
			data:         mark("blind"),
			chained:      []uuid.UUID{idB},
			confbridge:   connect(idA, idB),
			participants: []*call.Call{participant(idB, call.StatusTerminating, uuid.Nil)},
			expectHangup: []uuid.UUID{idB},
		},
		{
			name:          "conference confbridge",
			data:          mark("blind"),
			chained:       []uuid.UUID{idB},
			confbridge:    &confbridge.Confbridge{Type: confbridge.TypeConference},
			expectHangup:  []uuid.UUID{idB},
			errConfbridge: nil,
		},
		{
			name:         "the call can not be read",
			data:         mark("blind"),
			chained:      []uuid.UUID{idB},
			errCall:      errors.New("db error"),
			expectHangup: []uuid.UUID{idB},
		},
		{
			name:          "the confbridge can not be read",
			data:          mark("blind"),
			chained:       []uuid.UUID{idB},
			errConfbridge: errors.New("db error"),
			expectHangup:  []uuid.UUID{idB},
		},
		{
			name:         "a participant can not be read",
			data:         mark("blind"),
			chained:      []uuid.UUID{idB},
			confbridge:   connect(idA, idB),
			errCalls:     map[uuid.UUID]error{idB: errors.New("db error")},
			expectHangup: []uuid.UUID{idB},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)

			h := &callHandler{
				reqHandler:     mockReq,
				db:             mockDB,
				notifyHandler:  mockNotify,
				channelHandler: mockChannel,
				bridgeHandler:  mockBridge,
			}
			ctx := context.Background()

			cn := &channel.Channel{ID: "channel-a", HangupCause: ari.ChannelCauseNormalClearing}
			// the cached call does not have the mark: the decision has to read the database.
			cached := &call.Call{
				Identity:       commonidentity.Identity{ID: idA},
				ChannelID:      cn.ID,
				Status:         call.StatusHangup,
				ChainedCallIDs: tt.chained,
			}
			stored := *cached
			stored.Data = tt.data

			read := *cached
			read.Status = call.StatusProgressing
			mockDB.EXPECT().CallGetByChannelID(ctx, cn.ID).Return(&read, nil)
			mockBridge.EXPECT().Destroy(ctx, "").Return(nil)
			mockDB.EXPECT().CallSetHangupIfChannel(ctx, idA, cn.ID, call.HangupReasonNormal, call.HangupByRemote).Return(true, nil)
			mockDB.EXPECT().CallGet(ctx, idA).Return(cached, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), call.EventTypeCallHangup, gomock.Any())
			mockReq.EXPECT().FlowV1ActiveflowStop(ctx, gomock.Any()).Return(&fmactiveflow.Activeflow{}, nil)

			if tt.errCall != nil {
				mockDB.EXPECT().CallGetFromDB(ctx, idA).Return(nil, tt.errCall)
			} else {
				mockDB.EXPECT().CallGetFromDB(ctx, idA).Return(&stored, nil)
			}
			if tt.confbridge != nil || tt.errConfbridge != nil {
				mockDB.EXPECT().ConfbridgeGetFromDB(ctx, confbridgeID).Return(tt.confbridge, tt.errConfbridge)
			}
			for _, p := range tt.participants {
				mockDB.EXPECT().CallGetFromDB(ctx, p.ID).Return(p, nil).MaxTimes(1)
			}
			for id, err := range tt.errCalls {
				mockDB.EXPECT().CallGetFromDB(ctx, id).Return(nil, err)
			}

			// the chained calls which are hung up. a call which is terminating already needs no further request.
			for _, id := range tt.expectHangup {
				mockDB.EXPECT().CallGet(ctx, id).Return(&call.Call{Identity: commonidentity.Identity{ID: id}, Status: call.StatusTerminating}, nil)
			}

			if _, err := h.Hangup(ctx, cn); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}
