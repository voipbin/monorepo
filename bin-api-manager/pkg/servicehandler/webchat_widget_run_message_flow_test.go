package servicehandler

import (
	"context"
	"reflect"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	amagent "monorepo/bin-agent-manager/models/agent"

	wcwidget "monorepo/bin-webchat-manager/models/widget"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/models/auth"
)

func Test_WebchatWidgetCreate_RunMessageFlowAfterSessionFlow(t *testing.T) {
	customerID := uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c")
	widgetID := uuid.FromStringOrNil("dd7defde-ad5e-11ed-a8c3-7bc19647b03f")

	tests := []struct {
		name   string
		runMsg bool
	}{
		{"true", true},
		{"false", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{
				utilHandler: utilhandler.NewUtilHandler(),
				reqHandler:  mockReq,
			}
			ctx := context.Background()

			a := auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"),
					CustomerID: customerID,
				},
				Permission: amagent.PermissionCustomerAdmin,
			})

			responseWidget := &wcwidget.Widget{
				Identity: commonidentity.Identity{ID: widgetID, CustomerID: customerID},
			}

			mockReq.EXPECT().WebchatV1WidgetCreate(ctx, customerID, "widget", uuid.Nil, uuid.Nil, 300, tt.runMsg, nil).Return(responseWidget, nil)

			res, err := h.WebchatWidgetCreate(ctx, a, "widget", uuid.Nil, uuid.Nil, 300, tt.runMsg, nil)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			expectRes := responseWidget.ConvertWebhookMessage()
			if !reflect.DeepEqual(res, expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", expectRes, res)
			}
		})
	}
}

func Test_WebchatWidgetUpdate_RunMessageFlowAfterSessionFlow(t *testing.T) {
	customerID := uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c")
	widgetID := uuid.FromStringOrNil("ee7defde-ad5e-11ed-a8c3-7bc19647b03f")

	valTrue := true
	valFalse := false

	tests := []struct {
		name   string
		runMsg *bool
	}{
		{"true", &valTrue},
		{"false", &valFalse},
		{"nil", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{
				utilHandler: utilhandler.NewUtilHandler(),
				reqHandler:  mockReq,
			}
			ctx := context.Background()

			a := auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"),
					CustomerID: customerID,
				},
				Permission: amagent.PermissionCustomerAdmin,
			})

			ownWidget := &wcwidget.Widget{
				Identity: commonidentity.Identity{ID: widgetID, CustomerID: customerID},
			}

			mockReq.EXPECT().WebchatV1WidgetGet(ctx, widgetID).Return(ownWidget, nil)
			mockReq.EXPECT().WebchatV1WidgetUpdate(ctx, widgetID, "widget", uuid.Nil, uuid.Nil, 300, tt.runMsg, nil).Return(ownWidget, nil)

			res, err := h.WebchatWidgetUpdate(ctx, a, widgetID, "widget", uuid.Nil, uuid.Nil, 300, tt.runMsg, nil)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			expectRes := ownWidget.ConvertWebhookMessage()
			if !reflect.DeepEqual(res, expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", expectRes, res)
			}
		})
	}
}
