package dbhandler

import (
	"context"
	"errors"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-campaign-manager/models/campaign"
	"monorepo/bin-campaign-manager/pkg/cachehandler"
)

// The conditional status writes run on the real sqlite database: only the caller that changed the row wins.
func Test_campaignConditionalUpdates(t *testing.T) {
	resetTestDB(t)

	mc := gomock.NewController(t)
	cache := cachehandler.NewMockCacheHandler(mc)
	cache.EXPECT().CampaignGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("cache miss")).AnyTimes()
	cache.EXPECT().CampaignSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	h := &handler{util: utilhandler.NewUtilHandler(), db: dbTest, cache: cache}
	ctx := context.Background()

	id := uuid.FromStringOrNil("e2000000-0000-4000-8000-000000000001")
	if err := h.CampaignCreate(ctx, &campaign.Campaign{
		Identity: commonidentity.Identity{ID: id},
		Status:   campaign.StatusRun,
		Execute:  campaign.ExecuteRun,
	}); err != nil {
		t.Fatalf("could not create: %v", err)
	}

	stopFrom := []campaign.Status{campaign.StatusRun, campaign.StatusStopping}
	check := func(name string, changed bool, err error, expect bool, status campaign.Status, execute campaign.Execute) {
		t.Helper()
		if err != nil || changed != expect {
			t.Errorf("%s: wrong change. expect: %v, got: %v, err: %v", name, expect, changed, err)
		}
		c, errGet := h.CampaignGet(ctx, id)
		if errGet != nil {
			t.Fatalf("could not get: %v", errGet)
		}
		if c.Status != status || c.Execute != execute {
			t.Errorf("%s: wrong campaign. expect: %s/%s, got: %s/%s", name, status, execute, c.Status, c.Execute)
		}
	}

	changed, err := h.CampaignUpdateStatusStop(ctx, id, stopFrom)
	check("stop while the execution runs", changed, err, false, campaign.StatusRun, campaign.ExecuteRun)

	changed, err = h.CampaignUpdateExecuteStopIfStopping(ctx, id)
	check("execute stop of a running campaign", changed, err, false, campaign.StatusRun, campaign.ExecuteRun)

	changed, err = h.CampaignUpdateStatusStopping(ctx, id)
	check("stopping", changed, err, true, campaign.StatusStopping, campaign.ExecuteRun)

	changed, err = h.CampaignUpdateStatusStopping(ctx, id)
	check("stopping again", changed, err, false, campaign.StatusStopping, campaign.ExecuteRun)

	changed, err = h.CampaignUpdateExecuteStopIfStopping(ctx, id)
	check("execute stop", changed, err, true, campaign.StatusStopping, campaign.ExecuteStop)

	changed, err = h.CampaignUpdateStatusStop(ctx, id, []campaign.Status{campaign.StatusRun})
	check("stop from another status", changed, err, false, campaign.StatusStopping, campaign.ExecuteStop)

	changed, err = h.CampaignUpdateStatusStop(ctx, id, stopFrom)
	check("stop", changed, err, true, campaign.StatusStop, campaign.ExecuteStop)

	changed, err = h.CampaignUpdateStatusStop(ctx, id, stopFrom)
	check("stop again", changed, err, false, campaign.StatusStop, campaign.ExecuteStop)

	changed, err = h.CampaignUpdateStatusStopping(ctx, id)
	check("stopping a stopped campaign", changed, err, false, campaign.StatusStop, campaign.ExecuteStop)
}
