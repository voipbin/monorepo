package widgethandler

import (
	"context"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	dmdirect "monorepo/bin-direct-manager/models/direct"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/models/widget"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

func boolPtr(b bool) *bool { return &b }

func Test_UpdateBasicInfo_runMessageFlowAfterSessionFlow(t *testing.T) {
	id := uuid.FromStringOrNil("876defde-ad5e-11ed-a8c3-7bc19647b03f")
	sessionFlowID := uuid.FromStringOrNil("2b5bc824-2066-11f0-81b0-672de53dec30")
	messageFlowID := uuid.FromStringOrNil("3a3e5e9a-2077-11f0-8dc2-fb5b62d502fe")
	theme := &widget.ThemeConfig{PrimaryColor: "#ff0000"}

	base := func() map[widget.Field]any {
		return map[widget.Field]any{
			widget.FieldName:               "updated widget",
			widget.FieldSessionFlowID:      sessionFlowID,
			widget.FieldMessageFlowID:      messageFlowID,
			widget.FieldSessionIdleTimeout: 3600,
			widget.FieldThemeConfig:        theme,
		}
	}

	tests := []struct {
		name   string
		input  *bool
		expect map[widget.Field]any
	}{
		{"nil keeps stored value (key absent)", nil, base()},
		{"true", boolPtr(true), func() map[widget.Field]any {
			m := base()
			m[widget.FieldRunMessageFlowAfterSessionFlow] = true
			return m
		}()},
		{"false", boolPtr(false), func() map[widget.Field]any {
			m := base()
			m[widget.FieldRunMessageFlowAfterSessionFlow] = false
			return m
		}()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			h := &widgetHandler{
				utilHandler: utilhandler.NewMockUtilHandler(mc),
				db:          mockDB,
				reqHandler:  requesthandler.NewMockRequestHandler(mc),
			}
			ctx := context.Background()
			resWidget := &widget.Widget{Identity: commonidentity.Identity{ID: id}}

			// gomock.Eq uses reflect.DeepEqual: key presence and the
			// value type (bool, not *bool) are both asserted.
			mockDB.EXPECT().WidgetUpdate(ctx, id, tt.expect).Return(nil)
			mockDB.EXPECT().WidgetGet(ctx, id).Return(resWidget, nil)

			if _, err := h.UpdateBasicInfo(ctx, id, "updated widget", sessionFlowID, messageFlowID, 3600, tt.input, theme); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_Create_runMessageFlowAfterSessionFlow(t *testing.T) {
	customerID := uuid.FromStringOrNil("1ed812a6-7f56-11ec-82c1-8bb47b0f9d98")
	widgetID := uuid.FromStringOrNil("876defde-ad5e-11ed-a8c3-7bc19647b03f")
	directID := uuid.FromStringOrNil("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee")
	sessionFlowID := uuid.FromStringOrNil("2b5bc824-2066-11f0-81b0-672de53dec30")
	messageFlowID := uuid.FromStringOrNil("3a3e5e9a-2077-11f0-8dc2-fb5b62d502fe")
	theme := &widget.ThemeConfig{PrimaryColor: "#3366ff"}

	for _, run := range []bool{true, false} {
		name := "false"
		if run {
			name = "true"
		}
		t.Run(name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &widgetHandler{utilHandler: mockUtil, db: mockDB, reqHandler: mockReq}
			ctx := context.Background()

			expectStored := &widget.Widget{
				Identity: commonidentity.Identity{ID: widgetID, CustomerID: customerID},
				Name:     "test widget",
				Status:   widget.StatusActive,
				DirectID: directID,
				Hash:     "test-hash",

				SessionFlowID:                  sessionFlowID,
				MessageFlowID:                  messageFlowID,
				RunMessageFlowAfterSessionFlow: run,
				SessionIdleTimeout:             1800,
				ThemeConfig:                    theme,
			}

			mockUtil.EXPECT().UUIDCreate().Return(widgetID)
			mockReq.EXPECT().DirectV1DirectCreate(ctx, customerID, dmdirect.ResourceTypeWebchatWidget, widgetID).Return(&dmdirect.Direct{
				Identity: commonidentity.Identity{ID: directID},
				Hash:     "test-hash",
			}, nil)
			mockDB.EXPECT().WidgetCreate(ctx, expectStored).Return(nil)
			mockDB.EXPECT().WidgetGet(ctx, widgetID).Return(expectStored, nil)

			res, err := h.Create(ctx, customerID, "test widget", sessionFlowID, messageFlowID, 1800, run, theme)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.RunMessageFlowAfterSessionFlow != run {
				t.Errorf("Wrong match. expect: %v, got: %v", run, res.RunMessageFlowAfterSessionFlow)
			}
		})
	}
}
