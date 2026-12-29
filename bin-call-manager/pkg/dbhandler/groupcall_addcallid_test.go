package dbhandler

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/cachehandler"
)

// newGroupcallDB returns a handler on the test database whose cache accepts every write and always misses.
func newGroupcallDB(t *testing.T) DBHandler {
	resetTestDB(t)
	mockCache := cachehandler.NewMockCacheHandler(gomock.NewController(t))
	mockCache.EXPECT().GroupcallSet(gomock.Any(), gomock.Any()).AnyTimes()
	mockCache.EXPECT().GroupcallGet(gomock.Any(), gomock.Any()).AnyTimes().Return(nil, errors.New("miss"))
	return NewHandler(dbTest, mockCache)
}

func createGroupcall(t *testing.T, h DBHandler, data *groupcall.Groupcall) uuid.UUID {
	data.ID = uuid.Must(uuid.NewV4())
	if data.Status == "" {
		data.Status = groupcall.StatusProgressing
	}
	if err := h.GroupcallCreate(context.Background(), data); err != nil {
		t.Fatalf("could not create. err: %v", err)
	}
	return data.ID
}

func Test_GroupcallAddCallID(t *testing.T) {
	ctx := context.Background()
	h := newGroupcallDB(t)
	first, second := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())

	id := createGroupcall(t, h, &groupcall.Groupcall{CallIDs: []uuid.UUID{first}, CallCount: 1})
	if err := h.GroupcallAddCallID(ctx, id, []uuid.UUID{first, second}, 0, true); err != nil {
		t.Fatalf("could not add. err: %v", err)
	}
	res, err := h.GroupcallGet(ctx, id)
	if err != nil || res.CallCount != 2 || len(res.CallIDs) != 2 || res.CallIDs[1] != second {
		t.Errorf("wrong groupcall. res: %+v, err: %v", res, err)
	}

	// the count is incremented in the database, so a concurrent decrement is kept.
	if errDecrease := h.GroupcallDecreaseCallCount(ctx, id); errDecrease != nil {
		t.Fatalf("could not decrease. err: %v", errDecrease)
	}
	if errAdd := h.GroupcallAddCallID(ctx, id, []uuid.UUID{first, second, first}, 0, true); errAdd != nil {
		t.Fatalf("could not add. err: %v", errAdd)
	}
	if res, _ = h.GroupcallGet(ctx, id); res.CallCount != 2 {
		t.Errorf("wrong count: %d", res.CallCount)
	}

	tests := []struct {
		name       string
		data       *groupcall.Groupcall
		dialIndex  int
		unanswered bool
		expectErr  error
	}{
		{"dialed again", &groupcall.Groupcall{DialIndex: 1}, 0, true, ErrGroupcallNotUpdated},
		{"hanging up", &groupcall.Groupcall{Status: groupcall.StatusHangingup}, 0, false, ErrGroupcallNotUpdated},
		{"answered and unanswered required", &groupcall.Groupcall{AnswerCallID: first}, 0, true, ErrGroupcallNotUpdated},
		{"answered and not required", &groupcall.Groupcall{AnswerCallID: first}, 0, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := createGroupcall(t, h, tt.data)
			if err := h.GroupcallAddCallID(ctx, id, []uuid.UUID{second}, tt.dialIndex, tt.unanswered); !errors.Is(err, tt.expectErr) {
				t.Errorf("wrong error. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

// a top level groupcall which hangs up the others takes one answer only.
func Test_GroupcallSetAnswerCallID_topLevel(t *testing.T) {
	ctx := context.Background()
	h := newGroupcallDB(t)
	first, second := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())

	tests := []struct {
		name   string
		data   *groupcall.Groupcall
		expect error
		answer uuid.UUID
	}{
		{"first answer", &groupcall.Groupcall{AnswerMethod: groupcall.AnswerMethodHangupOthers}, nil, second},
		{"second answer is refused", &groupcall.Groupcall{AnswerMethod: groupcall.AnswerMethodHangupOthers, AnswerCallID: first}, ErrGroupcallNotUpdated, first},
		{"hanging up is refused", &groupcall.Groupcall{AnswerMethod: groupcall.AnswerMethodHangupOthers, Status: groupcall.StatusHangingup}, ErrGroupcallNotUpdated, uuid.Nil},
		{"the same answer again changes nothing", &groupcall.Groupcall{AnswerCallID: second}, ErrGroupcallNotUpdated, second},
		{"other answer methods keep the last", &groupcall.Groupcall{Identity: commonidentity.Identity{}, AnswerCallID: first}, nil, second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := createGroupcall(t, h, tt.data)
			if err := h.GroupcallSetAnswerCallID(ctx, id, second); !errors.Is(err, tt.expect) {
				t.Errorf("wrong error. expect: %v, got: %v", tt.expect, err)
			}
			res, err := h.GroupcallGet(ctx, id)
			if err != nil || res.AnswerCallID != tt.answer {
				t.Errorf("wrong answer. expect: %s, got: %s, err: %v", tt.answer, res.AnswerCallID, err)
			}
		})
	}
}

func Test_GroupcallAddCallID_databaseError(t *testing.T) {
	closed, err := sql.Open("sqlite3", `file::memory:`)
	if err != nil {
		t.Fatalf("could not open. err: %v", err)
	}
	_ = closed.Close()

	h := NewHandler(closed, cachehandler.NewMockCacheHandler(gomock.NewController(t)))
	errAdd := h.GroupcallAddCallID(context.Background(), uuid.Must(uuid.NewV4()), nil, 0, false)
	if errAdd == nil || errors.Is(errAdd, ErrGroupcallNotUpdated) {
		t.Errorf("expected a database error. err: %v", errAdd)
	}
}
