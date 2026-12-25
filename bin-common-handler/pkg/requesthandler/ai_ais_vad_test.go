package requesthandler

import (
	"context"
	"strings"
	"testing"

	"github.com/gofrs/uuid"

	amai "monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-common-handler/models/sock"
)

// Test_AIV1AI_vadFields verifies that the VAD settings reach the ai-manager request.
func Test_AIV1AI_vadFields(t *testing.T) {
	confidence := 0.5
	vad := &amai.VADConfig{Confidence: &confidence}

	calls := map[string]func(h *requestHandler){
		"create": func(h *requestHandler) {
			_, _ = h.AIV1AICreate(context.Background(), uuid.Nil, "n", "d", amai.TypeNone, "openai.gpt-5", nil, "", "", nil, uuid.Nil, "", "", "", "", "", nil, nil, false, vad, true)
		},
		"update": func(h *requestHandler) {
			_, _ = h.AIV1AIUpdate(context.Background(), uuid.Nil, "n", "d", amai.TypeNone, "openai.gpt-5", nil, nil, "", nil, uuid.Nil, "", "", "", "", "", nil, nil, false, vad, true)
		},
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			fs := &errPathSock{res: &sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{}`)}}
			call(&requestHandler{sock: fs})

			if fs.lastReq == nil {
				t.Fatalf("no request was sent")
			}
			for _, want := range []string{`"vad_config":{"confidence":0.5}`, `"smart_turn_enabled":true`} {
				if !strings.Contains(string(fs.lastReq.Data), want) {
					t.Errorf("data: %s, want: %s", fs.lastReq.Data, want)
				}
			}
		})
	}
}
