package interprethandler

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	ttsstreaming "monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
)

// idAnswer is the call that answers a connect with several destinations: not the call that the connect was
// created for, so only the confbridge tells which one it is.
var idAnswer = tid(140)

// bindFixture is a connect that is set up: the origin call is answered, the unbound peer row waits.
type bindFixture struct {
	*fixture
	fdb *fakeDB
	fc  *fakeCache
	fm  *fakeMedia
	row *interpret.Interpret
}

// newBindFixture sets up the fakes. joined is the map of the confbridge and calls the calls call-manager reports.
func newBindFixture(t *testing.T, joined map[string]uuid.UUID, calls ...*cmcall.Call) *bindFixture {
	t.Helper()

	fx := newFixture(t)
	row := testUnboundRow(idPeerSession)
	b := &bindFixture{fixture: fx, row: row}
	b.fdb = fx.useFakeDB(row)
	b.fc = fx.useFakeCache()
	b.fc.preloadConfbridge(idConfbridge, row.ID)
	b.fm = fx.useFakeMedia()
	fx.sequenceUUIDs(idPeerTr)
	fx.stubCalls(cbConnect(joined), calls...)

	return b
}

// answered returns a progressing call of the customer joined to the test confbridge.
func answered(id uuid.UUID) *cmcall.Call {
	return mkCall(id, cmcall.StatusProgressing)
}

func (b *bindFixture) bind(t *testing.T) error {
	t.Helper()

	return b.h.tryBind(context.Background(), b.fdb.get(b.row.ID))
}

// Lazy bind (design 5): a connect with several destinations is answered by a call that is not known when the
// row is created. The row is bound to the call that answered and then promoted: all media is on that call.
func Test_tryBind_groupcallAnsweredByAnotherCall(t *testing.T) {
	b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))

	if err := b.bind(t); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	got := b.fdb.get(b.row.ID)
	if got.Status != interpret.StatusProgressing || got.CallID != idAnswer {
		t.Fatalf("Wrong match. expect: progressing on %s, got: %s on %s", idAnswer, got.Status, got.CallID)
	}
	// the peer call of the row is a raw fact of the creation and is not recomputed at the bind
	if got.PeerCallID != idOriginCall {
		t.Errorf("Wrong match. peer call: %s", got.PeerCallID)
	}
	if h, _ := b.fc.callHolder(idAnswer); h != b.row.ID {
		t.Errorf("Wrong match. the key of the answering call: %s", h)
	}
	if _, ok := b.fc.callHolder(idOriginCall); ok {
		t.Errorf("Wrong match. the origin call must not be reserved by the peer row")
	}

	// the media is on the answering call only, in its language
	if len(b.fm.starts) != 1 || b.fm.starts[0].callID != idAnswer || b.fm.starts[0].language != "es-ES" {
		t.Errorf("Wrong match. transcribes: %+v", b.fm.starts)
	}
	if len(b.fm.speakings) != 1 || b.fm.speakings[0].callID != idAnswer || b.fm.speakings[0].refType != ttsstreaming.ReferenceTypeCallJoin || b.fm.speakings[0].language != "en-US" {
		t.Errorf("Wrong match. speakings: %+v", b.fm.speakings)
	}
	if v := b.fm.volumeOf(idAnswer); len(v) != 1 {
		t.Errorf("Wrong match. volume of the answering call: %v", v)
	}
	if v := b.fm.volumeOf(idOriginCall); len(v) != 0 {
		t.Errorf("Wrong match. the origin call must not be touched, got: %v", v)
	}
	if len(b.fdb.binds) != 1 || b.fdb.binds[0] != idAnswer {
		t.Errorf("Wrong match. binds: %v", b.fdb.binds)
	}
}

// The same bind reached through the event of the confbridge, in the background.
func Test_EventCMConfbridgeJoined_bindsInTheBackground(t *testing.T) {
	b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
	done := make(chan struct{})
	b.fm.onEvent = func(ev string) {
		if ev == interpret.EventTypeInterpretCreated {
			onceCloser(done)()
		}
	}

	if err := b.h.EventCMCallProgressing(context.Background(), answered(idAnswer)); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	waitDone(t, done)

	if got := b.fdb.get(b.row.ID); got.Status != interpret.StatusProgressing || got.CallID != idAnswer {
		t.Errorf("Wrong match. got: %s on %s", got.Status, got.CallID)
	}
}

func Test_tryBind_conditionsThatDoNotHold(t *testing.T) {
	otherCustomer := tid(99)

	tests := []struct {
		name string

		joined map[string]uuid.UUID
		calls  []*cmcall.Call
	}{
		{
			name:   "only the origin call is joined",
			joined: map[string]uuid.UUID{"o": idOriginCall},
			calls:  []*cmcall.Call{answered(idOriginCall)},
		},
		{
			name:   "three calls are joined",
			joined: map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer, "x": tid(141)},
			calls:  []*cmcall.Call{answered(idOriginCall), answered(idAnswer), answered(tid(141))},
		},
		{
			name:   "the call of the reference is not joined",
			joined: map[string]uuid.UUID{"x": tid(141), "a": idAnswer},
			calls:  []*cmcall.Call{answered(idOriginCall), answered(idAnswer), answered(tid(141))},
		},
		{
			name:   "the answering call is still ringing",
			joined: map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer},
			calls:  []*cmcall.Call{answered(idOriginCall), mkCall(idAnswer, cmcall.StatusRinging)},
		},
		{
			name:   "the call of the reference is not progressing",
			joined: map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer},
			calls:  []*cmcall.Call{mkCall(idOriginCall, cmcall.StatusHangup), answered(idAnswer)},
		},
		{
			name:   "the answering call belongs to another customer",
			joined: map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer},
			calls: []*cmcall.Call{answered(idOriginCall), func() *cmcall.Call {
				c := answered(idAnswer)
				c.CustomerID = otherCustomer
				return c
			}()},
		},
		{
			name:   "the call of the reference belongs to another customer",
			joined: map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer},
			calls: []*cmcall.Call{func() *cmcall.Call {
				c := answered(idOriginCall)
				c.CustomerID = otherCustomer
				return c
			}(), answered(idAnswer)},
		},
		{
			name:   "the answering call is not joined to the confbridge of the row",
			joined: map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer},
			calls: []*cmcall.Call{answered(idOriginCall), func() *cmcall.Call {
				c := answered(idAnswer)
				c.ConfbridgeID = tid(142)
				return c
			}()},
		},
		{
			name:   "the answering call is gone",
			joined: map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer},
			calls:  []*cmcall.Call{answered(idOriginCall)},
		},
		{
			name:   "the call of the reference is gone",
			joined: map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer},
			calls:  []*cmcall.Call{answered(idAnswer)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBindFixture(t, tt.joined, tt.calls...)

			if err := b.bind(t); err != nil {
				t.Fatalf("Wrong match. a condition that does not hold is no error, got: %v", err)
			}

			got := b.fdb.get(b.row.ID)
			if got.Status != interpret.StatusInitiating || got.CallID != uuid.Nil {
				t.Errorf("Wrong match. the row must stay unbound and initiating, got: %s on %s", got.Status, got.CallID)
			}
			// nothing was reserved and no media was touched
			for _, id := range []uuid.UUID{idOriginCall, idAnswer, tid(141)} {
				if _, ok := b.fc.callHolder(id); ok {
					t.Errorf("Wrong match. no call key may be taken, call %s", id)
				}
			}
			if len(b.fm.starts) != 0 || len(b.fm.speakings) != 0 || b.fm.countVolume() != 0 {
				t.Errorf("Wrong match. no media may be touched")
			}
		})
	}
}

// The row never binds to the call of its own reference, the bound call is the other one.
func Test_tryBind_neverTheReferenceCall(t *testing.T) {
	b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
	if err := b.bind(t); err != nil {
		t.Fatalf("Wrong match. got: %v", err)
	}
	if len(b.fdb.binds) != 1 || b.fdb.binds[0] == idOriginCall {
		t.Errorf("Wrong match. binds: %v", b.fdb.binds)
	}
}

// A call that already has a session of its own fails the bind with start_failed and keeps that session.
func Test_tryBind_reservationFails(t *testing.T) {
	other := tid(150)

	t.Run("the answering call has another session", func(t *testing.T) {
		b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
		b.fc.preload(idAnswer, other)
		tm := testNow
		b.util.EXPECT().TimeNow().Return(&tm).AnyTimes()

		if err := b.bind(t); err != nil {
			t.Fatalf("Wrong match. got: %v", err)
		}
		got := b.fdb.get(b.row.ID)
		if got.Status != interpret.StatusFailed || got.EndReason != interpret.EndReasonStartFailed || got.CallID != uuid.Nil {
			t.Errorf("Wrong match. got: %s/%s on %s", got.Status, got.EndReason, got.CallID)
		}
		if h, _ := b.fc.callHolder(idAnswer); h != other {
			t.Errorf("Wrong match. the key of the other session must stay, got: %s", h)
		}
		if b.fc.confbridgeHas(idConfbridge, b.row.ID) {
			t.Errorf("Wrong match. the failed row must leave the confbridge set")
		}
		if b.fdb.bindTries != 0 {
			t.Errorf("Wrong match. the bind must not be tried after the row failed, tries: %d", b.fdb.bindTries)
		}
		// a row without a call has nothing to restore: no media request at all
		if len(b.fm.starts) != 0 || b.fm.countVolume() != 0 {
			t.Errorf("Wrong match. no media may be touched, volumes: %d", b.fm.countVolume())
		}
	})

	t.Run("the key holder is this very row (a retry after a crash)", func(t *testing.T) {
		b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
		b.fc.preload(idAnswer, b.row.ID)

		if err := b.bind(t); err != nil {
			t.Fatalf("Wrong match. got: %v", err)
		}
		if got := b.fdb.get(b.row.ID); got.Status != interpret.StatusProgressing || got.CallID != idAnswer {
			t.Errorf("Wrong match. got: %s on %s", got.Status, got.CallID)
		}
	})

	t.Run("a reservation error keeps the row initiating", func(t *testing.T) {
		fx := newFixture(t)
		row := testUnboundRow(idPeerSession)
		fx.useFakeDB(row)
		fx.stubCalls(cbConnect(map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}), answered(idOriginCall), answered(idAnswer))
		boom := errors.New("redis down")
		fx.cache.EXPECT().CallSessionAcquire(gomock.Any(), idAnswer, row.ID).Return(false, boom)

		if err := fx.h.tryBind(context.Background(), row); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})

	t.Run("the holder cannot be read", func(t *testing.T) {
		fx := newFixture(t)
		row := testUnboundRow(idPeerSession)
		fx.useFakeDB(row)
		fx.stubCalls(cbConnect(map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}), answered(idOriginCall), answered(idAnswer))
		boom := errors.New("redis down")
		fx.cache.EXPECT().CallSessionAcquire(gomock.Any(), idAnswer, row.ID).Return(false, nil)
		fx.cache.EXPECT().CallSessionGet(gomock.Any(), idAnswer).Return(uuid.Nil, boom)

		if err := fx.h.tryBind(context.Background(), row); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})

	t.Run("the compare and set fails with an error: the key is given back", func(t *testing.T) {
		b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
		boom := errors.New("db down")
		b.fdb.bindErr = func() error { return boom }

		if err := b.bind(t); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
		if _, ok := b.fc.callHolder(idAnswer); ok {
			t.Errorf("Wrong match. the key must be released")
		}
	})

	t.Run("the confbridge lookup fails", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("rpc timeout")
		fx.req.EXPECT().CallV1ConfbridgeGet(gomock.Any(), idConfbridge).Return(nil, boom)
		if err := fx.h.tryBind(context.Background(), testUnboundRow(idPeerSession)); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})

	t.Run("a call lookup that fails is a transient error", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("rpc timeout")
		fx.req.EXPECT().CallV1ConfbridgeGet(gomock.Any(), idConfbridge).Return(cbConnect(map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}), nil)
		fx.req.EXPECT().CallV1CallGet(gomock.Any(), idOriginCall).Return(nil, boom)
		if err := fx.h.tryBind(context.Background(), testUnboundRow(idPeerSession)); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})

	t.Run("a row that is not unbound is left alone", func(t *testing.T) {
		// strict mocks: nothing at all is called
		fx := newFixture(t)
		bound := testUnboundRow(idPeerSession)
		bound.CallID = idAnswer
		if err := fx.h.tryBind(context.Background(), bound); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
		running := testUnboundRow(idPeerSession)
		running.Status = interpret.StatusProgressing
		if err := fx.h.tryBind(context.Background(), running); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
		noRef := testUnboundRow(idPeerSession)
		noRef.PeerCallID = uuid.Nil
		if err := fx.h.tryBind(context.Background(), noRef); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("a confbridge that is gone ends the row", func(t *testing.T) {
		fx := newFixture(t)
		row := testUnboundRow(idPeerSession)
		fx.useFakeDB(row)
		fx.useFakeCache()
		fx.useFakeMedia()
		tm := testNow
		fx.util.EXPECT().TimeNow().Return(&tm).AnyTimes()
		fx.stubCalls(nil)

		if err := fx.h.tryBind(context.Background(), row); err != nil {
			t.Fatalf("Wrong match. got: %v", err)
		}
	})

	t.Run("a confbridge that is not a progressing connect waits", func(t *testing.T) {
		fx := newFixture(t)
		cb := cbConnect(map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer})
		cb.Status = "terminating"
		fx.req.EXPECT().CallV1ConfbridgeGet(gomock.Any(), idConfbridge).Return(cb, nil)
		if err := fx.h.tryBind(context.Background(), testUnboundRow(idPeerSession)); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
	})
}

// Two events race to bind the same row: one wins the compare and set, the other is a no-op, and the media
// is started once.
func Test_tryBind_twoEventsRace(t *testing.T) {
	t.Run("concurrent", func(t *testing.T) {
		b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))

		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_ = b.h.tryBind(context.Background(), b.fdb.get(b.row.ID))
			}()
		}
		close(start)
		wg.Wait()

		b.fdb.mu.Lock()
		binds := len(b.fdb.binds)
		b.fdb.mu.Unlock()
		if binds != 1 {
			t.Errorf("Wrong match. expect: one bind, got: %d", binds)
		}
		if len(b.fm.starts) != 1 {
			t.Errorf("Wrong match. expect: one transcribe start, got: %d", len(b.fm.starts))
		}
		if got := b.fdb.get(b.row.ID); got.Status != interpret.StatusProgressing || got.CallID != idAnswer {
			t.Errorf("Wrong match. got: %s on %s", got.Status, got.CallID)
		}
		if h, _ := b.fc.callHolder(idAnswer); h != b.row.ID {
			t.Errorf("Wrong match. the key of the answering call must stay with the row, got: %s", h)
		}
	})

	// the second event runs completely between the reservation and the compare and set of the first
	t.Run("the other event wins in between: the key of the winner is not released", func(t *testing.T) {
		b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
		var fired atomic.Bool
		b.fdb.onBind = func(id uuid.UUID) {
			if fired.CompareAndSwap(false, true) {
				_ = b.h.tryBind(context.Background(), b.fdb.get(id))
			}
		}

		if err := b.bind(t); err != nil {
			t.Fatalf("Wrong match. got: %v", err)
		}
		if len(b.fm.starts) != 1 {
			t.Errorf("Wrong match. expect: one transcribe start, got: %d", len(b.fm.starts))
		}
		if h, _ := b.fc.callHolder(idAnswer); h != b.row.ID {
			t.Errorf("Wrong match. the key of the row must stay, got: %s", h)
		}
		if got := b.fdb.get(b.row.ID); got.Status != interpret.StatusProgressing || got.CallID != idAnswer {
			t.Errorf("Wrong match. got: %s on %s", got.Status, got.CallID)
		}
	})
}

// The interleaving of an end and a bind never leaks a call key.
func Test_tryBind_interleavedWithAnEnd(t *testing.T) {
	t.Run("the row ends between the reservation and the compare and set", func(t *testing.T) {
		b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
		tm := testNow
		b.util.EXPECT().TimeNow().Return(&tm).AnyTimes()
		var fired atomic.Bool
		b.fdb.onBind = func(id uuid.UUID) {
			if fired.CompareAndSwap(false, true) {
				// the end owns the row: it sees no call and releases nothing
				if won, err := b.h.endAndCleanup(context.Background(), id, interpret.EndReasonCallHangup, "", true); err != nil || !won {
					t.Errorf("Wrong match. the end: %v, %v", won, err)
				}
			}
		}

		if err := b.bind(t); err != nil {
			t.Fatalf("Wrong match. a lost compare and set is no error, got: %v", err)
		}
		if _, ok := b.fc.callHolder(idAnswer); ok {
			t.Errorf("Wrong match. the key reserved by the lost bind must be released")
		}
		got := b.fdb.get(b.row.ID)
		if got.Status != interpret.StatusEnded || got.CallID != uuid.Nil {
			t.Errorf("Wrong match. got: %s on %s", got.Status, got.CallID)
		}
		if len(b.fm.starts) != 0 {
			t.Errorf("Wrong match. no media may start for an ended row")
		}
	})

	t.Run("the row ends after the bind: the end releases the key of the bound call", func(t *testing.T) {
		b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
		if err := b.bind(t); err != nil {
			t.Fatalf("Wrong match. got: %v", err)
		}

		if won, err := b.h.endAndCleanup(context.Background(), b.row.ID, interpret.EndReasonAPIStop, "", true); err != nil || !won {
			t.Fatalf("Wrong match. the end: %v, %v", won, err)
		}
		if _, ok := b.fc.callHolder(idAnswer); ok {
			t.Errorf("Wrong match. the key of the bound call must be released")
		}
		// the end restores the volume of the bound call only
		if v := b.fm.volumeOf(idAnswer); len(v) != 2 || v[1] != 0 {
			t.Errorf("Wrong match. volume of the bound call: %v", v)
		}
		if v := b.fm.volumeOf(idOriginCall); len(v) != 0 {
			t.Errorf("Wrong match. the origin call must not be touched, got: %v", v)
		}
	})
}

// The row ends after the bind and before its flow keys are taken: the end has already run its cleanup and did not
// see the keys, so the bind must release them itself.
func Test_tryBind_endsWhileTheFlowKeysAreTaken(t *testing.T) {
	b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
	tm := testNow
	b.util.EXPECT().TimeNow().Return(&tm).AnyTimes()

	var fired atomic.Bool
	b.fc.flowAcquireHook = func(_ flowKey) {
		if fired.CompareAndSwap(false, true) {
			if won, err := b.h.endAndCleanup(context.Background(), b.row.ID, interpret.EndReasonCallHangup, "", true); err != nil || !won {
				t.Errorf("Wrong match. the end: %v, %v", won, err)
			}
		}
	}

	if err := b.bind(t); err != nil {
		t.Fatalf("Wrong match. got: %v", err)
	}
	if n := b.fc.flowCount(); n != 0 {
		t.Errorf("Wrong match. the flow keys of an ended row must be released, held: %d", n)
	}
	if len(b.fm.starts) != 0 {
		t.Errorf("Wrong match. no media may start for an ended row")
	}
}

// A promotion that fails right after the bind (the call lookup of call-manager fails) ends the row at once.
func Test_tryBind_promotionFailsRightAfterTheBind(t *testing.T) {
	fx := newFixture(t)
	row := testUnboundRow(idPeerSession)
	fdb := fx.useFakeDB(row)
	fc := fx.useFakeCache()
	fc.preloadConfbridge(idConfbridge, row.ID)
	fm := fx.useFakeMedia()
	tm := testNow
	fx.util.EXPECT().TimeNow().Return(&tm).AnyTimes()

	fx.req.EXPECT().CallV1ConfbridgeGet(gomock.Any(), gomock.Any()).Return(cbConnect(map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}), nil).AnyTimes()
	var reads atomic.Int32
	fx.req.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*cmcall.Call, error) {
		// the two reads of the bind succeed, the read of the promotion fails
		if reads.Add(1) > 2 {
			return nil, errors.New("rpc timeout")
		}
		return answered(id), nil
	}).AnyTimes()

	if err := fx.h.tryBind(context.Background(), row); err != nil {
		t.Fatalf("Wrong match. got: %v", err)
	}
	got := fdb.get(row.ID)
	if got.Status != interpret.StatusFailed || got.EndReason != interpret.EndReasonStartFailed {
		t.Errorf("Wrong match. expect: failed/start_failed, got: %s/%s", got.Status, got.EndReason)
	}
	if _, ok := fc.callHolder(idAnswer); ok {
		t.Errorf("Wrong match. the key must be released")
	}
	if len(fm.starts) != 0 {
		t.Errorf("Wrong match. no media may start")
	}
}

// The hangup of the origin call ends the unbound peer row end to end, and touches no media.
func Test_hangupOfTheOrigin_endsTheUnboundPeerRow(t *testing.T) {
	fx := newFixture(t)
	row := testUnboundRow(idPeerSession)
	fdb := fx.useFakeDB(row)
	fc := fx.useFakeCache()
	fc.preloadConfbridge(idConfbridge, row.ID)
	fm := fx.useFakeMedia()
	done := make(chan struct{})
	fm.onEvent = func(ev string) {
		if ev == interpret.EventTypeInterpretEnded {
			onceCloser(done)()
		}
	}

	// interpret_speakers = peer: no session has the origin call, only the unbound row refers to it
	if err := fx.h.EventCMCallHangup(context.Background(), mkCall(idOriginCall, cmcall.StatusHangup)); err != nil {
		t.Fatalf("Wrong match. got: %v", err)
	}
	waitDone(t, done)

	got := fdb.get(row.ID)
	if got.Status != interpret.StatusEnded || got.EndReason != interpret.EndReasonCallHangup {
		t.Errorf("Wrong match. got: %s/%s", got.Status, got.EndReason)
	}
	if fm.countVolume() != 0 || len(fm.stoppedTr) != 0 || len(fm.deletedSpk) != 0 {
		t.Errorf("Wrong match. an unbound row has no media")
	}
	if fc.confbridgeHas(idConfbridge, row.ID) {
		t.Errorf("Wrong match. the row must leave the confbridge set")
	}
}

// The hangup query only matches unbound peer rows: a bound row of the same peer call stays.
func Test_hangupOfTheOrigin_doesNotEndABoundPeerRow(t *testing.T) {
	b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
	if err := b.bind(t); err != nil {
		t.Fatalf("Wrong match. got: %v", err)
	}

	// the bound row is found through its own call key only: the hangup of the origin call has none
	if err := b.h.EventCMCallHangup(context.Background(), mkCall(idOriginCall, cmcall.StatusHangup)); err != nil {
		t.Fatalf("Wrong match. got: %v", err)
	}
	if got := b.fdb.get(b.row.ID); got.Status != interpret.StatusProgressing {
		t.Errorf("Wrong match. got: %s", got.Status)
	}
}

// The reaper tries to bind the unbound rows on every pass, and leaves the expired ones to the expiry.
func Test_reapOnce_bindRetry(t *testing.T) {
	t.Run("an unbound row is bound and promoted", func(t *testing.T) {
		b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
		b.fx().db.EXPECT().InterpretReapCandidates(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&interpret.ReapCandidates{}, nil)

		b.h.reapOnce(context.Background())

		if got := b.fdb.get(b.row.ID); got.Status != interpret.StatusProgressing || got.CallID != idAnswer {
			t.Errorf("Wrong match. got: %s on %s", got.Status, got.CallID)
		}
	})

	t.Run("an expired row is not bound", func(t *testing.T) {
		fx := newFixture(t)
		row := testUnboundRow(idPeerSession)
		old := testNow.Add(-pendingTimeout - time.Second)
		row.TMCreate = &old
		fx.useFakeDB(row)
		fx.useFakeCache()
		fx.useFakeMedia()
		// strict call reads: a bind attempt would read the confbridge
		fx.db.EXPECT().InterpretReapCandidates(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&interpret.ReapCandidates{}, nil)

		fx.h.reapOnce(context.Background())
	})

	t.Run("the listing fails", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretReapCandidates(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&interpret.ReapCandidates{}, nil)
		fx.db.EXPECT().InterpretListUnbound(gomock.Any(), uint64(unboundRetryLimit)).Return(nil, errors.New("db down"))
		fx.h.reapOnce(context.Background())
	})

	t.Run("a bind error is logged and does not stop the pass", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretReapCandidates(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&interpret.ReapCandidates{}, nil)
		fx.db.EXPECT().InterpretListUnbound(gomock.Any(), uint64(unboundRetryLimit)).Return([]*interpret.Interpret{testUnboundRow(idPeerSession)}, nil)
		fx.req.EXPECT().CallV1ConfbridgeGet(gomock.Any(), idConfbridge).Return(nil, errors.New("rpc timeout"))
		fx.h.reapOnce(context.Background())
	})
}

func (b *bindFixture) fx() *fixture { return b.fixture }

// Media isolation over the whole life of a session (design 3.1): start, reconcile, rotation and end touch the
// own call only, whichever side the connect had. Strict on the facts that are recorded: no transcribe, speaking
// or volume request names the other call, and the other call has no key.
func Test_mediaIsolation_lifecycle(t *testing.T) {
	tests := []struct {
		name string

		origin *interpret.Options
		peer   *interpret.Options

		own   uuid.UUID
		other uuid.UUID
	}{
		{name: "origin only", origin: &optsOrigin, own: idOriginCall, other: idPeerCall},
		{name: "peer only", peer: &optsPeer, own: idPeerCall, other: idOriginCall},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.sequenceUUIDs(idSession, idOriginTr, tid(601))
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
			fdb := fx.useFakeDB()
			fc := fx.useFakeCache()
			fm := fx.useFakeMedia()
			tm := testNow
			fx.util.EXPECT().TimeNow().Return(&tm).AnyTimes()
			fx.stubCalls(cbPair(), mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing))

			rows, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, tt.origin, tt.peer)
			if err != nil || len(rows) != 1 || rows[0].Status != interpret.StatusProgressing {
				t.Fatalf("Wrong match. got: %v, %v", rows, err)
			}
			if rows[0].CallID != tt.own {
				t.Fatalf("Wrong match. the session call: %s", rows[0].CallID)
			}

			// reconcile and rotation
			fx.h.reconcileOne(context.Background(), fdb.get(idSession))
			fx.now = testNow.Add(rotationAge)
			fx.h.rotate(context.Background(), fdb.get(idSession))

			// the end
			stopped, errStop := fx.h.StopByConfbridge(context.Background(), idConfbridge)
			if errStop != nil || len(stopped) != 1 {
				t.Fatalf("Wrong match. got: %v, %v", stopped, errStop)
			}
			deadline := time.Now().Add(5 * time.Second)
			for fdb.get(idSession).Status != interpret.StatusEnded && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			if got := fdb.get(idSession); got.Status != interpret.StatusEnded {
				t.Fatalf("Wrong match. expect: ended, got: %s", got.Status)
			}

			fm.mu.Lock()
			defer fm.mu.Unlock()
			for _, s := range fm.starts {
				if s.callID != tt.own {
					t.Errorf("Wrong match. a transcribe names the other call: %+v", s)
				}
			}
			if len(fm.starts) != 2 { // the start and the rotation
				t.Errorf("Wrong match. expect: 2 transcribe starts (start and rotation), got: %d", len(fm.starts))
			}
			for _, sp := range fm.speakings {
				if sp.callID != tt.own {
					t.Errorf("Wrong match. a speaking names the other call: %+v", sp)
				}
			}
			if v := fm.volumes[tt.other]; len(v) != 0 {
				t.Errorf("Wrong match. the other call has volume requests: %v", v)
			}
			if v := fm.volumes[tt.own]; len(v) != 2 || v[1] != 0 {
				t.Errorf("Wrong match. the own call: attenuate at the start, restore at the end, got: %v", v)
			}
			if _, ok := fc.callHolder(tt.other); ok {
				t.Errorf("Wrong match. the other call must never hold a key")
			}
		})
	}
}

// A lost bind whose row cannot be read must not release the key: it may be the key of the winner. It
// expires by its TTL.
func Test_tryBind_lostBindUnreadableRow_keepsTheKey(t *testing.T) {
	b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
	tm := testNow
	b.util.EXPECT().TimeNow().Return(&tm).AnyTimes()
	b.fdb.onBind = func(id uuid.UUID) {
		// the row is not initiating any more, and the database cannot be read afterwards
		b.fdb.mutate(id, func(r *interpret.Interpret) { r.Status = interpret.StatusEnding })
		b.fdb.getErr = func(int) error { return errors.New("db down") }
	}

	if err := b.bind(t); err != nil {
		t.Fatalf("Wrong match. a lost compare and set is no error, got: %v", err)
	}
	if h, ok := b.fc.callHolder(idAnswer); !ok || h != b.row.ID {
		t.Errorf("Wrong match. the key must be kept when the row cannot be read, got: %s, %v", h, ok)
	}
}

// A late loser whose row was bound to the call and has already ended must not keep the key it reserved:
// the ended row released its own key before, so a kept key would block the call until the expiry.
func Test_tryBind_lostBindEndedRowBoundToTheCall_releasesTheKey(t *testing.T) {
	b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))
	tm := testNow
	b.util.EXPECT().TimeNow().Return(&tm).AnyTimes()
	b.fdb.onBind = func(id uuid.UUID) {
		b.fdb.mutate(id, func(r *interpret.Interpret) {
			r.Status = interpret.StatusEnded
			r.CallID = idAnswer
		})
	}

	if err := b.bind(t); err != nil {
		t.Fatalf("Wrong match. a lost compare and set is no error, got: %v", err)
	}
	if h, ok := b.fc.callHolder(idAnswer); ok {
		t.Errorf("Wrong match. the key must be released for an ended row, got: %s", h)
	}
}
