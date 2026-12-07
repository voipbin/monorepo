package siphandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "test-token-0123456789"

// fakeKamailio stands in for the probe API of Kamailio. Nothing here sends SIP.
type fakeKamailio struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	posts    []http.Header
	postBody []string
	postConn []bool // r.Close of each POST
	gets     int
	handler  func(f *fakeKamailio, w http.ResponseWriter, r *http.Request)
}

func probeID(n int) string { return fmt.Sprintf("vprobe-%032x", n) }

func newFake(t *testing.T, h func(f *fakeKamailio, w http.ResponseWriter, r *http.Request)) *fakeKamailio {
	t.Helper()
	f := &fakeKamailio{t: t, handler: h}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Probe-Token") != testToken {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		f.handler(f, w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// newClient builds a client on the fake. The resolver answers a documentation address and the waits
// are instant; waits records the requested durations.
func (f *fakeKamailio) newClient() (*ProbeClient, *[]time.Duration) {
	f.t.Helper()
	c, err := NewProbeClient(f.srv.URL, testToken)
	if err != nil {
		f.t.Fatalf("NewProbeClient: %v", err)
	}
	waits := &[]time.Duration{}
	var mu sync.Mutex
	c.lookupHost = func(context.Context, string) ([]string, error) { return []string{"192.0.2.10", "2001:db8::1"}, nil }
	c.lookupSRV = func(context.Context, string) (bool, error) { return false, nil }
	c.wait = func(_ context.Context, d time.Duration) error {
		mu.Lock()
		defer mu.Unlock()
		*waits = append(*waits, d)
		return nil
	}
	return c, waits
}

func (f *fakeKamailio) postCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.posts)
}

func (f *fakeKamailio) recordPost(r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	h := r.Header.Clone()
	h.Set("Content-Length-Seen", fmt.Sprint(r.ContentLength))
	f.posts = append(f.posts, h)
	f.postBody = append(f.postBody, string(b))
	f.postConn = append(f.postConn, r.Close)
}

// simple returns a handler: POST gives 202 with a fixed id, GET gives each body of states in turn (the last repeats).
func simple(states ...string) func(*fakeKamailio, http.ResponseWriter, *http.Request) {
	return func(f *fakeKamailio, w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			f.recordPost(r)
			w.WriteHeader(http.StatusAccepted)
			_, _ = fmt.Fprintf(w, `{"id":%q}`, probeID(1))
			return
		}
		f.mu.Lock()
		i := f.gets
		f.gets++
		f.mu.Unlock()
		if i >= len(states) {
			i = len(states) - 1
		}
		_, _ = io.WriteString(w, states[i])
	}
}

func completed(extra string) string {
	return `{"id":"x","state":"completed",` + extra + `}`
}

func Test_Classify(t *testing.T) {
	tests := []struct {
		code   int
		status Status
		result string
	}{
		{0, StatusUnknown, CodeCheckFailed},
		{100, StatusUnknown, CodeCheckFailed},
		{199, StatusUnknown, CodeCheckFailed},
		{200, StatusHealthy, "200"},
		{204, StatusHealthy, "204"},
		{301, StatusHealthy, "301"},
		{400, StatusHealthy, "400"},
		{401, StatusUnhealthy, "401"},
		{403, StatusUnhealthy, "403"},
		{404, StatusHealthy, "404"},
		{405, StatusHealthy, "405"},
		{407, StatusUnhealthy, "407"},
		{408, StatusHealthy, "408"},
		{499, StatusHealthy, "499"},
		{500, StatusUnhealthy, "500"},
		{503, StatusUnhealthy, "503"},
		{599, StatusUnhealthy, "599"},
		{600, StatusHealthy, "600"},
		{603, StatusHealthy, "603"},
		{699, StatusHealthy, "699"},
		{700, StatusUnknown, CodeCheckFailed},
		{-1, StatusUnknown, CodeCheckFailed},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.code), func(t *testing.T) {
			status, result := Classify(tt.code)
			if status != tt.status || result != tt.result {
				t.Errorf("Classify(%d) = %s %q, want %s %q", tt.code, status, result, tt.status, tt.result)
			}
		})
	}
}

func Test_Health_finalResponses(t *testing.T) {
	tests := []struct {
		name   string
		state  string
		status Status
		result string
	}{
		{"200", completed(`"final_code":200,"final_source":"remote","final_ms":12`), StatusHealthy, "200"},
		{"404", completed(`"final_code":404,"final_source":"remote","final_ms":12`), StatusHealthy, "404"},
		{"405", completed(`"final_code":405,"final_source":"remote","final_ms":12`), StatusHealthy, "405"},
		{"401", completed(`"final_code":401,"final_source":"remote","final_ms":12`), StatusUnhealthy, "401"},
		{"403", completed(`"final_code":403,"final_source":"remote","final_ms":12`), StatusUnhealthy, "403"},
		{"407", completed(`"final_code":407,"final_source":"remote","final_ms":12`), StatusUnhealthy, "407"},
		{"503", completed(`"final_code":503,"final_source":"remote","final_ms":12`), StatusUnhealthy, "503"},
		{"603 is a response", completed(`"final_code":603,"final_source":"remote","final_ms":12`), StatusHealthy, "603"},
		{"remote 408 is a response", completed(`"final_code":408,"final_source":"remote","final_ms":12`), StatusHealthy, "408"},
		{"local 408 is no answer", completed(`"final_code":408,"final_reason":"Local","final_source":"local","final_ms":5001`), StatusUnhealthy, CodeNoResponse},
		{"local other code", completed(`"final_code":500,"final_source":"local","final_ms":10`), StatusUnknown, CodeCheckFailed},
		{"missing final code", completed(`"final_source":"remote"`), StatusUnknown, CodeCheckFailed},
		{"final code 100", completed(`"final_code":100,"final_source":"remote"`), StatusUnknown, CodeCheckFailed},
		{"final code 700", completed(`"final_code":700,"final_source":"remote"`), StatusUnknown, CodeCheckFailed},
		{"unknown state", `{"state":"error"}`, StatusUnknown, CodeCheckFailed},
		{"state with a final code but not completed", `{"state":"weird","final_code":200,"final_source":"remote"}`, StatusUnknown, CodeCheckFailed},
		{"bad json", `{`, StatusUnknown, CodeCheckFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, simple(tt.state))
			c, _ := f.newClient()
			got := c.Health(context.Background(), "sip.example.com", 5*time.Second)
			if got.Status != tt.status || got.ResultCode != tt.result {
				t.Errorf("got %s %q, want %s %q", got.Status, got.ResultCode, tt.status, tt.result)
			}
		})
	}

	t.Run("polls until completed", func(t *testing.T) {
		f := newFake(t, simple(`{"state":"inflight"}`, `{"state":"inflight"}`, completed(`"final_code":200,"final_source":"remote","final_ms":40`)))
		c, waits := f.newClient()
		got := c.Health(context.Background(), "sip.example.com", 5*time.Second)
		if got.Status != StatusHealthy || got.ResultCode != "200" {
			t.Errorf("got %s %q", got.Status, got.ResultCode)
		}
		if len(*waits) != 2 || (*waits)[0] != defaultPollInterval {
			t.Errorf("expected two poll waits of %v, got %v", defaultPollInterval, *waits)
		}
	})
}

func Test_Health_requestShape(t *testing.T) {
	f := newFake(t, simple(completed(`"final_code":200,"final_source":"remote"`)))
	c, _ := f.newClient()
	c.Health(context.Background(), "sip.example.com", 5*time.Second)

	if f.postCount() != 1 {
		t.Fatalf("expected one POST, got %d", f.postCount())
	}
	h := f.posts[0]
	want := map[string]string{
		"X-Probe-Method":     "OPTIONS",
		"X-Probe-Ruri":       "sip:healthcheck@sip.example.com",
		"X-Probe-Timeout-Ms": "5000",
		"X-Probe-Token":      testToken,
	}
	for k, v := range want {
		if h.Get(k) != v {
			t.Errorf("header %s = %q, want %q", k, h.Get(k), v)
		}
	}
	for _, k := range []string{"X-Probe-From", "X-Probe-To", "X-Probe-Hdr"} {
		if h.Get(k) != "" {
			t.Errorf("header %s must not be sent for OPTIONS, got %q", k, h.Get(k))
		}
	}
	if h.Get("Content-Length-Seen") != "0" || f.postBody[0] != "" {
		t.Errorf("POST must be an empty body with Content-Length 0, got %s %q", h.Get("Content-Length-Seen"), f.postBody[0])
	}
	if !f.postConn[0] {
		t.Errorf("expected a connection per request (Connection: close)")
	}
}

func Test_Health_timeoutClamp(t *testing.T) {
	tests := []struct {
		in   time.Duration
		want string
	}{
		{100 * time.Millisecond, "1000"},
		{3 * time.Second, "3000"},
		{30 * time.Second, "5000"},
	}
	for _, tt := range tests {
		t.Run(tt.in.String(), func(t *testing.T) {
			f := newFake(t, simple(completed(`"final_code":200,"final_source":"remote"`)))
			c, _ := f.newClient()
			c.Health(context.Background(), "sip.example.com", tt.in)
			if got := f.posts[0].Get("X-Probe-Timeout-Ms"); got != tt.want {
				t.Errorf("timeout header %q, want %q", got, tt.want)
			}
		})
	}
}

func Test_Health_apiFailures(t *testing.T) {
	post := func(code int, body string) func(*fakeKamailio, http.ResponseWriter, *http.Request) {
		return func(f *fakeKamailio, w http.ResponseWriter, r *http.Request) {
			f.recordPost(r)
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}
	}
	tests := []struct {
		name    string
		handler func(*fakeKamailio, http.ResponseWriter, *http.Request)
		detail  string
		wantID  string // the id of a probe Kamailio accepted; "" when the start failed
	}{
		{"429", post(429, `{"error":"too_many_probes"}`), "too_many_probes", ""},
		{"502", post(502, `{"error":"send_failed"}`), "send_failed", ""},
		{"400", post(400, `{"error":"invalid_ruri"}`), "invalid_ruri", ""},
		{"500", post(500, ``), "http_500", ""},
		{"bad json", post(202, `{`), "bad_response", ""},
		{"bad id", post(202, `{"id":"abc"}`), "bad_response", ""},
		{"GET 404", func(f *fakeKamailio, w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				simple()(f, w, r)
				return
			}
			w.WriteHeader(404)
		}, "not_found", probeID(1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, tt.handler)
			c, _ := f.newClient()
			a := c.optionsAttempt(context.Background(), "sip.example.com", 5*time.Second)
			if a.ResultCode != CodeCheckFailed || a.Status != StatusUnknown {
				t.Errorf("got %s %q", a.Status, a.ResultCode)
			}
			if a.Detail != tt.detail {
				t.Errorf("detail %q, want %q", a.Detail, tt.detail)
			}
			// A probe id is returned only when Kamailio accepted the probe: a
			// failed POST (or an id that is not a probe id) has none.
			if a.ProbeID != tt.wantID {
				t.Errorf("probe id %q, want %q", a.ProbeID, tt.wantID)
			}
		})
	}

	t.Run("wrong token", func(t *testing.T) {
		f := newFake(t, simple())
		c, _ := f.newClient()
		c.token = "another-token-0123456789"
		got := c.Health(context.Background(), "sip.example.com", 5*time.Second)
		if got.Status != StatusUnknown || got.ResultCode != CodeCheckFailed {
			t.Errorf("got %s %q", got.Status, got.ResultCode)
		}
		if a := c.optionsAttempt(context.Background(), "sip.example.com", 5*time.Second); a.Detail != "forbidden" {
			t.Errorf("detail %q, want forbidden", a.Detail)
		}
	})

	t.Run("server gone", func(t *testing.T) {
		f := newFake(t, simple())
		c, _ := f.newClient()
		f.srv.Close()
		if a := c.optionsAttempt(context.Background(), "sip.example.com", 5*time.Second); a.ResultCode != CodeCheckFailed || a.Detail != "transport" {
			t.Errorf("got %s %q", a.ResultCode, a.Detail)
		}
	})

	t.Run("poll deadline", func(t *testing.T) {
		f := newFake(t, simple(`{"state":"inflight"}`))
		c, _ := f.newClient()
		c.wait = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
		if a := c.optionsAttempt(context.Background(), "sip.example.com", 5*time.Second); a.ResultCode != CodeCheckFailed || a.Detail != "deadline" || a.ProbeID != probeID(1) {
			t.Errorf("got %s %q id %q", a.ResultCode, a.Detail, a.ProbeID)
		}
	})

	t.Run("context already expired", func(t *testing.T) {
		f := newFake(t, simple())
		c, _ := f.newClient()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if a := c.optionsAttempt(ctx, "sip.example.com", 5*time.Second); a.ResultCode != CodeCheckFailed || a.Detail != "deadline" {
			t.Errorf("got %s %q", a.ResultCode, a.Detail)
		}
	})
}

func Test_resolve(t *testing.T) {
	notFound := &net.DNSError{Err: "no such host", Name: "x", IsNotFound: true}
	timeout := &net.DNSError{Err: "i/o timeout", Name: "x", IsTimeout: true}
	tests := []struct {
		name       string
		host       string
		lookup     func(context.Context, string) ([]string, error)
		srv        func(context.Context, string) (bool, error)
		wantCode   string
		wantIPs    []string
		wantLookup bool
	}{
		{"ipv4 literal", "192.0.2.1", nil, nil, "ok", []string{"192.0.2.1"}, false},
		{"ipv6 literal", "2001:db8::1", nil, nil, CodeDNSFailure, nil, false},
		{"bracketed ipv6", "[2001:db8::1]", nil, nil, CodeDNSFailure, nil, false},
		{"host with port", "sip.example.com:5060", nil, nil, CodeDNSFailure, nil, false},
		{"underscore", "my_host.example.com", nil, nil, CodeDNSFailure, nil, false},
		{"empty label", "a..example.com", nil, nil, CodeDNSFailure, nil, false},
		{"leading dot", ".example.com", nil, nil, CodeDNSFailure, nil, false},
		{"empty", "", nil, nil, CodeDNSFailure, nil, false},
		{"resolves, ipv6 dropped", "sip.example.com", func(context.Context, string) ([]string, error) {
			return []string{"192.0.2.10", "2001:db8::1", "192.0.2.11"}, nil
		}, nil, "ok", []string{"192.0.2.10", "192.0.2.11"}, true},
		{"only aaaa", "sip.example.com", func(context.Context, string) ([]string, error) { return []string{"2001:db8::1"}, nil }, nil, "ok", []string{}, true},
		{"nxdomain no srv", "sip.example.com", func(context.Context, string) ([]string, error) { return nil, notFound }, func(context.Context, string) (bool, error) { return false, notFound }, CodeDNSFailure, nil, true},
		{"nxdomain srv found", "sip.example.com", func(context.Context, string) ([]string, error) { return nil, notFound }, func(context.Context, string) (bool, error) { return true, nil }, "ok", []string{}, true},
		{"temporary error", "sip.example.com", func(context.Context, string) ([]string, error) { return nil, timeout }, nil, CodeCheckFailed, nil, true},
		{"plain error", "sip.example.com", func(context.Context, string) ([]string, error) { return nil, errors.New("boom") }, nil, CodeCheckFailed, nil, true},
		{"nxdomain then srv timeout", "sip.example.com", func(context.Context, string) ([]string, error) { return nil, notFound }, func(context.Context, string) (bool, error) { return false, timeout }, CodeCheckFailed, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, simple(completed(`"final_code":200,"final_source":"remote"`)))
			c, _ := f.newClient()
			looked := false
			if tt.lookup != nil {
				c.lookupHost = func(ctx context.Context, h string) ([]string, error) { looked = true; return tt.lookup(ctx, h) }
			} else {
				c.lookupHost = func(context.Context, string) ([]string, error) {
					looked = true
					return nil, errors.New("unexpected lookup")
				}
			}
			if tt.srv != nil {
				c.lookupSRV = tt.srv
			}
			got := c.resolve(context.Background(), tt.host)
			if got.ResultCode != tt.wantCode {
				t.Errorf("code %q, want %q", got.ResultCode, tt.wantCode)
			}
			if tt.wantIPs != nil && strings.Join(got.IPs, ",") != strings.Join(tt.wantIPs, ",") {
				t.Errorf("ips %v, want %v", got.IPs, tt.wantIPs)
			}
			if got.IPs == nil {
				t.Errorf("IPs must be an empty list, not nil (JSON null)")
			}
			if looked != tt.wantLookup {
				t.Errorf("lookup called = %v, want %v", looked, tt.wantLookup)
			}
		})
	}
}

func Test_Health_dnsVerdicts(t *testing.T) {
	notFound := &net.DNSError{Err: "no such host", IsNotFound: true}
	tests := []struct {
		name   string
		host   string
		err    error
		status Status
		result string
	}{
		{"nxdomain", "gone.example.com", notFound, StatusUnhealthy, CodeDNSFailure},
		{"temporary", "slow.example.com", &net.DNSError{IsTimeout: true}, StatusUnknown, CodeCheckFailed},
		{"invalid name", "bad_name.example.com", nil, StatusUnhealthy, CodeDNSFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, simple())
			c, _ := f.newClient()
			c.lookupHost = func(context.Context, string) ([]string, error) { return nil, tt.err }
			got := c.Health(context.Background(), tt.host, 5*time.Second)
			if got.Status != tt.status || got.ResultCode != tt.result {
				t.Errorf("got %s %q, want %s %q", got.Status, got.ResultCode, tt.status, tt.result)
			}
			if f.postCount() != 0 {
				t.Errorf("no request may reach Kamailio when the name is not usable, got %d", f.postCount())
			}
		})
	}
}

func Test_OptionsDiagnose(t *testing.T) {
	// Each POST gets the next id; the GET answer depends on the id.
	answers := []string{
		completed(`"final_code":200,"final_source":"remote","final_ms":31`),
		completed(`"final_code":408,"final_reason":"Local","final_source":"local","final_ms":5002`),
		completed(`"final_code":503,"final_source":"remote","final_ms":47`),
	}
	var mu sync.Mutex
	n := 0
	f := newFake(t, func(f *fakeKamailio, w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPost {
			f.recordPost(r)
			n++
			w.WriteHeader(http.StatusAccepted)
			_, _ = fmt.Fprintf(w, `{"id":%q}`, probeID(n))
			return
		}
		var idx int
		_, _ = fmt.Sscanf(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:], "vprobe-%032x", &idx)
		_, _ = io.WriteString(w, answers[idx-1])
	})
	c, _ := f.newClient()

	got, err := c.OptionsDiagnose(context.Background(), "sip.example.com", 3, 4*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got.Outcome != OutcomeCompleted || got.Hostname != "sip.example.com" || got.DNS.ResultCode != "ok" {
		t.Errorf("unexpected header: %+v", got)
	}
	if strings.Join(got.DNS.IPs, ",") != "192.0.2.10" {
		t.Errorf("ips %v", got.DNS.IPs)
	}
	want := []OptionsAttempt{
		{ResultCode: "200", Status: StatusHealthy, RttMs: 31, ProbeID: probeID(1)},
		{ResultCode: CodeNoResponse, Status: StatusUnhealthy, RttMs: 5002, ProbeID: probeID(2)},
		{ResultCode: "503", Status: StatusUnhealthy, RttMs: 47, ProbeID: probeID(3)},
	}
	if len(got.Attempts) != 3 {
		t.Fatalf("attempts %+v", got.Attempts)
	}
	for i := range want {
		if got.Attempts[i] != want[i] {
			t.Errorf("attempt %d = %+v, want %+v", i, got.Attempts[i], want[i])
		}
	}
	if f.posts[0].Get("X-Probe-Timeout-Ms") != "4000" {
		t.Errorf("timeout header %q", f.posts[0].Get("X-Probe-Timeout-Ms"))
	}

	t.Run("dns failure sends nothing", func(t *testing.T) {
		f := newFake(t, simple())
		c, _ := f.newClient()
		c.lookupHost = func(context.Context, string) ([]string, error) { return nil, &net.DNSError{IsNotFound: true} }
		got, err := c.OptionsDiagnose(context.Background(), "gone.example.com", 3, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if got.DNS.ResultCode != CodeDNSFailure || len(got.Attempts) != 0 || got.Attempts == nil || f.postCount() != 0 {
			t.Errorf("got %+v posts %d", got, f.postCount())
		}
	})
}

func inviteState(extra string) string { return completed(extra) }

func Test_InviteProbe_outcomes(t *testing.T) {
	tests := []struct {
		name    string
		state   string
		outcome string
		detail  string
	}{
		{"ringing 487 after 180", inviteState(`"provisional":[100,180],"final_code":487,"final_reason":"Request Terminated","final_source":"remote","final_ms":301,"first_response_ms":120,"cancel_sent":true`), OutcomeRinging, ""},
		{"ringing 487 after 183", inviteState(`"provisional":[183],"final_code":487,"final_source":"remote","final_ms":301,"cancel_sent":true`), OutcomeRinging, ""},
		{"ringing local 408 after 180", inviteState(`"provisional":[180],"final_code":408,"final_reason":"Local","final_source":"local","final_ms":15000,"cancel_sent":true`), OutcomeRinging, ""},
		{"487 without ringback is a rejection", inviteState(`"provisional":[100],"final_code":487,"final_source":"remote","final_ms":301`), OutcomeRejected, ""},
		{"300 is a rejection", inviteState(`"provisional":[],"final_code":300,"final_source":"remote"`), OutcomeRejected, ""},
		{"699 is a rejection", inviteState(`"provisional":[],"final_code":699,"final_source":"remote"`), OutcomeRejected, ""},
		{"404", inviteState(`"provisional":[100],"final_code":404,"final_source":"remote","final_ms":90`), OutcomeRejected, ""},
		{"603", inviteState(`"provisional":[],"final_code":603,"final_source":"remote","final_ms":90`), OutcomeRejected, ""},
		{"no response", inviteState(`"provisional":[],"final_code":408,"final_reason":"Local","final_source":"local","final_ms":15001`), OutcomeNoResponse, ""},
		{"only trying", inviteState(`"provisional":[100],"final_code":408,"final_reason":"Local","final_source":"local","final_ms":15001,"cancel_sent":true`), OutcomeTimeout, ""},
		{"answered 200", inviteState(`"provisional":[100,180],"final_code":200,"final_source":"remote","final_ms":2000,"answered":true,"bye_sent":true`), OutcomeAnswered, ""},
		{"answered wins over ringing", inviteState(`"provisional":[180],"final_code":487,"final_source":"remote","final_ms":900,"cancel_sent":true,"answered":true,"bye_sent":true`), OutcomeAnswered, ""},
		{"2xx without the answered flag", inviteState(`"provisional":[],"final_code":200,"final_source":"remote","final_ms":900`), OutcomeAnswered, ""},
		{"local not 408", inviteState(`"provisional":[],"final_code":500,"final_source":"local","final_ms":900`), OutcomeCheckFailed, "local_500"},
		{"no final code", inviteState(`"provisional":[]`), OutcomeCheckFailed, "bad_response"},
		{"final code 100", inviteState(`"provisional":[],"final_code":100,"final_source":"remote"`), OutcomeCheckFailed, "bad_response"},
	}
	params := InviteProbeParams{Ruri: "sip:+15550100@sip.example.com"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, simple(tt.state))
			c, _ := f.newClient()
			got, err := c.InviteProbe(context.Background(), params)
			if err != nil {
				t.Fatal(err)
			}
			if got.Outcome != tt.outcome || got.Detail != tt.detail {
				t.Errorf("got %s/%s, want %s/%s", got.Outcome, got.Detail, tt.outcome, tt.detail)
			}
			if got.Provisional == nil {
				t.Errorf("provisional must be a list")
			}
			if got.ProbeID != probeID(1) {
				t.Errorf("probe id %q, want %q", got.ProbeID, probeID(1))
			}
		})
	}

	t.Run("fields are passed through", func(t *testing.T) {
		f := newFake(t, simple(inviteState(`"provisional":[100,180],"final_code":487,"final_reason":"Request Terminated","final_source":"remote","final_ms":301,"first_response_ms":120,"remote_ip":"192.0.2.77","cancel_sent":true`)))
		c, _ := f.newClient()
		got, _ := c.InviteProbe(context.Background(), params)
		if got.FinalCode == nil || *got.FinalCode != 487 || got.FinalReason != "Request Terminated" || *got.FinalMs != 301 ||
			*got.FirstResponseMs != 120 || got.RemoteIP != "192.0.2.77" || !got.CancelSent || got.Answered || got.ByeSent ||
			len(got.Provisional) != 2 {
			t.Errorf("got %+v", got)
		}
	})
}

func Test_InviteProbe_lateAnswer(t *testing.T) {
	local := inviteState(`"provisional":[],"final_code":408,"final_reason":"Local","final_source":"local","final_ms":15001`)
	lateAnswer := inviteState(`"provisional":[],"final_code":408,"final_reason":"Local","final_source":"local","final_ms":15001,"answered":true,"bye_sent":true`)
	params := InviteProbeParams{Ruri: "sip:+15550100@sip.example.com"}

	t.Run("local final is read again after the wait", func(t *testing.T) {
		f := newFake(t, simple(local, lateAnswer))
		c, waits := f.newClient()
		got, _ := c.InviteProbe(context.Background(), params)
		if got.Outcome != OutcomeAnswered || !got.Answered || !got.ByeSent {
			t.Errorf("got %+v", got)
		}
		if len(*waits) != 1 || (*waits)[0] != lateAnswerWait || f.gets != 2 {
			t.Errorf("waits %v gets %d", *waits, f.gets)
		}
	})
	t.Run("no late answer", func(t *testing.T) {
		f := newFake(t, simple(local))
		c, _ := f.newClient()
		got, _ := c.InviteProbe(context.Background(), params)
		if got.Outcome != OutcomeNoResponse || got.Detail != "" || f.gets != 2 {
			t.Errorf("got %s %q gets %d", got.Outcome, got.Detail, f.gets)
		}
	})
	t.Run("a failed second read keeps the first result", func(t *testing.T) {
		f := newFake(t, func(f *fakeKamailio, w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && f.gets > 0 {
				w.WriteHeader(404)
				return
			}
			simple(local)(f, w, r)
		})
		c, _ := f.newClient()
		got, _ := c.InviteProbe(context.Background(), params)
		if got.Outcome != OutcomeNoResponse || got.Detail != "late_read_failed" {
			t.Errorf("got %s %q", got.Outcome, got.Detail)
		}
	})
	t.Run("no wait for a remote final", func(t *testing.T) {
		f := newFake(t, simple(inviteState(`"provisional":[180],"final_code":487,"final_source":"remote","final_ms":301,"cancel_sent":true`)))
		c, waits := f.newClient()
		_, _ = c.InviteProbe(context.Background(), params)
		if len(*waits) != 0 || f.gets != 1 {
			t.Errorf("waits %v gets %d", *waits, f.gets)
		}
	})
	t.Run("no wait when already answered", func(t *testing.T) {
		f := newFake(t, simple(lateAnswer))
		c, waits := f.newClient()
		_, _ = c.InviteProbe(context.Background(), params)
		if len(*waits) != 0 || f.gets != 1 {
			t.Errorf("waits %v gets %d", *waits, f.gets)
		}
	})
	t.Run("an expired context skips the second read", func(t *testing.T) {
		f := newFake(t, simple(local))
		c, _ := f.newClient()
		c.wait = func(ctx context.Context, d time.Duration) error {
			if d == lateAnswerWait {
				return context.DeadlineExceeded
			}
			return nil
		}
		got, _ := c.InviteProbe(context.Background(), params)
		if got.Outcome != OutcomeNoResponse || got.Detail != "late_read_failed" || f.gets != 1 {
			t.Errorf("got %s %q gets %d", got.Outcome, got.Detail, f.gets)
		}
	})
}

func Test_InviteProbe_input(t *testing.T) {
	ok := "sip:+15550100@sip.example.com"
	tests := []struct {
		name   string
		p      InviteProbeParams
		detail string
	}{
		{"timeout too small", InviteProbeParams{Ruri: ok, TimeoutMs: 999}, "invalid_timeout"},
		{"timeout too large", InviteProbeParams{Ruri: ok, TimeoutMs: 15001}, "invalid_timeout"},
		{"negative timeout", InviteProbeParams{Ruri: ok, TimeoutMs: -1}, "invalid_timeout"},
		{"empty ruri", InviteProbeParams{}, "invalid_ruri"},
		{"tel ruri", InviteProbeParams{Ruri: "tel:+15550100"}, "invalid_ruri"},
		{"ruri parameters", InviteProbeParams{Ruri: "sip:a@sip.example.com;user=phone"}, "invalid_ruri"},
		{"ruri headers", InviteProbeParams{Ruri: "sip:a@sip.example.com?x=y"}, "invalid_ruri"},
		{"ruri ipv6", InviteProbeParams{Ruri: "sip:a@[2001:db8::1]"}, "invalid_ruri"},
		{"bad from", InviteProbeParams{Ruri: ok, From: "<sip:a@b>"}, "invalid_uri"},
		{"bad to", InviteProbeParams{Ruri: ok, To: "sip:a@b;x=y"}, "invalid_uri"},
		{"header without colon", InviteProbeParams{Ruri: ok, Headers: []string{"X-A"}}, "invalid_header"},
		{"header one letter name", InviteProbeParams{Ruri: ok, Headers: []string{"X: a"}}, "invalid_header"},
		{"header empty value", InviteProbeParams{Ruri: ok, Headers: []string{"X-Aa: "}}, "invalid_header"},
		{"header CR LF", InviteProbeParams{Ruri: ok, Headers: []string{"X-Aa: a\r\nVia: x"}}, "invalid_header"},
		{"header control", InviteProbeParams{Ruri: ok, Headers: []string{"X-Aa: a\x00b"}}, "invalid_header"},
		{"header DEL", InviteProbeParams{Ruri: ok, Headers: []string{"X-Aa: a\x7fb"}}, "invalid_header"},
		{"header non ascii", InviteProbeParams{Ruri: ok, Headers: []string{"X-Aa: \u00e9"}}, "invalid_header"},
		{"header too long", InviteProbeParams{Ruri: ok, Headers: []string{"X-Aa: " + strings.Repeat("a", 201)}}, "invalid_header"},
		{"nine headers", InviteProbeParams{Ruri: ok, Headers: []string{"X-Aa: 1", "X-Aa: 2", "X-Aa: 3", "X-Aa: 4", "X-Aa: 5", "X-Aa: 6", "X-Aa: 7", "X-Aa: 8", "X-Aa: 9"}}, "too_many_headers"},
		{"sdp not sdp", InviteProbeParams{Ruri: ok, SDP: "hello"}, "invalid_body"},
		{"sdp too long", InviteProbeParams{Ruri: ok, SDP: "v=0\r\n" + strings.Repeat("a", 1196)}, "invalid_body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, simple())
			c, _ := f.newClient()
			_, err := c.InviteProbe(context.Background(), tt.p)
			var in *InputError
			if !errors.As(err, &in) || in.Detail != tt.detail {
				t.Fatalf("err %v, want input error %s", err, tt.detail)
			}
			if f.postCount() != 0 {
				t.Errorf("nothing may be sent for a refused input")
			}
		})
	}

	t.Run("bounds are accepted", func(t *testing.T) {
		for _, ms := range []int{1000, 15000} {
			f := newFake(t, simple(completed(`"provisional":[],"final_code":404,"final_source":"remote"`)))
			c, _ := f.newClient()
			if _, err := c.InviteProbe(context.Background(), InviteProbeParams{Ruri: ok, TimeoutMs: ms}); err != nil {
				t.Errorf("%d: %v", ms, err)
			}
			if f.posts[0].Get("X-Probe-Timeout-Ms") != fmt.Sprint(ms) {
				t.Errorf("header %q", f.posts[0].Get("X-Probe-Timeout-Ms"))
			}
		}
	})

	t.Run("exactly 1200 bytes and 8 headers", func(t *testing.T) {
		f := newFake(t, simple(completed(`"provisional":[],"final_code":404,"final_source":"remote"`)))
		c, _ := f.newClient()
		hs := []string{"X-Aa: 1", "X-Aa: 2", "X-Aa: 3", "X-Aa: 4", "X-Aa: 5", "X-Aa: 6", "X-Aa: 7", "X-Aa: 8"}
		sdp := "v=0\r\n" + strings.Repeat("a", 1195)
		hs[0] = "X-Aa: " + strings.Repeat("~", 200) // 0x7e and the 200 character limit are accepted
		if len(sdp) != 1200 {
			t.Fatalf("test setup: sdp is %d bytes", len(sdp))
		}
		if _, err := c.InviteProbe(context.Background(), InviteProbeParams{Ruri: ok, Headers: hs, SDP: sdp}); err != nil {
			t.Errorf("%v", err)
		}
	})

	t.Run("Kamailio 400 is the caller's input error", func(t *testing.T) {
		f := newFake(t, func(f *fakeKamailio, w http.ResponseWriter, r *http.Request) {
			f.recordPost(r)
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"error":"invalid_header"}`)
		})
		c, _ := f.newClient()
		_, err := c.InviteProbe(context.Background(), InviteProbeParams{Ruri: ok})
		var in *InputError
		if !errors.As(err, &in) || in.Detail != "invalid_header" {
			t.Errorf("err %v", err)
		}
	})
}

func Test_InviteProbe_request(t *testing.T) {
	f := newFake(t, simple(completed(`"provisional":[],"final_code":404,"final_source":"remote"`)))
	c, _ := f.newClient()
	sdp := "v=0\r\no=- 1 1 IN IP4 192.0.2.1\r\n"
	_, err := c.InviteProbe(context.Background(), InviteProbeParams{
		Ruri:    "sip:+15550100@sip.example.com:5070;transport=udp",
		From:    "sip:probe@sip.example.net",
		To:      "sip:+15550100@sip.example.com",
		Headers: []string{"X-Test: one", "X-Other: two"},
		SDP:     sdp,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := f.posts[0]
	if h.Get("X-Probe-Method") != "INVITE" || h.Get("X-Probe-Ruri") != "sip:+15550100@sip.example.com:5070;transport=udp" ||
		h.Get("X-Probe-From") != "sip:probe@sip.example.net" || h.Get("X-Probe-To") != "sip:+15550100@sip.example.com" ||
		h.Get("X-Probe-Timeout-Ms") != "15000" {
		t.Errorf("headers %v", h)
	}
	if got := h.Values("X-Probe-Hdr"); len(got) != 2 || got[0] != "X-Test: one" || got[1] != "X-Other: two" {
		t.Errorf("X-Probe-Hdr %v", got)
	}
	if f.postBody[0] != sdp {
		t.Errorf("body %q", f.postBody[0])
	}
}

func Test_InviteProbe_means(t *testing.T) {
	params := InviteProbeParams{Ruri: "sip:+15550100@sip.example.com"}

	t.Run("dns failure sends nothing", func(t *testing.T) {
		f := newFake(t, simple())
		c, _ := f.newClient()
		c.lookupHost = func(context.Context, string) ([]string, error) { return nil, &net.DNSError{IsNotFound: true} }
		got, err := c.InviteProbe(context.Background(), params)
		if err != nil || got.Outcome != OutcomeDNSFailure || f.postCount() != 0 {
			t.Errorf("got %+v %v posts %d", got, err, f.postCount())
		}
	})
	t.Run("temporary dns error", func(t *testing.T) {
		f := newFake(t, simple())
		c, _ := f.newClient()
		c.lookupHost = func(context.Context, string) ([]string, error) { return nil, &net.DNSError{IsTimeout: true} }
		got, _ := c.InviteProbe(context.Background(), params)
		if got.Outcome != OutcomeCheckFailed || got.Detail != "dns_error" {
			t.Errorf("got %+v", got)
		}
	})
	for _, tt := range []struct {
		name   string
		code   int
		detail string
	}{{"token", 403, "forbidden"}, {"busy", 429, "too_many_probes"}, {"send failed", 502, "send_failed"}} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, func(f *fakeKamailio, w http.ResponseWriter, r *http.Request) { w.WriteHeader(tt.code) })
			c, _ := f.newClient()
			got, err := c.InviteProbe(context.Background(), params)
			if err != nil || got.Outcome != OutcomeCheckFailed || got.Detail != tt.detail || got.ProbeID != "" {
				t.Errorf("got %+v %v", got, err)
			}
		})
	}
	t.Run("poll deadline", func(t *testing.T) {
		f := newFake(t, simple(`{"state":"inflight"}`))
		c, _ := f.newClient()
		c.wait = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
		got, _ := c.InviteProbe(context.Background(), params)
		if got.Outcome != OutcomeCheckFailed || got.Detail != "deadline" || got.ProbeID != probeID(1) {
			t.Errorf("got %+v", got)
		}
	})
}

func Test_PSTNAllowed(t *testing.T) {
	reply := func(code int, body string) func(*fakeKamailio, http.ResponseWriter, *http.Request) {
		return func(f *fakeKamailio, w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.gets++
			f.mu.Unlock()
			if r.URL.Path != "/provider-probe/v1/pstn-allowed/203.0.113.9" || r.Method != http.MethodGet {
				w.WriteHeader(404)
				return
			}
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}
	}
	tests := []struct {
		name    string
		handler func(*fakeKamailio, http.ResponseWriter, *http.Request)
		allowed bool
		err     error
	}{
		{"allowed", reply(200, `{"ip":"203.0.113.9","allowed":true}`), true, nil},
		{"not allowed", reply(200, `{"ip":"203.0.113.9","allowed":false}`), false, nil},
		{"forbidden", reply(403, ``), false, ErrProbeUnavailable},
		{"bad ip answer", reply(400, `{"error":"invalid_ip"}`), false, ErrProbeUnavailable},
		{"bad json", reply(200, `{`), false, ErrProbeUnavailable},
		{"missing field", reply(200, `{"ip":"203.0.113.9"}`), false, ErrProbeUnavailable},
		{"server error", reply(500, ``), false, ErrProbeUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, tt.handler)
			c, _ := f.newClient()
			got, err := c.PSTNAllowed(context.Background(), "203.0.113.9")
			if got != tt.allowed || !errors.Is(err, tt.err) {
				t.Errorf("got %v %v", got, err)
			}
		})
	}

	for _, ip := range []string{"", "999.1.1.1", "2001:db8::1", "1.2.3", "::ffff:203.0.113.9", "203.0.113.9/24", "203.0.113.9?x"} {
		t.Run("refused "+ip, func(t *testing.T) {
			f := newFake(t, reply(200, `{"ip":"x","allowed":true}`))
			c, _ := f.newClient()
			_, err := c.PSTNAllowed(context.Background(), ip)
			var in *InputError
			if !errors.As(err, &in) || in.Detail != "invalid_ip" || f.gets != 0 {
				t.Errorf("err %v gets %d", err, f.gets)
			}
		})
	}

	t.Run("server gone", func(t *testing.T) {
		f := newFake(t, reply(200, ``))
		c, _ := f.newClient()
		f.srv.Close()
		if _, err := c.PSTNAllowed(context.Background(), "203.0.113.9"); !errors.Is(err, ErrProbeUnavailable) {
			t.Errorf("err %v", err)
		}
	})
}

func Test_NewProbeClient(t *testing.T) {
	tests := []struct {
		name  string
		url   string
		token string
		ok    bool
	}{
		{"valid", "http://kamailio.example:5060", testToken, true},
		{"trailing slash", "http://kamailio.example:5060/", testToken, true},
		{"https", "https://kamailio.example:5060", testToken, false},
		{"no scheme", "kamailio.example:5060", testToken, false},
		{"path", "http://kamailio.example:5060/x", testToken, false},
		{"query", "http://kamailio.example:5060?x=1", testToken, false},
		{"user info", "http://u:p@kamailio.example:5060", testToken, false},
		{"empty url", "", testToken, false},
		{"empty token", "http://kamailio.example:5060", "", false},
		{"short token", "http://kamailio.example:5060", "abcdefghijklmno", false},
		{"long token", "http://kamailio.example:5060", strings.Repeat("a", 129), false},
		{"token with space", "http://kamailio.example:5060", "abcdefghijklmno pqrst", false},
		{"token with newline", "http://kamailio.example:5060", "abcdefghijklmnopqrst\n", false},
		{"token 16", "http://kamailio.example:5060", strings.Repeat("a", 16), true},
		{"token 128", "http://kamailio.example:5060", strings.Repeat("a", 128), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := NewProbeClient(tt.url, tt.token)
			if (err == nil) != tt.ok {
				t.Fatalf("err %v, want ok=%v", err, tt.ok)
			}
			if err != nil && tt.token != "" && strings.Contains(err.Error(), tt.token) {
				t.Errorf("the error must not contain the token: %v", err)
			}
			if tt.ok && !strings.HasPrefix(c.baseURL, "http://kamailio.example:5060") || (tt.ok && strings.HasSuffix(c.baseURL, "/")) {
				t.Errorf("baseURL %q", c.baseURL)
			}
		})
	}
}

func Test_unconfigured(t *testing.T) {
	p := NewUnconfiguredProber()
	if got := p.Health(context.Background(), "sip.example.com", time.Second); got.Status != StatusUnknown || got.ResultCode != CodeCheckFailed {
		t.Errorf("health %+v", got)
	}
	if _, err := p.OptionsDiagnose(context.Background(), "x", 3, time.Second); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("diagnose %v", err)
	}
	if _, err := p.InviteProbe(context.Background(), InviteProbeParams{}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("invite %v", err)
	}
	if _, err := p.PSTNAllowed(context.Background(), "203.0.113.9"); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("pstn %v", err)
	}
}

func Test_InputError_message(t *testing.T) {
	if (&InputError{Detail: "invalid_ip"}).Error() != "invalid input: invalid_ip" {
		t.Errorf("unexpected message")
	}
}

func Test_JSONShape(t *testing.T) {
	data, err := json.Marshal(&InviteProbeResult{Outcome: OutcomeNoResponse, Provisional: []int{}})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(data, &m)
	for _, k := range []string{"outcome", "provisional", "cancel_sent", "answered", "bye_sent"} {
		if _, ok := m[k]; !ok {
			t.Errorf("%s must always be present: %s", k, data)
		}
	}
	for _, k := range []string{"final_code", "final_ms", "first_response_ms", "remote_ip", "detail", "probe_id"} {
		if _, ok := m[k]; ok {
			t.Errorf("%s must be omitted when unknown: %s", k, data)
		}
	}
}

// The id belongs to a probe Kamailio accepted, whatever the result of reading it was.
func Test_probeID_keptOnLaterFailures(t *testing.T) {
	for name, state := range map[string]string{
		"local code":   completed(`"final_code":500,"final_source":"local","final_ms":9`),
		"no final":     completed(`"provisional":[]`),
		"unknown code": completed(`"final_code":100,"final_source":"remote"`),
	} {
		t.Run("options "+name, func(t *testing.T) {
			f := newFake(t, simple(state))
			c, _ := f.newClient()
			a := c.optionsAttempt(context.Background(), "sip.example.com", 5*time.Second)
			if a.ResultCode != CodeCheckFailed || a.ProbeID != probeID(1) {
				t.Errorf("got %+v", a)
			}
		})
		t.Run("invite "+name, func(t *testing.T) {
			f := newFake(t, simple(state))
			c, _ := f.newClient()
			got, _ := c.InviteProbe(context.Background(), InviteProbeParams{Ruri: "sip:+155****0100@sip.example.com"})
			if got.Outcome != OutcomeCheckFailed || got.ProbeID != probeID(1) {
				t.Errorf("got %+v", got)
			}
		})
	}

	t.Run("invite transport error", func(t *testing.T) {
		f := newFake(t, func(f *fakeKamailio, w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				hj, _ := w.(http.Hijacker)
				conn, _, _ := hj.Hijack()
				_ = conn.Close()
				return
			}
			simple()(f, w, r)
		})
		c, _ := f.newClient()
		got, _ := c.InviteProbe(context.Background(), InviteProbeParams{Ruri: "sip:+155****0100@sip.example.com"})
		if got.Outcome != OutcomeCheckFailed || got.Detail != "transport" || got.ProbeID != probeID(1) {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("invite late read failed", func(t *testing.T) {
		local := inviteState(`"provisional":[],"final_code":408,"final_reason":"Local","final_source":"local","final_ms":15001`)
		f := newFake(t, func(f *fakeKamailio, w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && f.gets > 0 {
				w.WriteHeader(404)
				return
			}
			simple(local)(f, w, r)
		})
		c, _ := f.newClient()
		got, _ := c.InviteProbe(context.Background(), InviteProbeParams{Ruri: "sip:+155****0100@sip.example.com"})
		if got.Detail != "late_read_failed" || got.ProbeID != probeID(1) {
			t.Errorf("got %+v", got)
		}
	})
}

func Test_JSONShape_probeID(t *testing.T) {
	data, err := json.Marshal(&OptionsDiagnosis{Attempts: []OptionsAttempt{{ResultCode: "200", Status: StatusHealthy, ProbeID: probeID(1)}, {ResultCode: CodeCheckFailed, Status: StatusUnknown, Detail: "send_failed"}}})
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Attempts []map[string]any `json:"attempts"`
	}
	_ = json.Unmarshal(data, &m)
	if len(m.Attempts) != 2 || m.Attempts[0]["probe_id"] != probeID(1) {
		t.Errorf("probe_id must be present when known: %s", data)
	}
	if _, ok := m.Attempts[1]["probe_id"]; ok {
		t.Errorf("probe_id must be omitted when unknown: %s", data)
	}

	data, _ = json.Marshal(&InviteProbeResult{Outcome: OutcomeRinging, Provisional: []int{}, ProbeID: probeID(2)})
	var inv map[string]any
	_ = json.Unmarshal(data, &inv)
	if inv["probe_id"] != probeID(2) {
		t.Errorf("probe_id must be present when known: %s", data)
	}
}

func Test_poll_transportRetry(t *testing.T) {
	done := completed(`"final_code":200,"final_source":"remote","final_ms":9`)

	// failOnce drops the connection of the first GET.
	failOnce := func(n int) func(*fakeKamailio, http.ResponseWriter, *http.Request) {
		return func(f *fakeKamailio, w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				simple()(f, w, r)
				return
			}
			f.mu.Lock()
			f.gets++
			i := f.gets
			f.mu.Unlock()
			if i <= n {
				hj, _ := w.(http.Hijacker)
				conn, _, _ := hj.Hijack()
				_ = conn.Close()
				return
			}
			_, _ = io.WriteString(w, done)
		}
	}

	t.Run("one dropped read is retried", func(t *testing.T) {
		f := newFake(t, failOnce(1))
		c, _ := f.newClient()
		if a := c.optionsAttempt(context.Background(), "sip.example.com", 5*time.Second); a.ResultCode != "200" {
			t.Errorf("got %s %q", a.ResultCode, a.Detail)
		}
	})
	t.Run("two dropped reads in a row end the poll", func(t *testing.T) {
		f := newFake(t, failOnce(2))
		c, _ := f.newClient()
		if a := c.optionsAttempt(context.Background(), "sip.example.com", 5*time.Second); a.ResultCode != CodeCheckFailed || a.Detail != "transport" {
			t.Errorf("got %s %q", a.ResultCode, a.Detail)
		}
	})
	t.Run("the retry survives an invite probe that was answered", func(t *testing.T) {
		f := newFake(t, failOnce(1))
		c, _ := f.newClient()
		f.handler = func(f2 *fakeKamailio, w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				simple()(f2, w, r)
				return
			}
			f2.mu.Lock()
			f2.gets++
			i := f2.gets
			f2.mu.Unlock()
			if i == 1 {
				hj, _ := w.(http.Hijacker)
				conn, _, _ := hj.Hijack()
				_ = conn.Close()
				return
			}
			_, _ = io.WriteString(w, inviteState(`"provisional":[],"final_code":200,"final_source":"remote","answered":true,"bye_sent":true`))
		}
		got, _ := c.InviteProbe(context.Background(), InviteProbeParams{Ruri: "sip:+15550100@sip.example.com"})
		if got.Outcome != OutcomeAnswered || !got.ByeSent {
			t.Errorf("got %+v", got)
		}
	})
}

// Test_probeConstants pins the time limits that other components depend on (the caller RPC timeouts, the Kamailio API limits).
func Test_probeConstants(t *testing.T) {
	tests := []struct {
		name   string
		got    time.Duration
		expect time.Duration
	}{
		{"lateAnswerWait", lateAnswerWait, 10 * time.Second},
		{"httpTimeout", httpTimeout, 3 * time.Second},
		{"dnsBudget", dnsBudget, 2 * time.Second},
		{"pollSlack", pollSlack, 3 * time.Second},
		{"minProbeTimeout", minProbeTimeout, time.Second},
		{"maxOptionsTimeout", maxOptionsTimeout, 5 * time.Second},
		{"maxInviteTimeout", maxInviteTimeout, 15 * time.Second},
		{"MinTimeout", MinTimeout, time.Second},
		{"MaxTimeout", MaxTimeout, 5 * time.Second},
	}
	for _, tt := range tests {
		if tt.got != tt.expect {
			t.Errorf("Wrong match. %s expect: %v, got: %v", tt.name, tt.expect, tt.got)
		}
	}

	c, err := NewProbeClient("http://127.0.0.1:5090", testToken)
	if err != nil {
		t.Fatalf("NewProbeClient: %v", err)
	}
	if c.lateWait != lateAnswerWait {
		t.Errorf("Wrong match. lateWait expect: %v, got: %v", lateAnswerWait, c.lateWait)
	}
	if c.httpClient.Timeout != httpTimeout {
		t.Errorf("Wrong match. http timeout expect: %v, got: %v", httpTimeout, c.httpClient.Timeout)
	}
}

// Test_Health_noRedirect checks that a 3xx answer of the probe API is not followed: the token must not go anywhere else.
func Test_Health_noRedirect(t *testing.T) {
	var targetHits int
	var mu sync.Mutex
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		targetHits++
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		_, _ = fmt.Fprintf(w, `{"id":%q}`, probeID(1))
	}))
	t.Cleanup(target.Close)

	f := newFake(t, func(f *fakeKamailio, w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
	})
	c, _ := f.newClient()
	got := c.Health(context.Background(), "sip.example.com", 2*time.Second)
	if got.Status != StatusUnknown || got.ResultCode != CodeCheckFailed {
		t.Errorf("Wrong match. got: %+v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if targetHits != 0 {
		t.Errorf("Wrong match. the redirect was followed %d times", targetHits)
	}
}
