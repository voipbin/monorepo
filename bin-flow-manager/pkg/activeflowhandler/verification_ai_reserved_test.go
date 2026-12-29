package activeflowhandler

import (
	"context"
	"testing"

	"go.uber.org/mock/gomock"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

var verificationReservedKeys = []string{"verify.state", "verify.phone_number", "VERIFY.email", " verify.expire_at"}

func Test_sanitizeInitialVariables_verificationKeys(t *testing.T) {
	h := &activeflowHandler{}
	for _, key := range verificationReservedKeys {
		res := h.sanitizeInitialVariables(map[string]string{key: "verified", "verification_note": "a"})
		if len(res) != 1 || res["verification_note"] != "a" {
			t.Errorf("key %q: %v", key, res)
		}
	}
}

func Test_actionHandleVariableSet_verificationKey(t *testing.T) {
	for _, key := range verificationReservedKeys {
		mc := gomock.NewController(t)
		h := &activeflowHandler{variableHandler: variablehandler.NewMockVariableHandler(mc)} // no write is expected
		af := newReservedTestActiveflow(action.TypeVariableSet, map[string]any{"key": key, "value": "verified"})
		if err := h.actionHandleVariableSet(context.Background(), af); err != nil {
			t.Errorf("the flow must go on. got: %v", err)
		}
	}
}
