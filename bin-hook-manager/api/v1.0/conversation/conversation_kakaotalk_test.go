package conversation

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-hook-manager/api/models/common"
	"monorepo/bin-hook-manager/pkg/servicehandler"
)

func Test_conversationPOST_answers(t *testing.T) {
	const (
		kakaotalkPath = "/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c/secret-value-0123/cstalk/message"
		linePath      = "/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c"
	)

	unauthenticated := fmt.Errorf("could not send the hook: %w", cerrors.Unauthenticated(commonoutline.ServiceNameConversationManager, "KAKAOTALK_WEBHOOK_UNAUTHENTICATED", "x"))
	unavailable := fmt.Errorf("could not send the hook: %w", cerrors.Unavailable(commonoutline.ServiceNameConversationManager, "KAKAOTALK_WEBHOOK_FAILED", "x"))

	tests := []struct {
		name string

		target string

		serviceErr error

		expectCode int
		expectBody string
	}{
		{"kakaotalk success answers the json body", kakaotalkPath, nil, http.StatusOK, `{"code":"A000","result":"Success"}`},
		{"kakaotalk success with a query", kakaotalkPath + "?x=1", nil, http.StatusOK, `{"code":"A000","result":"Success"}`},
		{"kakaotalk unauthenticated", kakaotalkPath, unauthenticated, http.StatusUnauthorized, ``},
		{"kakaotalk unavailable keeps the retryable 500", kakaotalkPath, unavailable, http.StatusInternalServerError, ``},
		{"kakaotalk untyped error", kakaotalkPath, fmt.Errorf("rpc timeout"), http.StatusInternalServerError, ``},
		{"other channel success keeps the empty body", linePath, nil, http.StatusOK, ``},
		{"other channel error keeps 500", linePath, fmt.Errorf("rpc timeout"), http.StatusInternalServerError, ``},
		{"unauthenticated is 401 for every path", linePath, unauthenticated, http.StatusUnauthorized, ``},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockSvc := servicehandler.NewMockServiceHandler(mc)

			w := httptest.NewRecorder()
			_, r := gin.CreateTestContext(w)
			r.Use(func(c *gin.Context) {
				c.Set(common.OBJServiceHandler, mockSvc)
			})
			setupServer(r)

			req, _ := http.NewRequest("POST", tt.target, bytes.NewBuffer([]byte(`{}`)))
			req.Header.Set("Content-Type", "application/json")

			mockSvc.EXPECT().Conversation(gomock.Any(), gomock.Any()).Return("", tt.serviceErr)

			r.ServeHTTP(w, req)
			if w.Code != tt.expectCode {
				t.Errorf("Wrong code. expect: %d, got: %d", tt.expectCode, w.Code)
			}
			if w.Body.String() != tt.expectBody {
				t.Errorf("Wrong body. expect: %s, got: %s", tt.expectBody, w.Body.String())
			}
		})
	}
}
