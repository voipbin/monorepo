package aicallhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-ai-manager/internal/config"
	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/pkg/dbhandler"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
)

var (
	dedicatedTestAIcallID   = uuid.FromStringOrNil("aaaaaaaa-1873-0000-0000-000000000001")
	dedicatedTestActiveflow = uuid.FromStringOrNil("aaaaaaaa-1873-0000-0000-000000000002")
	dedicatedTestFlowID     = uuid.FromStringOrNil("aaaaaaaa-1873-0000-0000-000000000003")
)

type dedicatedEnv struct {
	h          *aicallHandler
	mockUtil   *utilhandler.MockUtilHandler
	mockReq    *requesthandler.MockRequestHandler
	mockNotify *notifyhandler.MockNotifyHandler
	mockDB     *dbhandler.MockDBHandler
}

func newDedicatedEnv(t *testing.T) *dedicatedEnv {
	mc := gomock.NewController(t)
	e := &dedicatedEnv{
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
	}
	return e
}

func newDedicatedAIcall(referenceType aicall.ReferenceType, status aicall.Status) *aicall.AIcall {
	return &aicall.AIcall{
		Identity:      commonidentity.Identity{ID: dedicatedTestAIcallID},
		ActiveflowID:  dedicatedTestActiveflow,
		ReferenceType: referenceType,
		Status:        status,
	}
}

var (
	dedicatedAF = &fmactiveflow.Activeflow{ReferenceType: fmactiveflow.ReferenceTypeAPI}
	customerAF  = &fmactiveflow.Activeflow{ReferenceType: fmactiveflow.ReferenceTypeAPI, FlowID: dedicatedTestFlowID}
	callFlowAF  = &fmactiveflow.Activeflow{ReferenceType: fmactiveflow.ReferenceTypeCall, FlowID: dedicatedTestFlowID}
)

// expectTerminated expects the status write of a termination and returns that call, so that a
// test can order the activeflow stop after it.
func (e *dedicatedEnv) expectTerminated(c *aicall.AIcall, errUpdate error) *gomock.Call {
	e.mockUtil.EXPECT().TimeNow().Return(nil)
	res := *c
	res.Status = aicall.StatusTerminated
	update := e.mockDB.EXPECT().AIcallUpdate(gomock.Any(), c.ID, gomock.Any()).Return(errUpdate)
	if errUpdate == nil {
		e.mockDB.EXPECT().AIcallGet(gomock.Any(), c.ID).Return(&res, nil).After(update)
		e.mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), res.CustomerID, aicall.EventTypeStatusTerminated, &res)
	}
	return update
}

// expectFlowSteps expects the steps of a session that a flow started.
func (e *dedicatedEnv) expectFlowSteps(c *aicall.AIcall) {
	e.mockReq.EXPECT().FlowV1ActiveflowServiceStop(gomock.Any(), c.ActiveflowID, c.ID, 0).Return(nil)
	if c.ReferenceType != aicall.ReferenceTypeCall {
		e.mockReq.EXPECT().FlowV1ActiveflowContinue(gomock.Any(), c.ActiveflowID, c.ID).Return(nil)
	}
}

func Test_ProcessTerminate_dedicatedActiveflow(t *testing.T) {
	tests := []struct {
		name          string
		referenceType aicall.ReferenceType
		stopErr       error
	}{
		{"none", aicall.ReferenceTypeNone, nil},
		{"contact_case", aicall.ReferenceTypeContactCase, nil},
		{"api created call", aicall.ReferenceTypeCall, nil},
		{"stop failure does not fail the termination", aicall.ReferenceTypeNone, errors.New("timeout")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newDedicatedEnv(t)
			c := newDedicatedAIcall(tt.referenceType, aicall.StatusProgressing)

			e.mockDB.EXPECT().AIcallGet(gomock.Any(), c.ID).Return(c, nil)
			e.mockReq.EXPECT().FlowV1ActiveflowGet(gomock.Any(), c.ActiveflowID).Return(dedicatedAF, nil)
			update := e.expectTerminated(c, nil)
			e.mockReq.EXPECT().FlowV1ActiveflowStop(gomock.Any(), c.ActiveflowID).Return(dedicatedAF, tt.stopErr).After(update)

			res, err := e.h.ProcessTerminate(context.Background(), c.ID)
			if err != nil {
				t.Fatalf("expected ok, got: %v", err)
			}
			if res.Status != aicall.StatusTerminated {
				t.Errorf("wrong status: %s", res.Status)
			}
		})
	}
}

func Test_ProcessTerminate_notDedicatedActiveflow(t *testing.T) {
	tests := []struct {
		name          string
		referenceType aicall.ReferenceType
		activeflow    *fmactiveflow.Activeflow // nil: not looked up
		lookupErr     error
	}{
		{"flow call", aicall.ReferenceTypeCall, callFlowAF, nil},
		{"customer flow started by api", aicall.ReferenceTypeCall, customerAF, nil},
		{"not created by api, no flow id", aicall.ReferenceTypeCall, &fmactiveflow.Activeflow{ReferenceType: fmactiveflow.ReferenceTypeCall}, nil},
		{"task", aicall.ReferenceTypeTask, nil, nil},
		{"conversation waiting at the service", aicall.ReferenceTypeConversation, &fmactiveflow.Activeflow{Status: fmactiveflow.StatusRunning}, nil},
		{"conversation lookup failure", aicall.ReferenceTypeConversation, nil, errors.New("timeout")},
		{"lookup failure", aicall.ReferenceTypeNone, nil, errors.New("timeout")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newDedicatedEnv(t)
			c := newDedicatedAIcall(tt.referenceType, aicall.StatusProgressing)

			e.mockDB.EXPECT().AIcallGet(gomock.Any(), c.ID).Return(c, nil)
			if tt.activeflow != nil || tt.lookupErr != nil {
				e.mockReq.EXPECT().FlowV1ActiveflowGet(gomock.Any(), c.ActiveflowID).Return(tt.activeflow, tt.lookupErr)
			}
			e.expectFlowSteps(c)
			e.expectTerminated(c, nil)

			if _, err := e.h.ProcessTerminate(context.Background(), c.ID); err != nil {
				t.Fatalf("expected ok, got: %v", err)
			}
		})
	}
}

// A conversation activeflow that had nothing left to do after ai_talk has already ended: the
// termination neither stops the service nor continues it (no such call is expected on the mock).
func Test_ProcessTerminate_endedConversationActiveflow(t *testing.T) {
	e := newDedicatedEnv(t)
	c := newDedicatedAIcall(aicall.ReferenceTypeConversation, aicall.StatusProgressing)

	e.mockDB.EXPECT().AIcallGet(gomock.Any(), c.ID).Return(c, nil)
	e.mockReq.EXPECT().FlowV1ActiveflowGet(gomock.Any(), c.ActiveflowID).Return(&fmactiveflow.Activeflow{Status: fmactiveflow.StatusEnded}, nil)
	e.expectTerminated(c, nil)

	res, err := e.h.ProcessTerminate(context.Background(), c.ID)
	if err != nil {
		t.Fatalf("expected ok, got: %v", err)
	}
	if res.Status != aicall.StatusTerminated {
		t.Errorf("wrong status: %s", res.Status)
	}
}

func Test_ProcessTerminate_dedicatedActiveflow_statusUpdateFailure(t *testing.T) {
	e := newDedicatedEnv(t)
	c := newDedicatedAIcall(aicall.ReferenceTypeNone, aicall.StatusProgressing)

	e.mockDB.EXPECT().AIcallGet(gomock.Any(), c.ID).Return(c, nil)
	e.mockReq.EXPECT().FlowV1ActiveflowGet(gomock.Any(), c.ActiveflowID).Return(dedicatedAF, nil)
	e.expectTerminated(c, errors.New("db down"))
	// no FlowV1ActiveflowStop: the session is not saved as terminated

	if _, err := e.h.ProcessTerminate(context.Background(), c.ID); err == nil {
		t.Errorf("expected error")
	}
}

func Test_Delete_dedicatedActiveflow(t *testing.T) {
	tests := []struct {
		name string
		aic  *aicall.AIcall
	}{
		{"none", newDedicatedAIcall(aicall.ReferenceTypeNone, aicall.StatusProgressing)},
		{"contact_case", newDedicatedAIcall(aicall.ReferenceTypeContactCase, aicall.StatusInitiating)},
		{"api created call", newDedicatedAIcall(aicall.ReferenceTypeCall, aicall.StatusProgressing)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newDedicatedEnv(t)
			c := tt.aic

			// a canceled caller must not stop the termination
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			live := gomock.Cond(func(x any) bool { return x.(context.Context).Err() == nil })

			e.mockDB.EXPECT().AIcallGet(gomock.Any(), c.ID).Return(c, nil)
			e.mockReq.EXPECT().FlowV1ActiveflowGet(live, c.ActiveflowID).Return(dedicatedAF, nil)
			update := e.expectTerminated(c, nil)
			stop := e.mockReq.EXPECT().FlowV1ActiveflowStop(live, c.ActiveflowID).Return(dedicatedAF, nil).After(update)
			deleted := e.mockDB.EXPECT().AIcallDelete(ctx, c.ID).Return(nil).After(stop)
			e.mockDB.EXPECT().AIcallGet(ctx, c.ID).Return(c, nil).After(deleted)

			if _, err := e.h.Delete(ctx, c.ID); err != nil {
				t.Fatalf("expected ok, got: %v", err)
			}
		})
	}
}

// Test_Delete_keepsOtherSessions proves that a delete changes nothing but the row when there is
// nothing to terminate, and that a failure before the termination does not stop the delete.
func Test_Delete_keepsOtherSessions(t *testing.T) {
	nilActiveflow := newDedicatedAIcall(aicall.ReferenceTypeNone, aicall.StatusProgressing)
	nilActiveflow.ActiveflowID = uuid.Nil

	tests := []struct {
		name       string
		aic        *aicall.AIcall
		readErr    error
		activeflow *fmactiveflow.Activeflow
		lookupErr  error
	}{
		{"terminated", newDedicatedAIcall(aicall.ReferenceTypeNone, aicall.StatusTerminated), nil, nil, nil},
		{"flow call", newDedicatedAIcall(aicall.ReferenceTypeCall, aicall.StatusProgressing), nil, callFlowAF, nil},
		{"customer flow started by api", newDedicatedAIcall(aicall.ReferenceTypeCall, aicall.StatusProgressing), nil, customerAF, nil},
		{"task", newDedicatedAIcall(aicall.ReferenceTypeTask, aicall.StatusProgressing), nil, nil, nil},
		{"conversation", newDedicatedAIcall(aicall.ReferenceTypeConversation, aicall.StatusProgressing), nil, nil, nil},
		{"no activeflow", nilActiveflow, nil, nil, nil},
		{"read failure", newDedicatedAIcall(aicall.ReferenceTypeNone, aicall.StatusProgressing), errors.New("db down"), nil, nil},
		{"lookup failure", newDedicatedAIcall(aicall.ReferenceTypeNone, aicall.StatusProgressing), nil, nil, errors.New("timeout")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newDedicatedEnv(t)
			c := tt.aic
			ctx := context.Background()

			read := e.mockDB.EXPECT().AIcallGet(gomock.Any(), c.ID).Return(c, tt.readErr)
			if tt.activeflow != nil || tt.lookupErr != nil {
				e.mockReq.EXPECT().FlowV1ActiveflowGet(gomock.Any(), c.ActiveflowID).Return(tt.activeflow, tt.lookupErr)
			}
			e.mockDB.EXPECT().AIcallDelete(ctx, c.ID).Return(nil)
			e.mockDB.EXPECT().AIcallGet(ctx, c.ID).Return(c, nil).After(read)

			if _, err := e.h.Delete(ctx, c.ID); err != nil {
				t.Fatalf("expected ok, got: %v", err)
			}
		})
	}
}

func Test_Delete_dedicatedActiveflow_claim(t *testing.T) {
	tests := []struct {
		name       string
		heldByPeer bool
		pipecatErr error

		expectExtended int
		expectReleased int
	}{
		{name: "termination keeps the claim", expectExtended: 1},
		{name: "another path owns the claim", heldByPeer: true},
		{name: "termination failure releases the claim", pipecatErr: errors.New("timeout"), expectReleased: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newDedicatedEnv(t)
			cache := newFakeClaimCache()
			e.h.cache = cache
			if tt.heldByPeer {
				cache.held[dedicatedTestAIcallID] = "peer"
			}
			e.mockUtil.EXPECT().UUIDCreate().Return(dedicatedTestFlowID)

			c := newDedicatedAIcall(aicall.ReferenceTypeNone, aicall.StatusProgressing)
			ctx := context.Background()

			e.mockDB.EXPECT().AIcallGet(gomock.Any(), c.ID).Return(c, nil)
			e.mockReq.EXPECT().FlowV1ActiveflowGet(gomock.Any(), c.ActiveflowID).Return(dedicatedAF, nil)
			switch {
			case tt.pipecatErr != nil:
				c.PipecatcallID = dedicatedTestFlowID
				e.mockReq.EXPECT().PipecatV1PipecatcallGet(gomock.Any(), c.PipecatcallID).Return(nil, tt.pipecatErr)
			case !tt.heldByPeer:
				update := e.expectTerminated(c, nil)
				e.mockReq.EXPECT().FlowV1ActiveflowStop(gomock.Any(), c.ActiveflowID).Return(dedicatedAF, nil).After(update)
			}
			e.mockDB.EXPECT().AIcallDelete(ctx, c.ID).Return(nil)
			e.mockDB.EXPECT().AIcallGet(ctx, c.ID).Return(c, nil)

			if _, err := e.h.Delete(ctx, c.ID); err != nil {
				t.Fatalf("expected ok, got: %v", err)
			}
			if len(cache.extended) != tt.expectExtended || len(cache.released) != tt.expectReleased {
				t.Errorf("wrong claim use. extended: %d, released: %d", len(cache.extended), len(cache.released))
			}
		})
	}
}

// Test_Delete_slowTermination proves that a delete does not wait for a slow termination, and that
// the termination still ends the activeflow afterwards.
func Test_Delete_slowTermination(t *testing.T) {
	e := newDedicatedEnv(t)
	e.h.deleteTerminateWait = 10 * time.Millisecond

	c := newDedicatedAIcall(aicall.ReferenceTypeNone, aicall.StatusProgressing)
	ctx := context.Background()
	deleted := make(chan struct{})
	stopped := make(chan struct{})

	e.mockDB.EXPECT().AIcallGet(gomock.Any(), c.ID).Return(c, nil)
	e.mockReq.EXPECT().FlowV1ActiveflowGet(gomock.Any(), c.ActiveflowID).DoAndReturn(
		func(context.Context, uuid.UUID) (*fmactiveflow.Activeflow, error) {
			// answers only after the delete is done
			<-deleted
			return dedicatedAF, nil
		})
	update := e.expectTerminated(c, nil)
	e.mockReq.EXPECT().FlowV1ActiveflowStop(gomock.Any(), c.ActiveflowID).DoAndReturn(
		func(context.Context, uuid.UUID) (*fmactiveflow.Activeflow, error) {
			close(stopped)
			return dedicatedAF, nil
		}).After(update)
	e.mockDB.EXPECT().AIcallDelete(ctx, c.ID).Return(nil)
	e.mockDB.EXPECT().AIcallGet(ctx, c.ID).Return(c, nil)

	start := time.Now()
	if _, err := e.h.Delete(ctx, c.ID); err != nil {
		t.Fatalf("expected ok, got: %v", err)
	}
	// the override is 10ms; far below the default wait
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Errorf("delete waited for the termination: %s", elapsed)
	}
	close(deleted)

	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the activeflow was not stopped")
	}
}

// Test_Delete_listeningWithoutCache is the ai-control path: a handler without a cache deletes a
// contact_case aicall that listens to a call.
func Test_Delete_listeningWithoutCache(t *testing.T) {
	e := newDedicatedEnv(t)

	c := newDedicatedAIcall(aicall.ReferenceTypeContactCase, aicall.StatusProgressing)
	c.Metadata = map[string]any{
		aicall.MetaKeyListenTranscribeID: dedicatedTestFlowID.String(),
	}
	c.ListenCallID = dedicatedTestAIcallID
	ctx := context.Background()
	if !listenTerminateNeedsStop(c) {
		t.Fatal("the fixture must be a listening aicall")
	}

	e.mockDB.EXPECT().AIcallGet(gomock.Any(), c.ID).Return(c, nil).Times(3) // read, listen state re-read, after delete
	e.mockReq.EXPECT().FlowV1ActiveflowGet(gomock.Any(), c.ActiveflowID).Return(dedicatedAF, nil)
	e.mockDB.EXPECT().AIcallUpdateNoTouchTMUpdate(gomock.Any(), c.ID, gomock.Any()).Return(nil)
	e.mockUtil.EXPECT().TimeNow().Return(nil)
	e.mockDB.EXPECT().AIcallUpdate(gomock.Any(), c.ID, gomock.Any()).Return(nil)
	e.mockDB.EXPECT().AIcallGet(gomock.Any(), c.ID).Return(c, nil)
	e.mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), c.CustomerID, aicall.EventTypeStatusTerminated, c)
	e.mockReq.EXPECT().FlowV1ActiveflowStop(gomock.Any(), c.ActiveflowID).Return(dedicatedAF, nil)
	e.mockDB.EXPECT().AIcallDelete(ctx, c.ID).Return(nil)

	if _, err := e.h.Delete(ctx, c.ID); err != nil {
		t.Fatalf("expected ok, got: %v", err)
	}
}

// Test_startReferenceTypeContactCase_idleExpiryKeepsActiveflow: the idle expiry stops nothing
// when the expired session's activeflow is not dedicated, or when the session is not saved as
// terminated. The second create fails to end the retry loop.
func Test_startReferenceTypeContactCase_idleExpiryKeepsActiveflow(t *testing.T) {
	config.SetAIcallConversationIdleTimeoutHoursForTest(24)

	tests := []struct {
		name      string
		errUpdate error
	}{
		{"flow activeflow", nil},
		{"status update failure", errors.New("db down")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newDedicatedEnv(t)
			ctx := context.Background()
			a := &ai.AI{Identity: commonidentity.Identity{ID: dedicatedTestFlowID}}
			referenceID := uuid.FromStringOrNil("aaaaaaaa-1873-0000-0000-000000000004")

			staleTM := time.Now().Add(-25 * time.Hour)
			existing := newDedicatedAIcall(aicall.ReferenceTypeContactCase, aicall.StatusProgressing)
			existing.TMUpdate = &staleTM

			e.mockUtil.EXPECT().UUIDCreate().Return(dedicatedTestFlowID).Times(4)
			first := e.mockDB.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(errors.New("Error 1062: Duplicate entry"))
			e.mockDB.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(errors.New("stop here")).After(first)
			e.mockDB.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, a.CustomerID, referenceID).Return(existing, nil)
			e.expectTerminated(existing, tt.errUpdate)
			if tt.errUpdate == nil {
				e.mockReq.EXPECT().FlowV1ActiveflowGet(ctx, existing.ActiveflowID).Return(callFlowAF, nil)
			}
			// no FlowV1ActiveflowStop

			if _, err := e.h.startReferenceTypeContactCase(ctx, uuid.Nil, a, aicall.AssistanceTypeAI, a.ID, uuid.Nil, referenceID, nil, uuid.Nil); err == nil {
				t.Errorf("expected error")
			}
		})
	}
}

// Test_clearListenState_cacheFailures: a failing cache step does not stop the following ones,
// nor the database bookkeeping.
func Test_clearListenState_cacheFailures(t *testing.T) {
	mc := gomock.NewController(t)
	m := newListenTurnHarness(mc)
	ctx := context.Background()

	c := listeningConversationAIcall()
	c.Metadata[aicall.MetaKeyListenTranscribeID] = dedicatedTestFlowID.String()
	errCache := errors.New("redis down")

	gomock.InOrder(
		m.cache.EXPECT().ListenAIcallIDRemove(ctx, dedicatedTestFlowID, c.ID).Return(errCache),
		m.cache.EXPECT().ListenConversationAIcallIDRemove(ctx, lcConversationID, c.ID).Return(errCache),
		m.cache.EXPECT().ListenStateClear(ctx, c.ID).Return(errCache),
		m.db.EXPECT().AIcallGet(ctx, c.ID).Return(c, nil),
		m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(ctx, c.ID, gomock.Any()).Return(nil),
	)

	m.h.clearListenState(ctx, c)
}
