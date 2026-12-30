package queuecallhandler

// A small stateful world behind the mocks, so that the assignment can be followed over several events the way
// it happens on a real system.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	amagent "monorepo/bin-agent-manager/models/agent"
	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	fmflow "monorepo/bin-flow-manager/models/flow"
	fmstack "monorepo/bin-flow-manager/models/stack"
	fmvariable "monorepo/bin-flow-manager/models/variable"

	"monorepo/bin-queue-manager/models/queue"
	"monorepo/bin-queue-manager/models/queuecall"
	"monorepo/bin-queue-manager/pkg/dbhandler"
	"monorepo/bin-queue-manager/pkg/queuehandler"
)

var errWorld = errors.New("world error")

type world struct {
	h *queuecallHandler

	qc     map[uuid.UUID]*queuecall.Queuecall
	agents []amagent.Agent

	reserved   map[uuid.UUID]uuid.UUID // agent -> queuecall
	groupcalls map[uuid.UUID]*cmgroupcall.Groupcall
	calls      map[uuid.UUID]*cmcall.Call
	bridges    map[uuid.UUID]*cmconfbridge.Confbridge
	flows      map[uuid.UUID]*fmflow.Flow
	af         *fmactiveflow.Activeflow
	variables  map[string]string

	dialed    []uuid.UUID // agents, in the order they were rung
	hungupGC  []uuid.UUID
	hungup    []uuid.UUID
	forwards  []uuid.UUID
	events    []string
	exitCalls int

	exited      bool
	errExit     error
	errRelease  error
	errForward  error
	errDial     error
	errReserve  bool
	errBridge   error
	errGCGet    error
	errCallGet  error
	errFlowGet  error
	errRollback error
	errService  error
	errDone     error
	errAbandon  error
	errHangup   error

	errAbandonServed bool // the queuecall gets served while it is being abandoned

	afterGet  func() // runs once, after the next queuecall read
	onRelease func() // runs during a reservation release
}

func wid(n int) uuid.UUID {
	res := uuid.UUID{}
	res[0] = 0xbe
	res[14] = byte(n >> 8)
	res[15] = byte(n)
	return res
}

const (
	widCustomer = 1
	widQueue    = 2
	widCaller   = 3
	widBridge   = 4
	widAF       = 5
	widQC       = 6
	widForward  = 7
	widAgent    = 100 // 100, 101, ...
)

func newWorld(t *testing.T, agents int) *world {
	mc := gomock.NewController(t)
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockQueue := queuehandler.NewMockQueueHandler(mc)

	w := &world{
		qc:         map[uuid.UUID]*queuecall.Queuecall{},
		reserved:   map[uuid.UUID]uuid.UUID{},
		groupcalls: map[uuid.UUID]*cmgroupcall.Groupcall{},
		calls:      map[uuid.UUID]*cmcall.Call{},
		bridges:    map[uuid.UUID]*cmconfbridge.Confbridge{},
		flows:      map[uuid.UUID]*fmflow.Flow{},
		variables:  map[string]string{},
	}
	w.h = &queuecallHandler{
		cache:         testCache(t),
		utilHandler:   utilhandler.NewUtilHandler(),
		db:            mockDB,
		reqHandler:    mockReq,
		notifyhandler: mockNotify,
		queueHandler:  mockQueue,
	}

	for i := 0; i < agents; i++ {
		w.agents = append(w.agents, amagent.Agent{
			Identity:  commonidentity.Identity{ID: wid(widAgent + i), CustomerID: wid(widCustomer)},
			Status:    amagent.StatusAvailable,
			Addresses: []commonaddress.Address{{Type: commonaddress.TypeSIP, Target: "a@example.com"}},
		})
	}

	now := time.Now()
	w.qc[wid(widQC)] = &queuecall.Queuecall{
		Identity:              commonidentity.Identity{ID: wid(widQC), CustomerID: wid(widCustomer)},
		QueueID:               wid(widQueue),
		ReferenceType:         queuecall.ReferenceTypeCall,
		ReferenceID:           wid(widCaller),
		ReferenceActiveflowID: wid(widAF),
		ForwardActionID:       wid(widForward),
		ConfbridgeID:          wid(widBridge),
		Status:                queuecall.StatusWaiting,
		TMCreate:              &now,
	}
	w.bridges[wid(widBridge)] = &cmconfbridge.Confbridge{
		Identity:      commonidentity.Identity{ID: wid(widBridge)},
		ReferenceType: cmconfbridge.ReferenceTypeQueue,
		ReferenceID:   wid(widQC),
		Status:        cmconfbridge.StatusProgressing,
	}
	tm := time.Now()
	w.calls[wid(widCaller)] = &cmcall.Call{
		Identity: commonidentity.Identity{ID: wid(widCaller)},
		Status:   cmcall.StatusProgressing,
		Action:   fmaction.Action{ID: wid(200), Type: fmaction.TypePlay, TMExecute: &tm},
	}
	w.af = &fmactiveflow.Activeflow{
		CurrentStackID: wid(widQC),
		CurrentAction:  fmaction.Action{ID: wid(200)},
		StackMap: map[uuid.UUID]*fmstack.Stack{
			fmstack.IDMain: {ID: fmstack.IDMain},
			wid(widQC):     {ID: wid(widQC), ReturnStackID: fmstack.IDMain},
		},
	}

	ctx := gomock.Any()
	get := func(_ context.Context, id uuid.UUID) (*queuecall.Queuecall, error) {
		res, ok := w.qc[id]
		if !ok {
			return nil, dbhandler.ErrNotFound
		}
		tmp := *res
		if f := w.afterGet; f != nil {
			w.afterGet = nil
			f()
		}
		return &tmp, nil
	}
	mockDB.EXPECT().QueuecallGet(ctx, ctx).DoAndReturn(get).AnyTimes()
	mockDB.EXPECT().QueuecallSetStatusConnecting(ctx, ctx, ctx, ctx).DoAndReturn(func(_ context.Context, id, agentID, gcID uuid.UUID) (int64, error) {
		q := w.qc[id]
		if q.Status != queuecall.StatusWaiting {
			return 0, nil
		}
		now := time.Now()
		q.Status, q.ServiceAgentID, q.GroupcallID, q.TMUpdate = queuecall.StatusConnecting, agentID, gcID, &now
		return 1, nil
	}).AnyTimes()
	mockDB.EXPECT().QueuecallSetStatusWaitingIfConnecting(ctx, ctx, ctx).DoAndReturn(func(_ context.Context, id uuid.UUID, gcID uuid.UUID) (int64, error) {
		if w.errRollback != nil {
			return 0, w.errRollback
		}
		q := w.qc[id]
		if q.Status != queuecall.StatusConnecting || q.GroupcallID != gcID {
			return 0, nil
		}
		q.Status, q.ServiceAgentID, q.GroupcallID = queuecall.StatusWaiting, uuid.Nil, uuid.Nil
		return 1, nil
	}).AnyTimes()
	mockDB.EXPECT().QueuecallSetStatusService(ctx, ctx, ctx, ctx).DoAndReturn(func(_ context.Context, id uuid.UUID, d int, ts *time.Time) (int64, error) {
		if w.errService != nil {
			return 0, w.errService
		}
		q := w.qc[id]
		if q.Status != queuecall.StatusConnecting {
			return 0, nil
		}
		q.Status, q.DurationWaiting, q.TMService = queuecall.StatusService, d, ts
		return 1, nil
	}).AnyTimes()
	mockDB.EXPECT().QueuecallSetStatusAbandoned(ctx, ctx, ctx, ctx).DoAndReturn(func(_ context.Context, id uuid.UUID, d int, ts *time.Time) (int64, error) {
		if w.errAbandon != nil {
			return 0, w.errAbandon
		}
		q := w.qc[id]
		if w.errAbandonServed {
			q.Status = queuecall.StatusService
		}
		if q.Status != queuecall.StatusConnecting && q.Status != queuecall.StatusWaiting && q.Status != queuecall.StatusInitiating {
			return 0, nil
		}
		q.Status, q.DurationWaiting, q.TMEnd = queuecall.StatusAbandoned, d, ts
		return 1, nil
	}).AnyTimes()
	mockDB.EXPECT().QueuecallSetStatusDone(ctx, ctx, ctx, ctx).DoAndReturn(func(_ context.Context, id uuid.UUID, d int, ts *time.Time) (int64, error) {
		if w.errDone != nil {
			return 0, w.errDone
		}
		q := w.qc[id]
		if q.Status != queuecall.StatusService {
			return 0, nil
		}
		q.Status, q.DurationService, q.TMEnd = queuecall.StatusDone, d, ts
		return 1, nil
	}).AnyTimes()
	mockDB.EXPECT().QueuecallListConnectingStale(ctx, ctx, ctx).DoAndReturn(func(context.Context, time.Time, uint64) ([]*queuecall.Queuecall, error) {
		return w.list(queuecall.StatusConnecting), nil
	}).AnyTimes()
	mockDB.EXPECT().QueuecallListWaitingOldest(ctx, ctx).DoAndReturn(func(context.Context, uint64) ([]*queuecall.Queuecall, error) {
		return w.list(queuecall.StatusWaiting), nil
	}).AnyTimes()
	mockDB.EXPECT().QueuecallListOldestWaiting(ctx, ctx, ctx).DoAndReturn(func(context.Context, uuid.UUID, uint64) ([]*queuecall.Queuecall, error) {
		return w.list(queuecall.StatusWaiting), nil
	}).AnyTimes()

	mockQueue.EXPECT().GetAgents(ctx, ctx, ctx).DoAndReturn(func(context.Context, uuid.UUID, amagent.Status) ([]amagent.Agent, error) {
		return w.agents, nil
	}).AnyTimes()
	q := &queue.Queue{Identity: commonidentity.Identity{ID: wid(widQueue)}, RoutingMethod: queue.RoutingMethodRandom}
	mockQueue.EXPECT().Get(ctx, ctx).Return(q, nil).AnyTimes()
	mockQueue.EXPECT().GetQueuesByAgent(ctx, ctx).Return([]*queue.Queue{q}, nil).AnyTimes()
	mockQueue.EXPECT().RemoveQueuecallID(ctx, ctx, ctx).Return(q, nil).AnyTimes()
	mockQueue.EXPECT().AddServiceQueuecallID(ctx, ctx, ctx).Return(q, nil).AnyTimes()

	mockNotify.EXPECT().PublishWebhookEvent(ctx, ctx, ctx, ctx).Do(func(_ context.Context, _ uuid.UUID, typ string, _ notifyhandler.WebhookMessage) {
		w.events = append(w.events, typ)
	}).AnyTimes()

	mockReq.EXPECT().FlowV1FlowCreate(ctx, ctx, ctx, ctx, ctx, ctx, ctx, ctx).DoAndReturn(func(context.Context, uuid.UUID, fmflow.Type, string, string, []fmaction.Action, uuid.UUID, bool) (*fmflow.Flow, error) {
		f := &fmflow.Flow{Identity: commonidentity.Identity{ID: wid(1000 + len(w.flows))}}
		w.flows[f.ID] = f
		return f, nil
	}).AnyTimes()
	mockReq.EXPECT().AgentV1AgentReserve(ctx, ctx, ctx, ctx).DoAndReturn(func(_ context.Context, agentID uuid.UUID, _ string, qcID uuid.UUID) (bool, error) {
		if w.errReserve {
			return false, nil
		}
		// like agent-manager, a reserved agent can not be reserved again, not even by the same queuecall.
		if _, ok := w.reserved[agentID]; ok {
			return false, nil
		}
		w.reserved[agentID] = qcID
		return true, nil
	}).AnyTimes()
	mockReq.EXPECT().CallV1GroupcallHangupOthers(ctx, ctx).Return(nil).AnyTimes()
	mockReq.EXPECT().AgentV1AgentReserveRelease(ctx, ctx, ctx).DoAndReturn(func(_ context.Context, agentID uuid.UUID, qcID uuid.UUID) error {
		if w.onRelease != nil {
			w.onRelease()
		}
		if w.errRelease != nil {
			return w.errRelease
		}
		if w.reserved[agentID] == qcID {
			delete(w.reserved, agentID)
		}
		return nil
	}).AnyTimes()
	mockReq.EXPECT().CallV1CallsCreate(ctx, ctx, ctx, ctx, ctx, ctx, ctx, ctx, ctx, ctx, ctx, ctx).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, flowID uuid.UUID, _ uuid.UUID, _ *commonaddress.Address, _ []commonaddress.Address, _ bool, _ bool, _ string, _ map[string]any, _ map[string]string, _ int) ([]*cmcall.Call, []*cmgroupcall.Groupcall, error) {
			if w.errDial != nil {
				return nil, nil, w.errDial
			}
			gc := &cmgroupcall.Groupcall{
				Identity: commonidentity.Identity{ID: wid(2000 + len(w.groupcalls))},
				FlowID:   flowID,
				Status:   cmgroupcall.StatusProgressing,
			}
			w.groupcalls[gc.ID] = gc
			for agentID, holder := range w.reserved {
				if holder == wid(widQC) {
					w.dialed = append(w.dialed, agentID)
				}
			}
			return nil, []*cmgroupcall.Groupcall{gc}, nil
		}).AnyTimes()
	mockReq.EXPECT().CallV1GroupcallGet(ctx, ctx).DoAndReturn(func(_ context.Context, id uuid.UUID) (*cmgroupcall.Groupcall, error) {
		if w.errGCGet != nil {
			return nil, w.errGCGet
		}
		res, ok := w.groupcalls[id]
		if !ok {
			return nil, requesthandler.ErrNotFound
		}
		tmp := *res
		return &tmp, nil
	}).AnyTimes()
	mockReq.EXPECT().CallV1GroupcallHangup(ctx, ctx).DoAndReturn(func(_ context.Context, id uuid.UUID) (*cmgroupcall.Groupcall, error) {
		w.hungupGC = append(w.hungupGC, id)
		if res, ok := w.groupcalls[id]; ok {
			res.Status = cmgroupcall.StatusHangup
		}
		return nil, nil
	}).AnyTimes()
	mockReq.EXPECT().CallV1ConfbridgeGet(ctx, ctx).DoAndReturn(func(_ context.Context, id uuid.UUID) (*cmconfbridge.Confbridge, error) {
		if w.errBridge != nil {
			return nil, w.errBridge
		}
		tmp := *w.bridges[id]
		return &tmp, nil
	}).AnyTimes()
	mockReq.EXPECT().CallV1ConfbridgeDelete(ctx, ctx).DoAndReturn(func(_ context.Context, id uuid.UUID) (*cmconfbridge.Confbridge, error) {
		w.bridges[id].Status = cmconfbridge.StatusTerminated
		return w.bridges[id], nil
	}).AnyTimes()
	mockReq.EXPECT().CallV1CallGet(ctx, ctx).DoAndReturn(func(_ context.Context, id uuid.UUID) (*cmcall.Call, error) {
		res, ok := w.calls[id]
		if !ok || w.errCallGet != nil {
			return nil, errWorld
		}
		tmp := *res
		return &tmp, nil
	}).AnyTimes()
	mockReq.EXPECT().CallV1CallHangup(ctx, ctx).DoAndReturn(func(_ context.Context, id uuid.UUID) (*cmcall.Call, error) {
		if w.errHangup != nil {
			return nil, w.errHangup
		}
		w.hungup = append(w.hungup, id)
		for _, b := range w.bridges {
			delete(b.ChannelCallIDs, id.String())
		}
		return nil, nil
	}).AnyTimes()
	mockReq.EXPECT().FlowV1ActiveflowGet(ctx, ctx).DoAndReturn(func(context.Context, uuid.UUID) (*fmactiveflow.Activeflow, error) {
		if w.errFlowGet != nil {
			return nil, w.errFlowGet
		}
		tmp := *w.af
		return &tmp, nil
	}).AnyTimes()
	mockReq.EXPECT().FlowV1ActiveflowUpdateForwardActionID(ctx, ctx, ctx, ctx).DoAndReturn(func(_ context.Context, _ uuid.UUID, actionID uuid.UUID, _ bool) error {
		w.forwards = append(w.forwards, actionID)
		return w.errForward
	}).AnyTimes()
	mockReq.EXPECT().FlowV1ActiveflowServiceExit(ctx, ctx, ctx).DoAndReturn(func(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
		w.exitCalls++
		return w.exited, w.errExit
	}).AnyTimes()
	mockReq.EXPECT().FlowV1ActiveflowServiceStop(ctx, ctx, ctx, ctx).Return(nil).AnyTimes()
	mockReq.EXPECT().FlowV1VariableGet(ctx, ctx).DoAndReturn(func(context.Context, uuid.UUID) (*fmvariable.Variable, error) {
		return &fmvariable.Variable{Variables: w.variables}, nil
	}).AnyTimes()
	mockReq.EXPECT().FlowV1VariableDeleteVariable(ctx, ctx, ctx).DoAndReturn(func(_ context.Context, _ uuid.UUID, k string) error {
		delete(w.variables, k)
		return nil
	}).AnyTimes()
	mockReq.EXPECT().QueueV1QueuecallHealthCheck(ctx, ctx, ctx, ctx).Return(nil).AnyTimes()

	return w
}

func (w *world) list(status queuecall.Status) []*queuecall.Queuecall {
	res := []*queuecall.Queuecall{}
	for _, q := range w.qc {
		if q.Status == status {
			tmp := *q
			res = append(res, &tmp)
		}
	}
	return res
}

func (w *world) get() *queuecall.Queuecall { return w.qc[wid(widQC)] }

func (w *world) caller() *cmcall.Call { return w.calls[wid(widCaller)] }

func (w *world) bridge() *cmconfbridge.Confbridge { return w.bridges[wid(widBridge)] }

// gc returns the groupcall of the current dial.
func (w *world) gc() *cmgroupcall.Groupcall { return w.groupcalls[w.get().GroupcallID] }

// ringEnds finishes the current dial without an answer.
func (w *world) ringEnds(ctx context.Context) {
	gc := w.gc()
	gc.Status = cmgroupcall.StatusHangup
	w.h.EventCallGroupcallHangup(ctx, gc.ID)
}

// agentAnswers puts the agent's call into the confbridge.
func (w *world) agentAnswers(ctx context.Context, n int) uuid.UUID {
	gc := w.gc()
	id := wid(3000 + n)
	gc.AnswerCallID = id
	w.calls[id] = &cmcall.Call{Identity: commonidentity.Identity{ID: id}, FlowID: gc.FlowID, GroupcallID: gc.ID}
	w.join(ctx, id)
	return id
}

// inBridge adds the call's channel to the confbridge.
func inBridge(b *cmconfbridge.Confbridge, callID uuid.UUID) {
	channels := map[string]uuid.UUID{callID.String(): callID}
	for k, v := range b.ChannelCallIDs {
		channels[k] = v
	}
	b.ChannelCallIDs = channels
}

func (w *world) join(ctx context.Context, callID uuid.UUID) {
	b := w.bridge()
	inBridge(b, callID)
	tmp := *b
	w.h.EventCallConfbridgeJoined(ctx, callID, &tmp)
}

func (w *world) leave(ctx context.Context, callID uuid.UUID) {
	b := w.bridge()
	channels := map[string]uuid.UUID{}
	for k, v := range b.ChannelCallIDs {
		if v != callID {
			channels[k] = v
		}
	}
	b.ChannelCallIDs = channels
	tmp := *b
	w.h.EventCallConfbridgeLeaved(ctx, callID, &tmp)
}

func (w *world) start(ctx context.Context) {
	w.h.assign(ctx, wid(widQC))
}
