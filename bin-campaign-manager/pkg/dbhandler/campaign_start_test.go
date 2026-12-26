package dbhandler

import (
	"context"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-campaign-manager/models/campaign"
	"monorepo/bin-campaign-manager/pkg/cachehandler"
)

// Each conditional write changes the row only when its condition holds.
func Test_Campaign_conditionalWrites(t *testing.T) {
	outdialID := uuid.FromStringOrNil("7b000000-0000-4000-8000-000000000001")
	otherOutdialID := uuid.FromStringOrNil("7b000000-0000-4000-8000-000000000002")

	end := func(h *handler, id uuid.UUID) (bool, error) {
		return h.CampaignUpdateEnd(context.Background(), id, outdialID)
	}
	start := func(h *handler, id uuid.UUID) (bool, error) {
		return h.CampaignUpdateStart(context.Background(), id, []campaign.Status{campaign.StatusStop, campaign.StatusStopping})
	}
	startStopped := func(h *handler, id uuid.UUID) (bool, error) {
		return h.CampaignUpdateStart(context.Background(), id, []campaign.Status{campaign.StatusStop})
	}
	resume := func(h *handler, id uuid.UUID) (bool, error) {
		return h.CampaignUpdateResume(context.Background(), id)
	}
	release := func(h *handler, id uuid.UUID) (bool, error) {
		return h.CampaignUpdateExecuteStopIfNotRun(context.Background(), id)
	}
	stop := func(h *handler, id uuid.UUID) (bool, error) {
		return h.CampaignUpdateStatusStop(context.Background(), id, []campaign.Status{campaign.StatusRun, campaign.StatusStopping})
	}
	remove := func(h *handler, id uuid.UUID) (bool, error) {
		return h.CampaignDelete(context.Background(), id)
	}

	type state struct {
		status  campaign.Status
		execute campaign.Execute
		deleted bool
	}
	run := state{status: campaign.StatusRun, execute: campaign.ExecuteRun}
	stopping := state{status: campaign.StatusStopping, execute: campaign.ExecuteRun}
	stopped := state{status: campaign.StatusStop, execute: campaign.ExecuteStop}
	deleted := state{status: campaign.StatusStop, execute: campaign.ExecuteStop, deleted: true}

	tests := []struct {
		name      string
		state     state
		endHandle campaign.EndHandle
		outdialID uuid.UUID
		update    func(h *handler, id uuid.UUID) (bool, error)

		expectChanged bool
		expect        state
	}{
		{"end of a running campaign", run, campaign.EndHandleStop, outdialID, end, true, stopped},
		{"end of a stopping campaign", stopping, campaign.EndHandleStop, outdialID, end, false, stopping},
		{"end without an execution", state{status: campaign.StatusRun, execute: campaign.ExecuteStop}, campaign.EndHandleStop, outdialID, end, false, state{status: campaign.StatusRun, execute: campaign.ExecuteStop}},
		{"end with the continue end handle", run, campaign.EndHandleContinue, outdialID, end, false, run},
		{"end with another outdial", run, campaign.EndHandleStop, otherOutdialID, end, false, run},

		{"start of a stopped campaign", stopped, campaign.EndHandleStop, outdialID, start, true, run},
		{"start of a stopped campaign without execute", state{status: campaign.StatusStop}, campaign.EndHandleStop, outdialID, start, true, run},
		{"start of a stopping campaign without execution", state{status: campaign.StatusStopping, execute: campaign.ExecuteStop}, campaign.EndHandleStop, outdialID, start, true, run},
		{"start of a stopping campaign with an execution", stopping, campaign.EndHandleStop, outdialID, start, false, stopping},
		{"start of a stopped campaign with an execution", state{status: campaign.StatusStop, execute: campaign.ExecuteRun}, campaign.EndHandleStop, outdialID, start, false, state{status: campaign.StatusStop, execute: campaign.ExecuteRun}},
		{"start of a deleted campaign", deleted, campaign.EndHandleStop, outdialID, start, false, deleted},
		{"start of a campaign outside the from statuses", state{status: campaign.StatusStopping, execute: campaign.ExecuteStop}, campaign.EndHandleStop, outdialID, startStopped, false, state{status: campaign.StatusStopping, execute: campaign.ExecuteStop}},

		{"resume of a stopping campaign", stopping, campaign.EndHandleStop, outdialID, resume, true, run},
		{"resume of a running campaign", run, campaign.EndHandleStop, outdialID, resume, false, run},
		{"resume of a deleted campaign", state{status: campaign.StatusStop, execute: campaign.ExecuteRun, deleted: true}, campaign.EndHandleStop, outdialID, resume, false, state{status: campaign.StatusStop, execute: campaign.ExecuteRun, deleted: true}},
		{"resume without an execution", stopped, campaign.EndHandleStop, outdialID, resume, false, stopped},

		{"release of a stopping campaign", stopping, campaign.EndHandleStop, outdialID, release, true, state{status: campaign.StatusStopping, execute: campaign.ExecuteStop}},
		{"release of a running campaign", run, campaign.EndHandleStop, outdialID, release, false, run},

		{"stop of a campaign without execution", state{status: campaign.StatusStopping, execute: campaign.ExecuteStop}, campaign.EndHandleStop, outdialID, stop, true, stopped},
		{"stop of a campaign with an execution", stopping, campaign.EndHandleStop, outdialID, stop, false, stopping},
		{"stop of a stopped campaign", stopped, campaign.EndHandleStop, outdialID, stop, false, stopped},

		{"delete of a stopped campaign", stopped, campaign.EndHandleStop, outdialID, remove, true, deleted},
		{"delete of a running campaign", run, campaign.EndHandleStop, outdialID, remove, false, run},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetTestDB(t)
			mc := gomock.NewController(t)

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockCache := cachehandler.NewMockCacheHandler(mc)
			h := &handler{util: mockUtil, db: dbTest, cache: mockCache}

			ctx := context.Background()
			id := uuid.Must(uuid.NewV4())
			now := time.Now()

			mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()
			mockCache.EXPECT().CampaignSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

			if err := h.CampaignCreate(ctx, &campaign.Campaign{
				Identity:  commonidentity.Identity{ID: id},
				Status:    tt.state.status,
				Execute:   tt.state.execute,
				EndHandle: tt.endHandle,
				OutdialID: tt.outdialID,
			}); err != nil {
				t.Fatalf("could not create. err: %v", err)
			}
			if tt.state.deleted {
				if ok, err := h.CampaignDelete(ctx, id); err != nil || !ok {
					t.Fatalf("could not delete. ok: %v, err: %v", ok, err)
				}
			}

			changed, err := tt.update(h, id)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if changed != tt.expectChanged {
				t.Errorf("Wrong match. expect changed: %v, got: %v", tt.expectChanged, changed)
			}

			res, err := h.CampaignGetFromDB(ctx, id)
			if err != nil {
				t.Fatalf("could not get. err: %v", err)
			}
			got := state{status: res.Status, execute: res.Execute, deleted: res.TMDelete != nil}
			if got != tt.expect {
				t.Errorf("Wrong match. expect: %+v, got: %+v", tt.expect, got)
			}
		})
	}
}
