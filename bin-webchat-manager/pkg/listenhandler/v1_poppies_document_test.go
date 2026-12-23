package listenhandler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

func Test_processV1PoppiesIDDocumentsGet(t *testing.T) {
	uri := "/v1/poppies/" + testIDPoppy + "/documents"

	t.Run("the customer and the domain are forwarded", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)

		expect := &poppy.Documents{Domain: "example.com", PoppyJSON: "{}\n", OAuthProtectedResource: "{}\n"}
		m.poppy.EXPECT().DocumentsGenerate(gomock.Any(), uuid.FromStringOrNil(testIDCust), uuid.FromStringOrNil(testIDPoppy), "example.com").Return(expect, nil)

		res, err := h.processV1PoppiesIDDocumentsGet(context.Background(), newTestRequest(sock.RequestMethodGet, uri, `{"customer_id":"`+testIDCust+`","domain":"example.com"}`))
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if res.StatusCode != http.StatusOK || res.DataType != "application/json" {
			t.Fatalf("Wrong match. got: %d %s", res.StatusCode, res.DataType)
		}

		var got poppy.Documents
		if err := json.Unmarshal(res.Data, &got); err != nil || !reflect.DeepEqual(&got, expect) {
			t.Errorf("Wrong match. expect: %+v, got: %+v, err: %v", expect, got, err)
		}
		if string(res.Data) != `{"domain":"example.com","poppy_json":"{}\n","oauth_protected_resource":"{}\n"}` {
			t.Errorf("Wrong match. wire shape: %s", res.Data)
		}
	})

	t.Run("a typed error is mapped", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)

		m.poppy.EXPECT().DocumentsGenerate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, cerrors.FailedPrecondition(outline.ServiceNameWebchatManager, "POPPY_ISSUER_UNAVAILABLE", "x"))

		res, _ := h.processV1PoppiesIDDocumentsGet(context.Background(), newTestRequest(sock.RequestMethodGet, uri, `{"customer_id":"`+testIDCust+`","domain":"example.com"}`))
		if res.StatusCode != http.StatusConflict {
			t.Errorf("Wrong match. expect: 409, got: %d", res.StatusCode)
		}
	})

	t.Run("not found is 404", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)

		m.poppy.EXPECT().DocumentsGenerate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, dbhandler.ErrNotFound)

		res, _ := h.processV1PoppiesIDDocumentsGet(context.Background(), newTestRequest(sock.RequestMethodGet, uri, `{"customer_id":"`+testIDCust+`","domain":"example.com"}`))
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("Wrong match. expect: 404, got: %d", res.StatusCode)
		}
	})

	bad := []struct {
		name string
		uri  string
		data string
	}{
		{"empty body", uri, ""},
		{"bad json", uri, `{bad`},
		{"missing customer", uri, `{"domain":"example.com"}`},
		{"nil customer", uri, `{"customer_id":"` + testIDNil + `","domain":"example.com"}`},
		{"nil poppy id", "/v1/poppies/" + testIDNil + "/documents", `{"customer_id":"` + testIDCust + `"}`},
	}
	for _, b := range bad {
		t.Run(b.name+" is 400", func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, _ := newTestHandler(mc)

			res, _ := h.processV1PoppiesIDDocumentsGet(context.Background(), newTestRequest(sock.RequestMethodGet, b.uri, b.data))
			if res.StatusCode != http.StatusBadRequest {
				t.Errorf("Wrong match. expect: 400, got: %d", res.StatusCode)
			}
		})
	}
}

func Test_processV1PoppiesIDDomainCheckPost(t *testing.T) {
	uri := "/v1/poppies/" + testIDPoppy + "/domain-check"

	t.Run("the customer is forwarded", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)

		expect := &poppy.DomainCheckResult{
			Poppy: testPoppy(testIDPoppy),
			Domains: []poppy.DomainCheck{{
				Domain:                      "example.com",
				Verified:                    false,
				PoppyJSONCheck:              poppy.DocumentCheck{Verified: true, Reason: poppy.CheckReasonOK},
				OAuthProtectedResourceCheck: poppy.DocumentCheck{Verified: false, Reason: poppy.CheckReasonNotFound},
			}},
		}
		m.poppy.EXPECT().DomainCheck(gomock.Any(), uuid.FromStringOrNil(testIDCust), uuid.FromStringOrNil(testIDPoppy)).Return(expect, nil)

		res, err := h.processV1PoppiesIDDomainCheckPost(context.Background(), newTestRequest(sock.RequestMethodPost, uri, `{"customer_id":"`+testIDCust+`"}`))
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if res.StatusCode != http.StatusOK {
			t.Fatalf("Wrong match. got: %d", res.StatusCode)
		}

		var got struct {
			Domains []map[string]any `json:"domains"`
		}
		if err := json.Unmarshal(res.Data, &got); err != nil || len(got.Domains) != 1 {
			t.Fatalf("Wrong match. got: %s, err: %v", res.Data, err)
		}
		d := got.Domains[0]
		if d["domain"] != "example.com" || d["verified"] != false {
			t.Errorf("Wrong match. got: %v", d)
		}
		if c, _ := d["oauth_protected_resource_check"].(map[string]any); c["reason"] != "not_found" || c["verified"] != false {
			t.Errorf("Wrong match. got: %v", d)
		}
	})

	t.Run("typed errors are mapped", func(t *testing.T) {
		tests := []struct {
			name   string
			err    error
			expect int
		}{
			{"too frequent", cerrors.ResourceExhausted(outline.ServiceNameWebchatManager, "POPPY_DOMAIN_CHECK_TOO_FREQUENT", "x"), http.StatusTooManyRequests},
			{"superseded", cerrors.FailedPrecondition(outline.ServiceNameWebchatManager, "POPPY_DOMAIN_CHECK_SUPERSEDED", "x"), http.StatusConflict},
			{"not found", dbhandler.ErrNotFound, http.StatusNotFound},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				mc := gomock.NewController(t)
				defer mc.Finish()
				h, m := newTestHandler(mc)

				m.poppy.EXPECT().DomainCheck(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, tt.err)

				res, _ := h.processV1PoppiesIDDomainCheckPost(context.Background(), newTestRequest(sock.RequestMethodPost, uri, `{"customer_id":"`+testIDCust+`"}`))
				if res.StatusCode != tt.expect {
					t.Errorf("Wrong match. expect: %d, got: %d", tt.expect, res.StatusCode)
				}
			})
		}
	})

	bad := []struct {
		name string
		uri  string
		data string
	}{
		{"empty body", uri, ""},
		{"bad json", uri, `{bad`},
		{"missing customer", uri, `{}`},
		{"nil customer", uri, `{"customer_id":"` + testIDNil + `"}`},
		{"nil poppy id", "/v1/poppies/" + testIDNil + "/domain-check", `{"customer_id":"` + testIDCust + `"}`},
	}
	for _, b := range bad {
		t.Run(b.name+" is 400", func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, _ := newTestHandler(mc)

			res, _ := h.processV1PoppiesIDDomainCheckPost(context.Background(), newTestRequest(sock.RequestMethodPost, b.uri, b.data))
			if res.StatusCode != http.StatusBadRequest {
				t.Errorf("Wrong match. expect: 400, got: %d", res.StatusCode)
			}
		})
	}
}

func Test_processV1PoppiesIDPublicStateGet(t *testing.T) {
	t.Run("the state of the poppy is returned", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)

		m.poppy.EXPECT().PublicState(gomock.Any(), uuid.FromStringOrNil(testIDPoppy)).Return(&poppy.PublicState{Reason: poppy.PublicStateReasonNotVerified}, nil)

		res, err := h.processV1PoppiesIDPublicStateGet(context.Background(), newTestRequest(sock.RequestMethodGet, "/v1/poppies/"+testIDPoppy+"/public-state", ""))
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		expect := `{"serving":false,"reason":"not_verified","poppy":null,"issuer":"","conversation_endpoint":""}`
		if res.StatusCode != http.StatusOK || string(res.Data) != expect {
			t.Errorf("Wrong match. expect: %s, got: %d %s", expect, res.StatusCode, res.Data)
		}
	})

	t.Run("an unknown poppy is 404", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)

		m.poppy.EXPECT().PublicState(gomock.Any(), uuid.FromStringOrNil(testIDPoppy)).Return(nil, dbhandler.ErrNotFound)

		res, _ := h.processV1PoppiesIDPublicStateGet(context.Background(), newTestRequest(sock.RequestMethodGet, "/v1/poppies/"+testIDPoppy+"/public-state", ""))
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("Wrong match. expect: 404, got: %d", res.StatusCode)
		}
	})

	t.Run("a uri that does not match is 404", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, _ := newTestHandler(mc)

		res, _ := h.processV1PoppiesIDPublicStateGet(context.Background(), newTestRequest(sock.RequestMethodGet, "/v1/poppies/not-an-id/public-state", ""))
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("Wrong match. expect: 404, got: %d", res.StatusCode)
		}
	})
}

func Test_processRequest_poppyDocumentRouting(t *testing.T) {
	tests := []struct {
		name   string
		method sock.RequestMethod
		uri    string
		data   string
		expect func(m *testMocks)

		expectStatus int
	}{
		{
			name: "documents", method: sock.RequestMethodGet, uri: "/v1/poppies/" + testIDPoppy + "/documents", data: `{"customer_id":"` + testIDCust + `","domain":"example.com"}`,
			expect: func(m *testMocks) {
				m.poppy.EXPECT().DocumentsGenerate(gomock.Any(), gomock.Any(), uuid.FromStringOrNil(testIDPoppy), "example.com").Return(&poppy.Documents{}, nil)
			},
			expectStatus: 200,
		},
		{
			name: "domain check", method: sock.RequestMethodPost, uri: "/v1/poppies/" + testIDPoppy + "/domain-check", data: `{"customer_id":"` + testIDCust + `"}`,
			expect: func(m *testMocks) {
				m.poppy.EXPECT().DomainCheck(gomock.Any(), gomock.Any(), uuid.FromStringOrNil(testIDPoppy)).Return(&poppy.DomainCheckResult{}, nil)
			},
			expectStatus: 200,
		},
		{
			name: "public state", method: sock.RequestMethodGet, uri: "/v1/poppies/" + testIDPoppy + "/public-state",
			expect: func(m *testMocks) {
				m.poppy.EXPECT().PublicState(gomock.Any(), uuid.FromStringOrNil(testIDPoppy)).Return(&poppy.PublicState{}, nil)
			},
			expectStatus: 200,
		},
		{
			name: "public documents", method: sock.RequestMethodGet, uri: "/v1/poppies/" + testIDPoppy + "/public-documents", data: `{"domain":"example.com"}`,
			expect: func(m *testMocks) {
				m.poppy.EXPECT().PublicDocuments(gomock.Any(), uuid.FromStringOrNil(testIDPoppy), "example.com").Return(&poppy.Documents{}, nil)
			},
			expectStatus: 200,
		},
		{name: "post on public-documents is not found", method: sock.RequestMethodPost, uri: "/v1/poppies/" + testIDPoppy + "/public-documents", expectStatus: 404},
		{name: "public-documents with a text id is not found", method: sock.RequestMethodGet, uri: "/v1/poppies/not-an-id/public-documents", expectStatus: 404},
		{name: "post on documents is not found", method: sock.RequestMethodPost, uri: "/v1/poppies/" + testIDPoppy + "/documents", expectStatus: 404},
		{name: "get on domain-check is not found", method: sock.RequestMethodGet, uri: "/v1/poppies/" + testIDPoppy + "/domain-check", expectStatus: 404},
		{name: "put on public-state is not found", method: sock.RequestMethodPut, uri: "/v1/poppies/" + testIDPoppy + "/public-state", expectStatus: 404},
		{name: "public-state of a text id is not found", method: sock.RequestMethodGet, uri: "/v1/poppies/acme-support/public-state", expectStatus: 404},
		{name: "the former slug route is not found", method: sock.RequestMethodGet, uri: "/v1/poppies/slug/acme-support/public-state", expectStatus: 404},
		{name: "documents with a text id is not found", method: sock.RequestMethodGet, uri: "/v1/poppies/not-an-id/documents", expectStatus: 404},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, m := newTestHandler(mc)

			if tt.expect != nil {
				tt.expect(m)
			}

			res, err := h.processRequest(newTestRequest(tt.method, tt.uri, tt.data))
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
		})
	}
}

func Test_processV1PoppiesIDPublicDocumentsGet(t *testing.T) {
	uri := "/v1/poppies/" + testIDPoppy + "/public-documents"
	docs := &poppy.Documents{Domain: "example.com", PoppyJSON: "{}\n", OAuthProtectedResource: "{}\n"}

	tests := []struct {
		name string
		data string
		res  *poppy.Documents
		err  error
		call bool

		expectStatus int
		expectData   string
	}{
		{name: "found", data: `{"domain":"example.com"}`, res: docs, call: true, expectStatus: 200, expectData: `{"domain":"example.com","poppy_json":"{}\n","oauth_protected_resource":"{}\n"}`},
		{name: "not found", data: `{"domain":"example.com"}`, err: dbhandler.ErrNotFound, call: true, expectStatus: 404},
		{name: "database error", data: `{"domain":"example.com"}`, err: errors.New("connection refused"), call: true, expectStatus: 500},
		{name: "empty body", data: "", expectStatus: 400},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, m := newTestHandler(mc)

			if tt.call {
				m.poppy.EXPECT().PublicDocuments(gomock.Any(), uuid.FromStringOrNil(testIDPoppy), "example.com").Return(tt.res, tt.err)
			}

			res, err := h.processV1PoppiesIDPublicDocumentsGet(context.Background(), newTestRequest(sock.RequestMethodGet, uri, tt.data))
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
			if tt.expectData != "" && string(res.Data) != tt.expectData {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectData, res.Data)
			}
		})
	}
}
