package transferhandler

import (
	"context"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-transfer-manager/models/transfer"
	"monorepo/bin-transfer-manager/pkg/dbhandler"
)

// The unanswered end of a blind transfer is covered by Test_TransfereeHangup_type_blind.
//
// A transfer reads only the groupcall it created. When a chained groupcall answered, call-manager copies the
// call which really answered into that groupcall's answer_call_id, however deep the chain is.

var (
	nestedTransferID = uuid.FromStringOrNil("7c1e3a52-1849-4000-8000-000000000001")
	nestedConfbridge = uuid.FromStringOrNil("7c1e3a52-1849-4000-8000-000000000002")
	nestedChild      = uuid.FromStringOrNil("7c1e3a52-1849-4000-8000-000000000003")
	nestedLeafCall   = uuid.FromStringOrNil("7c1e3a52-1849-4000-8000-000000000004")
)

func nestedTransfer(transferType transfer.Type) *transfer.Transfer {
	return &transfer.Transfer{
		Identity:     commonidentity.Identity{ID: nestedTransferID},
		Type:         transferType,
		ConfbridgeID: nestedConfbridge,
	}
}

func Test_transfererHangupTypeAttended_nestedGroupcall(t *testing.T) {
	tests := []struct {
		name      string
		groupcall *cmgroupcall.Groupcall
	}{
		{name: "a chained groupcall answered", groupcall: &cmgroupcall.Groupcall{AnswerGroupcallID: nestedChild, AnswerCallID: nestedLeafCall}},
		{name: "nobody answered", groupcall: &cmgroupcall.Groupcall{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := transferHandler{reqHandler: mockReq, db: mockDB}
			ctx := context.Background()
			tr := nestedTransfer(transfer.TypeAttended)

			mockReq.EXPECT().CallV1GroupcallGet(ctx, tr.GroupcallID).Return(tt.groupcall, nil)
			if tt.groupcall.AnswerCallID == uuid.Nil {
				mockReq.EXPECT().CallV1ConfbridgeTerminate(ctx, nestedConfbridge).Return(&cmconfbridge.Confbridge{}, nil)
			} else {
				mockDB.EXPECT().TransferGet(ctx, tr.ID).Return(tr, nil).Times(2)
				mockDB.EXPECT().TransferUpdate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, res *transfer.Transfer) error {
					if res.TransfereeCallID != nestedLeafCall {
						t.Errorf("Wrong match. transferee_call_id expect: %s, got: %s", nestedLeafCall, res.TransfereeCallID)
					}
					return nil
				})
				mockReq.EXPECT().CallV1ConfbridgeGet(ctx, nestedConfbridge).Return(&cmconfbridge.Confbridge{}, nil)
			}

			if err := h.transfererHangupTypeAttended(ctx, tr, &cmcall.Call{ConfbridgeID: nestedConfbridge}); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_TransfereeAnswer_blindNestedGroupcall(t *testing.T) {
	mc := gomock.NewController(t)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockDB := dbhandler.NewMockDBHandler(mc)
	h := transferHandler{reqHandler: mockReq, db: mockDB}
	ctx := context.Background()
	tr := nestedTransfer(transfer.TypeBlind)

	mockReq.EXPECT().CallV1ConfbridgeFlagRemove(ctx, nestedConfbridge, cmconfbridge.FlagNoAutoLeave).Return(&cmconfbridge.Confbridge{}, nil)
	mockDB.EXPECT().TransferGet(ctx, tr.ID).Return(tr, nil).Times(2)
	mockDB.EXPECT().TransferUpdate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, res *transfer.Transfer) error {
		if res.TransfereeCallID != nestedLeafCall {
			t.Errorf("Wrong match. transferee_call_id expect: %s, got: %s", nestedLeafCall, res.TransfereeCallID)
		}
		return nil
	})
	mockReq.EXPECT().CallV1ConfbridgeAnswer(ctx, nestedConfbridge).Return(nil)

	if err := h.TransfereeAnswer(ctx, tr, &cmgroupcall.Groupcall{AnswerGroupcallID: nestedChild, AnswerCallID: nestedLeafCall}); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}
