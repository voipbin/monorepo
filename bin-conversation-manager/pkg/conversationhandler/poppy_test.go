package conversationhandler

import (
	"context"
	"errors"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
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
	"monorepo/bin-conversation-manager/pkg/messagehandler"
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

func Test_Update_PoppyOwnerTypeRejected(t *testing.T) {
	id := uuid.FromStringOrNil("6f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")

	tests := []struct {
		name   string
		fields map[conversation.Field]any
	}{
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

func Test_Update_PoppyOwner(t *testing.T) {
	id := uuid.FromStringOrNil("6f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")
	customerID := uuid.FromStringOrNil("5f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")
	agentID := uuid.FromStringOrNil("7f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")

	none := poppy.HandoffNone
	pending := poppy.HandoffPending
	agent := poppy.ResponderAgent
	human := poppy.ResponderHuman

	tests := []struct {
		name    string
		state   poppy.State
		ownerID uuid.UUID

		expectSelf     bool
		expectLockOnly bool
		expectSet      *poppy.Responder
		expectReason   conversation.HandoffReason // empty: no handoff event
		expectError    string
	}{
		{"assign a pending request", poppy.State{Handoff: pending, Responder: agent}, agentID, true, false, &human, conversation.HandoffReasonAssigned, ""},
		{"assign without a request", poppy.State{Handoff: none, Responder: agent}, agentID, true, false, &human, conversation.HandoffReasonAssigned, ""},
		{"reassign", poppy.State{Handoff: none, Responder: human}, agentID, true, true, nil, "", ""},
		{"unassign", poppy.State{Handoff: none, Responder: human}, uuid.Nil, true, false, &agent, conversation.HandoffReasonUnassigned, ""},
		{"unassign an unowned conversation keeps the request", poppy.State{Handoff: pending, Responder: agent}, uuid.Nil, true, true, nil, "", ""},
		{"assign a closed conversation", poppy.State{Handoff: none, Responder: agent, Closed: true}, agentID, false, false, nil, "", poppy.ReasonConversationClosed},
		{"keep the owner of a closed conversation", poppy.State{Handoff: none, Responder: human, Closed: true}, agentID, false, false, nil, "", ""},
		{"unassign a closed conversation", poppy.State{Handoff: none, Responder: human, Closed: true}, uuid.Nil, false, false, nil, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			h := &conversationHandler{db: mockDB, reqHandler: mockReq, notifyHandler: mockNotify}
			ctx := context.Background()

			cv := &conversation.Conversation{Identity: commonidentity.Identity{ID: id, CustomerID: customerID}, Type: conversation.TypePoppy}
			res := &conversation.Conversation{Identity: commonidentity.Identity{ID: id, CustomerID: customerID}, Type: conversation.TypePoppy, Name: "updated"}
			st := tt.state
			if tt.name == "keep the owner of a closed conversation" {
				cv.OwnerID = agentID
			}

			gomock.InOrder(
				mockDB.EXPECT().ConversationGet(ctx, id).Return(cv, nil),
				mockDB.EXPECT().ConversationGet(ctx, id).Return(res, nil).MaxTimes(1),
			)
			if tt.ownerID != uuid.Nil {
				mockReq.EXPECT().AgentV1AgentGet(ctx, tt.ownerID).Return(&amagent.Agent{Identity: commonidentity.Identity{ID: tt.ownerID, CustomerID: customerID}}, nil)
			}
			mockDB.EXPECT().PoppyStateGet(ctx, id).Return(&st, nil)

			var w *poppy.Write
			if tt.expectError == "" {
				mockDB.EXPECT().PoppyWrite(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, got *poppy.Write) error { w = got; return nil })
				mockNotify.EXPECT().PublishWebhookEvent(ctx, customerID, conversation.EventTypeConversationUpdated, res)
				if tt.expectReason != "" {
					responder := string(*tt.expectSet)
					mockNotify.EXPECT().PublishWebhookEvent(ctx, customerID, conversation.EventTypeConversationHandoffUpdated,
						conversation.NewHandoffEvent(res, "none", responder, tt.expectReason))
				}
			}

			got, err := h.Update(ctx, id, map[conversation.Field]any{conversation.FieldOwnerID: tt.ownerID, conversation.FieldName: "updated"})
			if tt.expectError != "" {
				var ve *cerrors.VoipbinError
				if !errors.As(err, &ve) || ve.Reason != tt.expectError || ve.Status != cerrors.StatusFailedPrecondition {
					t.Errorf("Wrong match. expect: %s, got: %v", tt.expectError, err)
				}
				return
			}
			if err != nil || got != res {
				t.Fatalf("Wrong match. got: %v, %v", got, err)
			}

			if tt.name == "keep the owner of a closed conversation" {
				_, hasID := w.ConversationUpdate.Fields[conversation.FieldOwnerID]
				_, hasType := w.ConversationUpdate.Fields[conversation.FieldOwnerType]
				if hasID || hasType || w.Self != nil || w.ConversationUpdate.Fields[conversation.FieldName] != "updated" {
					t.Errorf("Wrong match. expect: the owner not written, got: %+v", w.ConversationUpdate.Fields)
				}
				return
			}
			if w.ConversationUpdate == nil || w.ConversationUpdate.ID != id || w.ConversationUpdate.Fields[conversation.FieldName] != "updated" || w.ConversationUpdate.Fields[conversation.FieldOwnerID] != tt.ownerID {
				t.Fatalf("Wrong conversation update. got: %+v", w.ConversationUpdate)
			}
			expectType := commonidentity.OwnerTypeAgent
			if tt.ownerID == uuid.Nil {
				expectType = commonidentity.OwnerTypeNone
			}
			if w.ConversationUpdate.Fields[conversation.FieldOwnerType] != expectType {
				t.Errorf("Wrong owner type. got: %v", w.ConversationUpdate.Fields[conversation.FieldOwnerType])
			}
			if (w.Self != nil) != tt.expectSelf {
				t.Fatalf("Wrong state change. got: %+v", w.Self)
			}
			if w.Self == nil {
				return
			}
			if !w.Self.RequireOpen || w.Self.ExpectResponder == nil || *w.Self.ExpectResponder != tt.state.Responder ||
				w.Self.ExpectHandoff == nil || *w.Self.ExpectHandoff != tt.state.Handoff {
				t.Errorf("Wrong conditions. got: %+v", w.Self)
			}
			if w.Self.LockOnly != tt.expectLockOnly {
				t.Errorf("Wrong lock only. got: %+v", w.Self)
			}
			if tt.expectSet == nil {
				if w.Self.SetResponder != nil || w.Self.SetHandoff != nil || len(w.Self.Events) != 0 {
					t.Errorf("Wrong match. expect: no state change, got: %+v", w.Self)
				}
				return
			}
			if w.Self.SetResponder == nil || *w.Self.SetResponder != *tt.expectSet || w.Self.SetHandoff == nil || *w.Self.SetHandoff != none {
				t.Errorf("Wrong set. got: %+v", w.Self)
			}
			if len(w.Self.Events) != 1 || w.Self.Events[0].Type != poppy.EventTypeState || w.Self.Events[0].Handoff != none || w.Self.Events[0].Responder != *tt.expectSet {
				t.Errorf("Wrong events. got: %+v", w.Self.Events)
			}
		})
	}
}

func Test_Update_PoppyOwnerRetry(t *testing.T) {
	id := uuid.FromStringOrNil("6f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")

	tests := []struct {
		name    string
		fails   int
		wantErr bool
	}{
		{"decided again", 1, false},
		{"gives up", 3, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			h := &conversationHandler{db: mockDB, notifyHandler: mockNotify}
			ctx := context.Background()
			cv := &conversation.Conversation{Identity: commonidentity.Identity{ID: id}, Type: conversation.TypePoppy}

			mockDB.EXPECT().ConversationGet(ctx, id).Return(cv, nil).AnyTimes()
			attempts := 0
			mockDB.EXPECT().PoppyStateGet(ctx, id).Return(&poppy.State{Responder: poppy.ResponderHuman}, nil).AnyTimes()
			mockDB.EXPECT().PoppyWrite(ctx, gomock.Any()).DoAndReturn(func(context.Context, *poppy.Write) error {
				attempts++
				if attempts <= tt.fails {
					return dbhandler.ErrConditionFailed
				}
				return nil
			}).AnyTimes()
			mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

			_, err := h.Update(ctx, id, map[conversation.Field]any{conversation.FieldOwnerID: uuid.Nil})
			if (err != nil) != tt.wantErr {
				t.Errorf("Wrong match. wantErr: %v, got: %v", tt.wantErr, err)
			}
		})
	}
}

func Test_MessageSendByAgent(t *testing.T) {
	id := uuid.FromStringOrNil("6f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")
	customerID := uuid.FromStringOrNil("5f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")
	agentID := uuid.FromStringOrNil("7f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")

	tests := []struct {
		name          string
		cvType        conversation.Type
		agentCustomer uuid.UUID
		agentErr      error

		expectByAgent bool
		expectErr     bool
	}{
		{"a person of the customer", conversation.TypePoppy, customerID, nil, true, false},
		{"a person of another customer sends as an agent", conversation.TypePoppy, uuid.FromStringOrNil("99999999-2604-11f0-9a3d-d3a8a45f9d01"), nil, false, false},
		{"the agent can not be read", conversation.TypePoppy, customerID, errors.New("down"), false, true},
		{"another type does not look the agent up", conversation.TypeMessage, customerID, nil, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)
			h := &conversationHandler{db: mockDB, reqHandler: mockReq, messageHandler: mockMessage}
			ctx := context.Background()
			cv := &conversation.Conversation{Identity: commonidentity.Identity{ID: id, CustomerID: customerID}, Type: tt.cvType}
			m := &message.Message{Text: "hi"}

			mockDB.EXPECT().ConversationGet(ctx, id).Return(cv, nil)
			if tt.cvType == conversation.TypePoppy {
				mockReq.EXPECT().AgentV1AgentGet(ctx, agentID).Return(&amagent.Agent{Identity: commonidentity.Identity{ID: agentID, CustomerID: tt.agentCustomer}}, tt.agentErr)
			}
			switch {
			case tt.expectErr:
			case tt.expectByAgent:
				mockMessage.EXPECT().SendByAgent(ctx, cv, "hi", nil, agentID).Return(m, nil)
			default:
				mockMessage.EXPECT().Send(ctx, cv, "hi", nil).Return(m, nil)
			}

			res, err := h.MessageSendByAgent(ctx, id, "hi", nil, agentID)
			if (err != nil) != tt.expectErr || (!tt.expectErr && res != m) {
				t.Errorf("Wrong match. got: %v, %v", res, err)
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

			err := h.ExecuteFlow(context.Background(), tt.cv, m, tt.flowID, nil)
			if (err != nil) != tt.wantErr {
				t.Errorf("Wrong match. wantErr: %v, got: %v", tt.wantErr, err)
			}
		})
	}
}

// the reserved variables are written after the variables of the message and before the flow runs, and a
// failed write runs no flow.
func Test_ExecuteFlow_poppyVariables(t *testing.T) {
	custID := uuid.FromStringOrNil("8f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")
	convID := uuid.FromStringOrNil("9f7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")
	flowID := uuid.FromStringOrNil("bf7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")
	afID := uuid.FromStringOrNil("cf7f2e3a-2604-11f0-9a3d-d3a8a45f9d01")

	cv := &conversation.Conversation{Identity: commonidentity.Identity{ID: convID, CustomerID: custID}, Type: conversation.TypePoppy}
	m := &message.Message{Identity: commonidentity.Identity{CustomerID: custID}, ConversationID: convID}
	variables := map[string]string{"voipbin.poppy.signed_in": "false"}

	for name, errWrite := range map[string]error{"written": nil, "write fails": errors.New("failed")} {
		t.Run(name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &conversationHandler{reqHandler: mockReq}

			create := mockReq.EXPECT().FlowV1ActiveflowCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
				Return(&fmactiveflow.Activeflow{Identity: commonidentity.Identity{ID: afID}}, nil)
			set := mockReq.EXPECT().FlowV1VariableSetVariable(gomock.Any(), afID, gomock.Any()).Times(2).Return(nil).After(create)
			reserved := mockReq.EXPECT().FlowV1VariableSetPoppyVariables(gomock.Any(), afID, variables).Return(errWrite).After(set)
			if errWrite == nil {
				mockReq.EXPECT().FlowV1ActiveflowExecute(gomock.Any(), afID).Return(nil).After(reserved)
			}

			err := h.ExecuteFlow(context.Background(), cv, m, flowID, variables)
			if (err != nil) != (errWrite != nil) {
				t.Errorf("Wrong match. got: %v", err)
			}
		})
	}
}
