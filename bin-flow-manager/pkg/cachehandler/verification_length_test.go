package cachehandler

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"monorepo/bin-flow-manager/models/verification"
)

// The length of the issued code is the length of the stored code: the check takes a text of that length only. Another
// length is invalid_format and does not use an attempt, as a text that is not a code (the Go side sends the text only
// when it is 4 to 8 digits).

func testVerifyCodeOf(length int) string {
	return "0713592468"[:length] // keeps a leading zero
}

func Test_VerificationVerify_codeLengths(t *testing.T) {
	ctx := context.Background()
	now := testVerifyNow.Add(time.Second)

	for length := verification.CodeLengthMin; length <= verification.CodeLengthMax; length++ {
		code := testVerifyCodeOf(length)

		t.Run(fmt.Sprintf("%d digits, the right code", length), func(t *testing.T) {
			h, _ := newTestHandler(t)
			testVerifyReserveOK(t, h, testVerifyParams(code, "a", testVerifyNow))

			res, err := h.VerificationVerify(ctx, testVerifyConversationID, code, true, now)
			if err != nil || res.Result != verification.ResultSuccess || res.PhoneNumber != "+15550100001" {
				t.Errorf("Wrong match. got: %+v, %v", res, err)
			}
		})

		t.Run(fmt.Sprintf("%d digits, the same length that differs is a mismatch", length), func(t *testing.T) {
			h, _ := newTestHandler(t)
			testVerifyReserveOK(t, h, testVerifyParams(code, "a", testVerifyNow))

			wrong := fmt.Sprintf("%0*d", length, 1)
			res, err := h.VerificationVerify(ctx, testVerifyConversationID, wrong, true, now)
			if err != nil || res.Result != verification.ResultMismatch || res.RemainingAttempts != 2 {
				t.Errorf("Wrong match. got: %+v, %v", res, err)
			}
		})

		for other := verification.CodeLengthMin; other <= verification.CodeLengthMax; other++ {
			if other == length {
				continue
			}

			t.Run(fmt.Sprintf("%d digits issued, %d digits entered is invalid_format and uses no attempt", length, other), func(t *testing.T) {
				h, mr := newTestHandler(t)
				testVerifyReserveOK(t, h, testVerifyParams(code, "a", testVerifyNow))

				text := fmt.Sprintf("%0*d", other, 9)
				for i := 0; i < 5; i++ { // more than the attempts: nothing is used, nothing locks
					res, err := h.VerificationVerify(ctx, testVerifyConversationID, text, true, now)
					if err != nil || res.Result != verification.ResultInvalidFormat || res.RemainingAttempts != verification.MaxAttempts {
						t.Fatalf("Wrong match. got: %+v, %v", res, err)
					}
				}
				if got := mr.HGet(verifyStateKey(testVerifyConversationID), "attempts"); got != "3" {
					t.Errorf("Wrong match. expect: 3 attempts, got: %s", got)
				}

				// the code still works
				res, _ := h.VerificationVerify(ctx, testVerifyConversationID, code, true, now)
				if res.Result != verification.ResultSuccess {
					t.Errorf("Wrong match. expect: success, got: %+v", res)
				}
			})
		}
	}
}

// With one attempt left a text of another length does not lock the code; a wrong code of the same length does.
func Test_VerificationVerify_lastAttemptAndOtherLength(t *testing.T) {
	h, _ := newTestHandler(t)
	ctx := context.Background()
	now := testVerifyNow.Add(time.Second)
	testVerifyReserveOK(t, h, testVerifyParams("0042", "a", testVerifyNow))

	for _, want := range []verification.VerifyResult{verification.ResultMismatch, verification.ResultMismatch} {
		if res, _ := h.VerificationVerify(ctx, testVerifyConversationID, "9999", true, now); res.Result != want {
			t.Fatalf("Wrong match. expect: %s, got: %+v", want, res)
		}
	}

	res, _ := h.VerificationVerify(ctx, testVerifyConversationID, "999999", true, now)
	if res.Result != verification.ResultInvalidFormat || res.RemainingAttempts != 1 {
		t.Errorf("Wrong match. expect: invalid_format with 1 attempt, got: %+v", res)
	}
	res, _ = h.VerificationVerify(ctx, testVerifyConversationID, "9999", true, now)
	if res.Result != verification.ResultLocked {
		t.Errorf("Wrong match. expect: locked, got: %+v", res)
	}
}

// A state that the previous version wrote (a 6 digit code, no other field of this change) is checked as 6 digits.
func Test_VerificationVerify_legacyState(t *testing.T) {
	ctx := context.Background()
	now := testVerifyNow.Add(time.Second)

	newLegacy := func(t *testing.T) (*handler, string) {
		h, mr := newTestHandler(t)
		key := verifyStateKey(testVerifyConversationID)
		mr.HSet(key, "state", "pending", "phone", "+15550100001", "code", "123456", "attempts", "3", "issue_id", "legacy",
			"issued_ms", fmt.Sprint(testVerifyNow.UnixMilli()), "expire_ms", fmt.Sprint(testVerifyNow.Add(verification.CodeTTL).UnixMilli()))
		mr.SetTTL(key, verification.CodeTTL+verification.StateGrace)
		return h, key
	}

	t.Run("6 digits, right", func(t *testing.T) {
		h, _ := newLegacy(t)
		res, err := h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, now)
		if err != nil || res.Result != verification.ResultSuccess || res.PhoneNumber != "+15550100001" {
			t.Errorf("Wrong match. got: %+v, %v", res, err)
		}
	})
	t.Run("6 digits, wrong", func(t *testing.T) {
		h, _ := newLegacy(t)
		res, _ := h.VerificationVerify(ctx, testVerifyConversationID, "000000", true, now)
		if res.Result != verification.ResultMismatch || res.RemainingAttempts != 2 {
			t.Errorf("Wrong match. got: %+v", res)
		}
	})
	for _, text := range []string{"1234", "12345", "1234567", "12345678"} {
		t.Run(text+" is another length", func(t *testing.T) {
			h, key := newLegacy(t)
			res, _ := h.VerificationVerify(ctx, testVerifyConversationID, text, true, now)
			if res.Result != verification.ResultInvalidFormat || res.RemainingAttempts != 3 {
				t.Errorf("Wrong match. got: %+v", res)
			}
			_ = key
		})
	}
}

// A pending hash that has no code (a state that is not written by the scripts) never matches and never makes the
// script fail.
func Test_VerificationVerify_noCodeField(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()
	key := verifyStateKey(testVerifyConversationID)
	mr.HSet(key, "state", "pending", "phone", "+15550100001", "attempts", "3", "issue_id", "x",
		"expire_ms", fmt.Sprint(testVerifyNow.Add(verification.CodeTTL).UnixMilli()))

	for _, code := range []string{"1234", "123456", "12345678"} {
		res, err := h.VerificationVerify(ctx, testVerifyConversationID, code, true, testVerifyNow.Add(time.Second))
		if err != nil || res.Result != verification.ResultInvalidFormat || res.RemainingAttempts != 3 {
			t.Errorf("Wrong match. code: %s, got: %+v, %v", code, res, err)
		}
	}
	if got := mr.HGet(key, "attempts"); got != "3" {
		t.Errorf("Wrong match. expect: 3, got: %s", got)
	}
}

// The checks that come before the format check keep their order for every length.
func Test_VerificationVerify_orderOfChecks(t *testing.T) {
	ctx := context.Background()

	t.Run("none comes first", func(t *testing.T) {
		h, _ := newTestHandler(t)
		res, _ := h.VerificationVerify(ctx, testVerifyConversationID, "1234", true, testVerifyNow)
		if res.Result != verification.ResultNone {
			t.Errorf("Wrong match. got: %+v", res)
		}
	})
	t.Run("expired comes before the length", func(t *testing.T) {
		h, _ := newTestHandler(t)
		testVerifyReserveOK(t, h, testVerifyParams("0042", "a", testVerifyNow))
		res, _ := h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, testVerifyNow.Add(verification.CodeTTL))
		if res.Result != verification.ResultExpired {
			t.Errorf("Wrong match. got: %+v", res)
		}
	})
	t.Run("already verified comes before the length", func(t *testing.T) {
		h, _ := newTestHandler(t)
		testVerifyReserveOK(t, h, testVerifyParams("0042", "a", testVerifyNow))
		if res, _ := h.VerificationVerify(ctx, testVerifyConversationID, "0042", true, testVerifyNow.Add(time.Second)); res.Result != verification.ResultSuccess {
			t.Fatalf("Wrong match. got: %+v", res)
		}
		res, _ := h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, testVerifyNow.Add(2*time.Second))
		if res.Result != verification.ResultAlreadyVerified {
			t.Errorf("Wrong match. got: %+v", res)
		}
	})
}

// Concurrent checks of a 4 and an 8 digit code. n wrong codes of the issued length and m texts of another length at the
// same time use exactly the attempts of the wrong codes; one right code wins once.
func Test_Verification_concurrentMixedLengths(t *testing.T) {
	for _, length := range []int{4, 8} {
		t.Run(fmt.Sprintf("%d digits", length), func(t *testing.T) {
			h, _ := newTestHandler(t)
			ctx := context.Background()
			testVerifyReserveOK(t, h, testVerifyParams(testVerifyCodeOf(length), "a", testVerifyNow))

			const n, m = 10, 10
			wrong := fmt.Sprintf("%0*d", length, 1)
			other := "123456"
			if length == 6 {
				other = "1234"
			}

			var wg sync.WaitGroup
			results := make(chan verification.VerifyResult, n+m)
			for i := 0; i < n+m; i++ {
				text := wrong
				if i%2 == 1 {
					text = other
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					res, err := h.VerificationVerify(ctx, testVerifyConversationID, text, true, testVerifyNow.Add(time.Second))
					if err != nil {
						t.Errorf("Wrong match. expect: ok, got: %v", err)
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

			// the texts of another length never use an attempt (their result is invalid_format, or none after the lock);
			// the wrong codes use at most 3: 2 mismatch then 1 locked, the rest none.
			if count[verification.ResultMismatch] != 2 || count[verification.ResultLocked] != 1 {
				t.Errorf("Wrong match. expect: 2 mismatch and 1 locked, got: %v", count)
			}
			if got := count[verification.ResultMismatch] + count[verification.ResultLocked] + count[verification.ResultInvalidFormat] + count[verification.ResultNone]; got != n+m {
				t.Errorf("Wrong match. expect: %d results, got: %v", n+m, count)
			}
		})
	}
}

func Test_Verification_concurrentRightCodeLengths(t *testing.T) {
	for _, length := range []int{4, 8} {
		t.Run(fmt.Sprintf("%d digits", length), func(t *testing.T) {
			h, _ := newTestHandler(t)
			ctx := context.Background()
			code := testVerifyCodeOf(length)
			testVerifyReserveOK(t, h, testVerifyParams(code, "a", testVerifyNow))

			const n = 8
			var wg sync.WaitGroup
			results := make(chan verification.VerifyResult, n)
			for i := 0; i < n; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					res, err := h.VerificationVerify(ctx, testVerifyConversationID, code, true, testVerifyNow.Add(time.Second))
					if err != nil {
						t.Errorf("Wrong match. expect: ok, got: %v", err)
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
			if count[verification.ResultSuccess] != 1 || count[verification.ResultAlreadyVerified] != n-1 {
				t.Errorf("Wrong match. expect: exactly one success, got: %v", count)
			}
		})
	}
}
