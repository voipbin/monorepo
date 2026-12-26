package campaigncallhandler

// These tests run the finishing and reconcile logic on the real database handler with the sqlite test
// database, so the conditional writes decide who wins as they do in production.

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	omoutdialtarget "monorepo/bin-outdial-manager/models/outdialtarget"

	"github.com/gofrs/uuid"
	_ "github.com/mattn/go-sqlite3"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-campaign-manager/models/campaigncall"
	"monorepo/bin-campaign-manager/pkg/cachehandler"
	"monorepo/bin-campaign-manager/pkg/dbhandler"
)

type dbFixture struct {
	h   *campaigncallHandler
	db  dbhandler.DBHandler
	req *requesthandler.MockRequestHandler

	mu       sync.Mutex
	targets  []omoutdialtarget.Status // target updates, in order
	webhooks []campaigncall.Campaigncall
}

func newDBFixture(t *testing.T) *dbFixture {
	t.Helper()

	sqlDB, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "test.db")+"?_busy_timeout=10000")
	if err != nil {
		t.Fatalf("could not open the database: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	schema, err := os.ReadFile("../../scripts/database_scripts/table_campaigncalls.sql")
	if err != nil {
		t.Fatalf("could not read the schema: %v", err)
	}
	if _, err := sqlDB.Exec(string(schema)); err != nil {
		t.Fatalf("could not create the table: %v", err)
	}

	mc := gomock.NewController(t)
	cache := cachehandler.NewMockCacheHandler(mc)
	cache.EXPECT().CampaigncallGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("cache miss")).AnyTimes()
	cache.EXPECT().CampaigncallSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	f := &dbFixture{
		db:  dbhandler.NewHandler(sqlDB, cache),
		req: requesthandler.NewMockRequestHandler(mc),
	}
	notify := notifyhandler.NewMockNotifyHandler(mc)
	notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), campaigncall.EventTypeCampaigncallUpdated, gomock.Any()).Do(
		func(_ context.Context, _ uuid.UUID, _ string, data any) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.webhooks = append(f.webhooks, *data.(*campaigncall.Campaigncall))
		}).AnyTimes()
	f.h = &campaigncallHandler{
		util:          utilhandler.NewUtilHandler(),
		db:            f.db,
		reqHandler:    f.req,
		notifyHandler: notify,
	}

	return f
}

// expectTargetUpdates records every outdial target update. during runs inside each update, before it returns.
func (f *dbFixture) expectTargetUpdates(during func(status omoutdialtarget.Status)) {
	f.req.EXPECT().OutdialV1OutdialtargetUpdateStatus(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, status omoutdialtarget.Status) (*omoutdialtarget.OutdialTarget, error) {
			if during != nil {
				during(status)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.targets = append(f.targets, status)
			return &omoutdialtarget.OutdialTarget{}, nil
		}).AnyTimes()
}

func (f *dbFixture) create(t *testing.T, referenceType campaigncall.ReferenceType, targetID uuid.UUID) *campaigncall.Campaigncall {
	t.Helper()

	cc := &campaigncall.Campaigncall{
		Identity:        commonidentity.Identity{ID: uuid.Must(uuid.NewV4())},
		OutdialTargetID: targetID,
		ActiveflowID:    uuid.Must(uuid.NewV4()),
		ReferenceType:   referenceType,
		ReferenceID:     uuid.Must(uuid.NewV4()),
		Status:          campaigncall.StatusDialing,
	}
	if err := f.db.CampaigncallCreate(context.Background(), cc); err != nil {
		t.Fatalf("could not create the campaigncall: %v", err)
	}

	return f.get(t, cc.ID)
}

func (f *dbFixture) get(t *testing.T, id uuid.UUID) *campaigncall.Campaigncall {
	t.Helper()

	res, err := f.db.CampaigncallGet(context.Background(), id)
	if err != nil {
		t.Fatalf("could not get the campaigncall: %v", err)
	}

	return res
}

func (f *dbFixture) assert(t *testing.T, id uuid.UUID, status campaigncall.Status, result campaigncall.Result, targets []omoutdialtarget.Status, webhooks int) {
	t.Helper()

	cc := f.get(t, id)
	if cc.Status != status || cc.Result != result {
		t.Errorf("wrong campaigncall. expect: %s/%q, got: %s/%q", status, result, cc.Status, cc.Result)
	}
	if len(f.targets) != len(targets) {
		t.Fatalf("wrong target updates. expect: %v, got: %v", targets, f.targets)
	}
	for i := range targets {
		if f.targets[i] != targets[i] {
			t.Errorf("wrong target updates. expect: %v, got: %v", targets, f.targets)
		}
	}
	if len(f.webhooks) != webhooks {
		t.Errorf("wrong webhook count. expect: %d, got: %d", webhooks, len(f.webhooks))
	}
}

func Test_DoneIfOpen_concurrent(t *testing.T) {
	f := newDBFixture(t)
	f.expectTargetUpdates(nil)
	cc := f.create(t, campaigncall.ReferenceTypeCall, uuid.Must(uuid.NewV4()))

	var wg sync.WaitGroup
	winners := 0
	for range 8 {
		wg.Go(func() {
			changed, err := f.h.DoneIfOpen(context.Background(), cc, campaigncall.ResultFail)
			if err != nil {
				t.Errorf("could not finish: %v", err)
			}
			if changed {
				f.mu.Lock()
				defer f.mu.Unlock()
				winners++
			}
		})
	}
	wg.Wait()

	if winners != 1 {
		t.Errorf("expected one winner, got: %d", winners)
	}
	f.assert(t, cc.ID, campaigncall.StatusDone, campaigncall.ResultFail, []omoutdialtarget.Status{omoutdialtarget.StatusIdle}, 1)
}

// A success arrives after a failure was recorded for the same call.
func Test_lateSuccess(t *testing.T) {
	answered := &cmcall.Call{HangupReason: cmcall.HangupReasonNormal}
	idle, done := omoutdialtarget.StatusIdle, omoutdialtarget.StatusDone

	t.Run("campaigncall is done already", func(t *testing.T) {
		f := newDBFixture(t)
		f.expectTargetUpdates(nil)
		cc := f.create(t, campaigncall.ReferenceTypeCall, uuid.Must(uuid.NewV4()))
		if _, err := f.h.Done(context.Background(), cc.ID, campaigncall.ResultFail); err != nil {
			t.Fatalf("could not finish: %v", err)
		}

		// the event handler holds the row as it was before the failure, and the event comes twice
		for range 2 {
			if _, err := f.h.EventHandleReferenceCallHungup(context.Background(), answered, cc); err != nil {
				t.Fatalf("could not handle the hangup: %v", err)
			}
		}

		f.assert(t, cc.ID, campaigncall.StatusDone, campaigncall.ResultSuccess, []omoutdialtarget.Status{idle, done}, 2)
	})

	t.Run("campaigncall is still being finished", func(t *testing.T) {
		f := newDBFixture(t)
		cc := f.create(t, campaigncall.ReferenceTypeCall, uuid.Must(uuid.NewV4()))
		var once sync.Once
		f.expectTargetUpdates(func(status omoutdialtarget.Status) {
			if status != idle {
				return
			}
			once.Do(func() {
				// the success arrives while the failure updates the target
				if _, err := f.h.EventHandleReferenceCallHungup(context.Background(), answered, cc); err != nil {
					t.Errorf("could not handle the hangup: %v", err)
				}
			})
		})

		if _, err := f.h.Done(context.Background(), cc.ID, campaigncall.ResultFail); err != nil {
			t.Fatalf("could not finish: %v", err)
		}

		// the success target update comes again after the late idle, and there is one webhook
		f.assert(t, cc.ID, campaigncall.StatusDone, campaigncall.ResultSuccess, []omoutdialtarget.Status{done, idle, done}, 1)
		if f.webhooks[0].Result != campaigncall.ResultSuccess || f.webhooks[0].Status != campaigncall.StatusDone {
			t.Errorf("wrong webhook: %s/%s", f.webhooks[0].Status, f.webhooks[0].Result)
		}
	})
}

func Test_Reconcile(t *testing.T) {
	notFound := func(service commonoutline.ServiceName) error {
		return cerrors.NotFound(service, "NOT_FOUND", "not found")
	}
	hangup := func(reason cmcall.HangupReason) *cmcall.Call {
		return &cmcall.Call{Status: cmcall.StatusHangup, HangupReason: reason}
	}
	now := time.Now()

	tests := []struct {
		name          string
		referenceType campaigncall.ReferenceType

		call    *cmcall.Call
		af      *fmactiveflow.Activeflow
		lookErr error

		expectResult campaigncall.Result // none: stays open
		expectTarget omoutdialtarget.Status
		expectErr    bool
	}{
		{name: "call answered and ended", referenceType: campaigncall.ReferenceTypeCall, call: hangup(cmcall.HangupReasonNormal), expectResult: campaigncall.ResultSuccess, expectTarget: omoutdialtarget.StatusDone},
		{name: "call busy", referenceType: campaigncall.ReferenceTypeCall, call: hangup(cmcall.HangupReasonBusy), expectResult: campaigncall.ResultFail, expectTarget: omoutdialtarget.StatusIdle},
		{name: "call with an unknown hangup reason", referenceType: campaigncall.ReferenceTypeCall, call: hangup("something new"), expectResult: campaigncall.ResultFail, expectTarget: omoutdialtarget.StatusIdle},
		{name: "call does not exist", referenceType: campaigncall.ReferenceTypeCall, lookErr: notFound(commonoutline.ServiceNameCallManager), expectResult: campaigncall.ResultFail, expectTarget: omoutdialtarget.StatusIdle},
		{name: "call still running", referenceType: campaigncall.ReferenceTypeCall, call: &cmcall.Call{Status: cmcall.StatusProgressing}},
		{name: "call lookup timeout", referenceType: campaigncall.ReferenceTypeCall, lookErr: context.DeadlineExceeded, expectErr: true},
		{name: "call lookup not found of another service", referenceType: campaigncall.ReferenceTypeCall, lookErr: notFound(commonoutline.ServiceNameFlowManager), expectErr: true},
		{name: "call lookup untyped not found", referenceType: campaigncall.ReferenceTypeCall, lookErr: errors.New("not found"), expectErr: true},
		{name: "flow ended", referenceType: campaigncall.ReferenceTypeFlow, af: &fmactiveflow.Activeflow{Status: fmactiveflow.StatusEnded}, expectResult: campaigncall.ResultSuccess, expectTarget: omoutdialtarget.StatusDone},
		{name: "flow deleted", referenceType: campaigncall.ReferenceTypeFlow, af: &fmactiveflow.Activeflow{Status: fmactiveflow.StatusRunning, TMDelete: &now}, expectResult: campaigncall.ResultSuccess, expectTarget: omoutdialtarget.StatusDone},
		{name: "flow does not exist", referenceType: campaigncall.ReferenceTypeFlow, lookErr: notFound(commonoutline.ServiceNameFlowManager), expectResult: campaigncall.ResultFail, expectTarget: omoutdialtarget.StatusIdle},
		{name: "flow still running", referenceType: campaigncall.ReferenceTypeFlow, af: &fmactiveflow.Activeflow{Status: fmactiveflow.StatusRunning}},
		{name: "flow lookup error", referenceType: campaigncall.ReferenceTypeFlow, lookErr: errors.New("boom"), expectErr: true},
		{name: "no reference", referenceType: campaigncall.ReferenceTypeNone},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newDBFixture(t)
			f.expectTargetUpdates(nil)
			cc := f.create(t, tt.referenceType, uuid.Must(uuid.NewV4()))

			switch tt.referenceType {
			case campaigncall.ReferenceTypeCall:
				f.req.EXPECT().CallV1CallGet(gomock.Any(), cc.ReferenceID).Return(tt.call, tt.lookErr)
			case campaigncall.ReferenceTypeFlow:
				f.req.EXPECT().FlowV1ActiveflowGet(gomock.Any(), cc.ActiveflowID).Return(tt.af, tt.lookErr)
			}

			finished, err := f.h.Reconcile(context.Background(), cc, time.Now())
			if (err != nil) != tt.expectErr {
				t.Fatalf("wrong error: %v", err)
			}

			if tt.expectResult == campaigncall.ResultNone {
				if finished {
					t.Errorf("expected nothing to be finished")
				}
				f.assert(t, cc.ID, campaigncall.StatusDialing, campaigncall.ResultNone, nil, 0)
				return
			}
			if !finished {
				t.Errorf("expected the campaigncall to be finished")
			}
			f.assert(t, cc.ID, campaigncall.StatusDone, tt.expectResult, []omoutdialtarget.Status{tt.expectTarget}, 1)
		})
	}
}

// The hangup event wins between the lookup of the pass and its claim.
func Test_Reconcile_eventFirst(t *testing.T) {
	f := newDBFixture(t)
	f.expectTargetUpdates(nil)
	cc := f.create(t, campaigncall.ReferenceTypeCall, uuid.Must(uuid.NewV4()))
	ended := &cmcall.Call{Status: cmcall.StatusHangup, HangupReason: cmcall.HangupReasonBusy}

	f.req.EXPECT().CallV1CallGet(gomock.Any(), cc.ReferenceID).DoAndReturn(func(ctx context.Context, _ uuid.UUID) (*cmcall.Call, error) {
		if _, err := f.h.EventHandleReferenceCallHungup(ctx, ended, cc); err != nil {
			t.Errorf("could not handle the hangup: %v", err)
		}
		return ended, nil
	})

	finished, err := f.h.Reconcile(context.Background(), cc, time.Now())
	if err != nil || finished {
		t.Errorf("expected nothing left to finish. finished: %v, err: %v", finished, err)
	}
	f.assert(t, cc.ID, campaigncall.StatusDone, campaigncall.ResultFail, []omoutdialtarget.Status{omoutdialtarget.StatusIdle}, 1)
}

// A process claimed the result and stopped before it marked the campaigncall done.
func Test_Reconcile_resume(t *testing.T) {
	f := newDBFixture(t)
	f.expectTargetUpdates(nil)
	cc := f.create(t, campaigncall.ReferenceTypeCall, uuid.Must(uuid.NewV4()))
	if claimed, err := f.db.CampaigncallClaimResult(context.Background(), cc.ID, campaigncall.ResultSuccess); err != nil || !claimed {
		t.Fatalf("could not claim. claimed: %v, err: %v", claimed, err)
	}
	cc = f.get(t, cc.ID)

	// claimed a moment ago: somebody may still be working on it
	finished, err := f.h.Reconcile(context.Background(), cc, time.Now().UTC().Add(-time.Minute))
	if err != nil || finished {
		t.Fatalf("expected the fresh claim to be left alone. finished: %v, err: %v", finished, err)
	}
	f.assert(t, cc.ID, campaigncall.StatusDialing, campaigncall.ResultSuccess, nil, 0)

	// the claim is old
	finished, err = f.h.Reconcile(context.Background(), cc, time.Now().UTC().Add(time.Minute))
	if err != nil || !finished {
		t.Fatalf("expected the old claim to be resumed. finished: %v, err: %v", finished, err)
	}
	f.assert(t, cc.ID, campaigncall.StatusDone, campaigncall.ResultSuccess, []omoutdialtarget.Status{omoutdialtarget.StatusDone}, 1)
}

// The target of a row that was never finished has been dialed again: the old row must not release it.
func Test_Reconcile_newerCampaigncall(t *testing.T) {
	f := newDBFixture(t)
	f.expectTargetUpdates(nil)
	targetID := uuid.Must(uuid.NewV4())
	old := f.create(t, campaigncall.ReferenceTypeCall, targetID)
	time.Sleep(2 * time.Millisecond)
	newer := f.create(t, campaigncall.ReferenceTypeCall, targetID)

	f.req.EXPECT().CallV1CallGet(gomock.Any(), old.ReferenceID).Return(nil, cerrors.NotFound(commonoutline.ServiceNameCallManager, "CALL_NOT_FOUND", "not found"))

	finished, err := f.h.Reconcile(context.Background(), old, time.Now())
	if err != nil || !finished {
		t.Fatalf("expected the old row to be finished. finished: %v, err: %v", finished, err)
	}
	f.assert(t, old.ID, campaigncall.StatusDone, campaigncall.ResultFail, nil, 1)
	if got := f.get(t, newer.ID); got.Status != campaigncall.StatusDialing {
		t.Errorf("expected the newer campaigncall to stay open, got: %s", got.Status)
	}
}

// A resumed claim leaves the target alone only when this target has a newer campaigncall.
func Test_Reconcile_resume_newerCampaigncall(t *testing.T) {
	tests := []struct {
		name       string
		sameTarget bool
		targets    []omoutdialtarget.Status
	}{
		{"newer campaigncall of the same target", true, nil},
		{"newer campaigncall of another target", false, []omoutdialtarget.Status{omoutdialtarget.StatusDone}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newDBFixture(t)
			f.expectTargetUpdates(nil)
			old := f.create(t, campaigncall.ReferenceTypeCall, uuid.Must(uuid.NewV4()))
			if claimed, err := f.db.CampaigncallClaimResult(context.Background(), old.ID, campaigncall.ResultSuccess); err != nil || !claimed {
				t.Fatalf("could not claim. claimed: %v, err: %v", claimed, err)
			}
			time.Sleep(2 * time.Millisecond)
			targetID := old.OutdialTargetID
			if !tt.sameTarget {
				targetID = uuid.Must(uuid.NewV4())
			}
			f.create(t, campaigncall.ReferenceTypeCall, targetID)

			finished, err := f.h.Reconcile(context.Background(), f.get(t, old.ID), time.Now().UTC().Add(time.Minute))
			if err != nil || !finished {
				t.Fatalf("expected the old claim to be resumed. finished: %v, err: %v", finished, err)
			}
			f.assert(t, old.ID, campaigncall.StatusDone, campaigncall.ResultSuccess, tt.targets, 1)
		})
	}
}

// A claim taken over while its first owner was only slow: the campaigncall is marked done and published once.
func Test_finish_twice(t *testing.T) {
	f := newDBFixture(t)
	f.expectTargetUpdates(nil)
	cc := f.create(t, campaigncall.ReferenceTypeCall, uuid.Must(uuid.NewV4()))
	if claimed, err := f.db.CampaigncallClaimResult(context.Background(), cc.ID, campaigncall.ResultFail); err != nil || !claimed {
		t.Fatalf("could not claim. claimed: %v, err: %v", claimed, err)
	}

	for range 2 {
		if err := f.h.finish(context.Background(), cc, campaigncall.ResultFail, false); err != nil {
			t.Fatalf("could not finish: %v", err)
		}
	}

	if len(f.webhooks) != 1 {
		t.Errorf("wrong webhook count. expect: 1, got: %d", len(f.webhooks))
	}
	if reclaimed, err := f.db.CampaigncallReclaim(context.Background(), cc.ID, time.Now().UTC().Add(time.Minute)); err != nil || reclaimed {
		t.Errorf("a done campaigncall must not be taken over. reclaimed: %v, err: %v", reclaimed, err)
	}
}

func Test_ListOpen(t *testing.T) {
	f := newDBFixture(t)
	f.expectTargetUpdates(nil)

	ids := []uuid.UUID{}
	for range 4 {
		ids = append(ids, f.create(t, campaigncall.ReferenceTypeCall, uuid.Must(uuid.NewV4())).ID)
		time.Sleep(2 * time.Millisecond)
	}
	if _, err := f.h.Done(context.Background(), ids[1], campaigncall.ResultFail); err != nil {
		t.Fatalf("could not finish: %v", err)
	}
	if _, err := f.h.Progressing(context.Background(), ids[2]); err != nil {
		t.Fatalf("could not progress: %v", err)
	}
	cutoff := *f.get(t, ids[3]).TMCreate

	first, err := f.h.ListOpen(context.Background(), nil, uuid.Nil, cutoff, 1)
	if err != nil || len(first) != 1 || first[0].ID != ids[0] {
		t.Fatalf("wrong first page: %v, err: %v", first, err)
	}
	// the done row is not open and the last row is not old enough
	second, err := f.h.ListOpen(context.Background(), first[0].TMCreate, first[0].ID, cutoff, 10)
	if err != nil || len(second) != 1 || second[0].ID != ids[2] {
		t.Fatalf("wrong second page: %v, err: %v", second, err)
	}
}
