package cachehandler

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-route-manager/models/diagnosis"
)

func Test_DiagnosisSetGet(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()

	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	d := &diagnosis.Diagnosis{
		ID:         uuid.FromStringOrNil("b3a0a6c2-0000-4000-8000-0000000000d1"),
		ProviderID: uuid.FromStringOrNil("b3a0a6c2-0000-4000-8000-0000000000a1"),
		Status:     diagnosis.StatusRunning,
		Scenarios:  []diagnosis.Scenario{diagnosis.ScenarioStatic},
		Steps:      []diagnosis.Step{{ID: diagnosis.StepStaticFields, Scenario: diagnosis.ScenarioStatic, Status: diagnosis.StepStatusPass, Summary: "ok"}},
		TMCreate:   &now,
		TMUpdate:   &now,
	}

	if err := h.DiagnosisSet(ctx, d); err != nil {
		t.Fatalf("set: %v", err)
	}
	if ttl := mr.TTL("route:diagnosis:" + d.ID.String()); ttl != 7*24*time.Hour {
		t.Errorf("wrong ttl: %v", ttl)
	}

	got, err := h.DiagnosisGet(ctx, d.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !reflect.DeepEqual(got, d) {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v", d, got)
	}

	if _, err := h.DiagnosisGet(ctx, uuid.Must(uuid.NewV4())); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}

	mr.Set("route:diagnosis:"+d.ID.String(), "{bad")
	if _, err := h.DiagnosisGet(ctx, d.ID); err == nil {
		t.Errorf("expected a parse error")
	}
}

func Test_DiagnosisLatest(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()

	pid := uuid.Must(uuid.NewV4())
	did := uuid.Must(uuid.NewV4())

	if _, err := h.DiagnosisLatestGet(ctx, pid); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
	if err := h.DiagnosisLatestSet(ctx, pid, did); err != nil {
		t.Fatal(err)
	}
	if ttl := mr.TTL("route:diagnosis:latest:" + pid.String()); ttl != 7*24*time.Hour {
		t.Errorf("wrong ttl: %v", ttl)
	}
	got, err := h.DiagnosisLatestGet(ctx, pid)
	if err != nil || got != did {
		t.Errorf("wrong latest: %v %v", got, err)
	}

	mr.Set("route:diagnosis:latest:"+pid.String(), "not-a-uuid")
	if _, err := h.DiagnosisLatestGet(ctx, pid); err == nil {
		t.Errorf("expected a parse error")
	}
}

func Test_Lock(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()
	key := "route:diagnosis:lock:p1"

	token, ok, err := h.LockAcquire(ctx, key, 480*time.Second)
	if err != nil || !ok || token == "" {
		t.Fatalf("acquire: %v %v %q", err, ok, token)
	}
	if ttl := mr.TTL(key); ttl != 480*time.Second {
		t.Errorf("wrong ttl: %v", ttl)
	}

	// held
	token2, ok2, err := h.LockAcquire(ctx, key, time.Second)
	if err != nil || ok2 || token2 != "" {
		t.Errorf("second acquire must be refused: %v %v %q", err, ok2, token2)
	}

	// a wrong token does not release
	if err := h.LockRelease(ctx, key, "other"); err != nil {
		t.Fatal(err)
	}
	if !mr.Exists(key) {
		t.Errorf("the lock must stay for a wrong token")
	}

	// the right token releases
	if err := h.LockRelease(ctx, key, token); err != nil {
		t.Fatal(err)
	}
	if mr.Exists(key) {
		t.Errorf("the lock must be released")
	}

	// tokens are random
	t1, _, _ := h.LockAcquire(ctx, key, time.Second)
	_ = h.LockRelease(ctx, key, t1)
	t2, _, _ := h.LockAcquire(ctx, key, time.Second)
	if t1 == t2 {
		t.Errorf("tokens must differ")
	}
}

func Test_CounterTakeRefund(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()
	key := "route:diagnosis:cnt:invite_probe:p1"

	for i := 1; i <= 3; i++ {
		count, ok, err := h.CounterTake(ctx, key, 3, time.Hour)
		if err != nil || !ok || count != int64(i) {
			t.Fatalf("take %d: %v %v %d", i, err, ok, count)
		}
	}
	if ttl := mr.TTL(key); ttl != time.Hour {
		t.Errorf("wrong ttl: %v", ttl)
	}

	// over the limit: refused and the unit is given back
	count, ok, err := h.CounterTake(ctx, key, 3, time.Hour)
	if err != nil || ok || count != 3 {
		t.Errorf("over limit: %v %v %d", err, ok, count)
	}
	if v, _ := mr.Get(key); v != "3" {
		t.Errorf("the refused unit must be given back: %s", v)
	}

	// refund frees a slot
	if err := h.CounterRefund(ctx, key); err != nil {
		t.Fatal(err)
	}
	if count, ok, err = h.CounterTake(ctx, key, 3, time.Hour); err != nil || !ok || count != 3 {
		t.Errorf("take after refund: %v %v %d", err, ok, count)
	}

	// refund never goes below zero, and a missing key is fine
	for i := 0; i < 5; i++ {
		if err := h.CounterRefund(ctx, key); err != nil {
			t.Fatal(err)
		}
	}
	if v, _ := mr.Get(key); v != "0" {
		t.Errorf("the counter must stop at 0: %s", v)
	}
	if err := h.CounterRefund(ctx, "route:diagnosis:cnt:none"); err != nil {
		t.Fatal(err)
	}

	// the window ends
	mr.FastForward(2 * time.Hour)
	if count, ok, err = h.CounterTake(ctx, key, 3, time.Hour); err != nil || !ok || count != 1 {
		t.Errorf("take after window: %v %v %d", err, ok, count)
	}
}

func Test_RedisErrors(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()
	mr.Close()

	d := &diagnosis.Diagnosis{ID: uuid.Must(uuid.NewV4())}
	if err := h.DiagnosisSet(ctx, d); err == nil {
		t.Errorf("set must fail")
	}
	if _, err := h.DiagnosisGet(ctx, d.ID); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("get must fail with a redis error: %v", err)
	}
	if err := h.DiagnosisLatestSet(ctx, d.ID, d.ID); err == nil {
		t.Errorf("latest set must fail")
	}
	if _, err := h.DiagnosisLatestGet(ctx, d.ID); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("latest get must fail with a redis error: %v", err)
	}
	if _, ok, err := h.LockAcquire(ctx, "k", time.Second); err == nil || ok {
		t.Errorf("lock must fail")
	}
	if err := h.LockRelease(ctx, "k", "t"); err == nil {
		t.Errorf("release must fail")
	}
	if _, ok, err := h.CounterTake(ctx, "k", 1, time.Second); err == nil || ok {
		t.Errorf("take must fail")
	}
	if err := h.CounterRefund(ctx, "k"); err == nil {
		t.Errorf("refund must fail")
	}
}
