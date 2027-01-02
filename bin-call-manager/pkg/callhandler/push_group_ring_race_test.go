package callhandler

// These tests fix the order of two paths which run at once in production, instead of leaving it to the scheduler.

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/pushring"
	"monorepo/bin-call-manager/pkg/pushringhandler"
)

const raceTimeout = 5 * time.Second

func waitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(raceTimeout):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// gatedPushRing holds the first ring lookup made after it is armed, before the ring is read.
type gatedPushRing struct {
	pushringhandler.PushRingHandler

	t       *testing.T
	armed   atomic.Bool
	reached chan struct{}
	release chan struct{}
}

func (g *gatedPushRing) GroupGet(ctx context.Context, groupcallID uuid.UUID) *pushring.GroupRing {
	if g.armed.CompareAndSwap(true, false) {
		close(g.reached)
		select {
		case <-g.release:
		case <-time.After(raceTimeout):
			g.t.Error("the ring lookup was not released")
		}
	}

	return g.PushRingHandler.GroupGet(ctx, groupcallID)
}

// staleHangup starts a ring with one SIP leg and ends that leg. The evaluation of the groupcall has read it with no leg
// left and stops before it reads the ring. resume lets it finish.
func staleHangup(t *testing.T) (w *ringWorld, id uuid.UUID, resume func()) {
	t.Helper()
	w, id, sip := sipWorld(t, 1)

	g := &gatedPushRing{PushRingHandler: w.pushRing, t: t, reached: make(chan struct{}), release: make(chan struct{})}
	w.groups.SetPushRingHandler(g)
	g.armed.Store(true)

	done := make(chan struct{})
	go func() {
		defer close(done)
		w.endCall(sip[0])
	}()

	release := sync.OnceFunc(func() { close(g.release) })
	resume = func() {
		release()
		waitSignal(t, done, "the end of the SIP leg")
	}
	// the goroutine ends before the database is closed, whatever the test does.
	t.Cleanup(resume)
	waitSignal(t, g.reached, "the evaluation of the groupcall")

	return w, id, resume
}

// an evaluation which read the groupcall before the app was added must not hang up the groupcall the app took.
func Test_groupRing_staleHangup(t *testing.T) {
	t.Run("the app answers meanwhile", func(t *testing.T) {
		w, id, resume := staleHangup(t)

		w.accept(w.ticket(0), "app-channel")
		resume()

		gc := w.group(id)
		if gc.Status != groupcall.StatusProgressing || gc.CallCount != 1 || gc.AnswerCallID == uuid.Nil {
			t.Fatalf("the answered groupcall was changed. status: %s, count: %d, answer: %s", gc.Status, gc.CallCount, gc.AnswerCallID)
		}
		if n := w.eventCount(groupcall.EventTypeGroupcallHangup); n != 0 {
			t.Fatalf("wrong hangup event count: %d", n)
		}

		// the groupcall ends with the call of the app.
		c, err := w.db.CallGet(w.ctx, gc.AnswerCallID)
		if err != nil {
			t.Fatalf("could not get the app call. err: %v", err)
		}
		// the flow stub of the world returns an error after the call is progressing.
		_ = w.calls.updateStatusProgressing(w.ctx, &channel.Channel{ID: "app-channel"}, c)
		w.endCall(c.ID)
		if gc := w.group(id); gc.Status != groupcall.StatusHangup || gc.CallCount != 0 {
			t.Errorf("the groupcall did not end. status: %s, count: %d", gc.Status, gc.CallCount)
		}
		if n := w.eventCount(groupcall.EventTypeGroupcallHangup); n != 1 {
			t.Errorf("wrong hangup event count: %d", n)
		}
	})

	t.Run("the accept is interrupted", func(t *testing.T) {
		w, id, resume := staleHangup(t)

		claim, err := w.pushRing.TicketClaim(w.ctx, w.ticket(0))
		if err != nil || claim == nil || claim.Group == nil {
			t.Fatalf("could not claim. claim: %v, err: %v", claim, err)
		}
		if _, err := w.groups.PushRingAddCall(w.ctx, id, claim.CallID); err != nil {
			t.Fatalf("could not add. err: %v", err)
		}

		// the stale evaluation runs after the ring was closed and before the leg of the accept is removed.
		closed := false
		w.pushRing.SetGroupEnded(func(ctx context.Context, r *pushring.GroupRing, forced bool) {
			closed = forced
			resume()
			w.groups.PushRingEnded(ctx, r, forced)
		})
		w.pushRing.SetClock(func() time.Time { return time.Now().Add(2 * time.Minute) })
		if err := w.pushRing.Expire(w.ctx, w.expires[1]); err != nil {
			t.Fatalf("could not expire. err: %v", err)
		}

		if !closed {
			t.Fatalf("the claimed ring was not closed")
		}
		if gc := w.group(id); gc.Status != groupcall.StatusHangup || gc.CallCount != 0 {
			t.Errorf("the interrupted accept was not cleaned up. status: %s, count: %d", gc.Status, gc.CallCount)
		}
		if n := w.eventCount(groupcall.EventTypeGroupcallHangup); n != 1 {
			t.Errorf("wrong hangup event count: %d", n)
		}
	})
}

// laggedPushRing returns from the start of a ring only after that ring ended.
type laggedPushRing struct {
	pushringhandler.PushRingHandler

	t     *testing.T
	ended chan struct{}
}

func (l *laggedPushRing) GroupStart(ctx context.Context, r *pushring.GroupRing, devices []uuid.UUID, window time.Duration) bool {
	res := l.PushRingHandler.GroupStart(ctx, r, devices, window)
	select {
	case <-l.ended:
	case <-time.After(raceTimeout):
		l.t.Error("the ring did not end")
	}

	return res
}

// every push may fail before the start of the groupcall looks at it again. An extension without a contact then has
// nothing to ring.
func Test_groupRing_failedBeforeStartReturns(t *testing.T) {
	for _, e := range ringEntries {
		if !e.extension {
			continue
		}
		t.Run(e.name, func(t *testing.T) {
			w := newRingWorld(t)
			w.pushFails = true
			l := &laggedPushRing{PushRingHandler: w.pushRing, t: t, ended: make(chan struct{})}
			w.groups.SetPushRingHandler(l)
			w.pushRing.SetGroupEnded(func(ctx context.Context, r *pushring.GroupRing, forced bool) {
				w.groups.PushRingEnded(ctx, r, forced)
				close(l.ended)
			})

			master := uuid.Nil
			if e.master {
				master = w.masterCall()
			}
			id := uuid.Must(uuid.NewV4())
			destinations := []commonaddress.Address{{Type: commonaddress.TypeExtension, Target: w.extID.String(), TargetName: "1000"}}
			_, err := w.groups.Start(w.ctx, id, w.customerID, uuid.Must(uuid.NewV4()), &commonaddress.Address{Type: commonaddress.TypeTel}, destinations, master, uuid.Nil, groupcall.RingMethodRingAll, groupcall.AnswerMethodHangupOthers, "", nil, 0)

			var ve *cerrors.VoipbinError
			if !errors.As(err, &ve) || ve.Reason != "EXTENSION_NOT_REGISTERED" {
				t.Errorf("wrong error. err: %v", err)
			}
			if gc := w.group(id); gc.Status != groupcall.StatusHangup {
				t.Errorf("wrong status: %s", gc.Status)
			}
			if n := w.eventCount(groupcall.EventTypeGroupcallHangup); n != 1 {
				t.Errorf("wrong hangup event count: %d", n)
			}
		})
	}
}
