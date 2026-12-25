package extensionhandler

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
	dmdirect "monorepo/bin-direct-manager/models/direct"

	"monorepo/bin-registrar-manager/models/extension"
	"monorepo/bin-registrar-manager/pkg/customerdomainhandler"
	"monorepo/bin-registrar-manager/pkg/dbhandler"
)

// extensionEventPayload returns the JSON object of the given value.
func extensionEventPayload(t *testing.T, v any) map[string]any {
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

type extensionPasswordMocks struct {
	util   *utilhandler.MockUtilHandler
	req    *requesthandler.MockRequestHandler
	dbAst  *dbhandler.MockDBHandler
	dbBin  *dbhandler.MockDBHandler
	domain *customerdomainhandler.MockCustomerDomainHandler
}

func Test_extensionEventsOmitPassword(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	source := &extension.Extension{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("5b1d0c52-1111-4a3e-9a55-0d3f6a7b8c90"),
			CustomerID: uuid.FromStringOrNil("5b1d0c52-2222-4a3e-9a55-0d3f6a7b8c90"),
		},
		Name:       "test name",
		Detail:     "test detail",
		EndpointID: "1001@test.example.com",
		AORID:      "1001@test.example.com",
		AuthID:     "1001@test.example.com",
		Extension:  "1001",
		DomainName: "test.example.com",
		Realm:      "test.example.com",
		Username:   "1001",
		Password:   "dummy-password",
		DirectID:   uuid.FromStringOrNil("5b1d0c52-3333-4a3e-9a55-0d3f6a7b8c90"),
		DirectHash: "dummy-direct-hash",
		TMCreate:   &now,
		TMUpdate:   &now,
		TMDelete:   &now,
	}

	tests := []struct {
		name      string
		eventType string
		expect    func(m extensionPasswordMocks)
		run       func(ctx context.Context, h *extensionHandler) (*extension.Extension, error)
	}{
		{
			name:      "created",
			eventType: extension.EventTypeExtensionCreated,
			expect: func(m extensionPasswordMocks) {
				m.req.EXPECT().BillingV1AccountIsValidResourceLimitByCustomerID(gomock.Any(), gomock.Any(), gomock.Any()).Return(true, nil)
				m.domain.EXPECT().RealmGet(gomock.Any(), gomock.Any()).Return(source.Realm, nil)
				m.domain.EXPECT().EndpointGet(gomock.Any(), gomock.Any(), gomock.Any()).Return(source.EndpointID, nil)
				m.dbAst.EXPECT().AstAORCreate(gomock.Any(), gomock.Any()).Return(nil)
				m.dbAst.EXPECT().AstAuthCreate(gomock.Any(), gomock.Any()).Return(nil)
				m.dbAst.EXPECT().AstEndpointCreate(gomock.Any(), gomock.Any()).Return(nil)
				m.util.EXPECT().UUIDCreate().Return(source.ID)
				m.req.EXPECT().DirectV1DirectCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&dmdirect.Direct{ID: source.DirectID, Hash: source.DirectHash}, nil)
				m.dbBin.EXPECT().ExtensionCreate(gomock.Any(), gomock.Any()).Return(nil)
				m.dbBin.EXPECT().ExtensionGet(gomock.Any(), source.ID).Return(source, nil)
				m.dbBin.EXPECT().SIPAuthCreate(gomock.Any(), gomock.Any()).Return(nil)
			},
			run: func(ctx context.Context, h *extensionHandler) (*extension.Extension, error) {
				return h.Create(ctx, source.CustomerID, source.Name, source.Detail, source.Extension, "dummy-password")
			},
		},
		{
			name:      "updated",
			eventType: extension.EventTypeExtensionUpdated,
			expect: func(m extensionPasswordMocks) {
				m.dbBin.EXPECT().ExtensionGet(gomock.Any(), source.ID).Return(source, nil).Times(2)
				m.dbBin.EXPECT().ExtensionUpdate(gomock.Any(), source.ID, gomock.Any()).Return(nil)
				m.dbBin.EXPECT().SIPAuthUpdate(gomock.Any(), source.ID, gomock.Any()).Return(nil)
			},
			run: func(ctx context.Context, h *extensionHandler) (*extension.Extension, error) {
				return h.Update(ctx, source.ID, map[extension.Field]any{extension.FieldName: source.Name})
			},
		},
		{
			name:      "deleted",
			eventType: extension.EventTypeExtensionDeleted,
			expect: func(m extensionPasswordMocks) {
				m.dbBin.EXPECT().ExtensionGet(gomock.Any(), source.ID).Return(source, nil).Times(2)
				m.req.EXPECT().DirectV1DirectDelete(gomock.Any(), source.DirectID).Return(&dmdirect.Direct{}, nil)
				m.dbBin.EXPECT().ExtensionDelete(gomock.Any(), source.ID).Return(nil)
				m.dbAst.EXPECT().AstEndpointDelete(gomock.Any(), source.EndpointID).Return(nil)
				m.dbAst.EXPECT().AstAuthDelete(gomock.Any(), source.AuthID).Return(nil)
				m.dbAst.EXPECT().AstAORDelete(gomock.Any(), source.AORID).Return(nil)
				m.dbBin.EXPECT().SIPAuthDelete(gomock.Any(), source.ID).Return(nil)
			},
			run: func(ctx context.Context, h *extensionHandler) (*extension.Extension, error) {
				return h.Delete(ctx, source.ID)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			m := extensionPasswordMocks{
				util:   utilhandler.NewMockUtilHandler(mc),
				req:    requesthandler.NewMockRequestHandler(mc),
				dbAst:  dbhandler.NewMockDBHandler(mc),
				dbBin:  dbhandler.NewMockDBHandler(mc),
				domain: customerdomainhandler.NewMockCustomerDomainHandler(mc),
			}
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			h := &extensionHandler{
				utilHandler:           m.util,
				reqHandler:            m.req,
				dbAst:                 m.dbAst,
				dbBin:                 m.dbBin,
				notifyHandler:         mockNotify,
				customerDomainHandler: m.domain,
			}

			// the expected payload is taken before the call
			expect := extensionEventPayload(t, source)
			expect["password"] = ""

			tt.expect(m)
			mockNotify.EXPECT().PublishEvent(gomock.Any(), tt.eventType, gomock.Any()).Do(func(_ context.Context, _ string, data eventtopic.SubscriptionIdentifier) {
				if _, ok := data.(*extension.Extension); !ok {
					t.Errorf("Wrong match. expect: *extension.Extension, got: %T", data)
				}
				if data.EventSubscriptionID() != source.EventSubscriptionID() {
					t.Errorf("Wrong match. expect: %s, got: %s", source.EventSubscriptionID(), data.EventSubscriptionID())
				}
				if got := extensionEventPayload(t, data); !reflect.DeepEqual(got, expect) {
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
