package cachehandler

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/verification"
)

func Test_VerificationAISession(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	h := NewHandler(mr.Addr(), "", 0)
	id := uuid.Must(uuid.NewV4())
	call := verification.ReferenceTypeCall
	now := time.Now()

	if s, err := h.VerificationAISessionGet(ctx, call, id); err != nil || s != nil {
		t.Fatalf("no session: %v, %v", s, err)
	}
	if res, err := h.VerificationAIDigitAdd(ctx, call, id, 1, "1", now); err != nil || res != verification.DigitResultNone {
		t.Fatalf("add without a session: %s, %v", res, err)
	}

	s := &verification.AISession{Method: verification.MethodSMS, Phase: verification.AIPhaseCode, Target: "t", Destination: "d", CodeLength: 3, IssuedAt: 7, Pending: verification.MethodEmail}
	if err := h.VerificationAISessionSet(ctx, call, id, s); err != nil {
		t.Fatalf("set: %v", err)
	}
	got, err := h.VerificationAISessionGet(ctx, call, id)
	if err != nil || *got != *s {
		t.Fatalf("get: %+v, %v", got, err)
	}

	add := func(ts int64, key string, at time.Time) verification.DigitResult {
		res, errAdd := h.VerificationAIDigitAdd(ctx, call, id, ts, key, at)
		if errAdd != nil {
			t.Fatalf("add: %v", errAdd)
		}
		return res
	}
	claim := func(ts int64) string {
		res, errClaim := h.VerificationAIDigitClaim(ctx, call, id, ts)
		if errClaim != nil {
			t.Fatalf("claim: %v", errClaim)
		}
		if res != "" {
			if errRelease := h.VerificationAIDigitRelease(ctx, call, id, ts); errRelease != nil {
				t.Fatalf("release: %v", errRelease)
			}
		}
		return res
	}

	// keys out of order are read in the pressed order; '#' is not a part of a code.
	add(30, "3", now)
	add(10, "1", now)
	if res := add(15, "#", now); res != verification.DigitResultAdded {
		t.Errorf("'#': %s", res)
	}
	if res := claim(30); res != "" {
		t.Errorf("an incomplete code is not claimed: %q", res)
	}
	if res := add(20, "2", now); res != verification.DigitResultReady {
		t.Errorf("complete: %s", res)
	}
	if res := claim(20); res != "123" {
		t.Errorf("claim: %q", res)
	}
	if res := claim(20); res != "" {
		t.Errorf("a code is claimed once: %q", res)
	}
	if res := add(25, "9", now); res != verification.DigitResultStale {
		t.Errorf("stale: %s", res)
	}

	// '*' removes what was pressed before it, and a pause drops the keys.
	add(40, "4", now)
	add(41, "*", now)
	add(42, "5", now)
	add(43, "6", now.Add(aiDigitIdle+time.Second))
	add(44, "7", now.Add(aiDigitIdle+time.Second))
	add(45, "8", now.Add(aiDigitIdle+time.Second))
	if res := claim(45); res != "678" {
		t.Errorf("after '*' and a pause: %q", res)
	}

	// a contact ends with '#'.
	if err := h.VerificationAISessionSet(ctx, call, id, &verification.AISession{Method: verification.MethodSMS, Phase: verification.AIPhaseContact}); err != nil {
		t.Fatalf("set: %v", err)
	}
	now = now.Add(time.Hour)
	add(50, "8", now)
	if res := claim(50); res != "" {
		t.Errorf("without '#': %q", res)
	}
	if res := add(52, "#", now); res != verification.DigitResultReady {
		t.Errorf("'#': %s", res)
	}
	add(51, "2", now)
	if res := claim(52); res != "82#" {
		t.Errorf("number: %q", res)
	}

	// a key does not extend the session.
	mr.FastForward(time.Minute)
	add(60, "1", now.Add(time.Hour))
	if ttl := mr.TTL(aiSessionKey(call, id)); ttl > aiSessionTTL-time.Minute {
		t.Errorf("ttl: %s", ttl)
	}

	// a done session takes nothing.
	if err := h.VerificationAISessionSet(ctx, call, id, &verification.AISession{Phase: verification.AIPhaseDone}); err != nil {
		t.Fatalf("set: %v", err)
	}
	if res := add(1000, "1", now); res != verification.DigitResultNone {
		t.Errorf("done: %s", res)
	}
	if res := claim(1000); res != "" {
		t.Errorf("done claim: %q", res)
	}
}

func Test_VerificationAI_storeFailure(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	h := NewHandler(mr.Addr(), "", 0)
	id := uuid.Must(uuid.NewV4())
	call := verification.ReferenceTypeCall

	for _, field := range []string{"code_length", "issued_ms"} {
		values := map[string]string{"code_length": "6", "issued_ms": "1"}
		values[field] = "x"
		for k, v := range values {
			mr.HSet(aiSessionKey(call, id), k, v)
		}
		if _, err := h.VerificationAISessionGet(ctx, call, id); err == nil {
			t.Errorf("a broken %s is an error", field)
		}
	}

	mr.SetError("broken")
	if _, err := h.VerificationAISessionGet(ctx, call, id); err == nil {
		t.Errorf("get")
	}
	if err := h.VerificationAISessionSet(ctx, call, id, &verification.AISession{}); err == nil {
		t.Errorf("set")
	}
	if _, err := h.VerificationAIDigitAdd(ctx, call, id, 1, "1", time.Now()); err == nil {
		t.Errorf("add")
	}
	if _, err := h.VerificationAIDigitClaim(ctx, call, id, 1); err == nil {
		t.Errorf("claim")
	}
}
