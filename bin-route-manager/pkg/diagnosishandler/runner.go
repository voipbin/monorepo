package diagnosishandler

import (
	"context"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	nmnumber "monorepo/bin-number-manager/models/number"

	"monorepo/bin-route-manager/models/diagnosis"
	"monorepo/bin-route-manager/models/provider"
)

const hintDeadline = "deadline_exceeded"

// run is the state of one diagnosis. Only the runner goroutine touches d after Start returned.
type run struct {
	h *diagnosisHandler
	d *diagnosis.Diagnosis
	p *provider.Provider

	number *nmnumber.Number // the inbound number, already checked to belong to the requester

	base context.Context // the service context: the run ends when it ends

	lockKey   string
	lockToken string

	deadline time.Time

	tempFlowID uuid.UUID // a flow created for the real call that is not deleted yet
	liveCallID uuid.UUID // a real call that may still be up
}

func (r *run) log() *logrus.Entry {
	return logrus.WithFields(logrus.Fields{
		"func":         "diagnosis",
		"diagnosis_id": r.d.ID,
		"provider_id":  r.d.ProviderID,
	})
}

// sleep waits for d or until the context ends. It returns false when the context ended.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// execute is the body of the runner goroutine.
func (r *run) execute(base context.Context) {
	h := r.h
	log := r.log()

	ctx, cancel := context.WithTimeout(base, h.t.deadline)
	defer cancel()
	r.base = base
	r.deadline = h.now().Add(h.t.deadline)

	panicked := false
	defer func() {
		if rec := recover(); rec != nil {
			log.Errorf("The diagnosis runner panicked. panic: %v", rec)
			panicked = true
		}
		r.finish(ctx, panicked)
	}()

	r.runScenarios(ctx)
}

// finish cleans up on a fresh context and stores the last state of the report. It runs even when the service is
// stopping or the runner panicked.
func (r *run) finish(ctx context.Context, panicked bool) {
	h := r.h
	log := r.log()

	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.t.cleanup)
	defer cancel()

	r.hangupLiveCall(cctx)
	r.deleteTempFlow(cctx)

	now := h.now()
	switch {
	case panicked:
		r.d.Steps = append(settleRunning(r.d.Steps), runnerStep(hintRunnerPanic, "The diagnosis stopped unexpectedly.", &now))
		r.d.Status = diagnosis.StatusFailed
	case r.base.Err() != nil:
		r.d.Steps = append(settleRunning(r.d.Steps), runnerStep(hintShutdown, "The diagnosis was stopped because the service is shutting down.", &now))
		r.d.Status = diagnosis.StatusFailed
	case ctx.Err() != nil:
		r.d.Steps = append(settleRunning(r.d.Steps), runnerStep(hintDeadline, "The diagnosis ran out of time.", &now))
		r.d.Status = diagnosis.StatusFailed
	default:
		r.d.Status = diagnosis.StatusCompleted
	}

	for _, sc := range r.d.Scenarios {
		promDiagnosisTotal.WithLabelValues(string(sc), scenarioResult(r.d.Steps, sc)).Inc()
	}

	r.save(cctx)

	if err := h.cache.LockRelease(cctx, r.lockKey, r.lockToken); err != nil {
		log.Errorf("Could not release the lock. err: %v", err)
	}
}

// save stores the report. tm_update moves on every save, so a running report that stops moving can be told.
func (r *run) save(ctx context.Context) {
	now := r.h.now()
	r.d.TMUpdate = &now

	if err := r.h.cache.DiagnosisSet(ctx, r.d); err != nil {
		r.log().Errorf("Could not store the report. err: %v", err)
	}
}

// begin appends a running step and stores the report. It returns the index of the step.
func (r *run) begin(ctx context.Context, id string, sc diagnosis.Scenario, ev map[string]any) int {
	now := r.h.now()
	r.d.Steps = append(r.d.Steps, diagnosis.Step{
		ID:       id,
		Scenario: sc,
		Status:   diagnosis.StepStatusRunning,
		Summary:  "The step is running.",
		Evidence: ev,
		TMStart:  &now,
	})
	r.save(ctx)

	return len(r.d.Steps) - 1
}

// end replaces the running step with its verdict. The evidence of the running step stays, the verdict adds to it.
func (r *run) end(ctx context.Context, idx int, res stepResult) {
	s := &r.d.Steps[idx]

	ev := map[string]any{}
	for k, v := range s.Evidence {
		ev[k] = v
	}
	for k, v := range res.Evidence {
		ev[k] = v
	}
	if len(ev) == 0 {
		ev = nil
	}

	s.Status = res.Status
	s.Summary = res.Summary
	s.HintCode = res.Hint
	s.Evidence = ev
	r.save(ctx)
}

// do runs one step: appended running, replaced by the verdict.
func (r *run) do(ctx context.Context, id string, sc diagnosis.Scenario, fn func() stepResult) {
	idx := r.begin(ctx, id, sc, nil)
	r.end(ctx, idx, fn())
}

// record appends a step that has its verdict at once.
func (r *run) record(ctx context.Context, id string, sc diagnosis.Scenario, res stepResult) {
	now := r.h.now()
	r.d.Steps = append(r.d.Steps, diagnosis.Step{
		ID:       id,
		Scenario: sc,
		Status:   res.Status,
		Summary:  res.Summary,
		HintCode: res.Hint,
		Evidence: res.Evidence,
		TMStart:  &now,
	})
	r.save(ctx)
}

// enough returns true when the remaining budget of the run is at least min.
func (r *run) enough(minRemaining time.Duration) bool {
	return r.deadline.Sub(r.h.now()) >= minRemaining
}

// skipSteps records the steps as skipped for the budget.
func (r *run) skipSteps(ctx context.Context, sc diagnosis.Scenario, ids []string) {
	for _, id := range ids {
		r.record(ctx, id, sc, skippedBy(hintBudgetExceeded, ""))
	}
}

// runScenarios runs the requested scenarios in the fixed order: static, signal, inbound, history, invite probe, real call and
// at last the observation of the inbound call, because that one waits for the operator.
func (r *run) runScenarios(ctx context.Context) {
	h := r.h
	d := r.d

	type phase struct {
		scenario diagnosis.Scenario
		enabled  bool
		budget   time.Duration
		ids      []string
		run      func(context.Context)
	}

	staticIDs := []string{diagnosis.StepStaticFields, diagnosis.StepStaticTech, diagnosis.StepStaticHealth}
	if d.Destination != "" {
		staticIDs = append(staticIDs, diagnosis.StepStaticPreview)
	}
	inboundIDs := []string{diagnosis.StepInboundAllowlist}
	if r.number != nil {
		inboundIDs = append(inboundIDs, diagnosis.StepInboundNumber)
	}

	phases := []phase{
		{diagnosis.ScenarioStatic, hasScenario(d.Scenarios, diagnosis.ScenarioStatic), h.t.budgetStatic, staticIDs, r.stepsStatic},
		{diagnosis.ScenarioSignal, hasScenario(d.Scenarios, diagnosis.ScenarioSignal), h.t.budgetSignal, []string{diagnosis.StepSignalDNS, diagnosis.StepSignalOptions}, r.stepsSignal},
		{diagnosis.ScenarioInbound, hasScenario(d.Scenarios, diagnosis.ScenarioInbound), h.t.budgetInbound, inboundIDs, r.stepsInbound},
		{diagnosis.ScenarioHistory, hasScenario(d.Scenarios, diagnosis.ScenarioHistory), h.t.budgetHistory, []string{diagnosis.StepHistoryCalls}, r.stepsHistory},
		{diagnosis.ScenarioInviteProbe, hasScenario(d.Scenarios, diagnosis.ScenarioInviteProbe), h.t.budgetInviteProbe, []string{diagnosis.StepInviteProbeResult}, r.stepsInviteProbe},
		{diagnosis.ScenarioRealCall, hasScenario(d.Scenarios, diagnosis.ScenarioRealCall), h.t.budgetRealCall, []string{diagnosis.StepRealCallConnect, diagnosis.StepRealCallDTMF, diagnosis.StepRealCallMedia}, r.stepsRealCall},
		{diagnosis.ScenarioInbound, d.ObserveInbound && hasScenario(d.Scenarios, diagnosis.ScenarioInbound), h.t.budgetObserve, []string{diagnosis.StepInboundObserve}, r.stepObserve},
	}

	for _, ph := range phases {
		if !ph.enabled {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		if !r.enough(ph.budget) {
			r.skipSteps(ctx, ph.scenario, ph.ids)
			continue
		}
		ph.run(ctx)
	}
}
