package activeflowhandler

import (
	"context"
	"reflect"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/flow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/stackmaphandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

// Test_Create_onCompleteFlowIDOverride verifies the on_complete_flow_id override
// priority rule from docs/plans/2026-12-21-webchat-message-flow-after-session-flow-design.md
// §1 priority: the override, when given, is used as the created activeflow's
// OnCompleteFlowID regardless of whether the Flow definition itself has its own
// on_complete_flow_id set (the common case, flowOnComplete == uuid.Nil) or not.
func Test_Create_onCompleteFlowIDOverride(t *testing.T) {

	tests := []struct {
		name string

		flowOnComplete uuid.UUID
		override       uuid.UUID

		expectOnComplete uuid.UUID
	}{
		{
			// the common case: the Flow itself has no on_complete_flow_id configured.
			// This must NOT be a precondition for the override to apply.
			name:             "override given, flow has no on_complete_flow_id of its own",
			flowOnComplete:   uuid.Nil,
			override:         uuid.FromStringOrNil("c1c2c3c4-0000-0000-0000-000000000001"),
			expectOnComplete: uuid.FromStringOrNil("c1c2c3c4-0000-0000-0000-000000000001"),
		},
		{
			name:             "override given, flow also has its own on_complete_flow_id",
			flowOnComplete:   uuid.FromStringOrNil("d1d2d3d4-0000-0000-0000-000000000002"),
			override:         uuid.FromStringOrNil("c1c2c3c4-0000-0000-0000-000000000001"),
			expectOnComplete: uuid.FromStringOrNil("c1c2c3c4-0000-0000-0000-000000000001"),
		},
		{
			name:             "no override, flow's own on_complete_flow_id is used unchanged",
			flowOnComplete:   uuid.FromStringOrNil("d1d2d3d4-0000-0000-0000-000000000002"),
			override:         uuid.Nil,
			expectOnComplete: uuid.FromStringOrNil("d1d2d3d4-0000-0000-0000-000000000002"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockVariable := variablehandler.NewMockVariableHandler(mc)
			mockStack := stackmaphandler.NewMockStackmapHandler(mc)

			h := &activeflowHandler{
				utilHandler:     mockUtil,
				db:              mockDB,
				reqHandler:      mockReq,
				notifyHandler:   mockNotify,
				variableHandler: mockVariable,
				stackmapHandler: mockStack,
			}

			ctx := context.Background()

			customerID := uuid.FromStringOrNil("6be48e8c-0499-11f0-85e7-9b0dbee16d28")
			flowID := uuid.FromStringOrNil("dc8e048e-822e-11eb-8cb6-235002e45cf2")
			referenceID := uuid.FromStringOrNil("03e8a480-822f-11eb-b71f-8bbc09fa1e7a")
			resUUID := uuid.FromStringOrNil("a58dc1e8-dc67-447b-9392-2d58531f1fb1")

			responseFlow := &flow.Flow{
				Identity: commonidentity.Identity{
					ID:         flowID,
					CustomerID: customerID,
				},
				Actions:          []action.Action{},
				OnCompleteFlowID: tt.flowOnComplete,
			}
			responseStackMap := map[uuid.UUID]*stack.Stack{
				stack.IDMain: {ID: stack.IDMain, Actions: []action.Action{}},
			}

			expectActiveflow := &activeflow.Activeflow{
				Identity: commonidentity.Identity{
					ID:         resUUID,
					CustomerID: customerID,
				},
				FlowID:           flowID,
				Status:           activeflow.StatusRunning,
				ReferenceType:    activeflow.ReferenceTypeCall,
				ReferenceID:      referenceID,
				OnCompleteFlowID: tt.expectOnComplete,
				CurrentStackID:   stack.IDMain,
				CurrentAction: action.Action{
					ID: action.IDStart,
				},
				StackMap:        responseStackMap,
				ForwardStackID:  stack.IDEmpty,
				ForwardActionID: action.IDEmpty,
				ExecuteCount:    0,
				ExecutedActions: []action.Action{},
			}
			responseActiveflow := expectActiveflow

			mockUtil.EXPECT().UUIDCreate().Return(resUUID)
			mockReq.EXPECT().FlowV1FlowGet(ctx, flowID).Return(responseFlow, nil)
			mockStack.EXPECT().Create(responseFlow.Actions).Return(responseStackMap)
			mockDB.EXPECT().ActiveflowCreate(ctx, expectActiveflow).Return(nil)
			mockDB.EXPECT().ActiveflowGet(ctx, expectActiveflow.ID).Return(responseActiveflow, nil)
			mockVariable.EXPECT().Create(ctx, responseActiveflow.ID, gomock.Any()).Return(&variable.Variable{}, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, responseActiveflow.CustomerID, activeflow.EventTypeActiveflowCreated, responseActiveflow)

			res, err := h.Create(ctx, uuid.Nil, customerID, activeflow.ReferenceTypeCall, referenceID, uuid.Nil, flowID, tt.override, nil, "", activeflow.WebhookMethodNone)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res.OnCompleteFlowID, tt.expectOnComplete) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectOnComplete, res.OnCompleteFlowID)
			}
		})
	}
}
