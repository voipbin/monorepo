package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

// The four groups of the public Poppy routes live on one engine. gin panics at startup when two of
// them name one path position differently, and a handler that reads another name gets an empty id.
func Test_PoppyRouteGroups_oneEngine(t *testing.T) {
	const id = "7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11"

	mc := gomock.NewController(t)
	mockSvc := servicehandler.NewMockServiceHandler(mc)

	app := gin.New()
	noLimit := func(c *gin.Context) {}
	h := NewPoppyPublicServer(mockSvc)
	h.RegisterRoutes(app, noLimit)
	h.RegisterSignInRoutes(app, noLimit)
	h.RegisterDocumentRoutes(app, noLimit)
	h.RegisterConversationRoutes(app, noLimit)

	mockSvc.EXPECT().PoppyPublicMetadataGet(gomock.Any(), id).Return(nil, serviceerrors.ErrNotFound)
	mockSvc.EXPECT().PoppyPublicJWKS(gomock.Any(), id).Return(nil, serviceerrors.ErrNotFound)
	mockSvc.EXPECT().PoppyAuthorizeStart(gomock.Any(), id, gomock.Any(), gomock.Any()).Return(nil, serviceerrors.ErrNotFound)
	mockSvc.EXPECT().PoppyPublicDocuments(gomock.Any(), uuid.FromStringOrNil(id), "example.com").Return(nil, serviceerrors.ErrNotFound)
	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), id, gomock.Any()).Return(nil, serviceerrors.ErrNotFound)

	for _, tt := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/.well-known/oauth-authorization-server/poppies/" + id},
		{http.MethodGet, "/poppies/" + id + "/jwks.json"},
		{http.MethodGet, "/poppies/" + id + "/authorize?response_type=code"},
		{http.MethodGet, "/poppies/" + id + "/domains/example.com/documents/poppy.json"},
		{http.MethodGet, "/poppies/" + id + "/conversations/conversation-1/events"},
	} {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, strings.NewReader("")))
		if w.Code != http.StatusNotFound {
			t.Errorf("Wrong match. path: %s, expect: 404, got: %d", tt.path, w.Code)
		}
	}
}
