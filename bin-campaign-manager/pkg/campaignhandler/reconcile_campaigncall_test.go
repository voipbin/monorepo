package campaignhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-campaign-manager/models/campaign"
	"monorepo/bin-campaign-manager/models/campaigncall"
)

var stoppingFilters = map[campaign.Field]any{
	campaign.FieldStatus:  campaign.StatusStopping,
	campaign.FieldDeleted: false,
}

func Test_ReconcileCampaigncalls_rows(t *testing.T) {
	now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	cutoff := now.Add(-10 * time.Minute)

	defer func(page uint64, limit int) { reconcilePageSize, reconcileLimit = page, limit }(reconcilePageSize, reconcileLimit)
	reconcilePageSize, reconcileLimit = 2, 3

	row := func(i int) *campaigncall.Campaigncall {
		tm := now.Add(time.Duration(i-100) * time.Minute)
		return &campaigncall.Campaigncall{Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4())}, TMCreate: &tm}
	}
	a, b, c, d := row(1), row(2), row(3), row(4)

	mc := gomock.NewController(t)
	h, m := newExecuteTestHandler(mc)
	ctx := context.Background()

	m.util.EXPECT().TimeNow().Return(&now).AnyTimes()
	m.db.EXPECT().CampaignList(gomock.Any(), "", uint64(2), stoppingFilters).Return(nil, nil).AnyTimes()
	m.campaigncall.EXPECT().Reconcile(gomock.Any(), a, cutoff).Return(true, nil)
	m.campaigncall.EXPECT().Reconcile(gomock.Any(), b, cutoff).Return(false, errors.New("lookup failed"))
	m.campaigncall.EXPECT().Reconcile(gomock.Any(), c, cutoff).Return(false, nil)
	m.campaigncall.EXPECT().Reconcile(gomock.Any(), d, cutoff).Return(false, nil)

	// the first pass stops at its row limit, in the middle of the second page
	gomock.InOrder(
		m.campaigncall.EXPECT().ListOpen(gomock.Any(), nil, uuid.Nil, cutoff, uint64(2)).Return([]*campaigncall.Campaigncall{a, b}, nil),
		m.campaigncall.EXPECT().ListOpen(gomock.Any(), b.TMCreate, b.ID, cutoff, uint64(2)).Return([]*campaigncall.Campaigncall{c, d}, nil),
		// the second pass continues after the last row it looked at and reaches the end
		m.campaigncall.EXPECT().ListOpen(gomock.Any(), c.TMCreate, c.ID, cutoff, uint64(2)).Return([]*campaigncall.Campaigncall{d}, nil),
		// the third pass starts over
		m.campaigncall.EXPECT().ListOpen(gomock.Any(), nil, uuid.Nil, cutoff, uint64(2)).Return(nil, nil),
	)

	res, err := h.ReconcileCampaigncalls(ctx)
	if err != nil {
		t.Fatalf("could not reconcile: %v", err)
	}
	if expect := (campaigncall.ReconcileResult{Checked: 3, Finished: 1, Skipped: 1, Failed: 1, Partial: true}); res != expect {
		t.Errorf("wrong result. expect: %+v, got: %+v", expect, res)
	}

	res, err = h.ReconcileCampaigncalls(ctx)
	if expect := (campaigncall.ReconcileResult{Checked: 1, Skipped: 1}); err != nil || res != expect {
		t.Errorf("wrong result. expect: %+v, got: %+v, err: %v", expect, res, err)
	}

	if _, err = h.ReconcileCampaigncalls(ctx); err != nil {
		t.Errorf("could not reconcile: %v", err)
	}
}

func Test_ReconcileCampaigncalls_listError(t *testing.T) {
	now := time.Now()
	errList := errors.New("db error")

	mc := gomock.NewController(t)
	h, m := newExecuteTestHandler(mc)

	m.util.EXPECT().TimeNow().Return(&now)
	m.campaigncall.EXPECT().ListOpen(gomock.Any(), nil, uuid.Nil, gomock.Any(), gomock.Any()).Return(nil, errList)
	// the stopping campaigns are looked at anyway
	m.db.EXPECT().CampaignList(gomock.Any(), "", gomock.Any(), stoppingFilters).Return(nil, nil)

	if _, err := h.ReconcileCampaigncalls(context.Background()); !errors.Is(err, errList) {
		t.Errorf("wrong error: %v", err)
	}
}

func Test_ReconcileCampaigncalls_stoppingCampaigns(t *testing.T) {
	now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	old, recent := now.Add(-time.Hour), now.Add(-time.Minute)
	id := uuid.FromStringOrNil("e1000000-0000-4000-8000-000000000001")

	stopping := func(execute campaign.Execute, tmUpdate *time.Time) *campaign.Campaign {
		return &campaign.Campaign{
			Identity: commonidentity.Identity{ID: id},
			Status:   campaign.StatusStopping,
			Execute:  execute,
			TMUpdate: tmUpdate,
		}
	}
	expectStop := func(m *executeMocks, c *campaign.Campaign, changed bool) {
		stopped := *c
		stopped.Status = campaign.StatusStop
		m.db.EXPECT().CampaignGetFromDB(gomock.Any(), id).Return(c, nil)
		m.db.EXPECT().CampaignUpdateStatusStop(gomock.Any(), id, []campaign.Status{campaign.StatusStopping}).Return(changed, nil)
		if changed {
			m.db.EXPECT().CampaignGetFromDB(gomock.Any(), id).Return(&stopped, nil)
			m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), campaign.EventTypeCampaignStatusStop, &stopped)
			return
		}
		// a run request came first: no webhook
		running := *c
		running.Status = campaign.StatusRun
		m.db.EXPECT().CampaignGetFromDB(gomock.Any(), id).Return(&running, nil)
	}

	tests := []struct {
		name     string
		campaign *campaign.Campaign
		ongoing  []*campaigncall.Campaigncall
		ongoErr  error
		setup    func(m *executeMocks, c *campaign.Campaign)

		expect campaigncall.ReconcileResult
	}{
		{
			name:     "nothing ongoing and the execution stopped",
			campaign: stopping(campaign.ExecuteStop, &recent),
			setup:    func(m *executeMocks, c *campaign.Campaign) { expectStop(m, c, true) },
			expect:   campaigncall.ReconcileResult{Stopped: 1},
		},
		{
			name:     "a run request wins",
			campaign: stopping(campaign.ExecuteStop, &recent),
			setup:    func(m *executeMocks, c *campaign.Campaign) { expectStop(m, c, false) },
		},
		{
			name:     "a campaigncall is ongoing",
			campaign: stopping(campaign.ExecuteStop, &old),
			ongoing:  []*campaigncall.Campaigncall{{}},
		},
		{
			name:     "unknown ongoing campaigncalls",
			campaign: stopping(campaign.ExecuteStop, &old),
			ongoErr:  errors.New("db error"),
			expect:   campaigncall.ReconcileResult{Failed: 1},
		},
		{
			name:     "the execution may still be about to stop",
			campaign: stopping(campaign.ExecuteRun, &recent),
		},
		{
			name:     "the execution was lost",
			campaign: stopping(campaign.ExecuteRun, &old),
			setup: func(m *executeMocks, c *campaign.Campaign) {
				m.db.EXPECT().CampaignUpdateExecuteStopIfNotRun(gomock.Any(), id).Return(true, nil)
				expectStop(m, c, true)
			},
			expect: campaigncall.ReconcileResult{Stopped: 1},
		},
		{
			name:     "the execution was lost and a run request wins",
			campaign: stopping(campaign.ExecuteRun, &old),
			setup: func(m *executeMocks, _ *campaign.Campaign) {
				m.db.EXPECT().CampaignUpdateExecuteStopIfNotRun(gomock.Any(), id).Return(false, nil)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			h, m := newExecuteTestHandler(mc)

			m.util.EXPECT().TimeNow().Return(&now)
			m.util.EXPECT().TimeGetCurTime().Return("cur")
			m.campaigncall.EXPECT().ListOpen(gomock.Any(), nil, uuid.Nil, gomock.Any(), gomock.Any()).Return(nil, nil)
			m.db.EXPECT().CampaignList(gomock.Any(), "", gomock.Any(), stoppingFilters).Return([]*campaign.Campaign{tt.campaign}, nil)
			m.campaigncall.EXPECT().ListOngoingByCampaignID(gomock.Any(), id, "cur", uint64(1)).Return(tt.ongoing, tt.ongoErr)
			if tt.setup != nil {
				tt.setup(m, tt.campaign)
			}

			res, err := h.ReconcileCampaigncalls(context.Background())
			if err != nil || res != tt.expect {
				t.Errorf("wrong result. expect: %+v, got: %+v, err: %v", tt.expect, res, err)
			}
		})
	}
}

// The time budget can run out on the last row of a full page. The pass reports partial then, and does not
// fail on reading the next page.
func Test_ReconcileCampaigncalls_rows_budgetAtPageEnd(t *testing.T) {
	now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	cutoff := now.Add(-10 * time.Minute)

	defer func(page uint64, timeout time.Duration) {
		reconcilePageSize, reconcileRowsTimeout = page, timeout
	}(reconcilePageSize, reconcileRowsTimeout)
	reconcilePageSize, reconcileRowsTimeout = 1, 10*time.Millisecond

	tm := now.Add(-time.Hour)
	cc := &campaigncall.Campaigncall{Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4())}, TMCreate: &tm}

	mc := gomock.NewController(t)
	h, m := newExecuteTestHandler(mc)

	m.util.EXPECT().TimeNow().Return(&now).AnyTimes()
	m.db.EXPECT().CampaignList(gomock.Any(), "", uint64(1), stoppingFilters).Return(nil, nil)
	m.campaigncall.EXPECT().ListOpen(gomock.Any(), nil, uuid.Nil, cutoff, uint64(1)).Return([]*campaigncall.Campaigncall{cc}, nil)
	m.campaigncall.EXPECT().Reconcile(gomock.Any(), cc, cutoff).DoAndReturn(
		func(ctx context.Context, _ *campaigncall.Campaigncall, _ time.Time) (bool, error) {
			<-ctx.Done()
			return true, nil
		})

	res, err := h.ReconcileCampaigncalls(context.Background())
	if expect := (campaigncall.ReconcileResult{Checked: 1, Finished: 1, Partial: true}); err != nil || res != expect {
		t.Errorf("wrong result. expect: %+v, got: %+v, err: %v", expect, res, err)
	}
}
