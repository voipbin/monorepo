package activeflowhandler

import (
	stderrors "errors"

	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/stack"
)

// A queue stack is the stack a queuecall pushes while the call is in the queue. It is recognized by its
// sleep action, whose id is the stack id (the queuecall id). Other stacks have random ids, so a flow
// author can not create one.

const (
	// maxQueueExecutedActions bounds the executed action history while the call waits in a queue.
	maxQueueExecutedActions = 100

	// maxQueueStackDepth is how deep a wait flow may nest and still be exempt from the execution limit.
	// A wait flow which fetches itself grows the stack on every round, so it counts again beyond this depth.
	maxQueueStackDepth = 100
)

// errCurrentActionMismatch marks a stale action next request which must not stop the activeflow.
var errCurrentActionMismatch = stderrors.New("stale current action id")

// queueExemptActionTypes are the actions which have no effect outside of the call itself. Running them
// while waiting in a queue does not count toward the execution limit.
var queueExemptActionTypes = map[action.Type]bool{
	action.TypeAnswer:              true,
	action.TypeBeep:                true,
	action.TypeBranch:              true,
	action.TypeConditionCallDigits: true,
	action.TypeConditionCallStatus: true,
	action.TypeConditionDatetime:   true,
	action.TypeConditionVariable:   true,
	action.TypeDigitsReceive:       true,
	action.TypeEmpty:               true,
	action.TypeFetchFlow:           true,
	action.TypeGoto:                true,
	action.TypePlay:                true,
	action.TypeSleep:               true,
	action.TypeTalk:                true,
	action.TypeVariableSet:         true,
}

// stackChain returns the stack ids from the given stack up to the main stack.
func stackChain(stackMap map[uuid.UUID]*stack.Stack, stackID uuid.UUID) []uuid.UUID {
	res := []uuid.UUID{}
	seen := map[uuid.UUID]bool{}
	for !seen[stackID] {
		// a wait flow fetching itself makes a long chain. it must be walked up to the queue stack.
		s, ok := stackMap[stackID]
		if !ok || s == nil {
			break
		}
		seen[stackID] = true
		res = append(res, stackID)
		stackID = s.ReturnStackID
	}

	return res
}

func isQueueStack(stackID uuid.UUID, s *stack.Stack) bool {
	if s == nil || stackID == stack.IDMain {
		return false
	}

	for _, a := range s.Actions {
		if a.Type == action.TypeSleep && a.ID == stackID {
			return true
		}
	}

	return false
}

// queueStackID returns the queue stack the given stack belongs to.
func queueStackID(stackMap map[uuid.UUID]*stack.Stack, stackID uuid.UUID) (uuid.UUID, bool) {
	for _, id := range stackChain(stackMap, stackID) {
		if isQueueStack(id, stackMap[id]) {
			return id, true
		}
	}

	return uuid.Nil, false
}

// isQueueAction returns true if the given action belongs to a queue stack or to one of its sub stacks.
func isQueueAction(stackMap map[uuid.UUID]*stack.Stack, actionID uuid.UUID) bool {
	for stackID, s := range stackMap {
		if _, ok := queueStackID(stackMap, stackID); !ok {
			continue
		}

		for _, a := range s.Actions {
			if a.ID == actionID {
				return true
			}
		}
	}

	return false
}

// pruneQueueSubStacks deletes the sub stacks of the queue stack the current position is in which are not
// needed to return anymore. Without it, every round of the wait flow leaves one stack behind.
func pruneQueueSubStacks(af *activeflow.Activeflow) {
	queueID, ok := queueStackID(af.StackMap, af.CurrentStackID)
	if !ok {
		return
	}

	keep := map[uuid.UUID]bool{}
	for _, id := range stackChain(af.StackMap, af.CurrentStackID) {
		keep[id] = true
	}

	obsolete := []uuid.UUID{}
	for stackID := range af.StackMap {
		if id, inQueue := queueStackID(af.StackMap, stackID); inQueue && id == queueID && !keep[stackID] {
			obsolete = append(obsolete, stackID)
		}
	}

	for _, stackID := range obsolete {
		delete(af.StackMap, stackID)
	}
}
