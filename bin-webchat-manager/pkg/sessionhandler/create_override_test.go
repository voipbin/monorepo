package sessionhandler

import (
	"context"
	"reflect"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	cvconversation "monorepo/bin-conversation-manager/models/conversation"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/models/session"
	"monorepo/bin-webchat-manager/models/widget"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
	"monorepo/bin-webchat-manager/pkg/widgethandler"
)

// Test_Create_OnCompleteFlowIDOverride verifies the exact on-complete flow id
// override passed to ConversationV1ConversationCreateAndExecuteFlow.
func Test_Create_OnCompleteFlowIDOverride(t *testing.T) {
	customerID := uuid.FromStringOrNil("c1b2c3d4-0000-0000-0000-000000000001")
	widgetID := uuid.FromStringOrNil("876defde-ad5e-11ed-a8c3-7bc19647b03f")
	sessionID := uuid.FromStringOrNil("aa847807-6cc4-4713-9dec-53a42840e74c")
	sessionFlowID := uuid.FromStringOrNil("2b5bc824-2066-11f0-81b0-672de53dec30")
	messageFlowID := uuid.FromStringOrNil("3a3e5e9a-2077-11f0-8dc2-fb5b62d502fe")
	conversationID := uuid.FromStringOrNil("44ebbd2e-82d8-11eb-8a4e-f7957fea9f50")

	tests := []struct {
		name string

		sessionFlowID       uuid.UUID
		messageFlowID       uuid.UUID
		runAfterSessionFlow bool

		expectCall     bool
		expectOverride uuid.UUID
	}{
		{
			name:                "option on, message flow set",
			sessionFlowID:       sessionFlowID,
			messageFlowID:       messageFlowID,
			runAfterSessionFlow: true,
			expectCall:          true,
			expectOverride:      messageFlowID,
		},
		{
			name:                "option on, message flow nil",
			sessionFlowID:       sessionFlowID,
			messageFlowID:       uuid.Nil,
			runAfterSessionFlow: true,
			expectCall:          true,
			expectOverride:      uuid.Nil,
		},
		{
			name:                "option off, message flow set",
			sessionFlowID:       sessionFlowID,
			messageFlowID:       messageFlowID,
			runAfterSessionFlow: false,
			expectCall:          true,
			expectOverride:      uuid.Nil,
		},
		{
			name:                "no session flow, option on, message flow set",
			sessionFlowID:       uuid.Nil,
			messageFlowID:       messageFlowID,
			runAfterSessionFlow: true,
			expectCall:          false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			sess := &session.Session{
				Identity: commonidentity.Identity{ID: sessionID, CustomerID: customerID},
				WidgetID: widgetID,
				Status:   session.StatusActive,
			}
			w := &widget.Widget{
				Identity:                       commonidentity.Identity{ID: widgetID, CustomerID: customerID},
				SessionFlowID:                  tt.sessionFlowID,
				MessageFlowID:                  tt.messageFlowID,
				RunMessageFlowAfterSessionFlow: tt.runAfterSessionFlow,
			}
			cv := &cvconversation.Conversation{
				Identity: commonidentity.Identity{ID: conversationID, CustomerID: customerID},
			}

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockWidget := widgethandler.NewMockWidgetHandler(mc)
			h := &sessionHandler{
				utilHandler:   mockUtil,
				db:            mockDB,
				reqHandler:    mockReq,
				widgetHandler: mockWidget,
			}
			ctx := context.Background()

			mockUtil.EXPECT().UUIDCreate().Return(sessionID)
			mockDB.EXPECT().SessionCreate(ctx, gomock.Any()).Return(nil)
			mockDB.EXPECT().SessionGet(ctx, sessionID).Return(sess, nil)
			mockWidget.EXPECT().Get(ctx, widgetID).Return(w, nil)

			if tt.expectCall {
				mockReq.EXPECT().ConversationV1ConversationCreateAndExecuteFlow(
					ctx,
					customerID,
					tt.sessionFlowID,
					cvconversation.TypeWebchat,
					"",
					commonaddress.Address{Type: commonaddress.TypeWebchat, Target: widgetID.String()},
					commonaddress.Address{Type: commonaddress.TypeWebSession, Target: sessionID.String()},
					tt.expectOverride,
				).Return(cv, nil)
				mockDB.EXPECT().SessionUpdate(ctx, sessionID, map[session.Field]any{
					session.FieldActiveflowID: cv.ID,
				}).Return(nil)
			}

			res, err := h.Create(ctx, uuid.Nil, customerID, widgetID, "", "")
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !reflect.DeepEqual(res, sess) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", sess, res)
			}
		})
	}
}
