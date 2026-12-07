package servicehandler

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	amagent "monorepo/bin-agent-manager/models/agent"
	amproviderhelper "monorepo/bin-ai-manager/models/providerhelper"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/circuitbreakerhandler"
	rmdiagnosis "monorepo/bin-route-manager/models/diagnosis"
	rmprovider "monorepo/bin-route-manager/models/provider"
)

// checkDiagnosisAccess applies the rules shared by every provider diagnosis handler:
// direct-access tokens are refused and only ProjectSuperAdmin may continue.
func (h *serviceHandler) checkDiagnosisAccess(ctx context.Context, a *auth.AuthIdentity) error {
	if a.IsDirect() {
		return serviceerrors.ErrDirectAccessNotSupported
	}
	if !h.hasPermission(ctx, a, uuid.Nil, amagent.PermissionProjectSuperAdmin) {
		return serviceerrors.ErrPermissionDenied
	}
	return nil
}

// diagnosisProviderGet reads the provider. Any failure is a 404, like the providercall path.
func (h *serviceHandler) diagnosisProviderGet(ctx context.Context, providerID uuid.UUID) (*rmprovider.Provider, error) {
	res, err := h.reqHandler.RouteV1ProviderGet(ctx, providerID)
	if err != nil || res == nil {
		return nil, fmt.Errorf("%w: provider not found", serviceerrors.ErrNotFound)
	}
	return res, nil
}

// ProviderDiagnosisCreate starts a diagnosis of the provider.
func (h *serviceHandler) ProviderDiagnosisCreate(
	ctx context.Context,
	a *auth.AuthIdentity,
	providerID uuid.UUID,
	scenarios []rmdiagnosis.Scenario,
	destination string,
	source string,
	inboundNumberID uuid.UUID,
	observeInbound bool,
) (*rmdiagnosis.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "ProviderDiagnosisCreate",
		"customer_id": a.CustomerID,
		"provider_id": providerID,
	})

	if err := h.checkDiagnosisAccess(ctx, a); err != nil {
		log.Info("The request is refused.")
		return nil, err
	}

	// an empty list is passed on: route-manager fills the default scenarios.
	for _, s := range scenarios {
		if !s.IsValid() {
			return nil, cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, "INVALID_SCENARIO", "The scenarios must be static, signal, inbound, history, invite_probe or real_call.")
		}
	}

	if _, err := h.diagnosisProviderGet(ctx, providerID); err != nil {
		log.Info("Could not find the provider.")
		return nil, err
	}

	tmp, err := h.reqHandler.RouteV1ProviderDiagnosisCreate(ctx, providerID, a.CustomerID, scenarios, destination, source, inboundNumberID, observeInbound)
	if err != nil {
		log.Infof("Could not start the diagnosis. err: %v", err)
		return nil, err
	}

	return tmp.ConvertWebhookMessage(), nil
}

// ProviderDiagnosisGet returns one diagnosis report of the provider.
func (h *serviceHandler) ProviderDiagnosisGet(ctx context.Context, a *auth.AuthIdentity, providerID uuid.UUID, diagnosisID uuid.UUID) (*rmdiagnosis.WebhookMessage, error) {
	if err := h.checkDiagnosisAccess(ctx, a); err != nil {
		return nil, err
	}
	if _, err := h.diagnosisProviderGet(ctx, providerID); err != nil {
		return nil, err
	}

	tmp, err := h.reqHandler.RouteV1ProviderDiagnosisGet(ctx, providerID, diagnosisID)
	if err != nil {
		return nil, err
	}
	if tmp.ProviderID != providerID {
		return nil, fmt.Errorf("%w: diagnosis not found", serviceerrors.ErrNotFound)
	}

	return tmp.ConvertWebhookMessage(), nil
}

// ProviderDiagnosisGetLatest returns the latest diagnosis report of the provider.
func (h *serviceHandler) ProviderDiagnosisGetLatest(ctx context.Context, a *auth.AuthIdentity, providerID uuid.UUID) (*rmdiagnosis.WebhookMessage, error) {
	if err := h.checkDiagnosisAccess(ctx, a); err != nil {
		return nil, err
	}
	if _, err := h.diagnosisProviderGet(ctx, providerID); err != nil {
		return nil, err
	}

	tmp, err := h.reqHandler.RouteV1ProviderDiagnosisGetLatest(ctx, providerID)
	if err != nil {
		return nil, err
	}
	if tmp.ProviderID != providerID {
		return nil, fmt.Errorf("%w: diagnosis not found", serviceerrors.ErrNotFound)
	}

	return tmp.ConvertWebhookMessage(), nil
}

// ProviderDiagnosisInterpret asks the LLM helper to explain a report.
//
// Only the reduced view goes out: the report steps are cut to the allowlist, the tech prefix and postfix are
// sent as shapes and the tech header values never leave this function. The current value of every
// suggestion is read from the real provider, not taken from the model.
func (h *serviceHandler) ProviderDiagnosisInterpret(ctx context.Context, a *auth.AuthIdentity, providerID uuid.UUID, diagnosisID uuid.UUID) (*amproviderhelper.InterpretResponse, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "ProviderDiagnosisInterpret",
		"customer_id":  a.CustomerID,
		"provider_id":  providerID,
		"diagnosis_id": diagnosisID,
	})

	if err := h.checkDiagnosisAccess(ctx, a); err != nil {
		return nil, err
	}

	provider, err := h.diagnosisProviderGet(ctx, providerID)
	if err != nil {
		return nil, err
	}

	diag, err := h.reqHandler.RouteV1ProviderDiagnosisGet(ctx, providerID, diagnosisID)
	if err != nil {
		return nil, err
	}
	if diag.ProviderID != providerID {
		return nil, fmt.Errorf("%w: diagnosis not found", serviceerrors.ErrNotFound)
	}

	if diag.Status == rmdiagnosis.StatusRunning {
		return nil, cerrors.FailedPrecondition(commonoutline.ServiceNameAPIManager, "DIAGNOSIS_RUNNING", "The diagnosis is still running. Interpret the report when it has finished.")
	}

	req := &amproviderhelper.InterpretRequest{
		Provider: providerHelperSettings(provider),
		Steps:    providerHelperSteps(diag),
	}

	res, err := h.reqHandler.AIV1ProviderHelperInterpret(ctx, a.CustomerID, req)
	if err != nil {
		var ve *cerrors.VoipbinError
		if errors.As(err, &ve) && ve.Reason == amproviderhelper.ReasonNotConfigured {
			log.Info("The provider helper is not available.")
			return &amproviderhelper.InterpretResponse{Available: false, Message: "", Suggestions: []amproviderhelper.Suggestion{}}, nil
		}
		return nil, mapProviderHelperRPCError(log, err)
	}
	if res == nil {
		return nil, cerrors.Unavailable(commonoutline.ServiceNameAPIManager, amproviderhelper.ReasonUnavailable, "The provider helper did not answer.")
	}

	out := &amproviderhelper.InterpretResponse{
		Available:   res.Available,
		Message:     res.Message,
		Suggestions: make([]amproviderhelper.Suggestion, 0, len(res.Suggestions)),
	}
	for _, s := range res.Suggestions {
		s.CurrentValue = providerHelperCurrentValue(provider, s.Field)
		out.Suggestions = append(out.Suggestions, s)
	}

	return out, nil
}

// ProviderHelperStatus reports whether the provider diagnosis helper can be used.
// A failure to find out is reported as not available, never as an error.
func (h *serviceHandler) ProviderHelperStatus(ctx context.Context, a *auth.AuthIdentity) (*amproviderhelper.StatusResponse, error) {
	if err := h.checkDiagnosisAccess(ctx, a); err != nil {
		return nil, err
	}

	res, err := h.reqHandler.AIV1ProviderHelperStatus(ctx)
	if err != nil || res == nil {
		return &amproviderhelper.StatusResponse{Available: false}, nil //nolint:nilerr // a failed check is reported as not available, see the comment above
	}

	return &amproviderhelper.StatusResponse{Available: res.Available}, nil
}

// mapProviderHelperRPCError turns a failed helper RPC into what the client sees.
// A typed error of ai-manager (busy, daily limit, ...) is passed on with its reason; a deadline and an open
// circuit get a 503. This function does not log the error text, because a model error can echo the input.
func mapProviderHelperRPCError(log *logrus.Entry, err error) error {
	var ve *cerrors.VoipbinError
	if errors.As(err, &ve) {
		log.WithField("reason", ve.Reason).Info("The provider helper did not succeed.")
		return err
	}

	switch {
	case errors.Is(err, context.DeadlineExceeded):
		log.Info("The provider helper timed out.")
		return cerrors.Unavailable(commonoutline.ServiceNameAPIManager, amproviderhelper.ReasonTimeout, "The provider helper took too long. Please try again.").Wrap(err)

	case errors.Is(err, circuitbreakerhandler.ErrCircuitOpen):
		log.Info("The provider helper circuit is open.")
		return cerrors.Unavailable(commonoutline.ServiceNameAPIManager, "SERVICE_UNAVAILABLE", "An upstream service is temporarily unavailable.").Wrap(err)
	}

	log.Info("The provider helper failed.")
	return err
}

// providerHelperSettings builds the provider view for the helper. Header values are never included.
func providerHelperSettings(p *rmprovider.Provider) amproviderhelper.Settings {
	names := make([]string, 0, len(p.TechHeaders))
	for k := range p.TechHeaders {
		names = append(names, k)
	}
	sort.Strings(names)

	return amproviderhelper.Settings{
		Hostname:         p.Hostname,
		TechPrefixShape:  shapeOf(p.TechPrefix),
		TechPostfixShape: shapeOf(p.TechPostfix),
		Codecs:           p.Codecs,
		TechHeaderNames:  names,
	}
}

// providerHelperSteps moves the allowlisted steps of the report into the helper request.
func providerHelperSteps(d *rmdiagnosis.Diagnosis) []amproviderhelper.Step {
	hs := d.HelperSteps()
	res := make([]amproviderhelper.Step, 0, len(hs))
	for _, s := range hs {
		res = append(res, amproviderhelper.Step{
			ID:       s.ID,
			Scenario: string(s.Scenario),
			Status:   string(s.Status),
			Summary:  s.Summary,
			HintCode: s.HintCode,
			Evidence: s.Evidence,
		})
	}
	return res
}

// providerHelperCurrentValue returns the real value of a provider field for a suggestion.
// tech_headers returns the header names joined by commas, never the values.
func providerHelperCurrentValue(p *rmprovider.Provider, field string) string {
	switch field {
	case amproviderhelper.FieldHostname:
		return p.Hostname
	case amproviderhelper.FieldTechPrefix:
		return p.TechPrefix
	case amproviderhelper.FieldTechPostfix:
		return p.TechPostfix
	case amproviderhelper.FieldCodecs:
		return p.Codecs
	case amproviderhelper.FieldTechHeaders:
		return strings.Join(providerHelperSettings(p).TechHeaderNames, ",")
	}
	return ""
}

// shapeOf keeps the form of a string and drops its content: a digit becomes 9, a letter becomes a,
// every other character stays. The length is kept.
func shapeOf(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsDigit(r):
			b.WriteRune('9')
		case unicode.IsLetter(r):
			b.WriteRune('a')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
