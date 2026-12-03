package diagnosishandler

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	nmnumber "monorepo/bin-number-manager/models/number"

	"monorepo/bin-route-manager/models/diagnosis"
	"monorepo/bin-route-manager/pkg/dbhandler"
)

// asVoipbinError returns the typed error or fails the test.
func asVoipbinError(t *testing.T, err error) *cerrors.VoipbinError {
	t.Helper()
	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) {
		t.Fatalf("expected a VoipbinError, got %v", err)
	}
	return ve
}

func (e *testEnv) expectProvider() {
	e.db.EXPECT().ProviderGet(gomock.Any(), testProviderID).Return(e.prov, nil)
}

func (e *testEnv) number(customerID uuid.UUID, flow uuid.UUID) *nmnumber.Number {
	n := &nmnumber.Number{Number: "+821055550123", CallFlowID: flow}
	n.ID = testNumberID
	n.CustomerID = customerID
	return n
}

// waitDone waits for the runner and returns the stored final report.
func (e *testEnv) waitDone(t *testing.T, id uuid.UUID) *diagnosis.Diagnosis {
	t.Helper()

	done := make(chan struct{})
	go func() {
		e.h.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("the runner did not finish")
	}

	d := e.cache.report(id)
	if d == nil {
		t.Fatalf("no report stored")
	}
	return d
}

func stepByID(d *diagnosis.Diagnosis, id string) *diagnosis.Step {
	for i := range d.Steps {
		if d.Steps[i].ID == id {
			return &d.Steps[i]
		}
	}
	return nil
}

func stepIDs(d *diagnosis.Diagnosis) []string {
	res := []string{}
	for _, s := range d.Steps {
		res = append(res, s.ID)
	}
	return res
}

func Test_Start_validation(t *testing.T) {
	tests := []struct {
		name        string
		scenarios   []diagnosis.Scenario
		destination string
		source      string
		numberID    uuid.UUID
		observe     bool
		reason      string
	}{
		{"unknown scenario", []diagnosis.Scenario{"bogus"}, "", "", uuid.Nil, false, "INVALID_SCENARIO"},
		{"probe without destination", []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, "", "", uuid.Nil, false, "DESTINATION_REQUIRED"},
		{"real call without destination", []diagnosis.Scenario{diagnosis.ScenarioRealCall}, "", testSource, uuid.Nil, false, "DESTINATION_REQUIRED"},
		{"destination not e164", []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, "01055550100", "", uuid.Nil, false, "INVALID_DESTINATION"},
		{"destination letters", []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, "+8210abc", "", uuid.Nil, false, "INVALID_DESTINATION"},
		{"destination short", []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, "+8212345", "", uuid.Nil, false, "INVALID_DESTINATION"},
		{"destination emergency like", []diagnosis.Scenario{diagnosis.ScenarioRealCall}, "+1911", testSource, uuid.Nil, false, "INVALID_DESTINATION"},
		{"premium +1900", []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, "+19005550100", "", uuid.Nil, false, "INVALID_DESTINATION"},
		{"premium +1976", []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, "+19765550100", "", uuid.Nil, false, "INVALID_DESTINATION"},
		{"premium +44909", []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, "+449095550100", "", uuid.Nil, false, "INVALID_DESTINATION"},
		{"premium +44908", []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, "+449085550100", "", uuid.Nil, false, "INVALID_DESTINATION"},
		{"premium +4990", []diagnosis.Scenario{diagnosis.ScenarioInviteProbe}, "+49905550100", "", uuid.Nil, false, "INVALID_DESTINATION"},
		{"static destination not e164", []diagnosis.Scenario{diagnosis.ScenarioStatic}, "not-a-number", "", uuid.Nil, false, "INVALID_DESTINATION"},
		{"real call without source", []diagnosis.Scenario{diagnosis.ScenarioRealCall}, testDestination, "", uuid.Nil, false, "SOURCE_REQUIRED"},
		{"real call source not e164", []diagnosis.Scenario{diagnosis.ScenarioRealCall}, testDestination, "0105555", uuid.Nil, false, "INVALID_SOURCE"},
		{"observe without inbound", []diagnosis.Scenario{diagnosis.ScenarioStatic}, "", "", testNumberID, true, "OBSERVE_NEEDS_INBOUND"},
		{"observe without number", []diagnosis.Scenario{diagnosis.ScenarioInbound}, "", "", uuid.Nil, true, "INBOUND_NUMBER_REQUIRED"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t) // strict mocks: nothing may be called before the input is valid

			d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, tt.scenarios, tt.destination, tt.source, tt.numberID, tt.observe)
			if d != nil || err == nil {
				t.Fatalf("expected a refusal, got %v %v", d, err)
			}
			ve := asVoipbinError(t, err)
			if ve.Status != cerrors.StatusInvalidArgument || ve.Reason != tt.reason {
				t.Errorf("Wrong match. expect: %s, got: %s %s", tt.reason, ve.Status, ve.Reason)
			}
			if e.cache.locked(lockKey(testProviderID)) {
				t.Errorf("no lock may be taken for a bad input")
			}
		})
	}
}

func Test_normalizeScenarios(t *testing.T) {
	got, err := normalizeScenarios(nil)
	if err != nil || len(got) != 3 || got[0] != diagnosis.ScenarioStatic || got[2] != diagnosis.ScenarioInbound {
		t.Errorf("empty must give the defaults: %v %v", got, err)
	}

	got, err = normalizeScenarios([]diagnosis.Scenario{diagnosis.ScenarioSignal, diagnosis.ScenarioStatic, diagnosis.ScenarioSignal})
	if err != nil || len(got) != 2 || got[0] != diagnosis.ScenarioSignal || got[1] != diagnosis.ScenarioStatic {
		t.Errorf("duplicates must go: %v %v", got, err)
	}

	// the default list is not shared
	got, _ = normalizeScenarios(nil)
	got[0] = diagnosis.ScenarioRealCall
	if diagnosis.DefaultScenarios[0] != diagnosis.ScenarioStatic {
		t.Errorf("the default list was changed")
	}
}

func Test_Start_providerNotFound(t *testing.T) {
	e := newTestEnv(t)
	e.db.EXPECT().ProviderGet(gomock.Any(), testProviderID).Return(nil, dbhandler.ErrNotFound)

	_, err := e.h.Start(context.Background(), testCustomerID, testProviderID, nil, "", "", uuid.Nil, false)
	if ve := asVoipbinError(t, err); ve.Status != cerrors.StatusNotFound {
		t.Errorf("expected NotFound, got %s", ve.Status)
	}
	if e.cache.locked(lockKey(testProviderID)) {
		t.Errorf("no lock expected")
	}

	e = newTestEnv(t)
	e.db.EXPECT().ProviderGet(gomock.Any(), testProviderID).Return(nil, errors.New("db down"))
	_, err = e.h.Start(context.Background(), testCustomerID, testProviderID, nil, "", "", uuid.Nil, false)
	if ve := asVoipbinError(t, err); ve.Status != cerrors.StatusUnavailable {
		t.Errorf("expected Unavailable, got %s", ve.Status)
	}
}

func Test_Start_inboundNumberOwnership(t *testing.T) {
	otherCustomer := uuid.FromStringOrNil("99999999-0000-4000-8000-000000000009")

	tests := []struct {
		name   string
		num    *nmnumber.Number
		err    error
		status cerrors.Status
		reason string
	}{
		{"foreign number", nil, nil, cerrors.StatusInvalidArgument, "INBOUND_NUMBER_NOT_FOUND"},
		{"not found", nil, cerrors.NotFound(svc, "x", "x"), cerrors.StatusInvalidArgument, "INBOUND_NUMBER_NOT_FOUND"},
		{"rpc failure", nil, errors.New("timeout"), cerrors.StatusUnavailable, "NUMBER_LOOKUP_FAILED"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.expectProvider()
			num := tt.num
			if tt.name == "foreign number" {
				num = e.number(otherCustomer, uuid.Must(uuid.NewV4()))
			}
			e.req.EXPECT().NumberV1NumberGet(gomock.Any(), testNumberID).Return(num, tt.err)

			_, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioInbound}, "", "", testNumberID, false)
			ve := asVoipbinError(t, err)
			if ve.Status != tt.status || ve.Reason != tt.reason {
				t.Errorf("Wrong match. expect: %s %s, got: %s %s", tt.status, tt.reason, ve.Status, ve.Reason)
			}
			if e.cache.locked(lockKey(testProviderID)) {
				t.Errorf("no lock expected")
			}
		})
	}
}

func Test_Start_admission(t *testing.T) {
	invKey := counterKey(diagnosis.ScenarioInviteProbe, testProviderID)
	realKey := counterKey(diagnosis.ScenarioRealCall, testProviderID)
	both := []diagnosis.Scenario{diagnosis.ScenarioInviteProbe, diagnosis.ScenarioRealCall}

	t.Run("lock held is 409 and takes no counter", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		e.cache.locks[lockKey(testProviderID)] = "someone"

		_, err := e.h.Start(context.Background(), testCustomerID, testProviderID, both, testDestination, testSource, uuid.Nil, false)
		ve := asVoipbinError(t, err)
		if ve.Status != cerrors.StatusAlreadyExists || ve.Reason != reasonRunning || cerrors.HTTPStatusFor(ve.Status) != 409 {
			t.Errorf("wrong error: %s %s", ve.Status, ve.Reason)
		}
		if e.cache.counter(invKey) != 0 || e.cache.counter(realKey) != 0 {
			t.Errorf("no counter may be taken")
		}
		if !e.cache.locked(lockKey(testProviderID)) {
			t.Errorf("the lock of the other run must stay")
		}
	})

	t.Run("invite limit", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		e.cache.counters[invKey] = limitPerHour

		_, err := e.h.Start(context.Background(), testCustomerID, testProviderID, both, testDestination, testSource, uuid.Nil, false)
		ve := asVoipbinError(t, err)
		if ve.Status != cerrors.StatusResourceExhausted || ve.Reason != reasonRateInvite || cerrors.HTTPStatusFor(ve.Status) != 429 {
			t.Errorf("wrong error: %s %s", ve.Status, ve.Reason)
		}
		if e.cache.locked(lockKey(testProviderID)) {
			t.Errorf("the lock must be released")
		}
		if e.cache.counter(invKey) != limitPerHour || e.cache.counter(realKey) != 0 {
			t.Errorf("counters must be as before")
		}
	})

	t.Run("real call limit gives the invite counter back", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		e.cache.counters[realKey] = limitPerHour
		e.cache.counters[invKey] = 2

		_, err := e.h.Start(context.Background(), testCustomerID, testProviderID, both, testDestination, testSource, uuid.Nil, false)
		ve := asVoipbinError(t, err)
		if ve.Status != cerrors.StatusResourceExhausted || ve.Reason != reasonRateRealCall {
			t.Errorf("wrong error: %s %s", ve.Status, ve.Reason)
		}
		if e.cache.counter(invKey) != 2 || e.cache.counter(realKey) != limitPerHour {
			t.Errorf("counters must be as before: %d %d", e.cache.counter(invKey), e.cache.counter(realKey))
		}
		if e.cache.locked(lockKey(testProviderID)) {
			t.Errorf("the lock must be released")
		}
	})

	t.Run("redis error on the lock fails closed", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		e.cache.errLock = errors.New("redis down")

		_, err := e.h.Start(context.Background(), testCustomerID, testProviderID, both, testDestination, testSource, uuid.Nil, false)
		if ve := asVoipbinError(t, err); ve.Status != cerrors.StatusUnavailable {
			t.Errorf("expected Unavailable, got %s", ve.Status)
		}
	})

	t.Run("redis error on a counter releases the lock and gives back", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		e.cache.errCounter = errors.New("redis down")

		_, err := e.h.Start(context.Background(), testCustomerID, testProviderID, both, testDestination, testSource, uuid.Nil, false)
		if ve := asVoipbinError(t, err); ve.Status != cerrors.StatusUnavailable {
			t.Errorf("expected Unavailable, got %s", ve.Status)
		}
		if e.cache.locked(lockKey(testProviderID)) {
			t.Errorf("the lock must be released")
		}
	})

	t.Run("report store error rolls back", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		e.cache.errSet = errors.New("redis down")

		_, err := e.h.Start(context.Background(), testCustomerID, testProviderID, both, testDestination, testSource, uuid.Nil, false)
		if ve := asVoipbinError(t, err); ve.Status != cerrors.StatusUnavailable {
			t.Errorf("expected Unavailable, got %s", ve.Status)
		}
		if e.cache.locked(lockKey(testProviderID)) || e.cache.counter(invKey) != 0 || e.cache.counter(realKey) != 0 {
			t.Errorf("everything must be rolled back")
		}
	})

	t.Run("latest pointer error rolls back", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectProvider()
		e.cache.errLatest = errors.New("redis down")

		_, err := e.h.Start(context.Background(), testCustomerID, testProviderID, both, testDestination, testSource, uuid.Nil, false)
		if ve := asVoipbinError(t, err); ve.Status != cerrors.StatusUnavailable {
			t.Errorf("expected Unavailable, got %s", ve.Status)
		}
		if e.cache.locked(lockKey(testProviderID)) || e.cache.counter(invKey) != 0 || e.cache.counter(realKey) != 0 {
			t.Errorf("everything must be rolled back")
		}
	})

	t.Run("a second start while the first runs is refused", func(t *testing.T) {
		e := newTestEnv(t)
		e.h.t.observeWindow = time.Hour // the first run waits in the observation
		e.h.t.observePoll = 5 * time.Millisecond
		e.db.EXPECT().ProviderGet(gomock.Any(), testProviderID).Return(e.prov, nil).Times(2)
		e.req.EXPECT().NumberV1NumberGet(gomock.Any(), testNumberID).Return(e.number(testCustomerID, uuid.Nil), nil)
		e.req.EXPECT().CallV1CallList(gomock.Any(), "", uint64(20), gomock.Any()).Return(nil, nil).AnyTimes()
		e.req.EXPECT().KamailioV1ProviderPSTNAllowed(gomock.Any(), gomock.Any()).Return(true, nil).AnyTimes()

		d, err := e.h.Start(context.Background(), testCustomerID, testProviderID, []diagnosis.Scenario{diagnosis.ScenarioInbound}, "", "", testNumberID, true)
		if err != nil {
			t.Fatal(err)
		}

		_, err = e.h.Start(context.Background(), testCustomerID, testProviderID, nil, "", "", uuid.Nil, false)
		if ve := asVoipbinError(t, err); ve.Reason != reasonRunning {
			t.Errorf("expected diagnosis_running, got %v", err)
		}

		e.cancel() // stop the first run
		got := e.waitDone(t, d.ID)
		if got.Status != diagnosis.StatusFailed {
			t.Errorf("a stopped run is failed: %s", got.Status)
		}
		if e.cache.locked(lockKey(testProviderID)) {
			t.Errorf("the lock must be released at the end")
		}
	})
}

func Test_Get(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()

	now := time.Now()
	d := &diagnosis.Diagnosis{ID: uuid.Must(uuid.NewV4()), ProviderID: testProviderID, Status: diagnosis.StatusCompleted, Steps: []diagnosis.Step{}, TMUpdate: &now}
	_ = e.cache.DiagnosisSet(ctx, d)
	_ = e.cache.DiagnosisLatestSet(ctx, testProviderID, d.ID)

	got, err := e.h.Get(ctx, testProviderID, d.ID)
	if err != nil || got.ID != d.ID {
		t.Errorf("get: %v %v", got, err)
	}

	got, err = e.h.GetLatest(ctx, testProviderID)
	if err != nil || got.ID != d.ID {
		t.Errorf("latest: %v %v", got, err)
	}

	// another provider: not found
	other := uuid.Must(uuid.NewV4())
	if _, err = e.h.Get(ctx, other, d.ID); asVoipbinError(t, err).Status != cerrors.StatusNotFound {
		t.Errorf("a report of another provider must be not found")
	}
	if _, err = e.h.GetLatest(ctx, other); asVoipbinError(t, err).Status != cerrors.StatusNotFound {
		t.Errorf("no latest must be not found")
	}
	if _, err = e.h.Get(ctx, testProviderID, uuid.Must(uuid.NewV4())); asVoipbinError(t, err).Status != cerrors.StatusNotFound {
		t.Errorf("an unknown id must be not found")
	}

	// store errors
	e.cache.errGet = fmt.Errorf("redis down")
	if _, err = e.h.Get(ctx, testProviderID, d.ID); asVoipbinError(t, err).Status != cerrors.StatusUnavailable {
		t.Errorf("a store error must be unavailable")
	}
	if _, err = e.h.GetLatest(ctx, testProviderID); asVoipbinError(t, err).Status != cerrors.StatusUnavailable {
		t.Errorf("a store error must be unavailable")
	}
}

func Test_Get_runnerLost(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()

	stale := time.Now().Add(-9 * time.Minute)
	fresh := time.Now().Add(-7 * time.Minute)
	running := stepAt("static.fields", diagnosis.StepStatusRunning, &stale)

	lost := &diagnosis.Diagnosis{ID: uuid.Must(uuid.NewV4()), ProviderID: testProviderID, Status: diagnosis.StatusRunning, Steps: []diagnosis.Step{running}, TMUpdate: &stale}
	alive := &diagnosis.Diagnosis{ID: uuid.Must(uuid.NewV4()), ProviderID: testProviderID, Status: diagnosis.StatusRunning, Steps: []diagnosis.Step{}, TMUpdate: &fresh}
	done := &diagnosis.Diagnosis{ID: uuid.Must(uuid.NewV4()), ProviderID: testProviderID, Status: diagnosis.StatusCompleted, Steps: []diagnosis.Step{}, TMUpdate: &stale}
	for _, d := range []*diagnosis.Diagnosis{lost, alive, done} {
		_ = e.cache.DiagnosisSet(ctx, d)
	}

	got, _ := e.h.Get(ctx, testProviderID, lost.ID)
	if got.Status != diagnosis.StatusFailed {
		t.Fatalf("a stale running report must be shown as failed")
	}
	last := got.Steps[len(got.Steps)-1]
	if last.ID != diagnosis.StepRunner || last.HintCode != hintRunnerLost || got.Steps[0].Status != diagnosis.StepStatusSkipped {
		t.Errorf("wrong lost view: %+v", got.Steps)
	}
	if e.cache.report(lost.ID).Status != diagnosis.StatusRunning {
		t.Errorf("the stored report must not change on a read")
	}

	if got, _ = e.h.Get(ctx, testProviderID, alive.ID); got.Status != diagnosis.StatusRunning {
		t.Errorf("a recent running report stays running")
	}
	if got, _ = e.h.Get(ctx, testProviderID, done.ID); got.Status != diagnosis.StatusCompleted {
		t.Errorf("a completed report stays completed")
	}
}

func stepAt(id string, status diagnosis.StepStatus, at *time.Time) diagnosis.Step {
	return diagnosis.Step{ID: id, Scenario: diagnosis.ScenarioStatic, Status: status, Summary: "x", TMStart: at}
}
