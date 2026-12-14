package rabbitmqhandler

import (
	"sync"
	"testing"

	"github.com/sirupsen/logrus"
)

// logHook counts the Warn entries of the publisher watcher and records their fields.
type logHook struct {
	mu      sync.Mutex
	entries []*logrus.Entry
	prevLvl logrus.Level
	t       *testing.T
}

func newLogHook(t *testing.T) *logHook {
	h := &logHook{t: t, prevLvl: logrus.GetLevel()}
	logrus.SetLevel(logrus.DebugLevel)
	logrus.AddHook(h)
	return h
}

func (h *logHook) Levels() []logrus.Level { return logrus.AllLevels }
func (h *logHook) Fire(e *logrus.Entry) error {
	h.mu.Lock()
	h.entries = append(h.entries, e)
	h.mu.Unlock()
	return nil
}
func (h *logHook) restore() {
	logrus.SetLevel(h.prevLvl)
	// logrus has no RemoveHook for the standard logger: replace the hooks with none.
	logrus.StandardLogger().ReplaceHooks(make(logrus.LevelHooks))
}
func (h *logHook) warns() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, e := range h.entries {
		if e.Level == logrus.WarnLevel && e.Data["func"] == "publisherChannelWatch" {
			n++
		}
	}
	return n
}
func (h *logHook) sawField(k string, v interface{}) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.entries {
		if e.Data[k] == v {
			return true
		}
	}
	return false
}
