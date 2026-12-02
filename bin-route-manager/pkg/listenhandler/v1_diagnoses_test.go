package listenhandler

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-route-manager/models/diagnosis"
	"monorepo/bin-route-manager/pkg/diagnosishandler"
)

var (
	diagProviderID  = uuid.FromStringOrNil("22222222-0000-4000-8000-000000000001")
	diagDiagnosisID = uuid.FromStringOrNil("44444444-0000-4000-8000-000000000001")
	diagCustomerID  = uuid.FromStringOrNil("11111111-0000-4000-8000-000000000001")
	diagNumberID    = uuid.FromStringOrNil("33333333-0000-4000-8000-000000000001")
)

func testDiagnosis() *diagnosis.Diagnosis {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return &diagnosis.Diagnosis{
		ID:          diagDiagnosisID,
		ProviderID:  diagProviderID,
		CustomerID:  diagCustomerID,
		Status:      diagnosis.StatusRunning,
		Scenarios:   []diagnosis.Scenario{diagnosis.ScenarioStatic},
		Destination: "+821055550100",
		Steps:       []diagnosis.Step{},
		TMCreate:    &now,
		TMUpdate:    &now,
	}
}

func Test_v1ProvidersIDDiagnosesPost(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDiag := diagnosishandler.NewMockDiagnosisHandler(mc)
	h := &listenHandler{diagnosisHandler: mockDiag}

	d := testDiagnosis()
	mockDiag.EXPECT().Start(gomock.Any(), diagCustomerID, diagProviderID,
		[]diagnosis.Scenario{diagnosis.ScenarioStatic, diagnosis.ScenarioInviteProbe}, "+821055550100", "+821055550199", diagNumberID, true).Return(d, nil)

	body := `{"customer_id":"11111111-0000-4000-8000-000000000001","scenarios":["static","invite_probe"],"destination":"+821055550100","source":"+821055550199","inbound_number_id":"33333333-0000-4000-8000-000000000001","observe_inbound":true}`
	res, err := h.processRequest(&sock.Request{
		URI:      "/v1/providers/22222222-0000-4000-8000-000000000001/diagnoses",
		Method:   sock.RequestMethodPost,
		DataType: "application/json",
		Data:     []byte(body),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 202 || res.DataType != "application/json" {
		t.Fatalf("wrong response: %d %s", res.StatusCode, res.DataType)
	}

	var got diagnosis.Diagnosis
	if err := json.Unmarshal(res.Data, &got); err != nil || got.ID != d.ID || got.Destination != d.Destination {
		t.Errorf("wrong body: %v %s", err, res.Data)
	}
}

func Test_v1ProvidersIDDiagnosesPost_errors(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		err    error
		expect int
	}{
		{"bad body", `{bad`, nil, 400},
		{"running", `{}`, cerrors.AlreadyExists("route-manager", "diagnosis_running", "running"), 409},
		{"rate limit", `{}`, cerrors.ResourceExhausted("route-manager", "rate_limit_real_call", "limit"), 429},
		{"not found", `{}`, cerrors.NotFound("route-manager", "PROVIDER_NOT_FOUND", "x"), 404},
		{"invalid", `{}`, cerrors.InvalidArgument("route-manager", "X", "x"), 400},
		{"unavailable", `{}`, cerrors.Unavailable("route-manager", "X", "x"), 503},
		{"other", `{}`, errors.New("boom"), 400},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockDiag := diagnosishandler.NewMockDiagnosisHandler(mc)
			h := &listenHandler{diagnosisHandler: mockDiag}

			if tt.name != "bad body" {
				mockDiag.EXPECT().Start(gomock.Any(), gomock.Any(), diagProviderID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, tt.err)
			}

			res, err := h.processRequest(&sock.Request{
				URI:    "/v1/providers/22222222-0000-4000-8000-000000000001/diagnoses",
				Method: sock.RequestMethodPost,
				Data:   []byte(tt.body),
			})
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != tt.expect {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expect, res.StatusCode)
			}
		})
	}
}

func Test_v1ProvidersIDDiagnosesGet(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockDiag := diagnosishandler.NewMockDiagnosisHandler(mc)
	h := &listenHandler{diagnosisHandler: mockDiag}

	d := testDiagnosis()
	mockDiag.EXPECT().GetLatest(gomock.Any(), diagProviderID).Return(d, nil)
	mockDiag.EXPECT().Get(gomock.Any(), diagProviderID, diagDiagnosisID).Return(d, nil)

	for _, uri := range []string{
		"/v1/providers/22222222-0000-4000-8000-000000000001/diagnoses/latest",
		"/v1/providers/22222222-0000-4000-8000-000000000001/diagnoses/44444444-0000-4000-8000-000000000001",
	} {
		res, err := h.processRequest(&sock.Request{URI: uri, Method: sock.RequestMethodGet})
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("%s: %v %v", uri, res, err)
		}
		var got diagnosis.Diagnosis
		if err := json.Unmarshal(res.Data, &got); err != nil || got.ID != d.ID {
			t.Errorf("%s: wrong body", uri)
		}
	}
}

func Test_v1ProvidersIDDiagnosesGet_errors(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockDiag := diagnosishandler.NewMockDiagnosisHandler(mc)
	h := &listenHandler{diagnosisHandler: mockDiag}

	mockDiag.EXPECT().GetLatest(gomock.Any(), diagProviderID).Return(nil, cerrors.NotFound("route-manager", "DIAGNOSIS_NOT_FOUND", "x"))
	mockDiag.EXPECT().Get(gomock.Any(), diagProviderID, diagDiagnosisID).Return(nil, cerrors.NotFound("route-manager", "DIAGNOSIS_NOT_FOUND", "x"))

	for _, uri := range []string{
		"/v1/providers/22222222-0000-4000-8000-000000000001/diagnoses/latest",
		"/v1/providers/22222222-0000-4000-8000-000000000001/diagnoses/44444444-0000-4000-8000-000000000001",
	} {
		res, err := h.processRequest(&sock.Request{URI: uri, Method: sock.RequestMethodGet})
		if err != nil || res.StatusCode != 404 {
			t.Errorf("%s: %v %v", uri, res, err)
		}
	}
}

// The routes of the diagnoses do not shadow, and are not shadowed by, the provider routes.
func Test_diagnosisRoutes_regexOrder(t *testing.T) {
	const p = "/v1/providers/22222222-0000-4000-8000-000000000001"
	const d = "44444444-0000-4000-8000-000000000001"

	if regV1ProvidersID.MatchString(p+"/diagnoses") || regV1ProvidersID.MatchString(p+"/diagnoses/latest") {
		t.Errorf("the provider route must not match a diagnoses uri")
	}
	if !regV1ProvidersID.MatchString(p) || regV1ProvidersIDDiagnoses.MatchString(p) {
		t.Errorf("the provider uri must stay a provider uri")
	}
	if regV1ProvidersIDDiagnosesID.MatchString(p+"/diagnoses/latest") || regV1ProvidersIDDiagnosesLatest.MatchString(p+"/diagnoses/"+d) {
		t.Errorf("latest and id routes must not overlap")
	}
	if !isDiagnosisURI(p+"/diagnoses") || !isDiagnosisURI(p+"/diagnoses/latest") || !isDiagnosisURI(p+"/diagnoses/"+d) || isDiagnosisURI(p) || isDiagnosisURI("/v1/providers") {
		t.Errorf("wrong isDiagnosisURI")
	}
}

// Test_diagnosis_noNumbersInTheLog checks that neither the request body nor the report reaches the log.
func Test_diagnosis_noNumbersInTheLog(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockDiag := diagnosishandler.NewMockDiagnosisHandler(mc)
	h := &listenHandler{diagnosisHandler: mockDiag}

	hook := logtest.NewGlobal()
	defer hook.Reset()
	old := logrus.GetLevel()
	logrus.SetLevel(logrus.DebugLevel)
	defer logrus.SetLevel(old)

	mockDiag.EXPECT().Start(gomock.Any(), gomock.Any(), diagProviderID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(testDiagnosis(), nil)
	mockDiag.EXPECT().GetLatest(gomock.Any(), diagProviderID).Return(nil, errors.New("fail"))

	_, _ = h.processRequest(&sock.Request{
		URI:    "/v1/providers/22222222-0000-4000-8000-000000000001/diagnoses",
		Method: sock.RequestMethodPost,
		Data:   []byte(`{"destination":"+821055550100","source":"+821055550199"}`),
	})
	_, _ = h.processRequest(&sock.Request{
		URI:    "/v1/providers/22222222-0000-4000-8000-000000000001/diagnoses/latest",
		Method: sock.RequestMethodGet,
	})

	for _, entry := range hook.AllEntries() {
		line, _ := entry.String()
		for _, secret := range []string{"821055550100", "821055550199"} {
			if strings.Contains(line, secret) {
				t.Errorf("a number is in the log: %s", line)
			}
		}
	}
	if len(hook.AllEntries()) == 0 {
		t.Errorf("expected log entries")
	}
}
