package requesthandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	amproviderhelper "monorepo/bin-ai-manager/models/providerhelper"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	rmdiagnosis "monorepo/bin-route-manager/models/diagnosis"
)

func newProbeTestHandler(t *testing.T) (*requestHandler, *sockhandler.MockSockHandler) {
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)
	mockSock := sockhandler.NewMockSockHandler(mc)
	return &requestHandler{sock: mockSock}, mockSock
}

func Test_KamailioV1ProviderOptionsDiagnose(t *testing.T) {
	h, mockSock := newProbeTestHandler(t)

	mockSock.EXPECT().RequestPublish(gomock.Any(), "voip.kamailio.request", &sock.Request{
		URI:      "/v1/providers/options-diagnose",
		Method:   sock.RequestMethodPost,
		DataType: ContentTypeJSON,
		Data:     []byte(`{"hostname":"sip.example.com","count":3,"timeout_ms":5000}`),
	}).Return(&sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       []byte(`{"outcome":"completed","hostname":"sip.example.com","dns":{"result_code":"ok","ips":["192.0.2.10"]},"attempts":[{"result_code":"200","status":"healthy","rtt_ms":31,"probe_id":"vprobe-0123456789abcdef0123456789abcdef"},{"result_code":"no-response","status":"unhealthy","rtt_ms":5002}]}`),
	}, nil)

	res, err := h.KamailioV1ProviderOptionsDiagnose(context.Background(), "sip.example.com", 3, 5000)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.Outcome != "completed" || res.DNS.ResultCode != "ok" || len(res.DNS.IPs) != 1 || len(res.Attempts) != 2 || res.Attempts[1].ResultCode != "no-response" {
		t.Errorf("Wrong match. got: %+v", res)
	}
	if res.Attempts[0].ProbeID != "vprobe-0123456789abcdef0123456789abcdef" || res.Attempts[1].ProbeID != "" {
		t.Errorf("Wrong match. probe ids: %q, %q", res.Attempts[0].ProbeID, res.Attempts[1].ProbeID)
	}
}

func Test_KamailioV1ProviderInviteProbe(t *testing.T) {
	tests := []struct {
		name     string
		response *sock.Response

		expectErr        bool
		expectStatusCode int
		expectDetail     string
		expectOutcome    string
		expectProbeID    string
	}{
		{
			name: "ringing",
			response: &sock.Response{StatusCode: 200, DataType: "application/json",
				Data: []byte(`{"outcome":"ringing","provisional":[100,180],"final_code":487,"cancel_sent":true,"answered":false,"bye_sent":false}`)},
			expectOutcome: "ringing",
		},
		{
			name: "the probe id is kept",
			response: &sock.Response{StatusCode: 200, DataType: "application/json",
				Data: []byte(`{"outcome":"rejected","provisional":[100],"final_code":403,"cancel_sent":false,"answered":false,"bye_sent":false,"probe_id":"vprobe-0123456789abcdef0123456789abcdef"}`)},
			expectOutcome: "rejected",
			expectProbeID: "vprobe-0123456789abcdef0123456789abcdef",
		},
		{
			name:             "input refused keeps the detail name",
			response:         &sock.Response{StatusCode: 400, DataType: "application/json", Data: []byte(`{"detail":"invalid_header"}`)},
			expectErr:        true,
			expectStatusCode: 400,
			expectDetail:     "invalid_header",
		},
		{
			name:             "probe not configured",
			response:         &sock.Response{StatusCode: 503, DataType: "application/json", Data: []byte(`{}`)},
			expectErr:        true,
			expectStatusCode: 503,
		},
		{
			name:      "other status is an error",
			response:  &sock.Response{StatusCode: 500},
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockSock := newProbeTestHandler(t)

			mockSock.EXPECT().RequestPublish(gomock.Any(), "voip.kamailio.request", gomock.Any()).DoAndReturn(
				func(_ context.Context, _ string, req *sock.Request) (*sock.Response, error) {
					if req.URI != "/v1/providers/invite-probe" || req.Method != sock.RequestMethodPost {
						t.Errorf("Wrong match. got: %s %s", req.Method, req.URI)
					}
					return tt.response, nil
				})

			res, err := h.KamailioV1ProviderInviteProbe(context.Background(), &KamailioInviteProbeRequest{RURI: "sip:+15550100@sip.example.com", TimeoutMS: 15000})
			if tt.expectErr {
				if err == nil {
					t.Fatalf("Wrong match. expect: error, got: %+v", res)
				}
				var probeErr *KamailioProbeError
				if tt.expectStatusCode != 0 {
					if !errors.As(err, &probeErr) || probeErr.StatusCode != tt.expectStatusCode || probeErr.Detail != tt.expectDetail {
						t.Errorf("Wrong match. got: %v", err)
					}
				}
				return
			}
			if err != nil || res.Outcome != tt.expectOutcome || res.ProbeID != tt.expectProbeID {
				t.Errorf("Wrong match. err: %v, res: %+v", err, res)
			}
		})
	}
}

func Test_KamailioV1ProviderPSTNAllowed(t *testing.T) {
	h, mockSock := newProbeTestHandler(t)

	mockSock.EXPECT().RequestPublish(gomock.Any(), "voip.kamailio.request", &sock.Request{
		URI:      "/v1/providers/pstn-allowed",
		Method:   sock.RequestMethodPost,
		DataType: ContentTypeJSON,
		Data:     []byte(`{"ip":"203.0.113.9"}`),
	}).Return(&sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{"ip":"203.0.113.9","allowed":true}`)}, nil)

	allowed, err := h.KamailioV1ProviderPSTNAllowed(context.Background(), "203.0.113.9")
	if err != nil || !allowed {
		t.Errorf("Wrong match. allowed: %v, err: %v", allowed, err)
	}
}

func Test_KamailioProbeError_Error(t *testing.T) {
	e := &KamailioProbeError{StatusCode: 400, Detail: "invalid_ruri"}
	if got := e.Error(); got != "kamailio probe refused. status: 400, detail: invalid_ruri" {
		t.Errorf("Wrong match. got: %s", got)
	}
}

func Test_CallV1DialPreview(t *testing.T) {
	h, mockSock := newProbeTestHandler(t)
	providerID := uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111")

	mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", &sock.Request{
		URI:      "/v1/dial-previews",
		Method:   sock.RequestMethodPost,
		DataType: ContentTypeJSON,
		Data:     []byte(`{"provider_id":"11111111-1111-1111-1111-111111111111","destination":"+15550100"}`),
	}).Return(&sock.Response{StatusCode: 200, DataType: "application/json",
		Data: []byte(`{"request_uri":"sip:99+15550100@sip.example.com;transport=udp","dial_string":"pjsip/call-out/sip:99+15550100@sip.example.com;transport=udp","headers":[{"name":"X-A","value":"b"}],"skipped_headers":[],"codecs":"PCMU"}`)}, nil)

	res, err := h.CallV1DialPreview(context.Background(), providerID, "+15550100")
	if err != nil || res.RequestURI != "sip:99+15550100@sip.example.com;transport=udp" || len(res.Headers) != 1 {
		t.Errorf("Wrong match. res: %+v, err: %v", res, err)
	}
}

func Test_CallV1CallRTPStats(t *testing.T) {
	h, mockSock := newProbeTestHandler(t)
	callID := uuid.FromStringOrNil("22222222-2222-2222-2222-222222222222")

	mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", &sock.Request{
		URI:    "/v1/calls/22222222-2222-2222-2222-222222222222/rtp-stats",
		Method: sock.RequestMethodGet, DataType: ContentTypeJSON,
	}).Return(&sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{"available":true,"inbound_packets":10,"outbound_packets":12}`)}, nil)

	res, err := h.CallV1CallRTPStats(context.Background(), callID)
	if err != nil || !res.Available || res.InboundPackets != 10 || res.OutboundPackets != 12 {
		t.Errorf("Wrong match. res: %+v, err: %v", res, err)
	}
}

func Test_CallV1CallDialrouteStats(t *testing.T) {
	routeID := uuid.FromStringOrNil("66666666-6666-6666-6666-666666666666")
	start := time.Date(2026, 12, 7, 3, 4, 5, 0, time.UTC)
	end := time.Date(2026, 12, 8, 3, 4, 5, 0, time.UTC)

	t.Run("ok", func(t *testing.T) {
		h, mockSock := newProbeTestHandler(t)
		mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", &sock.Request{
			URI:      "/v1/calls/dialroute-stats",
			Method:   sock.RequestMethodPost,
			DataType: ContentTypeJSON,
			Data:     []byte(`{"dialroute_ids":["66666666-6666-6666-6666-666666666666"],"tm_start":"2026-12-07T03:04:05.000000Z","tm_end":"2026-12-08T03:04:05.000000Z"}`),
		}).Return(&sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{"total":5,"answered":3,"hangup_reasons":{"normal":3,"failed":2}}`)}, nil)

		res, err := h.CallV1CallDialrouteStats(context.Background(), []uuid.UUID{routeID}, start, end)
		if err != nil || res.Total != 5 || res.Answered != 3 || res.HangupReasons["failed"] != 2 {
			t.Errorf("Wrong match. res: %+v, err: %v", res, err)
		}
	})

	t.Run("typed refusal is returned as a VoipbinError", func(t *testing.T) {
		h, mockSock := newProbeTestHandler(t)
		ve := cerrors.ResourceExhausted(commonoutline.ServiceNameCallManager, "DIALROUTE_STATS_BUSY", "busy")
		refusal, errConv := cerrors.ToResponse(ve)
		if errConv != nil {
			t.Fatalf("could not build the refusal. err: %v", errConv)
		}
		mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", gomock.Any()).Return(refusal, nil)

		_, err := h.CallV1CallDialrouteStats(context.Background(), []uuid.UUID{routeID}, start, end)

		var got *cerrors.VoipbinError
		if !errors.As(err, &got) || got.Status != cerrors.StatusResourceExhausted {
			t.Errorf("Wrong match. expect: resource exhausted, got: %v", err)
		}
	})

	t.Run("an older call-manager answers 404", func(t *testing.T) {
		h, mockSock := newProbeTestHandler(t)
		mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", gomock.Any()).Return(&sock.Response{StatusCode: 404}, nil)

		if _, err := h.CallV1CallDialrouteStats(context.Background(), []uuid.UUID{routeID}, start, end); !errors.Is(err, ErrNotFound) {
			t.Errorf("Wrong match. expect: ErrNotFound, got: %v", err)
		}
	})
}

func Test_RouteV1ProviderDiagnosis(t *testing.T) {
	providerID := uuid.FromStringOrNil("33333333-3333-3333-3333-333333333333")
	customerID := uuid.FromStringOrNil("44444444-4444-4444-4444-444444444444")
	diagnosisID := uuid.FromStringOrNil("55555555-5555-5555-5555-555555555555")
	body := []byte(`{"id":"55555555-5555-5555-5555-555555555555","provider_id":"33333333-3333-3333-3333-333333333333","status":"running","scenarios":["signal"],"steps":[]}`)
	ok := &sock.Response{StatusCode: 200, DataType: "application/json", Data: body}

	t.Run("create", func(t *testing.T) {
		h, mockSock := newProbeTestHandler(t)
		mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.route-manager.request", gomock.Any()).DoAndReturn(
			func(_ context.Context, _ string, req *sock.Request) (*sock.Response, error) {
				if req.URI != "/v1/providers/33333333-3333-3333-3333-333333333333/diagnoses" || req.Method != sock.RequestMethodPost {
					t.Errorf("Wrong match. got: %s %s", req.Method, req.URI)
				}
				return ok, nil
			})
		res, err := h.RouteV1ProviderDiagnosisCreate(context.Background(), providerID, customerID, []rmdiagnosis.Scenario{rmdiagnosis.ScenarioSignal}, "", "", uuid.Nil, false)
		if err != nil || res.ID != diagnosisID || res.Status != rmdiagnosis.StatusRunning {
			t.Errorf("Wrong match. res: %+v, err: %v", res, err)
		}
	})

	t.Run("get and latest", func(t *testing.T) {
		h, mockSock := newProbeTestHandler(t)
		mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.route-manager.request", &sock.Request{
			URI: "/v1/providers/33333333-3333-3333-3333-333333333333/diagnoses/55555555-5555-5555-5555-555555555555", Method: sock.RequestMethodGet, DataType: ContentTypeJSON,
		}).Return(ok, nil)
		mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.route-manager.request", &sock.Request{
			URI: "/v1/providers/33333333-3333-3333-3333-333333333333/diagnoses/latest", Method: sock.RequestMethodGet, DataType: ContentTypeJSON,
		}).Return(ok, nil)

		if res, err := h.RouteV1ProviderDiagnosisGet(context.Background(), providerID, diagnosisID); err != nil || res.ID != diagnosisID {
			t.Errorf("Wrong match. res: %+v, err: %v", res, err)
		}
		if res, err := h.RouteV1ProviderDiagnosisGetLatest(context.Background(), providerID); err != nil || res.ID != diagnosisID {
			t.Errorf("Wrong match. res: %+v, err: %v", res, err)
		}
	})

	t.Run("not found", func(t *testing.T) {
		h, mockSock := newProbeTestHandler(t)
		mockSock.EXPECT().RequestPublish(gomock.Any(), gomock.Any(), gomock.Any()).Return(&sock.Response{StatusCode: 404}, nil)
		if _, err := h.RouteV1ProviderDiagnosisGetLatest(context.Background(), providerID); err == nil {
			t.Errorf("Wrong match. expect: error")
		}
	})
}

func Test_AIV1ProviderHelper(t *testing.T) {
	customerID := uuid.FromStringOrNil("44444444-4444-4444-4444-444444444444")

	t.Run("interpret", func(t *testing.T) {
		h, mockSock := newProbeTestHandler(t)
		mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.ai-manager.request", gomock.Any()).DoAndReturn(
			func(_ context.Context, _ string, req *sock.Request) (*sock.Response, error) {
				if req.URI != amproviderhelper.URIInterpret || req.Method != sock.RequestMethodPost {
					t.Errorf("Wrong match. got: %s %s", req.Method, req.URI)
				}
				return &sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{"available":true,"message":"ok","suggestions":[]}`)}, nil
			})
		res, err := h.AIV1ProviderHelperInterpret(context.Background(), customerID, &amproviderhelper.InterpretRequest{})
		if err != nil || !res.Available || res.Message != "ok" {
			t.Errorf("Wrong match. res: %+v, err: %v", res, err)
		}
	})

	t.Run("status", func(t *testing.T) {
		h, mockSock := newProbeTestHandler(t)
		mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.ai-manager.request", &sock.Request{
			URI: amproviderhelper.URIStatus, Method: sock.RequestMethodGet,
		}).Return(&sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{"available":false}`)}, nil)
		res, err := h.AIV1ProviderHelperStatus(context.Background())
		if err != nil || res.Available {
			t.Errorf("Wrong match. res: %+v, err: %v", res, err)
		}
	})
}
