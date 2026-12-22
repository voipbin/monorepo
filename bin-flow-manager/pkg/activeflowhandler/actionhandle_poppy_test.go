package activeflowhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

func Test_actionHandlePoppyAuthorizationRequest(t *testing.T) {
	afID := uuid.FromStringOrNil("55555555-0000-0000-0000-000000000001")
	customerID := uuid.FromStringOrNil("55555555-0000-0000-0000-000000000002")
	convID := uuid.FromStringOrNil("55555555-0000-0000-0000-000000000003")
	signedIn := map[string]string{"voipbin.poppy.signed_in": "true", "voipbin.poppy.scope": "a:read b:read"}
	signedOut := map[string]string{"voipbin.poppy.signed_in": "false", "voipbin.poppy.scope": ""}

	tests := []struct {
		name          string
		scope         string
		referenceType activeflow.ReferenceType
		variables     map[string]string
		errSet        error
		errRequest    error

		granted string
		request string // the scope of the expected request, empty for none
		wantErr bool
	}{
		{name: "all scopes held", scope: "b:read a:read", referenceType: activeflow.ReferenceTypeConversation, variables: signedIn, granted: "true"},
		{name: "a scope is missing", scope: "a:read  c:read", referenceType: activeflow.ReferenceTypeConversation, variables: signedIn, granted: "false", request: "a:read c:read"},
		{name: "signed out", scope: "a:read", referenceType: activeflow.ReferenceTypeConversation, variables: signedOut, granted: "false", request: "a:read"},
		{name: "no variables of a sign-in", scope: "a:read", referenceType: activeflow.ReferenceTypeConversation, variables: map[string]string{}, granted: "false", request: "a:read"},
		{name: "empty scope", scope: " ", referenceType: activeflow.ReferenceTypeConversation, variables: signedIn, granted: "false"},
		{name: "not a conversation", scope: "c:read", referenceType: activeflow.ReferenceTypeCall, variables: signedIn, granted: "false"},
		{name: "a failed request does not stop the flow", scope: "c:read", referenceType: activeflow.ReferenceTypeConversation, variables: signedIn, errRequest: errors.New("failed"), granted: "false", request: "c:read"},
		{name: "a failed variable write stops the flow", scope: "c:read", referenceType: activeflow.ReferenceTypeConversation, variables: signedIn, errSet: errors.New("failed"), granted: "false", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockVariable := variablehandler.NewMockVariableHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &activeflowHandler{variableHandler: mockVariable, reqHandler: mockReq}

			mockVariable.EXPECT().Get(gomock.Any(), afID).Return(&variable.Variable{ID: afID, Variables: tt.variables}, nil)
			mockVariable.EXPECT().SetPoppyVariables(gomock.Any(), afID, map[string]string{"voipbin.poppy.authorization_granted": tt.granted}).Return(tt.errSet)
			if tt.request != "" {
				mockReq.EXPECT().ConversationV1PoppyConversationAuthorizationRequest(gomock.Any(), convID, customerID, tt.request).Return(tt.errRequest)
			}

			err := h.actionHandlePoppyAuthorizationRequest(context.Background(), &activeflow.Activeflow{
				Identity:      commonidentity.Identity{ID: afID, CustomerID: customerID},
				ReferenceType: tt.referenceType,
				ReferenceID:   convID,
				CurrentAction: action.Action{Type: action.TypePoppyAuthorizationRequest, Option: map[string]any{"scope": tt.scope}},
			})
			if (err != nil) != tt.wantErr {
				t.Errorf("Wrong match. wantErr: %v, got: %v", tt.wantErr, err)
			}
		})
	}
}

// a failed write of the granted variable stops the flow: it must not branch on a stale value.
func Test_executeAction_poppyVariableWriteFails(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockVariable := variablehandler.NewMockVariableHandler(mc)
	h := &activeflowHandler{variableHandler: mockVariable}

	mockVariable.EXPECT().Get(gomock.Any(), gomock.Any()).Return(&variable.Variable{Variables: map[string]string{}}, nil)
	mockVariable.EXPECT().SetPoppyVariables(gomock.Any(), gomock.Any(), gomock.Any()).Return(errors.New("failed"))

	res, err := h.executeAction(context.Background(), &activeflow.Activeflow{
		ReferenceType: activeflow.ReferenceTypeConversation,
		CurrentAction: action.Action{Type: action.TypePoppyAuthorizationRequest, Option: map[string]any{"scope": "a:read"}},
	})
	if err == nil || res != nil {
		t.Errorf("Wrong match. expect: the flow stops, got: %v, %v", res, err)
	}
}
