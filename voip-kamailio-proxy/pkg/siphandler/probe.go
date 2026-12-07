package siphandler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Prober is what the listen handler needs from the SIP side. The only
// implementation that sends anything is ProbeClient, which asks Kamailio to
// send the SIP request from the socket real calls use.
type Prober interface {
	// Health sends one OPTIONS and returns the verdict. It never fails: a probe
	// that could not run is an unknown verdict.
	Health(ctx context.Context, hostname string, timeout time.Duration) *HealthCheckResult
	// OptionsDiagnose resolves the hostname and sends count OPTIONS in sequence.
	OptionsDiagnose(ctx context.Context, hostname string, count int, timeout time.Duration) (*OptionsDiagnosis, error)
	// InviteProbe sends one INVITE probe and reports what came back.
	InviteProbe(ctx context.Context, params InviteProbeParams) (*InviteProbeResult, error)
	// PSTNAllowed reports whether the address is on the inbound PSTN allow list.
	PSTNAllowed(ctx context.Context, ip string) (bool, error)
}

// Limits of the Kamailio probe API (voip-kamailio-docker/docs/provider-probe-api.md) and of this client.
const (
	probeAPIPath         = "/provider-probe/v1"
	dnsBudget            = 2 * time.Second
	httpTimeout          = 3 * time.Second
	pollSlack            = 3 * time.Second
	lateAnswerWait       = 10 * time.Second
	defaultPollInterval  = 250 * time.Millisecond
	minProbeTimeout      = time.Second
	maxOptionsTimeout    = 5 * time.Second
	maxInviteTimeout     = 15 * time.Second // spec limit of an INVITE probe, below the 30 s Kamailio accepts
	maxResponseBodyBytes = 64 * 1024
	maxHeaders           = 8
	maxHeaderValueLen    = 200
	maxSDPBytes          = 1200
	// MinTimeout and MaxTimeout bound the SIP timeout the proxy accepts for OPTIONS.
	MinTimeout = minProbeTimeout
	MaxTimeout = maxOptionsTimeout
)

// Outcomes of an INVITE probe.
const (
	OutcomeAnswered    = "answered"
	OutcomeRinging     = "ringing"
	OutcomeRejected    = "rejected"
	OutcomeNoResponse  = CodeNoResponse
	OutcomeTimeout     = "timeout"
	OutcomeDNSFailure  = CodeDNSFailure
	OutcomeCheckFailed = CodeCheckFailed
	OutcomeCompleted   = "completed"
)

var (
	reHost     = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}$`)
	reRuri     = regexp.MustCompile(`^sip:[A-Za-z0-9+*#._~%-]+@([A-Za-z0-9.-]+)(?::[0-9]{1,5})?(?:;transport=udp)?$`)
	reProbeID  = regexp.MustCompile(`^vprobe-[0-9a-f]{32}$`)
	reHdrName  = regexp.MustCompile(`^[A-Za-z0-9-]{2,}$`)
	reURIField = regexp.MustCompile(`^sip:[A-Za-z0-9+*#._~%-]+@[A-Za-z0-9.-]+(?::[0-9]{1,5})?(?:;transport=udp)?$`)
)

// DNSResult is the outcome of the proxy's own name resolution.
type DNSResult struct {
	ResultCode string   `json:"result_code"` // "ok", "dns-failure" or "check-failed"
	IPs        []string `json:"ips"`         // IPv4 addresses, evidence of the proxy's own lookup
	Detail     string   `json:"detail,omitempty"`
}

// OptionsAttempt is one OPTIONS of a diagnosis.
type OptionsAttempt struct {
	ResultCode string `json:"result_code"`
	Status     Status `json:"status"`
	RttMs      int    `json:"rtt_ms"`
	Detail     string `json:"detail,omitempty"`
	// ProbeID is the Kamailio probe id, which is also the SIP Call-ID of the
	// OPTIONS (vprobe-<32 hex>). Empty when Kamailio did not accept the probe.
	ProbeID string `json:"probe_id,omitempty"`
}

// OptionsDiagnosis is the answer of OptionsDiagnose.
type OptionsDiagnosis struct {
	Outcome  string           `json:"outcome"` // "completed" or "check-failed"
	Detail   string           `json:"detail,omitempty"`
	Hostname string           `json:"hostname"`
	DNS      DNSResult        `json:"dns"`
	Attempts []OptionsAttempt `json:"attempts"`
}

// InviteProbeParams are the inputs of an INVITE probe. TimeoutMs 0 means the 15 s default.
type InviteProbeParams struct {
	Ruri      string
	From      string
	To        string
	Headers   []string
	SDP       string
	TimeoutMs int
}

// InviteProbeResult is the answer of InviteProbe.
type InviteProbeResult struct {
	Outcome         string `json:"outcome"`
	Detail          string `json:"detail,omitempty"`
	Provisional     []int  `json:"provisional"`
	FinalCode       *int   `json:"final_code,omitempty"`
	FinalReason     string `json:"final_reason,omitempty"`
	FirstResponseMs *int   `json:"first_response_ms,omitempty"`
	FinalMs         *int   `json:"final_ms,omitempty"`
	RemoteIP        string `json:"remote_ip,omitempty"`
	CancelSent      bool   `json:"cancel_sent"`
	Answered        bool   `json:"answered"`
	ByeSent         bool   `json:"bye_sent"`
	// ProbeID is the Kamailio probe id, which is also the SIP Call-ID of the
	// INVITE (vprobe-<32 hex>). Empty when Kamailio did not accept the probe.
	ProbeID string `json:"probe_id,omitempty"`
}

// probeState is the GET /probes/<id> answer of Kamailio.
type probeState struct {
	State           string `json:"state"`
	Provisional     []int  `json:"provisional"`
	FinalCode       *int   `json:"final_code"`
	FinalReason     string `json:"final_reason"`
	FinalSource     string `json:"final_source"`
	FinalMs         *int   `json:"final_ms"`
	RemoteIP        string `json:"remote_ip"`
	FirstResponseMs *int   `json:"first_response_ms"`
	CancelSent      bool   `json:"cancel_sent"`
	Answered        bool   `json:"answered"`
	ByeSent         bool   `json:"bye_sent"`
}

// ProbeClient talks to the probe API Kamailio serves on its internal listener.
type ProbeClient struct {
	baseURL      string
	token        string
	httpClient   *http.Client
	lookupHost   func(ctx context.Context, host string) ([]string, error)
	lookupSRV    func(ctx context.Context, host string) (bool, error)
	wait         func(ctx context.Context, d time.Duration) error
	pollInterval time.Duration
	lateWait     time.Duration
}

// unconfigured is the Prober used when the Kamailio probe is not set up.
type unconfigured struct{}

// NewUnconfiguredProber returns a Prober whose health checks are unknown and
// whose other calls fail with ErrNotConfigured.
func NewUnconfiguredProber() Prober { return unconfigured{} }

func (unconfigured) Health(context.Context, string, time.Duration) *HealthCheckResult {
	return &HealthCheckResult{Status: StatusUnknown, ResultCode: CodeCheckFailed}
}

func (unconfigured) OptionsDiagnose(context.Context, string, int, time.Duration) (*OptionsDiagnosis, error) {
	return nil, ErrNotConfigured
}

func (unconfigured) InviteProbe(context.Context, InviteProbeParams) (*InviteProbeResult, error) {
	return nil, ErrNotConfigured
}

func (unconfigured) PSTNAllowed(context.Context, string) (bool, error) {
	return false, ErrNotConfigured
}

var reToken = regexp.MustCompile(`^[A-Za-z0-9._~-]{16,128}$`)

// NewProbeClient validates the address (http, host and port, no path) and the
// token and returns the client. Both must be valid.
func NewProbeClient(baseURL, token string) (*ProbeClient, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "http" || u.Host == "" || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.User != nil || u.Fragment != "" {
		return nil, fmt.Errorf("probe url must be http://host:port without path")
	}
	if !reToken.MatchString(token) {
		return nil, fmt.Errorf("probe token must be 16 to 128 characters of [A-Za-z0-9._~-]")
	}

	return &ProbeClient{
		baseURL: "http://" + u.Host,
		token:   token,
		httpClient: &http.Client{
			Timeout:   httpTimeout,
			Transport: &http.Transport{DisableKeepAlives: true},
			// Kamailio never redirects; do not forward the token anywhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		lookupHost: net.DefaultResolver.LookupHost,
		lookupSRV: func(ctx context.Context, host string) (bool, error) {
			_, addrs, errSRV := net.DefaultResolver.LookupSRV(ctx, "sip", "udp", host)
			return len(addrs) > 0, errSRV
		},
		wait:         sleepCtx,
		pollInterval: defaultPollInterval,
		lateWait:     lateAnswerWait,
	}, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// resolve is the proxy's own DNS step. A name Kamailio could not take is a
// dns-failure (a provider configuration error), a resolver that fails
// temporarily is check-failed.
func (c *ProbeClient) resolve(ctx context.Context, host string) DNSResult {
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Is4() {
			return DNSResult{ResultCode: "ok", IPs: []string{host}}
		}
		return DNSResult{ResultCode: CodeDNSFailure, IPs: []string{}, Detail: "invalid_hostname"}
	}
	if !reHost.MatchString(host) || strings.HasPrefix(host, ".") || strings.Contains(host, "..") {
		return DNSResult{ResultCode: CodeDNSFailure, IPs: []string{}, Detail: "invalid_hostname"}
	}

	ctxDNS, cancel := context.WithTimeout(ctx, dnsBudget)
	defer cancel()

	addrs, err := c.lookupHost(ctxDNS, host)
	if err == nil {
		ips := []string{}
		for _, a := range addrs {
			if ip, errParse := netip.ParseAddr(a); errParse == nil && ip.Is4() {
				ips = append(ips, a)
			}
		}
		return DNSResult{ResultCode: "ok", IPs: ips}
	}

	var dnsErr *net.DNSError
	if !errors.As(err, &dnsErr) || !dnsErr.IsNotFound {
		return DNSResult{ResultCode: CodeCheckFailed, IPs: []string{}, Detail: "dns_error"}
	}

	// Kamailio also looks up SRV when no port is given.
	found, errSRV := c.lookupSRV(ctxDNS, host)
	if found {
		return DNSResult{ResultCode: "ok", IPs: []string{}}
	}
	var srvErr *net.DNSError
	if errSRV != nil && (!errors.As(errSRV, &srvErr) || !srvErr.IsNotFound) {
		return DNSResult{ResultCode: CodeCheckFailed, IPs: []string{}, Detail: "dns_error"}
	}

	return DNSResult{ResultCode: CodeDNSFailure, IPs: []string{}}
}

// apiFail describes why a call of the probe API did not give a usable answer.
type apiFail struct {
	input  bool   // true: Kamailio refused the caller's input (400)
	detail string // short name
}

func (c *ProbeClient) do(ctx context.Context, method, path string, hdr http.Header, body []byte) (int, []byte, *apiFail) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+probeAPIPath+path, rd)
	if err != nil {
		return 0, nil, &apiFail{detail: "request"}
	}
	for k, vs := range hdr {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("X-Probe-Token", c.token)

	res, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, &apiFail{detail: "deadline"}
		}
		return 0, nil, &apiFail{detail: "transport"}
	}
	defer func() { _ = res.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBodyBytes))
	if err != nil {
		return 0, nil, &apiFail{detail: "transport"}
	}

	return res.StatusCode, data, nil
}

// errorName extracts the {"error": "..."} name of a probe API error answer.
func errorName(data []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &e) != nil {
		return ""
	}
	return e.Error
}

// failFromStatus converts a non-success answer into an apiFail.
func failFromStatus(status int, data []byte) *apiFail {
	switch status {
	case http.StatusBadRequest:
		if name := errorName(data); name != "" {
			return &apiFail{input: true, detail: name}
		}
		return &apiFail{detail: "http_400"}
	case http.StatusForbidden:
		return &apiFail{detail: "forbidden"}
	case http.StatusNotFound:
		return &apiFail{detail: "not_found"}
	case http.StatusTooManyRequests:
		return &apiFail{detail: "too_many_probes"}
	case http.StatusBadGateway:
		return &apiFail{detail: "send_failed"}
	default:
		return &apiFail{detail: "http_" + strconv.Itoa(status)}
	}
}

func (c *ProbeClient) start(ctx context.Context, method, ruri string, timeoutMs int, extra http.Header, sdp string) (string, *apiFail) {
	hdr := http.Header{}
	for k, vs := range extra {
		hdr[k] = vs
	}
	hdr.Set("X-Probe-Method", method)
	hdr.Set("X-Probe-Ruri", ruri)
	hdr.Set("X-Probe-Timeout-Ms", strconv.Itoa(timeoutMs))

	var body []byte
	if sdp != "" {
		body = []byte(sdp)
	}
	status, data, fail := c.do(ctx, http.MethodPost, "/probes", hdr, body)
	if fail != nil {
		return "", fail
	}
	if status != http.StatusAccepted {
		return "", failFromStatus(status, data)
	}

	var res struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(data, &res) != nil || !reProbeID.MatchString(res.ID) {
		return "", &apiFail{detail: "bad_response"}
	}

	return res.ID, nil
}

func (c *ProbeClient) read(ctx context.Context, id string) (*probeState, *apiFail) {
	status, data, fail := c.do(ctx, http.MethodGet, "/probes/"+id, nil, nil)
	if fail != nil {
		return nil, fail
	}
	if status != http.StatusOK {
		return nil, failFromStatus(status, data)
	}

	var st probeState
	if json.Unmarshal(data, &st) != nil || (st.State != "inflight" && st.State != "completed") {
		return nil, &apiFail{detail: "bad_response"}
	}

	return &st, nil
}

// poll reads the probe until it is completed. The deadline starts after the POST
// was accepted: Kamailio resolves the name inside the POST and starts its timers
// afterwards.
func (c *ProbeClient) poll(ctx context.Context, id string, timeout time.Duration) (*probeState, *apiFail) {
	ctxPoll, cancel := context.WithTimeout(ctx, timeout+pollSlack)
	defer cancel()

	// A single failed read must not hide a probe that is running (an INVITE probe
	// can be answered and billed): one transport error is retried, a second ends it.
	retried := false
	for {
		st, fail := c.read(ctxPoll, id)
		if fail != nil {
			if fail.detail != "transport" || retried {
				return nil, fail
			}
			retried = true
			if err := c.wait(ctxPoll, c.pollInterval); err != nil {
				return nil, &apiFail{detail: "deadline"}
			}
			continue
		}
		if st.State == "completed" {
			return st, nil
		}
		if err := c.wait(ctxPoll, c.pollInterval); err != nil {
			return nil, &apiFail{detail: "deadline"}
		}
	}
}

func clampTimeout(d time.Duration) time.Duration {
	if d < MinTimeout {
		return MinTimeout
	}
	if d > MaxTimeout {
		return MaxTimeout
	}
	return d
}

func checkFailedAttempt(detail string) OptionsAttempt {
	return OptionsAttempt{ResultCode: CodeCheckFailed, Status: StatusUnknown, Detail: detail}
}

// optionsAttempt sends one OPTIONS to host and waits for the answer.
func (c *ProbeClient) optionsAttempt(ctx context.Context, host string, timeout time.Duration) OptionsAttempt {
	id, fail := c.start(ctx, "OPTIONS", "sip:healthcheck@"+host, int(timeout/time.Millisecond), nil, "")
	if fail != nil {
		return checkFailedAttempt(fail.detail)
	}

	a := c.optionsResult(ctx, id, timeout)
	// The OPTIONS left Kamailio once the probe was accepted, so its id names a
	// SIP Call-ID even when reading the result failed.
	a.ProbeID = id

	return a
}

// optionsResult polls the accepted probe id and derives the attempt from it.
func (c *ProbeClient) optionsResult(ctx context.Context, id string, timeout time.Duration) OptionsAttempt {
	st, fail := c.poll(ctx, id, timeout)
	if fail != nil {
		return checkFailedAttempt(fail.detail)
	}

	rtt := 0
	if st.FinalMs != nil {
		rtt = *st.FinalMs
	}
	if st.FinalCode == nil {
		return checkFailedAttempt("bad_response")
	}
	if st.FinalSource == "local" {
		if *st.FinalCode == 408 {
			return OptionsAttempt{ResultCode: CodeNoResponse, Status: StatusUnhealthy, RttMs: rtt}
		}
		return checkFailedAttempt("local_" + strconv.Itoa(*st.FinalCode))
	}

	status, code := Classify(*st.FinalCode)
	if status == StatusUnknown {
		return checkFailedAttempt("bad_response")
	}

	return OptionsAttempt{ResultCode: code, Status: status, RttMs: rtt}
}

// Health implements Prober.
func (c *ProbeClient) Health(ctx context.Context, hostname string, timeout time.Duration) *HealthCheckResult {
	dns := c.resolve(ctx, hostname)
	switch dns.ResultCode {
	case CodeDNSFailure:
		return &HealthCheckResult{Status: StatusUnhealthy, ResultCode: CodeDNSFailure}
	case CodeCheckFailed:
		return &HealthCheckResult{Status: StatusUnknown, ResultCode: CodeCheckFailed}
	}

	a := c.optionsAttempt(ctx, hostname, clampTimeout(timeout))
	return &HealthCheckResult{Status: a.Status, ResultCode: a.ResultCode}
}

// OptionsDiagnose implements Prober. count and timeout are validated by the caller.
func (c *ProbeClient) OptionsDiagnose(ctx context.Context, hostname string, count int, timeout time.Duration) (*OptionsDiagnosis, error) {
	res := &OptionsDiagnosis{
		Outcome:  OutcomeCompleted,
		Hostname: hostname,
		DNS:      c.resolve(ctx, hostname),
		Attempts: []OptionsAttempt{},
	}
	if res.DNS.ResultCode != "ok" {
		return res, nil
	}

	for i := 0; i < count; i++ {
		res.Attempts = append(res.Attempts, c.optionsAttempt(ctx, hostname, clampTimeout(timeout)))
	}

	return res, nil
}

func validHeaderLine(line string) bool {
	name, value, ok := strings.Cut(line, ":")
	if !ok || !reHdrName.MatchString(name) {
		return false
	}
	value = strings.TrimPrefix(value, " ")
	if len(value) < 1 || len(value) > maxHeaderValueLen {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r > 0x7e {
			return false
		}
	}
	return true
}

func hasRingback(prov []int) bool {
	for _, p := range prov {
		if p == 180 || p == 183 {
			return true
		}
	}
	return false
}

// inviteResult derives the outcome from the final read of a probe.
func inviteResult(st *probeState) *InviteProbeResult {
	prov := st.Provisional
	if prov == nil {
		prov = []int{}
	}
	res := &InviteProbeResult{
		Provisional:     prov,
		FinalCode:       st.FinalCode,
		FinalReason:     st.FinalReason,
		FirstResponseMs: st.FirstResponseMs,
		FinalMs:         st.FinalMs,
		RemoteIP:        st.RemoteIP,
		CancelSent:      st.CancelSent,
		Answered:        st.Answered,
		ByeSent:         st.ByeSent,
	}

	ring := hasRingback(prov)
	switch {
	case st.Answered:
		res.Outcome = OutcomeAnswered
	case st.FinalCode == nil:
		res.Outcome, res.Detail = OutcomeCheckFailed, "bad_response"
	case st.FinalSource == "local":
		switch {
		case *st.FinalCode != 408:
			res.Outcome, res.Detail = OutcomeCheckFailed, "local_"+strconv.Itoa(*st.FinalCode)
		case ring:
			res.Outcome = OutcomeRinging
		case len(prov) == 0:
			res.Outcome = OutcomeNoResponse
		default:
			res.Outcome = OutcomeTimeout
		}
	case *st.FinalCode == 487 && ring:
		res.Outcome = OutcomeRinging
	case *st.FinalCode >= 300 && *st.FinalCode <= 699:
		res.Outcome = OutcomeRejected
	case *st.FinalCode >= 200 && *st.FinalCode < 300:
		res.Outcome = OutcomeAnswered
		res.Answered = true
	default:
		res.Outcome, res.Detail = OutcomeCheckFailed, "bad_response"
	}

	return res
}

func checkFailedInvite(detail string) *InviteProbeResult {
	return &InviteProbeResult{Outcome: OutcomeCheckFailed, Detail: detail, Provisional: []int{}}
}

// InviteProbe implements Prober.
func (c *ProbeClient) InviteProbe(ctx context.Context, p InviteProbeParams) (*InviteProbeResult, error) {
	timeoutMs := p.TimeoutMs
	if timeoutMs == 0 {
		timeoutMs = int(maxInviteTimeout / time.Millisecond)
	}
	if timeoutMs < int(minProbeTimeout/time.Millisecond) || timeoutMs > int(maxInviteTimeout/time.Millisecond) {
		return nil, &InputError{Detail: "invalid_timeout"}
	}

	m := reRuri.FindStringSubmatch(p.Ruri)
	if m == nil {
		return nil, &InputError{Detail: "invalid_ruri"}
	}
	for _, f := range []string{p.From, p.To} {
		if f != "" && !reURIField.MatchString(f) {
			return nil, &InputError{Detail: "invalid_uri"}
		}
	}
	if len(p.Headers) > maxHeaders {
		return nil, &InputError{Detail: "too_many_headers"}
	}
	for _, h := range p.Headers {
		if !validHeaderLine(h) {
			return nil, &InputError{Detail: "invalid_header"}
		}
	}
	if p.SDP != "" && (len(p.SDP) > maxSDPBytes || !strings.HasPrefix(p.SDP, "v=0")) {
		return nil, &InputError{Detail: "invalid_body"}
	}

	switch dns := c.resolve(ctx, m[1]); dns.ResultCode {
	case CodeDNSFailure:
		return &InviteProbeResult{Outcome: OutcomeDNSFailure, Provisional: []int{}}, nil
	case CodeCheckFailed:
		return checkFailedInvite(dns.Detail), nil
	}

	extra := http.Header{}
	if p.From != "" {
		extra.Set("X-Probe-From", p.From)
	}
	if p.To != "" {
		extra.Set("X-Probe-To", p.To)
	}
	for _, h := range p.Headers {
		extra.Add("X-Probe-Hdr", h)
	}

	id, fail := c.start(ctx, "INVITE", p.Ruri, timeoutMs, extra, p.SDP)
	if fail != nil {
		if fail.input {
			return nil, &InputError{Detail: fail.detail}
		}
		return checkFailedInvite(fail.detail), nil
	}

	timeout := time.Duration(timeoutMs) * time.Millisecond
	st, fail := c.poll(ctx, id, timeout)
	if fail != nil {
		res := checkFailedInvite(fail.detail)
		res.ProbeID = id

		return res, nil
	}

	// Kamailio answers a late 2xx after the probe completed with a local final
	// response: read the result once more before reporting that nobody answered.
	lateReadFailed := false
	if st.FinalSource == "local" && st.FinalCode != nil && *st.FinalCode == 408 && !st.Answered {
		lateReadFailed = true
		if err := c.wait(ctx, c.lateWait); err == nil {
			if again, failAgain := c.read(ctx, id); failAgain == nil {
				st, lateReadFailed = again, false
			}
		}
	}

	res := inviteResult(st)
	res.ProbeID = id
	if lateReadFailed && res.Detail == "" {
		// A late 2xx (billable) may have been missed: say so instead of reporting a clean no-response.
		res.Detail = "late_read_failed"
	}

	return res, nil
}

// PSTNAllowed implements Prober.
func (c *ProbeClient) PSTNAllowed(ctx context.Context, ip string) (bool, error) {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() {
		return false, &InputError{Detail: "invalid_ip"}
	}

	status, data, fail := c.do(ctx, http.MethodGet, "/pstn-allowed/"+addr.String(), nil, nil)
	if fail != nil {
		return false, fmt.Errorf("%w: %s", ErrProbeUnavailable, fail.detail)
	}
	if status != http.StatusOK {
		return false, fmt.Errorf("%w: %s", ErrProbeUnavailable, failFromStatus(status, data).detail)
	}

	var res struct {
		IP      string `json:"ip"`
		Allowed *bool  `json:"allowed"`
	}
	if json.Unmarshal(data, &res) != nil || res.Allowed == nil {
		return false, fmt.Errorf("%w: bad_response", ErrProbeUnavailable)
	}

	return *res.Allowed, nil
}
