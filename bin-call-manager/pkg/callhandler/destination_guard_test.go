package callhandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"

	fmaction "monorepo/bin-flow-manager/models/action"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// Test_Play_internalDestination checks that a handler with the production checker gives Asterisk
// nothing when a url points at an internal address.
func Test_Play_internalDestination(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	mockChannel := channelhandler.NewMockChannelHandler(mc)
	h := &callHandler{db: mockDB, channelHandler: mockChannel}

	id := uuid.FromStringOrNil("5f0d6c36-3a0f-4a51-9e55-1f4b0b1f5a01")
	c := &call.Call{Identity: commonidentity.Identity{ID: id}, ChannelID: "ch"}
	mockDB.EXPECT().CallGet(gomock.Any(), id).Return(c, nil).AnyTimes()

	if err := h.Play(context.Background(), id, true, []string{"http://127.0.0.1/a.wav"}); err == nil {
		t.Errorf("Wrong match. expect: error, got: ok")
	}
}

// Test_actionExecuteExternalMediaStart_internalDestination checks that an internal external_host of a
// flow starts no external media.
func Test_actionExecuteExternalMediaStart_internalDestination(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	// no expectation: neither a lookup of the call nor an external media start may happen.
	h := &callHandler{
		db:         dbhandler.NewMockDBHandler(mc),
		reqHandler: requesthandler.NewMockRequestHandler(mc),
	}
	c := &call.Call{
		Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("5f0d6c36-3a0f-4a51-9e55-1f4b0b1f5a02")},
		Action: fmaction.Action{
			Type:   fmaction.TypeExternalMediaStart,
			Option: map[string]any{"external_host": "10.0.0.1:5000"},
		},
	}

	if err := h.actionExecuteExternalMediaStart(context.Background(), c); err == nil {
		t.Errorf("Wrong match. expect: error, got: ok")
	}
}
