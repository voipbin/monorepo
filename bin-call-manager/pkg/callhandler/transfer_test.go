package callhandler

import (
	"context"
	"errors"
	"reflect"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/confbridge"
)

func Test_TransferMarkSet(t *testing.T) {
	confbridgeID := uuid.FromStringOrNil("e0000000-0000-0000-0000-000000000001")
	flowID := uuid.FromStringOrNil("f0000000-0000-0000-0000-000000000001")
	id := testPartCallID

	mark := map[call.DataType]string{
		call.DataTypeTransferType:         "blind",
		call.DataTypeTransferConfbridgeID: confbridgeID.String(),
		call.DataTypeTransferFlowID:       flowID.String(),
	}
	withOther := map[call.DataType]string{call.DataTypeEarlyExecution: "true"}
	for k, v := range mark {
		withOther[k] = v
	}

	tests := []struct {
		name string

		data map[call.DataType]string
		mark call.TransferMark

		expectData map[call.DataType]string
	}{
		{
			name:       "set on a call without data",
			mark:       call.TransferMark{Type: call.TransferTypeBlind, ConfbridgeID: confbridgeID, FlowID: flowID},
			expectData: mark,
		},
		{
			name:       "set keeps the other data",
			data:       map[call.DataType]string{call.DataTypeEarlyExecution: "true"},
			mark:       call.TransferMark{Type: call.TransferTypeBlind, ConfbridgeID: confbridgeID, FlowID: flowID},
			expectData: withOther,
		},
		{
			name:       "remove",
			data:       withOther,
			expectData: map[call.DataType]string{call.DataTypeEarlyExecution: "true"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, m := testPartHandler(mc)
			ctx := context.Background()
			c := &call.Call{Identity: commonidentity.Identity{ID: id}, Data: tt.data}

			m.db.EXPECT().CallGetFromDB(ctx, id).Return(c, nil)
			m.db.EXPECT().CallSetData(ctx, id, tt.expectData).Return(nil)
			m.db.EXPECT().CallGet(ctx, id).Return(c, nil)
			m.notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

			res, err := h.TransferMarkSet(ctx, id, tt.mark)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !reflect.DeepEqual(res, c) {
				t.Errorf("Wrong match. expect: %v, got: %v", c, res)
			}
		})
	}
}

func Test_TransferMarkSet_errors(t *testing.T) {
	errBoom := errors.New("boom")

	t.Run("read fails", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := testPartHandler(mc)
		ctx := context.Background()

		m.db.EXPECT().CallGetFromDB(ctx, testPartCallID).Return(nil, errBoom)
		if _, err := h.TransferMarkSet(ctx, testPartCallID, call.TransferMark{}); !errors.Is(err, errBoom) {
			t.Errorf("Wrong match. expect: %v, got: %v", errBoom, err)
		}
	})

	t.Run("write fails", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := testPartHandler(mc)
		ctx := context.Background()

		m.db.EXPECT().CallGetFromDB(ctx, testPartCallID).Return(&call.Call{}, nil)
		m.db.EXPECT().CallSetData(ctx, testPartCallID, gomock.Any()).Return(errBoom)
		if _, err := h.TransferMarkSet(ctx, testPartCallID, call.TransferMark{}); !errors.Is(err, errBoom) {
			t.Errorf("Wrong match. expect: %v, got: %v", errBoom, err)
		}
	})
}

func Test_participantMasterCallID(t *testing.T) {
	cb := &confbridge.Confbridge{ChannelCallIDs: map[string]uuid.UUID{"a": testPartCallID, "b": testPartGroupcallID}}

	tests := []struct {
		name string

		master     *call.Call
		errMaster  error
		confbridge *confbridge.Confbridge

		expect uuid.UUID
	}{
		{name: "live master", master: &call.Call{Status: call.StatusProgressing}, confbridge: cb, expect: testPartMasterCallID},
		{name: "ended master takes the other party", master: &call.Call{Status: call.StatusHangup}, confbridge: cb, expect: testPartGroupcallID},
		{name: "ending master takes the other party", master: &call.Call{Status: call.StatusTerminating}, confbridge: cb, expect: testPartGroupcallID},
		{name: "ended master and nobody else", master: &call.Call{Status: call.StatusCanceling}, confbridge: &confbridge.Confbridge{}, expect: testPartMasterCallID},
		{name: "read fails", errMaster: errors.New("boom"), confbridge: cb, expect: testPartMasterCallID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, m := testPartHandler(mc)
			ctx := context.Background()

			m.db.EXPECT().CallGetFromDB(ctx, testPartMasterCallID).Return(tt.master, tt.errMaster)

			if res := h.participantMasterCallID(ctx, testPartCall(), tt.confbridge); res != tt.expect {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expect, res)
			}
		})
	}
}
