package servicehandler

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	amagent "monorepo/bin-agent-manager/models/agent"
	amproviderhelper "monorepo/bin-ai-manager/models/providerhelper"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"
	rmdiagnosis "monorepo/bin-route-manager/models/diagnosis"
	rmprovider "monorepo/bin-route-manager/models/provider"
)

var (
	testDiagCustomerID  = uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c")
	testDiagProviderID  = uuid.FromStringOrNil("0c6f3dd3-929e-4d3b-8231-5e8c10db6c21")
	testDiagOtherID     = uuid.FromStringOrNil("1d7f4ee4-a3af-4e4c-9342-6f9d21ec7d32")
	testDiagDiagnosisID = uuid.FromStringOrNil("6f1b0d3c-7a52-4f6b-9a4e-2d6f5f9c1a10")
)

func diagAgent(perm amagent.Permission) *auth.AuthIdentity {
	return auth.NewAgentIdentity(&amagent.Agent{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"),
			CustomerID: testDiagCustomerID,
		},
		Permission: perm,
	})
}

func Test_shapeOf(t *testing.T) {
	tests := []struct {
		in     string
		expect string
	}{
		{"", ""},
		{"9", "9"},
		{"00123#", "99999#"},
		{"acc-4821", "aaa-9999"},
		{"Ab_9*#", "aa_9*#"},
		{"+82 10", "+99 99"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got := shapeOf(tt.in)
			if got != tt.expect {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.expect, got)
			}
			if len([]rune(got)) != len([]rune(tt.in)) {
				t.Errorf("The length changed. in: %q, got: %q", tt.in, got)
			}
		})
	}
}

func Test_providerHelperSettings(t *testing.T) {
	p := &rmprovider.Provider{
		Hostname:    "sip.example.com",
		TechPrefix:  "1234#",
		TechPostfix: "ab",
		Codecs:      "PCMU,PCMA",
		TechHeaders: map[string]string{"X-Zeta": "secret-zeta", "X-Alpha": "secret-alpha"},
	}

	got := providerHelperSettings(p)
	expect := amproviderhelper.Settings{
		Hostname:         "sip.example.com",
		TechPrefixShape:  "9999#",
		TechPostfixShape: "aa",
		Codecs:           "PCMU,PCMA",
		TechHeaderNames:  []string{"X-Alpha", "X-Zeta"},
	}
	if !reflect.DeepEqual(got, expect) {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expect, got)
	}
}

func Test_ProviderDiagnosisAccessDenied(t *testing.T) {
	tests := []struct {
		name   string
		agent  *auth.AuthIdentity
		expect error
	}{
		{"no permission", diagAgent(amagent.PermissionCustomerAdmin), serviceerrors.ErrPermissionDenied},
		{"direct access", auth.NewDirectIdentity(&auth.DirectScope{CustomerID: testDiagCustomerID}), serviceerrors.ErrDirectAccessNotSupported},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			// no request handler call is expected: gomock fails on any.
			h := &serviceHandler{reqHandler: requesthandler.NewMockRequestHandler(mc)}
			ctx := context.Background()

			calls := map[string]func() error{
				"create": func() error {
					_, err := h.ProviderDiagnosisCreate(ctx, tt.agent, testDiagProviderID, nil, "", "", uuid.Nil, false)
					return err
				},
				"get": func() error {
					_, err := h.ProviderDiagnosisGet(ctx, tt.agent, testDiagProviderID, testDiagDiagnosisID)
					return err
				},
				"latest": func() error {
					_, err := h.ProviderDiagnosisGetLatest(ctx, tt.agent, testDiagProviderID)
					return err
				},
				"pcap": func() error {
					_, err := h.ProviderDiagnosisStepPcapGet(ctx, tt.agent, testDiagProviderID, testDiagDiagnosisID, rmdiagnosis.StepSignalOptions)
					return err
				},
				"interpret": func() error {
					_, err := h.ProviderDiagnosisInterpret(ctx, tt.agent, testDiagProviderID, testDiagDiagnosisID)
					return err
				},
				"status": func() error {
					_, err := h.ProviderHelperStatus(ctx, tt.agent)
					return err
				},
			}
			for name, f := range calls {
				if err := f(); !errors.Is(err, tt.expect) {
					t.Errorf("%s: wrong match. expect: %v, got: %v", name, tt.expect, err)
				}
			}
		})
	}
}

func Test_ProviderDiagnosisCreate(t *testing.T) {
	agent := diagAgent(amagent.PermissionProjectSuperAdmin)
	numberID := uuid.FromStringOrNil("2e8a5ff5-b4b0-4d5d-a453-7a0e32fd8e43")

	t.Run("normal passes every argument and the customer id", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}
		ctx := context.Background()

		scenarios := []rmdiagnosis.Scenario{rmdiagnosis.ScenarioStatic, rmdiagnosis.ScenarioInviteProbe}
		mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(&rmprovider.Provider{}, nil)
		mockReq.EXPECT().RouteV1ProviderDiagnosisCreate(ctx, testDiagProviderID, testDiagCustomerID, scenarios, "+15550100001", "+15550100002", numberID, true).
			Return(&rmdiagnosis.Diagnosis{
				ID:         testDiagDiagnosisID,
				ProviderID: testDiagProviderID,
				CustomerID: testDiagCustomerID,
				Status:     rmdiagnosis.StatusRunning,
			}, nil)

		res, err := h.ProviderDiagnosisCreate(ctx, agent, testDiagProviderID, scenarios, "+15550100001", "+15550100002", numberID, true)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		expect := &rmdiagnosis.WebhookMessage{ID: testDiagDiagnosisID, ProviderID: testDiagProviderID, Status: rmdiagnosis.StatusRunning}
		if !reflect.DeepEqual(res, expect) {
			t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expect, res)
		}
		// the external view has no customer id
		b, _ := json.Marshal(res)
		if strings.Contains(string(b), "customer_id") {
			t.Errorf("The customer id is exposed: %s", b)
		}
	})

	t.Run("empty scenarios are passed on", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}
		ctx := context.Background()

		mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(&rmprovider.Provider{}, nil)
		mockReq.EXPECT().RouteV1ProviderDiagnosisCreate(ctx, testDiagProviderID, testDiagCustomerID, []rmdiagnosis.Scenario{}, "", "", uuid.Nil, false).
			Return(&rmdiagnosis.Diagnosis{ProviderID: testDiagProviderID}, nil)

		if _, err := h.ProviderDiagnosisCreate(ctx, agent, testDiagProviderID, []rmdiagnosis.Scenario{}, "", "", uuid.Nil, false); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("unknown scenario", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h := &serviceHandler{reqHandler: requesthandler.NewMockRequestHandler(mc)}

		_, err := h.ProviderDiagnosisCreate(context.Background(), agent, testDiagProviderID, []rmdiagnosis.Scenario{"bogus"}, "", "", uuid.Nil, false)
		var ve *cerrors.VoipbinError
		if !errors.As(err, &ve) || ve.Reason != "INVALID_SCENARIO" {
			t.Errorf("Wrong match. expect: INVALID_SCENARIO, got: %v", err)
		}
	})

	t.Run("provider not found", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}
		ctx := context.Background()

		mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(nil, errors.New("not found"))

		_, err := h.ProviderDiagnosisCreate(ctx, agent, testDiagProviderID, nil, "", "", uuid.Nil, false)
		if !errors.Is(err, serviceerrors.ErrNotFound) {
			t.Errorf("Wrong match. expect: not found, got: %v", err)
		}
	})

	t.Run("route-manager refusal is passed on", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}
		ctx := context.Background()

		refusal := cerrors.ResourceExhausted(commonoutline.ServiceNameRouteManager, "rate_limit_real_call", "limit")
		mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(&rmprovider.Provider{}, nil)
		mockReq.EXPECT().RouteV1ProviderDiagnosisCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, refusal)

		_, err := h.ProviderDiagnosisCreate(ctx, agent, testDiagProviderID, nil, "", "", uuid.Nil, false)
		if !errors.Is(err, refusal) {
			t.Errorf("Wrong match. expect: %v, got: %v", refusal, err)
		}
	})
}

func Test_ProviderDiagnosisGet(t *testing.T) {
	agent := diagAgent(amagent.PermissionProjectSuperAdmin)

	tests := []struct {
		name string

		providerErr error
		diagnosis   *rmdiagnosis.Diagnosis
		diagErr     error
		latest      bool

		expectErr error
	}{
		{name: "normal", diagnosis: &rmdiagnosis.Diagnosis{ID: testDiagDiagnosisID, ProviderID: testDiagProviderID}},
		{name: "latest normal", latest: true, diagnosis: &rmdiagnosis.Diagnosis{ID: testDiagDiagnosisID, ProviderID: testDiagProviderID}},
		{name: "provider not found", providerErr: errors.New("x"), expectErr: serviceerrors.ErrNotFound},
		{name: "provider mismatch", diagnosis: &rmdiagnosis.Diagnosis{ID: testDiagDiagnosisID, ProviderID: testDiagOtherID}, expectErr: serviceerrors.ErrNotFound},
		{name: "latest provider mismatch", latest: true, diagnosis: &rmdiagnosis.Diagnosis{ProviderID: testDiagOtherID}, expectErr: serviceerrors.ErrNotFound},
		{name: "diagnosis not found", diagErr: serviceerrors.ErrNotFound, expectErr: serviceerrors.ErrNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}
			ctx := context.Background()

			if tt.providerErr != nil {
				mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(nil, tt.providerErr)
			} else {
				mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(&rmprovider.Provider{}, nil)
				if tt.latest {
					mockReq.EXPECT().RouteV1ProviderDiagnosisGetLatest(ctx, testDiagProviderID).Return(tt.diagnosis, tt.diagErr)
				} else {
					mockReq.EXPECT().RouteV1ProviderDiagnosisGet(ctx, testDiagProviderID, testDiagDiagnosisID).Return(tt.diagnosis, tt.diagErr)
				}
			}

			var res *rmdiagnosis.WebhookMessage
			var err error
			if tt.latest {
				res, err = h.ProviderDiagnosisGetLatest(ctx, agent, testDiagProviderID)
			} else {
				res, err = h.ProviderDiagnosisGet(ctx, agent, testDiagProviderID, testDiagDiagnosisID)
			}

			if tt.expectErr != nil {
				if !errors.Is(err, tt.expectErr) {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !reflect.DeepEqual(res, tt.diagnosis.ConvertWebhookMessage()) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.diagnosis.ConvertWebhookMessage(), res)
			}
		})
	}
}

func testDiagnosisWithSecrets() *rmdiagnosis.Diagnosis {
	return &rmdiagnosis.Diagnosis{
		ID:          testDiagDiagnosisID,
		ProviderID:  testDiagProviderID,
		CustomerID:  testDiagCustomerID,
		Destination: "+15550100001",
		Source:      "+15550100002",
		Steps: []rmdiagnosis.Step{
			{
				ID:       rmdiagnosis.StepStaticPreview,
				Scenario: rmdiagnosis.ScenarioStatic,
				Status:   rmdiagnosis.StepStatusPass,
				Summary:  "Preview built.",
				HintCode: "",
				Evidence: map[string]any{
					rmdiagnosis.EvRequestURIShape: "sip:<prefix><number>@<host>",
					rmdiagnosis.EvRequestURI:      "sip:123+15550100001@sip.example.com",
					rmdiagnosis.EvHeaders:         map[string]any{"X-Account": "secret-header-value"},
					rmdiagnosis.EvHeaderNames:     []any{"X-Account"},
				},
			},
		},
	}
}

func testProviderWithSecrets() *rmprovider.Provider {
	return &rmprovider.Provider{
		Hostname:    "sip.example.com",
		TechPrefix:  "4821",
		TechPostfix: "#",
		Codecs:      "PCMU,PCMA",
		TechHeaders: map[string]string{"X-Account": "secret-header-value", "X-Auth": "another-secret"},
	}
}

func Test_ProviderDiagnosisInterpret(t *testing.T) {
	agent := diagAgent(amagent.PermissionProjectSuperAdmin)

	t.Run("normal fills current_value and sends no secret", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}
		ctx := context.Background()

		mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(testProviderWithSecrets(), nil)
		mockReq.EXPECT().RouteV1ProviderDiagnosisGet(ctx, testDiagProviderID, testDiagDiagnosisID).Return(testDiagnosisWithSecrets(), nil)

		var sent *amproviderhelper.InterpretRequest
		mockReq.EXPECT().AIV1ProviderHelperInterpret(ctx, testDiagCustomerID, gomock.Any()).DoAndReturn(
			func(_ context.Context, _ uuid.UUID, req *amproviderhelper.InterpretRequest) (*amproviderhelper.InterpretResponse, error) {
				sent = req
				return &amproviderhelper.InterpretResponse{
					Available: true,
					Message:   "Explanation.",
					Suggestions: []amproviderhelper.Suggestion{
						{Field: "hostname", CurrentValue: "model-made-up", SuggestedValue: "sip2.example.com", Basis: "rule"},
						{Field: "tech_prefix", SuggestedValue: "9", Basis: "inference"},
						{Field: "tech_postfix", SuggestedValue: "", Basis: "inference"},
						{Field: "codecs", SuggestedValue: "PCMU", Basis: "rule"},
						{Field: "tech_headers", SuggestedValue: "X-Account", Basis: "inference"},
						{Field: "unknown", Basis: "inference"},
					},
				}, nil
			})

		res, err := h.ProviderDiagnosisInterpret(ctx, agent, testDiagProviderID, testDiagDiagnosisID)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}

		got := map[string]string{}
		for _, s := range res.Suggestions {
			got[s.Field] = s.CurrentValue
		}
		expect := map[string]string{
			"hostname":     "sip.example.com",
			"tech_prefix":  "4821",
			"tech_postfix": "#",
			"codecs":       "PCMU,PCMA",
			"tech_headers": "X-Account,X-Auth",
			"unknown":      "",
		}
		if !reflect.DeepEqual(got, expect) {
			t.Errorf("Wrong current values.\nexpect: %v\ngot: %v", expect, got)
		}

		// what the model receives: shapes and names only
		if sent.Provider.TechPrefixShape != "9999" || sent.Provider.TechPostfixShape != "#" {
			t.Errorf("Wrong shapes: %+v", sent.Provider)
		}
		if !reflect.DeepEqual(sent.Provider.TechHeaderNames, []string{"X-Account", "X-Auth"}) {
			t.Errorf("Wrong header names: %v", sent.Provider.TechHeaderNames)
		}
		b, _ := json.Marshal(sent)
		for _, secret := range []string{"secret-header-value", "another-secret", "4821", "+15550100001", "+15550100002", "sip:123", "customer_id", testDiagCustomerID.String()} {
			if strings.Contains(string(b), secret) {
				t.Errorf("The AI request holds %q: %s", secret, b)
			}
		}
		if len(sent.Steps) != 1 || sent.Steps[0].Evidence[rmdiagnosis.EvRequestURIShape] == nil {
			t.Errorf("Wrong steps: %+v", sent.Steps)
		}
	})

	t.Run("helper unavailable becomes available false", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}
		ctx := context.Background()

		mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(testProviderWithSecrets(), nil)
		mockReq.EXPECT().RouteV1ProviderDiagnosisGet(ctx, testDiagProviderID, testDiagDiagnosisID).Return(testDiagnosisWithSecrets(), nil)
		mockReq.EXPECT().AIV1ProviderHelperInterpret(ctx, testDiagCustomerID, gomock.Any()).
			Return(nil, cerrors.Unavailable(commonoutline.ServiceNameAIManager, amproviderhelper.ReasonNotConfigured, "no key"))

		res, err := h.ProviderDiagnosisInterpret(ctx, agent, testDiagProviderID, testDiagDiagnosisID)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		expect := &amproviderhelper.InterpretResponse{Available: false, Message: "", Suggestions: []amproviderhelper.Suggestion{}}
		if !reflect.DeepEqual(res, expect) {
			t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expect, res)
		}
		b, _ := json.Marshal(res)
		if string(b) != `{"available":false,"message":"","suggestions":[]}` {
			t.Errorf("Wrong JSON: %s", b)
		}
	})

	t.Run("helper errors", func(t *testing.T) {
		busy := cerrors.ResourceExhausted(commonoutline.ServiceNameAIManager, amproviderhelper.ReasonBusy, "busy")
		tests := []struct {
			name         string
			err          error
			expectReason string
			expectSame   bool
		}{
			{"busy passes through", busy, amproviderhelper.ReasonBusy, true},
			{"temporary unavailable passes through", cerrors.Unavailable(commonoutline.ServiceNameAIManager, amproviderhelper.ReasonUnavailable, "try again"), amproviderhelper.ReasonUnavailable, true},
			{"deadline", context.DeadlineExceeded, amproviderhelper.ReasonTimeout, false},
			{"other error passes through", errors.New("rpc failed"), "", true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				mc := gomock.NewController(t)
				defer mc.Finish()
				mockReq := requesthandler.NewMockRequestHandler(mc)
				h := &serviceHandler{reqHandler: mockReq}
				ctx := context.Background()

				mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(testProviderWithSecrets(), nil)
				mockReq.EXPECT().RouteV1ProviderDiagnosisGet(ctx, testDiagProviderID, testDiagDiagnosisID).Return(testDiagnosisWithSecrets(), nil)
				mockReq.EXPECT().AIV1ProviderHelperInterpret(ctx, testDiagCustomerID, gomock.Any()).Return(nil, tt.err)

				_, err := h.ProviderDiagnosisInterpret(ctx, agent, testDiagProviderID, testDiagDiagnosisID)
				if err == nil {
					t.Fatal("expect an error")
				}
				if tt.expectSame && !errors.Is(err, tt.err) {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.err, err)
				}
				if tt.expectReason != "" {
					var ve *cerrors.VoipbinError
					if !errors.As(err, &ve) || ve.Reason != tt.expectReason {
						t.Errorf("Wrong reason. expect: %s, got: %v", tt.expectReason, err)
					}
				}
			})
		}
	})

	t.Run("a running report is refused before any model call", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}
		ctx := context.Background()

		running := testDiagnosisWithSecrets()
		running.Status = rmdiagnosis.StatusRunning
		mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(testProviderWithSecrets(), nil)
		mockReq.EXPECT().RouteV1ProviderDiagnosisGet(ctx, testDiagProviderID, testDiagDiagnosisID).Return(running, nil)

		if _, err := h.ProviderDiagnosisInterpret(ctx, agent, testDiagProviderID, testDiagDiagnosisID); err == nil {
			t.Errorf("Wrong match. expect: error")
		}
	})

	t.Run("diagnosis of another provider", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}
		ctx := context.Background()

		other := testDiagnosisWithSecrets()
		other.ProviderID = testDiagOtherID
		mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(testProviderWithSecrets(), nil)
		mockReq.EXPECT().RouteV1ProviderDiagnosisGet(ctx, testDiagProviderID, testDiagDiagnosisID).Return(other, nil)

		_, err := h.ProviderDiagnosisInterpret(ctx, agent, testDiagProviderID, testDiagDiagnosisID)
		if !errors.Is(err, serviceerrors.ErrNotFound) {
			t.Errorf("Wrong match. expect: not found, got: %v", err)
		}
	})

	t.Run("provider not found", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}
		ctx := context.Background()

		mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(nil, errors.New("x"))

		_, err := h.ProviderDiagnosisInterpret(ctx, agent, testDiagProviderID, testDiagDiagnosisID)
		if !errors.Is(err, serviceerrors.ErrNotFound) {
			t.Errorf("Wrong match. expect: not found, got: %v", err)
		}
	})
}

func Test_ProviderHelperStatus(t *testing.T) {
	agent := diagAgent(amagent.PermissionProjectSuperAdmin)

	tests := []struct {
		name   string
		res    *amproviderhelper.StatusResponse
		err    error
		expect bool
	}{
		{"available", &amproviderhelper.StatusResponse{Available: true}, nil, true},
		{"not available", &amproviderhelper.StatusResponse{Available: false}, nil, false},
		{"rpc error", nil, errors.New("down"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}
			ctx := context.Background()

			mockReq.EXPECT().AIV1ProviderHelperStatus(ctx).Return(tt.res, tt.err)

			res, err := h.ProviderHelperStatus(ctx, agent)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.Available != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, res.Available)
			}
		})
	}
}

func Test_ProviderDiagnosisCreate_historyScenario(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq}
	ctx := context.Background()
	agent := diagAgent(amagent.PermissionProjectSuperAdmin)

	scenarios := []rmdiagnosis.Scenario{rmdiagnosis.ScenarioHistory}
	mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(&rmprovider.Provider{}, nil)
	mockReq.EXPECT().RouteV1ProviderDiagnosisCreate(ctx, testDiagProviderID, testDiagCustomerID, scenarios, "", "", uuid.Nil, false).
		Return(&rmdiagnosis.Diagnosis{ID: testDiagDiagnosisID, ProviderID: testDiagProviderID, Status: rmdiagnosis.StatusRunning}, nil)

	if _, err := h.ProviderDiagnosisCreate(ctx, agent, testDiagProviderID, scenarios, "", "", uuid.Nil, false); err != nil {
		t.Errorf("Wrong match. history must be accepted, got: %v", err)
	}
}
