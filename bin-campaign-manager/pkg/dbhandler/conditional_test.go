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
	"monorepo/bin-campaign-manager/models/campaigncall"
	"monorepo/bin-campaign-manager/pkg/cachehandler"
)

func Test_CampaigncallConditionalUpdates(t *testing.T) {
	finish := func(result campaigncall.Result) func(h *handler, id uuid.UUID) (bool, error) {
		return func(h *handler, id uuid.UUID) (bool, error) {
			return h.CampaigncallUpdateStatusDone(context.Background(), id, result)
		}
	}
	correct := func(h *handler, id uuid.UUID) (bool, error) {
		return h.CampaigncallUpdateResultSuccess(context.Background(), id, true)
	}

	tests := []struct {
		name   string
		status campaigncall.Status
		result campaigncall.Result
		update func(h *handler, id uuid.UUID) (bool, error)

		expectChanged bool
		expectStatus  campaigncall.Status
		expectResult  campaigncall.Result
	}{
		{"done finishes a progressing campaigncall", campaigncall.StatusProgressing, campaigncall.ResultSuccess, finish(campaigncall.ResultSuccess), true, campaigncall.StatusDone, campaigncall.ResultSuccess},
		{"done finishes a dialing campaigncall", campaigncall.StatusDialing, campaigncall.ResultFail, finish(campaigncall.ResultFail), true, campaigncall.StatusDone, campaigncall.ResultFail},
		{"done needs the claimed result", campaigncall.StatusProgressing, "", finish(campaigncall.ResultFail), false, campaigncall.StatusProgressing, ""},
		{"done keeps the result of a done campaigncall", campaigncall.StatusDone, campaigncall.ResultSuccess, finish(campaigncall.ResultFail), false, campaigncall.StatusDone, campaigncall.ResultSuccess},
		{"correction turns a failure into success", campaigncall.StatusDone, campaigncall.ResultFail, correct, true, campaigncall.StatusDone, campaigncall.ResultSuccess},
		{"correction keeps a success", campaigncall.StatusDone, campaigncall.ResultSuccess, correct, false, campaigncall.StatusDone, campaigncall.ResultSuccess},
		{"correction keeps an open campaigncall", campaigncall.StatusProgressing, "", correct, false, campaigncall.StatusProgressing, ""},
		{"correction keeps an open campaigncall with a failed result", campaigncall.StatusProgressing, campaigncall.ResultFail, correct, false, campaigncall.StatusProgressing, campaigncall.ResultFail},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetTestDB(t)
			mc := gomock.NewController(t)

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockCache := cachehandler.NewMockCacheHandler(mc)
			h := &handler{util: mockUtil, db: dbTest, cache: mockCache}

			ctx := context.Background()
			now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

			id := uuid.FromStringOrNil("6c000001-0000-4000-8000-000000000001")
			var cached *campaigncall.Campaigncall
			mockCache.EXPECT().CampaigncallSet(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, c *campaigncall.Campaigncall) error {
				cached = c
				return nil
			}).AnyTimes()
			mockCache.EXPECT().CampaigncallGet(ctx, id).Return(nil, ErrNotFound).AnyTimes()

			if err := h.CampaigncallCreate(ctx, &campaigncall.Campaigncall{
				Identity: commonidentity.Identity{ID: id},
				Status:   tt.status,
				Result:   tt.result,
			}); err != nil {
				t.Fatalf("Could not create. err: %v", err)
			}
			cached = nil

			changed, err := tt.update(h, id)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if changed != tt.expectChanged {
				t.Errorf("Wrong match. expect changed: %v, got: %v", tt.expectChanged, changed)
			}
			if tt.expectChanged && (cached == nil || cached.Status != tt.expectStatus || cached.Result != tt.expectResult) {
				t.Errorf("Wrong match. the cache must hold the new state. got: %v", cached)
			}

			res, err := h.CampaigncallGet(ctx, id)
			if err != nil {
				t.Fatalf("Could not get. err: %v", err)
			}
			if res.Status != tt.expectStatus || res.Result != tt.expectResult {
				t.Errorf("Wrong match. expect: %s/%s, got: %s/%s", tt.expectStatus, tt.expectResult, res.Status, res.Result)
			}

			// the same update never changes the row twice.
			if again, errAgain := tt.update(h, id); errAgain != nil || again {
				t.Errorf("Wrong match. expect: false, nil, got: %v, %v", again, errAgain)
			}
		})
	}
}

func Test_CampaignUpdateStatusStopping(t *testing.T) {
	tests := []struct {
		name   string
		status campaign.Status

		expectChanged bool
		expectStatus  campaign.Status
	}{
		{"running campaign", campaign.StatusRun, true, campaign.StatusStopping},
		{"stopped campaign stays stopped", campaign.StatusStop, false, campaign.StatusStop},
		{"stopping campaign", campaign.StatusStopping, false, campaign.StatusStopping},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetTestDB(t)
			mc := gomock.NewController(t)

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockCache := cachehandler.NewMockCacheHandler(mc)
			h := &handler{util: mockUtil, db: dbTest, cache: mockCache}

			ctx := context.Background()
			now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

			id := uuid.FromStringOrNil("6c000002-0000-4000-8000-000000000001")
			var cached *campaign.Campaign
			mockCache.EXPECT().CampaignSet(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, c *campaign.Campaign) error {
				cached = c
				return nil
			}).AnyTimes()

			if err := h.CampaignCreate(ctx, &campaign.Campaign{
				Identity: commonidentity.Identity{ID: id},
				Status:   tt.status,
			}); err != nil {
				t.Fatalf("Could not create. err: %v", err)
			}
			cached = nil

			changed, err := h.CampaignUpdateStatusStopping(ctx, id)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if changed != tt.expectChanged {
				t.Errorf("Wrong match. expect changed: %v, got: %v", tt.expectChanged, changed)
			}
			// the cache is refreshed whether or not the row changed.
			if cached == nil || cached.Status != tt.expectStatus {
				t.Errorf("Wrong match. expect cached status: %s, got: %v", tt.expectStatus, cached)
			}
		})
	}
}
