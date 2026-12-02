package diagnosishandler

import (
	"context"
	stderrors "errors"
	"regexp"
	"strings"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	nmnumber "monorepo/bin-number-manager/models/number"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"github.com/ttacon/libphonenumber"

	"monorepo/bin-route-manager/models/diagnosis"
	"monorepo/bin-route-manager/pkg/cachehandler"
	"monorepo/bin-route-manager/pkg/dbhandler"
)

const svc = commonoutline.ServiceNameRouteManager

// refusal reasons (metric labels and error reasons)
const (
	reasonRunning         = "diagnosis_running"
	reasonRateInvite      = "rate_limit_invite_probe"
	reasonRateRealCall    = "rate_limit_real_call"
	reasonInvalidInput    = "invalid_input"
	reasonProviderMissing = "provider_not_found"
	reasonUnavailable     = "unavailable"
)

// smallPremiumPrefixes are the premium rate prefixes that are refused as a destination.
var smallPremiumPrefixes = []string{"+1900", "+1976", "+44909", "+44908", "+4990"}

const minNationalDigits = 6

var regE164 = regexp.MustCompile(`^\+[1-9][0-9]{4,14}$`)

func lockKey(providerID uuid.UUID) string {
	return "route:diagnosis:lock:" + providerID.String()
}

func counterKey(scenario diagnosis.Scenario, providerID uuid.UUID) string {
	return "route:diagnosis:cnt:" + string(scenario) + ":" + providerID.String()
}

// refuse counts the refusal and returns the error.
func refuse(reason string, err error) error {
	promDiagnosisRefusedTotal.WithLabelValues(reason).Inc()
	return err
}

func invalid(reason, message string) error {
	return refuse(reasonInvalidInput, cerrors.InvalidArgument(svc, reason, message))
}

// normalizeScenarios returns the scenarios without duplicates. Empty means the default ones.
func normalizeScenarios(in []diagnosis.Scenario) ([]diagnosis.Scenario, error) {
	if len(in) == 0 {
		return append([]diagnosis.Scenario{}, diagnosis.DefaultScenarios...), nil
	}

	res := make([]diagnosis.Scenario, 0, len(in))
	seen := map[diagnosis.Scenario]bool{}
	for _, s := range in {
		if !s.IsValid() {
			return nil, invalid("INVALID_SCENARIO", "The scenario is not known.")
		}
		if seen[s] {
			continue
		}
		seen[s] = true
		res = append(res, s)
	}

	return res, nil
}

func hasScenario(list []diagnosis.Scenario, s diagnosis.Scenario) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// checkE164 returns true when the number is in the E.164 form with a country code that parses.
func checkE164(number string) (nationalDigits int, ok bool) {
	if !regE164.MatchString(number) {
		return 0, false
	}

	n, err := libphonenumber.Parse(number, "")
	if err != nil {
		return 0, false
	}

	return len(libphonenumber.GetNationalSignificantNumber(n)), true
}

// validateDestination checks a destination that can cost money (invite probe, real call): no short or
// emergency codes, no small premium rate prefix.
func validateDestination(destination string) error {
	national, ok := checkE164(destination)
	if !ok {
		return invalid("INVALID_DESTINATION", "The destination must be a number in the E.164 format.")
	}
	if national < minNationalDigits {
		return invalid("INVALID_DESTINATION", "The destination number is too short.")
	}
	for _, p := range smallPremiumPrefixes {
		if strings.HasPrefix(destination, p) {
			return invalid("INVALID_DESTINATION", "The destination is a premium rate number, which is not allowed.")
		}
	}

	return nil
}

// validateRequest checks the input of Start and returns the normalized scenarios.
func validateRequest(
	scenarios []diagnosis.Scenario,
	destination string,
	source string,
	inboundNumberID uuid.UUID,
	observe bool,
) ([]diagnosis.Scenario, error) {
	list, err := normalizeScenarios(scenarios)
	if err != nil {
		return nil, err
	}

	costly := hasScenario(list, diagnosis.ScenarioInviteProbe) || hasScenario(list, diagnosis.ScenarioRealCall)
	switch {
	case costly:
		if destination == "" {
			return nil, invalid("DESTINATION_REQUIRED", "The destination is required for this scenario.")
		}
		if errDest := validateDestination(destination); errDest != nil {
			return nil, errDest
		}
	case destination != "":
		if _, ok := checkE164(destination); !ok {
			return nil, invalid("INVALID_DESTINATION", "The destination must be a number in the E.164 format.")
		}
	}

	if hasScenario(list, diagnosis.ScenarioRealCall) {
		if source == "" {
			return nil, invalid("SOURCE_REQUIRED", "The source is required for the real call scenario.")
		}
		if _, ok := checkE164(source); !ok {
			return nil, invalid("INVALID_SOURCE", "The source must be a number in the E.164 format.")
		}
	}

	if observe {
		if !hasScenario(list, diagnosis.ScenarioInbound) {
			return nil, invalid("OBSERVE_NEEDS_INBOUND", "The observation belongs to the inbound scenario.")
		}
		if inboundNumberID == uuid.Nil {
			return nil, invalid("INBOUND_NUMBER_REQUIRED", "The inbound number is required to observe an inbound call.")
		}
	}

	return list, nil
}

// getNumber reads the inbound number and checks that the requester owns it. Nothing about the number of another
// customer is revealed: a foreign number is the same refusal as one that does not exist.
func (h *diagnosisHandler) getNumber(ctx context.Context, customerID, numberID uuid.UUID) (*nmnumber.Number, error) {
	n, err := h.reqHandler.NumberV1NumberGet(ctx, numberID)
	if err != nil {
		var ve *cerrors.VoipbinError
		if stderrors.As(err, &ve) && ve.Status == cerrors.StatusNotFound {
			return nil, invalid("INBOUND_NUMBER_NOT_FOUND", "The inbound number was not found.")
		}
		return nil, refuse(reasonUnavailable, cerrors.Unavailable(svc, "NUMBER_LOOKUP_FAILED", "The inbound number could not be read.").Wrap(err))
	}
	if n == nil || n.CustomerID != customerID {
		return nil, invalid("INBOUND_NUMBER_NOT_FOUND", "The inbound number was not found.")
	}

	return n, nil
}

// Start implements DiagnosisHandler.
func (h *diagnosisHandler) Start(
	ctx context.Context,
	customerID uuid.UUID,
	providerID uuid.UUID,
	scenarios []diagnosis.Scenario,
	destination string,
	source string,
	inboundNumberID uuid.UUID,
	observe bool,
) (*diagnosis.Diagnosis, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Start",
		"customer_id": customerID,
		"provider_id": providerID,
	})

	// 1. validate the input. Nothing is taken yet.
	list, err := validateRequest(scenarios, destination, source, inboundNumberID, observe)
	if err != nil {
		return nil, err
	}

	p, err := h.db.ProviderGet(ctx, providerID)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, refuse(reasonProviderMissing, cerrors.NotFound(svc, "PROVIDER_NOT_FOUND", "The provider was not found.").Wrap(err))
		}
		return nil, refuse(reasonUnavailable, cerrors.Unavailable(svc, "PROVIDER_LOOKUP_FAILED", "The provider could not be read.").Wrap(err))
	}

	var number *nmnumber.Number
	if inboundNumberID != uuid.Nil && hasScenario(list, diagnosis.ScenarioInbound) {
		number, err = h.getNumber(ctx, customerID, inboundNumberID)
		if err != nil {
			return nil, err
		}
	}

	// 2. the lock. One diagnosis per provider.
	lock := lockKey(providerID)
	token, ok, err := h.cache.LockAcquire(ctx, lock, h.t.lockTTL)
	if err != nil {
		log.Errorf("Could not take the lock. err: %v", err)
		return nil, refuse(reasonUnavailable, cerrors.Unavailable(svc, "LIMIT_STORE_UNAVAILABLE", "The diagnosis cannot start now.").Wrap(err))
	}
	if !ok {
		return nil, refuse(reasonRunning, cerrors.AlreadyExists(svc, reasonRunning, "A diagnosis of this provider is already running."))
	}

	// 3. the counters. Whatever is taken is given back on any refusal.
	taken := []string{}
	rollback := func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.t.cleanup)
		defer cancel()
		for _, k := range taken {
			if errRefund := h.cache.CounterRefund(rctx, k); errRefund != nil {
				log.Errorf("Could not give the counter back. err: %v", errRefund)
			}
		}
		if errRelease := h.cache.LockRelease(rctx, lock, token); errRelease != nil {
			log.Errorf("Could not release the lock. err: %v", errRelease)
		}
	}

	for _, sc := range []struct {
		scenario diagnosis.Scenario
		reason   string
	}{
		{diagnosis.ScenarioInviteProbe, reasonRateInvite},
		{diagnosis.ScenarioRealCall, reasonRateRealCall},
	} {
		if !hasScenario(list, sc.scenario) {
			continue
		}

		key := counterKey(sc.scenario, providerID)
		_, okTake, errTake := h.cache.CounterTake(ctx, key, limitPerHour, limitWindow)
		if errTake != nil {
			log.Errorf("Could not take the counter. err: %v", errTake)
			rollback()
			return nil, refuse(reasonUnavailable, cerrors.Unavailable(svc, "LIMIT_STORE_UNAVAILABLE", "The diagnosis cannot start now.").Wrap(errTake))
		}
		if !okTake {
			rollback()
			return nil, refuse(sc.reason, cerrors.ResourceExhausted(svc, sc.reason, "The hourly limit of this scenario for the provider is reached."))
		}
		taken = append(taken, key)
	}

	// 4. the running report and the latest pointer
	now := h.now()
	d := &diagnosis.Diagnosis{
		ID:              uuid.Must(uuid.NewV4()),
		ProviderID:      providerID,
		CustomerID:      customerID,
		Status:          diagnosis.StatusRunning,
		Scenarios:       list,
		Destination:     destination,
		Source:          source,
		InboundNumberID: inboundNumberID,
		ObserveInbound:  observe,
		Steps:           []diagnosis.Step{},
		TMCreate:        &now,
		TMUpdate:        &now,
	}
	if errSet := h.cache.DiagnosisSet(ctx, d); errSet != nil {
		log.Errorf("Could not store the report. err: %v", errSet)
		rollback()
		return nil, refuse(reasonUnavailable, cerrors.Unavailable(svc, "REPORT_STORE_UNAVAILABLE", "The diagnosis cannot start now.").Wrap(errSet))
	}
	if errLatest := h.cache.DiagnosisLatestSet(ctx, providerID, d.ID); errLatest != nil {
		log.Errorf("Could not store the latest pointer. err: %v", errLatest)
		rollback()
		return nil, refuse(reasonUnavailable, cerrors.Unavailable(svc, "REPORT_STORE_UNAVAILABLE", "The diagnosis cannot start now.").Wrap(errLatest))
	}

	res := *d // the answer is a copy: the runner owns d from here

	// 5. the runner
	r := &run{h: h, d: d, p: p, number: number, lockKey: lock, lockToken: token}
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		r.execute(h.baseCtx) //nolint:contextcheck // the runner outlives the request: it derives from the service context on purpose
	}()

	return &res, nil
}

// Wait implements DiagnosisHandler.
func (h *diagnosisHandler) Wait(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Get implements DiagnosisHandler.
func (h *diagnosisHandler) Get(ctx context.Context, providerID uuid.UUID, diagnosisID uuid.UUID) (*diagnosis.Diagnosis, error) {
	d, err := h.cache.DiagnosisGet(ctx, diagnosisID)
	if err != nil {
		if stderrors.Is(err, cachehandler.ErrNotFound) {
			return nil, cerrors.NotFound(svc, "DIAGNOSIS_NOT_FOUND", "The diagnosis was not found.")
		}
		return nil, cerrors.Unavailable(svc, "REPORT_STORE_UNAVAILABLE", "The diagnosis cannot be read now.").Wrap(err)
	}
	if d.ProviderID != providerID {
		return nil, cerrors.NotFound(svc, "DIAGNOSIS_NOT_FOUND", "The diagnosis was not found.")
	}

	return h.markLost(d), nil
}

// GetLatest implements DiagnosisHandler.
func (h *diagnosisHandler) GetLatest(ctx context.Context, providerID uuid.UUID) (*diagnosis.Diagnosis, error) {
	id, err := h.cache.DiagnosisLatestGet(ctx, providerID)
	if err != nil {
		if stderrors.Is(err, cachehandler.ErrNotFound) {
			return nil, cerrors.NotFound(svc, "DIAGNOSIS_NOT_FOUND", "There is no diagnosis of this provider.")
		}
		return nil, cerrors.Unavailable(svc, "REPORT_STORE_UNAVAILABLE", "The diagnosis cannot be read now.").Wrap(err)
	}

	return h.Get(ctx, providerID, id)
}

// markLost shows a report that is running without an update for too long as failed. It is not stored.
func (h *diagnosisHandler) markLost(d *diagnosis.Diagnosis) *diagnosis.Diagnosis {
	if d.Status != diagnosis.StatusRunning || d.TMUpdate == nil {
		return d
	}
	if h.now().Sub(*d.TMUpdate) <= h.t.stale {
		return d
	}

	res := *d
	res.Steps = settleRunning(d.Steps)
	res.Steps = append(res.Steps, runnerStep(hintRunnerLost, "The diagnosis stopped before it finished.", d.TMUpdate))
	res.Status = diagnosis.StatusFailed

	return &res
}

// runnerStep is the step that explains why a report failed.
func runnerStep(hint, summary string, at *time.Time) diagnosis.Step {
	return diagnosis.Step{
		ID:       diagnosis.StepRunner,
		Scenario: "",
		Status:   diagnosis.StepStatusFail,
		Summary:  summary,
		HintCode: hint,
		TMStart:  at,
	}
}

// settleRunning returns the steps with every step that is still running turned into a skipped one.
func settleRunning(steps []diagnosis.Step) []diagnosis.Step {
	res := make([]diagnosis.Step, len(steps), len(steps)+1)
	copy(res, steps)
	for i := range res {
		if res[i].Status == diagnosis.StepStatusRunning {
			stopped := skippedBy(hintRunnerStopped, "")
			res[i].Status = stopped.Status
			res[i].Summary = stopped.Summary
			res[i].HintCode = stopped.Hint
		}
	}
	return res
}
