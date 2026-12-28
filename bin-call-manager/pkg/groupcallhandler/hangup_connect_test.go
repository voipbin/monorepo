package groupcallhandler

import (
	"context"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/connecthandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// The connect handler is told the flow of an ended groupcall only when a call may be waiting for it.
func Test_Hangup_connect(t *testing.T) {
	id := uuid.FromStringOrNil("d0000000-0000-0000-0000-000000000001")
	flowID := uuid.FromStringOrNil("d0000000-0000-0000-0000-000000000002")

	tests := []struct {
		name         string
		masterCallID uuid.UUID
		expectTold   bool
	}{
		{"with a master call", uuid.FromStringOrNil("d0000000-0000-0000-0000-000000000003"), true},
		{"without a master call", uuid.Nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			db := dbhandler.NewMockDBHandler(mc)
			notify := notifyhandler.NewMockNotifyHandler(mc)
			connect := connecthandler.NewMockConnectHandler(mc)

			h := &groupcallHandler{db: db, notifyHandler: notify}
			h.SetConnectHandler(connect)

			gc := &groupcall.Groupcall{Identity: commonidentity.Identity{ID: id}, FlowID: flowID, MasterCallID: tt.masterCallID}
			ctx := context.Background()
			db.EXPECT().GroupcallSetStatus(ctx, id, groupcall.StatusHangup).Return(nil)
			db.EXPECT().GroupcallGet(ctx, id).Return(gc, nil)
			notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), groupcall.EventTypeGroupcallHangup, gc)
			if tt.expectTold {
				connect.EXPECT().LegEnded(ctx, flowID)
			}

			if _, err := h.Hangup(ctx, id); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}
