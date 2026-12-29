package callhandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	fmaction "monorepo/bin-flow-manager/models/action"

	"monorepo/bin-call-manager/models/call"
)

func Test_ActionNextForce_target(t *testing.T) {
	targetID := uuid.FromStringOrNil("7a0f2f52-0000-4000-8000-000000000001")

	tests := []struct {
		name    string
		current uuid.UUID

		expectForce bool
	}{
		{
			name:    "the call already executes the target",
			current: targetID,
		},
		{
			name:    "the call executes another action",
			current: uuid.FromStringOrNil("7a0f2f52-0000-4000-8000-000000000002"),

			expectForce: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := cov2aNewHandler(t)

			c := cov2aNewCall(nil)
			c.Action = fmaction.Action{ID: tt.current}

			if tt.expectForce {
				m.db.EXPECT().CallSetActionNextHold(gomock.Any(), c.ID, false).Return(errCov2aBoom)
				m.db.EXPECT().CallGet(gomock.Any(), c.ID).Return(nil, errCov2aBoom)
			}

			if err := h.ActionNextForce(context.Background(), c, targetID); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_ActionNext_releasesHoldOnFailedRequest(t *testing.T) {
	tests := []struct {
		name       string
		errRelease error
	}{
		{name: "released"},
		{name: "release fails", errRelease: errCov2aBoom},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := cov2aNewHandler(t)

			c := cov2aNewCall(nil)
			c.Status = call.StatusProgressing
			c.ActiveflowID = uuid.FromStringOrNil("7a0f2f52-0000-4000-8000-000000000003")

			gomock.InOrder(
				m.db.EXPECT().CallSetActionNextHold(gomock.Any(), c.ID, true).Return(nil),
				m.req.EXPECT().FlowV1ActiveflowGetNextAction(gomock.Any(), c.ActiveflowID, c.Action.ID).Return(nil, errCov2aBoom),
				m.db.EXPECT().CallSetActionNextHold(gomock.Any(), c.ID, false).Return(tt.errRelease),
			)

			if err := h.ActionNext(context.Background(), c); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}
