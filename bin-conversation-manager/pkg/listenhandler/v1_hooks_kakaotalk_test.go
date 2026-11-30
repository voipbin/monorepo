package listenhandler

import (
	"fmt"
	"net/http"
	"testing"

	pkgerrors "github.com/pkg/errors"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"monorepo/bin-conversation-manager/pkg/conversationhandler"
	"monorepo/bin-conversation-manager/pkg/kakaotalkhandler"
)

func Test_kakaotalkReasonPrefix(t *testing.T) {
	// the listen handler and the handler package share this prefix, so the value is pinned here.
	if kakaotalkhandler.ReasonPrefix != "KAKAOTALK_" {
		t.Errorf("The reason prefix changed. got: %s", kakaotalkhandler.ReasonPrefix)
	}
}

// Only a typed error of the KakaoTalk hook with the status unauthenticated or unavailable changes the answer.
// Every other error, including a typed one, keeps the answer 200 as before.
func Test_processV1HooksPost_kakaotalkAnswer(t *testing.T) {
	tests := []struct {
		name string

		hookErr error

		expectStatus int
		expectTyped  bool
	}{
		{"no error", nil, 200, false},
		{"unauthenticated", cerrors.Unauthenticated(commonoutline.ServiceNameConversationManager, kakaotalkhandler.ReasonWebhookUnauthenticated, "x"), http.StatusUnauthorized, true},
		{"unavailable", cerrors.Unavailable(commonoutline.ServiceNameConversationManager, kakaotalkhandler.ReasonWebhookFailed, "x"), http.StatusServiceUnavailable, true},
		{"unauthenticated wrapped", pkgerrors.Wrap(cerrors.Unauthenticated(commonoutline.ServiceNameConversationManager, kakaotalkhandler.ReasonWebhookUnauthenticated, "x"), "outer"), http.StatusUnauthorized, true},
		{"typed error with another prefix", cerrors.Unauthenticated(commonoutline.ServiceNameConversationManager, "OTHER_REASON", "x"), 200, false},
		{"typed not found with another prefix", cerrors.NotFound(commonoutline.ServiceNameConversationManager, "CONVERSATION_ACCOUNT_NOT_FOUND", "x"), 200, false},
		{"kakaotalk prefix with the invalid argument status", cerrors.InvalidArgument(commonoutline.ServiceNameConversationManager, kakaotalkhandler.ReasonAccountFieldInvalid, "x"), 200, false},
		{"kakaotalk prefix with the failed precondition status", cerrors.FailedPrecondition(commonoutline.ServiceNameConversationManager, kakaotalkhandler.ReasonSessionNotOpen, "x"), 200, false},
		{"untyped error", fmt.Errorf("boom"), 200, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			mockConversation := conversationhandler.NewMockConversationHandler(mc)
			h := &listenHandler{
				sockHandler:         mockSock,
				conversationHandler: mockConversation,
			}

			mockConversation.EXPECT().Hook(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(tt.hookErr)

			res, err := h.processRequest(&sock.Request{
				URI:      "/v1/hooks",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"received_uri":"hook.voipbin.net/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c/secret/cstalk/message","received_data":"e30="}`),
			})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong status. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
			if tt.expectTyped != (res.DataType == cerrors.DataTypeVoipbinError) {
				t.Errorf("Wrong data type. got: %s", res.DataType)
			}
		})
	}
}
