package diagnosishandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/gofrs/uuid"
	"github.com/ttacon/libphonenumber"

	cmcall "monorepo/bin-call-manager/models/call"
	cmchannel "monorepo/bin-call-manager/models/channel"
	cmdialroutestat "monorepo/bin-call-manager/models/dialroutestat"
	cmdialspec "monorepo/bin-call-manager/models/dialspec"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-route-manager/models/diagnosis"
	"monorepo/bin-route-manager/models/route"
)

// probeErrorStatus returns the status of a refusal of the probe API, or 0 when err is another error.
func probeErrorStatus(err error) (int, string) {
	var pe *requesthandler.KamailioProbeError
	if stderrors.As(err, &pe) {
		return pe.StatusCode, pe.Detail
	}
	return 0, ""
}

// ---- static ----

func (r *run) stepsStatic(ctx context.Context) {
	r.do(ctx, diagnosis.StepStaticFields, diagnosis.ScenarioStatic, func() stepResult {
		return ruleStaticFields(r.p.Hostname, r.p.Codecs)
	})

	r.do(ctx, diagnosis.StepStaticTech, diagnosis.ScenarioStatic, func() stepResult {
		return ruleStaticTech(r.p)
	})
	r.do(ctx, diagnosis.StepStaticHealth, diagnosis.ScenarioStatic, func() stepResult {
		return ruleStaticHealth(r.p, r.h.now(), r.h.healthStaleAfter())
	})

	if r.d.Destination == "" {
		return
	}
	r.do(ctx, diagnosis.StepStaticPreview, diagnosis.ScenarioStatic, func() stepResult {
		spec, err := r.h.reqHandler.CallV1DialPreview(ctx, r.p.ID, r.d.Destination)
		if err != nil || spec == nil {
			r.log().Errorf("Could not get the dial preview. err: %v", err)
			return skippedBy(hintCheckUnavailable, "")
		}

		return ruleStaticPreview(spec, r.routeOrder(ctx))
	})
}

// routeOrder reads where the provider stands in the route list of the requester for the country of the destination.
func (r *run) routeOrder(ctx context.Context) routeOrder {
	n, err := libphonenumber.Parse(r.d.Destination, "")
	if err != nil || n.CountryCode == nil {
		return routeOrder{}
	}

	routes, err := r.h.routeHandler.DialrouteList(ctx, r.d.CustomerID, fmt.Sprintf("+%d", *n.CountryCode), nil)
	if err != nil {
		r.log().Errorf("Could not get the route list. err: %v", err)
		return routeOrder{}
	}

	res := routeOrder{Known: true, Total: len(routes)}
	for i, rt := range routes {
		if rt.ProviderID == r.p.ID {
			res.Position = i + 1
			break
		}
	}

	return res
}

// ---- signal ----

// ruleSignal turns the answer of the options diagnosis into the two steps.
func ruleSignal(res *requesthandler.KamailioOptionsDiagnoseResult, err error, signalingAddress string) (dns stepResult, options stepResult) {
	if err != nil || res == nil {
		hint := hintCheckUnavailable
		if status, _ := probeErrorStatus(err); status == 503 {
			hint = hintProbeUnavailable
		}
		both := skippedBy(hint, "")
		return both, skippedBy(hint, "")
	}

	if res.Outcome != "completed" {
		return skippedForCheckFailed(res.Detail), skippedForCheckFailed(res.Detail)
	}

	dns = ruleDNS(res.DNS)
	switch res.DNS.ResultCode {
	case "ok":
		options = withSIPCallIDs(ruleOptions(res.Attempts, signalingAddress), optionsProbeIDs(res.Attempts))
	case "dns-failure":
		options = skippedBy(hintDNSFailure, "")
	default:
		options = skippedForCheckFailed(res.DNS.Detail)
	}

	return dns, options
}

func (r *run) stepsSignal(ctx context.Context) {
	idxDNS := r.begin(ctx, diagnosis.StepSignalDNS, diagnosis.ScenarioSignal, nil)
	idxOpt := r.begin(ctx, diagnosis.StepSignalOptions, diagnosis.ScenarioSignal, nil)

	res, err := r.h.reqHandler.KamailioV1ProviderOptionsDiagnose(ctx, r.p.Hostname, 3, 5000)
	if err != nil {
		r.log().Errorf("Could not run the options diagnosis. err: %v", err)
	}

	dns, options := ruleSignal(res, err, r.h.signalingAddress)
	r.end(ctx, idxDNS, dns)
	r.end(ctx, idxOpt, options)
}

// ---- inbound ----

func (r *run) stepsInbound(ctx context.Context) {
	r.do(ctx, diagnosis.StepInboundAllowlist, diagnosis.ScenarioInbound, func() stepResult {
		return r.allowlist(ctx)
	})

	if r.number != nil {
		r.do(ctx, diagnosis.StepInboundNumber, diagnosis.ScenarioInbound, func() stepResult {
			return ruleInboundNumber(r.number.CallFlowID != uuid.Nil)
		})
	}
}

// allowlist looks the hostname up and asks the allow list about every IPv4 address, one after the other.
func (r *run) allowlist(ctx context.Context) stepResult {
	ips, err := r.h.resolver.LookupIP(ctx, "ip4", r.p.Hostname)

	seen := map[string]bool{}
	list := []string{}
	for _, ip := range ips {
		if ip.To4() == nil || seen[ip.String()] {
			continue
		}
		seen[ip.String()] = true
		list = append(list, ip.String())
	}

	if len(list) == 0 {
		if ctx.Err() != nil {
			return skippedBy(hintCheckUnavailable, "")
		}
		// The name has no A record: it may still have AAAA records. Only an answer that says "not found" is read this way;
		// a timeout or a server failure of the first lookup stays a dns failure, so a transient problem is not shown as a
		// permanent IPv6 only configuration.
		if err == nil || isDNSNotFound(err) {
			if v6 := r.lookupIPv6(ctx); len(v6) > 0 {
				return ruleAllowlistIPv6Only(v6)
			}
			if ctx.Err() != nil {
				return skippedBy(hintCheckUnavailable, "")
			}
		}
		return ruleAllowlistDNSFailure()
	}
	sort.Strings(list)

	in := allowlistInput{IPs: list}
	if len(list) > maxIPsChecked {
		in.IPs = list[:maxIPsChecked]
		in.Omitted = len(list) - maxIPsChecked
	}

	for _, ip := range in.IPs {
		allowed, errAllowed := r.h.reqHandler.KamailioV1ProviderPSTNAllowed(ctx, ip)
		if errAllowed != nil {
			r.log().Errorf("Could not read the allow list. err: %v", errAllowed)
			if status, _ := probeErrorStatus(errAllowed); status == 503 {
				return skippedBy(hintAllowListUnreadable, "")
			}
			return skippedBy(hintCheckUnavailable, "")
		}
		if !allowed {
			in.NotAllowed = append(in.NotAllowed, ip)
		}
	}

	return ruleAllowlist(in)
}

// isDNSNotFound reports whether err is a DNS answer that says the name has no address of the asked family.
func isDNSNotFound(err error) bool {
	var dnsErr *net.DNSError
	return stderrors.As(err, &dnsErr) && dnsErr.IsNotFound
}

// lookupIPv6 returns the IPv6 addresses of the hostname of the provider. It is empty when there is none or the lookup failed.
func (r *run) lookupIPv6(ctx context.Context) []string {
	ips, err := r.h.resolver.LookupIP(ctx, "ip6", r.p.Hostname)
	if err != nil {
		return nil
	}

	seen := map[string]bool{}
	res := []string{}
	for _, ip := range ips {
		if ip == nil || ip.To4() != nil || seen[ip.String()] {
			continue
		}
		seen[ip.String()] = true
		res = append(res, ip.String())
	}

	return res
}

// stepObserve waits for an inbound call to the number, which the operator places by hand.
func (r *run) stepObserve(ctx context.Context) {
	h := r.h

	start := h.now()
	until := start.Add(h.t.observeWindow)
	idx := r.begin(ctx, diagnosis.StepInboundObserve, diagnosis.ScenarioInbound, map[string]any{
		diagnosis.EvObserveUntil: until.UTC().Format(time.RFC3339),
	})

	filters := map[cmcall.Field]any{
		cmcall.FieldCustomerID: r.number.CustomerID,
		cmcall.FieldDirection:  cmcall.DirectionIncoming,
	}

	in := observeInput{}
	okPolls := 0
	for {
		calls, err := h.reqHandler.CallV1CallList(ctx, "", 20, filters)
		if err == nil {
			okPolls++
			if c := findInbound(calls, r.number.Number, start); c != nil {
				in.Arrived = true
				in.CallID = c.ID.String()
				in.FlowStarted = c.ActiveflowID != uuid.Nil
				in.SourceIP = r.sourceIP(ctx, c.ChannelID)
				break
			}
		} else {
			if ctx.Err() != nil {
				return // stopping: the report is settled by the cleanup
			}
			r.log().Errorf("Could not list the calls. err: %v", err)
		}

		remaining := until.Sub(h.now())
		if remaining <= 0 {
			break
		}
		wait := h.t.observePoll
		if remaining < wait {
			wait = remaining
		}
		if !sleep(ctx, wait) {
			return
		}
	}

	in.AllPollsFailed = okPolls == 0
	r.end(ctx, idx, ruleObserve(in))
}

// findInbound returns the newest call to the number that was created at or after start.
func findInbound(calls []cmcall.Call, number string, start time.Time) *cmcall.Call {
	var res *cmcall.Call
	for i := range calls {
		c := &calls[i]
		if c.Destination.Target != number || c.TMCreate == nil || c.TMCreate.Before(start) {
			continue
		}
		if res == nil || c.TMCreate.After(*res.TMCreate) {
			res = c
		}
	}
	return res
}

// sourceIP reads the SIP source address of the inbound leg. It is empty when unknown.
func (r *run) sourceIP(ctx context.Context, channelID string) string {
	if channelID == "" {
		return ""
	}
	ch, err := r.h.reqHandler.CallV1ChannelGet(ctx, channelID)
	if err != nil || ch == nil {
		return ""
	}

	ip := ch.SIPData[cmchannel.SIPDataKeySourceIP]
	if net.ParseIP(ip) == nil {
		return ""
	}
	return ip
}

// ---- invite probe ----

func (r *run) stepsInviteProbe(ctx context.Context) {
	idx := r.begin(ctx, diagnosis.StepInviteProbeResult, diagnosis.ScenarioInviteProbe, nil)
	r.end(ctx, idx, r.probe(ctx))
}

func (r *run) probe(ctx context.Context) stepResult {
	key := counterKey(diagnosis.ScenarioInviteProbe, r.p.ID)

	spec, err := r.h.reqHandler.CallV1DialPreview(ctx, r.p.ID, r.d.Destination)
	if err != nil || spec == nil {
		r.log().Errorf("Could not get the dial preview for the probe. err: %v", err)
		r.refund(ctx, key) // nothing was sent
		return skippedBy(hintCheckUnavailable, "")
	}

	// the codec header is internal: Kamailio removes it before the carrier, so the probe never sends it
	lines, omitted, ok := checkProbeInput(spec.RequestURI, withoutHeader(spec.Headers, spec.CodecHeader))
	if !ok {
		r.refund(ctx, key)
		return skippedBy(hintProbeInputRefused, "")
	}

	out, err := r.h.reqHandler.KamailioV1ProviderInviteProbe(ctx, &requesthandler.KamailioInviteProbeRequest{
		RURI:      spec.RequestURI,
		Headers:   lines,
		SDP:       buildProbeSDP(r.p.Codecs),
		TimeoutMS: 15000,
	})
	if err != nil || out == nil {
		r.log().Errorf("Could not run the invite probe. err: %v", err)
		switch status, detail := probeErrorStatus(err); status {
		case 400:
			r.refund(ctx, key)
			return skippedBy(hintProbeInputRefused, detail)
		case 503:
			r.refund(ctx, key)
			return skippedBy(hintProbeUnavailable, detail)
		}
		return skippedBy(hintCheckUnavailable, "") // it may have been sent: the counter stays
	}

	if probeRefund(out) {
		r.refund(ctx, key)
	}

	return ruleInviteProbe(out, omitted)
}

// refund gives a counter back on a fresh context, so it also works while the service stops.
func (r *run) refund(ctx context.Context, key string) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.h.t.cleanup)
	defer cancel()

	if err := r.h.cache.CounterRefund(rctx, key); err != nil {
		r.log().Errorf("Could not give the counter back. err: %v", err)
	}
}

// withoutHeader returns the headers without the one with the name of drop.
func withoutHeader(headers []cmdialspec.Header, drop *cmdialspec.Header) []cmdialspec.Header {
	if drop == nil {
		return headers
	}

	res := make([]cmdialspec.Header, 0, len(headers))
	for _, h := range headers {
		if strings.EqualFold(h.Name, drop.Name) {
			continue
		}
		res = append(res, h)
	}
	return res
}

// ---- history ----

// stepsHistory counts the calls that ended on the provider in the last day. It reads the routes of the provider from the
// own database and asks call-manager for the numbers. It sends no call and costs nothing.
func (r *run) stepsHistory(ctx context.Context) {
	r.do(ctx, diagnosis.StepHistoryCalls, diagnosis.ScenarioHistory, func() stepResult {
		routes, err := r.h.db.RouteList(ctx, "", historyMaxRoutes+1, map[route.Field]any{route.FieldProviderID: r.p.ID})
		if err != nil {
			r.log().Errorf("Could not list the routes of the provider. err: %v", err)
			return skippedBy(hintCheckUnavailable, "")
		}
		if len(routes) > historyMaxRoutes {
			// a cut list would count too few calls
			return skippedBy(hintCheckUnavailable, "too_many_routes")
		}
		if len(routes) == 0 {
			return ruleHistory(&cmdialroutestat.Stats{HangupReasons: map[string]int{}}, 0)
		}

		ids := make([]uuid.UUID, 0, len(routes))
		for _, rt := range routes {
			ids = append(ids, rt.ID)
		}

		qctx, cancel := context.WithTimeout(ctx, historyQueryTimeout)
		defer cancel()

		end := r.h.now()
		st, err := r.h.reqHandler.CallV1CallDialrouteStats(qctx, ids, end.Add(-historyWindow), end)
		if err != nil {
			r.log().Errorf("Could not get the call counts. err: %v", err)
			var ve *cerrors.VoipbinError
			if stderrors.As(err, &ve) && ve.Status == cerrors.StatusResourceExhausted {
				return skipped(hintProbeBusy, "The call history query is busy, so the check was not run. Try again later.", map[string]any{})
			}
			return skippedBy(hintCheckUnavailable, "")
		}

		return ruleHistory(st, len(routes))
	})
}
