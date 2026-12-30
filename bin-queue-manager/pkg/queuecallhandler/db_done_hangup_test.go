package queuecallhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-queue-manager/models/queue"
	"monorepo/bin-queue-manager/models/queuecall"
	"monorepo/bin-queue-manager/pkg/dbhandler"
	"monorepo/bin-queue-manager/pkg/queuehandler"
)

// The agent's phones have to stop when the caller leaves the queue: the winner of the done transition hangs up what did
// not answer in the agent groupcall.
func Test_UpdateStatusDone_hangupOthers(t *testing.T) {
	groupcallID := uuid.FromStringOrNil("3f2b6c1e-c6a4-11f0-9d55-0b6c3f5a1a01")
	errRPC := errors.New("rpc failure")
	errQueue := errors.New("queue failure")

	tests := []struct {
		name string

		affected    int64
		groupcallID uuid.UUID
		errHangup   error
		errRemove   error

		expectHangup bool
		expectErr    error
	}{
		{name: "winner sends hangup others", affected: 1, groupcallID: groupcallID, expectHangup: true},
		{name: "failed request does not stop the cleanup", affected: 1, groupcallID: groupcallID, errHangup: errRPC, expectHangup: true},
		{name: "sent before a failing queue removal", affected: 1, groupcallID: groupcallID, errRemove: errQueue, expectHangup: true, expectErr: errQueue},
		{name: "no groupcall", affected: 1, groupcallID: uuid.Nil},
		{name: "loser of the transition sends nothing", affected: 0, groupcallID: groupcallID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockQueue := queuehandler.NewMockQueueHandler(mc)
			h := &queuecallHandler{
				utilHandler:   mockUtil,
				db:            mockDB,
				reqHandler:    mockReq,
				notifyhandler: mockNotify,
				queueHandler:  mockQueue,
			}
			ctx := context.Background()

			createdAt := time.Date(2023, time.February, 16, 3, 21, 17, 0, time.UTC)
			now := createdAt.Add(time.Minute)
			qc := &queuecall.Queuecall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("3f2b6c1e-c6a4-11f0-9d55-0b6c3f5a1a02"),
					CustomerID: uuid.FromStringOrNil("3f2b6c1e-c6a4-11f0-9d55-0b6c3f5a1a03"),
				},
				QueueID:      uuid.FromStringOrNil("3f2b6c1e-c6a4-11f0-9d55-0b6c3f5a1a04"),
				ConfbridgeID: uuid.FromStringOrNil("3f2b6c1e-c6a4-11f0-9d55-0b6c3f5a1a05"),
				GroupcallID:  tt.groupcallID,
				TMCreate:     &createdAt,
				TMService:    &createdAt,
			}

			mockUtil.EXPECT().TimeNow().Return(&now)
			mockDB.EXPECT().QueuecallSetStatusDone(ctx, qc.ID, 60000, &now).Return(tt.affected, nil)
			// the row read after the transition is what the cleanup works on.
			cur := *qc
			qc.GroupcallID = uuid.Nil
			mockDB.EXPECT().QueuecallGet(ctx, qc.ID).Return(&cur, nil)
			if tt.affected > 0 {
				mockNotify.EXPECT().PublishWebhookEvent(ctx, qc.CustomerID, queuecall.EventTypeQueuecallDone, &cur)
				mockQueue.EXPECT().RemoveQueuecallID(ctx, qc.QueueID, qc.ID).Return(&queue.Queue{}, tt.errRemove)
				if tt.errRemove == nil {
					mockReq.EXPECT().CallV1ConfbridgeDelete(ctx, qc.ConfbridgeID).Return(&cmconfbridge.Confbridge{}, nil)
					mockReq.EXPECT().FlowV1VariableGet(ctx, qc.ReferenceActiveflowID).Return(nil, errRPC)
					mockReq.EXPECT().FlowV1VariableDeleteVariable(ctx, qc.ReferenceActiveflowID, gomock.Any()).Return(nil).MinTimes(1)
				}
			}
			if tt.expectHangup {
				mockReq.EXPECT().CallV1GroupcallHangupOthers(ctx, groupcallID).Return(tt.errHangup)
			}

			res, err := h.UpdateStatusDone(ctx, qc)
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong error. expect: %v, got: %v", tt.expectErr, err)
			}
			if tt.expectErr == nil && res != &cur {
				t.Errorf("Wrong match. expect: %v, got: %v", &cur, res)
			}
		})
	}
}
