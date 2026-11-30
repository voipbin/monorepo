package servicehandler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/requesthandler"
)

// The webhook secret is in the path of a counseling-talk hook and the body holds customer messages,
// so neither may reach a log line of the service handler.
func Test_Conversation_noSecretInLogs(t *testing.T) {
	const secret = "SENTINELsecret0123456789"
	const body = "SENTINELbody"

	var buf bytes.Buffer
	std := logrus.StandardLogger()
	prevOut, prevLevel := std.Out, std.GetLevel()
	std.SetOutput(&buf)
	std.SetLevel(logrus.DebugLevel)
	defer func() {
		std.SetOutput(prevOut)
		std.SetLevel(prevLevel)
	}()

	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq}

	mockReq.EXPECT().ConversationV1Hook(gomock.Any(), gomock.Any()).Return(nil)

	req := httptest.NewRequest(http.MethodPost, "/v1.0/conversation/accounts/abc/"+secret+"/cstalk/message?hub.verify_token="+secret, strings.NewReader(body))
	if _, err := h.Conversation(context.Background(), req); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	logs := buf.String()
	if logs == "" {
		t.Fatalf("No log line was written, so the check would be vacuous.")
	}
	if strings.Contains(logs, secret) || strings.Contains(logs, body) {
		t.Errorf("The log carries the secret or the body: %s", logs)
	}
}
