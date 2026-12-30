package activeflowhandler

import (
	"testing"

	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/stack"
)

func Test_stackChain(t *testing.T) {
	queueID := uuid.Must(uuid.NewV4())
	stackMap := map[uuid.UUID]*stack.Stack{
		stack.IDMain: {ID: stack.IDMain},
		queueID:      {ID: queueID, ReturnStackID: stack.IDMain, Actions: []action.Action{{ID: queueID, Type: action.TypeSleep}}},
	}

	// a deeply nested wait flow.
	deepest := queueID
	for i := 0; i < 150; i++ {
		id := uuid.Must(uuid.NewV4())
		stackMap[id] = &stack.Stack{ID: id, ReturnStackID: deepest}
		deepest = id
	}
	if res, ok := queueStackID(stackMap, deepest); !ok || res != queueID {
		t.Errorf("Wrong match. the queue stack must be found. res: %s, ok: %v", res, ok)
	}

	// a broken chain which points to itself ends.
	loopID := uuid.Must(uuid.NewV4())
	stackMap[loopID] = &stack.Stack{ID: loopID, ReturnStackID: loopID}
	if res := stackChain(stackMap, loopID); len(res) != 1 {
		t.Errorf("Wrong match. chain: %v", res)
	}
}
