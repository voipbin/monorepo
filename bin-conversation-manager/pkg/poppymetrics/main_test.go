package poppymetrics

import (
	"testing"

	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/poppymetrics/metricstest"
)

func Test_Message_author(t *testing.T) {
	for _, tt := range []struct {
		name   string
		author *poppy.Author
		expect string
	}{
		{"no author", nil, "agent"},
		{"agent", &poppy.Author{Type: poppy.AuthorTypeAgent}, "agent"},
		{"human", &poppy.Author{Type: poppy.AuthorTypeHuman}, "human"},
		{"anything else", &poppy.Author{Type: "other"}, "agent"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			delta := metricstest.Delta(t, "conversation_manager_poppy_message_total", map[string]string{"role": "user", "author": tt.expect})
			Message(poppy.RoleUser, tt.author)
			if got := delta(); got != 1 {
				t.Errorf("Wrong match. got: %v", got)
			}
		})
	}
}
