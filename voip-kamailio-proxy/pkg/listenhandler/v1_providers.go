package listenhandler

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/voip-kamailio-proxy/pkg/listenhandler/request"
	"monorepo/voip-kamailio-proxy/pkg/siphandler"

	"github.com/sirupsen/logrus"
)

// Time caps of one RPC. sock.Request carries no deadline, so a caller that gave
// up is not noticed; the cap bounds what its request can cost. The callers allow
// 10 s (health), 40 s (options-diagnose) and 40 s (invite-probe).
const (
	healthBudget    = 9 * time.Second
	diagnoseBudget  = 35 * time.Second
	inviteBudget    = 36 * time.Second
	diagnoseDefault = 3
	diagnoseMax     = 3
	diagTimeoutMin  = 1000
	diagTimeoutMax  = 5000
	busyDetail      = "busy"
)

// jsonResponse marshals body into a 200 answer.
func jsonResponse(body any) (*sock.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		logrus.Errorf("Could not marshal the response. err: %v", err)
		return simpleResponse(500), nil
	}

	return &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       data,
	}, nil
}

// errorResponse returns a 400 answer that names the rejected input.
func errorResponse(detail string) (*sock.Response, error) {
	// A struct of one string cannot fail to marshal.
	data, _ := json.Marshal(request.V1ResponseError{Detail: detail}) //nolint:errchkjson // see above

	return &sock.Response{
		StatusCode: 400,
		DataType:   "application/json",
		Data:       data,
	}, nil
}

// acquireDiagnostic takes one of the slots for the long running RPCs. It never waits.
func (h *listenHandler) acquireDiagnostic() bool {
	select {
	case h.diagnosticSlots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (h *listenHandler) releaseDiagnostic() {
	<-h.diagnosticSlots
}

// mapProberError converts an error of the prober into an answer. handled is false for an unexpected error.
func mapProberError(err error) (*sock.Response, bool) {
	var inputErr *siphandler.InputError
	switch {
	case errors.As(err, &inputErr):
		res, _ := errorResponse(inputErr.Detail)
		return res, true
	case errors.Is(err, siphandler.ErrNotConfigured), errors.Is(err, siphandler.ErrProbeUnavailable):
		return simpleResponse(503), true
	default:
		return nil, false
	}
}

// processV1ProvidersHealthPost handles POST /v1/providers/health.
// It sends a SIP OPTIONS through Kamailio and returns the health verdict.
func (h *listenHandler) processV1ProvidersHealthPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithField("func", "processV1ProvidersHealthPost")

	var req request.V1DataProvidersHealthPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Debugf("Could not unmarshal the data. err: %v", err)
		return errorResponse("invalid_request")
	}
	if req.Hostname == "" {
		log.Debugf("Empty hostname in health check request")
		return errorResponse("invalid_hostname")
	}

	ctx, cancel := context.WithTimeout(ctx, healthBudget)
	defer cancel()

	result := h.prober.Health(ctx, req.Hostname, h.sipTimeout)
	log.WithField("result", result).Debugf("SIP OPTIONS health check result. hostname: %s", req.Hostname)

	return jsonResponse(&request.V1ResponseProvidersHealthPost{
		Status:     string(result.Status),
		ResultCode: result.ResultCode,
	})
}

// processV1ProvidersOptionsDiagnosePost handles POST /v1/providers/options-diagnose.
func (h *listenHandler) processV1ProvidersOptionsDiagnosePost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithField("func", "processV1ProvidersOptionsDiagnosePost")

	var req request.V1DataProvidersOptionsDiagnosePost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Debugf("Could not unmarshal the data. err: %v", err)
		return errorResponse("invalid_request")
	}
	if req.Hostname == "" {
		return errorResponse("invalid_hostname")
	}

	count := diagnoseDefault
	if req.Count != nil {
		count = *req.Count
	}
	if count < 1 || count > diagnoseMax {
		return errorResponse("invalid_count")
	}
	timeoutMs := diagTimeoutMax
	if req.TimeoutMs != nil {
		timeoutMs = *req.TimeoutMs
	}
	if timeoutMs < diagTimeoutMin || timeoutMs > diagTimeoutMax {
		return errorResponse("invalid_timeout")
	}

	if !h.acquireDiagnostic() {
		return jsonResponse(&siphandler.OptionsDiagnosis{
			Outcome:  siphandler.OutcomeCheckFailed,
			Detail:   busyDetail,
			Hostname: req.Hostname,
			DNS:      siphandler.DNSResult{ResultCode: siphandler.CodeCheckFailed, IPs: []string{}},
			Attempts: []siphandler.OptionsAttempt{},
		})
	}
	defer h.releaseDiagnostic()

	ctx, cancel := context.WithTimeout(ctx, diagnoseBudget)
	defer cancel()

	res, err := h.prober.OptionsDiagnose(ctx, req.Hostname, count, time.Duration(timeoutMs)*time.Millisecond)
	if err != nil {
		if answer, ok := mapProberError(err); ok {
			return answer, nil
		}
		log.Errorf("Could not diagnose. err: %v", err)
		return simpleResponse(500), nil
	}

	return jsonResponse(res)
}

// processV1ProvidersInviteProbePost handles POST /v1/providers/invite-probe.
func (h *listenHandler) processV1ProvidersInviteProbePost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithField("func", "processV1ProvidersInviteProbePost")

	var req request.V1DataProvidersInviteProbePost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Debugf("Could not unmarshal the data. err: %v", err)
		return errorResponse("invalid_request")
	}
	timeoutMs := 0
	if req.TimeoutMs != nil {
		timeoutMs = *req.TimeoutMs
		if timeoutMs == 0 {
			return errorResponse("invalid_timeout")
		}
	}

	if !h.acquireDiagnostic() {
		return jsonResponse(&siphandler.InviteProbeResult{
			Outcome:     siphandler.OutcomeCheckFailed,
			Detail:      busyDetail,
			Provisional: []int{},
		})
	}
	defer h.releaseDiagnostic()

	ctx, cancel := context.WithTimeout(ctx, inviteBudget)
	defer cancel()

	res, err := h.prober.InviteProbe(ctx, siphandler.InviteProbeParams{
		Ruri:      req.Ruri,
		From:      req.From,
		To:        req.To,
		Headers:   req.Headers,
		SDP:       req.SDP,
		TimeoutMs: timeoutMs,
	})
	if err != nil {
		if answer, ok := mapProberError(err); ok {
			return answer, nil
		}
		log.Errorf("Could not run the invite probe. err: %v", err)
		return simpleResponse(500), nil
	}

	return jsonResponse(res)
}

// processV1ProvidersPSTNAllowedPost handles POST /v1/providers/pstn-allowed.
func (h *listenHandler) processV1ProvidersPSTNAllowedPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithField("func", "processV1ProvidersPSTNAllowedPost")

	var req request.V1DataProvidersPSTNAllowedPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Debugf("Could not unmarshal the data. err: %v", err)
		return errorResponse("invalid_request")
	}

	ctx, cancel := context.WithTimeout(ctx, healthBudget)
	defer cancel()

	allowed, err := h.prober.PSTNAllowed(ctx, req.IP)
	if err != nil {
		if answer, ok := mapProberError(err); ok {
			return answer, nil
		}
		log.Errorf("Could not look up the allow list. err: %v", err)
		return simpleResponse(500), nil
	}

	return jsonResponse(&request.V1ResponseProvidersPSTNAllowedPost{IP: req.IP, Allowed: allowed})
}
