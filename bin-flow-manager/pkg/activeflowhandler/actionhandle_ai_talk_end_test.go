package activeflowhandler

import (
	"context"
	"maps"
	"reflect"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	commonservice "monorepo/bin-common-handler/models/service"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/stackmaphandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

// Test_ExecuteNextAction_aiTalkNothingFollows runs ai_talk with the real stack handler over an
// activeflow kept in memory and checks whether the activeflow ends or waits at the block that
// ai-manager pushes.
func Test_ExecuteNextAction_aiTalkNothingFollows(t *testing.T) {
	var (
		activeflowID = uuid.FromStringOrNil("5a0e8e2a-a37e-11f0-9c5b-0f2f4c6a1001")
		serviceID    = uuid.FromStringOrNil("5a0e8e2a-a37e-11f0-9c5b-0f2f4c6a1002")
		talkID       = uuid.FromStringOrNil("5a0e8e2a-a37e-11f0-9c5b-0f2f4c6a1003")
		nextID       = uuid.FromStringOrNil("5a0e8e2a-a37e-11f0-9c5b-0f2f4c6a1004")
		otherID      = uuid.FromStringOrNil("5a0e8e2a-a37e-11f0-9c5b-0f2f4c6a1005")
		fetchID      = uuid.FromStringOrNil("5a0e8e2a-a37e-11f0-9c5b-0f2f4c6a1006")
		nestedID     = uuid.FromStringOrNil("5a0e8e2a-a37e-11f0-9c5b-0f2f4c6a1007")
		unknownID    = uuid.FromStringOrNil("5a0e8e2a-a37e-11f0-9c5b-0f2f4c6a1008")
		onCompleteID = uuid.FromStringOrNil("5a0e8e2a-a37e-11f0-9c5b-0f2f4c6a1009")
	)

	aiTalk := func(id uuid.UUID, next uuid.UUID) action.Action {
		return action.Action{
			ID:     id,
			NextID: next,
			Type:   action.TypeAITalk,
			Option: map[string]any{"assistance_type": "ai", "assistance_id": "5a0e8e2a-a37e-11f0-9c5b-0f2f4c6a100a"},
		}
	}
	stop := action.Action{ID: nextID, Type: action.TypeStop}
	send := action.Action{ID: nextID, Type: action.TypeConversationSend}

	main := func(actions ...action.Action) map[uuid.UUID]*stack.Stack {
		return map[uuid.UUID]*stack.Stack{stack.IDMain: {ID: stack.IDMain, Actions: actions}}
	}
	// nested is a flow loaded by fetch_flow: ai_talk runs inside it and returns to the outer stack.
	nested := func(inner []action.Action, outer ...action.Action) map[uuid.UUID]*stack.Stack {
		res := main(append([]action.Action{{ID: fetchID, Type: action.TypeFetchFlow}}, outer...)...)
		res[nestedID] = &stack.Stack{ID: nestedID, Actions: inner, ReturnStackID: stack.IDMain, ReturnActionID: fetchID}
		return res
	}

	tests := []struct {
		name string

		referenceType activeflow.ReferenceType
		onCompleteID  uuid.UUID
		stackID       uuid.UUID
		stackMap      map[uuid.UUID]*stack.Stack

		expectedWait bool
	}{
		{"only ai_talk", activeflow.ReferenceTypeConversation, uuid.Nil, stack.IDMain, main(aiTalk(talkID, uuid.Nil)), false},
		{"ai_talk then stop", activeflow.ReferenceTypeConversation, uuid.Nil, stack.IDMain, main(aiTalk(talkID, uuid.Nil), stop), false},
		{"next_id to stop", activeflow.ReferenceTypeConversation, uuid.Nil, stack.IDMain, main(aiTalk(talkID, nextID), action.Action{ID: otherID, Type: action.TypeConversationSend}, stop), false},
		{"last in fetched flow, nothing outside", activeflow.ReferenceTypeConversation, uuid.Nil, nestedID, nested([]action.Action{aiTalk(talkID, uuid.Nil)}), false},
		{"last in fetched flow, stop outside", activeflow.ReferenceTypeConversation, uuid.Nil, nestedID, nested([]action.Action{aiTalk(talkID, uuid.Nil)}, stop), false},
		{"next_id to stop outside", activeflow.ReferenceTypeConversation, uuid.Nil, nestedID, nested([]action.Action{aiTalk(talkID, nextID)}, stop), false},

		{"ai_talk then ai_talk", activeflow.ReferenceTypeConversation, uuid.Nil, stack.IDMain, main(aiTalk(talkID, uuid.Nil), aiTalk(nextID, uuid.Nil)), true},
		{"ai_talk then conversation_send", activeflow.ReferenceTypeConversation, uuid.Nil, stack.IDMain, main(aiTalk(talkID, uuid.Nil), send), true},
		{"ai_talk then call only action", activeflow.ReferenceTypeConversation, uuid.Nil, stack.IDMain, main(aiTalk(talkID, uuid.Nil), action.Action{ID: nextID, Type: action.TypeHangup}), true},
		{"next_id to another action", activeflow.ReferenceTypeConversation, uuid.Nil, stack.IDMain, main(aiTalk(talkID, otherID), stop, action.Action{ID: otherID, Type: action.TypeConversationSend}), true},
		{"on_complete_flow", activeflow.ReferenceTypeConversation, onCompleteID, stack.IDMain, main(aiTalk(talkID, uuid.Nil)), true},
		{"on_complete_flow with stop", activeflow.ReferenceTypeConversation, onCompleteID, stack.IDMain, main(aiTalk(talkID, uuid.Nil), stop), true},
		{"action left outside the fetched flow", activeflow.ReferenceTypeConversation, uuid.Nil, nestedID, nested([]action.Action{aiTalk(talkID, uuid.Nil)}, send), true},
		{"action left inside the fetched flow", activeflow.ReferenceTypeConversation, uuid.Nil, nestedID, nested([]action.Action{aiTalk(talkID, uuid.Nil), send}), true},
		{"next_id to an action outside", activeflow.ReferenceTypeConversation, uuid.Nil, nestedID, nested([]action.Action{aiTalk(talkID, nextID)}, send), true},
		{"next_id not found", activeflow.ReferenceTypeConversation, uuid.Nil, stack.IDMain, main(aiTalk(talkID, unknownID)), true},
		{"call", activeflow.ReferenceTypeCall, uuid.Nil, stack.IDMain, main(aiTalk(talkID, uuid.Nil)), true},
		{"call, ai_talk then stop", activeflow.ReferenceTypeCall, uuid.Nil, stack.IDMain, main(aiTalk(talkID, uuid.Nil), stop), true},
		{"api", activeflow.ReferenceTypeAPI, uuid.Nil, stack.IDMain, main(aiTalk(talkID, uuid.Nil)), true},
		{"webchat", activeflow.ReferenceTypeWebchat, uuid.Nil, stack.IDMain, main(aiTalk(talkID, uuid.Nil)), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockVariable := variablehandler.NewMockVariableHandler(mc)

			h := &activeflowHandler{
				db:              mockDB,
				reqHandler:      mockReq,
				notifyHandler:   mockNotify,
				variableHandler: mockVariable,
				stackmapHandler: stackmaphandler.NewStackmapHandler(),
			}
			ctx := context.Background()

			stored := activeflow.Activeflow{
				Identity:         commonidentity.Identity{ID: activeflowID},
				Status:           activeflow.StatusRunning,
				ReferenceType:    tt.referenceType,
				OnCompleteFlowID: tt.onCompleteID,
				CurrentStackID:   tt.stackID,
				CurrentAction:    action.Action{ID: action.IDStart},
				StackMap:         tt.stackMap,
			}
			initialStacks := maps.Clone(tt.stackMap)

			get := func(context.Context, uuid.UUID) (*activeflow.Activeflow, error) {
				res := stored
				res.StackMap = maps.Clone(stored.StackMap)
				return &res, nil
			}
			mockDB.EXPECT().ActiveflowGet(gomock.Any(), activeflowID).DoAndReturn(get).AnyTimes()
			mockDB.EXPECT().ActiveflowGetWithLock(gomock.Any(), activeflowID).DoAndReturn(get).AnyTimes()
			mockDB.EXPECT().ActiveflowReleaseLock(gomock.Any(), activeflowID).Return(nil).AnyTimes()
			mockDB.EXPECT().ActiveflowUpdate(gomock.Any(), activeflowID, gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID, fields map[activeflow.Field]any) error {
				v := reflect.ValueOf(&stored).Elem()
				for field, value := range fields {
					name := map[activeflow.Field]string{
						activeflow.FieldStatus:          "Status",
						activeflow.FieldCurrentStackID:  "CurrentStackID",
						activeflow.FieldCurrentAction:   "CurrentAction",
						activeflow.FieldForwardStackID:  "ForwardStackID",
						activeflow.FieldForwardActionID: "ForwardActionID",
						activeflow.FieldExecuteCount:    "ExecuteCount",
						activeflow.FieldStackMap:        "StackMap",
						activeflow.FieldExecutedActions: "ExecutedActions",
					}[field]
					v.FieldByName(name).Set(reflect.ValueOf(value))
				}
				return nil
			}).AnyTimes()
			mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
			mockVariable.EXPECT().Get(gomock.Any(), activeflowID).Return(&variable.Variable{}, nil).AnyTimes()
			mockVariable.EXPECT().SubstituteOption(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

			// ai-manager pushes a block for a conversation and a confbridge_join for a call
			pushed := action.Action{ID: serviceID, Type: action.TypeBlock}
			if tt.referenceType == activeflow.ReferenceTypeCall {
				pushed.Type = action.TypeConfbridgeJoin
			}

			// the session is started once, whether the activeflow waits or not
			expectOwnedReferences(mockReq, uuid.Nil)
			mockReq.EXPECT().AIV1ServiceTypeAIcallStart(gomock.Any(), gomock.Any(), gomock.Any(), activeflowID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&commonservice.Service{
				ID:          serviceID,
				Type:        commonservice.TypeAIcall,
				PushActions: []action.Action{pushed},
			}, nil).Times(1)

			if _, err := h.ExecuteNextAction(ctx, activeflowID, action.IDStart); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if tt.expectedWait {
				if stored.Status != activeflow.StatusRunning || stored.CurrentAction.ID != serviceID {
					t.Errorf("The activeflow must wait at the pushed action. status: %s, current_action: %s", stored.Status, stored.CurrentAction.Type)
				}
				// looking ahead must not release a stack: the return path is still needed
				for id := range initialStacks {
					if _, ok := stored.StackMap[id]; !ok {
						t.Errorf("A stack was released while waiting. stack_id: %s", id)
					}
				}
				return
			}

			if stored.Status != activeflow.StatusEnded {
				t.Errorf("The activeflow must end. status: %s, current_action: %s", stored.Status, stored.CurrentAction.Type)
			}
			for _, a := range stored.ExecutedActions {
				if a.Type == action.TypeBlock {
					t.Errorf("The activeflow must not run a block.")
				}
			}
		})
	}
}
