package outboundconfighandler

import (
	"context"
	"reflect"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	outboundconfig "monorepo/bin-call-manager/models/outboundconfig"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
)

func Test_normalizeUpdateRequest(t *testing.T) {
	upper := []string{"US", " Gb ", "kr"}
	empty := []string{}
	lower := []string{"us"}

	tests := []struct {
		name string

		req *outboundconfig.UpdateRequest

		expectWhitelist *[]string
	}{
		{
			name:            "nil request",
			req:             nil,
			expectWhitelist: nil,
		},
		{
			name:            "nil whitelist stays nil",
			req:             &outboundconfig.UpdateRequest{},
			expectWhitelist: nil,
		},
		{
			name:            "mixed case and spaces",
			req:             &outboundconfig.UpdateRequest{DestinationWhitelist: &upper},
			expectWhitelist: &[]string{"us", "gb", "kr"},
		},
		{
			name:            "empty stays empty and not nil",
			req:             &outboundconfig.UpdateRequest{DestinationWhitelist: &empty},
			expectWhitelist: &[]string{},
		},
		{
			name:            "already lowercase",
			req:             &outboundconfig.UpdateRequest{DestinationWhitelist: &lower},
			expectWhitelist: &[]string{"us"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var before []string
			if tt.req != nil && tt.req.DestinationWhitelist != nil {
				before = append([]string{}, *tt.req.DestinationWhitelist...)
			}

			res := normalizeUpdateRequest(tt.req)

			if tt.req == nil {
				if res != nil {
					t.Errorf("Wrong match. expect: nil, got: %v", res)
				}
				return
			}
			if !reflect.DeepEqual(res.DestinationWhitelist, tt.expectWhitelist) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectWhitelist, res.DestinationWhitelist)
			}
			if tt.req.DestinationWhitelist != nil && !reflect.DeepEqual(*tt.req.DestinationWhitelist, before) {
				t.Errorf("Wrong match. the request of the caller was changed: %v", *tt.req.DestinationWhitelist)
			}
		})
	}
}

// Test_outboundConfigHandler_whitelistIsStoredLowercase pins the stored form: the call match compares the lowercase
// country code, so an uppercase entry that the validation accepts must be stored in lowercase.
func Test_outboundConfigHandler_whitelistIsStoredLowercase(t *testing.T) {
	customerID := uuid.FromStringOrNil("66666666-0000-0000-0000-000000000001")
	configID := uuid.FromStringOrNil("66666666-0000-0000-0000-0000000000aa")
	input := []string{"US", "Gb"}
	expect := []string{"us", "gb"}

	t.Run("create", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		mockUtil := utilhandler.NewMockUtilHandler(mc)
		mockDB := dbhandler.NewMockDBHandler(mc)
		mockCache := cachehandler.NewMockCacheHandler(mc)
		h := &outboundConfigHandler{utilHandler: mockUtil, db: mockDB, cacheHandler: mockCache, reqHandler: requesthandler.NewMockRequestHandler(mc)}
		ctx := context.Background()

		mockUtil.EXPECT().UUIDCreate().Return(configID)
		mockDB.EXPECT().OutboundConfigCreate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, c *outboundconfig.OutboundConfig) error {
			if !reflect.DeepEqual(c.DestinationWhitelist, expect) {
				t.Errorf("Wrong match. expect stored: %v, got: %v", expect, c.DestinationWhitelist)
			}
			return nil
		})
		mockCache.EXPECT().OutboundConfigSet(ctx, customerID, gomock.Any()).Return(nil)

		got, err := h.Create(ctx, customerID, &outboundconfig.UpdateRequest{DestinationWhitelist: &input})
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if !reflect.DeepEqual(got.DestinationWhitelist, expect) {
			t.Errorf("Wrong match. expect: %v, got: %v", expect, got.DestinationWhitelist)
		}
	})

	t.Run("update", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		mockDB := dbhandler.NewMockDBHandler(mc)
		mockCache := cachehandler.NewMockCacheHandler(mc)
		h := &outboundConfigHandler{db: mockDB, cacheHandler: mockCache, reqHandler: requesthandler.NewMockRequestHandler(mc)}
		ctx := context.Background()

		mockDB.EXPECT().OutboundConfigGetByID(ctx, configID).Return(&outboundconfig.OutboundConfig{ID: configID, CustomerID: customerID}, nil)
		mockDB.EXPECT().OutboundConfigUpdate(ctx, configID, gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID, req *outboundconfig.UpdateRequest) (*outboundconfig.OutboundConfig, error) {
			if req.DestinationWhitelist == nil || !reflect.DeepEqual(*req.DestinationWhitelist, expect) {
				t.Errorf("Wrong match. expect stored: %v, got: %v", expect, req.DestinationWhitelist)
			}
			return &outboundconfig.OutboundConfig{ID: configID, CustomerID: customerID, DestinationWhitelist: *req.DestinationWhitelist}, nil
		})
		mockCache.EXPECT().OutboundConfigDelete(ctx, customerID).Return(nil)

		if _, err := h.Update(ctx, configID, &outboundconfig.UpdateRequest{DestinationWhitelist: &input}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	})
}
