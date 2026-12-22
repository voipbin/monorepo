package server

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"monorepo/bin-api-manager/gens/openapi_server"
	"monorepo/bin-api-manager/lib/middleware"
	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/logtest"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"go.uber.org/mock/gomock"
)

const (
	poppyPublicSlug     = "acme-support"
	poppyPublicDiscover = "/.well-known/oauth-authorization-server/poppies/" + poppyPublicSlug
	poppyPublicToken    = "/poppies/" + poppyPublicSlug + "/token"
	poppyPublicRevoke   = "/poppies/" + poppyPublicSlug + "/revoke"
	poppyPublicRFC9728  = "/.well-known/oauth-protected-resource/poppies/" + poppyPublicSlug + "/conversations"
	poppyFormType       = "application/x-www-form-urlencoded"
)

func poppyPublicEngine(mockSvc servicehandler.ServiceHandler, limit gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(middleware.RequestID())
	r.NoRoute(NoRoute())
	r.Use(cors.New(cors.Config{AllowOrigins: []string{"*"}}))
	NewPoppyPublicServer(mockSvc).RegisterRoutes(r, limit)

	return r
}

func poppyPublicDo(r *gin.Engine, method, path, contentType, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}

	req := httptest.NewRequest(method, path, reader)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Origin", "https://agent.example.org")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	return w
}

func passThrough(c *gin.Context) { c.Next() }

func Test_PoppyPublic_GetDiscovery(t *testing.T) {
	md := &poppy.AuthorizationServerMetadata{
		Issuer:                 "https://api.example.net/poppies/acme-support",
		TokenEndpoint:          "https://api.example.net/poppies/acme-support/token",
		RevocationEndpoint:     "https://api.example.net/poppies/acme-support/revoke",
		GrantTypesSupported:    []string{"refresh_token"},
		ResponseTypesSupported: []string{},
		ProtectedResources:     []string{"https://example.com"},
	}

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := poppyPublicEngine(mockSvc, passThrough)

	mockSvc.EXPECT().PoppyPublicMetadataGet(gomock.Any(), poppyPublicSlug).Return(md, nil)
	w := poppyPublicDo(r, "GET", poppyPublicDiscover, "", "")

	expect := `{"issuer":"https://api.example.net/poppies/acme-support","token_endpoint":"https://api.example.net/poppies/acme-support/token","revocation_endpoint":"https://api.example.net/poppies/acme-support/revoke","grant_types_supported":["refresh_token"],"response_types_supported":[],"protected_resources":["https://example.com"]}`
	if w.Code != http.StatusOK || w.Body.String() != expect {
		t.Errorf("Wrong match.\nexpect: 200 %s\ngot: %d %s", expect, w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Wrong content type. got: %s", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Wrong cache control. got: %s", got)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got == "" {
		t.Errorf("Wrong match. expect the CORS header on a public answer")
	}
}

// Test_PoppyPublic_notFoundIsOneAnswer asserts that an unknown slug, a slug that does not serve and the
// RFC 9728 route give the same status, body (except the request id) and headers.
func Test_PoppyPublic_notFoundIsOneAnswer(t *testing.T) {
	type result struct {
		code   int
		reason string
		cache  string
	}

	run := func(method, path, ct, body string, setup func(m *servicehandler.MockServiceHandler)) (*httptest.ResponseRecorder, result) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		mockSvc := servicehandler.NewMockServiceHandler(mc)
		setup(mockSvc)
		r := poppyPublicEngine(mockSvc, passThrough)
		w := poppyPublicDo(r, method, path, ct, body)

		return w, result{w.Code, "", w.Header().Get("Cache-Control")}
	}

	notFound := func(m *servicehandler.MockServiceHandler) {
		m.EXPECT().PoppyPublicMetadataGet(gomock.Any(), poppyPublicSlug).Return(nil, serviceerrors.ErrNotFound)
	}
	none := func(m *servicehandler.MockServiceHandler) {}

	w1, r1 := run("GET", poppyPublicDiscover, "", "", notFound)
	w2, r2 := run("GET", poppyPublicRFC9728, "", "", none)
	w3, r3 := run("POST", poppyPublicRevoke, "", "", func(m *servicehandler.MockServiceHandler) {
		m.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicSlug).Return(nil, serviceerrors.ErrNotFound)
	})
	w4, r4 := run("POST", poppyPublicToken, poppyFormType, "grant_type=refresh_token", func(m *servicehandler.MockServiceHandler) {
		m.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicSlug).Return(nil, serviceerrors.ErrNotFound)
	})

	for i, w := range []*httptest.ResponseRecorder{w1, w2, w3, w4} {
		assertErrorResponse(t, w, cerrors.StatusNotFound, "RESOURCE_NOT_FOUND")
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("Wrong cache control for answer %d. got: %q", i, w.Header().Get("Cache-Control"))
		}
	}
	if r1 != r2 || r1 != r3 || r1 != r4 {
		t.Errorf("Wrong match. the answers differ: %v %v %v %v", r1, r2, r3, r4)
	}
}

func Test_PoppyPublic_rpcFailureIsNotNotFound(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := poppyPublicEngine(mockSvc, passThrough)

	mockSvc.EXPECT().PoppyPublicMetadataGet(gomock.Any(), poppyPublicSlug).Return(nil, errors.New("request timeout"))
	w := poppyPublicDo(r, "GET", poppyPublicDiscover, "", "")

	if w.Code == http.StatusNotFound {
		t.Errorf("Wrong match. an rpc failure must not be answered as not found. got: %d", w.Code)
	}
}

func Test_PoppyPublic_PostToken(t *testing.T) {
	big := "grant_type=refresh_token&pad=" + strings.Repeat("a", 9<<10)

	tests := []struct {
		name        string
		path        string
		contentType string
		body        string

		expect string
	}{
		{"refresh_token", poppyPublicToken, poppyFormType, "grant_type=refresh_token&refresh_token=fake-value", "invalid_grant"},
		{"refresh_token with a charset", poppyPublicToken, poppyFormType + "; charset=UTF-8", "grant_type=refresh_token", "invalid_grant"},
		{"authorization_code", poppyPublicToken, poppyFormType, "grant_type=authorization_code", "unsupported_grant_type"},
		{"device code grant", poppyPublicToken, poppyFormType, "grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Adevice_code", "unsupported_grant_type"},
		{"unknown grant", poppyPublicToken, poppyFormType, "grant_type=x", "unsupported_grant_type"},
		{"missing grant_type", poppyPublicToken, poppyFormType, "client_id=x", "invalid_request"},
		{"empty grant_type", poppyPublicToken, poppyFormType, "grant_type=", "invalid_request"},
		{"repeated grant_type", poppyPublicToken, poppyFormType, "grant_type=refresh_token&grant_type=refresh_token", "invalid_request"},
		{"json body", poppyPublicToken, "application/json", `{"grant_type":"refresh_token"}`, "invalid_request"},
		{"no content type", poppyPublicToken, "", "grant_type=refresh_token", "invalid_request"},
		{"body over the limit", poppyPublicToken, poppyFormType, big, "invalid_request"},
		{"malformed form body", poppyPublicToken, poppyFormType, "grant_type=%zz", "invalid_request"},
		{"malformed query only", poppyPublicToken + "?%zz", poppyFormType, "grant_type=refresh_token", "invalid_request"},
		{"grant_type only in the query", poppyPublicToken + "?grant_type=refresh_token", poppyFormType, "client_id=x", "invalid_request"},
		{"query and body disagree", poppyPublicToken + "?grant_type=refresh_token", poppyFormType, "grant_type=authorization_code", "unsupported_grant_type"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			r := poppyPublicEngine(mockSvc, passThrough)

			mockSvc.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicSlug).Return(&poppy.SignIn{}, nil)
			w := poppyPublicDo(r, "POST", tt.path, tt.contentType, tt.body)

			expectBody := `{"error":"` + tt.expect + `"}`
			if w.Code != http.StatusBadRequest || w.Body.String() != expectBody {
				t.Errorf("Wrong match.\nexpect: 400 %s\ngot: %d %s", expectBody, w.Code, w.Body.String())
			}
			if got := w.Header().Get("Content-Type"); got != "application/json;charset=UTF-8" {
				t.Errorf("Wrong content type. got: %s", got)
			}
			if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Pragma") != "no-cache" {
				t.Errorf("Wrong cache headers. got: %v", w.Header())
			}
		})
	}
}

func Test_PoppyPublic_PostToken_logsNoBodyValue(t *testing.T) {
	capture := logtest.New(t)

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := poppyPublicEngine(mockSvc, passThrough)

	mockSvc.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicSlug).Return(&poppy.SignIn{}, nil)
	body := "grant_type=refresh_token&refresh_token=fake-refresh-value&client_assertion=fake-assertion-value"
	w := poppyPublicDo(r, "POST", poppyPublicToken, poppyFormType, body)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("Wrong status. got: %d", w.Code)
	}
	if capture.Len() == 0 {
		t.Fatalf("Wrong match. expect the handler to write a log line")
	}
	capture.AssertAbsent(t, "fake-refresh-value", "fake-assertion-value")
}

type readRecorder struct {
	read bool
}

func (r *readRecorder) Read(p []byte) (int, error) {
	r.read = true
	return 0, io.EOF
}

func Test_PoppyPublic_PostRevoke(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
	}{
		{"empty body", "", ""},
		{"form body", poppyFormType, "token=fake-value"},
		{"bad media type", "text/plain", "anything"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			r := poppyPublicEngine(mockSvc, passThrough)

			mockSvc.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicSlug).Return(&poppy.SignIn{}, nil)
			w := poppyPublicDo(r, "POST", poppyPublicRevoke, tt.contentType, tt.body)

			if w.Code != http.StatusOK || w.Body.Len() != 0 {
				t.Errorf("Wrong match. expect: 200 with an empty body, got: %d %q", w.Code, w.Body.String())
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Wrong cache control. got: %q", w.Header().Get("Cache-Control"))
			}
		})
	}
}

func Test_PoppyPublic_PostRevoke_bodyIsNotRead(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := poppyPublicEngine(mockSvc, passThrough)

	mockSvc.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicSlug).Return(&poppy.SignIn{}, nil)

	rec := &readRecorder{}
	req := httptest.NewRequest("POST", poppyPublicRevoke, rec)
	req.Header.Set("Content-Type", poppyFormType)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK || rec.read {
		t.Errorf("Wrong match. expect: 200 and an unread body, got: %d read: %v", w.Code, rec.read)
	}
}

func Test_PoppyPublic_sharedBudget(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := poppyPublicEngine(mockSvc, middleware.RateLimit("poppy_public_test", 0.001, 1))

	mockSvc.EXPECT().PoppyPublicMetadataGet(gomock.Any(), poppyPublicSlug).Return(&poppy.AuthorizationServerMetadata{}, nil)

	if w := poppyPublicDo(r, "GET", poppyPublicDiscover, "", ""); w.Code != http.StatusOK {
		t.Fatalf("Wrong status of the first request. got: %d", w.Code)
	}

	w := poppyPublicDo(r, "POST", poppyPublicToken, poppyFormType, "grant_type=refresh_token")
	assertErrorResponse(t, w, cerrors.StatusResourceExhausted, "RATE_LIMIT_EXCEEDED")
	if w.Header().Get("Retry-After") == "" {
		t.Errorf("Wrong match. expect a Retry-After header")
	}
	if w.Header().Get("Access-Control-Allow-Origin") == "" {
		t.Errorf("Wrong match. expect the CORS header on the 429 answer")
	}
}

func Test_PoppyPublic_disabledLimit(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := poppyPublicEngine(mockSvc, middleware.RateLimit("poppy_public_test_off", 0, 0))

	mockSvc.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicSlug).Return(&poppy.SignIn{}, nil).Times(5)
	for i := 0; i < 5; i++ {
		if w := poppyPublicDo(r, "POST", poppyPublicRevoke, "", ""); w.Code != http.StatusOK {
			t.Errorf("Wrong status of request %d. got: %d", i, w.Code)
		}
	}
}

// Test_PoppyPublic_routeSet registers the public routes together with the generated routes of the
// management API on one engine, as the service does, and checks that nothing conflicts and that an
// unregistered path is still the canonical not found.
func Test_PoppyPublic_routeSet(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := poppyPublicEngine(mockSvc, passThrough)

	v1 := r.Group("/v1.0")
	openapi_server.RegisterHandlers(v1, &server{serviceHandler: mockSvc})

	for _, path := range []string{"/poppies/" + poppyPublicSlug, "/poppies/" + poppyPublicSlug + "/other", "/.well-known/other"} {
		w := poppyPublicDo(r, "GET", path, "", "")
		assertErrorResponse(t, w, cerrors.StatusNotFound, "ROUTE_NOT_FOUND")
	}
}
