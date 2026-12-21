package widget

import (
	"encoding/json"
	"strings"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

func Test_ConvertWebhookMessage_runMessageFlowAfterSessionFlow(t *testing.T) {
	for _, run := range []bool{true, false} {
		name := "false"
		expectJSON := `"run_message_flow_after_session_flow":false`
		if run {
			name = "true"
			expectJSON = `"run_message_flow_after_session_flow":true`
		}
		t.Run(name, func(t *testing.T) {
			w := &Widget{
				Identity:                       commonidentity.Identity{ID: uuid.FromStringOrNil("11111111-aaaa-bbbb-cccc-000000000001")},
				RunMessageFlowAfterSessionFlow: run,
			}

			res := w.ConvertWebhookMessage()
			if res.RunMessageFlowAfterSessionFlow != run {
				t.Errorf("Wrong match. expect: %v, got: %v", run, res.RunMessageFlowAfterSessionFlow)
			}

			data, err := json.Marshal(res)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !strings.Contains(string(data), expectJSON) {
				t.Errorf("Wrong match. expect to contain: %s, got: %s", expectJSON, data)
			}
		})
	}
}
