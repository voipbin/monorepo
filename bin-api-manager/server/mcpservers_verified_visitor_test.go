package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
	ammcpserver "monorepo/bin-ai-manager/models/mcpserver"
	"monorepo/bin-api-manager/gens/openapi_server"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/servicehandler"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

func Test_PostMcpservers_requireVerifiedVisitor(t *testing.T) {
	mc := gomock.NewController(t)
	mockSvc := servicehandler.NewMockServiceHandler(mc)
	agent := auth.NewAgentIdentity(&amagent.Agent{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("2a2ec0ba-8004-11ec-aea5-439829c92a7c")}})

	w := httptest.NewRecorder()
	_, r := gin.CreateTestContext(w)
	r.Use(func(c *gin.Context) { c.Set("auth_identity", agent) })
	openapi_server.RegisterHandlers(r, &server{serviceHandler: mockSvc})

	req, _ := http.NewRequest("POST", "/mcpservers", bytes.NewBufferString(`{"name":"n","url":"https://mcp.example.com/mcp","require_verified_visitor":true}`))
	req.Header.Set("Content-Type", "application/json")
	mockSvc.EXPECT().McpServerCreate(req.Context(), agent, "n", "", "https://mcp.example.com/mcp", ammcpserver.AuthTypeNone, "", "", true).
		Return(&ammcpserver.WebhookMessage{RequireVerifiedVisitor: true}, nil)

	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("status: %d, body: %s", w.Code, w.Body.String())
	}
}
