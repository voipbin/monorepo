package aicallhandler

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/message"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
)

func Test_toolHandleSetVariables_reservedKey(t *testing.T) {
	keys := []string{
		"voipbin.poppy.decision",
		"VOIPBIN.POPPY.decision",
		"VoIPBin.Poppy.x",
		"  voipbin.poppy.x",
		"voipbin.poppy.x\t",
	}

	c := &aicall.AIcall{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("7b1d4c10-3e55-4f0a-8c11-2a9d5e6f7001"),
			CustomerID: uuid.FromStringOrNil("7b1d4c10-3e55-4f0a-8c11-2a9d5e6f7002"),
		},
		ActiveflowID: uuid.FromStringOrNil("7b1d4c10-3e55-4f0a-8c11-2a9d5e6f7003"),
	}

	for _, key := range keys {
		for _, mixed := range []bool{false, true} {
			vars := map[string]string{key: "granted"}
			if mixed {
				vars["key1"] = "value1"
			}
			args, _ := json.Marshal(map[string]any{"variables": vars})

			t.Run(strings.TrimSpace(key), func(t *testing.T) {
				mc := gomock.NewController(t)
				defer mc.Finish()

				// the request handler mock has no expectation: any RPC fails the test.
				h := &aicallHandler{reqHandler: requesthandler.NewMockRequestHandler(mc)}

				tool := &message.ToolCall{
					ID:   "7b1d4c10-3e55-4f0a-8c11-2a9d5e6f7004",
					Type: message.ToolTypeFunction,
					Function: message.FunctionCall{
						Name:      message.FunctionCallNameSetVariables,
						Arguments: string(args),
					},
				}

				res := h.toolHandleSetVariables(context.Background(), c, tool)
				if res.Result != "failed" || !strings.Contains(res.Message, "reserved variable key is not allowed") {
					t.Errorf("Wrong match. got: %v", res)
				}
			})
		}
	}
}

func Test_toolHandleSetVariables_otherSystemKey(t *testing.T) {
	c := &aicall.AIcall{
		Identity:     commonidentity.Identity{ID: uuid.FromStringOrNil("7b1d4c10-3e55-4f0a-8c11-2a9d5e6f7011")},
		ActiveflowID: uuid.FromStringOrNil("7b1d4c10-3e55-4f0a-8c11-2a9d5e6f7013"),
	}

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &aicallHandler{reqHandler: mockReq}

	expected := map[string]string{"voipbin.conversation.self.name": "n", "voipbin.poppy": "p", "x.voipbin.poppy.y": "q"}
	mockReq.EXPECT().FlowV1VariableSetVariable(gomock.Any(), c.ActiveflowID, expected).Return(nil)

	tool := &message.ToolCall{
		ID:   "7b1d4c10-3e55-4f0a-8c11-2a9d5e6f7014",
		Type: message.ToolTypeFunction,
		Function: message.FunctionCall{
			Name:      message.FunctionCallNameSetVariables,
			Arguments: `{"variables":{"voipbin.conversation.self.name":"n","voipbin.poppy":"p","x.voipbin.poppy.y":"q"}}`,
		},
	}

	res := h.toolHandleSetVariables(context.Background(), c, tool)
	if res.Result != "success" {
		t.Errorf("Wrong match. got: %v", res)
	}
}

func Test_toolHandleSetVariables_reservedKeyText(t *testing.T) {
	c := &aicall.AIcall{
		Identity:     commonidentity.Identity{ID: uuid.FromStringOrNil("7b1d4c10-3e55-4f0a-8c11-2a9d5e6f7021")},
		ActiveflowID: uuid.FromStringOrNil("7b1d4c10-3e55-4f0a-8c11-2a9d5e6f7023"),
	}

	mc := gomock.NewController(t)
	defer mc.Finish()

	h := &aicallHandler{reqHandler: requesthandler.NewMockRequestHandler(mc)}

	for _, key := range []string{"voipbin.poppy.a\nb", "voipbin.poppy." + strings.Repeat("x", 300)} {
		args, _ := json.Marshal(map[string]any{"variables": map[string]string{key: "v"}})
		tool := &message.ToolCall{
			ID:       "7b1d4c10-3e55-4f0a-8c11-2a9d5e6f7024",
			Type:     message.ToolTypeFunction,
			Function: message.FunctionCall{Name: message.FunctionCallNameSetVariables, Arguments: string(args)},
		}

		res := h.toolHandleSetVariables(context.Background(), c, tool)
		if res.Result != "failed" || strings.Contains(res.Message, "\n") || len(res.Message) > 200 {
			t.Errorf("Wrong match. the key must be quoted and truncated. got: %q", res.Message)
		}
		if key == "voipbin.poppy."+strings.Repeat("x", 300) && !strings.Contains(res.Message, `"`+key[:128]+`"`) {
			t.Errorf("Wrong match. the key must be cut at exactly 128 bytes. got: %q", res.Message)
		}
	}
}
