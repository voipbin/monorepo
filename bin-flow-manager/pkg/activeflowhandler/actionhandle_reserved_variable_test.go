package activeflowhandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/stackmaphandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

var reservedTestKeys = []string{
	"voipbin.poppy.decision",
	"VOIPBIN.POPPY.decision",
	"VoIPBin.Poppy.x",
	"  voipbin.poppy.x",
	"voipbin.poppy.x  ",
	"\tvoipbin.poppy.x\n",
}

func newReservedTestActiveflow(actionType action.Type, option map[string]any) *activeflow.Activeflow {
	return &activeflow.Activeflow{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("5f0a3b2c-7a10-4d0e-9a55-1c0f4f1a0001"),
			CustomerID: uuid.FromStringOrNil("5f0a3b2c-7a10-4d0e-9a55-1c0f4f1a0002"),
		},
		CurrentStackID: stack.IDMain,
		CurrentAction: action.Action{
			ID:     uuid.FromStringOrNil("5f0a3b2c-7a10-4d0e-9a55-1c0f4f1a0003"),
			Type:   actionType,
			Option: option,
		},
	}
}

// Test_actionHandleVariableSet_reservedKey runs the action with the real variable handler. The
// database mock has no expectation, so any read or write of the variable fails the test.
func Test_actionHandleVariableSet_reservedKey(t *testing.T) {
	for _, key := range reservedTestKeys {
		t.Run(key, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			h := &activeflowHandler{
				db:              mockDB,
				variableHandler: variablehandler.NewVariableHandler(mockDB, requesthandler.NewMockRequestHandler(mc)),
			}

			af := newReservedTestActiveflow(action.TypeVariableSet, map[string]any{"key": key, "value": "granted"})
			if err := h.actionHandleVariableSet(context.Background(), af); err != nil {
				t.Errorf("The flow must go on. got: %v", err)
			}
		})
	}
}

// Test_actionHandleVariableSet_otherVoipbinKey checks that the other system keys are not blocked.
func Test_actionHandleVariableSet_otherVoipbinKey(t *testing.T) {
	tests := []string{"voipbin.conversation.self.name", "voipbin.poppy", "poppy.voipbin.x", "voipbin.poppyx.y"}
	for _, key := range tests {
		t.Run(key, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			h := &activeflowHandler{
				db:              mockDB,
				variableHandler: variablehandler.NewVariableHandler(mockDB, requesthandler.NewMockRequestHandler(mc)),
			}

			af := newReservedTestActiveflow(action.TypeVariableSet, map[string]any{"key": key, "value": "v"})
			cur := &variable.Variable{ID: af.ID, Variables: map[string]string{}}
			mockDB.EXPECT().VariableGet(gomock.Any(), af.ID).Return(cur, nil)
			mockDB.EXPECT().VariableUpdate(gomock.Any(), &variable.Variable{ID: af.ID, Variables: map[string]string{key: "v"}}).Return(nil)

			if err := h.actionHandleVariableSet(context.Background(), af); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

// Test_actionHandleBranch_reservedVariable runs the branch action whose variable option is a reserved
// key: the value is read and the branch goes on, but the reset of the variable is not written.
func Test_actionHandleBranch_reservedVariable(t *testing.T) {
	targetID := uuid.FromStringOrNil("5f0a3b2c-7a10-4d0e-9a55-1c0f4f1a0004")
	targetStackID := uuid.FromStringOrNil("5f0a3b2c-7a10-4d0e-9a55-1c0f4f1a0005")

	for _, key := range reservedTestKeys {
		t.Run(key, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockStack := stackmaphandler.NewMockStackmapHandler(mc)
			h := &activeflowHandler{
				db:              mockDB,
				stackmapHandler: mockStack,
				variableHandler: variablehandler.NewVariableHandler(mockDB, requesthandler.NewMockRequestHandler(mc)),
			}

			af := newReservedTestActiveflow(action.TypeBranch, map[string]any{
				"variable":          key,
				"default_target_id": targetID.String(),
			})

			// the variable is read; there is no VariableUpdate expectation, so a reset write fails the test.
			mockDB.EXPECT().VariableGet(gomock.Any(), af.ID).Return(&variable.Variable{ID: af.ID, Variables: map[string]string{key: "granted"}}, nil)
			mockStack.EXPECT().GetAction(af.StackMap, af.CurrentStackID, targetID, false).Return(targetStackID, &action.Action{ID: targetID}, nil)
			mockDB.EXPECT().ActiveflowUpdate(gomock.Any(), af.ID, gomock.Any()).Return(nil)

			if err := h.actionHandleBranch(context.Background(), af); err != nil {
				t.Errorf("The branch must go on. got: %v", err)
			}
		})
	}
}
