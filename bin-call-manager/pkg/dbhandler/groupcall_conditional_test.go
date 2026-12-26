package dbhandler

import (
	"context"
	"errors"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/cachehandler"
)

func Test_GroupcallConditionalWrites(t *testing.T) {
	master := uuid.FromStringOrNil("d1000000-0000-4000-8000-000000000001")
	first := uuid.FromStringOrNil("d1000000-0000-4000-8000-000000000002")
	second := uuid.FromStringOrNil("d1000000-0000-4000-8000-000000000003")

	answerCall := func(h *handler, ctx context.Context, id uuid.UUID) error {
		return h.GroupcallSetAnswerCallID(ctx, id, second)
	}
	answerGroupcall := func(h *handler, ctx context.Context, id uuid.UUID) error {
		return h.GroupcallSetAnswerGroupcallID(ctx, id, second, second)
	}
	nextCall := func(h *handler, ctx context.Context, id uuid.UUID) error {
		return h.GroupcallSetCallIDsAndCallCountAndDialIndex(ctx, id, []uuid.UUID{second}, 1, 1)
	}
	nextGroupcall := func(h *handler, ctx context.Context, id uuid.UUID) error {
		return h.GroupcallSetGroupcallIDsAndGroupcallCountAndDialIndex(ctx, id, []uuid.UUID{second}, 1, 1)
	}
	hangingup := func(h *handler, ctx context.Context, id uuid.UUID) error {
		return h.GroupcallSetStatus(ctx, id, groupcall.StatusHangingup)
	}
	hangup := func(h *handler, ctx context.Context, id uuid.UUID) error {
		return h.GroupcallSetStatus(ctx, id, groupcall.StatusHangup)
	}

	tests := []struct {
		name  string
		row   groupcall.Groupcall
		write func(h *handler, ctx context.Context, id uuid.UUID) error

		expectRefused bool
	}{
		{name: "answer call", row: groupcall.Groupcall{Status: groupcall.StatusProgressing}, write: answerCall},
		{name: "answer call of a groupcall without master replaces the call", row: groupcall.Groupcall{Status: groupcall.StatusHangingup, AnswerCallID: first}, write: answerCall},
		{name: "answer call after a chained groupcall answered", row: groupcall.Groupcall{Status: groupcall.StatusProgressing, AnswerGroupcallID: first}, write: answerCall, expectRefused: true},
		{name: "second answer call of a chained groupcall", row: groupcall.Groupcall{Status: groupcall.StatusProgressing, MasterGroupcallID: master, AnswerCallID: first}, write: answerCall, expectRefused: true},
		{name: "answer call of a chained groupcall which is ending", row: groupcall.Groupcall{Status: groupcall.StatusHangingup, MasterGroupcallID: master}, write: answerCall, expectRefused: true},
		{name: "first answer call of a chained groupcall", row: groupcall.Groupcall{Status: groupcall.StatusProgressing, MasterGroupcallID: master}, write: answerCall},

		{name: "answer groupcall", row: groupcall.Groupcall{Status: groupcall.StatusProgressing}, write: answerGroupcall},
		{name: "answer groupcall after another", row: groupcall.Groupcall{Status: groupcall.StatusProgressing, AnswerGroupcallID: first}, write: answerGroupcall, expectRefused: true},
		{name: "answer groupcall after a call", row: groupcall.Groupcall{Status: groupcall.StatusProgressing, AnswerCallID: first}, write: answerGroupcall, expectRefused: true},
		{name: "answer groupcall while ending", row: groupcall.Groupcall{Status: groupcall.StatusHangingup}, write: answerGroupcall, expectRefused: true},
		{name: "answer groupcall after the end", row: groupcall.Groupcall{Status: groupcall.StatusHangup}, write: answerGroupcall, expectRefused: true},

		{name: "next call", row: groupcall.Groupcall{Status: groupcall.StatusProgressing}, write: nextCall},
		{name: "next call while ending", row: groupcall.Groupcall{Status: groupcall.StatusHangingup}, write: nextCall, expectRefused: true},
		{name: "next call after an answer", row: groupcall.Groupcall{Status: groupcall.StatusProgressing, AnswerGroupcallID: first}, write: nextCall, expectRefused: true},
		{name: "next groupcall", row: groupcall.Groupcall{Status: groupcall.StatusProgressing}, write: nextGroupcall},
		{name: "next groupcall after an answer", row: groupcall.Groupcall{Status: groupcall.StatusProgressing, AnswerCallID: first}, write: nextGroupcall, expectRefused: true},

		{name: "hangingup", row: groupcall.Groupcall{Status: groupcall.StatusProgressing}, write: hangingup},
		{name: "hangingup after the end", row: groupcall.Groupcall{Status: groupcall.StatusHangup}, write: hangingup, expectRefused: true},
		{name: "hangup", row: groupcall.Groupcall{Status: groupcall.StatusHangingup}, write: hangup},
		{name: "second hangup", row: groupcall.Groupcall{Status: groupcall.StatusHangup}, write: hangup, expectRefused: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetTestDB(t)
			mc := gomock.NewController(t)

			mockCache := cachehandler.NewMockCacheHandler(mc)
			mockCache.EXPECT().GroupcallSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			h := &handler{utilHandler: utilhandler.NewUtilHandler(), db: dbTest, cache: mockCache}
			ctx := context.Background()

			row := tt.row
			row.Identity = commonidentity.Identity{ID: uuid.Must(uuid.NewV4())}
			if err := h.GroupcallCreate(ctx, &row); err != nil {
				t.Fatalf("could not create the groupcall. err: %v", err)
			}
			before, err := h.GroupcallGet(ctx, row.ID)
			if err != nil {
				t.Fatalf("could not get the groupcall. err: %v", err)
			}

			err = tt.write(h, ctx, row.ID)
			if refused := errors.Is(err, ErrGroupcallNotUpdated); refused != tt.expectRefused {
				t.Fatalf("Wrong match. refused expect: %v, got: %v", tt.expectRefused, err)
			}

			after, errGet := h.GroupcallGet(ctx, row.ID)
			if errGet != nil {
				t.Fatalf("could not get the groupcall. err: %v", errGet)
			}
			if tt.expectRefused && (after.Status != before.Status || after.AnswerCallID != before.AnswerCallID || after.AnswerGroupcallID != before.AnswerGroupcallID || after.DialIndex != before.DialIndex) {
				t.Errorf("Wrong match. a refused write changed the row.\nbefore: %v\nafter: %v", before, after)
			}
		})
	}
}
