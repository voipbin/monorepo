package activeflowhandler

// The queue wait runs across flow-manager and call-manager. These tests run the real activeflow handler and the
// real call handler against each other, with only the storage and the transport replaced.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	cmchannel "monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/pkg/callhandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/confbridgehandler"
	cmdbhandler "monorepo/bin-call-manager/pkg/dbhandler"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/flow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/stackmaphandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

func xid(n int) uuid.UUID {
	return uuid.FromStringOrNil(fmt.Sprintf("cccccccc-0000-4000-8000-%012d", n))
}

var (
	xAF      = xid(1)
	xCall    = xid(2)
	xQC      = xid(3) // the queuecall id is the queue stack id and the id of its sleep
	xBridge  = xid(4)
	xFlow    = xid(5)
	xBefore  = xid(10) // main: the action which joined the queue
	xAfter1  = xid(11) // main: the actions after the queue
	xAfter2  = xid(12)
	xFetch   = xid(20)
	xLoop    = xid(21)
	xForward = xid(22)
	xWaitA   = xid(30)
	xWaitB   = xid(31)
)

type queueSim struct {
	t *testing.T

	flow *activeflowHandler
	call callhandler.CallHandler

	af     []byte
	ended  bool
	c      call.Call
	joined int

	loseNext bool // the next action is executed by flow-manager but its response does not arrive
	forced   chan struct{}
}

func sleepAction(id uuid.UUID) action.Action {
	return action.Action{ID: id, Type: action.TypeSleep, Option: map[string]any{"duration": 1000}}
}

func newQueueSim(t *testing.T, waitFlow []action.Action) *queueSim {
	mc := gomock.NewController(t)
	s := &queueSim{t: t, forced: make(chan struct{}, 100)}
	ctx := gomock.Any()

	// flow-manager
	fdb := dbhandler.NewMockDBHandler(mc)
	freq := requesthandler.NewMockRequestHandler(mc)
	fnotify := notifyhandler.NewMockNotifyHandler(mc)
	fvar := variablehandler.NewMockVariableHandler(mc)
	s.flow = &activeflowHandler{
		db:              fdb,
		reqHandler:      freq,
		notifyHandler:   fnotify,
		variableHandler: fvar,
		stackmapHandler: stackmaphandler.NewStackmapHandler(),
	}
	get := func(context.Context, uuid.UUID) (*activeflow.Activeflow, error) { return s.load(), nil }
	fdb.EXPECT().ActiveflowGet(ctx, ctx).DoAndReturn(get).AnyTimes()
	fdb.EXPECT().ActiveflowGetWithLock(ctx, ctx).DoAndReturn(get).AnyTimes()
	fdb.EXPECT().ActiveflowReleaseLock(ctx, ctx).Return(nil).AnyTimes()
	fdb.EXPECT().ActiveflowUpdate(ctx, ctx, ctx).DoAndReturn(func(_ context.Context, _ uuid.UUID, fields map[activeflow.Field]any) error {
		af := s.load()
		for k, v := range fields {
			switch k {
			case activeflow.FieldCurrentStackID:
				af.CurrentStackID = v.(uuid.UUID)
			case activeflow.FieldCurrentAction:
				af.CurrentAction = v.(action.Action)
			case activeflow.FieldForwardStackID:
				af.ForwardStackID = v.(uuid.UUID)
			case activeflow.FieldForwardActionID:
				af.ForwardActionID = v.(uuid.UUID)
			case activeflow.FieldExecuteCount:
				af.ExecuteCount = v.(uint64)
			case activeflow.FieldStackMap:
				af.StackMap = v.(map[uuid.UUID]*stack.Stack)
			case activeflow.FieldExecutedActions:
				af.ExecutedActions = v.([]action.Action)
			case activeflow.FieldStatus:
				af.Status = v.(activeflow.Status)
				if af.Status == activeflow.StatusEnded {
					s.ended = true
				}
			}
		}
		s.store(af)
		return nil
	}).AnyTimes()
	fnotify.EXPECT().PublishWebhookEvent(ctx, ctx, ctx, ctx).AnyTimes()
	fvar.EXPECT().Get(ctx, ctx).Return(&variable.Variable{Variables: map[string]string{}}, nil).AnyTimes()
	fvar.EXPECT().SubstituteOption(ctx, ctx, ctx).AnyTimes()
	freq.EXPECT().FlowV1FlowGet(ctx, xFlow).DoAndReturn(func(context.Context, uuid.UUID) (*flow.Flow, error) {
		res := &flow.Flow{Actions: append([]action.Action{}, waitFlow...)}
		return res, nil
	}).AnyTimes()
	freq.EXPECT().CallV1CallActionNext(ctx, xCall, true).DoAndReturn(func(c context.Context, _ uuid.UUID, _ bool) error {
		defer func() { s.forced <- struct{}{} }()
		return s.call.ActionNextForce(c, s.copyCall(), uuid.Nil)
	}).AnyTimes()
	freq.EXPECT().CallV1CallActionNextIfNotAt(ctx, xCall, ctx).DoAndReturn(func(c context.Context, _ uuid.UUID, target uuid.UUID) error {
		defer func() { s.forced <- struct{}{} }()
		return s.call.ActionNextForce(c, s.copyCall(), target)
	}).AnyTimes()

	// call-manager
	cdb := cmdbhandler.NewMockDBHandler(mc)
	creq := requesthandler.NewMockRequestHandler(mc)
	cnotify := notifyhandler.NewMockNotifyHandler(mc)
	cchannel := channelhandler.NewMockChannelHandler(mc)
	cbridge := confbridgehandler.NewMockConfbridgeHandler(mc)
	s.call = callhandler.NewCallHandler(creq, cnotify, cdb, cbridge, cchannel, nil, nil, nil, nil, nil, nil, nil)
	cdb.EXPECT().CallGet(ctx, xCall).DoAndReturn(func(context.Context, uuid.UUID) (*call.Call, error) { return s.copyCall(), nil }).AnyTimes()
	cdb.EXPECT().CallSetActionNextHold(ctx, xCall, ctx).DoAndReturn(func(_ context.Context, _ uuid.UUID, hold bool) error {
		s.c.ActionNextHold = hold
		return nil
	}).AnyTimes()
	cdb.EXPECT().CallSetActionAndActionNextHold(ctx, xCall, ctx, false).DoAndReturn(func(_ context.Context, _ uuid.UUID, a *action.Action, hold bool) error {
		s.c.Action, s.c.ActionNextHold = *a, hold
		return nil
	}).AnyTimes()
	cnotify.EXPECT().PublishWebhookEvent(ctx, ctx, ctx, ctx).AnyTimes()
	cchannel.EXPECT().Get(ctx, ctx).Return(&cmchannel.Channel{}, nil).AnyTimes()
	cbridge.EXPECT().Join(ctx, xBridge, xCall).DoAndReturn(func(context.Context, uuid.UUID, uuid.UUID) error {
		s.joined++
		return nil
	}).AnyTimes()
	creq.EXPECT().CallV1CallActionTimeout(ctx, ctx, ctx, ctx).Return(nil).AnyTimes()
	creq.EXPECT().CallV1CallActionNext(ctx, xCall, false).DoAndReturn(func(c context.Context, _ uuid.UUID, _ bool) error {
		return s.call.ActionNext(c, s.copyCall())
	}).AnyTimes()
	creq.EXPECT().FlowV1ActiveflowGetNextAction(ctx, xAF, ctx).DoAndReturn(func(c context.Context, _ uuid.UUID, caID uuid.UUID) (*action.Action, error) {
		res, err := s.flow.ExecuteNextAction(c, xAF, caID)
		if err == nil && s.loseNext {
			s.loseNext = false
			return nil, errors.New("request timeout")
		}
		if err != nil {
			return nil, err
		}
		tmp := *res
		return &tmp, nil
	}).AnyTimes()

	// the activeflow which just joined the queue
	s.store(&activeflow.Activeflow{
		Identity:       commonidentity.Identity{ID: xAF},
		Status:         activeflow.StatusRunning,
		ReferenceType:  activeflow.ReferenceTypeCall,
		ReferenceID:    xCall,
		CurrentStackID: stack.IDMain,
		CurrentAction:  sleepAction(xBefore),
		StackMap: map[uuid.UUID]*stack.Stack{
			stack.IDMain: {ID: stack.IDMain, Actions: []action.Action{sleepAction(xBefore), sleepAction(xAfter1), sleepAction(xAfter2)}},
		},
	})
	s.c = call.Call{
		Identity:     commonidentity.Identity{ID: xCall},
		ActiveflowID: xAF,
		Status:       call.StatusProgressing,
		Action:       sleepAction(xBefore),
	}

	af := s.load()
	if err := s.flow.PushStack(context.Background(), af, xQC, []action.Action{
		{ID: xFetch, Type: action.TypeFetchFlow, Option: map[string]any{"flow_id": xFlow.String()}},
		sleepAction(xQC),
		{ID: xLoop, Type: action.TypeEmpty, NextID: xFetch},
		{ID: xForward, Type: action.TypeConfbridgeJoin, Option: map[string]any{"confbridge_id": xBridge.String()}},
	}); err != nil {
		t.Fatalf("could not push the queue stack. err: %v", err)
	}

	return s
}

func (s *queueSim) load() *activeflow.Activeflow {
	res := &activeflow.Activeflow{}
	if s.af != nil {
		if err := json.Unmarshal(s.af, res); err != nil {
			s.t.Fatalf("could not load. err: %v", err)
		}
	}
	return res
}

func (s *queueSim) store(af *activeflow.Activeflow) {
	tmp, err := json.Marshal(af)
	if err != nil {
		s.t.Fatalf("could not store. err: %v", err)
	}
	s.af = tmp
}

func (s *queueSim) copyCall() *call.Call {
	res := s.c
	return &res
}

// next is the end of the current action of the call.
func (s *queueSim) next() {
	if err := s.call.ActionNext(context.Background(), s.copyCall()); err != nil {
		s.t.Fatalf("action next failed. err: %v", err)
	}
}

// nextFrom is a late request made by a call which saw the given action.
func (s *queueSim) nextFrom(caID uuid.UUID) error {
	_, err := s.flow.ExecuteNextAction(context.Background(), xAF, caID)
	return err
}

func (s *queueSim) until(actionID uuid.UUID) {
	for i := 0; i < 50 && s.c.Action.ID != actionID; i++ {
		s.next()
	}
	s.expectAt(actionID)
}

func (s *queueSim) expectAt(actionID uuid.UUID) {
	s.t.Helper()
	if s.ended || s.c.Action.ID != actionID {
		s.t.Fatalf("Wrong match. ended: %v, call action: %s, expect: %s", s.ended, s.c.Action.ID, actionID)
	}
}

func (s *queueSim) forward(actionID uuid.UUID) {
	if err := s.flow.SetForwardActionID(context.Background(), xAF, actionID, true); err != nil {
		s.t.Fatalf("could not forward. err: %v", err)
	}
	<-s.forced
}

func (s *queueSim) exit() bool {
	before := s.load()
	res, err := s.flow.ServiceExit(context.Background(), xAF, xQC)
	if err != nil {
		s.t.Fatalf("could not exit. err: %v", err)
	}
	if !res && before.ReferenceType == activeflow.ReferenceTypeCall {
		<-s.forced
	}
	return res
}

var simWaitFlow = []action.Action{sleepAction(xWaitA), sleepAction(xWaitB)}

// untilWaitFlow moves the call to an action of the wait flow.
func (s *queueSim) untilWaitFlow() {
	for i := 0; i < 20; i++ {
		if s.c.Action.ID != xQC && s.c.Action.ID != xBefore {
			return
		}
		s.next()
	}
}

func Test_queue_longWaitKeepsTheCall(t *testing.T) {
	tests := []struct {
		name     string
		waitFlow []action.Action
	}{
		{"short announcement", simWaitFlow},
		{"empty wait flow", []action.Action{}},
		{"flow-manager only actions", []action.Action{{ID: xid(30), Type: action.TypeEmpty}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newQueueSim(t, tt.waitFlow)

			for i := 0; i < 250; i++ {
				s.next()
				if s.ended {
					t.Fatalf("the activeflow ended at %d", i)
				}
			}

			af := s.load()
			if len(af.StackMap) > 3 || af.ExecuteCount > 10 || len(af.ExecutedActions) > maxQueueExecutedActions {
				t.Errorf("the wait must not grow. stacks: %d, count: %d, executed: %d", len(af.StackMap), af.ExecuteCount, len(af.ExecutedActions))
			}

			// the actions after the queue run normally.
			for !s.exit() {
			}
			s.expectAt(xAfter1)
			s.next()
			s.expectAt(xAfter2)
		})
	}
}

func Test_queue_connectMovesTheCallOnce(t *testing.T) {
	s := newQueueSim(t, simWaitFlow)
	s.next()
	s.untilWaitFlow()

	s.forward(xForward)
	s.expectAt(xForward)
	if s.joined != 1 {
		t.Fatalf("Wrong match. joined: %d", s.joined)
	}

	// a repeated request does not move the call past the join.
	s.forward(xForward)
	s.expectAt(xForward)
	if s.joined != 1 {
		t.Errorf("Wrong match. joined: %d", s.joined)
	}

	// the pending forward does not execute the join twice either.
	s.next()
	if s.ended || s.joined != 1 || s.c.Action.ID == xForward {
		t.Errorf("Wrong match. ended: %v, joined: %d, action: %s", s.ended, s.joined, s.c.Action.ID)
	}
}

func Test_queue_connectAfterTheAnnouncementAlreadyMoved(t *testing.T) {
	s := newQueueSim(t, simWaitFlow)
	s.next()
	s.untilWaitFlow()

	// the forward is stored, the announcement ends first and takes it, then the forced request arrives.
	if err := s.flow.SetForwardActionID(context.Background(), xAF, xForward, false); err != nil {
		t.Fatalf("could not forward. err: %v", err)
	}
	s.next()
	s.expectAt(xForward)
	if err := s.call.ActionNextForce(context.Background(), s.copyCall(), xForward); err != nil {
		t.Fatalf("Wrong match. err: %v", err)
	}
	s.expectAt(xForward)
}

func Test_queue_staleRequestsAfterTheExit(t *testing.T) {
	for _, name := range []string{"the queue sleep", "the last wait flow action"} {
		t.Run(name, func(t *testing.T) {
			s := newQueueSim(t, simWaitFlow)
			s.next()
			s.untilWaitFlow()

			var stale uuid.UUID
			if name == "the queue sleep" {
				s.until(xQC)
				stale = xQC
			} else {
				s.next()
				stale = s.c.Action.ID
			}

			for !s.exit() {
			}
			s.expectAt(xAfter1)

			// the overlapping request of the old action arrives twice.
			for i := 0; i < 2; i++ {
				if err := s.nextFrom(stale); !errors.Is(err, errCurrentActionMismatch) {
					t.Fatalf("Wrong match. err: %v", err)
				}
			}
			s.next()
			s.expectAt(xAfter2)
		})
	}
}

func Test_queue_lostResponseAcrossTheExit(t *testing.T) {
	s := newQueueSim(t, simWaitFlow)
	s.next()
	s.untilWaitFlow()
	old := s.c.Action.ID

	s.loseNext = true
	s.next()
	s.expectAt(old)
	if s.c.ActionNextHold {
		t.Fatalf("the hold must be released")
	}

	for !s.exit() {
	}
	s.expectAt(xAfter1)
}

func Test_queue_lostResponseOfTheExit(t *testing.T) {
	s := newQueueSim(t, simWaitFlow)
	s.next()
	s.untilWaitFlow()
	old := s.c.Action.ID

	s.loseNext = true
	if s.exit() {
		t.Fatalf("the move is not confirmed yet")
	}
	s.expectAt(old)

	if !s.exit() {
		t.Fatalf("flow-manager has no pending move")
	}

	// the queue sees the two sides differ and repeats the current action.
	s.forward(s.load().CurrentAction.ID)
	s.expectAt(xAfter1)
	s.next()
	s.expectAt(xAfter2)
}

func Test_queue_lostResponseWhileWaiting(t *testing.T) {
	s := newQueueSim(t, simWaitFlow)
	s.next()
	s.untilWaitFlow()
	old := s.c.Action.ID

	s.loseNext = true
	s.next()
	s.expectAt(old)

	// the call retries with its old action id: it is ignored, the activeflow stays.
	s.next()
	if s.ended {
		t.Fatalf("the activeflow ended")
	}

	// the queue moves the caller back to the sleep.
	s.forward(xQC)
	s.expectAt(xQC)
	s.next()
	if s.ended {
		t.Fatalf("the activeflow ended")
	}
}

func Test_queue_callBehindFollowsThePendingForward(t *testing.T) {
	s := newQueueSim(t, simWaitFlow)
	s.next()
	s.untilWaitFlow()
	old := s.c.Action.ID

	s.loseNext = true
	s.next()
	if err := s.flow.SetForwardActionID(context.Background(), xAF, xForward, false); err != nil {
		t.Fatalf("could not forward. err: %v", err)
	}
	s.expectAt(old)
	s.next()
	s.expectAt(xForward)
}

func Test_mismatchOutsideOfAQueueStillEndsTheActiveflow(t *testing.T) {
	s := newQueueSim(t, simWaitFlow)
	for !s.exit() {
	}
	s.expectAt(xAfter1)

	if err := s.nextFrom(xid(999)); err == nil || errors.Is(err, errCurrentActionMismatch) {
		t.Fatalf("Wrong match. err: %v", err)
	}
	if !s.ended {
		t.Errorf("an unknown action id ends the activeflow as before")
	}
}

func Test_ServiceExit_edges(t *testing.T) {
	ctx := context.Background()

	t.Run("ended activeflow", func(t *testing.T) {
		s := newQueueSim(t, simWaitFlow)
		af := s.load()
		af.Status = activeflow.StatusEnded
		s.store(af)
		if !s.exit() {
			t.Errorf("Wrong match. expect: exited")
		}
	})

	t.Run("non call reference", func(t *testing.T) {
		s := newQueueSim(t, simWaitFlow)
		af := s.load()
		af.ReferenceType = activeflow.ReferenceTypeNone
		s.store(af)
		if res, err := s.flow.ServiceExit(ctx, xAF, xQC); err != nil || res {
			t.Fatalf("Wrong match. res: %v, err: %v", res, err)
		}
		if af = s.load(); af.ForwardActionID != xAfter1 {
			t.Errorf("Wrong match. forward: %s", af.ForwardActionID)
		}
	})

	t.Run("unknown service", func(t *testing.T) {
		s := newQueueSim(t, simWaitFlow)
		s.next()
		if res, err := s.flow.ServiceExit(ctx, xAF, xid(888)); err != nil || !res {
			t.Errorf("Wrong match. res: %v, err: %v", res, err)
		}
	})

	t.Run("lookup failures", func(t *testing.T) {
		mc := gomock.NewController(t)
		mockDB := dbhandler.NewMockDBHandler(mc)
		h := &activeflowHandler{db: mockDB}

		mockDB.EXPECT().ActiveflowGetWithLock(ctx, xAF).Return(nil, dbhandler.ErrNotFound)
		if res, err := h.ServiceExit(ctx, xAF, xQC); err != nil || !res {
			t.Errorf("Wrong match. res: %v, err: %v", res, err)
		}

		mockDB.EXPECT().ActiveflowGetWithLock(ctx, xAF).Return(nil, errors.New("boom"))
		if res, err := h.ServiceExit(ctx, xAF, xQC); err == nil || res {
			t.Errorf("Wrong match. res: %v, err: %v", res, err)
		}
	})

	t.Run("a move which the call did not take yet is repeated", func(t *testing.T) {
		s := newQueueSim(t, simWaitFlow)
		s.next()
		af := s.load()
		af.CurrentStackID = stack.IDMain
		af.ForwardStackID = stack.IDMain
		af.ForwardActionID = xAfter1
		s.store(af)
		if s.exit() {
			t.Errorf("Wrong match. expect: pending")
		}
		s.expectAt(xAfter1)
	})

	t.Run("update failure", func(t *testing.T) {
		mc := gomock.NewController(t)
		mockDB := dbhandler.NewMockDBHandler(mc)
		h := &activeflowHandler{db: mockDB, stackmapHandler: stackmaphandler.NewStackmapHandler()}

		af := &activeflow.Activeflow{
			CurrentStackID: xQC,
			StackMap: map[uuid.UUID]*stack.Stack{
				xQC: {ID: xQC, ReturnStackID: stack.IDMain, Actions: []action.Action{sleepAction(xQC)}},
			},
		}
		mockDB.EXPECT().ActiveflowGetWithLock(ctx, xAF).Return(af, nil)
		mockDB.EXPECT().ActiveflowUpdate(ctx, gomock.Any(), gomock.Any()).Return(errors.New("boom"))
		mockDB.EXPECT().ActiveflowReleaseLock(ctx, xAF).Return(nil)
		if res, err := h.ServiceExit(ctx, xAF, xQC); err == nil || res {
			t.Errorf("Wrong match. res: %v, err: %v", res, err)
		}
	})

	t.Run("force request failure is not an error", func(t *testing.T) {
		mc := gomock.NewController(t)
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &activeflowHandler{reqHandler: mockReq}
		mockReq.EXPECT().CallV1CallActionNextIfNotAt(ctx, xCall, xAfter1).Return(errors.New("boom"))
		h.forceActionNext(ctx, xCall, xAfter1)
	})
}

// a wait flow which fetches itself must not grow the activeflow without a limit.
func Test_queue_selfFetchingWaitFlowIsBounded(t *testing.T) {
	s := newQueueSim(t, []action.Action{sleepAction(xWaitA), {ID: xWaitB, Type: action.TypeFetchFlow, Option: map[string]any{"flow_id": xFlow.String()}}})

	for i := 0; i < 600 && !s.ended; i++ {
		s.next()
	}

	if !s.ended {
		t.Errorf("Wrong match. expect: ended. stacks: %d, count: %d", len(s.load().StackMap), s.load().ExecuteCount)
	}
}
