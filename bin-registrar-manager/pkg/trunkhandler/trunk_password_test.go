package trunkhandler

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/eventtopic"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-registrar-manager/models/common"
	"monorepo/bin-registrar-manager/models/sipauth"
	"monorepo/bin-registrar-manager/models/trunk"
	"monorepo/bin-registrar-manager/pkg/dbhandler"
)

// trunkEventPayload returns the JSON object of the given value.
func trunkEventPayload(t *testing.T, v any) map[string]any {
	t.Helper()

	m, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("Could not marshal. err: %v", err)
	}
	res := map[string]any{}
	if err := json.Unmarshal(m, &res); err != nil {
		t.Fatalf("Could not unmarshal. err: %v", err)
	}

	return res
}

type trunkPasswordMocks struct {
	util *utilhandler.MockUtilHandler
	req  *requesthandler.MockRequestHandler
	db   *dbhandler.MockDBHandler
}

func Test_trunkEventsOmitPassword(t *testing.T) {
	defer common.ResetBaseDomainNamesForTest()
	if errSet := common.SetBaseDomainNames("reg.example.com", "trunk.example.com"); errSet != nil {
		t.Fatalf("Could not set the base domain names. err: %v", errSet)
	}

	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	source := &trunk.Trunk{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("7c2e1d63-1111-4b4f-8b66-1e4a7b8c9d01"),
			CustomerID: uuid.FromStringOrNil("7c2e1d63-2222-4b4f-8b66-1e4a7b8c9d01"),
		},
		Name:       "test name",
		Detail:     "test detail",
		DomainName: "test-domain",
		AuthTypes:  []sipauth.AuthType{sipauth.AuthTypeBasic, sipauth.AuthTypeIP},
		Realm:      "test-domain.trunk.example.com",
		Username:   "testusername",
		Password:   "dummy-password",
		AllowedIPs: []string{"192.0.2.1"},
		TMCreate:   &now,
		TMUpdate:   &now,
		TMDelete:   &now,
	}

	tests := []struct {
		name      string
		eventType string
		expect    func(m trunkPasswordMocks)
		run       func(ctx context.Context, h *trunkHandler) (*trunk.Trunk, error)
	}{
		{
			name:      "created",
			eventType: trunk.EventTypeTrunkCreated,
			expect: func(m trunkPasswordMocks) {
				m.req.EXPECT().BillingV1AccountIsValidResourceLimitByCustomerID(gomock.Any(), gomock.Any(), gomock.Any()).Return(true, nil)
				m.db.EXPECT().TrunkGetByDomainName(gomock.Any(), source.DomainName).Return(nil, dbhandler.ErrNotFound)
				m.util.EXPECT().UUIDCreate().Return(source.ID)
				m.db.EXPECT().TrunkCreate(gomock.Any(), gomock.Any()).Return(nil)
				m.db.EXPECT().TrunkGet(gomock.Any(), source.ID).Return(source, nil)
				m.db.EXPECT().SIPAuthCreate(gomock.Any(), gomock.Any()).Return(nil)
			},
			run: func(ctx context.Context, h *trunkHandler) (*trunk.Trunk, error) {
				return h.Create(ctx, source.CustomerID, source.Name, source.Detail, source.DomainName, source.AuthTypes, source.Username, "dummy-password", source.AllowedIPs)
			},
		},
		{
			name:      "updated",
			eventType: trunk.EventTypeTrunkUpdated,
			expect: func(m trunkPasswordMocks) {
				m.db.EXPECT().TrunkUpdate(gomock.Any(), source.ID, gomock.Any()).Return(nil)
				m.db.EXPECT().TrunkGet(gomock.Any(), source.ID).Return(source, nil)
				m.db.EXPECT().SIPAuthUpdate(gomock.Any(), source.ID, gomock.Any()).Return(nil)
			},
			run: func(ctx context.Context, h *trunkHandler) (*trunk.Trunk, error) {
				return h.Update(ctx, source.ID, map[trunk.Field]any{trunk.FieldName: source.Name})
			},
		},
		{
			name:      "deleted",
			eventType: trunk.EventTypeTrunkDeleted,
			expect: func(m trunkPasswordMocks) {
				m.db.EXPECT().TrunkDelete(gomock.Any(), source.ID).Return(nil)
				m.db.EXPECT().TrunkGet(gomock.Any(), source.ID).Return(source, nil)
				m.db.EXPECT().SIPAuthDelete(gomock.Any(), source.ID).Return(nil)
			},
			run: func(ctx context.Context, h *trunkHandler) (*trunk.Trunk, error) {
				return h.Delete(ctx, source.ID)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			m := trunkPasswordMocks{
				util: utilhandler.NewMockUtilHandler(mc),
				req:  requesthandler.NewMockRequestHandler(mc),
				db:   dbhandler.NewMockDBHandler(mc),
			}
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			h := &trunkHandler{
				utilHandler:   m.util,
				reqHandler:    m.req,
				db:            m.db,
				notifyHandler: mockNotify,
			}

			// the expected payload is taken before the call
			expect := trunkEventPayload(t, source)
			expect["password"] = ""

			tt.expect(m)
			mockNotify.EXPECT().PublishEvent(gomock.Any(), tt.eventType, gomock.Any()).Do(func(_ context.Context, _ string, data eventtopic.SubscriptionIdentifier) {
				if _, ok := data.(*trunk.Trunk); !ok {
					t.Errorf("Wrong match. expect: *trunk.Trunk, got: %T", data)
				}
				if data.EventSubscriptionID() != source.EventSubscriptionID() {
					t.Errorf("Wrong match. expect: %s, got: %s", source.EventSubscriptionID(), data.EventSubscriptionID())
				}
				if got := trunkEventPayload(t, data); !reflect.DeepEqual(got, expect) {
					t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expect, got)
				}
			})

			res, err := tt.run(context.Background(), h)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res != source || res.Password != "dummy-password" {
				t.Errorf("Wrong match. the returned value must keep its password, got: %v", res)
			}
		})
	}
}
