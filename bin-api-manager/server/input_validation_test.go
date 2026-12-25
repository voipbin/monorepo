package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/mock/gomock"

	amai "monorepo/bin-ai-manager/models/ai"
	cmcontact "monorepo/bin-contact-manager/models/contact"

	"monorepo/bin-api-manager/gens/openapi_server"
	"monorepo/bin-api-manager/pkg/servicehandler"
)

func serveValidation(t *testing.T, expect func(m *servicehandler.MockServiceHandler), method, url, body string) int {
	t.Helper()

	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	if expect != nil {
		expect(mockSvc)
	}

	w := httptest.NewRecorder()
	_, r := gin.CreateTestContext(w)
	agent := s4Agent()
	r.Use(func(c *gin.Context) { c.Set("auth_identity", agent) })
	openapi_server.RegisterHandlers(r, &server{serviceHandler: mockSvc})

	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	return w.Code
}

func Test_campaignResourceIDs(t *testing.T) {
	const id = "7f000000-0000-0000-0000-000000000001"
	keys := []string{"outplan_id", "outdial_id", "queue_id", "next_campaign_id"}

	for _, key := range keys {
		body := `{"name":"n","detail":"d","type":"call","actions":[],"` + key + `":"not-a-uuid"}`
		for _, req := range []struct{ method, url string }{
			{http.MethodPost, "/campaigns"},
			{http.MethodPut, "/campaigns/" + id + "/resource_info"},
		} {
			if code := serveValidation(t, nil, req.method, req.url, body); code != http.StatusBadRequest {
				t.Errorf("%s %s with a malformed %s: %d, want: 400", req.method, req.url, key, code)
			}
		}
	}

	// empty and all-zero mean "none"
	body := `{"outplan_id":"","outdial_id":"00000000-0000-0000-0000-000000000000","queue_id":"","next_campaign_id":""}`
	code := serveValidation(t, func(m *servicehandler.MockServiceHandler) {
		m.EXPECT().CampaignUpdateResourceInfo(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
	}, http.MethodPut, "/campaigns/"+id+"/resource_info", body)
	if code != http.StatusOK {
		t.Errorf("empty ids: %d, want: 200", code)
	}
}

func Test_routeIDs(t *testing.T) {
	const valid = "7f000000-0000-0000-0000-000000000002"
	const global = "00000000-0000-0000-0000-000000000001"
	invalid := []string{"", "00000000-0000-0000-0000-000000000000", "not-a-uuid"}

	create := func(customerID, providerID string) string {
		return `{"customer_id":"` + customerID + `","provider_id":"` + providerID + `","name":"n","detail":"d","priority":1,"target":"all"}`
	}

	for _, v := range invalid {
		if code := serveValidation(t, nil, http.MethodPost, "/routes", create(v, valid)); code != http.StatusBadRequest {
			t.Errorf("create with customer_id %q: %d", v, code)
		}
		if code := serveValidation(t, nil, http.MethodPost, "/routes", create(valid, v)); code != http.StatusBadRequest {
			t.Errorf("create with provider_id %q: %d", v, code)
		}
		if code := serveValidation(t, nil, http.MethodPut, "/routes/"+valid, `{"provider_id":"`+v+`"}`); code != http.StatusBadRequest {
			t.Errorf("update with provider_id %q: %d", v, code)
		}
	}

	code := serveValidation(t, func(m *servicehandler.MockServiceHandler) {
		m.EXPECT().RouteCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
	}, http.MethodPost, "/routes", create(global, valid))
	if code != http.StatusOK {
		t.Errorf("default route: %d, want: 200", code)
	}
}

func Test_aiVADFields(t *testing.T) {
	const id = "7f000000-0000-0000-0000-000000000003"
	const body = `{"name":"n","detail":"d","engine_model":"openai.gpt-5","vad_config":{"confidence":0.5,"stop_secs":1},"smart_turn_enabled":true}`
	confidence, stopSecs := 0.5, float64(1)
	vad := &amai.VADConfig{Confidence: &confidence, StopSecs: &stopSecs}

	code := serveValidation(t, func(m *servicehandler.MockServiceHandler) {
		m.EXPECT().AICreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), vad, true).Return(nil, nil)
	}, http.MethodPost, "/ais", body)
	if code != http.StatusOK {
		t.Errorf("create: %d", code)
	}

	code = serveValidation(t, func(m *servicehandler.MockServiceHandler) {
		m.EXPECT().AIUpdate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), vad, true).Return(nil, nil)
	}, http.MethodPut, "/ais/"+id, body)
	if code != http.StatusOK {
		t.Errorf("update: %d", code)
	}
}

func Test_contactAddressListFilters(t *testing.T) {
	const contactID = "7f000000-0000-0000-0000-000000000004"
	const query = "?unresolved=true&contact_id=" + contactID + "&target=%2B15550001111"
	// unresolved wins over contact_id; "+" is kept
	want := map[string]any{"unresolved": true, "target": "+15550001111"}

	for url, expect := range map[string]func(m *servicehandler.MockServiceHandler){
		"/contact_addresses" + query: func(m *servicehandler.MockServiceHandler) {
			m.EXPECT().ContactAddressList(gomock.Any(), gomock.Any(), want, "", uint64(20)).Return([]cmcontact.Address{}, nil)
		},
		"/service_agents/contact_addresses" + query: func(m *servicehandler.MockServiceHandler) {
			m.EXPECT().ServiceAgentContactAddressList(gomock.Any(), gomock.Any(), want, "", uint64(20)).Return([]cmcontact.Address{}, nil)
		},
	} {
		if code := serveValidation(t, expect, http.MethodGet, url, ""); code != http.StatusOK {
			t.Errorf("%s: %d", url, code)
		}
	}
}
