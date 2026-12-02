package dbhandler

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-route-manager/models/provider"
	"monorepo/bin-route-manager/pkg/cachehandler"
)

func timePtr(t time.Time) *time.Time {
	return &t
}

func Test_ProviderCreate(t *testing.T) {

	tests := []struct {
		name     string
		provider *provider.Provider

		responseCurTime *time.Time

		expectRes *provider.Provider
	}{
		{
			"empty item",
			&provider.Provider{
				ID: uuid.FromStringOrNil("55b05798-42d8-11ed-bf01-63eb9485e19d"),
			},

			timePtr(time.Date(2020, 4, 18, 3, 22, 17, 995000000, time.UTC)),

			&provider.Provider{
				ID:          uuid.FromStringOrNil("55b05798-42d8-11ed-bf01-63eb9485e19d"),
				TechHeaders: map[string]string{},
				Metadata:    map[string]interface{}{},
				TMCreate:    timePtr(time.Date(2020, 4, 18, 3, 22, 17, 995000000, time.UTC)),
				TMUpdate:    nil,
				TMDelete:    nil,
			},
		},
		{
			"all item",
			&provider.Provider{
				ID:          uuid.FromStringOrNil("bc376722-42d8-11ed-a4aa-93b57648abc4"),
				Type:        provider.TypeSIP,
				Hostname:    "test.com",
				TechPrefix:  "0011",
				TechPostfix: "1122",
				TechHeaders: map[string]string{
					"CUSTOMER_CODE": "11223344",
				},
				Name:   "provider name",
				Detail: "provider detail",
			},

			timePtr(time.Date(2020, 4, 18, 3, 22, 17, 995000000, time.UTC)),

			&provider.Provider{
				ID:          uuid.FromStringOrNil("bc376722-42d8-11ed-a4aa-93b57648abc4"),
				Type:        provider.TypeSIP,
				Hostname:    "test.com",
				TechPrefix:  "0011",
				TechPostfix: "1122",
				TechHeaders: map[string]string{
					"CUSTOMER_CODE": "11223344",
				},
				Name:     "provider name",
				Detail:   "provider detail",
				Metadata: map[string]interface{}{},
				TMCreate: timePtr(time.Date(2020, 4, 18, 3, 22, 17, 995000000, time.UTC)),
				TMUpdate: nil,
				TMDelete: nil,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockCache := cachehandler.NewMockCacheHandler(mc)
			mockUtil := utilhandler.NewMockUtilHandler(mc)
			h := handler{
				utilHandler: mockUtil,
				db:          dbTest,
				cache:       mockCache,
			}
			ctx := context.Background()

			mockUtil.EXPECT().TimeNow().Return(tt.responseCurTime).AnyTimes()
			mockCache.EXPECT().ProviderSet(ctx, gomock.Any())
			if err := h.ProviderCreate(ctx, tt.provider); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			mockCache.EXPECT().ProviderGet(ctx, tt.provider.ID).Return(nil, fmt.Errorf(""))
			mockCache.EXPECT().ProviderSet(ctx, gomock.Any())
			res, err := h.ProviderGet(ctx, tt.provider.ID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if reflect.DeepEqual(tt.expectRes, res) == false {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_ProviderList(t *testing.T) {

	tests := []struct {
		name string

		token     string
		limit     uint64
		providers []provider.Provider

		responseCurTime *time.Time
	}{
		{
			"normal",

			"2018-12-30T04:22:17.995000Z",
			10,
			[]provider.Provider{
				{
					ID:   uuid.FromStringOrNil("626446ac-42dd-11ed-863f-1f7b39fa9d61"),
					Name: "test1",
				},
				{
					ID:   uuid.FromStringOrNil("634cdf70-42dd-11ed-bd60-ebdb62f04c25"),
					Name: "test2",
				},
			},

			timePtr(time.Date(2018, 4, 18, 3, 22, 17, 995000000, time.UTC)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockCache := cachehandler.NewMockCacheHandler(mc)
			mockUtil := utilhandler.NewMockUtilHandler(mc)
			h := handler{
				utilHandler: mockUtil,
				db:          dbTest,
				cache:       mockCache,
			}
			ctx := context.Background()

			mockUtil.EXPECT().TimeNow().Return(tt.responseCurTime).AnyTimes()
			for _, p := range tt.providers {
				mockCache.EXPECT().ProviderSet(ctx, gomock.Any())
				if err := h.ProviderCreate(ctx, &p); err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
			}

			filters := map[provider.Field]any{}
			res, err := h.ProviderList(ctx, tt.token, tt.limit, filters)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if len(res) < 1 {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", "bigger than 0", len(res))
			}
		})
	}
}

func Test_ProviderDelete(t *testing.T) {

	tests := []struct {
		name string

		provider *provider.Provider
	}{
		{
			"normal",

			&provider.Provider{
				ID:       uuid.FromStringOrNil("2396620a-432f-11ed-9c2e-37f76ce929df"),
				TMCreate: timePtr(time.Date(2020, 4, 18, 3, 22, 17, 995000000, time.UTC)),
				TMUpdate: timePtr(time.Date(2020, 4, 18, 3, 22, 17, 995000000, time.UTC)),
				TMDelete: nil,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockCache := cachehandler.NewMockCacheHandler(mc)

			h := NewHandler(dbTest, mockCache)

			ctx := context.Background()

			mockCache.EXPECT().ProviderSet(ctx, gomock.Any())
			if err := h.ProviderCreate(ctx, tt.provider); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			mockCache.EXPECT().ProviderSet(ctx, gomock.Any())
			if err := h.ProviderDelete(ctx, tt.provider.ID); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			mockCache.EXPECT().ProviderGet(ctx, tt.provider.ID).Return(nil, fmt.Errorf("error"))
			mockCache.EXPECT().ProviderSet(ctx, gomock.Any()).Return(nil)
			res, err := h.ProviderGet(ctx, tt.provider.ID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if res.TMDelete == nil {
				t.Errorf("Wrong match. expect: non-nil, got: nil")
			}
		})
	}
}

func Test_ProviderUpdate(t *testing.T) {

	tests := []struct {
		name string

		provider *provider.Provider

		updateFields map[provider.Field]any

		responseCurTime *time.Time
		expectRes       *provider.Provider
	}{
		{
			"normal",

			&provider.Provider{
				ID:     uuid.FromStringOrNil("e8776eb6-432f-11ed-acde-b7089222dfd9"),
				Name:   "test name",
				Detail: "test detail",

				TMCreate: timePtr(time.Date(2021, 4, 18, 3, 22, 17, 995000000, time.UTC)),
				TMUpdate: timePtr(time.Date(2021, 4, 18, 3, 22, 17, 995000000, time.UTC)),
				TMDelete: nil,
			},

			map[provider.Field]any{
				provider.FieldName:   "update name",
				provider.FieldDetail: "update detail",
			},

			timePtr(time.Date(2021, 4, 18, 3, 22, 17, 995000000, time.UTC)),

			&provider.Provider{
				ID:          uuid.FromStringOrNil("e8776eb6-432f-11ed-acde-b7089222dfd9"),
				Name:        "update name",
				Detail:      "update detail",
				TechHeaders: map[string]string{},
				Metadata:    map[string]interface{}{},

				TMCreate: timePtr(time.Date(2021, 4, 18, 3, 22, 17, 995000000, time.UTC)),
				TMUpdate: timePtr(time.Date(2021, 4, 18, 3, 22, 17, 995000000, time.UTC)),
				TMDelete: nil,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockCache := cachehandler.NewMockCacheHandler(mc)
			mockUtil := utilhandler.NewMockUtilHandler(mc)
			h := handler{
				utilHandler: mockUtil,
				db:          dbTest,
				cache:       mockCache,
			}
			ctx := context.Background()

			mockUtil.EXPECT().TimeNow().Return(tt.responseCurTime).AnyTimes()
			mockCache.EXPECT().ProviderSet(ctx, gomock.Any())
			if err := h.ProviderCreate(ctx, tt.provider); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			mockCache.EXPECT().ProviderSet(ctx, gomock.Any())
			if err := h.ProviderUpdate(ctx, tt.provider.ID, tt.updateFields); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			mockCache.EXPECT().ProviderGet(ctx, tt.provider.ID).Return(nil, fmt.Errorf(""))
			mockCache.EXPECT().ProviderSet(ctx, gomock.Any())
			res, err := h.ProviderGet(ctx, tt.provider.ID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if reflect.DeepEqual(tt.expectRes, res) == false {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_ProviderUpdate_EmptyFields(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockCache := cachehandler.NewMockCacheHandler(mc)
	h := NewHandler(dbTest, mockCache)

	ctx := context.Background()
	id := uuid.FromStringOrNil("e8776eb6-432f-11ed-acde-b7089222dfd9")

	// Empty fields should return nil without error
	err := h.ProviderUpdate(ctx, id, map[provider.Field]any{})
	if err != nil {
		t.Errorf("Expected nil error for empty fields, got: %v", err)
	}
}

func Test_ProviderDelete_NotFound(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockCache := cachehandler.NewMockCacheHandler(mc)
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	h := handler{
		utilHandler: mockUtil,
		db:          dbTest,
		cache:       mockCache,
	}

	ctx := context.Background()
	id := uuid.FromStringOrNil("ffffffff-ffff-ffff-ffff-ffffffffffff")

	mockUtil.EXPECT().TimeNow().Return(timePtr(time.Now()))
	err := h.ProviderDelete(ctx, id)
	if err != ErrNotFound {
		t.Errorf("Expected ErrNotFound, got: %v", err)
	}
}

func Test_ProviderGet_CacheHit(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockCache := cachehandler.NewMockCacheHandler(mc)
	h := NewHandler(dbTest, mockCache)

	ctx := context.Background()
	id := uuid.FromStringOrNil("12345678-1234-1234-1234-123456789abc")
	expected := &provider.Provider{
		ID:   id,
		Name: "test",
	}

	mockCache.EXPECT().ProviderGet(ctx, id).Return(expected, nil)

	res, err := h.ProviderGet(ctx, id)
	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}
	if res.ID != expected.ID {
		t.Errorf("Expected ID %v, got %v", expected.ID, res.ID)
	}
}

func Test_ProviderUpdateHealthStatus(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockCache := cachehandler.NewMockCacheHandler(mc)
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	h := handler{
		utilHandler: mockUtil,
		db:          dbTest,
		cache:       mockCache,
	}
	ctx := context.Background()

	id := uuid.FromStringOrNil("7c1e0000-0000-0000-0000-000000000001")
	delProvider := func() {
		if _, err := dbTest.Exec("DELETE FROM route_providers WHERE id = ?", id.Bytes()); err != nil {
			t.Errorf("could not clean up the row. err: %v", err)
		}
	}
	delProvider()
	t.Cleanup(delProvider)
	createdAt := timePtr(time.Date(2022, 1, 2, 3, 4, 5, 0, time.UTC))
	checkedAt := timePtr(time.Date(2022, 2, 3, 4, 5, 6, 0, time.UTC))

	mockUtil.EXPECT().TimeNow().Return(createdAt).AnyTimes()
	mockCache.EXPECT().ProviderSet(ctx, gomock.Any()).AnyTimes()
	if err := h.ProviderCreate(ctx, &provider.Provider{ID: id, HealthStatus: "unknown"}); err != nil {
		t.Fatalf("could not seed. err: %v", err)
	}

	if err := h.ProviderUpdateHealthStatus(ctx, id, "healthy", "200", checkedAt); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	mockCache.EXPECT().ProviderGet(ctx, id).Return(nil, fmt.Errorf(""))
	res, err := h.ProviderGet(ctx, id)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.HealthStatus != "healthy" {
		t.Errorf("Wrong match. expect health_status: healthy, got: %v", res.HealthStatus)
	}
	if res.HealthCheckedAt == nil || !res.HealthCheckedAt.Equal(*checkedAt) {
		t.Errorf("Wrong match. expect health_checked_at: %v, got: %v", checkedAt, res.HealthCheckedAt)
	}
}
