package main

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/eventtopic"
	"monorepo/bin-common-handler/pkg/notifyhandler"

	"monorepo/bin-registrar-manager/models/extension"
	"monorepo/bin-registrar-manager/pkg/dbhandler"
)

// migrationEventPayload returns the JSON object of the given value.
func migrationEventPayload(t *testing.T, v any) map[string]any {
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

// Test_reprovisionExtension_eventOmitsPassword covers the extension_updated event of
// domain-migrate and domain-migrate-rollback.
func Test_reprovisionExtension_eventOmitsPassword(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDBAst := dbhandler.NewMockDBHandler(mc)
	mockDBBin := dbhandler.NewMockDBHandler(mc)
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	ctx := context.Background()

	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	customerID := uuid.FromStringOrNil("9a3f2e74-1111-4c5a-9c77-2f5b8c9d0e12")
	newRealm := "ab12.reg.example.com"
	ext := testExtension(customerID, "1001", "old.registrar.example.com")
	updated := testExtension(customerID, "1001", newRealm)
	updated.TMCreate, updated.TMUpdate, updated.TMDelete = &now, &now, &now

	mockDBAst.EXPECT().AstEndpointDelete(ctx, gomock.Any()).Return(nil).Times(2)
	mockDBAst.EXPECT().AstAuthDelete(ctx, gomock.Any()).Return(nil).Times(2)
	mockDBAst.EXPECT().AstAORDelete(ctx, gomock.Any()).Return(nil).Times(2)
	mockDBAst.EXPECT().AstAORCreate(ctx, gomock.Any()).Return(nil)
	mockDBAst.EXPECT().AstAuthCreate(ctx, gomock.Any()).Return(nil)
	mockDBAst.EXPECT().AstEndpointCreate(ctx, gomock.Any()).Return(nil)
	mockDBBin.EXPECT().SIPAuthUpdate(ctx, ext.ID, gomock.Any()).Return(nil)
	mockDBAst.EXPECT().AstContactDeleteByEndpoint(ctx, ext.EndpointID).Return(nil)
	mockDBBin.EXPECT().ExtensionUpdate(ctx, ext.ID, gomock.Any()).Return(nil)
	mockDBBin.EXPECT().ExtensionGet(ctx, ext.ID).Return(updated, nil)

	// the expected payload is taken before the call
	expect := migrationEventPayload(t, updated)
	expect["password"] = ""

	mockNotify.EXPECT().PublishEvent(ctx, extension.EventTypeExtensionUpdated, gomock.Any()).Do(func(_ context.Context, _ string, data eventtopic.SubscriptionIdentifier) {
		if _, ok := data.(*extension.Extension); !ok {
			t.Errorf("Wrong match. expect: *extension.Extension, got: %T", data)
		}
		if data.EventSubscriptionID() != updated.EventSubscriptionID() {
			t.Errorf("Wrong match. expect: %s, got: %s", updated.EventSubscriptionID(), data.EventSubscriptionID())
		}
		if got := migrationEventPayload(t, data); !reflect.DeepEqual(got, expect) {
			t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expect, got)
		}
	})

	if _, err := reprovisionExtension(ctx, mockDBAst, mockDBBin, mockNotify, ext, newRealm); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	if updated.Password != "secret-password" || ext.Password != "secret-password" {
		t.Errorf("Wrong match. the source values must keep their password. updated: %q, ext: %q", updated.Password, ext.Password)
	}
}
