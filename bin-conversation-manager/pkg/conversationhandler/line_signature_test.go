package conversationhandler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/gofrs/uuid"
	"github.com/line/line-bot-sdk-go/v7/linebot"
	"github.com/sirupsen/logrus"
	"go.uber.org/mock/gomock"

	"monorepo/bin-conversation-manager/internal/logtest"
	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/pkg/accounthandler"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
	"monorepo/bin-conversation-manager/pkg/linehandler"
)

func lineSignature(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))

	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// a text message of a user: an accepted one creates a conversation and a message and runs the flow.
const lineSignedBody = `{"events":[{"type":"message","source":{"type":"user","userId":"Usigned"},"message":{"type":"text","id":"100","text":"body-marker"}}]}`

func Test_Hook_lineSignatureRejected(t *testing.T) {
	const secret = "sentinel-channel-secret"

	changedBody := strings.Replace(lineSignedBody, "body-marker", "body-changed", 1)

	tests := []struct {
		name string

		accountSecret string
		body          string
		signature     string

		expectReason string
	}{
		{"no signature", secret, lineSignedBody, "", "the signature is missing"},
		{"not base64", secret, lineSignedBody, "%%%not-base64%%%", "the signature does not match"},
		{"signature of another secret", secret, lineSignedBody, lineSignature("another-secret", lineSignedBody), "the signature does not match"},
		{"body changed after signing", secret, changedBody, lineSignature(secret, lineSignedBody), "the signature does not match"},
		{"account without a secret", "", lineSignedBody, lineSignature("", lineSignedBody), "the channel secret is empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// the mocks without an expectation fail the test on any call: no conversation lookup or
			// create, no message create, no lock, no flow.
			mc := gomock.NewController(t)

			var apiCalls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				apiCalls.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer server.Close()

			req := requesthandler.NewMockRequestHandler(mc)
			db := dbhandler.NewMockDBHandler(mc)
			notify := notifyhandler.NewMockNotifyHandler(mc)
			accounts := accounthandler.NewMockAccountHandler(mc)

			ac := &account.Account{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("5f000000-0000-0000-0000-000000000001"),
					CustomerID: uuid.FromStringOrNil("5f000000-0000-0000-0000-000000000002"),
				},
				Type:   account.TypeLine,
				Secret: tt.accountSecret,
				Token:  "test-token",
			}
			accounts.EXPECT().Get(gomock.Any(), ac.ID).Return(ac, nil)

			line := linehandler.NewLineHandler(req, db, "", linebot.WithEndpointBase(server.URL))
			h := NewConversationHandler(db, notify, req, accounts, nil, line, nil, nil, nil)

			logs := logtest.Capture(t)
			err := h.Hook(context.Background(), "/v1.0/conversation/accounts/"+ac.ID.String(), http.MethodPost, tt.signature, []byte(tt.body))
			if err == nil {
				t.Errorf("Wrong match. expect: error, got: ok")
			}
			if n := apiCalls.Load(); n != 0 {
				t.Errorf("Wrong LINE API calls. expect: 0, got: %d", n)
			}

			warnings := 0
			for _, e := range logs.AllEntries() {
				if _, ok := e.Data["data"]; ok {
					t.Errorf("Wrong log field. the body is logged. message: %q", e.Message)
				}
				if e.Level != logrus.WarnLevel {
					continue
				}
				warnings++
				if e.Message != "Rejected the LINE webhook. reason: "+tt.expectReason {
					t.Errorf("Wrong warning. expect reason: %q, got: %q", tt.expectReason, e.Message)
				}
				if e.Data["account_id"] != ac.ID {
					t.Errorf("Wrong account_id. got: %v", e.Data["account_id"])
				}
			}
			if warnings != 1 {
				t.Errorf("Wrong warning count. expect: 1, got: %d", warnings)
			}

			sentinels := []string{tt.body}
			for _, s := range []string{tt.accountSecret, tt.signature} {
				if s != "" {
					sentinels = append(sentinels, s)
				}
			}
			logtest.AssertNoLeak(t, logs, sentinels...)
		})
	}
}

// Test_Hook_lineSignatureAccepted is the control of the rejected cases: the same body with a valid
// signature is stored and runs the flow.
func Test_Hook_lineSignatureAccepted(t *testing.T) {
	f := newLineFixture(t)

	uri := "/v1.0/conversation/accounts/" + f.ac.ID.String()
	if err := f.handler.Hook(context.Background(), uri, http.MethodPost, lineSignature(f.ac.Secret, lineSignedBody), []byte(lineSignedBody)); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	if len(f.store.conversations) != 1 || len(f.store.messages) != 1 || len(f.store.activeflows) != 1 {
		t.Errorf("Wrong match. expect: 1/1/1, got: %d/%d/%d", len(f.store.conversations), len(f.store.messages), len(f.store.activeflows))
	}
}
