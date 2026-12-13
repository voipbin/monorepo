package groupcallhandler

import (
	"context"
	"fmt"
	"strings"
	"testing"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	gomock "go.uber.org/mock/gomock"
)

// captureLogs hooks the global logger for the test and returns the hook. The level is set to debug so that every
// entry is received. It must not be used by a parallel test.
func captureLogs(t *testing.T) *logtest.Hook {
	hook := logtest.NewGlobal()
	oldLevel := logrus.GetLevel()
	logrus.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() {
		logrus.SetLevel(oldLevel)
		logrus.StandardLogger().ReplaceHooks(make(logrus.LevelHooks))
	})
	return hook
}

// countLevel returns the number of the captured entries of the given level.
func countLevel(hook *logtest.Hook, level logrus.Level) int {
	n := 0
	for _, e := range hook.AllEntries() {
		if e.Level == level {
			n++
		}
	}
	return n
}

// countMessage returns the number of the captured entries of the given level that contain the given text.
func countMessage(hook *logtest.Hook, level logrus.Level, text string) int {
	n := 0
	for _, e := range hook.AllEntries() {
		if e.Level == level && strings.Contains(e.Message, text) {
			n++
		}
	}
	return n
}

func Test_isNotFoundErr(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		expect bool
	}{
		{"nil", nil, false},
		{"legacy sentinel", requesthandler.ErrNotFound, true},
		{"wrapped legacy sentinel", errors.Wrap(requesthandler.ErrNotFound, "wrapped"), true},
		{"typed not found", cerrors.NotFound(commonoutline.ServiceNameAgentManager, "AGENT_NOT_FOUND", "not found"), true},
		{"typed other status", cerrors.Internal(commonoutline.ServiceNameAgentManager, "INTERNAL", "boom"), false},
		{"timeout", fmt.Errorf("request timeout"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isNotFoundErr(tt.err); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

func Test_getAddressOwner_logLevel(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		expectError int
		expectDebug int
	}{
		{"legacy not found", requesthandler.ErrNotFound, 0, 1},
		{"typed not found", cerrors.NotFound(commonoutline.ServiceNameAgentManager, "AGENT_NOT_FOUND", "not found"), 0, 1},
		{"other error", fmt.Errorf("request timeout"), 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)
			hook := captureLogs(t)
			ctx := context.Background()

			m.req.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(ctx, gomock.Any(), covCustomer, gomock.Any()).Return(nil, tt.err)

			ot, id, err := h.getAddressOwner(ctx, covCustomer, &covTel)
			if err != nil || ot != commonidentity.OwnerTypeNone || id != uuid.Nil {
				t.Errorf("Wrong match. the return value must not change. got: %v, %v, %v", ot, id, err)
			}
			if n := countLevel(hook, logrus.ErrorLevel); n != tt.expectError {
				t.Errorf("Wrong error log count. expect: %d, got: %d", tt.expectError, n)
			}
			if n := countMessage(hook, logrus.DebugLevel, "The address has no agent owner"); n != tt.expectDebug {
				t.Errorf("Wrong debug log count. expect: %d, got: %d", tt.expectDebug, n)
			}
		})
	}
}
