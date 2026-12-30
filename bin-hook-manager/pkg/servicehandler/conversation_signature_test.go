package servicehandler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/requesthandler"
	hmhook "monorepo/bin-hook-manager/models/hook"
)

func Test_Conversation_signature(t *testing.T) {
	// whitespace, a newline and non ascii characters: the signature covers the exact bytes.
	body := []byte("{ \"events\": [],\n  \"destination\": \"\u3053\u3093\u306b\u3061\u306f\" }\n")

	tests := []struct {
		name    string
		headers map[string]string
		expect  string
	}{
		{"meta header", map[string]string{"X-Hub-Signature-256": "sha256=abc"}, "sha256=abc"},
		{"line header", map[string]string{"X-Line-Signature": "bGluZQ=="}, "bGluZQ=="},
		{"line header in lower case", map[string]string{"x-line-signature": "bGluZQ=="}, "bGluZQ=="},
		{"both headers", map[string]string{"X-Hub-Signature-256": "sha256=abc", "X-Line-Signature": "bGluZQ=="}, "sha256=abc"},
		{"empty meta header", map[string]string{"X-Hub-Signature-256": "", "X-Line-Signature": "bGluZQ=="}, "bGluZQ=="},
		{"no header", map[string]string{}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := serviceHandler{reqHandler: mockReq}
			ctx := context.Background()

			r, _ := http.NewRequest(http.MethodPost, "http://hook.voipbin.net/v1.0/conversation/accounts/id", bytes.NewReader(body))
			for k, v := range tt.headers {
				r.Header.Set(k, v)
			}

			mockReq.EXPECT().ConversationV1Hook(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, hm *hmhook.Hook) error {
				// the request travels to the conversation service as JSON.
				data, err := json.Marshal(hm)
				if err != nil {
					t.Fatalf("Could not marshal. err: %v", err)
				}
				res := hmhook.Hook{}
				if errUnmarshal := json.Unmarshal(data, &res); errUnmarshal != nil {
					t.Fatalf("Could not unmarshal. err: %v", errUnmarshal)
				}

				if !bytes.Equal(res.ReceivedData, body) {
					t.Errorf("Wrong data. expect: %q, got: %q", body, res.ReceivedData)
				}
				if res.ReceivedSignature != tt.expect {
					t.Errorf("Wrong signature. expect: %q, got: %q", tt.expect, res.ReceivedSignature)
				}
				return nil
			})

			if _, err := h.Conversation(ctx, r); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}
