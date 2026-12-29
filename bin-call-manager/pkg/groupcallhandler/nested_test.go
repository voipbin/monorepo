package groupcallhandler

import (
	"context"
	"testing"
	"time"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

var (
	nestedChild = uuid.FromStringOrNil("c0a00000-0000-4000-8000-0000000000f1")
	nestedOther = uuid.FromStringOrNil("c0a00000-0000-4000-8000-0000000000f2")
	nestedCall  = uuid.FromStringOrNil("c0a00000-0000-4000-8000-0000000000f3")
)

func nestedGroupcall() *groupcall.Groupcall {
	return &groupcall.Groupcall{
		Identity:     commonidentity.Identity{ID: covID, CustomerID: covCustomer},
		Status:       groupcall.StatusProgressing,
		AnswerMethod: groupcall.AnswerMethodHangupOthers,
	}
}

// waitNested fails the test instead of hanging when the expected request is never sent.
func waitNested(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for the request")
	}
}

func Test_AnswerCall_refused(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name         string
		answerCallID uuid.UUID
		answerMethod groupcall.AnswerMethod
		expectHangup bool
	}{
		{name: "late call is hung up", answerCallID: nestedOther, answerMethod: groupcall.AnswerMethodHangupOthers, expectHangup: true},
		{name: "the same call again", answerCallID: nestedCall, answerMethod: groupcall.AnswerMethodHangupOthers},
		{name: "no answer method", answerCallID: nestedOther},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)
			gc := nestedGroupcall()
			gc.AnswerCallID = tt.answerCallID
			gc.AnswerMethod = tt.answerMethod

			m.db.EXPECT().GroupcallSetAnswerCallID(ctx, covID, nestedCall).Return(dbhandler.ErrGroupcallNotUpdated)
			m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)
			if tt.expectHangup {
				m.req.EXPECT().CallV1CallHangup(ctx, nestedCall).Return(nil, nil)
			}

			if err := h.AnswerCall(ctx, covID, nestedCall); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_AnswerGroupcall_refused(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name         string
		recorded     uuid.UUID
		expectHangup bool
	}{
		{name: "late chained groupcall is hung up", recorded: nestedOther, expectHangup: true},
		{name: "the same chained groupcall again", recorded: nestedChild},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)
			gc := nestedGroupcall()
			gc.AnswerGroupcallID = tt.recorded

			m.db.EXPECT().GroupcallGet(ctx, nestedChild).Return(&groupcall.Groupcall{Identity: commonidentity.Identity{ID: nestedChild}, AnswerCallID: nestedCall}, nil)
			m.db.EXPECT().GroupcallSetAnswerGroupcallID(ctx, covID, nestedChild, nestedCall).Return(dbhandler.ErrGroupcallNotUpdated)
			m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)
			done := make(chan struct{})
			if tt.expectHangup {
				m.req.EXPECT().CallV1GroupcallHangup(ctx, nestedChild).DoAndReturn(func(context.Context, uuid.UUID) (*groupcall.Groupcall, error) {
					close(done)
					return nil, nil
				})
			}

			res, err := h.AnswerGroupcall(ctx, covID, nestedChild)
			if err != nil || res != gc {
				t.Errorf("Wrong match. expect: the groupcall, got: %v, %v", res, err)
			}
			if tt.expectHangup {
				waitNested(t, done)
			}
		})
	}
}

func Test_answerCommon_masterNoticeFails(t *testing.T) {
	ctx := context.Background()
	h, m := newCovHandler(t)
	gc := nestedGroupcall()
	gc.MasterGroupcallID = covMasterGC
	gc.AnswerCallID = nestedCall
	gc.CallIDs = []uuid.UUID{nestedCall, nestedOther}

	done := make(chan struct{})
	m.req.EXPECT().CallV1GroupcallUpdateAnswerGroupcallID(ctx, covMasterGC, covID).Return(nil, errCov)
	m.req.EXPECT().CallV1CallHangup(ctx, nestedOther).DoAndReturn(func(context.Context, uuid.UUID) (*call.Call, error) {
		close(done)
		return nil, nil
	})

	if _, err := h.answerCommon(ctx, gc); err == nil {
		t.Errorf("Wrong match. expect: error")
	}
	waitNested(t, done)
}

func Test_HangupOthers(t *testing.T) {
	ctx := context.Background()

	t.Run("hung up already", func(t *testing.T) {
		h, m := newCovHandler(t)
		gc := nestedGroupcall()
		gc.Status = groupcall.StatusHangup
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)

		if res, err := h.HangupOthers(ctx, covID); err != nil || res != gc {
			t.Errorf("unexpected: %v, %v", res, err)
		}
	})

	t.Run("without an answer the whole groupcall is hung up", func(t *testing.T) {
		h, m := newCovHandler(t)
		gc := nestedGroupcall()
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil).Times(2)
		m.db.EXPECT().GroupcallSetStatus(ctx, covID, groupcall.StatusHangingup).Return(nil)

		if _, err := h.HangupOthers(ctx, covID); err != nil {
			t.Errorf("unexpected: %v", err)
		}
	})

	// the queue sends this request when its caller leaves, also after the agent answered.
	t.Run("an answered call is kept and the others are hung up", func(t *testing.T) {
		h, m := newCovHandler(t)
		gc := nestedGroupcall()
		gc.AnswerCallID = nestedCall
		gc.CallIDs = []uuid.UUID{nestedCall, nestedOther}
		gc.GroupcallIDs = []uuid.UUID{}
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)
		done := make(chan struct{})
		m.req.EXPECT().CallV1CallHangup(ctx, nestedOther).DoAndReturn(func(context.Context, uuid.UUID) (*call.Call, error) {
			close(done)
			return nil, nil
		})

		if res, err := h.HangupOthers(ctx, covID); err != nil || res != gc {
			t.Errorf("unexpected: %v, %v", res, err)
		}
		waitNested(t, done)
	})

	t.Run("not found", func(t *testing.T) {
		h, m := newCovHandler(t)
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(nil, dbhandler.ErrNotFound)

		if _, err := h.HangupOthers(ctx, covID); err == nil {
			t.Errorf("expect error")
		}
	})
}

func Test_Hangup_second(t *testing.T) {
	ctx := context.Background()
	h, m := newCovHandler(t)
	gc := nestedGroupcall()
	gc.MasterGroupcallID = covMasterGC
	gc.Status = groupcall.StatusHangup

	// no event and no notice to the master.
	m.db.EXPECT().GroupcallSetStatus(ctx, covID, groupcall.StatusHangup).Return(dbhandler.ErrGroupcallNotUpdated)
	m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)
	m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

	if res, err := h.Hangup(ctx, covID); err != nil || res != gc {
		t.Errorf("unexpected: %v, %v", res, err)
	}
}

// The next call step of a linear groupcall counts from the call counter, not the groupcall counter.
func Test_dialNextDestinationCall_callCount(t *testing.T) {
	ctx := context.Background()
	h, m := newCovHandler(t)
	gc := nestedGroupcall()
	gc.Destinations = []commonaddress.Address{covTel, covTel}
	gc.CallCount = 2
	gc.GroupcallCount = 5

	m.util.EXPECT().UUIDCreate().Return(covNewID)
	m.db.EXPECT().GroupcallSetCallIDsAndCallCountAndDialIndex(ctx, covID, []uuid.UUID{covNewID}, 3, 1).Return(errCov)

	if _, err := h.dialNextDestinationCall(ctx, gc, &gc.Destinations[1]); err == nil {
		t.Errorf("Wrong match. expect: error")
	}
}

// A late chained groupcall of a master without an answer method is told to hang up its own other calls.
func Test_AnswerGroupcall_refused_releasesChainedGroupcall(t *testing.T) {
	ctx := context.Background()
	h, m := newCovHandler(t)
	gc := nestedGroupcall()
	gc.AnswerMethod = groupcall.AnswerMethodNone
	gc.AnswerGroupcallID = nestedOther

	m.db.EXPECT().GroupcallGet(ctx, nestedChild).Return(&groupcall.Groupcall{
		Identity:     commonidentity.Identity{ID: nestedChild},
		AnswerCallID: nestedCall,
		AnswerMethod: groupcall.AnswerMethodHangupOthers,
	}, nil)
	m.db.EXPECT().GroupcallSetAnswerGroupcallID(ctx, covID, nestedChild, nestedCall).Return(dbhandler.ErrGroupcallNotUpdated)
	m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)
	done := make(chan struct{})
	m.req.EXPECT().CallV1GroupcallHangupOthers(ctx, nestedChild).DoAndReturn(func(context.Context, uuid.UUID) error {
		close(done)
		return nil
	})

	if _, err := h.AnswerGroupcall(ctx, covID, nestedChild); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	waitNested(t, done)
}
