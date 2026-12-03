package request

// V1DataProvidersHealthPost is the request body for POST /v1/providers/health.
type V1DataProvidersHealthPost struct {
	Hostname string `json:"hostname"`
}

// V1ResponseProvidersHealthPost is the response body for POST /v1/providers/health.
type V1ResponseProvidersHealthPost struct {
	Status     string `json:"status"`      // "healthy" | "unhealthy" | "unknown"
	ResultCode string `json:"result_code"` // SIP response code e.g. "200", or "no-response" | "dns-failure" | "check-failed"
}

// V1DataProvidersOptionsDiagnosePost is the request body for POST /v1/providers/options-diagnose.
type V1DataProvidersOptionsDiagnosePost struct {
	Hostname  string `json:"hostname"`
	Count     *int   `json:"count,omitempty"`      // 1..3, default 3
	TimeoutMs *int   `json:"timeout_ms,omitempty"` // 1000..5000, default 5000
}

// V1DataProvidersInviteProbePost is the request body for POST /v1/providers/invite-probe.
type V1DataProvidersInviteProbePost struct {
	Ruri      string   `json:"ruri"`
	From      string   `json:"from,omitempty"`
	To        string   `json:"to,omitempty"`
	Headers   []string `json:"headers,omitempty"` // "Name: value", at most 8
	SDP       string   `json:"sdp,omitempty"`
	TimeoutMs *int     `json:"timeout_ms,omitempty"` // 1000..15000, default 15000
}

// V1DataProvidersPSTNAllowedPost is the request body for POST /v1/providers/pstn-allowed.
type V1DataProvidersPSTNAllowedPost struct {
	IP string `json:"ip"`
}

// V1ResponseProvidersPSTNAllowedPost is the response body for POST /v1/providers/pstn-allowed.
type V1ResponseProvidersPSTNAllowedPost struct {
	IP      string `json:"ip"`
	Allowed bool   `json:"allowed"` // necessary, not sufficient: the Request domain must also be pstn.<domain>
}

// V1ResponseError is the body of a 400 answer.
type V1ResponseError struct {
	Detail string `json:"detail"`
}
