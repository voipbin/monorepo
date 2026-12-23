package poppyhandler

import (
	"testing"

	"monorepo/bin-conversation-manager/pkg/poppymetrics/metricstest"
)

func messageDelta(t *testing.T, role, author string) func() float64 {
	return metricstest.Delta(t, "conversation_manager_poppy_message_total", map[string]string{"role": role, "author": author})
}

func conversationDelta(t *testing.T, kind string) func() float64 {
	return metricstest.Delta(t, "conversation_manager_poppy_conversation_total", map[string]string{"kind": kind})
}

// expectCounted checks how much the conversation and user message metrics grew.
func expectCounted(t *testing.T, delta func() float64, want float64) {
	t.Helper()
	if got := delta(); got != want {
		t.Errorf("Wrong match. metric: expect: %v, got: %v", want, got)
	}
}
