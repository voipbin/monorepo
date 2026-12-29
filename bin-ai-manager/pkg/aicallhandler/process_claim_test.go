package aicallhandler

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	pmpipecatcall "monorepo/bin-pipecat-manager/models/pipecatcall"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/pkg/cachehandler"
	"monorepo/bin-ai-manager/pkg/dbhandler"
)

var (
	claimTestAIcallID   = uuid.FromStringOrNil("11111111-0000-0000-0000-0000000000a1")
	claimTestCustomerID = uuid.FromStringOrNil("22222222-0000-0000-0000-0000000000a2")
	claimTestActiveflow = uuid.FromStringOrNil("33333333-0000-0000-0000-0000000000a3")
	claimTestPipecatID  = uuid.FromStringOrNil("44444444-0000-0000-0000-0000000000a4")
)

func newClaimTestAIcall(status aicall.Status) *aicall.AIcall {
	return &aicall.AIcall{
		Identity:      commonidentity.Identity{ID: claimTestAIcallID, CustomerID: claimTestCustomerID},
		ActiveflowID:  claimTestActiveflow,
		ReferenceType: aicall.ReferenceTypeCall,
		PipecatcallID: claimTestPipecatID,
		Status:        status,
	}
}

// fakeClaimCache is a CacheHandler whose only working methods are the termination claim, backed by a
// mutex protected map. It lets the tests run several terminations at once.
type fakeClaimCache struct {
	cachehandler.CacheHandler

	mu       sync.Mutex
	held     map[uuid.UUID]string
	extended []string
	released []string
}

func newFakeClaimCache() *fakeClaimCache {
	return &fakeClaimCache{held: map[uuid.UUID]string{}}
}

func (f *fakeClaimCache) TerminateClaimAcquire(_ context.Context, id uuid.UUID, token string, _ time.Duration) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.held[id]; ok {
		return false, nil
	}
	f.held[id] = token
	return true, nil
}

func (f *fakeClaimCache) TerminateClaimExtend(_ context.Context, id uuid.UUID, token string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.held[id] == token {
		f.extended = append(f.extended, token)
	}
	return nil
}

func (f *fakeClaimCache) TerminateClaimRelease(_ context.Context, id uuid.UUID, token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.held[id] == token {
		delete(f.held, id)
		f.released = append(f.released, token)
	}
	return nil
}

type claimTestEnv struct {
	h          *aicallHandler
	mockUtil   *utilhandler.MockUtilHandler
	mockReq    *requesthandler.MockRequestHandler
	mockNotify *notifyhandler.MockNotifyHandler
	mockDB     *dbhandler.MockDBHandler
}

func newClaimTestEnv(mc *gomock.Controller, cache cachehandler.CacheHandler) *claimTestEnv {
	e := &claimTestEnv{
		mockUtil:   utilhandler.NewMockUtilHandler(mc),
		mockReq:    requesthandler.NewMockRequestHandler(mc),
		mockNotify: notifyhandler.NewMockNotifyHandler(mc),
		mockDB:     dbhandler.NewMockDBHandler(mc),
	}
	e.h = &aicallHandler{
		utilHandler:   e.mockUtil,
		reqHandler:    e.mockReq,
		notifyHandler: e.mockNotify,
		db:            e.mockDB,
		cache:         cache,
	}
	return e
}

// expectEffects registers one full termination of a voice aicall (no confbridge) and counts each
// effect so that a second run is visible.
func (e *claimTestEnv) expectEffects(serviceStops, pipecatTerminates, updates *int32) {
	// a flow's session: every run that gets the claim looks its activeflow up
	e.mockReq.EXPECT().FlowV1ActiveflowGet(gomock.Any(), claimTestActiveflow).Return(callFlowAF, nil).AnyTimes()
	e.mockReq.EXPECT().FlowV1ActiveflowServiceStop(gomock.Any(), claimTestActiveflow, claimTestAIcallID, 0).DoAndReturn(
		func(_ context.Context, _, _ uuid.UUID, _ int) error { atomic.AddInt32(serviceStops, 1); return nil }).AnyTimes()
	e.mockReq.EXPECT().PipecatV1PipecatcallGet(gomock.Any(), claimTestPipecatID).Return(&pmpipecatcall.Pipecatcall{
		Identity: commonidentity.Identity{ID: claimTestPipecatID}, HostID: "host",
	}, nil).AnyTimes()
	e.mockReq.EXPECT().PipecatV1PipecatcallTerminate(gomock.Any(), "host", claimTestPipecatID).DoAndReturn(
		func(_ context.Context, _ string, _ uuid.UUID) (*pmpipecatcall.Pipecatcall, error) {
			atomic.AddInt32(pipecatTerminates, 1)
			return &pmpipecatcall.Pipecatcall{}, nil
		}).AnyTimes()
	now := time.Now()
	e.mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()
	e.mockDB.EXPECT().AIcallUpdate(gomock.Any(), claimTestAIcallID, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, _ map[aicall.Field]any) error {
			atomic.AddInt32(updates, 1)
			return nil
		}).AnyTimes()
	e.mockDB.EXPECT().AIcallGet(gomock.Any(), claimTestAIcallID).Return(newClaimTestAIcall(aicall.StatusProgressing), nil).AnyTimes()
	e.mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), claimTestCustomerID, aicall.EventTypeStatusTerminated, gomock.Any()).AnyTimes()
}

func Test_ProcessTerminate_claim_concurrentPaths(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	cache := newFakeClaimCache()
	e := newClaimTestEnv(mc, cache)
	e.mockUtil.EXPECT().UUIDCreate().DoAndReturn(func() uuid.UUID { return uuid.Must(uuid.NewV4()) }).AnyTimes()

	var stops, pipecatTerms, updates int32
	e.expectEffects(&stops, &pipecatTerms, &updates)

	// hangup, confbridge leaved, pipecatcall_terminated, the delayed timer and a REST call at once
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.h.ProcessTerminate(context.Background(), claimTestAIcallID); err != nil {
				t.Errorf("ProcessTerminate returned an error: %v", err)
			}
		}()
	}
	wg.Wait()

	if stops != 1 || pipecatTerms != 1 || updates != 1 {
		t.Errorf("effects must run once. service_stop: %d, pipecat_terminate: %d, update: %d", stops, pipecatTerms, updates)
	}
	if len(cache.extended) != 1 {
		t.Errorf("the winner must extend the claim once. extended: %d", len(cache.extended))
	}

	// a later trigger (the claim is kept) does nothing
	if _, err := e.h.ProcessTerminate(context.Background(), claimTestAIcallID); err != nil {
		t.Fatalf("late ProcessTerminate returned an error: %v", err)
	}
	if stops != 1 || updates != 1 {
		t.Errorf("a late trigger repeated the effects. service_stop: %d, update: %d", stops, updates)
	}
}

func Test_ProcessTerminate_claim_loserDoesNothing(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	cache := newFakeClaimCache()
	cache.held[claimTestAIcallID] = "someone-else"
	e := newClaimTestEnv(mc, cache)
	e.mockUtil.EXPECT().UUIDCreate().Return(uuid.Must(uuid.NewV4()))

	progressing := newClaimTestAIcall(aicall.StatusProgressing)
	e.mockDB.EXPECT().AIcallGet(gomock.Any(), claimTestAIcallID).Return(progressing, nil)
	// no other expectation: any effect fails the test.

	res, err := e.h.ProcessTerminate(context.Background(), claimTestAIcallID)
	if err != nil || res != progressing {
		t.Errorf("the loser must return the aicall as it is. res: %v, err: %v", res, err)
	}
	if len(cache.released) != 0 || len(cache.extended) != 0 {
		t.Errorf("the loser must not touch the claim of the owner")
	}
}

func Test_ProcessTerminate_claim_errorReleasesClaim(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	cache := newFakeClaimCache()
	e := newClaimTestEnv(mc, cache)
	e.mockUtil.EXPECT().UUIDCreate().DoAndReturn(func() uuid.UUID { return uuid.Must(uuid.NewV4()) }).AnyTimes()

	e.mockDB.EXPECT().AIcallGet(gomock.Any(), claimTestAIcallID).Return(newClaimTestAIcall(aicall.StatusProgressing), nil).AnyTimes()
	e.mockReq.EXPECT().FlowV1ActiveflowGet(gomock.Any(), claimTestActiveflow).Return(callFlowAF, nil).Times(2)
	e.mockReq.EXPECT().FlowV1ActiveflowServiceStop(gomock.Any(), claimTestActiveflow, claimTestAIcallID, 0).Return(nil)
	// first attempt: the pipecatcall lookup fails with a transient error
	e.mockReq.EXPECT().PipecatV1PipecatcallGet(gomock.Any(), claimTestPipecatID).Return(nil, errors.New("rpc timeout"))

	if _, err := e.h.ProcessTerminate(context.Background(), claimTestAIcallID); err == nil {
		t.Fatalf("expected the error of the failed step")
	}
	if _, held := cache.held[claimTestAIcallID]; held || len(cache.released) != 1 {
		t.Fatalf("a failed termination must release its claim. held: %v, released: %d", held, len(cache.released))
	}

	// the retry takes the claim again and finishes
	var stops, pipecatTerms, updates int32
	e.mockReq.EXPECT().FlowV1ActiveflowServiceStop(gomock.Any(), claimTestActiveflow, claimTestAIcallID, 0).DoAndReturn(
		func(_ context.Context, _, _ uuid.UUID, _ int) error { atomic.AddInt32(&stops, 1); return nil })
	e.mockReq.EXPECT().PipecatV1PipecatcallGet(gomock.Any(), claimTestPipecatID).Return(&pmpipecatcall.Pipecatcall{HostID: "host"}, nil)
	e.mockReq.EXPECT().PipecatV1PipecatcallTerminate(gomock.Any(), "host", gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ uuid.UUID) (*pmpipecatcall.Pipecatcall, error) {
			atomic.AddInt32(&pipecatTerms, 1)
			return &pmpipecatcall.Pipecatcall{}, nil
		})
	now := time.Now()
	e.mockUtil.EXPECT().TimeNow().Return(&now)
	e.mockDB.EXPECT().AIcallUpdate(gomock.Any(), claimTestAIcallID, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, _ map[aicall.Field]any) error {
			atomic.AddInt32(&updates, 1)
			return nil
		})
	e.mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), claimTestCustomerID, aicall.EventTypeStatusTerminated, gomock.Any())

	if _, err := e.h.ProcessTerminate(context.Background(), claimTestAIcallID); err != nil {
		t.Fatalf("the retry failed: %v", err)
	}
	if stops != 1 || pipecatTerms != 1 || updates != 1 {
		t.Errorf("the retry must finish the termination. stops: %d, terminates: %d, updates: %d", stops, pipecatTerms, updates)
	}
}

func Test_ProcessTerminate_claim_cacheFailureProceeds(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockCache := cachehandler.NewMockCacheHandler(mc)
	e := newClaimTestEnv(mc, mockCache)
	e.mockUtil.EXPECT().UUIDCreate().Return(uuid.Must(uuid.NewV4()))
	mockCache.EXPECT().TerminateClaimAcquire(gomock.Any(), claimTestAIcallID, gomock.Any(), terminateClaimLease).Return(false, errors.New("redis down"))

	var stops, pipecatTerms, updates int32
	e.expectEffects(&stops, &pipecatTerms, &updates)

	if _, err := e.h.ProcessTerminate(context.Background(), claimTestAIcallID); err != nil {
		t.Fatalf("a cache failure must not stop the termination: %v", err)
	}
	if stops != 1 || updates != 1 {
		t.Errorf("the termination must run without the claim. stops: %d, updates: %d", stops, updates)
	}
}

func Test_EventPMPipecatcallTerminated(t *testing.T) {
	otherPipecatID := uuid.FromStringOrNil("55555555-0000-0000-0000-0000000000a5")

	tests := []struct {
		name string

		event   *pmpipecatcall.Pipecatcall
		aicall  *aicall.AIcall
		getErr  error
		expectT bool // ProcessTerminate runs
	}{
		{
			name:    "voice aicall with the current pipecatcall",
			event:   &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: claimTestPipecatID}, ReferenceType: pmpipecatcall.ReferenceTypeAICall, ReferenceID: claimTestAIcallID},
			aicall:  newClaimTestAIcall(aicall.StatusProgressing),
			expectT: true,
		},
		{
			name:    "initiating voice aicall",
			event:   &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: claimTestPipecatID}, ReferenceType: pmpipecatcall.ReferenceTypeAICall, ReferenceID: claimTestAIcallID},
			aicall:  newClaimTestAIcall(aicall.StatusInitiating),
			expectT: true,
		},
		{
			name:   "not an aicall pipecatcall",
			event:  &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: claimTestPipecatID}, ReferenceType: pmpipecatcall.ReferenceTypeCall, ReferenceID: claimTestAIcallID},
			aicall: nil,
		},
		{
			name:  "conversation aicall is left to the chat handler",
			event: &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: claimTestPipecatID}, ReferenceType: pmpipecatcall.ReferenceTypeAICall, ReferenceID: claimTestAIcallID},
			aicall: func() *aicall.AIcall {
				a := newClaimTestAIcall(aicall.StatusProgressing)
				a.ReferenceType = aicall.ReferenceTypeConversation
				return a
			}(),
		},
		{
			name:  "contact_case aicall is left to the chat handler",
			event: &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: claimTestPipecatID}, ReferenceType: pmpipecatcall.ReferenceTypeAICall, ReferenceID: claimTestAIcallID},
			aicall: func() *aicall.AIcall {
				a := newClaimTestAIcall(aicall.StatusProgressing)
				a.ReferenceType = aicall.ReferenceTypeContactCase
				return a
			}(),
		},
		{
			name:   "event of an older pipecatcall",
			event:  &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: otherPipecatID}, ReferenceType: pmpipecatcall.ReferenceTypeAICall, ReferenceID: claimTestAIcallID},
			aicall: newClaimTestAIcall(aicall.StatusProgressing),
		},
		{
			name:   "already terminated",
			event:  &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: claimTestPipecatID}, ReferenceType: pmpipecatcall.ReferenceTypeAICall, ReferenceID: claimTestAIcallID},
			aicall: newClaimTestAIcall(aicall.StatusTerminated),
		},
		{
			name:   "already terminating",
			event:  &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: claimTestPipecatID}, ReferenceType: pmpipecatcall.ReferenceTypeAICall, ReferenceID: claimTestAIcallID},
			aicall: newClaimTestAIcall(aicall.StatusTerminating),
		},
		{
			name:   "aicall not found",
			event:  &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: claimTestPipecatID}, ReferenceType: pmpipecatcall.ReferenceTypeAICall, ReferenceID: claimTestAIcallID},
			getErr: errors.New("not found"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			cache := newFakeClaimCache()
			e := newClaimTestEnv(mc, cache)

			if tt.event.ReferenceType == pmpipecatcall.ReferenceTypeAICall {
				if tt.getErr != nil {
					e.mockDB.EXPECT().AIcallGet(gomock.Any(), claimTestAIcallID).Return(nil, tt.getErr)
				} else {
					e.mockDB.EXPECT().AIcallGet(gomock.Any(), claimTestAIcallID).Return(tt.aicall, nil).AnyTimes()
				}
			}

			var stops, pipecatTerms, updates int32
			if tt.expectT {
				e.mockUtil.EXPECT().UUIDCreate().Return(uuid.Must(uuid.NewV4()))
				e.expectEffects(&stops, &pipecatTerms, &updates)
			}

			e.h.EventPMPipecatcallTerminated(context.Background(), tt.event)

			if tt.expectT && (stops != 1 || updates != 1) {
				t.Errorf("the voice aicall must be terminated once. service_stop: %d, update: %d", stops, updates)
			}
		})
	}
}
