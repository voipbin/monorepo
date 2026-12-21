package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"monorepo/bin-api-manager/gens/openapi_server"
	"monorepo/bin-api-manager/lib/middleware"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

const (
	poppyDocumentsBase = "/poppies/" + poppyIDString + "/domains/example.com/documents"
)

func poppyUUID() uuid.UUID { return uuid.FromStringOrNil(poppyIDString) }

func poppyDocumentsFixture() *wcpoppy.Documents {
	return &wcpoppy.Documents{
		Domain:                 "example.com",
		PoppyJSON:              "{\"poppy\":1}\n",
		OAuthProtectedResource: "{\"resource\":2}\n",
	}
}

func Test_GetPoppiesIdDomainsDomainDocuments(t *testing.T) {
	expectCall := func(res *wcpoppy.Documents, err error) func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
		return func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
			m.EXPECT().PoppyDocumentsGet(gomock.Any(), a, poppyUUID(), "example.com").Return(res, err)
		}
	}

	s3Run(t, []s3Case{
		{
			name: "both documents", method: "GET", path: poppyDocumentsBase,
			setup:    expectCall(poppyDocumentsFixture(), nil),
			wantCode: 200, wantBody: `{"domain":"example.com","poppy_json":"{\"poppy\":1}\n","oauth_protected_resource":"{\"resource\":2}\n"}`,
		},
		{
			name: "nil documents without an error", method: "GET", path: poppyDocumentsBase,
			setup:      expectCall(nil, nil),
			wantStatus: cerrors.StatusNotFound, wantReason: "RESOURCE_NOT_FOUND",
		},
		{
			name: "no authentication", method: "GET", path: poppyDocumentsBase, noAuth: true,
			wantStatus: cerrors.StatusUnauthenticated, wantReason: "AUTHENTICATION_REQUIRED",
		},
		{
			name: "nil id", method: "GET", path: "/poppies/" + poppyNilUUID + "/domains/example.com/documents",
			wantStatus: cerrors.StatusInvalidArgument, wantReason: "INVALID_ID",
		},
		{
			name: "domain of 254 characters", method: "GET", path: "/poppies/" + poppyIDString + "/domains/" + longDomain(254) + "/documents",
			wantStatus: cerrors.StatusInvalidArgument, wantReason: "INVALID_REQUEST_PARAMETER",
		},
		{
			name: "domain of 253 characters", method: "GET", path: "/poppies/" + poppyIDString + "/domains/" + longDomain(253) + "/documents",
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().PoppyDocumentsGet(gomock.Any(), a, poppyUUID(), longDomain(253)).Return(poppyDocumentsFixture(), nil)
			},
			wantCode: 200, wantBody: `{"domain":"example.com","poppy_json":"{\"poppy\":1}\n","oauth_protected_resource":"{\"resource\":2}\n"}`,
		},
		{
			name: "service permission denied", method: "GET", path: poppyDocumentsBase,
			setup:      expectCall(nil, serviceerrors.ErrPermissionDenied),
			wantStatus: cerrors.StatusPermissionDenied, wantReason: "PERMISSION_DENIED",
		},
		{
			name: "service not found", method: "GET", path: poppyDocumentsBase,
			setup:      expectCall(nil, serviceerrors.ErrNotFound),
			wantStatus: cerrors.StatusNotFound, wantReason: "RESOURCE_NOT_FOUND",
		},
		{
			name: "domain is not of the poppy", method: "GET", path: poppyDocumentsBase,
			setup:      expectCall(nil, cerrors.InvalidArgument(commonoutline.ServiceNameWebchatManager, "POPPY_DOMAIN_NOT_FOUND", "not a domain of this poppy")),
			wantStatus: cerrors.StatusInvalidArgument, wantReason: "POPPY_DOMAIN_NOT_FOUND",
		},
		{
			name: "issuer unavailable", method: "GET", path: poppyDocumentsBase,
			setup:      expectCall(nil, cerrors.FailedPrecondition(commonoutline.ServiceNameWebchatManager, "POPPY_ISSUER_UNAVAILABLE", "no issuer")),
			wantStatus: cerrors.StatusFailedPrecondition, wantReason: "POPPY_ISSUER_UNAVAILABLE",
		},
	})
}

func longDomain(n int) string {
	b := make([]byte, 0, n)
	for len(b) < n {
		b = append(b, 'a')
	}
	return string(b)
}

func Test_GetPoppiesIdDomainsDomainDocumentsName(t *testing.T) {
	tests := []struct {
		name string
		file string

		expectBody string
	}{
		{"poppy.json", "poppy.json", "{\"poppy\":1}\n"},
		{"oauth-protected-resource", "oauth-protected-resource", "{\"resource\":2}\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)

			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			a := s3Identity()

			r := gin.New()
			r.Use(middleware.RequestID())
			r.Use(func(c *gin.Context) { c.Set("auth_identity", a) })
			openapi_server.RegisterHandlers(r, &server{serviceHandler: mockSvc})

			mockSvc.EXPECT().PoppyDocumentsGet(gomock.Any(), a, poppyUUID(), "example.com").Return(poppyDocumentsFixture(), nil)

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("GET", poppyDocumentsBase+"/"+tt.file, nil))

			if w.Code != http.StatusOK || w.Body.String() != tt.expectBody {
				t.Errorf("Wrong match.\nexpect: 200 %q\ngot: %d %q", tt.expectBody, w.Code, w.Body.String())
			}

			expectHeaders := map[string]string{
				"Content-Type":           "application/json; charset=utf-8",
				"Content-Disposition":    `attachment; filename="` + tt.file + `"`,
				"Cache-Control":          "no-store",
				"X-Content-Type-Options": "nosniff",
			}
			for k, v := range expectHeaders {
				if got := w.Header().Get(k); got != v {
					t.Errorf("Wrong header %s. expect: %s, got: %s", k, v, got)
				}
			}
		})
	}
}

func Test_GetPoppiesIdDomainsDomainDocumentsName_errors(t *testing.T) {
	s3Run(t, []s3Case{
		{
			name: "unknown document name", method: "GET", path: poppyDocumentsBase + "/other.json",
			wantStatus: cerrors.StatusInvalidArgument, wantReason: "INVALID_REQUEST_PARAMETER",
		},
		{
			name: "nil id", method: "GET", path: "/poppies/" + poppyNilUUID + "/domains/example.com/documents/poppy.json",
			wantStatus: cerrors.StatusInvalidArgument, wantReason: "INVALID_ID",
		},
		{
			name: "no authentication", method: "GET", path: poppyDocumentsBase + "/poppy.json", noAuth: true,
			wantStatus: cerrors.StatusUnauthenticated, wantReason: "AUTHENTICATION_REQUIRED",
		},
		{
			name: "nil documents without an error", method: "GET", path: poppyDocumentsBase + "/poppy.json",
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().PoppyDocumentsGet(gomock.Any(), a, poppyUUID(), "example.com").Return(nil, nil)
			},
			wantStatus: cerrors.StatusNotFound, wantReason: "RESOURCE_NOT_FOUND",
		},
		{
			name: "domain is not of the poppy", method: "GET", path: poppyDocumentsBase + "/poppy.json",
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().PoppyDocumentsGet(gomock.Any(), a, poppyUUID(), "example.com").Return(nil, cerrors.InvalidArgument(commonoutline.ServiceNameWebchatManager, "POPPY_DOMAIN_NOT_FOUND", "not a domain of this poppy"))
			},
			wantStatus: cerrors.StatusInvalidArgument, wantReason: "POPPY_DOMAIN_NOT_FOUND",
		},
	})
}

// Test_GetPoppiesIdDomainsDomainDocuments_idBinding runs the generated wrapper with the binding
// error handler of the service, as the service does.
func Test_GetPoppiesIdDomainsDomainDocuments_idBinding(t *testing.T) {
	gin.SetMode(gin.TestMode)

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)

	r := gin.New()
	r.Use(middleware.RequestID())
	r.Use(func(c *gin.Context) { c.Set("auth_identity", s3Identity()) })
	openapi_server.RegisterHandlersWithOptions(r, &server{serviceHandler: mockSvc}, openapi_server.GinServerOptions{ErrorHandler: BindingErrorHandler})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/poppies/not-a-uuid/domains/example.com/documents", nil))

	assertErrorResponse(t, w, cerrors.StatusInvalidArgument, "INVALID_REQUEST_PARAMETER")
}
