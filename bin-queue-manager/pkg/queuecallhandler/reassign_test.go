package queuecallhandler

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	amagent "monorepo/bin-agent-manager/models/agent"
	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmstack "monorepo/bin-flow-manager/models/stack"

	"monorepo/bin-queue-manager/models/queuecall"
)

func Test_reassign_noAnswerRingsTheNextAgentAtOnce(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 3)

	w.start(ctx)
	if w.get().Status != queuecall.StatusConnecting || len(w.dialed) != 1 {
		t.Fatalf("expected one ringing agent. status: %s, dialed: %v", w.get().Status, w.dialed)
	}
	if len(w.forwards) != 0 {
		t.Fatalf("the caller must keep waiting while the agent rings. forwards: %v", w.forwards)
	}

	first := w.get().GroupcallID
	w.ringEnds(ctx)
	w.ringEnds(ctx)

	if len(w.dialed) != 3 {
		t.Fatalf("expected the next agents. dialed: %v", w.dialed)
	}
	if w.dialed[1] == w.dialed[0] || w.dialed[2] == w.dialed[0] || w.dialed[2] == w.dialed[1] {
		t.Errorf("an agent not rung yet must be preferred. dialed: %v", w.dialed)
	}
	if !slices.Contains(w.hungupGC, first) || len(w.reserved) != 1 {
		t.Errorf("the ended ring must be cleaned up. hungup: %v, reserved: %v", w.hungupGC, w.reserved)
	}
	if slices.Contains(w.events, queuecall.EventTypeQueuecallServiced) || w.get().TMService != nil {
		t.Errorf("nothing is served before an answer. events: %v", w.events)
	}
}

func Test_reassign_singleAgentCooldown(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)

	w.start(ctx)
	w.ringEnds(ctx)
	w.start(ctx)
	w.h.EventAMAgentAvailable(ctx, w.agents[0])
	if len(w.dialed) != 1 {
		t.Fatalf("the agent must rest after a missed ring. dialed: %v", w.dialed)
	}

	w.h.storeDelete(ctx, keyCooldown(w.agents[0].ID))
	w.start(ctx)
	if len(w.dialed) != 2 {
		t.Errorf("the agent must be rung again after the rest. dialed: %v", w.dialed)
	}
}

func Test_reassign_rejectedAfterAnswerHasNoCooldown(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)

	w.start(ctx)
	w.gc().AnswerCallID = wid(3999)
	w.ringEnds(ctx)

	if len(w.dialed) != 2 {
		t.Errorf("an agent who answered and left early is not resting. dialed: %v", w.dialed)
	}
}

func Test_reassign_answerThenService(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 2)

	w.start(ctx)
	agentCall := w.agentAnswers(ctx, 1)
	if len(w.forwards) != 1 || w.forwards[0] != wid(widForward) {
		t.Fatalf("the caller must be moved on the answer. forwards: %v", w.forwards)
	}
	if w.get().Status != queuecall.StatusConnecting {
		t.Fatalf("not served before the caller joined. status: %s", w.get().Status)
	}

	// repeated triggers are throttled.
	w.h.evaluate(ctx, wid(widQC), false)
	if len(w.forwards) != 1 {
		t.Errorf("the move must be throttled. forwards: %v", w.forwards)
	}

	// an agent's ring which ends while the caller is moving must not roll the queuecall back.
	w.gc().Status = cmgroupcall.StatusProgressing
	w.join(ctx, wid(widCaller))
	if w.get().Status != queuecall.StatusService || len(w.hungup) != 0 {
		t.Fatalf("expected service. status: %s, hungup: %v", w.get().Status, w.hungup)
	}

	start := time.Now().Add(-5 * time.Second)
	w.get().TMService = &start
	w.leave(ctx, agentCall)
	w.leave(ctx, wid(widCaller))
	if w.get().Status != queuecall.StatusDone {
		t.Fatalf("expected done. status: %s", w.get().Status)
	}
	if d := w.get().DurationService; d < 4000 || d > 10000 {
		t.Errorf("the service duration must cover the conversation only. duration: %d", d)
	}
}

func Test_reassign_pushAnswerThroughMasterGroupcall(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)

	w.start(ctx)
	gc := w.gc()
	child := &cmgroupcall.Groupcall{FlowID: wid(4000), MasterGroupcallID: gc.ID}
	child.ID = wid(4001)
	w.groupcalls[child.ID] = child
	call := &cmcall.Call{FlowID: wid(4000), GroupcallID: child.ID}
	call.ID = wid(4002)
	w.calls[call.ID] = call

	w.join(ctx, call.ID)
	if len(w.hungup) != 0 || len(w.forwards) != 1 {
		t.Errorf("the push answered leg is the agent. hungup: %v, forwards: %v", w.hungup, w.forwards)
	}
}

func Test_reassign_strangerIsHungUp(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 2)

	stranger := &cmcall.Call{FlowID: wid(5000)}
	stranger.ID = wid(5001)
	w.calls[stranger.ID] = stranger

	// while waiting: the late answer of an earlier ring.
	w.join(ctx, stranger.ID)
	if len(w.hungup) != 1 {
		t.Fatalf("expected the late leg to be hung up. hungup: %v", w.hungup)
	}

	// while connecting.
	w.start(ctx)
	w.join(ctx, stranger.ID)
	if len(w.hungup) != 2 || len(w.forwards) != 0 {
		t.Errorf("a stranger is not the agent. hungup: %v, forwards: %v", w.hungup, w.forwards)
	}
}

func Test_reassign_strangerCannotBeChecked(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)
	w.start(ctx)

	// unknown call: neither the agent nor hung up.
	w.join(ctx, wid(5002))
	// a call whose groupcall can not be read.
	call := &cmcall.Call{FlowID: wid(5000), GroupcallID: wid(5003)}
	call.ID = wid(5004)
	w.calls[call.ID] = call
	w.join(ctx, call.ID)

	if len(w.hungup) != 0 || len(w.forwards) != 0 {
		t.Errorf("an unverified call is left alone. hungup: %v, forwards: %v", w.hungup, w.forwards)
	}
}

func Test_reassign_lostCallerJoinedEventKeepsTheConversation(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)

	w.start(ctx)
	w.agentAnswers(ctx, 1)
	inBridge(w.bridge(), wid(widCaller))
	w.gc().Status = cmgroupcall.StatusHangup

	// only the periodic check runs.
	w.h.Reconcile(ctx)
	if w.get().Status != queuecall.StatusService || len(w.hungup) != 0 {
		t.Errorf("expected service. status: %s, hungup: %v", w.get().Status, w.hungup)
	}
}

func Test_reassign_conversationEndedBeforeItWasRecorded(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)

	w.start(ctx)
	w.agentAnswers(ctx, 1)
	// the caller joined but the confbridge could not be read, and it ended before the next check.
	w.errBridge = errWorld
	w.join(ctx, wid(widCaller))
	w.errBridge = nil
	w.bridge().Status = cmconfbridge.StatusTerminated
	w.bridge().ChannelCallIDs = nil
	w.h.HealthCheck(ctx, wid(widQC), 0)

	if w.get().Status != queuecall.StatusDone {
		t.Errorf("expected done. status: %s", w.get().Status)
	}
}

func Test_reassign_end(t *testing.T) {
	tests := []struct {
		name  string
		setup func(ctx context.Context, w *world)
	}{
		{"the confbridge ended before the caller joined", func(ctx context.Context, w *world) {
			w.bridge().Status = cmconfbridge.StatusTerminated
		}},
		{"the agent left the caller alone in the confbridge", func(ctx context.Context, w *world) {
			w.bridge().ChannelCallIDs = map[string]uuid.UUID{"a": wid(widCaller)}
			w.gc().Status = cmgroupcall.StatusHangup
		}},
		{"the caller's call ended", func(ctx context.Context, w *world) {
			w.agentAnswers(ctx, 1)
			w.h.storeDelete(ctx, keyForward(wid(widQC)), keyForwarded(wid(widQC), w.get().GroupcallID))
			w.caller().Status = cmcall.StatusHangup
		}},
		{"the caller is not in the queue anymore", func(ctx context.Context, w *world) {
			w.af.CurrentStackID = fmstack.IDMain
			w.agentAnswers(ctx, 1)
		}},
		{"the caller could not join in time", func(ctx context.Context, w *world) {
			w.agentAnswers(ctx, 1)
			w.h.storeSet(ctx, keyForwarded(wid(widQC), w.get().GroupcallID), "1", storeTTL)
		}},
		{"the agent left after the caller was asked to move", func(ctx context.Context, w *world) {
			id := w.agentAnswers(ctx, 1)
			w.gc().Status = cmgroupcall.StatusHangup
			w.leave(ctx, id)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			w := newWorld(t, 1)
			w.start(ctx)

			tt.setup(ctx, w)
			w.h.evaluate(ctx, wid(widQC), false)

			if w.get().Status != queuecall.StatusAbandoned {
				t.Fatalf("expected abandoned. status: %s", w.get().Status)
			}
			if len(w.reserved) != 0 || w.exitCalls == 0 {
				t.Errorf("the agent must be released and the caller moved. reserved: %v, exits: %d", w.reserved, w.exitCalls)
			}
		})
	}
}

func Test_reassign_moveCallerWaits(t *testing.T) {
	tests := []struct {
		name  string
		setup func(w *world)
	}{
		{"the call can not be read", func(w *world) { w.errCallGet = errWorld }},
		{"the flow can not be read", func(w *world) { w.errFlowGet = errWorld }},
		{"the caller is joining", func(w *world) {
			w.caller().Action = fmaction.Action{ID: wid(widForward), Type: fmaction.TypeConfbridgeJoin}
		}},
		{"the move is about to enter the queue stack", func(w *world) {
			w.af.CurrentStackID = fmstack.IDMain
			w.af.ForwardStackID = wid(widQC)
			w.errForward = errWorld
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			w := newWorld(t, 1)
			w.start(ctx)
			tt.setup(w)

			w.agentAnswers(ctx, 1)

			if w.get().Status != queuecall.StatusConnecting {
				t.Errorf("expected connecting. status: %s", w.get().Status)
			}
		})
	}
}

func Test_reassign_evaluateLeavesUnknownStateAlone(t *testing.T) {
	tests := []struct {
		name  string
		setup func(ctx context.Context, w *world)

		expectRes bool
	}{
		{"not connecting", func(ctx context.Context, w *world) { w.get().Status = queuecall.StatusWaiting }, false},
		{"no queuecall", func(ctx context.Context, w *world) { delete(w.qc, wid(widQC)) }, false},
		{"no attempt record", func(ctx context.Context, w *world) { w.h.storeDelete(ctx, keyAttempt(wid(widQC))) }, false},
		{"broken attempt record", func(ctx context.Context, w *world) { w.h.storeSet(ctx, keyAttempt(wid(widQC)), "{", storeTTL) }, false},
		{"the record of another dial", func(ctx context.Context, w *world) { w.gc().FlowID = wid(6000) }, false},
		{"the groupcall can not be read", func(ctx context.Context, w *world) { w.errGCGet = errWorld }, true},
		{"the confbridge can not be read", func(ctx context.Context, w *world) { w.errBridge = errWorld }, true},
		{"the rollback fails", func(ctx context.Context, w *world) {
			w.gc().Status = cmgroupcall.StatusHangup
			w.errRollback = errWorld
		}, true},
		{"a long ring is left alone", func(ctx context.Context, w *world) {
			old := time.Now().Add(-time.Hour)
			w.get().TMUpdate = &old
			w.h.Reconcile(ctx)
		}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			w := newWorld(t, 1)
			w.start(ctx)
			tt.setup(ctx, w)

			if res := w.h.evaluate(ctx, wid(widQC), false); res != tt.expectRes {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRes, res)
			}
			if len(w.hungupGC) != 0 {
				t.Errorf("a live ring must not be cut. hungup: %v", w.hungupGC)
			}
		})
	}
}

func Test_reassign_missingGroupcallRollsBack(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 2)
	w.start(ctx)
	delete(w.groupcalls, w.get().GroupcallID)

	w.h.evaluate(ctx, wid(widQC), false)

	if len(w.dialed) != 2 {
		t.Errorf("expected the next agent. dialed: %v", w.dialed)
	}
}

func Test_reassign_waitTimeout(t *testing.T) {
	tests := []struct {
		name  string
		setup func(ctx context.Context, w *world)
		run   func(ctx context.Context, w *world)

		expectStatus queuecall.Status
	}{
		{"timeout while waiting", nil, func(ctx context.Context, w *world) { w.h.TimeoutWait(ctx, wid(widQC)) }, queuecall.StatusAbandoned},
		{"assignment", nil, func(ctx context.Context, w *world) { w.start(ctx) }, queuecall.StatusAbandoned},
		{"health check", nil, func(ctx context.Context, w *world) { w.h.HealthCheck(ctx, wid(widQC), 0) }, queuecall.StatusAbandoned},
		{"agent becomes available", nil, func(ctx context.Context, w *world) { w.h.EventAMAgentAvailable(ctx, w.agents[0]) }, queuecall.StatusAbandoned},
		{"after a missed ring", func(ctx context.Context, w *world) { w.start(ctx) }, func(ctx context.Context, w *world) { w.ringEnds(ctx) }, queuecall.StatusAbandoned},
		{"not applied while the agent rings", func(ctx context.Context, w *world) { w.start(ctx) }, func(ctx context.Context, w *world) { w.h.HealthCheck(ctx, wid(widQC), 0) }, queuecall.StatusConnecting},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			w := newWorld(t, 2)
			if tt.setup != nil {
				tt.setup(ctx, w)
			}
			old := time.Now().Add(-time.Minute)
			w.get().TMCreate = &old
			w.get().TimeoutWait = 10000

			tt.run(ctx, w)

			if w.get().Status != tt.expectStatus {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectStatus, w.get().Status)
			}
		})
	}
}

func Test_reassign_kick(t *testing.T) {
	tests := []struct {
		name  string
		setup func(ctx context.Context, w *world)
	}{
		{"during the wait flow", func(ctx context.Context, w *world) {}},
		{"while the agent rings", func(ctx context.Context, w *world) { w.start(ctx) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			w := newWorld(t, 1)
			tt.setup(ctx, w)

			res, err := w.h.Kick(ctx, wid(widQC))
			if err != nil || res.Status != queuecall.StatusAbandoned {
				t.Fatalf("Wrong match. res: %v, err: %v", res, err)
			}
			if w.exitCalls != 1 || len(w.reserved) != 0 {
				t.Errorf("expected the caller moved and the agent released. exits: %d, reserved: %v", w.exitCalls, w.reserved)
			}
			for _, g := range w.groupcalls {
				if g.Status != cmgroupcall.StatusHangup {
					t.Errorf("the ring must be stopped. groupcall: %v", g.ID)
				}
			}
		})
	}
}

func Test_reassign_exitIsRetriedUntilTheCallerLeft(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)

	w.errExit = errWorld
	if _, err := w.h.Kick(ctx, wid(widQC)); err != nil {
		t.Fatalf("Wrong match. err: %v", err)
	}

	step := func(check func()) {
		w.h.Reconcile(ctx)
		check()
	}
	pending := func(expect bool) {
		t.Helper()
		if res := w.h.isExitPending(ctx, wid(widQC)); res != expect {
			t.Fatalf("Wrong match. pending: %v", res)
		}
	}

	step(func() { pending(true) })

	// the move is not taken yet.
	w.errExit = nil
	step(func() { pending(true) })

	// the call shows an old action: forced after it is seen twice.
	w.exited = true
	w.af.CurrentAction.ID = wid(300)
	step(func() { pending(true) })
	if len(w.forwards) != 0 {
		t.Fatalf("one observation is not enough. forwards: %v", w.forwards)
	}
	w.errForward = errWorld
	step(func() { pending(true) })
	if len(w.forwards) != 1 || w.forwards[0] != wid(300) {
		t.Fatalf("expected the resync. forwards: %v", w.forwards)
	}

	// read failures keep the record.
	w.errCallGet = errWorld
	step(func() { pending(true) })
	w.errCallGet = nil
	w.errFlowGet = errWorld
	step(func() { pending(true) })
	w.errFlowGet = nil

	// the caller follows. the record stays for the settle time.
	w.caller().Action.ID = wid(300)
	step(func() { pending(true) })

	old := time.Now().Add(-exitSettle)
	w.get().TMEnd = &old
	w.h.HealthCheck(ctx, wid(widQC), 0)
	pending(false)
}

func Test_reassign_exitRecordRemoval(t *testing.T) {
	tests := []struct {
		name  string
		setup func(w *world)

		expectPending bool
	}{
		{"served queuecall", func(w *world) { w.get().Status = queuecall.StatusService }, false},
		{"end in progress", func(w *world) { w.get().Status = queuecall.StatusWaiting }, true},
		{"given up", func(w *world) {
			w.get().Status = queuecall.StatusAbandoned
			old := time.Now().Add(-exitGiveUp - time.Second)
			w.get().TMEnd = &old
		}, false},
		{"unknown queuecall", func(w *world) { delete(w.qc, wid(widQC)) }, true},
		{"hung up caller", func(w *world) {
			w.get().Status = queuecall.StatusAbandoned
			old := time.Now().Add(-exitSettle)
			w.get().TMEnd = &old
			w.exited = true
			w.caller().Status = cmcall.StatusHangup
		}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			w := newWorld(t, 1)
			w.h.storeSetAdd(ctx, keyExitSet, wid(widQC).String())
			tt.setup(w)

			w.h.reconcileExits(ctx)

			if res := w.h.isExitPending(ctx, wid(widQC)); res != tt.expectPending {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectPending, res)
			}
		})
	}
}

func Test_reassign_lostEndCASDoesNotMoveTheCaller(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)

	qc := *w.get()
	w.get().Status = queuecall.StatusService

	res, err := w.h.end(ctx, &qc)
	if err != nil || res.Status != queuecall.StatusService {
		t.Fatalf("Wrong match. res: %v, err: %v", res, err)
	}
	if w.exitCalls != 0 || w.h.isExitPending(ctx, wid(widQC)) {
		t.Errorf("a served caller must not be moved. exits: %d", w.exitCalls)
	}
}

func Test_reassign_variablesOfANewerQueuecallAreKept(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)
	w.variables["voipbin.queuecall.id"] = wid(7000).String()

	if _, err := w.h.Kick(ctx, wid(widQC)); err != nil {
		t.Fatalf("Wrong match. err: %v", err)
	}
	if len(w.variables) != 1 {
		t.Errorf("the variables must be kept. variables: %v", w.variables)
	}
}

func Test_reassign_resyncWaiting(t *testing.T) {
	tests := []struct {
		name  string
		setup func(w *world)

		expectForwards int
	}{
		{"in step", func(w *world) {}, 0},
		{"stuck on the queue sleep", func(w *world) {
			old := time.Now().Add(-sleepStuck - time.Second)
			w.caller().Action = fmaction.Action{ID: wid(widQC), Type: fmaction.TypeSleep, TMExecute: &old}
			w.errForward = errWorld
		}, 2},
		{"behind the flow", func(w *world) { w.af.CurrentAction.ID = wid(300) }, 1},
		{"not in the queue", func(w *world) {
			w.af.CurrentStackID = fmstack.IDMain
			w.af.CurrentAction.ID = wid(300)
		}, 0},
		{"flow unreadable", func(w *world) { w.errFlowGet = errWorld }, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			w := newWorld(t, 0)
			tt.setup(w)

			w.h.HealthCheck(ctx, wid(widQC), 0)
			w.h.HealthCheck(ctx, wid(widQC), 0)

			if len(w.forwards) != tt.expectForwards {
				t.Fatalf("Wrong match. forwards: %v", w.forwards)
			}
			if tt.expectForwards > 0 && w.forwards[0] != wid(widQC) {
				t.Errorf("the resync goes to the queue's sleep. forwards: %v", w.forwards)
			}
		})
	}
}

func Test_reassign_deadAttemptIsReleased(t *testing.T) {
	tests := []struct {
		name   string
		age    time.Duration
		locked bool

		expectReserved int
	}{
		{"old attempt", deadAttemptAfter + time.Second, false, 0},
		{"recent attempt", 0, false, 1},
		{"assignment in progress", deadAttemptAfter + time.Second, true, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			w := newWorld(t, 0)
			agentID := wid(widAgent)
			w.reserved[agentID] = wid(widQC)
			if err := w.h.attemptSet(ctx, wid(widQC), &attempt{AgentID: agentID, StartedAt: time.Now().Add(-tt.age)}); err != nil {
				t.Fatalf("Wrong match. err: %v", err)
			}
			if tt.locked {
				w.h.storeSet(ctx, keyAssign(wid(widQC)), assignLockDial, assignLockTTL)
			}

			w.h.HealthCheck(ctx, wid(widQC), 0)

			if len(w.reserved) != tt.expectReserved {
				t.Errorf("Wrong match. reserved: %v", w.reserved)
			}
		})
	}
}

func Test_reassign_failedReleaseIsRetried(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)
	w.start(ctx)

	w.errRelease = errWorld
	if _, err := w.h.Kick(ctx, wid(widQC)); err != nil {
		t.Fatalf("Wrong match. err: %v", err)
	}
	w.h.Reconcile(ctx)
	if len(w.reserved) != 1 {
		t.Fatalf("Wrong match. reserved: %v", w.reserved)
	}

	w.errRelease = nil
	w.h.Reconcile(ctx)
	if len(w.reserved) != 0 || len(w.h.storeSetMembers(ctx, keyReleaseSet)) != 0 {
		t.Errorf("expected the release. reserved: %v", w.reserved)
	}
}

func Test_reassign_reservedAgentIsSkipped(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 2)
	// the first candidate belongs to another queuecall.
	w.reserved[w.agents[0].ID] = wid(8000)
	w.reserved[w.agents[1].ID] = wid(8000)

	if w.h.assign(ctx, wid(widQC)) {
		t.Fatalf("nothing to dial")
	}
	delete(w.reserved, w.agents[1].ID)
	if !w.h.assign(ctx, wid(widQC)) || len(w.dialed) != 1 || w.dialed[0] != w.agents[1].ID {
		t.Errorf("expected the free agent at once. dialed: %v", w.dialed)
	}
}

func Test_reassign_oneDialPerQueuecall(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)
	w.h.storeSet(ctx, keyAssign(wid(widQC)), assignLockDial, assignLockTTL)

	if w.h.assign(ctx, wid(widQC)) || len(w.dialed) != 0 {
		t.Errorf("an assignment is in progress. dialed: %v", w.dialed)
	}
}

func Test_reassign_assignNothingToDo(t *testing.T) {
	tests := []struct {
		name  string
		setup func(w *world)
	}{
		{"no queuecall", func(w *world) { delete(w.qc, wid(widQC)) }},
		{"not waiting", func(w *world) { w.get().Status = queuecall.StatusService }},
		{"no agent", func(w *world) { w.agents = []amagent.Agent{} }},
		{"confbridge unreadable", func(w *world) { w.errBridge = errWorld }},
		{"confbridge gone", func(w *world) { w.bridge().Status = cmconfbridge.StatusTerminated }},
		{"dial failure", func(w *world) { w.errDial = errWorld }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, 1)
			tt.setup(w)

			if w.h.assign(context.Background(), wid(widQC)) {
				t.Errorf("Wrong match. expect: false")
			}
			if len(w.reserved) != 0 {
				t.Errorf("no reservation must remain. reserved: %v", w.reserved)
			}
		})
	}
}

func Test_reassign_unrelatedEventsAreIgnored(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)

	w.h.EventCallGroupcallHangup(ctx, wid(9000))

	cb := *w.bridge()
	cb.ReferenceType = cmconfbridge.ReferenceType("conference")
	w.h.EventCallConfbridgeJoined(ctx, wid(widCaller), &cb)

	cb = *w.bridge()
	cb.ID = wid(9001)
	w.h.EventCallConfbridgeLeaved(ctx, wid(widCaller), &cb)

	// the agent leg of a waiting queuecall leaving changes nothing.
	w.h.EventCallConfbridgeLeaved(ctx, wid(9002), w.bridge())

	if w.get().Status != queuecall.StatusWaiting || len(w.hungup) != 0 {
		t.Errorf("Wrong match. status: %s, hungup: %v", w.get().Status, w.hungup)
	}
}
