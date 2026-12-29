package cachehandler

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/verification"
)

type aiWaitEnv struct {
	t  *testing.T
	h  CacheHandler
	mr *miniredis.Miniredis
	id uuid.UUID
}

func newAIWaitEnv(t *testing.T, s *verification.AISession) *aiWaitEnv {
	t.Helper()
	mr := miniredis.RunT(t)
	e := &aiWaitEnv{t: t, h: NewHandler(mr.Addr(), "", 0), mr: mr, id: uuid.Must(uuid.NewV4())}
	e.set(s)
	return e
}

func (e *aiWaitEnv) set(s *verification.AISession) {
	e.t.Helper()
	if err := e.h.VerificationAISessionSet(context.Background(), verification.ReferenceTypeCall, e.id, s); err != nil {
		e.t.Fatalf("set: %v", err)
	}
}

func (e *aiWaitEnv) add(ts int64, key string) verification.DigitResult {
	e.t.Helper()
	res, err := e.h.VerificationAIDigitAdd(context.Background(), verification.ReferenceTypeCall, e.id, ts, key, time.Now())
	if err != nil {
		e.t.Fatalf("add: %v", err)
	}
	return res
}

func (e *aiWaitEnv) claim(ts int64) string {
	e.t.Helper()
	res, err := e.h.VerificationAIDigitClaim(context.Background(), verification.ReferenceTypeCall, e.id, ts)
	if err != nil {
		e.t.Fatalf("claim: %v", err)
	}
	return res
}

func (e *aiWaitEnv) release(ts int64) {
	e.t.Helper()
	if err := e.h.VerificationAIDigitRelease(context.Background(), verification.ReferenceTypeCall, e.id, ts); err != nil {
		e.t.Fatalf("release: %v", err)
	}
}

func (e *aiWaitEnv) expect(got, want verification.DigitResult) {
	e.t.Helper()
	if got != want {
		e.t.Errorf("result: %s, expected: %s", got, want)
	}
}

// One input of a call is handled at a time.
func Test_VerificationAI_oneInputAtATime(t *testing.T) {
	contact := &verification.AISession{Method: verification.MethodSMS, Phase: verification.AIPhaseContact}
	code := &verification.AISession{Method: verification.MethodSMS, Phase: verification.AIPhaseCode, CodeLength: 2}

	t.Run("a second '#' does not start a second wait", func(t *testing.T) {
		e := newAIWaitEnv(t, contact)
		e.expect(e.add(10, "#"), verification.DigitResultReady)
		e.expect(e.add(11, "#"), verification.DigitResultAdded)
		if res := e.claim(10); res != "#" {
			t.Errorf("claim: %q", res)
		}
		// still being handled.
		e.expect(e.add(12, "#"), verification.DigitResultAdded)
		e.release(10)
		e.expect(e.add(13, "#"), verification.DigitResultReady)
	})

	t.Run("digits past the code length do not start a second wait", func(t *testing.T) {
		e := newAIWaitEnv(t, code)
		e.expect(e.add(10, "1"), verification.DigitResultAdded)
		e.expect(e.add(11, "2"), verification.DigitResultReady)
		e.expect(e.add(12, "3"), verification.DigitResultAdded)
		e.expect(e.add(13, "4"), verification.DigitResultAdded)
		if res := e.claim(11); res != "12" {
			t.Errorf("claim: %q", res)
		}
	})

	t.Run("a wait that is never claimed expires", func(t *testing.T) {
		e := newAIWaitEnv(t, contact)
		e.expect(e.add(10, "#"), verification.DigitResultReady)
		e.mr.FastForward(aiWaitSettleTTL - time.Millisecond)
		e.expect(e.add(11, "#"), verification.DigitResultAdded)
		e.mr.FastForward(time.Millisecond)
		e.expect(e.add(12, "#"), verification.DigitResultReady)
	})

	t.Run("a handling that is never released expires", func(t *testing.T) {
		e := newAIWaitEnv(t, contact)
		e.expect(e.add(10, "#"), verification.DigitResultReady)
		if res := e.claim(10); res != "#" {
			t.Errorf("claim: %q", res)
		}
		e.mr.FastForward(aiWaitHandleTTL - time.Millisecond)
		e.expect(e.add(11, "#"), verification.DigitResultAdded)
		e.mr.FastForward(time.Millisecond)
		e.expect(e.add(12, "#"), verification.DigitResultReady)
	})

	t.Run("a claim without an input frees the wait", func(t *testing.T) {
		e := newAIWaitEnv(t, contact)
		e.expect(e.add(10, "#"), verification.DigitResultReady)
		e.expect(e.add(11, "*"), verification.DigitResultAdded)
		if res := e.claim(10); res != "" {
			t.Errorf("claim: %q", res)
		}
		e.expect(e.add(12, "#"), verification.DigitResultReady)
	})

	t.Run("the wait of another key is left alone", func(t *testing.T) {
		e := newAIWaitEnv(t, contact)
		e.expect(e.add(10, "#"), verification.DigitResultReady)
		e.mr.FastForward(aiWaitSettleTTL)
		e.expect(e.add(20, "#"), verification.DigitResultReady)
		// the first one is late: it takes nothing and frees nothing.
		if res := e.claim(10); res != "" {
			t.Errorf("late claim: %q", res)
		}
		e.release(10)
		e.expect(e.add(21, "#"), verification.DigitResultAdded)
		if res := e.claim(20); res != "##" {
			t.Errorf("claim: %q", res)
		}
	})
}

// A dead instance blocks a call for some seconds only, and a handling is kept longer than the 10 second request
// of the caller.
func Test_aiWaitTTL(t *testing.T) {
	if aiWaitSettleTTL > 5*time.Second {
		t.Errorf("settle ttl: %s", aiWaitSettleTTL)
	}
	if aiWaitHandleTTL <= 10*time.Second || aiWaitHandleTTL > 15*time.Second {
		t.Errorf("handle ttl: %s", aiWaitHandleTTL)
	}
}

// A write that keeps the life of the session does not extend it and does not bring back an expired one.
func Test_VerificationAISessionSet_keepTTL(t *testing.T) {
	ctx := context.Background()
	e := newAIWaitEnv(t, &verification.AISession{Method: verification.MethodSMS, Phase: verification.AIPhaseContact})
	key := aiSessionKey(verification.ReferenceTypeCall, e.id)

	e.mr.FastForward(time.Minute)
	e.set(&verification.AISession{Method: verification.MethodSMS, Phase: verification.AIPhaseContact, InvalidCount: 2, KeepTTL: true})
	if ttl := e.mr.TTL(key); ttl != aiSessionTTL-time.Minute {
		t.Errorf("ttl: %s", ttl)
	}
	e.add(10, "1")
	s, err := e.h.VerificationAISessionGet(ctx, verification.ReferenceTypeCall, e.id)
	if err != nil || s.InvalidCount != 2 || s.LastKeyAt == 0 {
		t.Errorf("session: %+v, %v", s, err)
	}

	e.mr.FastForward(aiSessionTTL)
	e.set(&verification.AISession{Method: verification.MethodSMS, Phase: verification.AIPhaseContact, KeepTTL: true})
	if e.mr.Exists(key) {
		t.Errorf("an expired session must stay expired")
	}
}

func Test_VerificationAIDigitRelease_storeFailure(t *testing.T) {
	e := newAIWaitEnv(t, &verification.AISession{Phase: verification.AIPhaseContact})
	e.mr.SetError("broken")
	if err := e.h.VerificationAIDigitRelease(context.Background(), verification.ReferenceTypeCall, e.id, 1); err == nil {
		t.Errorf("release")
	}
}
