package activeflowhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/flow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/pkg/actionhandler"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/stackmaphandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

// Test_actionHandleGotoLoopCount runs the real execute loop and the real stackmap
// handler, with a JSON round trip on every activeflow read and write, so that the
// goto's remaining loop count is checked the way it is persisted.
func Test_actionHandleGotoLoopCount(t *testing.T) {

	var (
		idBody    = uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000001")
		idGoto    = uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000002")
		idMid     = uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000003")
		idGoto2   = uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000004")
		idTail    = uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000005")
		idFetch   = uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000006")
		idSkipped = uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000007")
		idFlow    = uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000008")
		idCust    = uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000009")
	)
	names := map[uuid.UUID]string{
		idBody:    "body",
		idGoto:    "goto",
		idMid:     "mid",
		idGoto2:   "goto2",
		idTail:    "tail",
		idFetch:   "fetch",
		idSkipped: "skipped",
	}

	empty := func(id uuid.UUID) action.Action {
		return action.Action{ID: id, Type: action.TypeEmpty}
	}
	gotoBody := func(id uuid.UUID, loopCount any) action.Action {
		option := map[string]any{"target_id": idBody.String()}
		if loopCount != nil {
			option["loop_count"] = loopCount
		}
		return action.Action{ID: id, Type: action.TypeGoto, Option: option}
	}
	simple := func(loopCount any) []action.Action {
		return []action.Action{empty(idBody), gotoBody(idGoto, loopCount), empty(idTail)}
	}

	gotoNext := gotoBody(idGoto, 2)
	gotoNext.NextID = idTail

	gotoVariable := gotoBody(idGoto, 1)
	gotoVariable.Option["target_id"] = "${goto.target}"

	gotoExtra := gotoBody(idGoto, 1)
	gotoExtra.Option["extra"] = "keep"

	loaded := []action.Action{empty(idBody), gotoBody(idGoto, 2)}

	tests := []struct {
		name string

		actions []action.Action
		fetched []action.Action // actions returned by the fetch or fetch_flow action

		expectExecuted []string // executed actions, a goto as name:loop_count
		expectStored   map[string]any
	}{
		{
			name:    "loop count 1",
			actions: simple(1),

			expectExecuted: []string{"body", "goto:1", "body", "goto:0", "tail"},
			expectStored:   map[string]any{"target_id": idBody.String(), "loop_count": 0},
		},
		{
			name:    "loop count 2",
			actions: simple(2),

			expectExecuted: []string{"body", "goto:2", "body", "goto:1", "body", "goto:0", "tail"},
			expectStored:   map[string]any{"target_id": idBody.String(), "loop_count": 0},
		},
		{
			name:    "loop count 3",
			actions: simple(3),

			expectExecuted: []string{"body", "goto:3", "body", "goto:2", "body", "goto:1", "body", "goto:0", "tail"},
			expectStored:   map[string]any{"target_id": idBody.String(), "loop_count": 0},
		},
		{
			name:    "no loop count",
			actions: simple(nil),

			expectExecuted: []string{"body", "goto:<nil>", "tail"},
			expectStored:   map[string]any{"target_id": idBody.String()},
		},
		{
			name:    "loop count 0",
			actions: simple(0),

			expectExecuted: []string{"body", "goto:0", "tail"},
			expectStored:   map[string]any{"target_id": idBody.String(), "loop_count": 0},
		},
		{
			name:    "negative loop count",
			actions: simple(-1),

			expectExecuted: []string{"body", "goto:-1", "tail"},
			expectStored:   map[string]any{"target_id": idBody.String(), "loop_count": -1},
		},
		{
			name:    "goto with next id goes there after the loops",
			actions: []action.Action{empty(idBody), gotoNext, empty(idSkipped), empty(idTail)},

			expectExecuted: []string{"body", "goto:2", "body", "goto:1", "body", "goto:0", "tail"},
			expectStored:   map[string]any{"target_id": idBody.String(), "loop_count": 0},
		},
		{
			name:    "used up goto is skipped when reached again",
			actions: []action.Action{empty(idBody), gotoBody(idGoto, 1), empty(idMid), gotoBody(idGoto2, 1), empty(idTail)},

			expectExecuted: []string{"body", "goto:1", "body", "goto:0", "mid", "goto2:1", "body", "goto:0", "mid", "goto2:0", "tail"},
			expectStored:   map[string]any{"target_id": idBody.String(), "loop_count": 0},
		},
		{
			name:    "goto in fetched actions",
			actions: []action.Action{{ID: idFetch, Type: action.TypeFetch}, empty(idTail)},
			fetched: loaded,

			expectExecuted: []string{"fetch", "body", "goto:2", "body", "goto:1", "body", "goto:0", "tail"},
			expectStored:   map[string]any{"target_id": idBody.String(), "loop_count": 0},
		},
		{
			name: "goto in actions of a fetched flow",
			actions: []action.Action{
				{ID: idFetch, Type: action.TypeFetchFlow, Option: map[string]any{"flow_id": idFlow.String()}},
				empty(idTail),
			},
			fetched: loaded,

			expectExecuted: []string{"fetch", "body", "goto:2", "body", "goto:1", "body", "goto:0", "tail"},
			expectStored:   map[string]any{"target_id": idBody.String(), "loop_count": 0},
		},
		{
			name:    "substituted target id is stored",
			actions: []action.Action{empty(idBody), gotoVariable, empty(idTail)},

			expectExecuted: []string{"body", "goto:1", "body", "goto:0", "tail"},
			expectStored:   map[string]any{"target_id": idBody.String(), "loop_count": 0},
		},
		{
			name:    "unknown option key is kept",
			actions: []action.Action{empty(idBody), gotoExtra, empty(idTail)},

			expectExecuted: []string{"body", "goto:1", "body", "goto:0", "tail"},
			expectStored:   map[string]any{"target_id": idBody.String(), "loop_count": 0, "extra": "keep"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockVariable := variablehandler.NewMockVariableHandler(mc)
			mockAction := actionhandler.NewMockActionHandler(mc)

			h := &activeflowHandler{
				db:              mockDB,
				reqHandler:      mockReq,
				notifyHandler:   mockNotify,
				variableHandler: mockVariable,
				actionHandler:   mockAction,
				stackmapHandler: stackmaphandler.NewStackmapHandler(),
			}

			ctx := context.Background()
			id := uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000010")

			// stored is the persisted activeflow.
			var stored []byte
			save := func(af *activeflow.Activeflow) {
				tmp, err := json.Marshal(af)
				if err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
				stored = tmp
			}
			load := func() *activeflow.Activeflow {
				res := &activeflow.Activeflow{}
				if err := json.Unmarshal(stored, res); err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
				return res
			}
			save(&activeflow.Activeflow{
				Identity: commonidentity.Identity{
					ID:         id,
					CustomerID: idCust,
				},
				ReferenceType:  activeflow.ReferenceTypeCall,
				Status:         activeflow.StatusRunning,
				CurrentStackID: stack.IDMain,
				CurrentAction:  action.Action{ID: action.IDStart},
				StackMap: map[uuid.UUID]*stack.Stack{
					stack.IDMain: {ID: stack.IDMain, Actions: tt.actions},
				},
			})

			get := func(context.Context, uuid.UUID) (*activeflow.Activeflow, error) { return load(), nil }
			mockDB.EXPECT().ActiveflowGet(gomock.Any(), id).DoAndReturn(get).AnyTimes()
			mockDB.EXPECT().ActiveflowGetWithLock(gomock.Any(), id).DoAndReturn(get).AnyTimes()
			mockDB.EXPECT().ActiveflowReleaseLock(gomock.Any(), id).Return(nil).AnyTimes()
			mockDB.EXPECT().ActiveflowUpdate(gomock.Any(), id, gomock.Any()).DoAndReturn(
				func(_ context.Context, _ uuid.UUID, fields map[activeflow.Field]any) error {
					af := load()
					for k, v := range fields {
						switch k {
						case activeflow.FieldStatus:
							af.Status = v.(activeflow.Status)
						case activeflow.FieldCurrentStackID:
							af.CurrentStackID = v.(uuid.UUID)
						case activeflow.FieldCurrentAction:
							af.CurrentAction = v.(action.Action)
						case activeflow.FieldForwardStackID:
							af.ForwardStackID = v.(uuid.UUID)
						case activeflow.FieldForwardActionID:
							af.ForwardActionID = v.(uuid.UUID)
						case activeflow.FieldExecuteCount:
							af.ExecuteCount = v.(uint64)
						case activeflow.FieldStackMap:
							af.StackMap = v.(map[uuid.UUID]*stack.Stack)
						case activeflow.FieldExecutedActions:
							af.ExecutedActions = v.([]action.Action)
						default:
							t.Errorf("Wrong match. unexpected update field: %v", k)
						}
					}
					save(af)
					return nil
				}).AnyTimes()
			mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
			mockVariable.EXPECT().Get(gomock.Any(), id).Return(&variable.Variable{}, nil).AnyTimes()
			mockVariable.EXPECT().SubstituteOption(gomock.Any(), gomock.Any(), gomock.Any()).Do(
				func(_ context.Context, option map[string]any, _ *variable.Variable) {
					if option["target_id"] == "${goto.target}" {
						option["target_id"] = idBody.String()
					}
				}).AnyTimes()
			mockAction.EXPECT().ActionFetchGet(gomock.Any(), gomock.Any(), id, gomock.Any()).Return(tt.fetched, nil).AnyTimes()
			mockReq.EXPECT().FlowV1FlowGet(gomock.Any(), idFlow).Return(&flow.Flow{
				Identity: commonidentity.Identity{ID: idFlow, CustomerID: idCust},
				Actions:  tt.fetched,
			}, nil).AnyTimes()

			if err := h.Execute(ctx, id); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			res := load()
			if len(res.ExecutedActions) == 0 {
				t.Errorf("Wrong match. expect: executed actions, got: none")
				return
			}

			// the first executed action is the start mark, and the finish action stays current.
			executed := []string{}
			for _, a := range res.ExecutedActions[1:] {
				name := names[a.ID]
				if a.Type == action.TypeGoto {
					name = fmt.Sprintf("%s:%v", name, a.Option["loop_count"])
				}
				executed = append(executed, name)
			}
			if !reflect.DeepEqual(executed, tt.expectExecuted) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectExecuted, executed)
			}

			var option map[string]any
			for _, s := range res.StackMap {
				for _, a := range s.Actions {
					if a.ID == idGoto {
						option = a.Option
					}
				}
			}
			// compare as text: the stored numbers are float64 after the round trip.
			if fmt.Sprint(option) != fmt.Sprint(tt.expectStored) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectStored, option)
			}
		})
	}
}
