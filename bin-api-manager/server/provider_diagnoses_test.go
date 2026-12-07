package server

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
	amproviderhelper "monorepo/bin-ai-manager/models/providerhelper"
	"monorepo/bin-api-manager/gens/openapi_server"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	rmdiagnosis "monorepo/bin-route-manager/models/diagnosis"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

const (
	diagTestProviderID  = "0c6f3dd3-929e-4d3b-8231-5e8c10db6c21"
	diagTestDiagnosisID = "6f1b0d3c-7a52-4f6b-9a4e-2d6f5f9c1a10"
)

func diagTestAgent() *auth.AuthIdentity {
	return auth.NewAgentIdentity(&amagent.Agent{
		Identity: commonidentity.Identity{
			ID: uuid.FromStringOrNil("2a2ec0ba-8004-11ec-aea5-439829c92a7c"),
		},
	})
}

func diagTestRouter(t *testing.T, agent *auth.AuthIdentity) (*gin.Engine, *httptest.ResponseRecorder, *servicehandler.MockServiceHandler) {
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	h := &server{serviceHandler: mockSvc}

	w := httptest.NewRecorder()
	_, r := gin.CreateTestContext(w)
	r.Use(func(c *gin.Context) {
		if agent != nil {
			c.Set("auth_identity", agent)
		}
	})
	openapi_server.RegisterHandlers(r, h)

	return r, w, mockSvc
}

func Test_providersIDDiagnosesPost(t *testing.T) {
	providerID := uuid.FromStringOrNil(diagTestProviderID)
	numberID := uuid.FromStringOrNil("2e8a5ff5-b4b0-4d5d-a453-7a0e32fd8e43")

	tests := []struct {
		name string
		body string

		expectCall      bool
		expectScenarios []rmdiagnosis.Scenario
		expectDest      string
		expectSource    string
		expectNumber    uuid.UUID
		expectObserve   bool
		svcErr          error

		expectCode int
		expectBody string
	}{
		{
			name:            "full body",
			body:            `{"scenarios":["static","invite_probe"],"destination":"+15550100001","source":"+15550100002","inbound_number_id":"2e8a5ff5-b4b0-4d5d-a453-7a0e32fd8e43","observe_inbound":true}`,
			expectCall:      true,
			expectScenarios: []rmdiagnosis.Scenario{rmdiagnosis.ScenarioStatic, rmdiagnosis.ScenarioInviteProbe},
			expectDest:      "+15550100001",
			expectSource:    "+15550100002",
			expectNumber:    numberID,
			expectObserve:   true,
			expectCode:      202,
		},
		{
			name:            "empty body runs the default",
			body:            ``,
			expectCall:      true,
			expectScenarios: []rmdiagnosis.Scenario{},
			expectCode:      202,
		},
		{
			name:       "broken json",
			body:       `{"scenarios":`,
			expectCode: 400,
			expectBody: "INVALID_JSON_BODY",
		},
		{
			name:       "wrong type",
			body:       `{"scenarios":"static"}`,
			expectCode: 400,
			expectBody: "INVALID_JSON_BODY",
		},
		{
			name:       "bad inbound number id",
			body:       `{"inbound_number_id":"not-a-uuid"}`,
			expectCode: 400,
			expectBody: "INVALID_ID",
		},
		{
			name:            "service refusal 429",
			body:            `{"scenarios":["real_call"]}`,
			expectCall:      true,
			expectScenarios: []rmdiagnosis.Scenario{rmdiagnosis.ScenarioRealCall},
			svcErr:          cerrors.ResourceExhausted(commonoutline.ServiceNameRouteManager, "rate_limit_real_call", "limit"),
			expectCode:      429,
			expectBody:      "rate_limit_real_call",
		},
		{
			name:            "service refusal 409",
			body:            `{}`,
			expectCall:      true,
			expectScenarios: []rmdiagnosis.Scenario{},
			svcErr:          cerrors.AlreadyExists(commonoutline.ServiceNameRouteManager, "diagnosis_running", "running"),
			expectCode:      409,
			expectBody:      "diagnosis_running",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := diagTestAgent()
			r, w, mockSvc := diagTestRouter(t, agent)

			req, _ := http.NewRequest("POST", "/providers/"+diagTestProviderID+"/diagnoses", bytes.NewBufferString(tt.body))
			req.Header.Set("Content-Type", "application/json")

			if tt.expectCall {
				var res *rmdiagnosis.WebhookMessage
				if tt.svcErr == nil {
					res = &rmdiagnosis.WebhookMessage{ID: uuid.FromStringOrNil(diagTestDiagnosisID), ProviderID: providerID, Status: rmdiagnosis.StatusRunning}
				}
				mockSvc.EXPECT().ProviderDiagnosisCreate(req.Context(), agent, providerID, tt.expectScenarios, tt.expectDest, tt.expectSource, tt.expectNumber, tt.expectObserve).Return(res, tt.svcErr)
			}

			r.ServeHTTP(w, req)
			if w.Code != tt.expectCode {
				t.Fatalf("Wrong code. expect: %d, got: %d, body: %s", tt.expectCode, w.Code, w.Body)
			}
			if tt.expectBody != "" && !strings.Contains(w.Body.String(), tt.expectBody) {
				t.Errorf("Wrong body. expect to contain: %s, got: %s", tt.expectBody, w.Body)
			}
			if tt.expectCode == 202 && strings.Contains(w.Body.String(), "customer_id") {
				t.Errorf("The body exposes customer_id: %s", w.Body)
			}
		})
	}
}

func Test_providersIDDiagnosesGet(t *testing.T) {
	providerID := uuid.FromStringOrNil(diagTestProviderID)
	diagnosisID := uuid.FromStringOrNil(diagTestDiagnosisID)

	tests := []struct {
		name string
		path string

		expectLatest bool
		expectCall   bool
		svcErr       error

		expectCode int
		expectBody string
	}{
		{name: "latest", path: "/providers/" + diagTestProviderID + "/diagnoses/latest", expectLatest: true, expectCall: true, expectCode: 200},
		{name: "by id", path: "/providers/" + diagTestProviderID + "/diagnoses/" + diagTestDiagnosisID, expectCall: true, expectCode: 200},
		{name: "bad diagnosis id", path: "/providers/" + diagTestProviderID + "/diagnoses/xyz", expectCode: 400, expectBody: "INVALID_ID"},
		{name: "bad provider id", path: "/providers/xyz/diagnoses/latest", expectCode: 400, expectBody: "INVALID_ID"},
		{name: "not found", path: "/providers/" + diagTestProviderID + "/diagnoses/latest", expectLatest: true, expectCall: true, svcErr: cerrors.NotFound(commonoutline.ServiceNameRouteManager, "NOT_FOUND", "none"), expectCode: 404},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := diagTestAgent()
			r, w, mockSvc := diagTestRouter(t, agent)

			req, _ := http.NewRequest("GET", tt.path, nil)

			if tt.expectCall {
				var res *rmdiagnosis.WebhookMessage
				if tt.svcErr == nil {
					res = &rmdiagnosis.WebhookMessage{ID: diagnosisID, ProviderID: providerID, Status: rmdiagnosis.StatusCompleted, Steps: []rmdiagnosis.Step{}}
				}
				if tt.expectLatest {
					mockSvc.EXPECT().ProviderDiagnosisGetLatest(req.Context(), agent, providerID).Return(res, tt.svcErr)
				} else {
					mockSvc.EXPECT().ProviderDiagnosisGet(req.Context(), agent, providerID, diagnosisID).Return(res, tt.svcErr)
				}
			}

			r.ServeHTTP(w, req)
			if w.Code != tt.expectCode {
				t.Fatalf("Wrong code. expect: %d, got: %d, body: %s", tt.expectCode, w.Code, w.Body)
			}
			if tt.expectBody != "" && !strings.Contains(w.Body.String(), tt.expectBody) {
				t.Errorf("Wrong body. expect to contain: %s, got: %s", tt.expectBody, w.Body)
			}
			if tt.expectCode == 200 && !strings.Contains(w.Body.String(), `"status":"completed"`) {
				t.Errorf("Wrong body: %s", w.Body)
			}
		})
	}
}

func Test_providersIDDiagnosesInterpretPost(t *testing.T) {
	providerID := uuid.FromStringOrNil(diagTestProviderID)
	diagnosisID := uuid.FromStringOrNil(diagTestDiagnosisID)

	t.Run("normal", func(t *testing.T) {
		agent := diagTestAgent()
		r, w, mockSvc := diagTestRouter(t, agent)

		req, _ := http.NewRequest("POST", "/providers/"+diagTestProviderID+"/diagnoses/"+diagTestDiagnosisID+"/interpret", nil)
		mockSvc.EXPECT().ProviderDiagnosisInterpret(req.Context(), agent, providerID, diagnosisID).Return(&amproviderhelper.InterpretResponse{
			Available: true,
			Message:   "Explanation.",
			Suggestions: []amproviderhelper.Suggestion{
				{Field: "codecs", CurrentValue: "PCMU,PCMA", SuggestedValue: "PCMU", Reason: "r", Basis: "rule"},
			},
		}, nil)

		r.ServeHTTP(w, req)
		expect := `{"available":true,"message":"Explanation.","suggestions":[{"field":"codecs","current_value":"PCMU,PCMA","suggested_value":"PCMU","reason":"r","basis":"rule"}]}`
		if w.Code != 200 || w.Body.String() != expect {
			t.Errorf("Wrong match.\nexpect: %s\ngot: %d %s", expect, w.Code, w.Body)
		}
	})

	t.Run("busy is 429", func(t *testing.T) {
		agent := diagTestAgent()
		r, w, mockSvc := diagTestRouter(t, agent)

		req, _ := http.NewRequest("POST", "/providers/"+diagTestProviderID+"/diagnoses/"+diagTestDiagnosisID+"/interpret", nil)
		mockSvc.EXPECT().ProviderDiagnosisInterpret(req.Context(), agent, providerID, diagnosisID).
			Return(nil, cerrors.ResourceExhausted(commonoutline.ServiceNameAIManager, amproviderhelper.ReasonBusy, "busy"))

		r.ServeHTTP(w, req)
		if w.Code != 429 || !strings.Contains(w.Body.String(), amproviderhelper.ReasonBusy) {
			t.Errorf("Wrong match. got: %d %s", w.Code, w.Body)
		}
	})

	t.Run("timeout is 503", func(t *testing.T) {
		agent := diagTestAgent()
		r, w, mockSvc := diagTestRouter(t, agent)

		req, _ := http.NewRequest("POST", "/providers/"+diagTestProviderID+"/diagnoses/"+diagTestDiagnosisID+"/interpret", nil)
		mockSvc.EXPECT().ProviderDiagnosisInterpret(req.Context(), agent, providerID, diagnosisID).
			Return(nil, cerrors.Unavailable(commonoutline.ServiceNameAPIManager, amproviderhelper.ReasonTimeout, "slow"))

		r.ServeHTTP(w, req)
		if w.Code != 503 || !strings.Contains(w.Body.String(), amproviderhelper.ReasonTimeout) {
			t.Errorf("Wrong match. got: %d %s", w.Code, w.Body)
		}
	})

	t.Run("bad id", func(t *testing.T) {
		r, w, _ := diagTestRouter(t, diagTestAgent())

		req, _ := http.NewRequest("POST", "/providers/"+diagTestProviderID+"/diagnoses/xyz/interpret", nil)
		r.ServeHTTP(w, req)
		if w.Code != 400 {
			t.Errorf("Wrong code. expect: 400, got: %d %s", w.Code, w.Body)
		}
	})
}

func Test_providerHelperStatusGet(t *testing.T) {
	t.Run("available", func(t *testing.T) {
		agent := diagTestAgent()
		r, w, mockSvc := diagTestRouter(t, agent)

		req, _ := http.NewRequest("GET", "/provider_helper/status", nil)
		mockSvc.EXPECT().ProviderHelperStatus(req.Context(), agent).Return(&amproviderhelper.StatusResponse{Available: true}, nil)

		r.ServeHTTP(w, req)
		if w.Code != 200 || w.Body.String() != `{"available":true}` {
			t.Errorf("Wrong match. got: %d %s", w.Code, w.Body)
		}
	})

	t.Run("no auth identity", func(t *testing.T) {
		r, w, _ := diagTestRouter(t, nil)

		req, _ := http.NewRequest("GET", "/provider_helper/status", nil)
		r.ServeHTTP(w, req)
		if w.Code != 401 {
			t.Errorf("Wrong code. expect: 401, got: %d %s", w.Code, w.Body)
		}
	})
}

// Test_providerDiagnoses_permissionDenied checks that a caller without the permission is refused with 403 on every
// diagnosis endpoint, and that the refusal reaches the client unchanged.
func Test_providerDiagnoses_permissionDenied(t *testing.T) {
	providerID := uuid.FromStringOrNil(diagTestProviderID)
	diagnosisID := uuid.FromStringOrNil(diagTestDiagnosisID)
	denied := fmt.Errorf("%w: user has no permission", serviceerrors.ErrPermissionDenied)
	base := "/providers/" + diagTestProviderID + "/diagnoses"

	tests := []struct {
		name   string
		method string
		path   string
		expect func(mockSvc *servicehandler.MockServiceHandler, req *http.Request, agent *auth.AuthIdentity)
	}{
		{
			name:   "create",
			method: "POST",
			path:   base,
			expect: func(m *servicehandler.MockServiceHandler, req *http.Request, a *auth.AuthIdentity) {
				m.EXPECT().ProviderDiagnosisCreate(req.Context(), a, providerID, []rmdiagnosis.Scenario{}, "", "", uuid.Nil, false).Return(nil, denied)
			},
		},
		{
			name:   "latest",
			method: "GET",
			path:   base + "/latest",
			expect: func(m *servicehandler.MockServiceHandler, req *http.Request, a *auth.AuthIdentity) {
				m.EXPECT().ProviderDiagnosisGetLatest(req.Context(), a, providerID).Return(nil, denied)
			},
		},
		{
			name:   "get",
			method: "GET",
			path:   base + "/" + diagTestDiagnosisID,
			expect: func(m *servicehandler.MockServiceHandler, req *http.Request, a *auth.AuthIdentity) {
				m.EXPECT().ProviderDiagnosisGet(req.Context(), a, providerID, diagnosisID).Return(nil, denied)
			},
		},
		{
			name:   "interpret",
			method: "POST",
			path:   base + "/" + diagTestDiagnosisID + "/interpret",
			expect: func(m *servicehandler.MockServiceHandler, req *http.Request, a *auth.AuthIdentity) {
				m.EXPECT().ProviderDiagnosisInterpret(req.Context(), a, providerID, diagnosisID).Return(nil, denied)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := diagTestAgent()
			r, w, mockSvc := diagTestRouter(t, agent)

			req, _ := http.NewRequest(tt.method, tt.path, bytes.NewBufferString(`{}`))
			req.Header.Set("Content-Type", "application/json")
			tt.expect(mockSvc, req, agent)

			r.ServeHTTP(w, req)
			if w.Code != 403 || !strings.Contains(w.Body.String(), "PERMISSION_DENIED") {
				t.Errorf("Wrong match. expect: 403 PERMISSION_DENIED, got: %d %s", w.Code, w.Body)
			}
		})
	}
}

func Test_providersIDDiagnosesStepPcapGet(t *testing.T) {
	providerID := uuid.FromStringOrNil(diagTestProviderID)
	diagnosisID := uuid.FromStringOrNil(diagTestDiagnosisID)
	path := func(step string) string {
		return "/providers/" + diagTestProviderID + "/diagnoses/" + diagTestDiagnosisID + "/steps/" + step + "/pcap"
	}

	tests := []struct {
		name string
		path string

		expectCall bool
		step       string
		svcData    []byte
		svcErr     error

		expectCode int
		expectBody string
	}{
		{
			name:       "normal",
			path:       path("signal.options"),
			expectCall: true,
			step:       "signal.options",
			svcData:    []byte{0xd4, 0xc3, 0xb2, 0xa1, 1, 2, 3},
			expectCode: 200,
		},
		{name: "bad provider id", path: "/providers/xyz/diagnoses/" + diagTestDiagnosisID + "/steps/signal.options/pcap", expectCode: 400, expectBody: "INVALID_ID"},
		{name: "bad diagnosis id", path: "/providers/" + diagTestProviderID + "/diagnoses/xyz/steps/signal.options/pcap", expectCode: 400, expectBody: "INVALID_ID"},
		{
			name:       "no packets is a 404 with the reason",
			path:       path("invite_probe.result"),
			expectCall: true,
			step:       "invite_probe.result",
			svcErr:     cerrors.NotFound(commonoutline.ServiceNameAPIManager, "PCAP_NO_PACKETS", "none"),
			expectCode: 404,
			expectBody: "PCAP_NO_PACKETS",
		},
		{
			name:       "not applicable is a 404 with the reason",
			path:       path("static.fields"),
			expectCall: true,
			step:       "static.fields",
			svcErr:     cerrors.NotFound(commonoutline.ServiceNameAPIManager, "PCAP_NOT_APPLICABLE", "none"),
			expectCode: 404,
			expectBody: "PCAP_NOT_APPLICABLE",
		},
		{
			name:       "a running step is a 409",
			path:       path("signal.options"),
			expectCall: true,
			step:       "signal.options",
			svcErr:     cerrors.FailedPrecondition(commonoutline.ServiceNameAPIManager, "STEP_RUNNING", "running"),
			expectCode: 409,
			expectBody: "STEP_RUNNING",
		},
		{
			name:       "an unknown step is a 404",
			path:       path("nope.step"),
			expectCall: true,
			step:       "nope.step",
			svcErr:     serviceerrors.ErrNotFound,
			expectCode: 404,
		},
		{
			name:       "an upstream failure is a 503",
			path:       path("signal.options"),
			expectCall: true,
			step:       "signal.options",
			svcErr:     serviceerrors.ErrServiceUnavailable,
			expectCode: 503,
		},
		{
			name:       "direct access is refused",
			path:       path("signal.options"),
			expectCall: true,
			step:       "signal.options",
			svcErr:     serviceerrors.ErrDirectAccessNotSupported,
			expectCode: 403,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := diagTestAgent()
			r, w, mockSvc := diagTestRouter(t, agent)

			req, _ := http.NewRequest("GET", tt.path, nil)
			if tt.expectCall {
				var data []byte
				if tt.svcErr == nil {
					data = tt.svcData
				}
				mockSvc.EXPECT().ProviderDiagnosisStepPcapGet(req.Context(), agent, providerID, diagnosisID, tt.step).Return(data, tt.svcErr)
			}

			r.ServeHTTP(w, req)
			if w.Code != tt.expectCode {
				t.Fatalf("Wrong code. expect: %d, got: %d, body: %s", tt.expectCode, w.Code, w.Body)
			}
			if tt.expectBody != "" && !strings.Contains(w.Body.String(), tt.expectBody) {
				t.Errorf("Wrong body. expect to contain: %s, got: %s", tt.expectBody, w.Body)
			}
			if tt.expectCode != 200 {
				return
			}

			if got := w.Header().Get("Content-Type"); got != "application/vnd.tcpdump.pcap" {
				t.Errorf("Wrong content type: %s", got)
			}
			expectName := `attachment; filename="diagnosis-6f1b0d3c-signal.options.pcap"`
			if got := w.Header().Get("Content-Disposition"); got != expectName {
				t.Errorf("Wrong content disposition. expect: %s, got: %s", expectName, got)
			}
			if !bytes.Equal(w.Body.Bytes(), tt.svcData) {
				t.Errorf("Wrong body: %x", w.Body.Bytes())
			}
		})
	}

	t.Run("no auth identity", func(t *testing.T) {
		r, w, _ := diagTestRouter(t, nil)
		req, _ := http.NewRequest("GET", path("signal.options"), nil)
		r.ServeHTTP(w, req)
		if w.Code != 401 {
			t.Errorf("Wrong code. expect: 401, got: %d, body: %s", w.Code, w.Body)
		}
	})
}
