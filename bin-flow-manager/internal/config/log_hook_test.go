package config

import (
	"testing"

	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/pkg/logredact"
)

// Test_initLog_hook checks that the log setup of the service installs the redaction hook. The log
// level stays as it was (debug).
func Test_initLog_hook(t *testing.T) {
	std := logrus.StandardLogger()
	oldHooks := std.ReplaceHooks(make(logrus.LevelHooks))
	oldLevel, oldFormatter := std.GetLevel(), std.Formatter
	t.Cleanup(func() {
		std.ReplaceHooks(oldHooks)
		std.SetLevel(oldLevel)
		std.SetFormatter(oldFormatter)
	})

	initLog()

	if std.GetLevel() != logrus.DebugLevel {
		t.Errorf("Wrong match. expect: %v, got: %v", logrus.DebugLevel, std.GetLevel())
	}
	for _, level := range logrus.AllLevels {
		found := false
		for _, h := range std.Hooks[level] {
			if _, ok := h.(*logredact.Hook); ok {
				found = true
			}
		}
		if !found {
			t.Errorf("Wrong match. expect: the redaction hook at level %v", level)
		}
	}
}
