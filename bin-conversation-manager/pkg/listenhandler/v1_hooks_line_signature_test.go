package listenhandler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	hmhook "monorepo/bin-hook-manager/models/hook"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"go.uber.org/mock/gomock"

	"monorepo/bin-conversation-manager/internal/logtest"
	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/pkg/accounthandler"
	"monorepo/bin-conversation-manager/pkg/conversationhandler"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
	"monorepo/bin-conversation-manager/pkg/linehandler"
)

// Test_processV1HooksPost_lineSignature sends the request that hook-manager builds through the real
// conversation and LINE handlers: the signature still matches the body after the JSON round trip,
// and a rejected webhook is answered 200 too.
func Test_processV1HooksPost_lineSignature(t *testing.T) {
	const secret = "sentinel-channel-secret"
	// whitespace, a newline and non ascii characters: the signature covers the exact bytes.
	body := []byte("{ \"events\": [],\n  \"destination\": \"\u3053\u3093\u306b\u3061\u306f-body-marker\" }\n")

	sign := func(key string) string {
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write(body)

		return base64.StdEncoding.EncodeToString(mac.Sum(nil))
	}

	tests := []struct {
		name      string
		signature string

		expectWarnings int
	}{
		{"valid signature", sign(secret), 0},
		{"wrong signature", sign("another-secret"), 1},
		{"no signature", "", 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)

			ac := &account.Account{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("5f000000-0000-0000-0000-000000000001"),
				},
				Type:   account.TypeLine,
				Secret: secret,
			}

			req := requesthandler.NewMockRequestHandler(mc)
			db := dbhandler.NewMockDBHandler(mc)
			notify := notifyhandler.NewMockNotifyHandler(mc)
			accounts := accounthandler.NewMockAccountHandler(mc)
			accounts.EXPECT().Get(gomock.Any(), ac.ID).Return(ac, nil)

			h := &listenHandler{
				conversationHandler: conversationhandler.NewConversationHandler(db, notify, req, accounts, nil, linehandler.NewLineHandler(req, db, ""), nil, nil, nil),
			}

			data, err := json.Marshal(&hmhook.Hook{
				ReceivedURI:       "/v1.0/conversation/accounts/" + ac.ID.String(),
				ReceivedMethod:    "POST",
				ReceivedData:      body,
				ReceivedSignature: tt.signature,
			})
			if err != nil {
				t.Fatalf("Could not marshal. err: %v", err)
			}

			logs := logtest.Capture(t)
			res, err := h.processRequest(&sock.Request{
				URI:      "/v1/hooks",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     data,
			})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != 200 {
				t.Errorf("Wrong status. expect: 200, got: %d", res.StatusCode)
			}

			warnings := 0
			for _, e := range logs.AllEntries() {
				if e.Level == logrus.WarnLevel {
					warnings++
				}
				if tt.expectWarnings == 0 && e.Level <= logrus.ErrorLevel {
					t.Errorf("Wrong match. expect no error log, got: %q", e.Message)
				}
			}
			if warnings != tt.expectWarnings {
				t.Errorf("Wrong warning count. expect: %d, got: %d", tt.expectWarnings, warnings)
			}

			if tt.expectWarnings > 0 {
				sentinels := []string{string(body), secret}
				if tt.signature != "" {
					sentinels = append(sentinels, tt.signature)
				}
				logtest.AssertNoLeak(t, logs, sentinels...)
			}
		})
	}
}
