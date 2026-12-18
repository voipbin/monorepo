package cachehandler

import (
	"context"
	"fmt"
	"testing"
	"time"

	"monorepo/bin-flow-manager/models/verification"
)

// issueNth reserves the nth issue of the conversation (each with its own number, so the limits of a number do not
// answer) after the cooldown of the one before.
func testVerifyIssueNth(t *testing.T, h *handler, mrFastForward func(time.Duration), n int, lim, attempts int) *verification.Reserved {
	t.Helper()

	p := testVerifyParams("123456", fmt.Sprintf("issue-%d", n), testVerifyNow.Add(time.Duration(n)*time.Minute))
	p.Phone = fmt.Sprintf("+1555010%04d", n)
	p.ConversationLimit = lim
	p.MaxAttempts = attempts

	mrFastForward(verification.Cooldown + time.Second)
	res, err := h.VerificationReserve(context.Background(), p)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	return res
}

func Test_VerificationReserve_loweredLimits(t *testing.T) {
	tests := []struct {
		name           string
		limit          int
		attempts       int
		expectIssues   int // the issues that are accepted
		expectAttempts string
	}{
		{"default limits", 0, 0, verification.ConversationMax, "3"},
		{"lowered to 1 issue and 1 attempt", 1, 1, 1, "1"},
		{"lowered to 2 issues and 2 attempts", 2, 2, 2, "2"},
		{"a higher value is cut to the constant", 99, 9, verification.ConversationMax, "3"},
		{"a negative value is the constant", -3, -1, verification.ConversationMax, "3"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mr := newTestHandler(t)

			for n := 1; n <= tt.expectIssues; n++ {
				res := testVerifyIssueNth(t, h, mr.FastForward, n, tt.limit, tt.attempts)
				if res.Result != verification.ReserveOK {
					t.Fatalf("Wrong match. issue %d expect: ok, got: %+v", n, res)
				}
			}

			res := testVerifyIssueNth(t, h, mr.FastForward, tt.expectIssues+1, tt.limit, tt.attempts)
			if res.Result != verification.ReserveRateLimited || res.Detail != "conversation" {
				t.Errorf("Wrong match. expect: rate_limited conversation, got: %+v", res)
			}

			if got := mr.HGet(verifyStateKey(testVerifyConversationID), "attempts"); got != tt.expectAttempts {
				t.Errorf("Wrong match. attempts expect: %s, got: %s", tt.expectAttempts, got)
			}

			pg, err := h.VerificationProgressGet(context.Background(), testVerifyConversationID, testVerifyNow.Add(time.Duration(tt.expectIssues)*time.Minute))
			if err != nil || pg.ConversationIssues != tt.expectIssues {
				t.Errorf("Wrong match. issues expect: %d, got: %+v, %v", tt.expectIssues, pg, err)
			}
		})
	}
}

// the wrong codes are counted down from the lowered value, in the same script as the comparison.
func Test_VerificationReserve_attemptsLowered(t *testing.T) {
	h, _ := newTestHandler(t)
	ctx := context.Background()

	p := testVerifyParams("123456", "issue-1", testVerifyNow)
	p.MaxAttempts = 1
	testVerifyReserveOK(t, h, p)

	res, err := h.VerificationVerify(ctx, testVerifyConversationID, "000000", true, testVerifyNow)
	if err != nil || res.Result != verification.ResultLocked {
		t.Errorf("Wrong match. expect: locked, got: %+v, %v", res, err)
	}
}

// a refund (a send that was refused for a reason of the customer configuration) gives the issue back, so the
// lowered limit does not count it.
func Test_VerificationReserve_refundUnderLoweredLimit(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()

	p := testVerifyParams("123456", "issue-1", testVerifyNow)
	p.ConversationLimit = 1
	testVerifyReserveOK(t, h, p)

	if ok, err := h.VerificationCancel(ctx, p, true); err != nil || !ok {
		t.Fatalf("Wrong match. expect: cancelled, got: %v, %v", ok, err)
	}

	p2 := testVerifyParams("654321", "issue-2", testVerifyNow)
	p2.ConversationLimit = 1
	testVerifyReserveOK(t, h, p2)

	// without a refund the issue stays counted
	if ok, err := h.VerificationCancel(ctx, p2, false); err != nil || !ok {
		t.Fatalf("Wrong match. expect: cancelled, got: %v, %v", ok, err)
	}
	mr.FastForward(verification.Cooldown + time.Second)
	res, err := h.VerificationReserve(ctx, testVerifyParams("111111", "issue-3", testVerifyNow))
	if err != nil || res.Result != verification.ReserveOK {
		t.Fatalf("Wrong match. the default limit is not reached yet, got: %+v, %v", res, err)
	}

	p4 := testVerifyParams("222222", "issue-4", testVerifyNow)
	p4.ConversationLimit = 1
	mr.FastForward(verification.Cooldown + time.Second)
	res, err = h.VerificationReserve(ctx, p4)
	if err != nil || res.Result != verification.ReserveRateLimited || res.Detail != "conversation" {
		t.Errorf("Wrong match. expect: rate_limited conversation, got: %+v, %v", res, err)
	}
}

func Test_VerificationProgressGet(t *testing.T) {
	ctx := context.Background()

	t.Run("none and no counter", func(t *testing.T) {
		h, _ := newTestHandler(t)

		pg, err := h.VerificationProgressGet(ctx, testVerifyConversationID, testVerifyNow)
		if err != nil || pg.State != verification.StateNone || pg.ConversationIssues != 0 || pg.PendingPhone != "" {
			t.Errorf("Wrong match. got: %+v, %v", pg, err)
		}
	})

	t.Run("pending has the number and the issue count", func(t *testing.T) {
		h, _ := newTestHandler(t)

		p := testVerifyParams("123456", "issue-1", testVerifyNow)
		testVerifyReserveOK(t, h, p)

		pg, err := h.VerificationProgressGet(ctx, testVerifyConversationID, testVerifyNow)
		if err != nil || pg.State != verification.StatePending || pg.PendingPhone != p.Phone || pg.PhoneNumber != "" || pg.ConversationIssues != 1 || !pg.ExpireAt.Equal(testVerifyNow.Add(verification.CodeTTL)) {
			t.Errorf("Wrong match. got: %+v, %v", pg, err)
		}

		// the status of the same state does not carry the number of a pending code
		st, errSt := h.VerificationStatusGet(ctx, testVerifyConversationID, testVerifyNow)
		if errSt != nil || st.PhoneNumber != "" {
			t.Errorf("Wrong match. got: %+v, %v", st, errSt)
		}
	})

	t.Run("an expired pending is pending with the mark, the status keeps none, the counter stays", func(t *testing.T) {
		h, _ := newTestHandler(t)
		p := testVerifyParams("123456", "issue-1", testVerifyNow)
		testVerifyReserveOK(t, h, p)

		later := testVerifyNow.Add(verification.CodeTTL + time.Second)
		pg, err := h.VerificationProgressGet(ctx, testVerifyConversationID, later)
		if err != nil || pg.State != verification.StatePending || !pg.Expired || pg.PendingPhone != p.Phone || pg.ConversationIssues != 1 {
			t.Errorf("Wrong match. got: %+v, %v", pg, err)
		}

		// the status of the atomic actions is unchanged
		st, errSt := h.VerificationStatusGet(ctx, testVerifyConversationID, later)
		if errSt != nil || st.State != verification.StateNone {
			t.Errorf("Wrong match. got: %+v, %v", st, errSt)
		}

		// a code that did not expire has no mark
		pg, err = h.VerificationProgressGet(ctx, testVerifyConversationID, testVerifyNow)
		if err != nil || pg.Expired {
			t.Errorf("Wrong match. got: %+v, %v", pg, err)
		}
	})

	t.Run("verified has the verified number", func(t *testing.T) {
		h, _ := newTestHandler(t)
		p := testVerifyParams("123456", "issue-1", testVerifyNow)
		testVerifyReserveOK(t, h, p)
		if res, err := h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, testVerifyNow); err != nil || res.Result != verification.ResultSuccess {
			t.Fatalf("Wrong match. got: %+v, %v", res, err)
		}

		pg, err := h.VerificationProgressGet(ctx, testVerifyConversationID, testVerifyNow)
		if err != nil || pg.State != verification.StateVerified || pg.PhoneNumber != p.Phone || pg.PendingPhone != "" {
			t.Errorf("Wrong match. got: %+v, %v", pg, err)
		}
	})
}
