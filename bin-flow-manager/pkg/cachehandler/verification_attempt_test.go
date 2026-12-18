package cachehandler

import (
	"context"
	"sync"
	"testing"
	"time"

	"monorepo/bin-flow-manager/models/verification"
)

func Test_VerificationAttempt(t *testing.T) {
	ctx := context.Background()

	t.Run("none", func(t *testing.T) {
		h, _ := newTestHandler(t)
		res, err := h.VerificationAttempt(ctx, testVerifyConversationID, "123456", 1, testVerifyNow)
		if err != nil || res.Result != verification.ResultNone {
			t.Errorf("Wrong match. got: %+v, %v", res, err)
		}
	})

	t.Run("success", func(t *testing.T) {
		h, _ := newTestHandler(t)
		p := testVerifyParams("123456", "issue-1", testVerifyNow)
		testVerifyReserveOK(t, h, p)

		res, err := h.VerificationAttempt(ctx, testVerifyConversationID, "123456", 1, testVerifyNow)
		if err != nil || res.Result != verification.ResultSuccess || res.PhoneNumber != p.Phone || res.RemainingAttempts != verification.MaxAttempts {
			t.Fatalf("Wrong match. got: %+v, %v", res, err)
		}

		res, err = h.VerificationAttempt(ctx, testVerifyConversationID, "000000", 1, testVerifyNow)
		if err != nil || res.Result != verification.ResultAlreadyVerified {
			t.Errorf("Wrong match. got: %+v, %v", res, err)
		}
	})

	t.Run("every input that is not the code is a wrong attempt", func(t *testing.T) {
		h, _ := newTestHandler(t)
		testVerifyReserveOK(t, h, testVerifyParams("123456", "issue-1", testVerifyNow))

		// a text that is not a code shape arrives as an empty code; a code of another length is a wrong code
		res, err := h.VerificationAttempt(ctx, testVerifyConversationID, "", 1, testVerifyNow)
		if err != nil || res.Result != verification.ResultMismatch || res.RemainingAttempts != 2 {
			t.Fatalf("Wrong match. got: %+v, %v", res, err)
		}
		res, err = h.VerificationAttempt(ctx, testVerifyConversationID, "1234", 1, testVerifyNow)
		if err != nil || res.Result != verification.ResultMismatch || res.RemainingAttempts != 1 {
			t.Fatalf("Wrong match. got: %+v, %v", res, err)
		}
	})

	t.Run("locked leaves a send, locked_final does not", func(t *testing.T) {
		h, mr := newTestHandler(t)
		p := testVerifyParams("123456", "issue-1", testVerifyNow)
		p.MaxAttempts = 1
		testVerifyReserveOK(t, h, p)

		// one issue so far; the conversation may have 2
		res, err := h.VerificationAttempt(ctx, testVerifyConversationID, "", 2, testVerifyNow)
		if err != nil || res.Result != verification.ResultLocked {
			t.Fatalf("Wrong match. got: %+v, %v", res, err)
		}
		if mr.Exists(verifyStateKey(testVerifyConversationID)) {
			t.Errorf("Wrong match. the locked state is removed")
		}

		mr.FastForward(verification.Cooldown + time.Second)
		p2 := testVerifyParams("654321", "issue-2", testVerifyNow)
		p2.MaxAttempts = 1
		testVerifyReserveOK(t, h, p2)

		res, err = h.VerificationAttempt(ctx, testVerifyConversationID, "", 2, testVerifyNow)
		if err != nil || res.Result != verification.ResultLockedFinal {
			t.Errorf("Wrong match. got: %+v, %v", res, err)
		}
	})

	t.Run("expired keeps the state and removes the code only", func(t *testing.T) {
		h, mr := newTestHandler(t)
		p := testVerifyParams("123456", "issue-1", testVerifyNow)
		p.CodeTimeout = 10 * time.Second
		p.KeepExpired = verification.ConversationTTL
		testVerifyReserveOK(t, h, p)

		later := testVerifyNow.Add(11 * time.Second)
		for i := 0; i < 2; i++ {
			res, err := h.VerificationAttempt(ctx, testVerifyConversationID, "123456", 1, later)
			if err != nil || res.Result != verification.ResultExpired {
				t.Fatalf("Wrong match. got: %+v, %v", res, err)
			}
		}
		if mr.HGet(verifyStateKey(testVerifyConversationID), "code") != "" || mr.HGet(verifyStateKey(testVerifyConversationID), "phone") != p.Phone {
			t.Errorf("Wrong match. the code is removed and the number stays")
		}
		if ttl := mr.TTL(verifyStateKey(testVerifyConversationID)); ttl < 23*time.Hour {
			t.Errorf("Wrong match. the state outlives the code for the keep time, got: %v", ttl)
		}
	})
}

func Test_VerificationReserve_codeTimeout(t *testing.T) {
	h, mr := newTestHandler(t)

	p := testVerifyParams("123456", "issue-1", testVerifyNow)
	p.CodeTimeout = 120 * time.Second
	testVerifyReserveOK(t, h, p)

	pg, err := h.VerificationProgressGet(context.Background(), testVerifyConversationID, testVerifyNow)
	if err != nil || !pg.ExpireAt.Equal(testVerifyNow.Add(120*time.Second)) {
		t.Errorf("Wrong match. got: %+v, %v", pg, err)
	}
	if ttl := mr.TTL(verifyStateKey(testVerifyConversationID)); ttl != 120*time.Second+verification.StateGrace {
		t.Errorf("Wrong match. expect: %v, got: %v", 120*time.Second+verification.StateGrace, ttl)
	}
}

func Test_VerificationFail(t *testing.T) {
	ctx := context.Background()

	t.Run("flag is kept and checked first by the reserve", func(t *testing.T) {
		h, mr := newTestHandler(t)
		testVerifyReserveOK(t, h, testVerifyParams("123456", "issue-1", testVerifyNow))

		ok, err := h.VerificationFail(ctx, testVerifyConversationID, "retries_exhausted", true)
		if err != nil || !ok {
			t.Fatalf("Wrong match. got: %v, %v", ok, err)
		}
		if mr.Exists(verifyStateKey(testVerifyConversationID)) {
			t.Errorf("Wrong match. the state is dropped")
		}
		if got, err := h.VerificationFailureGet(ctx, testVerifyConversationID); err != nil || got != "retries_exhausted" {
			t.Errorf("Wrong match. got: %q, %v", got, err)
		}
		if ttl := mr.TTL(verifyFailedKey(testVerifyConversationID)); ttl != verification.ConversationTTL {
			t.Errorf("Wrong match. got: %v", ttl)
		}

		// the cooldown and the counter are not what answers; the flag is
		res, err := h.VerificationReserve(ctx, testVerifyParams("654321", "issue-2", testVerifyNow))
		if err != nil || res.Result != verification.ReserveFailed || res.Detail != "retries_exhausted" {
			t.Errorf("Wrong match. got: %+v, %v", res, err)
		}
	})

	t.Run("a verified state is not overwritten", func(t *testing.T) {
		h, _ := newTestHandler(t)
		testVerifyReserveOK(t, h, testVerifyParams("123456", "issue-1", testVerifyNow))
		if res, err := h.VerificationAttempt(ctx, testVerifyConversationID, "123456", 1, testVerifyNow); err != nil || res.Result != verification.ResultSuccess {
			t.Fatalf("Wrong match. got: %+v, %v", res, err)
		}

		ok, err := h.VerificationFail(ctx, testVerifyConversationID, "internal", true)
		if err != nil || ok {
			t.Errorf("Wrong match. got: %v, %v", ok, err)
		}
		if got, _ := h.VerificationFailureGet(ctx, testVerifyConversationID); got != "" {
			t.Errorf("Wrong match. no flag is written, got: %q", got)
		}
		st, err := h.VerificationStatusGet(ctx, testVerifyConversationID, testVerifyNow)
		if err != nil || st.State != verification.StateVerified {
			t.Errorf("Wrong match. got: %+v, %v", st, err)
		}
	})

	t.Run("the first reason stays", func(t *testing.T) {
		h, _ := newTestHandler(t)
		if ok, err := h.VerificationFail(ctx, testVerifyConversationID, "retries_exhausted", true); err != nil || !ok {
			t.Fatalf("Wrong match. got: %v, %v", ok, err)
		}
		if ok, err := h.VerificationFail(ctx, testVerifyConversationID, "internal", true); err != nil || !ok {
			t.Fatalf("Wrong match. got: %v, %v", ok, err)
		}
		if got, _ := h.VerificationFailureGet(ctx, testVerifyConversationID); got != "retries_exhausted" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("without drop the state stays", func(t *testing.T) {
		h, mr := newTestHandler(t)
		testVerifyReserveOK(t, h, testVerifyParams("123456", "issue-1", testVerifyNow))
		if ok, err := h.VerificationFail(ctx, testVerifyConversationID, "internal", false); err != nil || !ok {
			t.Fatalf("Wrong match. got: %v, %v", ok, err)
		}
		if !mr.Exists(verifyStateKey(testVerifyConversationID)) {
			t.Errorf("Wrong match. the state stays")
		}
	})

	t.Run("no flag", func(t *testing.T) {
		h, _ := newTestHandler(t)
		if got, err := h.VerificationFailureGet(ctx, testVerifyConversationID); err != nil || got != "" {
			t.Errorf("Wrong match. got: %q, %v", got, err)
		}
	})
}

// the cancel script keeps its 6 keys; the failure flag is the 8th key of the reserve only.
func Test_verifyFailedKey(t *testing.T) {
	if got := verifyFailedKey(testVerifyConversationID); got != "verify:failed:"+testVerifyConversationID.String() {
		t.Errorf("Wrong match. got: %s", got)
	}
	if n := len(verifyReserveKeys(testVerifyParams("1", "i", testVerifyNow))); n != 7 {
		t.Errorf("Wrong match. expect: 7, got: %d", n)
	}
}

// the state is consumed once under concurrent attempts: with 20 messages and 3 attempts, exactly the attempts that
// the state allows are wrong, one is locked and the others find no state.
func Test_VerificationAttempt_concurrent(t *testing.T) {
	h, _ := newTestHandler(t)
	ctx := context.Background()
	testVerifyReserveOK(t, h, testVerifyParams("123456", "issue-1", testVerifyNow))

	const n = 20
	var wg sync.WaitGroup
	results := make(chan verification.VerifyResult, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := h.VerificationAttempt(ctx, testVerifyConversationID, "", 1, testVerifyNow)
			if err != nil {
				t.Errorf("Wrong match. got: %v", err)
				return
			}
			results <- res.Result
		}()
	}
	wg.Wait()
	close(results)

	count := map[verification.VerifyResult]int{}
	for r := range results {
		count[r]++
	}
	if count[verification.ResultMismatch] != verification.MaxAttempts-1 || count[verification.ResultLockedFinal] != 1 || count[verification.ResultNone] != n-verification.MaxAttempts {
		t.Errorf("Wrong match. got: %v", count)
	}
}
