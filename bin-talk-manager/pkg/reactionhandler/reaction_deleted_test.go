package reactionhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	commonutil "monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-talk-manager/models/message"
	"monorepo/bin-talk-manager/pkg/dbhandler"
)

func Test_Reaction_deletedMessage(t *testing.T) {
	messageID := uuid.FromStringOrNil("e8427fa8-17b2-4e9e-8855-90e516bcf1d3")
	ownerID := uuid.FromStringOrNil("91aed1d4-7fe2-11ec-848d-97c8e986acfc")
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	existing := message.Reaction{Emoji: "a", OwnerType: "agent", OwnerID: ownerID}
	live := &message.Message{Text: "hello"}
	deleted := &message.Message{Text: "hello", TMDelete: &now}
	deletedReacted := &message.Message{Text: "hello", TMDelete: &now, Metadata: message.Metadata{Reactions: []message.Reaction{existing}}}

	add := func(h *reactionHandler, ctx context.Context) (*message.Message, error) {
		return h.ReactionAdd(ctx, messageID, "a", "agent", ownerID)
	}
	remove := func(h *reactionHandler, ctx context.Context) (*message.Message, error) {
		return h.ReactionRemove(ctx, messageID, "a", "agent", ownerID)
	}

	tests := []struct {
		name string

		call  func(h *reactionHandler, ctx context.Context) (*message.Message, error)
		setup func(db *dbhandler.MockDBHandler, util *commonutil.MockUtilHandler)
	}{
		{
			name: "add",
			call: add,
			setup: func(db *dbhandler.MockDBHandler, util *commonutil.MockUtilHandler) {
				db.EXPECT().MessageGet(gomock.Any(), messageID).Return(deleted, nil)
			},
		},
		{
			name: "add a reaction that the deleted message already has",
			call: add,
			setup: func(db *dbhandler.MockDBHandler, util *commonutil.MockUtilHandler) {
				db.EXPECT().MessageGet(gomock.Any(), messageID).Return(deletedReacted, nil)
			},
		},
		{
			name: "add, deleted between the read and the write",
			call: add,
			setup: func(db *dbhandler.MockDBHandler, util *commonutil.MockUtilHandler) {
				gomock.InOrder(
					db.EXPECT().MessageGet(gomock.Any(), messageID).Return(live, nil),
					db.EXPECT().MessageAddReactionAtomic(gomock.Any(), messageID, gomock.Any()).Return(nil),
					db.EXPECT().MessageGet(gomock.Any(), messageID).Return(deleted, nil),
				)
				util.EXPECT().TimeNow().Return(&now)
			},
		},
		{
			name: "remove",
			call: remove,
			setup: func(db *dbhandler.MockDBHandler, util *commonutil.MockUtilHandler) {
				db.EXPECT().MessageGet(gomock.Any(), messageID).Return(deletedReacted, nil)
			},
		},
		{
			name: "remove, deleted between the read and the write",
			call: remove,
			setup: func(db *dbhandler.MockDBHandler, util *commonutil.MockUtilHandler) {
				gomock.InOrder(
					db.EXPECT().MessageGet(gomock.Any(), messageID).Return(live, nil),
					db.EXPECT().MessageRemoveReactionAtomic(gomock.Any(), messageID, "a", "agent", ownerID).Return(nil),
					db.EXPECT().MessageGet(gomock.Any(), messageID).Return(deleted, nil),
				)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockUtil := commonutil.NewMockUtilHandler(mc)
			// no expectation: any published event fails the test
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			h := &reactionHandler{dbHandler: mockDB, notifyHandler: mockNotify, utilHandler: mockUtil}
			tt.setup(mockDB, mockUtil)

			res, err := tt.call(h, context.Background())
			if res != nil {
				t.Errorf("Wrong match. expect: nil result, got: %v", res)
			}

			var ve *cerrors.VoipbinError
			if !errors.As(err, &ve) {
				t.Fatalf("Wrong match. expect: typed error, got: %v", err)
			}
			if ve.Status != cerrors.StatusFailedPrecondition || ve.Reason != "MESSAGE_DELETED" {
				t.Errorf("Wrong match. expect: FAILED_PRECONDITION MESSAGE_DELETED, got: %s %s", ve.Status, ve.Reason)
			}
		})
	}
}

func Test_ReactionRemove_readError(t *testing.T) {
	messageID := uuid.FromStringOrNil("e8427fa8-17b2-4e9e-8855-90e516bcf1d3")
	ownerID := uuid.FromStringOrNil("91aed1d4-7fe2-11ec-848d-97c8e986acfc")

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	h := &reactionHandler{dbHandler: mockDB}
	ctx := context.Background()
	mockDB.EXPECT().MessageGet(ctx, messageID).Return(nil, dbhandler.ErrNotFound)

	_, err := h.ReactionRemove(ctx, messageID, "a", "agent", ownerID)
	if !errors.Is(err, dbhandler.ErrNotFound) {
		t.Errorf("Wrong match. expect: ErrNotFound, got: %v", err)
	}
}
