package queuecallhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	fmaction "monorepo/bin-flow-manager/models/action"

	"monorepo/bin-queue-manager/models/queuecall"
)

// a second trigger which passed the status check before the first dial finished.
func Test_reassign_lateSecondDialKeepsTheLiveAssignment(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 2)
	w.start(ctx)
	before := *w.h.attemptGet(ctx, wid(widQC))

	if _, err := w.h.Execute(ctx, wid(widQC), w.agents[1].ID); err == nil {
		t.Fatalf("Wrong match. expect: error")
	}
	if res := w.h.attemptGet(ctx, wid(widQC)); res.FlowID != before.FlowID || len(w.dialed) != 1 {
		t.Fatalf("the attempt must stay. attempt: %v, dialed: %v", res, w.dialed)
	}

	w.agentAnswers(ctx, 1)
	if len(w.forwards) != 1 {
		t.Errorf("the answering agent must get the caller. forwards: %v", w.forwards)
	}
}

// a slow judgement of an earlier dial must not roll back the next one.
func Test_reassign_staleRollbackKeepsTheNewDial(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 2)
	w.start(ctx)
	old := *w.get()

	w.ringEnds(ctx)
	current := w.get().GroupcallID

	res, err := w.h.rollback(ctx, &old, true, false)
	if err != nil || res.Status != queuecall.StatusConnecting || res.GroupcallID != current {
		t.Fatalf("Wrong match. res: %v, err: %v", res, err)
	}
	if len(w.reserved) != 1 || len(w.hungupGC) != 1 {
		t.Errorf("the new dial must stay. reserved: %v, hungup: %v", w.reserved, w.hungupGC)
	}
}

// the move of a rolled back assignment reaches the caller late.
func Test_reassign_waitingCallerJoiningIsBroughtBack(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 0)
	w.caller().Action = fmaction.Action{ID: wid(widForward), Type: fmaction.TypeConfbridgeJoin}
	w.af.CurrentAction.ID = wid(widForward)

	w.join(ctx, wid(widCaller))
	if w.get().Status != queuecall.StatusWaiting {
		t.Fatalf("no agent, not served. status: %s", w.get().Status)
	}

	w.h.HealthCheck(ctx, wid(widQC), 0)
	if len(w.forwards) != 1 || w.forwards[0] != wid(widQC) {
		t.Errorf("expected the move to the queue's sleep. forwards: %v", w.forwards)
	}
}

func Test_reassign_releaseRetryKeepsAReservationInUse(t *testing.T) {
	tests := []struct {
		name   string
		locked bool

		expectPending int
	}{
		{name: "reserved again by the same queuecall", expectPending: 0},
		{name: "assignment in progress", locked: true, expectPending: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			w := newWorld(t, 1)
			w.start(ctx)
			agentID := w.get().ServiceAgentID
			w.h.storeSetAdd(ctx, keyReleaseSet, agentID.String()+":"+wid(widQC).String())
			if tt.locked {
				w.h.storeSet(ctx, keyAssign(wid(widQC)), assignLockDial, assignLockTTL)
			}

			w.h.retryReleases(ctx)

			if w.reserved[agentID] == uuid.Nil || len(w.h.storeSetMembers(ctx, keyReleaseSet)) != tt.expectPending {
				t.Errorf("Wrong match. reserved: %v", w.reserved)
			}
		})
	}
}

// a slow judgement of an earlier dial must not move the caller.
func Test_reassign_staleJudgementDoesNotMoveTheCaller(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 2)
	w.start(ctx)
	old := *w.get()
	w.ringEnds(ctx)

	w.h.moveCaller(ctx, &old, "")
	delete(w.qc, wid(widQC))
	w.h.moveCaller(ctx, &old, "")

	if len(w.forwards) != 0 {
		t.Errorf("Wrong match. forwards: %v", w.forwards)
	}
}

// no dial starts while a reservation is being released: the release would remove the new reservation.
func Test_reassign_noDialDuringARelease(t *testing.T) {
	tests := []struct {
		name    string
		release func(ctx context.Context, w *world)
	}{
		{
			name: "dead assignment",
			release: func(ctx context.Context, w *world) {
				_ = w.h.attemptSet(ctx, wid(widQC), &attempt{AgentID: w.agents[0].ID, FlowID: wid(900), StartedAt: time.Now().Add(-deadAttemptAfter - time.Second)})
				w.h.releaseDeadAttempt(ctx, w.get())
			},
		},
		{
			name: "release retry",
			release: func(ctx context.Context, w *world) {
				w.h.storeSetAdd(ctx, keyReleaseSet, w.agents[0].ID.String()+":"+wid(widQC).String())
				w.h.retryReleases(ctx)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			w := newWorld(t, 1)

			var errDial error
			w.onRelease = func() {
				_, errDial = w.h.Execute(ctx, wid(widQC), w.agents[0].ID)
			}
			tt.release(ctx, w)

			if !errors.Is(errDial, errAssignInProgress) || len(w.dialed) != 0 {
				t.Fatalf("Wrong match. err: %v, dialed: %v", errDial, w.dialed)
			}

			// the lock is gone after the release.
			w.onRelease = nil
			w.start(ctx)
			if len(w.dialed) != 1 {
				t.Errorf("Wrong match. dialed: %v", w.dialed)
			}
		})
	}
}

// an assignment finishes between the event's read of the queuecall and the lock check. the joining agent
// is the assigned one and must not be hung up.
func Test_reassign_justAssignedAgentIsNotHungUp(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 0)
	w.afterGet = func() {
		w.qc[wid(widQC)].Status = queuecall.StatusConnecting
	}

	w.join(ctx, wid(3001))

	if len(w.hungup) != 0 {
		t.Errorf("Wrong match. hungup: %v", w.hungup)
	}
}

// an agent of an earlier ring joins while a reservation is being released. no dial judges it later.
func Test_reassign_lateAgentIsHungUpDuringARelease(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)
	_ = w.h.attemptSet(ctx, wid(widQC), &attempt{AgentID: w.agents[0].ID, FlowID: wid(900), StartedAt: time.Now().Add(-deadAttemptAfter - time.Second)})
	w.onRelease = func() {
		w.join(ctx, wid(3001))
	}

	w.h.releaseDeadAttempt(ctx, w.get())

	if len(w.hungup) != 1 || w.hungup[0] != wid(3001) {
		t.Errorf("Wrong match. hungup: %v", w.hungup)
	}
}
