package campaignhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	omoutdialtarget "monorepo/bin-outdial-manager/models/outdialtarget"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-campaign-manager/models/campaign"
	"monorepo/bin-campaign-manager/models/campaigncall"
)

// contact gives the campaign one contact and answers the dial of it with callErr. A contact that was taken
// for dialing has used its only attempt.
func (e *chainEnv) contact(campaignID uuid.UUID, callErr error) {
	e.t.Helper()

	outdialID := e.get(campaignID).OutdialID
	target := omoutdialtarget.OutdialTarget{
		ID:           uuid.Must(uuid.NewV4()),
		OutdialID:    outdialID,
		Destination0: &commonaddress.Address{Type: commonaddress.TypeSIP, Target: "contact@test.invalid"},
	}
	e.mu.Lock()
	e.targets[outdialID] = []omoutdialtarget.OutdialTarget{target}
	e.mu.Unlock()

	e.req.EXPECT().OutdialV1OutdialtargetUpdateStatusProgressing(gomock.Any(), target.ID, 0).DoAndReturn(
		func(context.Context, uuid.UUID, int) (*omoutdialtarget.OutdialTarget, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			delete(e.targets, outdialID)
			return &target, nil
		}).AnyTimes()
	e.req.EXPECT().OutdialV1OutdialtargetUpdateStatus(gomock.Any(), target.ID, gomock.Any()).Return(&target, nil).AnyTimes()
	e.req.EXPECT().CallV1CallCreateWithID(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&cmcall.Call{}, callErr).AnyTimes()
}

// hungupCalls answers every call lookup with a call that was hung up normally.
func (e *chainEnv) hungupCalls() {
	e.req.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).Return(&cmcall.Call{
		Status:       cmcall.StatusHangup,
		HangupReason: cmcall.HangupReasonNormal,
	}, nil).AnyTimes()
}

// reconcile runs one pass that regards every open row and stopping campaign as old enough.
func (e *chainEnv) reconcile() campaigncall.ReconcileResult {
	e.t.Helper()

	minAge := reconcileMinAge
	reconcileMinAge = -time.Minute
	defer func() { reconcileMinAge = minAge }()

	res, err := e.h.ReconcileCampaigncalls(e.ctx)
	if err != nil {
		e.t.Errorf("could not reconcile. err: %v", err)
	}
	return res
}

// lostCall adds a dialing campaigncall whose end was never handled.
func (e *chainEnv) lostCall(campaignID uuid.UUID) {
	e.t.Helper()

	cc := &campaigncall.Campaigncall{
		Identity:      commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: e.customerID},
		CampaignID:    campaignID,
		Status:        campaigncall.StatusDialing,
		ReferenceType: campaigncall.ReferenceTypeCall,
		ReferenceID:   uuid.Must(uuid.NewV4()),
	}
	if err := e.db.CampaigncallCreate(e.ctx, cc); err != nil {
		e.t.Fatalf("could not create the campaigncall. err: %v", err)
	}
	e.req.EXPECT().OutdialV1OutdialtargetUpdateStatus(gomock.Any(), cc.OutdialTargetID, gomock.Any()).Return(&omoutdialtarget.OutdialTarget{}, nil).AnyTimes()
}

// A campaign whose last contact is refused ended normally, so it starts the next campaign once.
func Test_scenario_refusedLastContactStartsNext(t *testing.T) {
	e := newChainEnv(t)
	next := e.campaign(nil)
	first := e.running(next, nil)
	e.contact(first, cerrors.PermissionDenied(commonoutline.ServiceNameCallManager, cmcall.ReasonDestinationNotWhitelisted, "refused"))

	e.h.Execute(e.ctx, first)
	e.assertState(first, campaign.StatusRun, campaign.ExecuteRun)
	e.assertStarted(first, 1)
	e.assertStarted(next, 0)

	e.h.Execute(e.ctx, first)
	e.assertState(first, campaign.StatusStop, campaign.ExecuteStop)
	e.assertState(next, campaign.StatusRun, campaign.ExecuteRun)
	e.assertStarted(next, 1)
	e.assertEvent(campaign.EventTypeCampaignStatusStop, first, 1)
}

// An error that concerns the account stops the campaign. Neither that stop nor the pass that finishes it
// starts the next campaign.
func Test_scenario_accountStopDoesNotStartNext(t *testing.T) {
	e := newChainEnv(t)
	next := e.campaign(nil)
	first := e.running(next, nil)
	e.lostCall(first)
	e.contact(first, errors.New("not enough balance"))
	e.hungupCalls()

	e.h.Execute(e.ctx, first)
	e.assertState(first, campaign.StatusStopping, campaign.ExecuteStop)

	e.reconcile()

	e.assertState(first, campaign.StatusStop, campaign.ExecuteStop)
	e.assertStarted(next, 0)
	e.assertState(next, campaign.StatusStop, campaign.ExecuteStop)
}

// The pass that stops a campaign the customer stopped does not start the next campaign, whether its
// execution loop already ended or was lost.
func Test_scenario_reconcileStopDoesNotStartNext(t *testing.T) {
	for _, execute := range []campaign.Execute{campaign.ExecuteStop, campaign.ExecuteRun} {
		t.Run(string(execute), func(t *testing.T) {
			e := newChainEnv(t)
			next := e.campaign(nil)
			first := e.running(next, nil)
			e.lostCall(first)
			e.hungupCalls()

			e.userSetStatus(first, campaign.StatusStop)
			e.assertState(first, campaign.StatusStopping, campaign.ExecuteRun)
			if errUpdate := e.db.CampaignUpdateExecute(e.ctx, first, execute); errUpdate != nil {
				t.Fatalf("could not update. err: %v", errUpdate)
			}

			res := e.reconcile()

			if res.Finished != 1 || res.Stopped != 1 {
				t.Errorf("wrong result. got: %+v", res)
			}
			e.assertState(first, campaign.StatusStop, campaign.ExecuteStop)
			e.assertEvent(campaign.EventTypeCampaignStatusStop, first, 1)
			e.assertStarted(next, 0)
		})
	}
}

// The pass, a call event and a second execution that overlap the normal end start the next campaign once.
func Test_scenario_overlapAtEndStartsNextOnce(t *testing.T) {
	e := newChainEnv(t)
	next := e.campaign(nil)
	first := e.running(next, nil)
	e.lostCall(first)
	e.hungupCalls()

	// the execution waits for the call whose end was lost
	e.h.Execute(e.ctx, first)
	e.assertState(first, campaign.StatusRun, campaign.ExecuteRun)

	// the pass finishes the call and leaves the running campaign to its execution
	if res := e.reconcile(); res.Finished != 1 || res.Stopped != 0 {
		t.Errorf("wrong result. got: %+v", res)
	}
	e.assertState(first, campaign.StatusRun, campaign.ExecuteRun)
	e.assertStarted(next, 0)

	e.onDB["end"] = func() {
		e.reconcile()
		if err := e.h.EventHandleReferenceCallHungup(e.ctx, first); err != nil {
			t.Errorf("could not handle the event. err: %v", err)
		}
		e.h.Execute(e.ctx, first)
	}
	e.h.Execute(e.ctx, first)

	e.assertState(first, campaign.StatusStop, campaign.ExecuteStop)
	e.assertState(next, campaign.StatusRun, campaign.ExecuteRun)
	e.assertStarted(next, 1)
	e.assertEvent(campaign.EventTypeCampaignStatusStop, first, 1)
	e.assertEvent(campaign.EventTypeCampaignStatusRun, next, 1)
}

// A call event that stops a stopping campaign while the pass is about to stop it publishes the stop once and
// starts nothing.
func Test_scenario_eventOverlapsReconcileStop(t *testing.T) {
	e := newChainEnv(t)
	next := e.campaign(nil)
	first := e.campaign(func(c *campaign.Campaign) {
		c.Status = campaign.StatusStopping
		c.NextCampaignID = next
	})
	e.onDB["stop"] = func() {
		if err := e.h.EventHandleReferenceCallHungup(e.ctx, first); err != nil {
			t.Errorf("could not handle the event. err: %v", err)
		}
	}

	res := e.reconcile()

	e.assertState(first, campaign.StatusStop, campaign.ExecuteStop)
	e.assertEvent(campaign.EventTypeCampaignStatusStop, first, 1)
	e.assertStarted(next, 0)
	if res.Failed != 0 {
		t.Errorf("wrong result. got: %+v", res)
	}
}
