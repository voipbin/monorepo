package conversationhandler

import (
	"context"
	"errors"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

func Test_Create_PoppyRejected(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	// no mock expectation: nothing may be read or written.
	h := &conversationHandler{
		db:            dbhandler.NewMockDBHandler(mc),
		notifyHandler: notifyhandler.NewMockNotifyHandler(mc),
		reqHandler:    requesthandler.NewMockRequestHandler(mc),
	}
	ctx := context.Background()
	customerID := uuid.FromStringOrNil("5f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")
	self := commonaddress.Address{Type: commonaddress.TypePoppy, Target: "a"}
	peer := commonaddress.Address{Type: commonaddress.TypePoppy, Target: "b"}

	tests := []struct {
		name string
		call func() error
	}{
		{"Create", func() error {
			_, err := h.Create(ctx, customerID, "n", "d", conversation.TypePoppy, "", self, peer)
			return err
		}},
		{"GetOrCreateBySelfAndPeer", func() error {
			_, err := h.GetOrCreateBySelfAndPeer(ctx, customerID, conversation.TypePoppy, "", self, peer)
			return err
		}},
		{"CreateAndExecuteFlow", func() error {
			_, err := h.CreateAndExecuteFlow(ctx, customerID, uuid.Nil, conversation.TypePoppy, "", self, peer, uuid.Nil)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			var ve *cerrors.VoipbinError
			if !errors.As(err, &ve) || ve.Reason != poppy.ReasonCreatePathOnly || ve.Status != cerrors.StatusInvalidArgument {
				t.Errorf("Wrong match. expect: %s, got: %v", poppy.ReasonCreatePathOnly, err)
			}
		})
	}
}

func Test_Update_PoppyOwnerRejected(t *testing.T) {
	id := uuid.FromStringOrNil("6f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")

	tests := []struct {
		name   string
		fields map[conversation.Field]any
	}{
		{"owner id", map[conversation.Field]any{conversation.FieldOwnerID: uuid.FromStringOrNil("7f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")}},
		{"owner id nil", map[conversation.Field]any{conversation.FieldOwnerID: uuid.Nil}},
		{"owner type", map[conversation.Field]any{conversation.FieldOwnerType: commonidentity.OwnerTypeAgent}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			h := &conversationHandler{db: mockDB}
			ctx := context.Background()

			// only the conversation is read: no agent lookup and no update.
			mockDB.EXPECT().ConversationGet(ctx, id).Return(&conversation.Conversation{
				Identity: commonidentity.Identity{ID: id},
				Type:     conversation.TypePoppy,
			}, nil)

			_, err := h.Update(ctx, id, tt.fields)
			var ve *cerrors.VoipbinError
			if !errors.As(err, &ve) || ve.Reason != poppy.ReasonOwnerChangeNotAllow || ve.Status != cerrors.StatusFailedPrecondition {
				t.Errorf("Wrong match. expect: %s, got: %v", poppy.ReasonOwnerChangeNotAllow, err)
			}
		})
	}
}

func Test_ExecuteFlow(t *testing.T) {
	custID := uuid.FromStringOrNil("8f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")
	convID := uuid.FromStringOrNil("9f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")
	msgID := uuid.FromStringOrNil("af7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")
	flowID := uuid.FromStringOrNil("bf7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")
	afID := uuid.FromStringOrNil("cf7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")

	m := &message.Message{
		Identity:       commonidentity.Identity{ID: msgID, CustomerID: custID},
		ConversationID: convID,
	}

	tests := []struct {
		name    string
		cv      *conversation.Conversation
		flowID  uuid.UUID
		setup   func(mockReq *requesthandler.MockRequestHandler)
		wantErr bool
	}{
		{
			name:   "flow mode runs the flow",
			cv:     &conversation.Conversation{Identity: commonidentity.Identity{ID: convID, CustomerID: custID}, Type: conversation.TypePoppy},
			flowID: flowID,
			setup: func(mockReq *requesthandler.MockRequestHandler) {
				mockReq.EXPECT().FlowV1ActiveflowCreate(
					gomock.Any(), uuid.Nil, custID, flowID,
					fmactiveflow.ReferenceTypeConversation, convID, uuid.Nil,
					nil, gomock.Any(), gomock.Any(),
				).Return(&fmactiveflow.Activeflow{Identity: commonidentity.Identity{ID: afID}}, nil)
				mockReq.EXPECT().FlowV1VariableSetVariable(gomock.Any(), afID, gomock.Any()).Times(2).Return(nil)
				mockReq.EXPECT().FlowV1ActiveflowExecute(gomock.Any(), afID).Return(nil)
			},
		},
		{
			name: "agent owned conversation runs no flow",
			cv: &conversation.Conversation{
				Identity: commonidentity.Identity{ID: convID, CustomerID: custID},
				Owner:    commonidentity.Owner{OwnerType: commonidentity.OwnerTypeAgent, OwnerID: uuid.FromStringOrNil("df7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")},
				Type:     conversation.TypePoppy,
			},
			flowID: flowID,
			setup:  func(mockReq *requesthandler.MockRequestHandler) {},
		},
		{
			name:   "nil flow id runs no flow",
			cv:     &conversation.Conversation{Identity: commonidentity.Identity{ID: convID, CustomerID: custID}, Type: conversation.TypePoppy},
			flowID: uuid.Nil,
			setup:  func(mockReq *requesthandler.MockRequestHandler) {},
		},
		{
			name:   "activeflow create fails",
			cv:     &conversation.Conversation{Identity: commonidentity.Identity{ID: convID, CustomerID: custID}, Type: conversation.TypePoppy},
			flowID: flowID,
			setup: func(mockReq *requesthandler.MockRequestHandler) {
				mockReq.EXPECT().FlowV1ActiveflowCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("failed"))
			},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &conversationHandler{reqHandler: mockReq}
			tt.setup(mockReq)

			err := h.ExecuteFlow(context.Background(), tt.cv, m, tt.flowID)
			if (err != nil) != tt.wantErr {
				t.Errorf("Wrong match. wantErr: %v, got: %v", tt.wantErr, err)
			}
		})
	}
}
