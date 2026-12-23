package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"monorepo/bin-api-manager/internal/config"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"

	"github.com/gin-gonic/gin"
	"github.com/spf13/cobra"
	"go.uber.org/mock/gomock"
)

// Test_newRouter registers every route of the API, which panics when two routes conflict, and checks
// that the public Poppy document route and the Poppy issuer routes do not share a rate limit budget.
func Test_newRouter(t *testing.T) {
	// the bursts differ, so that a tier that took the settings of the other one is seen
	t.Setenv("RATE_LIMIT_POPPY_PUBLIC_RPS", "0.001")
	t.Setenv("RATE_LIMIT_POPPY_PUBLIC_BURST", "2")
	t.Setenv("RATE_LIMIT_POPPY_DOCUMENTS_RPS", "0.001")
	t.Setenv("RATE_LIMIT_POPPY_DOCUMENTS_BURST", "3")

	if err := config.Bootstrap(&cobra.Command{Use: "test"}); err != nil {
		t.Fatalf("Could not bootstrap the config. err: %v", err)
	}
	config.LoadGlobalConfig()

	mc := gomock.NewController(t)
	defer mc.Finish()
	mockSvc := servicehandler.NewMockServiceHandler(mc)
	mockSvc.EXPECT().PoppyPublicDocuments(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, serviceerrors.ErrNotFound).AnyTimes()
	mockSvc.EXPECT().PoppyPublicJWKS(gomock.Any(), gomock.Any()).Return(nil, serviceerrors.ErrNotFound).AnyTimes()

	gin.SetMode(gin.TestMode)
	app := newRouter(mockSvc, nil)

	const (
		documents = "/poppies/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/domains/example.com/documents/poppy.json"
		jwks      = "/poppies/acme-support/jwks.json"
	)

	get := func(path, address string) int {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = address + ":1234"
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)

		return w.Code
	}
	spend := func(path, address string, burst int) {
		for i := 0; i < burst; i++ {
			if code := get(path, address); code != http.StatusNotFound {
				t.Errorf("Wrong match. path: %s, request: %d, expect: 404, got: %d", path, i+1, code)
			}
		}
		if code := get(path, address); code != http.StatusTooManyRequests {
			t.Errorf("Wrong match. path: %s, expect: 429 after %d requests, got: %d", path, burst, code)
		}
	}

	spend(documents, "192.0.2.1", 3)
	spend(jwks, "192.0.2.1", 2)

	spend(jwks, "192.0.2.2", 2)
	spend(documents, "192.0.2.2", 3)
}
