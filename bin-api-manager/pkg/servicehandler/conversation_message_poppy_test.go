package servicehandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	cvconversation "monorepo/bin-conversation-manager/models/conversation"
	cvmessage "monorepo/bin-conversation-manager/models/message"
	csaccesskey "monorepo/bin-customer-manager/models/accesskey"

	"monorepo/bin-api-manager/models/auth"
)

func Test_conversationMessageSend_sender(t *testing.T) {
	customerID := uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c")
	agentID := uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979")
	conversationID := uuid.FromStringOrNil("6f621078-8e5f-11ee-97b2-cfe7337b701c")
	otherCustomerID := uuid.FromStringOrNil("7f621078-8e5f-11ee-97b2-cfe7337b701c")

	agent := auth.NewAgentIdentity(&amagent.Agent{Identity: commonidentity.Identity{ID: agentID, CustomerID: customerID}})
	otherAgent := auth.NewAgentIdentity(&amagent.Agent{Identity: commonidentity.Identity{ID: agentID, CustomerID: otherCustomerID}})
	accesskey := auth.NewAccesskeyIdentity(&csaccesskey.Accesskey{CustomerID: customerID})
	delegate := auth.NewDelegateIdentity(&auth.DelegateScope{CustomerID: customerID})

	tests := []struct {
		name        string
		identity    *auth.AuthIdentity
		cvType      cvconversation.Type
		expectAgent bool
	}{
		{"an agent of the customer to a poppy conversation", agent, cvconversation.TypePoppy, true},
		{"an agent of another customer", otherAgent, cvconversation.TypePoppy, false},
		{"an accesskey", accesskey, cvconversation.TypePoppy, false},
		{"a delegate", delegate, cvconversation.TypePoppy, false},
		{"an agent to another type", agent, cvconversation.TypeMessage, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}
			ctx := context.Background()
			cv := &cvconversation.Conversation{Identity: commonidentity.Identity{ID: conversationID, CustomerID: customerID}, Type: tt.cvType}

			if tt.expectAgent {
				mockReq.EXPECT().ConversationV1MessageSendByAgent(ctx, conversationID, agentID, "hi", nil).Return(&cvmessage.Message{}, nil)
			} else {
				mockReq.EXPECT().ConversationV1MessageSend(ctx, conversationID, "hi", nil).Return(&cvmessage.Message{}, nil)
			}

			if _, err := h.conversationMessageSend(ctx, tt.identity, cv, "hi", nil); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}
