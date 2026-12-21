package requesthandler

import (
	"context"
	"reflect"
	"testing"

	cvconversation "monorepo/bin-conversation-manager/models/conversation"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
)

func Test_ConversationV1ConversationCreateAndExecuteFlow(t *testing.T) {

	tests := []struct {
		name string

		customerID       uuid.UUID
		flowID           uuid.UUID
		conversationType cvconversation.Type
		dialogID         string
		self             address.Address
		peer             address.Address
		onCompleteFlowID uuid.UUID

		response *sock.Response

		expectTarget  string
		expectRequest *sock.Request
		expectRes     *cvconversation.Conversation
	}{
		{
			name: "with on complete flow id",

			customerID:       uuid.FromStringOrNil("8c9e3e90-1acc-11f0-8112-a7bddc5a51fd"),
			flowID:           uuid.FromStringOrNil("6b1e4c2a-9d3f-4a57-8e10-3c5d7f9b1a2e"),
			conversationType: cvconversation.TypeWebchat,
			dialogID:         "80031872-1acc-11f0-b6a7-436484610c22",
			self: address.Address{
				Type:   address.TypeWebchat,
				Target: "8c790a08-1acc-11f0-b34c-ffae95d1d395",
			},
			peer: address.Address{
				Type:   address.TypeWebSession,
				Target: "9d8a1b2c-3e4f-4a5b-8c6d-7e8f9a0b1c2d",
			},
			onCompleteFlowID: uuid.FromStringOrNil("5f0c1b2e-7a3d-4e8b-9c41-2d6e8f0a1b3c"),

			response: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"8cb9a9aa-1acc-11f0-b8cb-9f14cc6836d6"}`),
			},

			expectTarget: "bin-manager.conversation-manager.request",
			expectRequest: &sock.Request{
				URI:      "/v1/conversations/create_and_execute_flow",
				Method:   sock.RequestMethodPost,
				DataType: ContentTypeJSON,
				Data:     []byte(`{"customer_id":"8c9e3e90-1acc-11f0-8112-a7bddc5a51fd","flow_id":"6b1e4c2a-9d3f-4a57-8e10-3c5d7f9b1a2e","type":"webchat","dialog_id":"80031872-1acc-11f0-b6a7-436484610c22","self":{"type":"webchat","target":"8c790a08-1acc-11f0-b34c-ffae95d1d395"},"peer":{"type":"web_session","target":"9d8a1b2c-3e4f-4a5b-8c6d-7e8f9a0b1c2d"},"on_complete_flow_id":"5f0c1b2e-7a3d-4e8b-9c41-2d6e8f0a1b3c"}`),
			},
			expectRes: &cvconversation.Conversation{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("8cb9a9aa-1acc-11f0-b8cb-9f14cc6836d6"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}
			ctx := context.Background()

			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.ConversationV1ConversationCreateAndExecuteFlow(
				ctx,
				tt.customerID,
				tt.flowID,
				tt.conversationType,
				tt.dialogID,
				tt.self,
				tt.peer,
				tt.onCompleteFlowID,
			)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(tt.expectRes, res) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectRes, res)
			}
		})
	}
}
