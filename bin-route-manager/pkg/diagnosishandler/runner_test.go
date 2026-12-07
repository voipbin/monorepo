package diagnosishandler

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	cmcall "monorepo/bin-call-manager/models/call"
	cmchannel "monorepo/bin-call-manager/models/channel"
	cmdialroutestat "monorepo/bin-call-manager/models/dialroutestat"
	cmdialspec "monorepo/bin-call-manager/models/dialspec"
	cmrtpstat "monorepo/bin-call-manager/models/rtpstat"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmflow "monorepo/bin-flow-manager/models/flow"
	tmsipmessage "monorepo/bin-timeline-manager/models/sipmessage"

	"monorepo/bin-route-manager/models/diagnosis"
	"monorepo/bin-route-manager/models/provider"
	"monorepo/bin-route-manager/models/providercall"
	"monorepo/bin-route-manager/models/route"
)

func okOptions() *requesthandler.KamailioOptionsDiagnoseResult {
	return &requesthandler.KamailioOptionsDiagnoseResult{
		Outcome:  "completed",
		DNS:      requesthandler.KamailioDNSResult{ResultCode: "ok", IPs: []string{"192.0.2.10"}},
		Attempts: att("200", "200", "200"),
	}
}

func testSpec() *cmdialspec.DialSpec {
	return &cmdialspec.DialSpec{
		RequestURI:  "sip:00" + "821055550100@sip.example.com;transport=udp",
		Headers:     []cmdialspec.Header{{Name: "X-Account", Value: "secret-account-77"}},
		CodecHeader: &cmdialspec.Header{Name: "VBOUT-CODECS", Value: "pcmu,pcma"},
	}
}

func Test_run_defaultScenarios_AC1(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()

	// Strict mocks: the INVITE probe, the call creation and the providercall are not expected, so a call to any of
	// them fails the test. The dial preview is not expected either (no destination).
	e.req.EXPECT().KamailioV1ProviderOptionsDiagnose(gomock.Any(), "sip.example.com", 3, 5000).Return(okOptions(), nil)
	e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), "192.0.2.10").Return(true, nil)

	d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, nil, "", "", uuid.Nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != diagnosis.StatusRunning || len(d.Steps) != 0 || d.Steps == nil {
		t.Errorf("the answer must be the running report with no step: %+v", d)
	}
	if len(d.Scenarios) != 3 {
		t.Errorf("wrong default scenarios: %v", d.Scenarios)
	}

	got := e.waitDone(t, d.ID)
	if got.Status != diagnosis.StatusCompleted {
		t.Errorf("wrong status: %s", got.Status)
	}
	expect := []string{diagnosis.StepStaticFields, diagnosis.StepStaticTech, diagnosis.StepStaticHealth, diagnosis.StepSignalDNS, diagnosis.StepSignalOptions, diagnosis.StepInboundAllowlist}
	if ids := stepIDs(got); strings.Join(ids, ",") != strings.Join(expect, ",") {
		t.Errorf("wrong steps: %v", ids)
	}
	for _, s := range got.Steps {
		if s.Status != diagnosis.StepStatusPass {
			t.Errorf("step %s: %s %s", s.ID, s.Status, s.HintCode)
		}
	}
	if e.cache.locked(lockKey(testProviderID)) {
		t.Errorf("the lock must be released")
	}
	if e.cache.counter(counterKey(diagnosis.ScenarioInviteProbe, testProviderID)) != 0 || e.cache.counter(counterKey(diagnosis.ScenarioRealCall, testProviderID)) != 0 {
		t.Errorf("the default scenarios must not take a counter")
	}
}

func Test_run_allScenariosWithoutCost(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()
	flow := uuid.Must(uuid.NewV4())
	e.req.EXPECT().NumberV1NumberGet(gomock.Any(), testNumberID).Return(e.number(testCustomerID, flow), nil)
	e.req.EXPECT().CallV1DialPreview(gomock.Any(), testProviderID, testDestination).Return(testSpec(), nil)
	e.route.EXPECT().DialrouteList(gomock.Any(), testCustomerID, "+82", nil).Return([]*route.Route{{ProviderID: uuid.Must(uuid.NewV4())}, {ProviderID: testProviderID}}, nil)
	e.req.EXPECT().KamailioV1ProviderOptionsDiagnose(gomock.Any(), "sip.example.com", 3, 5000).Return(okOptions(), nil)
	e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), "192.0.2.10").Return(true, nil)

	var polls atomic.Int32
	e.req.EXPECT().CallV1CallList(gomock.Any(), "", uint64(20), map[cmcall.Field]any{
		cmcall.FieldCustomerID: testCustomerID,
		cmcall.FieldDirection:  cmcall.DirectionIncoming,
	}).DoAndReturn(func(context.Context, string, uint64, map[cmcall.Field]any) ([]cmcall.Call, error) {
		if polls.Add(1) < 3 {
			return nil, nil
		}
		old := time.Now().Add(-time.Hour)
		now := time.Now()
		return []cmcall.Call{
			{Destination: commonaddress.Address{Target: "+821055550123"}, TMCreate: &old},                                                          // before the start
			{Destination: commonaddress.Address{Target: "+821000000000"}, TMCreate: &now},                                                          // another number
			{Destination: commonaddress.Address{Target: "+821055550123"}, TMCreate: &now, ChannelID: "ch1", ActiveflowID: uuid.Must(uuid.NewV4())}, // the call
		}, nil
	}).AnyTimes()
	e.req.EXPECT().CallV1ChannelGet(gomock.Any(), "ch1").Return(&cmchannel.Channel{SIPData: map[string]string{"source_ip": "192.0.2.77"}}, nil)

	d, err := e.h.Start(context.Background(), testCustomerID, testProviderID,
		[]diagnosis.Scenario{diagnosis.ScenarioStatic, diagnosis.ScenarioSignal, diagnosis.ScenarioInbound},
		testDestination, "", testNumberID, true)
	if err != nil {
		t.Fatal(err)
	}

	got := e.waitDone(t, d.ID)
	if got.Status != diagnosis.StatusCompleted {
		t.Fatalf("wrong status: %s", got.Status)
	}
	expect := "static.fields,static.tech,static.health,static.preview,signal.dns,signal.options,inbound.allowlist,inbound.number,inbound.observe"
	if strings.Join(stepIDs(got), ",") != expect {
		t.Fatalf("wrong steps: %v", stepIDs(got))
	}
	for _, s := range got.Steps {
		if s.Status != diagnosis.StepStatusPass {
			t.Errorf("step %s: %s %s", s.ID, s.Status, s.HintCode)
		}
	}

	prev := stepByID(got, diagnosis.StepStaticPreview)
	if prev.Evidence[diagnosis.EvProviderPosition] != 2 || prev.Evidence[diagnosis.EvRoutesTotal] != 2 {
		t.Errorf("wrong route evidence: %v", prev.Evidence)
	}

	obs := stepByID(got, diagnosis.StepInboundObserve)
	if obs.Evidence[diagnosis.EvObserveUntil] == nil || obs.Evidence[diagnosis.EvFlowStarted] != true || obs.Evidence[diagnosis.EvSourceIP] != "192.0.2.77" {
		t.Errorf("wrong observe evidence: %v", obs.Evidence)
	}
	if obs.Evidence[diagnosis.EvCallID] == nil || obs.Evidence[diagnosis.EvArrived] != true {
		t.Errorf("wrong observe evidence: %v", obs.Evidence)
	}
}

func Test_run_observe_variants(t *testing.T) {
	scenarios := []diagnosis.Scenario{diagnosis.ScenarioInbound}

	run := func(t *testing.T, e *testEnv, flow uuid.UUID) *diagnosis.Diagnosis {
		e.expectProvider()
		e.req.EXPECT().NumberV1NumberGet(gomock.Any(), testNumberID).Return(e.number(testCustomerID, flow), nil)
		e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), gomock.Any()).Return(false, nil)
		d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, scenarios, "", "", testNumberID, true)
		if err != nil {
			t.Fatal(err)
		}
		return e.waitDone(t, d.ID)
	}

	t.Run("none arrives", func(t *testing.T) {
		e := newTestEnv(t)
		e.req.EXPECT().CallV1CallList(gomock.Any(), "", uint64(20), gomock.Any()).Return(nil, nil).AnyTimes()
		got := run(t, e, uuid.Nil)

		allow := stepByID(got, diagnosis.StepInboundAllowlist)
		if allow.Status != diagnosis.StepStatusWarn || allow.HintCode != hintInboundIPNotAllowed {
			t.Errorf("wrong allowlist: %s %s", allow.Status, allow.HintCode)
		}
		num := stepByID(got, diagnosis.StepInboundNumber)
		if num.Status != diagnosis.StepStatusWarn || num.HintCode != hintNoCallFlow {
			t.Errorf("wrong number: %s %s", num.Status, num.HintCode)
		}
		obs := stepByID(got, diagnosis.StepInboundObserve)
		if obs.Status != diagnosis.StepStatusFail || obs.HintCode != hintNoInboundSeen {
			t.Errorf("wrong observe: %s %s", obs.Status, obs.HintCode)
		}
		if ids := stepIDs(got); ids[len(ids)-1] != diagnosis.StepInboundObserve {
			t.Errorf("the observation must be the last step: %v", ids)
		}
	})

	t.Run("every poll fails", func(t *testing.T) {
		e := newTestEnv(t)
		e.req.EXPECT().CallV1CallList(gomock.Any(), "", uint64(20), gomock.Any()).Return(nil, errors.New("rpc down")).AnyTimes()
		got := run(t, e, uuid.Must(uuid.NewV4()))

		obs := stepByID(got, diagnosis.StepInboundObserve)
		if obs.Status != diagnosis.StepStatusSkipped || obs.HintCode != hintCheckUnavailable {
			t.Errorf("wrong observe: %s %s", obs.Status, obs.HintCode)
		}
	})

	t.Run("source ip unknown", func(t *testing.T) {
		e := newTestEnv(t)
		e.req.EXPECT().CallV1CallList(gomock.Any(), "", uint64(20), gomock.Any()).DoAndReturn(func(context.Context, string, uint64, map[cmcall.Field]any) ([]cmcall.Call, error) {
			now := time.Now()
			return []cmcall.Call{{Destination: commonaddress.Address{Target: "+821055550123"}, TMCreate: &now, ChannelID: "ch2"}}, nil
		})
		e.req.EXPECT().CallV1ChannelGet(gomock.Any(), "ch2").Return(nil, errors.New("not found"))
		got := run(t, e, uuid.Must(uuid.NewV4()))

		obs := stepByID(got, diagnosis.StepInboundObserve)
		if obs.Status != diagnosis.StepStatusPass || obs.Evidence[diagnosis.EvSourceIPKnown] != false || obs.Evidence[diagnosis.EvFlowStarted] != false {
			t.Errorf("wrong observe: %s %v", obs.Status, obs.Evidence)
		}
	})
}

func Test_run_signalFailures(t *testing.T) {
	tests := []struct {
		name string
		res  *requesthandler.KamailioOptionsDiagnoseResult
		err  error
		hint string
	}{
		{"503", nil, &requesthandler.KamailioProbeError{StatusCode: 503, Detail: "probe_not_configured"}, hintProbeUnavailable},
		{"rpc error", nil, errors.New("timeout"), hintCheckUnavailable},
		{"busy", &requesthandler.KamailioOptionsDiagnoseResult{Outcome: "check-failed", Detail: "busy"}, nil, hintProbeBusy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.expectProvider()
			e.req.EXPECT().KamailioV1ProviderOptionsDiagnose(gomock.Any(), "sip.example.com", 3, 5000).Return(tt.res, tt.err)

			d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioSignal}, "", "", uuid.Nil, false)
			if err != nil {
				t.Fatal(err)
			}
			got := e.waitDone(t, d.ID)
			if got.Status != diagnosis.StatusCompleted {
				t.Errorf("an unavailable check does not stop the run: %s", got.Status)
			}
			for _, id := range []string{diagnosis.StepSignalDNS, diagnosis.StepSignalOptions} {
				s := stepByID(got, id)
				if s.Status != diagnosis.StepStatusSkipped || s.HintCode != tt.hint {
					t.Errorf("%s: %s %s", id, s.Status, s.HintCode)
				}
			}
		})
	}
}

func Test_run_allowlist(t *testing.T) {
	run := func(t *testing.T, e *testEnv) *diagnosis.Step {
		e.expectProvider()
		d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioInbound}, "", "", uuid.Nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return stepByID(e.waitDone(t, d.ID), diagnosis.StepInboundAllowlist)
	}

	t.Run("lookup fails", func(t *testing.T) {
		e := newTestEnv(t)
		e.h.resolver = &stubResolver{err: errors.New("no such host")}
		s := run(t, e)
		if s.Status != diagnosis.StepStatusFail || s.HintCode != hintDNSFailure {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})

	t.Run("an address that is not IPv4 and no AAAA answer is a dns failure", func(t *testing.T) {
		e := newTestEnv(t)
		e.h.resolver = &stubResolver{ips: []string{"2001:db8::1"}}
		s := run(t, e)
		if s.Status != diagnosis.StepStatusFail || s.HintCode != hintDNSFailure {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})

	t.Run("six addresses: four are checked in order, two are omitted", func(t *testing.T) {
		e := newTestEnv(t)
		e.h.resolver = &stubResolver{ips: []string{"192.0.2.6", "192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5", "192.0.2.1"}}
		gomock.InOrder(
			e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), "192.0.2.1").Return(true, nil),
			e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), "192.0.2.2").Return(false, nil),
			e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), "192.0.2.3").Return(true, nil),
			e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), "192.0.2.4").Return(true, nil),
		)
		s := run(t, e)
		if s.Status != diagnosis.StepStatusWarn || s.HintCode != hintInboundIPNotAllowed {
			t.Fatalf("wrong: %s %s", s.Status, s.HintCode)
		}
		if s.Evidence[diagnosis.EvIPsOmitted] != float64(2) && s.Evidence[diagnosis.EvIPsOmitted] != 2 {
			t.Errorf("wrong omitted: %v", s.Evidence)
		}
	})

	t.Run("503 on the allow list", func(t *testing.T) {
		e := newTestEnv(t)
		e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), "192.0.2.10").Return(false, &requesthandler.KamailioProbeError{StatusCode: 503})
		s := run(t, e)
		if s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintAllowListUnreadable {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})

	t.Run("other error on the allow list", func(t *testing.T) {
		e := newTestEnv(t)
		e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), "192.0.2.10").Return(false, errors.New("timeout"))
		s := run(t, e)
		if s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintCheckUnavailable {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})
}

func Test_run_staticPreviewFailures(t *testing.T) {
	t.Run("preview rpc fails", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		e.req.EXPECT().CallV1DialPreview(gomock.Any(), testProviderID, testDestination).Return(nil, errors.New("rpc"))
		d, _ := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioStatic}, testDestination, "", uuid.Nil, false)
		got := e.waitDone(t, d.ID)
		s := stepByID(got, diagnosis.StepStaticPreview)
		if s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintCheckUnavailable || got.Status != diagnosis.StatusCompleted {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})

	t.Run("route list fails and the provider is missing in it", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		e.req.EXPECT().CallV1DialPreview(gomock.Any(), testProviderID, testDestination).Return(testSpec(), nil)
		e.route.EXPECT().DialrouteList(gomock.Any(), testCustomerID, "+82", nil).Return(nil, errors.New("db"))
		d, _ := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioStatic}, testDestination, "", uuid.Nil, false)
		s := stepByID(e.waitDone(t, d.ID), diagnosis.StepStaticPreview)
		if s.Status != diagnosis.StepStatusPass {
			t.Errorf("a route list that cannot be read does not fail the preview: %s", s.Status)
		}
		if _, ok := s.Evidence[diagnosis.EvRoutesTotal]; ok {
			t.Errorf("no route evidence expected")
		}
	})

	t.Run("provider not in the route list", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		e.req.EXPECT().CallV1DialPreview(gomock.Any(), testProviderID, testDestination).Return(testSpec(), nil)
		e.route.EXPECT().DialrouteList(gomock.Any(), testCustomerID, "+82", nil).Return([]*route.Route{{ProviderID: uuid.Must(uuid.NewV4())}}, nil)
		d, _ := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioStatic}, testDestination, "", uuid.Nil, false)
		s := stepByID(e.waitDone(t, d.ID), diagnosis.StepStaticPreview)
		if s.Status != diagnosis.StepStatusWarn || s.HintCode != hintProviderNotInRoute {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})
}

func Test_run_inviteProbe(t *testing.T) {
	invKey := counterKey(diagnosis.ScenarioInviteProbe, testProviderID)

	tests := []struct {
		name    string
		preview func(e *testEnv)
		probe   *requesthandler.KamailioInviteProbeResult
		probeEr error
		status  diagnosis.StepStatus
		hint    string
		counter int // after the run
	}{
		{"ringing", nil, &requesthandler.KamailioInviteProbeResult{Outcome: "ringing", FinalCode: 487, Provisional: []int{100, 180}, ProbeID: testProbeID1}, nil, diagnosis.StepStatusPass, "", 1},
		{"answered", nil, &requesthandler.KamailioInviteProbeResult{Outcome: "answered", Answered: true}, nil, diagnosis.StepStatusWarn, hintAnsweredBillable, 1},
		{"rejected 404", nil, &requesthandler.KamailioInviteProbeResult{Outcome: "rejected", FinalCode: 404}, nil, diagnosis.StepStatusFail, hintNumberOrTechPrefix, 1},
		{"no response", nil, &requesthandler.KamailioInviteProbeResult{Outcome: "no-response"}, nil, diagnosis.StepStatusFail, hintNoProvisionalResponse, 1},
		{"timeout", nil, &requesthandler.KamailioInviteProbeResult{Outcome: "timeout"}, nil, diagnosis.StepStatusWarn, hintNoProgress, 1},
		{"dns failure is refunded", nil, &requesthandler.KamailioInviteProbeResult{Outcome: "dns-failure"}, nil, diagnosis.StepStatusFail, hintDNSFailure, 0},
		{"busy is refunded", nil, &requesthandler.KamailioInviteProbeResult{Outcome: "check-failed", Detail: "busy"}, nil, diagnosis.StepStatusSkipped, hintProbeBusy, 0},
		{"check failed keeps the counter", nil, &requesthandler.KamailioInviteProbeResult{Outcome: "check-failed", Detail: "transport"}, nil, diagnosis.StepStatusSkipped, hintCheckUnavailable, 1},
		{"400 is refunded", nil, nil, &requesthandler.KamailioProbeError{StatusCode: 400, Detail: "invalid_header"}, diagnosis.StepStatusSkipped, hintProbeInputRefused, 0},
		{"503 is refunded", nil, nil, &requesthandler.KamailioProbeError{StatusCode: 503}, diagnosis.StepStatusSkipped, hintProbeUnavailable, 0},
		{"rpc error keeps the counter", nil, nil, errors.New("timeout"), diagnosis.StepStatusSkipped, hintCheckUnavailable, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.expectProvider()
			e.req.EXPECT().CallV1DialPreview(gomock.Any(), testProviderID, testDestination).Return(testSpec(), nil)

			var sent *requesthandler.KamailioInviteProbeRequest
			e.req.EXPECT().KamailioV1ProviderInviteProbe(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, r *requesthandler.KamailioInviteProbeRequest) (*requesthandler.KamailioInviteProbeResult, error) {
					sent = r
					return tt.probe, tt.probeEr
				})

			d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, testDestination, "", uuid.Nil, false)
			if err != nil {
				t.Fatal(err)
			}
			if e.cache.counter(invKey) != 1 {
				t.Fatalf("the counter is taken at the admission")
			}

			got := e.waitDone(t, d.ID)
			s := stepByID(got, diagnosis.StepInviteProbeResult)
			if s.Status != tt.status || s.HintCode != tt.hint {
				t.Errorf("Wrong match. expect: %s %q, got: %s %q", tt.status, tt.hint, s.Status, s.HintCode)
			}
			if e.cache.counter(invKey) != tt.counter {
				t.Errorf("counter: expect %d, got %d", tt.counter, e.cache.counter(invKey))
			}
			if got.Status != diagnosis.StatusCompleted {
				t.Errorf("wrong status: %s", got.Status)
			}
			if tt.probe != nil && tt.probe.ProbeID != "" {
				if ids, _ := s.Evidence[diagnosis.EvSIPCallIDs].([]string); len(ids) != 1 || ids[0] != tt.probe.ProbeID {
					t.Errorf("wrong SIP Call-IDs: %v", s.Evidence[diagnosis.EvSIPCallIDs])
				}
			}

			// what was sent: the request URI, the tech header lines only, a minimal SDP, no From and To
			if sent.RURI != testSpec().RequestURI || len(sent.Headers) != 1 || sent.Headers[0] != "X-Account: secret-account-77" {
				t.Errorf("wrong request: %+v", sent)
			}
			for _, h := range sent.Headers {
				if strings.Contains(h, "VBOUT-CODECS") {
					t.Errorf("the codec header must not be sent")
				}
			}
			if sent.From != "" || sent.To != "" || sent.TimeoutMS != 15000 {
				t.Errorf("wrong request: %+v", sent)
			}
			if !strings.Contains(sent.SDP, "m=audio 9 RTP/AVP 0 8\r\n") || !strings.HasPrefix(sent.SDP, "v=0\r\n") {
				t.Errorf("wrong SDP: %q", sent.SDP)
			}
		})
	}
}

func Test_run_inviteProbe_notSent(t *testing.T) {
	invKey := counterKey(diagnosis.ScenarioInviteProbe, testProviderID)

	t.Run("preview fails", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		e.req.EXPECT().CallV1DialPreview(gomock.Any(), testProviderID, testDestination).Return(nil, errors.New("rpc"))
		d, _ := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, testDestination, "", uuid.Nil, false)
		s := stepByID(e.waitDone(t, d.ID), diagnosis.StepInviteProbeResult)
		if s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintCheckUnavailable || e.cache.counter(invKey) != 0 {
			t.Errorf("wrong: %s %s %d", s.Status, s.HintCode, e.cache.counter(invKey))
		}
	})

	t.Run("input the probe cannot take", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		spec := testSpec()
		spec.Headers = []cmdialspec.Header{{Name: "X-Name", Value: "bad\r\nvalue"}}
		e.req.EXPECT().CallV1DialPreview(gomock.Any(), testProviderID, testDestination).Return(spec, nil)
		// no InviteProbe expected: it must not be sent
		d, _ := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, testDestination, "", uuid.Nil, false)
		s := stepByID(e.waitDone(t, d.ID), diagnosis.StepInviteProbeResult)
		if s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintProbeInputRefused || e.cache.counter(invKey) != 0 {
			t.Errorf("wrong: %s %s %d", s.Status, s.HintCode, e.cache.counter(invKey))
		}
	})

	t.Run("more than eight headers are named", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		spec := testSpec()
		spec.Headers = nil
		for i := 0; i < 10; i++ {
			spec.Headers = append(spec.Headers, cmdialspec.Header{Name: "X-H" + string(rune('A'+i)), Value: "v"})
		}
		e.req.EXPECT().CallV1DialPreview(gomock.Any(), testProviderID, testDestination).Return(spec, nil)
		e.req.EXPECT().KamailioV1ProviderInviteProbe(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, r *requesthandler.KamailioInviteProbeRequest) (*requesthandler.KamailioInviteProbeResult, error) {
				if len(r.Headers) != 8 {
					t.Errorf("expected 8 header lines, got %d", len(r.Headers))
				}
				return &requesthandler.KamailioInviteProbeResult{Outcome: "ringing"}, nil
			})
		d, _ := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, testDestination, "", uuid.Nil, false)
		s := stepByID(e.waitDone(t, d.ID), diagnosis.StepInviteProbeResult)
		omitted, _ := s.Evidence[diagnosis.EvHeadersOmitted].([]string)
		if len(omitted) != 2 {
			t.Errorf("wrong omitted: %v", s.Evidence)
		}
	})
}

// realCallEnv prepares the mocks for a real call that is created, and returns the captured arguments.
type createdCall struct {
	customerID uuid.UUID
	flowID     uuid.UUID
	actions    []fmaction.Action
	source     *commonaddress.Address
	dest       []commonaddress.Address
	anonymous  string
	metadata   map[string]any
}

func expectCreate(e *testEnv, callID, flowID uuid.UUID) *createdCall {
	cc := &createdCall{}
	e.pc.EXPECT().Create(gomock.Any(), testCustomerID, testProviderID, uuid.Nil, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, customerID, providerID, fID uuid.UUID, actions []fmaction.Action, source *commonaddress.Address, dest []commonaddress.Address, anonymous string, meta map[string]any) (*providercall.ProviderCall, error) {
			cc.customerID, cc.flowID, cc.actions, cc.source, cc.dest, cc.anonymous, cc.metadata = customerID, fID, actions, source, dest, anonymous, meta
			return &providercall.ProviderCall{ID: uuid.Must(uuid.NewV4()), FlowID: flowID, CallIDs: []uuid.UUID{callID}}, nil
		})
	return cc
}

func startRealCall(t *testing.T, e *testEnv) *diagnosis.Diagnosis {
	t.Helper()
	d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioRealCall}, testDestination, testSource, uuid.Nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func Test_run_realCall_answered(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()
	callID := uuid.Must(uuid.NewV4())
	flowID := uuid.Must(uuid.NewV4())
	cc := expectCreate(e, callID, flowID)

	created := time.Now()
	progressing := created.Add(1200 * time.Millisecond)
	var gets atomic.Int32
	e.req.EXPECT().CallV1CallGet(gomock.Any(), callID).DoAndReturn(func(context.Context, uuid.UUID) (*cmcall.Call, error) {
		n := gets.Add(1)
		c := &cmcall.Call{TMCreate: &created}
		c.ID = callID
		switch {
		case n >= 6:
			c.TMProgressing = &progressing
			c.Status = cmcall.StatusHangup
			c.HangupReason = cmcall.HangupReasonNormal
		case n >= 2:
			c.TMProgressing = &progressing
			c.Status = cmcall.StatusProgressing
		default:
			c.Status = cmcall.StatusRinging
		}
		return c, nil
	}).AnyTimes()
	e.req.EXPECT().CallV1CallRTPStats(gomock.Any(), callID).DoAndReturn(func(context.Context, uuid.UUID) (*cmrtpstat.Stats, error) {
		return &cmrtpstat.Stats{Available: true, InboundPackets: 120, OutboundPackets: 110, Codec: "PCMU"}, nil
	}).AnyTimes()
	e.req.EXPECT().CallV1CallGetDigits(gomock.Any(), callID).Return("5", nil).AnyTimes()
	e.req.EXPECT().TimelineV1SIPAnalysisGet(gomock.Any(), callID, "", gomock.Any(), gomock.Any()).Return(&tmsipmessage.SIPAnalysisResponse{RTCPStats: &tmsipmessage.RTCPStats{MOS: 4.2, Jitter: 5, PacketLossPct: 0.1}}, nil)
	e.req.EXPECT().FlowV1FlowDelete(gomock.Any(), flowID).Return(&fmflow.Flow{}, nil)

	d := startRealCall(t, e)
	got := e.waitDone(t, d.ID)

	if got.Status != diagnosis.StatusCompleted {
		t.Fatalf("wrong status: %s", got.Status)
	}
	if strings.Join(stepIDs(got), ",") != "real_call.connect,real_call.dtmf,real_call.media" {
		t.Fatalf("wrong steps: %v", stepIDs(got))
	}
	for _, s := range got.Steps {
		if s.Status != diagnosis.StepStatusPass {
			t.Errorf("step %s: %s %s", s.ID, s.Status, s.HintCode)
		}
	}
	media := stepByID(got, diagnosis.StepRealCallMedia)
	if media.Evidence[diagnosis.EvInboundPackets] != int64(120) || media.Evidence[diagnosis.EvNegotiatedCodec] != "PCMU" || media.Evidence[diagnosis.EvMOS] != 4.2 {
		t.Errorf("wrong media evidence: %v", media.Evidence)
	}
	conn := stepByID(got, diagnosis.StepRealCallConnect)
	if conn.Evidence[diagnosis.EvRingMs] != 1200 || conn.Evidence[diagnosis.EvHangupReason] != "normal" {
		t.Errorf("wrong connect evidence: %v", conn.Evidence)
	}
	if conn.Evidence[diagnosis.EvCallID] != callID.String() {
		t.Errorf("the connect step must keep the id of the real call: %v", conn.Evidence)
	}

	// what the providercall was asked for
	if cc.source.Target != testSource || cc.dest[0].Target != testDestination || cc.dest[0].Type != commonaddress.TypeTel || cc.source.Type != commonaddress.TypeTel {
		t.Errorf("wrong addresses")
	}
	if cc.metadata[cmcall.MetadataKeyProviderDiagnosis] != true || cc.anonymous != "no" {
		t.Errorf("wrong metadata: %v %s", cc.metadata, cc.anonymous)
	}
	types := []fmaction.Type{}
	for _, a := range cc.actions {
		types = append(types, a.Type)
	}
	if len(types) != 4 || types[0] != fmaction.TypeTalk || types[1] != fmaction.TypeDigitsReceive || types[2] != fmaction.TypeEcho || types[3] != fmaction.TypeHangup {
		t.Errorf("wrong actions: %v", types)
	}
	if cc.actions[0].Option["text"] != realCallPrompt || cc.actions[0].Option["language"] != "en-US" || cc.actions[1].Option["length"] != 1 || cc.actions[1].Option["duration"] != 10000 || cc.actions[2].Option["duration"] != 20000 {
		t.Errorf("wrong action options: %v", cc.actions)
	}

	if e.cache.counter(counterKey(diagnosis.ScenarioRealCall, testProviderID)) != 1 {
		t.Errorf("the counter of a call that was placed stays")
	}
	if e.cache.locked(lockKey(testProviderID)) {
		t.Errorf("the lock must be released")
	}
}

func Test_run_realCall_mediaAndKeyProblems(t *testing.T) {
	tests := []struct {
		name      string
		stats     *cmrtpstat.Stats
		digits    string
		dtmfHint  string
		mediaHint string
	}{
		{"no key, no inbound rtp", &cmrtpstat.Stats{Available: true, OutboundPackets: 50}, "", hintDTMFNotReceived, hintNoInboundRTP},
		{"key but no outbound rtp", &cmrtpstat.Stats{Available: true, InboundPackets: 50}, "1", "", hintNoOutboundRTP},
		{"no statistics", &cmrtpstat.Stats{Available: false}, "1", "", hintMediaStatsUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.expectProvider()
			callID := uuid.Must(uuid.NewV4())
			flowID := uuid.Must(uuid.NewV4())
			expectCreate(e, callID, flowID)

			created := time.Now()
			var gets atomic.Int32
			e.req.EXPECT().CallV1CallGet(gomock.Any(), callID).DoAndReturn(func(context.Context, uuid.UUID) (*cmcall.Call, error) {
				c := &cmcall.Call{TMCreate: &created, TMProgressing: &created, Status: cmcall.StatusProgressing}
				if gets.Add(1) >= 4 {
					c.Status = cmcall.StatusHangup
					c.HangupReason = cmcall.HangupReasonNormal
				}
				return c, nil
			}).AnyTimes()
			e.req.EXPECT().CallV1CallRTPStats(gomock.Any(), callID).Return(tt.stats, nil).AnyTimes()
			e.req.EXPECT().CallV1CallGetDigits(gomock.Any(), callID).Return(tt.digits, nil).AnyTimes()
			e.req.EXPECT().TimelineV1SIPAnalysisGet(gomock.Any(), callID, "", gomock.Any(), gomock.Any()).Return(nil, errors.New("not found"))
			e.req.EXPECT().FlowV1FlowDelete(gomock.Any(), flowID).Return(nil, errors.New("flow gone")) // only logged

			d := startRealCall(t, e)
			got := e.waitDone(t, d.ID)

			if stepByID(got, diagnosis.StepRealCallDTMF).HintCode != tt.dtmfHint || stepByID(got, diagnosis.StepRealCallMedia).HintCode != tt.mediaHint {
				t.Errorf("wrong hints: dtmf=%q media=%q", stepByID(got, diagnosis.StepRealCallDTMF).HintCode, stepByID(got, diagnosis.StepRealCallMedia).HintCode)
			}
			if got.Status != diagnosis.StatusCompleted {
				t.Errorf("wrong status: %s", got.Status)
			}
		})
	}
}

func Test_run_realCall_notAnswered(t *testing.T) {
	tests := []struct {
		reason cmcall.HangupReason
		hint   string
	}{
		{cmcall.HangupReasonBusy, hintCalleeBusy},
		{cmcall.HangupReasonNoanswer, hintNoAnswer},
		{cmcall.HangupReasonDialout, hintNoAnswer},
		{cmcall.HangupReasonFailed, hintCallFailed},
		{cmcall.HangupReasonCanceled, hintCallNotAnswered},
	}
	for _, tt := range tests {
		t.Run(string(tt.reason), func(t *testing.T) {
			e := newTestEnv(t)
			e.expectProvider()
			callID := uuid.Must(uuid.NewV4())
			flowID := uuid.Must(uuid.NewV4())
			expectCreate(e, callID, flowID)

			created := time.Now()
			e.req.EXPECT().CallV1CallGet(gomock.Any(), callID).Return(&cmcall.Call{TMCreate: &created, Status: cmcall.StatusHangup, HangupReason: tt.reason}, nil)
			e.req.EXPECT().TimelineV1SIPAnalysisGet(gomock.Any(), callID, "", gomock.Any(), gomock.Any()).Return(nil, errors.New("none"))
			e.req.EXPECT().FlowV1FlowDelete(gomock.Any(), flowID).Return(nil, nil)

			d := startRealCall(t, e)
			got := e.waitDone(t, d.ID)

			conn := stepByID(got, diagnosis.StepRealCallConnect)
			if conn.Status != diagnosis.StepStatusFail || conn.HintCode != tt.hint {
				t.Errorf("wrong connect: %s %s", conn.Status, conn.HintCode)
			}
			for _, id := range []string{diagnosis.StepRealCallDTMF, diagnosis.StepRealCallMedia} {
				if s := stepByID(got, id); s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintCallNotAnswered {
					t.Errorf("%s: %s %s", id, s.Status, s.HintCode)
				}
			}
		})
	}
}

func Test_run_realCall_createFails(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()
	e.pc.EXPECT().Create(gomock.Any(), testCustomerID, testProviderID, uuid.Nil, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("create failed"))

	d := startRealCall(t, e)
	got := e.waitDone(t, d.ID)

	for _, id := range []string{diagnosis.StepRealCallConnect, diagnosis.StepRealCallDTMF, diagnosis.StepRealCallMedia} {
		if s := stepByID(got, id); s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintCheckUnavailable {
			t.Errorf("%s: %s %s", id, s.Status, s.HintCode)
		}
	}
	if e.cache.counter(counterKey(diagnosis.ScenarioRealCall, testProviderID)) != 1 {
		t.Errorf("a failed create may have sent a call, so the hourly counter is kept")
	}
	if got.Status != diagnosis.StatusCompleted {
		t.Errorf("wrong status: %s", got.Status)
	}
}

func Test_run_realCall_hangupCaps(t *testing.T) {
	t.Run("60s after the answer", func(t *testing.T) {
		e := newTestEnv(t)
		e.h.t.hangupAfterCreate = time.Hour // only the answer cap applies
		e.expectProvider()
		callID := uuid.Must(uuid.NewV4())
		flowID := uuid.Must(uuid.NewV4())
		expectCreate(e, callID, flowID)

		created := time.Now()
		var hungUp atomic.Bool
		e.req.EXPECT().CallV1CallGet(gomock.Any(), callID).DoAndReturn(func(context.Context, uuid.UUID) (*cmcall.Call, error) {
			c := &cmcall.Call{TMCreate: &created, TMProgressing: &created, Status: cmcall.StatusProgressing}
			if hungUp.Load() {
				c.Status = cmcall.StatusHangup
				c.HangupReason = cmcall.HangupReasonNormal
			}
			return c, nil
		}).AnyTimes()
		e.req.EXPECT().CallV1CallRTPStats(gomock.Any(), callID).Return(&cmrtpstat.Stats{Available: true, InboundPackets: 1, OutboundPackets: 1}, nil).AnyTimes()
		e.req.EXPECT().CallV1CallGetDigits(gomock.Any(), callID).Return("", nil).AnyTimes()
		e.req.EXPECT().CallV1CallHangup(gomock.Any(), callID).DoAndReturn(func(context.Context, uuid.UUID) (*cmcall.Call, error) {
			hungUp.Store(true)
			return &cmcall.Call{}, nil
		}).Times(1)
		e.req.EXPECT().TimelineV1SIPAnalysisGet(gomock.Any(), callID, "", gomock.Any(), gomock.Any()).Return(nil, errors.New("none"))
		e.req.EXPECT().FlowV1FlowDelete(gomock.Any(), flowID).Return(nil, nil)

		d := startRealCall(t, e)
		got := e.waitDone(t, d.ID)
		if !hungUp.Load() {
			t.Errorf("the call must be hung up after the answer cap")
		}
		if stepByID(got, diagnosis.StepRealCallDTMF).HintCode != hintDTMFNotReceived {
			t.Errorf("no key: warn expected")
		}
	})

	t.Run("90s after the creation when never answered, and the hangup is not confirmed", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		callID := uuid.Must(uuid.NewV4())
		flowID := uuid.Must(uuid.NewV4())
		expectCreate(e, callID, flowID)

		created := time.Now()
		e.req.EXPECT().CallV1CallGet(gomock.Any(), callID).Return(&cmcall.Call{TMCreate: &created, Status: cmcall.StatusRinging}, nil).AnyTimes()
		e.req.EXPECT().CallV1CallHangup(gomock.Any(), callID).Return(nil, errors.New("rpc")).MinTimes(1) // in the watcher, and at the cleanup
		e.req.EXPECT().TimelineV1SIPAnalysisGet(gomock.Any(), callID, "", gomock.Any(), gomock.Any()).Return(nil, errors.New("none"))
		e.req.EXPECT().FlowV1FlowDelete(gomock.Any(), flowID).Return(nil, nil)

		d := startRealCall(t, e)
		got := e.waitDone(t, d.ID)
		conn := stepByID(got, diagnosis.StepRealCallConnect)
		if conn.Status != diagnosis.StepStatusFail || conn.HintCode != hintCallNotAnswered {
			t.Errorf("wrong connect: %s %s", conn.Status, conn.HintCode)
		}
	})
}

func Test_run_realCall_callReadFails(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()
	callID := uuid.Must(uuid.NewV4())
	flowID := uuid.Must(uuid.NewV4())
	expectCreate(e, callID, flowID)

	e.req.EXPECT().CallV1CallGet(gomock.Any(), callID).Return(nil, errors.New("rpc down")).Times(maxConsecutiveCallError)
	e.req.EXPECT().CallV1CallHangup(gomock.Any(), callID).Return(nil, nil) // the cleanup hangs up a call it lost sight of
	e.req.EXPECT().TimelineV1SIPAnalysisGet(gomock.Any(), callID, "", gomock.Any(), gomock.Any()).Return(nil, errors.New("none"))
	e.req.EXPECT().FlowV1FlowDelete(gomock.Any(), flowID).Return(nil, nil)

	d := startRealCall(t, e)
	got := e.waitDone(t, d.ID)

	if s := stepByID(got, diagnosis.StepRealCallConnect); s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintCheckUnavailable {
		t.Errorf("wrong connect: %s %s", s.Status, s.HintCode)
	}
}

func Test_run_shutdown_cleansUpRealCall(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()
	callID := uuid.Must(uuid.NewV4())
	flowID := uuid.Must(uuid.NewV4())
	expectCreate(e, callID, flowID)

	created := time.Now()
	e.req.EXPECT().CallV1CallGet(gomock.Any(), callID).DoAndReturn(func(context.Context, uuid.UUID) (*cmcall.Call, error) {
		e.cancel() // the service stops while the call is up
		return &cmcall.Call{TMCreate: &created, TMProgressing: &created, Status: cmcall.StatusProgressing}, nil
	}).AnyTimes()
	e.req.EXPECT().CallV1CallRTPStats(gomock.Any(), callID).Return(nil, errors.New("cancelled")).AnyTimes()
	e.req.EXPECT().CallV1CallGetDigits(gomock.Any(), callID).Return("", errors.New("cancelled")).AnyTimes()

	var cleanupCtxAlive atomic.Bool
	e.req.EXPECT().CallV1CallHangup(gomock.Any(), callID).DoAndReturn(func(ctx context.Context, _ uuid.UUID) (*cmcall.Call, error) {
		cleanupCtxAlive.Store(ctx.Err() == nil) // a fresh context, not the cancelled one
		return &cmcall.Call{}, nil
	}).Times(1)
	var flowCtxAlive atomic.Bool
	e.req.EXPECT().FlowV1FlowDelete(gomock.Any(), flowID).DoAndReturn(func(ctx context.Context, _ uuid.UUID) (*fmflow.Flow, error) {
		flowCtxAlive.Store(ctx.Err() == nil)
		return &fmflow.Flow{}, nil
	}).Times(1)

	d := startRealCall(t, e)
	got := e.waitDone(t, d.ID)

	if got.Status != diagnosis.StatusFailed {
		t.Errorf("wrong status: %s", got.Status)
	}
	last := got.Steps[len(got.Steps)-1]
	if last.ID != diagnosis.StepRunner || last.HintCode != hintShutdown {
		t.Errorf("wrong last step: %+v", last)
	}
	if conn := stepByID(got, diagnosis.StepRealCallConnect); conn.Status == diagnosis.StepStatusRunning {
		t.Errorf("no step may stay running")
	}
	if !cleanupCtxAlive.Load() || !flowCtxAlive.Load() {
		t.Errorf("the cleanup must run on a fresh context")
	}
	if e.cache.locked(lockKey(testProviderID)) {
		t.Errorf("the lock must be released")
	}
}

func Test_run_panic(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()
	e.req.EXPECT().KamailioV1ProviderOptionsDiagnose(gomock.Any(), gomock.Any(), 3, 5000).DoAndReturn(
		func(context.Context, string, int, int) (*requesthandler.KamailioOptionsDiagnoseResult, error) {
			panic("boom")
		})

	d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioSignal}, "", "", uuid.Nil, false)
	if err != nil {
		t.Fatal(err)
	}
	got := e.waitDone(t, d.ID)

	if got.Status != diagnosis.StatusFailed {
		t.Errorf("wrong status: %s", got.Status)
	}
	last := got.Steps[len(got.Steps)-1]
	if last.ID != diagnosis.StepRunner || last.HintCode != hintRunnerPanic || last.Summary != "The diagnosis stopped unexpectedly." || last.Status != diagnosis.StepStatusFail {
		t.Errorf("wrong runner step: %+v", last)
	}
	for _, s := range got.Steps {
		if s.Status == diagnosis.StepStatusRunning {
			t.Errorf("step %s is still running", s.ID)
		}
	}
	if e.cache.locked(lockKey(testProviderID)) {
		t.Errorf("the lock must be released after a panic")
	}
}

func Test_run_panicWithLiveCall(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()
	callID := uuid.Must(uuid.NewV4())
	flowID := uuid.Must(uuid.NewV4())
	expectCreate(e, callID, flowID)

	e.req.EXPECT().CallV1CallGet(gomock.Any(), callID).DoAndReturn(func(context.Context, uuid.UUID) (*cmcall.Call, error) {
		panic("boom")
	})
	e.req.EXPECT().CallV1CallHangup(gomock.Any(), callID).Return(&cmcall.Call{}, nil).Times(1)
	e.req.EXPECT().FlowV1FlowDelete(gomock.Any(), flowID).Return(&fmflow.Flow{}, nil).Times(1)

	d := startRealCall(t, e)
	got := e.waitDone(t, d.ID)
	if got.Status != diagnosis.StatusFailed || got.Steps[len(got.Steps)-1].HintCode != hintRunnerPanic {
		t.Errorf("wrong report: %s", got.Status)
	}
}

func Test_run_budgetExceeded(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()
	e.h.t.budgetSignal = time.Hour // more than the deadline
	e.h.t.budgetObserve = time.Hour
	e.req.EXPECT().NumberV1NumberGet(gomock.Any(), testNumberID).Return(e.number(testCustomerID, uuid.Must(uuid.NewV4())), nil)
	e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), "192.0.2.10").Return(true, nil)

	d, err := e.h.Start(context.Background(), testCustomerID, testProviderID,
		[]diagnosis.Scenario{diagnosis.ScenarioSignal, diagnosis.ScenarioInbound}, "", "", testNumberID, true)
	if err != nil {
		t.Fatal(err)
	}
	got := e.waitDone(t, d.ID)

	for _, id := range []string{diagnosis.StepSignalDNS, diagnosis.StepSignalOptions, diagnosis.StepInboundObserve} {
		s := stepByID(got, id)
		if s == nil || s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintBudgetExceeded {
			t.Errorf("%s: %+v", id, s)
		}
	}
	if stepByID(got, diagnosis.StepStaticFields) != nil || stepByID(got, diagnosis.StepInviteProbeResult) != nil {
		t.Errorf("a scenario that was not requested has no step")
	}
	if got.Status != diagnosis.StatusCompleted {
		t.Errorf("wrong status: %s", got.Status)
	}
}

func Test_run_deadline(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()
	e.h.t.deadline = 30 * time.Millisecond
	e.h.t.observeWindow = time.Hour
	e.req.EXPECT().NumberV1NumberGet(gomock.Any(), testNumberID).Return(e.number(testCustomerID, uuid.Nil), nil)
	e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), gomock.Any()).Return(true, nil)
	e.req.EXPECT().CallV1CallList(gomock.Any(), "", uint64(20), gomock.Any()).Return(nil, nil).AnyTimes()

	d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioInbound}, "", "", testNumberID, true)
	if err != nil {
		t.Fatal(err)
	}
	got := e.waitDone(t, d.ID)
	last := got.Steps[len(got.Steps)-1]
	if got.Status != diagnosis.StatusFailed || last.HintCode != hintDeadline {
		t.Errorf("wrong report: %s %+v", got.Status, last)
	}
	if obs := stepByID(got, diagnosis.StepInboundObserve); obs.Status != diagnosis.StepStatusSkipped {
		t.Errorf("a running step must be settled: %s", obs.Status)
	}
}

func Test_run_reportIsStoredStepByStep(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()
	e.req.EXPECT().KamailioV1ProviderOptionsDiagnose(gomock.Any(), gomock.Any(), 3, 5000).Return(okOptions(), nil)

	before := e.cache.setCalls
	d, _ := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioStatic, diagnosis.ScenarioSignal}, "", "", uuid.Nil, false)
	got := e.waitDone(t, d.ID)

	// start + (begin, end) per step: fields, dns, options + the final save
	if calls := e.cache.setCalls - before; calls < 8 {
		t.Errorf("the report must be stored at every step change: %d saves", calls)
	}
	if got.TMUpdate == nil || got.TMCreate == nil || got.TMUpdate.Before(*got.TMCreate) {
		t.Errorf("wrong timestamps")
	}
	for _, s := range got.Steps {
		if s.TMStart == nil {
			t.Errorf("step %s has no start time", s.ID)
		}
	}
}

func Test_NewDiagnosisHandler(t *testing.T) {
	e := newTestEnv(t)
	h := NewDiagnosisHandler(context.Background(), e.db, e.cache, e.req, e.pc, e.route, "203.0.113.5:5060", time.Minute)
	dh, ok := h.(*diagnosisHandler)
	if !ok {
		t.Fatalf("wrong type")
	}
	if dh.t != defaultTiming || dh.resolver == nil || dh.signalingAddress != "203.0.113.5:5060" {
		t.Errorf("wrong defaults")
	}
	if dh.t.deadline != 420*time.Second || dh.t.lockTTL != 480*time.Second || dh.t.stale != 8*time.Minute {
		t.Errorf("wrong timings: %+v", dh.t)
	}
}

func Test_withoutHeader(t *testing.T) {
	hs := []cmdialspec.Header{{Name: "X-A", Value: "1"}, {Name: "vbout-codecs", Value: "x"}, {Name: "X-B", Value: "2"}}
	if got := withoutHeader(hs, nil); len(got) != 3 {
		t.Errorf("nil must keep all")
	}
	got := withoutHeader(hs, &cmdialspec.Header{Name: "VBOUT-CODECS"})
	if len(got) != 2 || got[0].Name != "X-A" || got[1].Name != "X-B" {
		t.Errorf("wrong: %v", got)
	}
}

func Test_checkE164(t *testing.T) {
	for _, s := range []string{"", "+", "82105555", "+0123456789", "+12", "+8210555501009999999", "+82 10555501"} {
		if _, ok := checkE164(s); ok {
			t.Errorf("%q must not be E.164", s)
		}
	}
	if n, ok := checkE164(testDestination); !ok || n != 10 {
		t.Errorf("wrong: %d %v", n, ok)
	}
}

func Test_isDigits(t *testing.T) {
	if isDigits("") || isDigits("12a") || !isDigits("503") {
		t.Errorf("wrong isDigits")
	}
}

func Test_run_realCall_partialCreateHangsUp(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()
	callID := uuid.FromStringOrNil("66666666-0000-4000-8000-000000000001")
	flowID := uuid.FromStringOrNil("77777777-0000-4000-8000-000000000001")
	e.pc.EXPECT().Create(gomock.Any(), testCustomerID, testProviderID, uuid.Nil, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&providercall.ProviderCall{FlowID: flowID, CallIDs: []uuid.UUID{callID}}, errors.New("audit failed"))
	e.req.EXPECT().CallV1CallHangup(gomock.Any(), callID).Return(nil, nil)
	e.req.EXPECT().FlowV1FlowDelete(gomock.Any(), flowID).Return(nil, nil)

	d := startRealCall(t, e)
	got := e.waitDone(t, d.ID)

	if s := stepByID(got, diagnosis.StepRealCallConnect); s.Status != diagnosis.StepStatusSkipped {
		t.Errorf("wrong connect: %s", s.Status)
	} else if s.Evidence[diagnosis.EvCallID] != callID.String() {
		t.Errorf("the call went out, so its id is kept: %v", s.Evidence)
	}
}

// The service stops right when the call is created: the id of the call is still in the stored report.
func Test_run_realCall_stoppedAtCreate_keepsCallID(t *testing.T) {
	e := newTestEnv(t)
	e.expectProvider()
	callID := uuid.FromStringOrNil("66666666-0000-4000-8000-000000000002")
	flowID := uuid.FromStringOrNil("77777777-0000-4000-8000-000000000002")
	e.pc.EXPECT().Create(gomock.Any(), testCustomerID, testProviderID, uuid.Nil, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, []fmaction.Action, *commonaddress.Address, []commonaddress.Address, string, map[string]any) (*providercall.ProviderCall, error) {
			e.cancel() // the service stops while the call is placed
			return &providercall.ProviderCall{ID: uuid.Must(uuid.NewV4()), FlowID: flowID, CallIDs: []uuid.UUID{callID}}, nil
		})
	e.req.EXPECT().CallV1CallGet(gomock.Any(), callID).Return(nil, errors.New("cancelled")).AnyTimes()
	e.req.EXPECT().CallV1CallRTPStats(gomock.Any(), callID).Return(nil, errors.New("cancelled")).AnyTimes()
	e.req.EXPECT().CallV1CallGetDigits(gomock.Any(), callID).Return("", errors.New("cancelled")).AnyTimes()
	e.req.EXPECT().CallV1CallHangup(gomock.Any(), callID).Return(&cmcall.Call{}, nil).AnyTimes()
	e.req.EXPECT().FlowV1FlowDelete(gomock.Any(), flowID).Return(&fmflow.Flow{}, nil).AnyTimes()

	d := startRealCall(t, e)
	got := e.waitDone(t, d.ID)

	conn := stepByID(got, diagnosis.StepRealCallConnect)
	if conn.Status == diagnosis.StepStatusRunning {
		t.Errorf("no step may stay running")
	}
	if conn.Evidence[diagnosis.EvCallID] != callID.String() {
		t.Errorf("the id of the call must be in the stored report: %v", conn.Evidence)
	}
}

func Test_run_history(t *testing.T) {
	routeA := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000a1")
	routeB := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000b2")

	run := func(t *testing.T, e *testEnv) *diagnosis.Step {
		e.expectProvider()
		d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioHistory}, "", "", uuid.Nil, false)
		if err != nil {
			t.Fatal(err)
		}
		got := e.waitDone(t, d.ID)
		if len(got.Steps) != 1 {
			t.Fatalf("wrong steps: %v", stepIDs(got))
		}
		return stepByID(got, diagnosis.StepHistoryCalls)
	}

	t.Run("pass: the routes of the provider are asked once", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().RouteList(gomock.Any(), "", uint64(historyMaxRoutes+1), gomock.Any()).Return([]*route.Route{{ID: routeA}, {ID: routeB}}, nil)
		e.req.EXPECT().CallV1CallDialrouteStats(gomock.Any(), []uuid.UUID{routeA, routeB}, gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, _ []uuid.UUID, start, end time.Time) (*cmdialroutestat.Stats, error) {
				if end.Sub(start) != historyWindow {
					t.Errorf("wrong window: %s", end.Sub(start))
				}
				return &cmdialroutestat.Stats{Total: 40, Answered: 30, HangupReasons: map[string]int{"normal": 30, "failed": 2, "busy": 8}}, nil
			})
		s := run(t, e)
		if s.Status != diagnosis.StepStatusPass || s.Scenario != diagnosis.ScenarioHistory {
			t.Errorf("wrong: %s %s %s", s.Scenario, s.Status, s.HintCode)
		}
	})

	t.Run("warn: many failed hangups", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().RouteList(gomock.Any(), "", gomock.Any(), gomock.Any()).Return([]*route.Route{{ID: routeA}}, nil)
		e.req.EXPECT().CallV1CallDialrouteStats(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&cmdialroutestat.Stats{Total: 50, Answered: 10, HangupReasons: map[string]int{"failed": 40, "normal": 10}}, nil)
		s := run(t, e)
		if s.Status != diagnosis.StepStatusWarn || s.HintCode != hintHistoryHighFailure {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})

	t.Run("no route: not enough calls, and no call to call-manager", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().RouteList(gomock.Any(), "", gomock.Any(), gomock.Any()).Return([]*route.Route{}, nil)
		s := run(t, e)
		if s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintHistoryNotEnough {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})

	t.Run("more routes than the limit is not evaluated", func(t *testing.T) {
		e := newTestEnv(t)
		many := make([]*route.Route, historyMaxRoutes+1)
		for i := range many {
			many[i] = &route.Route{ID: uuid.Must(uuid.NewV4())}
		}
		e.db.EXPECT().RouteList(gomock.Any(), "", gomock.Any(), gomock.Any()).Return(many, nil)
		s := run(t, e)
		if s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintCheckUnavailable {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})

	t.Run("the database fails", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().RouteList(gomock.Any(), "", gomock.Any(), gomock.Any()).Return(nil, errors.New("db"))
		s := run(t, e)
		if s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintCheckUnavailable {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})

	t.Run("call-manager is busy", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().RouteList(gomock.Any(), "", gomock.Any(), gomock.Any()).Return([]*route.Route{{ID: routeA}}, nil)
		e.req.EXPECT().CallV1CallDialrouteStats(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, cerrors.ResourceExhausted(commonoutline.ServiceNameCallManager, "DIALROUTE_STATS_BUSY", "busy"))
		s := run(t, e)
		if s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintProbeBusy {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})

	t.Run("an older call-manager (404)", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().RouteList(gomock.Any(), "", gomock.Any(), gomock.Any()).Return([]*route.Route{{ID: routeA}}, nil)
		e.req.EXPECT().CallV1CallDialrouteStats(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, requesthandler.ErrNotFound)
		s := run(t, e)
		if s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintCheckUnavailable {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})
}

func Test_run_allowlist_ipv6(t *testing.T) {
	run := func(t *testing.T, e *testEnv) *diagnosis.Step {
		e.expectProvider()
		d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioInbound}, "", "", uuid.Nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return stepByID(e.waitDone(t, d.ID), diagnosis.StepInboundAllowlist)
	}

	t.Run("only AAAA records is a warning", func(t *testing.T) {
		e := newTestEnv(t)
		r := &stubResolver{ips6: []string{"2001:db8::1", "2001:db8::2"}}
		e.h.resolver = r
		s := run(t, e)
		if s.Status != diagnosis.StepStatusWarn || s.HintCode != hintIPv6Only {
			t.Fatalf("wrong: %s %s", s.Status, s.HintCode)
		}
		if strings.Join(r.networks, ",") != "ip4,ip6" {
			t.Errorf("wrong lookups: %v", r.networks)
		}
		if s.Evidence[diagnosis.EvIPv6Count] != 2 {
			t.Errorf("wrong evidence: %v", s.Evidence)
		}
	})

	t.Run("an IPv4 answer never asks for IPv6", func(t *testing.T) {
		e := newTestEnv(t)
		r := &stubResolver{ips: []string{"192.0.2.10"}, ips6: []string{"2001:db8::1"}}
		e.h.resolver = r
		e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), "192.0.2.10").Return(true, nil)
		s := run(t, e)
		if s.Status != diagnosis.StepStatusPass || strings.Join(r.networks, ",") != "ip4" {
			t.Errorf("wrong: %s %s %v", s.Status, s.HintCode, r.networks)
		}
	})

	t.Run("no A and no AAAA stays a dns failure", func(t *testing.T) {
		e := newTestEnv(t)
		e.h.resolver = &stubResolver{}
		s := run(t, e)
		if s.Status != diagnosis.StepStatusFail || s.HintCode != hintDNSFailure {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})

	t.Run("a timeout of the first lookup is not read as IPv6 only", func(t *testing.T) {
		e := newTestEnv(t)
		r := &stubResolver{ips6: []string{"2001:db8::1"}, err: &net.DNSError{Err: "i/o timeout", IsTimeout: true}}
		e.h.resolver = r
		s := run(t, e)
		if s.Status != diagnosis.StepStatusFail || s.HintCode != hintDNSFailure || strings.Join(r.networks, ",") != "ip4" {
			t.Errorf("wrong: %s %s %v", s.Status, s.HintCode, r.networks)
		}
	})

	t.Run("AAAA lookup fails: dns failure", func(t *testing.T) {
		e := newTestEnv(t)
		e.h.resolver = &stubResolver{err6: errors.New("servfail")}
		s := run(t, e)
		if s.Status != diagnosis.StepStatusFail || s.HintCode != hintDNSFailure {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})
}

func Test_run_staticTechAndHealth(t *testing.T) {
	e := newTestEnv(t)
	old := time.Now().Add(-time.Hour)
	e.prov.TechPrefix = "90 11"
	e.prov.HealthStatus = provider.HealthStatusHealthy
	e.prov.HealthCheckedAt = &old
	e.expectProvider()

	d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioStatic}, "", "", uuid.Nil, false)
	if err != nil {
		t.Fatal(err)
	}
	got := e.waitDone(t, d.ID)

	if s := stepByID(got, diagnosis.StepStaticTech); s == nil || s.Status != diagnosis.StepStatusWarn || s.HintCode != hintTechDialChars {
		t.Errorf("wrong tech step: %+v", s)
	}
	if s := stepByID(got, diagnosis.StepStaticHealth); s == nil || s.Status != diagnosis.StepStatusWarn || s.HintCode != hintHealthCheckStale {
		t.Errorf("wrong health step: %+v", s)
	}
}

func Test_run_history_boundaries(t *testing.T) {
	run := func(t *testing.T, e *testEnv) *diagnosis.Step {
		e.expectProvider()
		d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioHistory}, "", "", uuid.Nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return stepByID(e.waitDone(t, d.ID), diagnosis.StepHistoryCalls)
	}

	t.Run("exactly the route limit is evaluated", func(t *testing.T) {
		e := newTestEnv(t)
		routes := make([]*route.Route, historyMaxRoutes)
		for i := range routes {
			routes[i] = &route.Route{ID: uuid.Must(uuid.NewV4())}
		}
		e.db.EXPECT().RouteList(gomock.Any(), "", gomock.Any(), gomock.Any()).Return(routes, nil)
		e.req.EXPECT().CallV1CallDialrouteStats(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&cmdialroutestat.Stats{Total: 30, Answered: 30, HangupReasons: map[string]int{"normal": 30}}, nil)
		if s := run(t, e); s.Status != diagnosis.StepStatusPass {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})

	t.Run("a spent budget skips the step and asks nothing", func(t *testing.T) {
		e := newTestEnv(t)
		e.h.t.budgetHistory = time.Hour // more than the deadline
		s := run(t, e)
		if s == nil || s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintBudgetExceeded {
			t.Errorf("wrong: %+v", s)
		}
	})

	t.Run("a route list that fails because the context ended is unavailable", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().RouteList(gomock.Any(), "", gomock.Any(), gomock.Any()).Return(nil, context.Canceled)
		if s := run(t, e); s.Status != diagnosis.StepStatusSkipped || s.HintCode != hintCheckUnavailable {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})
}

func Test_run_allowlist_ipv6_edges(t *testing.T) {
	run := func(t *testing.T, e *testEnv) *diagnosis.Step {
		e.expectProvider()
		d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioInbound}, "", "", uuid.Nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return stepByID(e.waitDone(t, d.ID), diagnosis.StepInboundAllowlist)
	}

	t.Run("an empty answer without an error still asks for AAAA", func(t *testing.T) {
		e := newTestEnv(t)
		r := &stubResolver{emptyOK: true, ips6: []string{"2001:db8::1"}}
		e.h.resolver = r
		s := run(t, e)
		if s.Status != diagnosis.StepStatusWarn || s.HintCode != hintIPv6Only || strings.Join(r.networks, ",") != "ip4,ip6" {
			t.Errorf("wrong: %s %s %v", s.Status, s.HintCode, r.networks)
		}
	})

	t.Run("an IPv4 address in the AAAA answer is not an IPv6 address", func(t *testing.T) {
		e := newTestEnv(t)
		e.h.resolver = &stubResolver{ips6: []string{"192.0.2.1"}}
		s := run(t, e)
		if s.Status != diagnosis.StepStatusFail || s.HintCode != hintDNSFailure {
			t.Errorf("wrong: %s %s", s.Status, s.HintCode)
		}
	})
}
