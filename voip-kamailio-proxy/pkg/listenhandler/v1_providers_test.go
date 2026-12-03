package listenhandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"
	"go.uber.org/mock/gomock"

	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	"monorepo/voip-kamailio-proxy/pkg/listenhandler/request"
	"monorepo/voip-kamailio-proxy/pkg/siphandler"
)

// fakeProber is a siphandler.Prober whose behavior each test sets. Nothing here sends SIP.
type fakeProber struct {
	health   func(ctx context.Context, hostname string, timeout time.Duration) *siphandler.HealthCheckResult
	diagnose func(ctx context.Context, hostname string, count int, timeout time.Duration) (*siphandler.OptionsDiagnosis, error)
	invite   func(ctx context.Context, p siphandler.InviteProbeParams) (*siphandler.InviteProbeResult, error)
	pstn     func(ctx context.Context, ip string) (bool, error)
}

func (f *fakeProber) Health(ctx context.Context, hostname string, timeout time.Duration) *siphandler.HealthCheckResult {
	if f.health != nil {
		return f.health(ctx, hostname, timeout)
	}
	return &siphandler.HealthCheckResult{Status: siphandler.StatusHealthy, ResultCode: "200"}
}

func (f *fakeProber) OptionsDiagnose(ctx context.Context, hostname string, count int, timeout time.Duration) (*siphandler.OptionsDiagnosis, error) {
	if f.diagnose != nil {
		return f.diagnose(ctx, hostname, count, timeout)
	}
	return &siphandler.OptionsDiagnosis{Outcome: siphandler.OutcomeCompleted, Hostname: hostname, Attempts: []siphandler.OptionsAttempt{}}, nil
}

func (f *fakeProber) InviteProbe(ctx context.Context, p siphandler.InviteProbeParams) (*siphandler.InviteProbeResult, error) {
	if f.invite != nil {
		return f.invite(ctx, p)
	}
	return &siphandler.InviteProbeResult{Outcome: siphandler.OutcomeRinging, Provisional: []int{180}}, nil
}

func (f *fakeProber) PSTNAllowed(ctx context.Context, ip string) (bool, error) {
	if f.pstn != nil {
		return f.pstn(ctx, ip)
	}
	return true, nil
}

func newHandlerWith(t *testing.T, p siphandler.Prober) *listenHandler {
	t.Helper()
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	return &listenHandler{
		sockHandler:                sockhandler.NewMockSockHandler(mc),
		rabbitQueueListenPermanent: string(commonoutline.QueueNameKamailioRequest),
		sipTimeout:                 3 * time.Second,
		prober:                     p,
		diagnosticSlots:            make(chan struct{}, diagnosticSlotCount),
	}
}

func post(uri, data string) *sock.Request {
	return &sock.Request{URI: uri, Method: sock.RequestMethodPost, Data: []byte(data)}
}

func Test_processV1ProvidersHealthPost(t *testing.T) {
	tests := []struct {
		name         string
		result       *siphandler.HealthCheckResult
		data         string
		expectCode   int
		expectStatus string
		expectResult string
	}{
		{name: "invalid json body", data: `not valid json`, expectCode: 400},
		{name: "empty hostname", data: `{"hostname": ""}`, expectCode: 400},
		{name: "healthy", result: &siphandler.HealthCheckResult{Status: siphandler.StatusHealthy, ResultCode: "404"}, data: `{"hostname": "sip.example.com"}`, expectCode: 200, expectStatus: "healthy", expectResult: "404"},
		{name: "unhealthy", result: &siphandler.HealthCheckResult{Status: siphandler.StatusUnhealthy, ResultCode: "403"}, data: `{"hostname": "sip.example.com"}`, expectCode: 200, expectStatus: "unhealthy", expectResult: "403"},
		{name: "unknown", result: &siphandler.HealthCheckResult{Status: siphandler.StatusUnknown, ResultCode: "check-failed"}, data: `{"hostname": "sip.example.com"}`, expectCode: 200, expectStatus: "unknown", expectResult: "check-failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotHost string
			var gotTimeout time.Duration
			var gotDeadline time.Time
			h := newHandlerWith(t, &fakeProber{health: func(ctx context.Context, host string, timeout time.Duration) *siphandler.HealthCheckResult {
				gotHost, gotTimeout = host, timeout
				gotDeadline, _ = ctx.Deadline()
				return tt.result
			}})

			res, err := h.processRequest(post("/v1/providers/health", tt.data))
			if err != nil {
				t.Fatalf("Expected nil error, got: %v", err)
			}
			if res.StatusCode != tt.expectCode {
				t.Fatalf("Expected status %d, got %d", tt.expectCode, res.StatusCode)
			}
			if tt.expectCode != 200 {
				if gotHost != "" {
					t.Errorf("the prober must not be called, got host %q", gotHost)
				}
				var e request.V1ResponseError
				if err := json.Unmarshal(res.Data, &e); err != nil || e.Detail == "" {
					t.Errorf("a 400 must name the input, got %q err %v", res.Data, err)
				}
				return
			}
			if res.DataType != "application/json" {
				t.Errorf("Expected application/json, got %q", res.DataType)
			}
			var body request.V1ResponseProvidersHealthPost
			if err := json.Unmarshal(res.Data, &body); err != nil {
				t.Fatal(err)
			}
			if body.Status != tt.expectStatus || body.ResultCode != tt.expectResult {
				t.Errorf("got %q/%q", body.Status, body.ResultCode)
			}
			if gotHost != "sip.example.com" || gotTimeout != 3*time.Second {
				t.Errorf("prober got %q %v", gotHost, gotTimeout)
			}
			if d := time.Until(gotDeadline); d <= 0 || d > healthBudget {
				t.Errorf("the health check must run under the %v cap, remaining %v", healthBudget, d)
			}
		})
	}
}

func Test_processRequest_routing(t *testing.T) {
	tests := []struct {
		name       string
		request    *sock.Request
		expectCode int
	}{
		{"unknown route", &sock.Request{URI: "/v1/unknown", Method: sock.RequestMethodGet}, 404},
		{"health with GET", &sock.Request{URI: "/v1/providers/health", Method: sock.RequestMethodGet}, 404},
		{"health with suffix", post("/v1/providers/health/extra", `{"hostname": "192.0.2.10"}`), 404},
		{"health with prefix", post("/x/v1/providers/health", `{"hostname": "192.0.2.10"}`), 404},
		{"diagnose with GET", &sock.Request{URI: "/v1/providers/options-diagnose", Method: sock.RequestMethodGet}, 404},
		{"invite with PUT", &sock.Request{URI: "/v1/providers/invite-probe", Method: sock.RequestMethodPut}, 404},
		{"pstn with suffix", post("/v1/providers/pstn-allowed/x", `{}`), 404},
		{"diagnose routed", post("/v1/providers/options-diagnose", `{"hostname":"sip.example.com"}`), 200},
		{"invite routed", post("/v1/providers/invite-probe", `{"ruri":"sip:a@sip.example.com"}`), 200},
		{"pstn routed", post("/v1/providers/pstn-allowed", `{"ip":"203.0.113.9"}`), 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHandlerWith(t, &fakeProber{})
			res, err := h.processRequest(tt.request)
			if err != nil {
				t.Errorf("Expected nil error, got: %v", err)
			}
			if res.StatusCode != tt.expectCode {
				t.Errorf("Expected %d, got %d", tt.expectCode, res.StatusCode)
			}
		})
	}
}

func Test_processV1ProvidersOptionsDiagnosePost(t *testing.T) {
	tests := []struct {
		name        string
		data        string
		expectCode  int
		expectError string
		count       int
		timeout     time.Duration
	}{
		{name: "defaults", data: `{"hostname":"sip.example.com"}`, expectCode: 200, count: 3, timeout: 5 * time.Second},
		{name: "explicit", data: `{"hostname":"sip.example.com","count":1,"timeout_ms":1000}`, expectCode: 200, count: 1, timeout: time.Second},
		{name: "upper bounds", data: `{"hostname":"sip.example.com","count":3,"timeout_ms":5000}`, expectCode: 200, count: 3, timeout: 5 * time.Second},
		{name: "bad json", data: `{`, expectCode: 400},
		{name: "no hostname", data: `{}`, expectCode: 400, expectError: "invalid_hostname"},
		{name: "count 0", data: `{"hostname":"a","count":0}`, expectCode: 400, expectError: "invalid_count"},
		{name: "count 4", data: `{"hostname":"a","count":4}`, expectCode: 400, expectError: "invalid_count"},
		{name: "count negative", data: `{"hostname":"a","count":-1}`, expectCode: 400, expectError: "invalid_count"},
		{name: "timeout 999", data: `{"hostname":"a","timeout_ms":999}`, expectCode: 400, expectError: "invalid_timeout"},
		{name: "timeout 5001", data: `{"hostname":"a","timeout_ms":5001}`, expectCode: 400, expectError: "invalid_timeout"},
		{name: "timeout 0", data: `{"hostname":"a","timeout_ms":0}`, expectCode: 400, expectError: "invalid_timeout"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotCount int
			var gotTimeout time.Duration
			var gotDeadline time.Time
			called := false
			h := newHandlerWith(t, &fakeProber{diagnose: func(ctx context.Context, host string, count int, timeout time.Duration) (*siphandler.OptionsDiagnosis, error) {
				called = true
				gotCount, gotTimeout = count, timeout
				gotDeadline, _ = ctx.Deadline()
				return &siphandler.OptionsDiagnosis{Outcome: siphandler.OutcomeCompleted, Hostname: host, Attempts: []siphandler.OptionsAttempt{{ResultCode: "200", Status: siphandler.StatusHealthy, RttMs: 12}}}, nil
			}})

			res, _ := h.processRequest(post("/v1/providers/options-diagnose", tt.data))
			if res.StatusCode != tt.expectCode {
				t.Fatalf("status %d, want %d", res.StatusCode, tt.expectCode)
			}
			if tt.expectCode == 400 {
				if called {
					t.Errorf("the prober must not run for a refused input")
				}
				if tt.expectError != "" {
					var e request.V1ResponseError
					_ = json.Unmarshal(res.Data, &e)
					if e.Detail != tt.expectError {
						t.Errorf("detail %q, want %q", e.Detail, tt.expectError)
					}
				}
				return
			}
			if gotCount != tt.count || gotTimeout != tt.timeout {
				t.Errorf("count %d timeout %v", gotCount, gotTimeout)
			}
			if d := time.Until(gotDeadline); d <= 0 || d > diagnoseBudget {
				t.Errorf("cap %v remaining %v", diagnoseBudget, d)
			}
			var body siphandler.OptionsDiagnosis
			if err := json.Unmarshal(res.Data, &body); err != nil || body.Outcome != "completed" || len(body.Attempts) != 1 || body.Attempts[0].RttMs != 12 {
				t.Errorf("body %s err %v", res.Data, err)
			}
		})
	}
}

func Test_prober_errors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		expectCode int
		detail     string
	}{
		{"not configured", siphandler.ErrNotConfigured, 503, ""},
		{"unavailable", siphandler.ErrProbeUnavailable, 503, ""},
		{"wrapped unavailable", errors.Join(errors.New("x"), siphandler.ErrProbeUnavailable), 503, ""},
		{"input", &siphandler.InputError{Detail: "invalid_ruri"}, 400, "invalid_ruri"},
		{"other", errors.New("boom"), 500, ""},
	}
	routes := []struct{ uri, data string }{
		{"/v1/providers/options-diagnose", `{"hostname":"sip.example.com"}`},
		{"/v1/providers/invite-probe", `{"ruri":"sip:a@sip.example.com"}`},
		{"/v1/providers/pstn-allowed", `{"ip":"203.0.113.9"}`},
	}
	for _, rt := range routes {
		for _, tt := range tests {
			t.Run(rt.uri+" "+tt.name, func(t *testing.T) {
				h := newHandlerWith(t, &fakeProber{
					diagnose: func(context.Context, string, int, time.Duration) (*siphandler.OptionsDiagnosis, error) {
						return nil, tt.err
					},
					invite: func(context.Context, siphandler.InviteProbeParams) (*siphandler.InviteProbeResult, error) {
						return nil, tt.err
					},
					pstn: func(context.Context, string) (bool, error) { return false, tt.err },
				})
				res, _ := h.processRequest(post(rt.uri, rt.data))
				if res.StatusCode != tt.expectCode {
					t.Fatalf("status %d, want %d", res.StatusCode, tt.expectCode)
				}
				if tt.detail != "" {
					var e request.V1ResponseError
					_ = json.Unmarshal(res.Data, &e)
					if e.Detail != tt.detail {
						t.Errorf("detail %q", e.Detail)
					}
				}
			})
		}
	}
}

func Test_processV1ProvidersInviteProbePost(t *testing.T) {
	t.Run("fields are passed to the prober", func(t *testing.T) {
		var got siphandler.InviteProbeParams
		var gotDeadline time.Time
		code := 487
		h := newHandlerWith(t, &fakeProber{invite: func(ctx context.Context, p siphandler.InviteProbeParams) (*siphandler.InviteProbeResult, error) {
			got = p
			gotDeadline, _ = ctx.Deadline()
			return &siphandler.InviteProbeResult{Outcome: siphandler.OutcomeRinging, Provisional: []int{100, 180}, FinalCode: &code, CancelSent: true}, nil
		}})

		res, _ := h.processRequest(post("/v1/providers/invite-probe",
			`{"ruri":"sip:+15550100@sip.example.com","from":"sip:p@sip.example.net","to":"sip:+15550100@sip.example.com","headers":["X-A: 1"],"sdp":"v=0","timeout_ms":8000}`))
		if res.StatusCode != 200 {
			t.Fatalf("status %d", res.StatusCode)
		}
		if got.Ruri != "sip:+15550100@sip.example.com" || got.From != "sip:p@sip.example.net" || got.To != "sip:+15550100@sip.example.com" ||
			len(got.Headers) != 1 || got.SDP != "v=0" || got.TimeoutMs != 8000 {
			t.Errorf("params %+v", got)
		}
		if d := time.Until(gotDeadline); d <= 0 || d > inviteBudget {
			t.Errorf("cap %v remaining %v", inviteBudget, d)
		}
		var body map[string]any
		_ = json.Unmarshal(res.Data, &body)
		if body["outcome"] != "ringing" || body["final_code"] != float64(487) || body["cancel_sent"] != true || body["answered"] != false {
			t.Errorf("body %s", res.Data)
		}
	})
	t.Run("absent timeout means the default", func(t *testing.T) {
		var got siphandler.InviteProbeParams
		h := newHandlerWith(t, &fakeProber{invite: func(_ context.Context, p siphandler.InviteProbeParams) (*siphandler.InviteProbeResult, error) {
			got = p
			return &siphandler.InviteProbeResult{Outcome: siphandler.OutcomeRinging, Provisional: []int{}}, nil
		}})
		_, _ = h.processRequest(post("/v1/providers/invite-probe", `{"ruri":"sip:a@sip.example.com"}`))
		if got.TimeoutMs != 0 {
			t.Errorf("timeout %d", got.TimeoutMs)
		}
	})
	t.Run("explicit zero timeout is refused", func(t *testing.T) {
		h := newHandlerWith(t, &fakeProber{})
		res, _ := h.processRequest(post("/v1/providers/invite-probe", `{"ruri":"sip:a@sip.example.com","timeout_ms":0}`))
		if res.StatusCode != 400 {
			t.Errorf("status %d", res.StatusCode)
		}
	})
	t.Run("bad json", func(t *testing.T) {
		h := newHandlerWith(t, &fakeProber{})
		res, _ := h.processRequest(post("/v1/providers/invite-probe", `{`))
		if res.StatusCode != 400 {
			t.Errorf("status %d", res.StatusCode)
		}
	})
}

func Test_processV1ProvidersPSTNAllowedPost(t *testing.T) {
	for _, allowed := range []bool{true, false} {
		h := newHandlerWith(t, &fakeProber{pstn: func(_ context.Context, ip string) (bool, error) {
			if ip != "203.0.113.9" {
				t.Errorf("ip %q", ip)
			}
			return allowed, nil
		}})
		res, _ := h.processRequest(post("/v1/providers/pstn-allowed", `{"ip":"203.0.113.9"}`))
		var body request.V1ResponseProvidersPSTNAllowedPost
		if err := json.Unmarshal(res.Data, &body); err != nil || res.StatusCode != 200 || body.IP != "203.0.113.9" || body.Allowed != allowed {
			t.Errorf("status %d body %s err %v", res.StatusCode, res.Data, err)
		}
	}
	t.Run("bad json", func(t *testing.T) {
		h := newHandlerWith(t, &fakeProber{})
		res, _ := h.processRequest(post("/v1/providers/pstn-allowed", `{`))
		if res.StatusCode != 400 {
			t.Errorf("status %d", res.StatusCode)
		}
	})
	t.Run("an ip the prober refuses is a 400", func(t *testing.T) {
		h := newHandlerWith(t, &fakeProber{pstn: func(context.Context, string) (bool, error) {
			return false, &siphandler.InputError{Detail: "invalid_ip"}
		}})
		res, _ := h.processRequest(post("/v1/providers/pstn-allowed", `{"ip":"999.1.1.1"}`))
		if res.StatusCode != 400 {
			t.Errorf("status %d", res.StatusCode)
		}
	})
}

// Test_diagnosticSlots verifies that three long running requests are admitted at
// the same time, the fourth is answered at once as busy, and a finished request
// frees its slot. A busy answer says nothing about the provider.
func Test_diagnosticSlots(t *testing.T) {
	release := make(chan struct{})
	var started sync.WaitGroup
	started.Add(diagnosticSlotCount)
	var mu sync.Mutex
	calls := 0
	h := newHandlerWith(t, &fakeProber{
		diagnose: func(_ context.Context, host string, _ int, _ time.Duration) (*siphandler.OptionsDiagnosis, error) {
			mu.Lock()
			calls++
			first := calls <= diagnosticSlotCount
			mu.Unlock()
			if first {
				started.Done()
				<-release
			}
			return &siphandler.OptionsDiagnosis{Outcome: siphandler.OutcomeCompleted, Hostname: host, Attempts: []siphandler.OptionsAttempt{}}, nil
		},
		invite: func(context.Context, siphandler.InviteProbeParams) (*siphandler.InviteProbeResult, error) {
			t.Errorf("a busy request must not reach the prober")
			return nil, nil
		},
	})

	var wg sync.WaitGroup
	for i := 0; i < diagnosticSlotCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = h.processRequest(post("/v1/providers/options-diagnose", `{"hostname":"sip.example.com"}`))
		}()
	}
	started.Wait()

	res, _ := h.processRequest(post("/v1/providers/options-diagnose", `{"hostname":"sip.example.com"}`))
	var d siphandler.OptionsDiagnosis
	if err := json.Unmarshal(res.Data, &d); err != nil || res.StatusCode != 200 || d.Outcome != "check-failed" || d.Detail != "busy" || d.Attempts == nil {
		t.Errorf("diagnose while full: status %d body %s", res.StatusCode, res.Data)
	}
	res, _ = h.processRequest(post("/v1/providers/invite-probe", `{"ruri":"sip:a@sip.example.com"}`))
	var inv siphandler.InviteProbeResult
	if err := json.Unmarshal(res.Data, &inv); err != nil || res.StatusCode != 200 || inv.Outcome != "check-failed" || inv.Detail != "busy" {
		t.Errorf("invite while full: status %d body %s", res.StatusCode, res.Data)
	}

	// health is not limited by the slots.
	if res, _ = h.processRequest(post("/v1/providers/health", `{"hostname":"sip.example.com"}`)); !strings.Contains(string(res.Data), "healthy") {
		t.Errorf("health while full: %s", res.Data)
	}

	close(release)
	wg.Wait()

	res, _ = h.processRequest(post("/v1/providers/options-diagnose", `{"hostname":"sip.example.com"}`))
	if err := json.Unmarshal(res.Data, &d); err != nil || d.Outcome != "completed" {
		t.Errorf("after release: %s", res.Data)
	}
}

func Test_diagnosticSlot_releasedOnError(t *testing.T) {
	h := newHandlerWith(t, &fakeProber{
		invite: func(context.Context, siphandler.InviteProbeParams) (*siphandler.InviteProbeResult, error) {
			return nil, siphandler.ErrNotConfigured
		},
	})
	for i := 0; i < diagnosticSlotCount+2; i++ {
		res, _ := h.processRequest(post("/v1/providers/invite-probe", `{"ruri":"sip:a@sip.example.com"}`))
		if res.StatusCode != 503 {
			t.Fatalf("call %d: status %d (a slot leaked)", i, res.StatusCode)
		}
	}
}

// Test_requestDataIsNotLogged verifies that the error paths of processRequest name
// the method and URI only: the data holds destination numbers and addresses.
func Test_requestDataIsNotLogged(t *testing.T) {
	logger := logrus.StandardLogger()
	oldHooks := logger.ReplaceHooks(make(logrus.LevelHooks))
	t.Cleanup(func() { logger.ReplaceHooks(oldHooks) })
	hook := logrustest.NewGlobal()

	h := newHandlerWith(t, &fakeProber{
		invite: func(context.Context, siphandler.InviteProbeParams) (*siphandler.InviteProbeResult, error) {
			return nil, errors.New("boom")
		},
	})
	for _, r := range []*sock.Request{
		post("/v1/other", `{"ruri":"sip:+15550100@x"}`),
		post("/v1/providers/invite-probe", `{"ruri":"sip:+15550100@x"}`),
		post("/v1/providers/pstn-allowed", `not json 203.0.113.9`),
	} {
		_, _ = h.processRequest(r)
	}

	if len(hook.AllEntries()) == 0 {
		t.Fatalf("expected log entries from the error paths")
	}
	for _, e := range hook.AllEntries() {
		line := e.Message
		for k, v := range e.Data {
			line += " " + k + "=" + fmt.Sprint(v)
		}
		for _, secret := range []string{"15550100", "203.0.113.9"} {
			if strings.Contains(line, secret) {
				t.Errorf("log entry holds request data: %s", line)
			}
		}
	}
}

// Test_budgetConstants pins the caps that keep a slow probe below the caller's RPC deadline.
func Test_budgetConstants(t *testing.T) {
	if healthBudget != 9*time.Second || diagnoseBudget != 35*time.Second || inviteBudget != 36*time.Second {
		t.Errorf("Wrong match. health: %v, diagnose: %v, invite: %v", healthBudget, diagnoseBudget, inviteBudget)
	}
}
