package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"monorepo/bin-api-manager/gens/openapi_server"
	"monorepo/bin-api-manager/lib/middleware"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"

	"github.com/gin-gonic/gin"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"go.uber.org/mock/gomock"
)

const poppyPublicDocumentsBase = "/poppies/" + poppyIDString + "/domains/example.com/documents/"

func poppyDocumentsEngine(mockSvc servicehandler.ServiceHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(middleware.RequestID())
	r.NoRoute(NoRoute())
	NewPoppyPublicServer(mockSvc).RegisterDocumentRoutes(r, passThrough)

	return r
}

func poppyDocumentsDo(r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, nil))

	return w
}

func assertPoppyDocumentHeaders(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()

	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Wrong cache control. got: %q", got)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("Wrong content type options. got: %q", got)
	}
	if got := w.Header().Get("Content-Disposition"); got != "" {
		t.Errorf("Wrong match. expect no content disposition, got: %q", got)
	}
}

func Test_PoppyPublicDocuments_found(t *testing.T) {
	for name, expect := range map[string]string{
		"poppy.json":               poppyDocumentsFixture().PoppyJSON,
		"oauth-protected-resource": poppyDocumentsFixture().OAuthProtectedResource,
	} {
		t.Run(name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockSvc := servicehandler.NewMockServiceHandler(mc)

			// the public route, without authentication
			mockSvc.EXPECT().PoppyPublicDocuments(gomock.Any(), poppyUUID(), "example.com").Return(poppyDocumentsFixture(), nil)
			w := poppyDocumentsDo(poppyDocumentsEngine(mockSvc), "GET", poppyPublicDocumentsBase+name)

			if w.Code != http.StatusOK || w.Body.String() != expect {
				t.Errorf("Wrong match. expect: 200 %q, got: %d %q", expect, w.Code, w.Body.String())
			}
			assertPoppyDocumentHeaders(t, w)

			// the management route answers the same bytes and content type for the same documents
			a := &auth.AuthIdentity{}
			mockSvc.EXPECT().PoppyDocumentsGet(gomock.Any(), a, poppyUUID(), "example.com").Return(poppyDocumentsFixture(), nil)
			managed := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(managed)
			c.Request = httptest.NewRequest("GET", "/", nil)
			c.Set("auth_identity", a)
			(&server{serviceHandler: mockSvc}).GetPoppiesIdDomainsDomainDocumentsName(c, openapi_types.UUID(poppyUUID()), "example.com", openapi_server.GetPoppiesIdDomainsDomainDocumentsNameParamsName(name))

			if managed.Code != http.StatusOK || managed.Body.String() != w.Body.String() {
				t.Errorf("Wrong match. management: %d %q, public: %q", managed.Code, managed.Body.String(), w.Body.String())
			}
			if got, want := w.Header().Get("Content-Type"), managed.Header().Get("Content-Type"); got != want || got == "" {
				t.Errorf("Wrong content type. expect: %q, got: %q", want, got)
			}
		})
	}
}

// poppyDocumentsAnswer is what a client can see of an answer, without the id of the request.
type poppyDocumentsAnswer struct {
	code   int
	header http.Header
	body   map[string]any
}

func poppyDocumentsAnswerOf(t *testing.T, w *httptest.ResponseRecorder) poppyDocumentsAnswer {
	t.Helper()

	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("Could not read the body. body: %s, err: %v", w.Body.String(), err)
	}
	e, ok := body["error"].(map[string]any)
	if !ok || e["request_id"] == "" {
		t.Fatalf("Wrong body: %s", w.Body.String())
	}
	delete(e, "request_id")

	header := w.Header().Clone()
	header.Del("X-Request-Id")
	header.Del("Content-Length")

	return poppyDocumentsAnswer{code: w.Code, header: header, body: body}
}

func Test_PoppyPublicDocuments_notFoundIsOneAnswer(t *testing.T) {
	path := func(id, domain, name string) string {
		return "/poppies/" + id + "/domains/" + domain + "/documents/" + name
	}

	tests := []struct {
		name string
		path string
		call bool // the request reaches the service, which does not find it
	}{
		{name: "the service does not find it", path: path(poppyIDString, "example.com", "poppy.json"), call: true},
		{name: "a slug", path: path("acme-support", "example.com", "poppy.json")},
		{name: "upper case id", path: path(strings.ToUpper(poppyIDString), "example.com", "poppy.json")},
		{name: "id without hyphens", path: path(strings.ReplaceAll(poppyIDString, "-", ""), "example.com", "poppy.json")},
		{name: "urn id", path: path("urn:uuid:"+poppyIDString, "example.com", "poppy.json")},
		{name: "id in braces", path: path("%7B"+poppyIDString+"%7D", "example.com", "poppy.json")},
		{name: "nil id", path: path(poppyNilUUID, "example.com", "poppy.json")},
		{name: "empty id", path: path("", "example.com", "poppy.json")},
		{name: "empty domain", path: path(poppyIDString, "", "poppy.json")},
		{name: "domain of 254 characters", path: path(poppyIDString, longDomain(254), "poppy.json")},
		{name: "unknown name", path: path(poppyIDString, "example.com", "other.json")},
		{name: "name in upper case", path: path(poppyIDString, "example.com", "Poppy.json")},
	}

	var first *poppyDocumentsAnswer
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockSvc := servicehandler.NewMockServiceHandler(mc)
			if tt.call {
				mockSvc.EXPECT().PoppyPublicDocuments(gomock.Any(), poppyUUID(), "example.com").Return(nil, serviceerrors.ErrNotFound)
			}

			w := poppyDocumentsDo(poppyDocumentsEngine(mockSvc), "GET", tt.path)

			if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"RESOURCE_NOT_FOUND"`) {
				t.Fatalf("Wrong match. expect: 404 RESOURCE_NOT_FOUND, got: %d %s", w.Code, w.Body.String())
			}
			assertPoppyDocumentHeaders(t, w)

			got := poppyDocumentsAnswerOf(t, w)
			if first == nil {
				first = &got
				return
			}
			if !reflect.DeepEqual(*first, got) {
				t.Errorf("Wrong match. the answers differ.\nexpect: %+v\ngot: %+v", *first, got)
			}
		})
	}
}

func Test_PoppyPublicDocuments_domainOf253Characters(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockSvc := servicehandler.NewMockServiceHandler(mc)

	mockSvc.EXPECT().PoppyPublicDocuments(gomock.Any(), poppyUUID(), longDomain(253)).Return(poppyDocumentsFixture(), nil)
	w := poppyDocumentsDo(poppyDocumentsEngine(mockSvc), "GET", "/poppies/"+poppyIDString+"/domains/"+longDomain(253)+"/documents/poppy.json")

	if w.Code != http.StatusOK {
		t.Errorf("Wrong match. expect: 200, got: %d", w.Code)
	}
}

func Test_PoppyPublicDocuments_failureIsNotNotFound(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockSvc := servicehandler.NewMockServiceHandler(mc)

	mockSvc.EXPECT().PoppyPublicDocuments(gomock.Any(), poppyUUID(), "example.com").Return((*wcpoppy.Documents)(nil), errors.New("request timeout"))
	w := poppyDocumentsDo(poppyDocumentsEngine(mockSvc), "GET", poppyPublicDocumentsBase+"poppy.json")

	if w.Code < http.StatusInternalServerError {
		t.Errorf("Wrong match. expect: 5xx, got: %d", w.Code)
	}
}

// Test_PoppyPublicDocuments_outsideTheRoute fixes what a request that does not reach the handler gets.
// None of them calls the service.
func Test_PoppyPublicDocuments_outsideTheRoute(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		expect int
	}{
		{name: "trailing slash is redirected", method: "GET", path: poppyPublicDocumentsBase + "poppy.json/", expect: http.StatusMovedPermanently},
		{name: "head", method: "HEAD", path: poppyPublicDocumentsBase + "poppy.json", expect: http.StatusNotFound},
		{name: "post", method: "POST", path: poppyPublicDocumentsBase + "poppy.json", expect: http.StatusNotFound},
		{name: "encoded slash in the domain", method: "GET", path: "/poppies/" + poppyIDString + "/domains/a%2Fb/documents/poppy.json", expect: http.StatusNotFound},
		{name: "no name", method: "GET", path: "/poppies/" + poppyIDString + "/domains/example.com/documents", expect: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			w := poppyDocumentsDo(poppyDocumentsEngine(servicehandler.NewMockServiceHandler(mc)), tt.method, tt.path)
			if w.Code != tt.expect {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expect, w.Code)
			}
		})
	}
}
