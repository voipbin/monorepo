package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/gens/openapi_server"
	"monorepo/bin-api-manager/lib/middleware"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	rmprovider "monorepo/bin-route-manager/models/provider"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

func Test_providersGet(t *testing.T) {

	type test struct {
		name  string
		agent *auth.AuthIdentity

		reqQuery string

		responseProviders []*rmprovider.WebhookMessage

		expectPageSize  uint64
		expectPageToken string
		expectRes       string
	}

	tests := []test{
		{
			name: "1 item",
			agent: auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("2a2ec0ba-8004-11ec-aea5-439829c92a7c"),
				},
			}),

			reqQuery: "/providers?page_size=10&page_token=2020-09-20T03:23:20.995000Z",

			responseProviders: []*rmprovider.WebhookMessage{
				{
					ID:       uuid.FromStringOrNil("088b16ac-515f-11ed-a848-cb013a2391a9"),
					Metadata: map[string]interface{}{},
					TMCreate: timePtr("2020-09-20T03:23:21.995000Z"),
				},
			},

			expectPageSize:  10,
			expectPageToken: "2020-09-20T03:23:20.995000Z",
			expectRes:       `{"result":[{"id":"088b16ac-515f-11ed-a848-cb013a2391a9","type":"","hostname":"","tech_prefix":"","tech_postfix":"","tech_headers":null,"name":"","detail":"","metadata":{},"codecs":"","health_status":"","health_checked_at":null,"result_code":"","tm_create":"2020-09-20T03:23:21.995Z","tm_update":null,"tm_delete":null}],"next_page_token":"2020-09-20T03:23:21.995000Z"}`,
		},
		{
			name: "more than 2 items",
			agent: auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("2a2ec0ba-8004-11ec-aea5-439829c92a7c"),
				},
			}),

			reqQuery: "/providers?page_size=10&page_token=2020-09-20T03:23:20.995000Z",

			responseProviders: []*rmprovider.WebhookMessage{
				{
					ID:       uuid.FromStringOrNil("3829653a-515f-11ed-a1a8-6b5ca0211d65"),
					Metadata: map[string]interface{}{},
					TMCreate: timePtr("2020-09-20T03:23:21.995000Z"),
				},
				{
					ID:       uuid.FromStringOrNil("38587906-515f-11ed-b4dc-877b6c706934"),
					Metadata: map[string]interface{}{},
					TMCreate: timePtr("2020-09-20T03:23:22.995000Z"),
				},
				{
					ID:       uuid.FromStringOrNil("388af98a-515f-11ed-b16e-f3d7e7085feb"),
					Metadata: map[string]interface{}{},
					TMCreate: timePtr("2020-09-20T03:23:23.995000Z"),
				},
			},

			expectPageSize:  10,
			expectPageToken: "2020-09-20T03:23:20.995000Z",
			expectRes:       `{"result":[{"id":"3829653a-515f-11ed-a1a8-6b5ca0211d65","type":"","hostname":"","tech_prefix":"","tech_postfix":"","tech_headers":null,"name":"","detail":"","metadata":{},"codecs":"","health_status":"","health_checked_at":null,"result_code":"","tm_create":"2020-09-20T03:23:21.995Z","tm_update":null,"tm_delete":null},{"id":"38587906-515f-11ed-b4dc-877b6c706934","type":"","hostname":"","tech_prefix":"","tech_postfix":"","tech_headers":null,"name":"","detail":"","metadata":{},"codecs":"","health_status":"","health_checked_at":null,"result_code":"","tm_create":"2020-09-20T03:23:22.995Z","tm_update":null,"tm_delete":null},{"id":"388af98a-515f-11ed-b16e-f3d7e7085feb","type":"","hostname":"","tech_prefix":"","tech_postfix":"","tech_headers":null,"name":"","detail":"","metadata":{},"codecs":"","health_status":"","health_checked_at":null,"result_code":"","tm_create":"2020-09-20T03:23:23.995Z","tm_update":null,"tm_delete":null}],"next_page_token":"2020-09-20T03:23:23.995000Z"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// create mock
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			h := &server{
				serviceHandler: mockSvc,
			}

			w := httptest.NewRecorder()
			_, r := gin.CreateTestContext(w)

			r.Use(func(c *gin.Context) {
				c.Set("auth_identity", tt.agent)
			})
			openapi_server.RegisterHandlers(r, h)

			req, _ := http.NewRequest("GET", tt.reqQuery, nil)

			mockSvc.EXPECT().ProviderList(req.Context(), tt.agent, tt.expectPageSize, tt.expectPageToken).Return(tt.responseProviders, nil)

			r.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Errorf("Wrong match. expect: %d, got: %d", http.StatusOK, w.Code)
			}

			if w.Body.String() != tt.expectRes {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, w.Body)
			}
		})
	}
}

func Test_providersPost(t *testing.T) {

	type test struct {
		name  string
		agent *auth.AuthIdentity

		reqQuery string
		reqBody  []byte

		responseProvider *rmprovider.WebhookMessage

		expectType        rmprovider.Type
		expectHostname    string
		expectTechPrefix  string
		expectTechPostfix string
		expectTechHeaders map[string]string
		expectName        string
		expectDetail      string
		expectRes         string
	}

	tests := []test{
		{
			name: "normal",
			agent: auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("2a2ec0ba-8004-11ec-aea5-439829c92a7c"),
				},
			}),

			reqQuery: "/providers",
			reqBody:  []byte(`{"type":"sip","hostname":"test.com","tech_prefix":"0001","tech_postfix":"1000","tech_headers":{"header_1":"val1","header_2":"val2"},"name":"test name","detail":"test detail"}`),

			responseProvider: &rmprovider.WebhookMessage{
				ID:       uuid.FromStringOrNil("72fe03fa-6475-11ec-b559-0fdf19201178"),
				Metadata: map[string]interface{}{},
			},

			expectType:        rmprovider.TypeSIP,
			expectHostname:    "test.com",
			expectTechPrefix:  "0001",
			expectTechPostfix: "1000",
			expectTechHeaders: map[string]string{
				"header_1": "val1",
				"header_2": "val2",
			},
			expectName:   "test name",
			expectDetail: "test detail",
			expectRes:    `{"id":"72fe03fa-6475-11ec-b559-0fdf19201178","type":"","hostname":"","tech_prefix":"","tech_postfix":"","tech_headers":null,"name":"","detail":"","metadata":{},"codecs":"","health_status":"","health_checked_at":null,"result_code":"","tm_create":null,"tm_update":null,"tm_delete":null}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// create mock
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			h := &server{
				serviceHandler: mockSvc,
			}

			w := httptest.NewRecorder()
			_, r := gin.CreateTestContext(w)

			r.Use(func(c *gin.Context) {
				c.Set("auth_identity", tt.agent)
			})
			openapi_server.RegisterHandlers(r, h)

			req, _ := http.NewRequest("POST", tt.reqQuery, bytes.NewBuffer(tt.reqBody))
			req.Header.Set("Content-Type", "application/json")

			mockSvc.EXPECT().ProviderCreate(
				req.Context(),
				tt.agent,
				tt.expectType,
				tt.expectHostname,
				tt.expectTechPrefix,
				tt.expectTechPostfix,
				tt.expectTechHeaders,
				tt.expectName,
				tt.expectDetail,
				"",
			).Return(tt.responseProvider, nil)

			r.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Errorf("Wrong match. expect: %d, got: %d", http.StatusOK, w.Code)
			}

			if w.Body.String() != tt.expectRes {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, w.Body)
			}
		})
	}
}

func Test_providersIDGet(t *testing.T) {

	type test struct {
		name  string
		agent *auth.AuthIdentity

		reqQuery string

		responseProvider *rmprovider.WebhookMessage

		expectProviderID uuid.UUID
		expectRes        string
	}

	tests := []test{
		{
			name: "normal",
			agent: auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("2a2ec0ba-8004-11ec-aea5-439829c92a7c"),
				},
			}),

			reqQuery: "/providers/d091abe2-5160-11ed-b13c-57769429b0f0",

			responseProvider: &rmprovider.WebhookMessage{
				ID:       uuid.FromStringOrNil("d091abe2-5160-11ed-b13c-57769429b0f0"),
				Metadata: map[string]interface{}{},
				TMCreate: timePtr("2020-09-20T03:23:21.995000Z"),
			},

			expectProviderID: uuid.FromStringOrNil("d091abe2-5160-11ed-b13c-57769429b0f0"),
			expectRes:        `{"id":"d091abe2-5160-11ed-b13c-57769429b0f0","type":"","hostname":"","tech_prefix":"","tech_postfix":"","tech_headers":null,"name":"","detail":"","metadata":{},"codecs":"","health_status":"","health_checked_at":null,"result_code":"","tm_create":"2020-09-20T03:23:21.995Z","tm_update":null,"tm_delete":null}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// create mock
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			h := &server{
				serviceHandler: mockSvc,
			}

			w := httptest.NewRecorder()
			_, r := gin.CreateTestContext(w)

			r.Use(func(c *gin.Context) {
				c.Set("auth_identity", tt.agent)
			})
			openapi_server.RegisterHandlers(r, h)

			req, _ := http.NewRequest("GET", tt.reqQuery, nil)

			mockSvc.EXPECT().ProviderGet(req.Context(), tt.agent, tt.expectProviderID).Return(tt.responseProvider, nil)

			r.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Errorf("Wrong match. expect: %d, got: %d", http.StatusOK, w.Code)
			}

			if w.Body.String() != tt.expectRes {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, w.Body)
			}
		})
	}
}

func Test_providersIDDelete(t *testing.T) {

	type test struct {
		name  string
		agent *auth.AuthIdentity

		reqQuery string

		responseProvider *rmprovider.WebhookMessage

		expectProviderID uuid.UUID
		expectRes        string
	}

	tests := []test{
		{
			name: "normal",
			agent: auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("528bae9a-5161-11ed-b6c1-03e42a38600c"),
				},
			}),

			reqQuery: "/providers/528bae9a-5161-11ed-b6c1-03e42a38600c",

			responseProvider: &rmprovider.WebhookMessage{
				ID:       uuid.FromStringOrNil("528bae9a-5161-11ed-b6c1-03e42a38600c"),
				Metadata: map[string]interface{}{},
			},

			expectProviderID: uuid.FromStringOrNil("528bae9a-5161-11ed-b6c1-03e42a38600c"),
			expectRes:        `{"id":"528bae9a-5161-11ed-b6c1-03e42a38600c","type":"","hostname":"","tech_prefix":"","tech_postfix":"","tech_headers":null,"name":"","detail":"","metadata":{},"codecs":"","health_status":"","health_checked_at":null,"result_code":"","tm_create":null,"tm_update":null,"tm_delete":null}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// create mock
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			h := &server{
				serviceHandler: mockSvc,
			}

			w := httptest.NewRecorder()
			_, r := gin.CreateTestContext(w)

			r.Use(func(c *gin.Context) {
				c.Set("auth_identity", tt.agent)
			})
			openapi_server.RegisterHandlers(r, h)

			req, _ := http.NewRequest("DELETE", tt.reqQuery, nil)

			mockSvc.EXPECT().ProviderDelete(req.Context(), tt.agent, tt.expectProviderID).Return(tt.responseProvider, nil)

			r.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Errorf("Wrong match. expect: %d, got: %d", http.StatusOK, w.Code)
			}

			if w.Body.String() != tt.expectRes {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, w.Body)
			}
		})
	}
}

func Test_providersIDPut(t *testing.T) {

	tests := []struct {
		name  string
		agent *auth.AuthIdentity

		reqQuery string
		reqBody  []byte

		expectProviderID   uuid.UUID
		expectProviderType rmprovider.Type
		expectHostname     string
		expectTechPrefix   string
		expectTechPostfix  string
		expectTechHeaders  map[string]string
		expectName         string
		expectDetail       string

		responseProvider *rmprovider.WebhookMessage

		expectRes string
	}{
		{
			name: "normal",
			agent: auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("2a2ec0ba-8004-11ec-aea5-439829c92a7c"),
				},
			}),

			reqQuery: "/providers/169cbfe0-5162-11ed-9be1-872503f37e02",
			reqBody:  []byte(`{"type":"sip","hostname":"test.com","tech_prefix":"0001","tech_postfix":"1000","tech_headers":{"header_1":"val1","header_2":"val2"},"name":"update name", "detail":"update detail"}`),

			expectProviderID:   uuid.FromStringOrNil("169cbfe0-5162-11ed-9be1-872503f37e02"),
			expectProviderType: rmprovider.TypeSIP,
			expectHostname:     "test.com",
			expectTechPrefix:   "0001",
			expectTechPostfix:  "1000",
			expectTechHeaders: map[string]string{
				"header_1": "val1",
				"header_2": "val2",
			},
			expectName:   "update name",
			expectDetail: "update detail",

			responseProvider: &rmprovider.WebhookMessage{
				ID:       uuid.FromStringOrNil("169cbfe0-5162-11ed-9be1-872503f37e02"),
				Metadata: map[string]interface{}{},
			},

			expectRes: `{"id":"169cbfe0-5162-11ed-9be1-872503f37e02","type":"","hostname":"","tech_prefix":"","tech_postfix":"","tech_headers":null,"name":"","detail":"","metadata":{},"codecs":"","health_status":"","health_checked_at":null,"result_code":"","tm_create":null,"tm_update":null,"tm_delete":null}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// create mock
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			h := &server{
				serviceHandler: mockSvc,
			}

			w := httptest.NewRecorder()
			_, r := gin.CreateTestContext(w)

			r.Use(func(c *gin.Context) {
				c.Set("auth_identity", tt.agent)
			})
			openapi_server.RegisterHandlers(r, h)

			req, _ := http.NewRequest("PUT", tt.reqQuery, bytes.NewBuffer(tt.reqBody))

			mockSvc.EXPECT().ProviderUpdate(req.Context(), tt.agent, tt.expectProviderID, &tt.expectProviderType, &tt.expectHostname, &tt.expectTechPrefix, &tt.expectTechPostfix, &tt.expectTechHeaders, &tt.expectName, &tt.expectDetail, nil).Return(tt.responseProvider, nil)

			r.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Errorf("Wrong match. expect: %d, got: %d", http.StatusOK, w.Code)
			}

			if w.Body.String() != tt.expectRes {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, w.Body)
			}

		})
	}
}

// Test_providersIDPut_InvalidID verifies that a malformed UUID in the
// path triggers INVALID_ARGUMENT / INVALID_ID before the servicehandler
// is consulted.
func Test_providersIDPut_InvalidID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	agent := auth.NewAgentIdentity(&amagent.Agent{
		Identity: commonidentity.Identity{
			ID: uuid.FromStringOrNil("2a2ec0ba-8004-11ec-aea5-439829c92a7c"),
		},
	})

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	h := &server{serviceHandler: mockSvc}

	w := httptest.NewRecorder()
	_, r := gin.CreateTestContext(w)
	r.Use(middleware.RequestID())
	r.Use(func(c *gin.Context) {
		c.Set("auth_identity", agent)
	})
	openapi_server.RegisterHandlers(r, h)

	// "not-a-uuid" passes the path-shape check but uuid.FromStringOrNil
	// returns uuid.Nil, so the handler rejects with INVALID_ID.
	req, _ := http.NewRequest(http.MethodPut, "/providers/not-a-uuid",
		bytes.NewBufferString(`{"type":"sip","hostname":"example.com","tech_prefix":"","tech_postfix":"","tech_headers":{},"name":"x","detail":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	assertErrorResponse(t, w, cerrors.StatusInvalidArgument, "INVALID_ID")
}
