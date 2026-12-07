package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"monorepo/bin-common-handler/models/sock"
)

// Caller timeouts of the Kamailio probe RPCs, in milliseconds. They are the time budgets of
// voip-kamailio-proxy/docs/probe-rpc.md (the proxy caps are 9s, 35s, 36s and 9s).
const (
	requestTimeoutKamailioOptionsDiagnose int = 40000
	requestTimeoutKamailioInviteProbe     int = 40000
	requestTimeoutKamailioPSTNAllowed     int = 10000
)

// KamailioProviderHealthResult is the result of a provider health check via kamailio-proxy.
type KamailioProviderHealthResult struct {
	Status     string `json:"status"`      // "healthy" | "unhealthy" | "unknown"
	ResultCode string `json:"result_code"` // a SIP response code ("200", "404"), "no-response", "dns-failure" or "check-failed"
}

// KamailioProbeError is a refusal of a probe RPC that is not a result: 400 (an input the caller can fix, Detail is its name)
// or 503 (the probe API is not available).
type KamailioProbeError struct {
	StatusCode int
	Detail     string
}

// Error implements error. The detail is a fixed name, never caller input.
func (e *KamailioProbeError) Error() string {
	return fmt.Sprintf("kamailio probe refused. status: %d, detail: %s", e.StatusCode, e.Detail)
}

// KamailioDNSResult is the DNS step of an OPTIONS diagnosis.
type KamailioDNSResult struct {
	ResultCode string   `json:"result_code"` // ok | dns-failure | check-failed
	IPs        []string `json:"ips"`
	Detail     string   `json:"detail,omitempty"`
}

// KamailioOptionsAttempt is one OPTIONS of a diagnosis.
type KamailioOptionsAttempt struct {
	ResultCode string `json:"result_code"`
	Status     string `json:"status"`
	RTTMs      int    `json:"rtt_ms"`
	Detail     string `json:"detail,omitempty"`
	ProbeID    string `json:"probe_id,omitempty"` // the Kamailio probe id, which is the SIP Call-ID of the OPTIONS
}

// KamailioOptionsDiagnoseResult is the answer of /v1/providers/options-diagnose.
type KamailioOptionsDiagnoseResult struct {
	Outcome  string                   `json:"outcome"` // completed | check-failed
	Detail   string                   `json:"detail,omitempty"`
	Hostname string                   `json:"hostname"`
	DNS      KamailioDNSResult        `json:"dns"`
	Attempts []KamailioOptionsAttempt `json:"attempts"`
}

// KamailioInviteProbeRequest is the body of /v1/providers/invite-probe.
type KamailioInviteProbeRequest struct {
	RURI      string   `json:"ruri"`
	From      string   `json:"from,omitempty"`
	To        string   `json:"to,omitempty"`
	Headers   []string `json:"headers,omitempty"`
	SDP       string   `json:"sdp,omitempty"`
	TimeoutMS int      `json:"timeout_ms,omitempty"`
}

// KamailioInviteProbeResult is the answer of /v1/providers/invite-probe.
type KamailioInviteProbeResult struct {
	Outcome         string `json:"outcome"` // answered | ringing | rejected | no-response | timeout | dns-failure | check-failed
	Detail          string `json:"detail,omitempty"`
	Provisional     []int  `json:"provisional"`
	FinalCode       int    `json:"final_code,omitempty"`
	FinalReason     string `json:"final_reason,omitempty"`
	FirstResponseMs int    `json:"first_response_ms,omitempty"`
	FinalMs         int    `json:"final_ms,omitempty"`
	RemoteIP        string `json:"remote_ip,omitempty"`
	CancelSent      bool   `json:"cancel_sent"`
	Answered        bool   `json:"answered"`
	ByeSent         bool   `json:"bye_sent"`
	ProbeID         string `json:"probe_id,omitempty"` // the Kamailio probe id, which is the SIP Call-ID of the INVITE
}

// kamailioPost sends one probe RPC and decodes a 200 answer into out. A 400 or 503 is returned as *KamailioProbeError,
// any other status as the usual status error.
func (r *requestHandler) kamailioPost(ctx context.Context, uri, resource string, timeout int, in any, out any) error {
	m, err := json.Marshal(in)
	if err != nil {
		return err
	}

	tmp, err := r.sendRequestKamailio(ctx, uri, sock.RequestMethodPost, resource, timeout, 0, ContentTypeJSON, m)
	if err != nil {
		return err
	}

	if tmp != nil && (tmp.StatusCode == http.StatusBadRequest || tmp.StatusCode == http.StatusServiceUnavailable) {
		var body struct {
			Detail string `json:"detail"`
		}
		_ = json.Unmarshal(tmp.Data, &body)
		return &KamailioProbeError{StatusCode: tmp.StatusCode, Detail: body.Detail}
	}

	return parseResponse(tmp, out)
}

// KamailioV1ProviderHealthCheck sends a SIP OPTIONS health check request to voip-kamailio-proxy
// via RabbitMQ RPC and returns the result.
//
// voip-kamailio-proxy sends the OPTIONS through Kamailio, from the socket real calls use, and returns:
//   - Status "healthy" for every answer except 401, 403, 407 and 5xx
//   - Status "unhealthy" for those answers, for no answer and for a name that does not resolve
//   - Status "unknown" when its probe means failed (ResultCode "check-failed")
//   - ResultCode: the SIP response code, "no-response", "dns-failure" or "check-failed"
//
// The RPC timeout is 10s, above the 9s cap of the proxy.
func (r *requestHandler) KamailioV1ProviderHealthCheck(ctx context.Context, hostname string) (*KamailioProviderHealthResult, error) {
	uri := "/v1/providers/health"

	type Data struct {
		Hostname string `json:"hostname"`
	}

	var res KamailioProviderHealthResult
	if err := r.kamailioPost(ctx, uri, "kamailio/providers/health", requestTimeoutKamailio, Data{Hostname: hostname}, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// KamailioV1ProviderOptionsDiagnose asks voip-kamailio-proxy for a DNS lookup and count OPTIONS to the hostname.
// count is 1..3 and timeoutMS 1000..5000 (0 takes the proxy default).
func (r *requestHandler) KamailioV1ProviderOptionsDiagnose(ctx context.Context, hostname string, count int, timeoutMS int) (*KamailioOptionsDiagnoseResult, error) {
	uri := "/v1/providers/options-diagnose"

	type Data struct {
		Hostname  string `json:"hostname"`
		Count     int    `json:"count,omitempty"`
		TimeoutMS int    `json:"timeout_ms,omitempty"`
	}

	var res KamailioOptionsDiagnoseResult
	if err := r.kamailioPost(ctx, uri, "kamailio/providers/options-diagnose", requestTimeoutKamailioOptionsDiagnose, Data{Hostname: hostname, Count: count, TimeoutMS: timeoutMS}, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// KamailioV1ProviderInviteProbe asks voip-kamailio-proxy to send one INVITE probe through Kamailio.
// The probe can reach a real phone and be billed: the caller decides whether it may run.
func (r *requestHandler) KamailioV1ProviderInviteProbe(ctx context.Context, req *KamailioInviteProbeRequest) (*KamailioInviteProbeResult, error) {
	uri := "/v1/providers/invite-probe"

	var res KamailioInviteProbeResult
	if err := r.kamailioPost(ctx, uri, "kamailio/providers/invite-probe", requestTimeoutKamailioInviteProbe, req, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// KamailioV1ProviderPSTNAllowed asks whether the IPv4 address is on the inbound PSTN allow list of Kamailio.
func (r *requestHandler) KamailioV1ProviderPSTNAllowed(ctx context.Context, ip string) (bool, error) {
	uri := "/v1/providers/pstn-allowed"

	type Data struct {
		IP string `json:"ip"`
	}

	var res struct {
		IP      string `json:"ip"`
		Allowed bool   `json:"allowed"`
	}
	if err := r.kamailioPost(ctx, uri, "kamailio/providers/pstn-allowed", requestTimeoutKamailioPSTNAllowed, Data{IP: ip}, &res); err != nil {
		return false, err
	}

	return res.Allowed, nil
}
