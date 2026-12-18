package cachehandler

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/verification"
)

// The concurrency tests below run against miniredis, which runs a lua script at a time. They prove
// the logic of the scripts under concurrent callers. The atomicity itself comes from redis running
// one script at a time on a node.

var (
	testVerifyConversationID = uuid.FromStringOrNil("11111111-0000-11f0-8000-000000000001")
	testVerifyCustomerID     = uuid.FromStringOrNil("11111111-0000-11f0-8000-000000000002")
	testVerifyWidgetID       = uuid.FromStringOrNil("11111111-0000-11f0-8000-000000000003")
	testVerifyNow            = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
)

func testVerifyParams(code string, issueID string, now time.Time) *verification.ReserveParams {
	return &verification.ReserveParams{
		ConversationID: testVerifyConversationID,
		CustomerID:     testVerifyCustomerID,
		WidgetID:       testVerifyWidgetID,
		Phone:          "+15550100001",
		Code:           code,
		IssueID:        issueID,
		Now:            now,
	}
}

func testVerifyReserveOK(t *testing.T, h *handler, p *verification.ReserveParams) {
	t.Helper()

	res, err := h.VerificationReserve(context.Background(), p)
	if err != nil || res.Result != verification.ReserveOK {
		t.Fatalf("Wrong match. expect: ok, got: %v, %v", res, err)
	}
}

func Test_VerificationReserve_pending(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()

	p := testVerifyParams("123456", "issue-1", testVerifyNow)
	testVerifyReserveOK(t, h, p)

	st, err := h.VerificationStatusGet(ctx, testVerifyConversationID, testVerifyNow)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if st.State != verification.StatePending || !st.ExpireAt.Equal(testVerifyNow.Add(verification.CodeTTL)) || st.PhoneNumber != "" {
		t.Errorf("Wrong match. got: %+v", st)
	}

	// the state outlives the code by the grace; the counters have their own life.
	ttl := mr.TTL(verifyStateKey(testVerifyConversationID))
	if ttl != verification.CodeTTL+verification.StateGrace {
		t.Errorf("Wrong match. expect: %v, got: %v", verification.CodeTTL+verification.StateGrace, ttl)
	}
	if got := mr.TTL(verifyReserveKeys(p)[1]); got != verification.Cooldown {
		t.Errorf("Wrong match. cooldown ttl expect: %v, got: %v", verification.Cooldown, got)
	}
}

func Test_VerificationReserve_limits(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name string

		// prepare runs against a fresh store and returns the params of the call under test.
		prepare func(t *testing.T, h *handler, mr *miniredis.Miniredis) *verification.ReserveParams

		expectResult verification.ReserveResult
		expectDetail string
	}{
		{
			name: "cooldown",
			prepare: func(t *testing.T, h *handler, mr *miniredis.Miniredis) *verification.ReserveParams {
				testVerifyReserveOK(t, h, testVerifyParams("111111", "a", testVerifyNow))
				return testVerifyParams("222222", "b", testVerifyNow.Add(verification.Cooldown/2))
			},
			expectResult: verification.ReserveRateLimited,
			expectDetail: "cooldown",
		},
		{
			name: "conversation count",
			prepare: func(t *testing.T, h *handler, mr *miniredis.Miniredis) *verification.ReserveParams {
				for i := 0; i < verification.ConversationMax; i++ {
					// the cooldown is a redis ttl, so the clock of the store moves with it
					if i > 0 {
						mr.FastForward(time.Minute)
					}
					// a different number each time keeps the number limits out of the way
					p := testVerifyParams("111111", fmt.Sprintf("a%d", i), testVerifyNow.Add(time.Duration(i)*time.Minute))
					p.Phone = fmt.Sprintf("+1555010%04d", i)
					testVerifyReserveOK(t, h, p)
				}
				mr.FastForward(time.Minute)
				p := testVerifyParams("222222", "z", testVerifyNow.Add(time.Duration(verification.ConversationMax)*time.Minute))
				p.Phone = "+15550109999"
				return p
			},
			expectResult: verification.ReserveRateLimited,
			expectDetail: "conversation",
		},
		{
			name: "number 10m window across conversations of the customer",
			prepare: func(t *testing.T, h *handler, mr *miniredis.Miniredis) *verification.ReserveParams {
				for i := 0; i < verification.Number10mMax; i++ {
					p := testVerifyParams("111111", fmt.Sprintf("a%d", i), testVerifyNow.Add(time.Duration(i)*time.Minute))
					p.ConversationID = uuid.Must(uuid.NewV4())
					testVerifyReserveOK(t, h, p)
				}
				p := testVerifyParams("222222", "z", testVerifyNow.Add(5*time.Minute))
				p.ConversationID = uuid.Must(uuid.NewV4())
				return p
			},
			expectResult: verification.ReserveRateLimited,
			expectDetail: "number_10m",
		},
		{
			name: "number 24h window",
			prepare: func(t *testing.T, h *handler, mr *miniredis.Miniredis) *verification.ReserveParams {
				// spread over the 10 minutes windows of one day, so only the 24 hours counter fills.
				for i := 0; i < verification.Number24hMax; i++ {
					mr.FastForward(time.Minute) // past the cooldown
					p := testVerifyParams("111111", fmt.Sprintf("a%d", i), testVerifyNow.Add(time.Duration(i)*time.Hour))
					p.ConversationID = uuid.Must(uuid.NewV4())
					testVerifyReserveOK(t, h, p)
				}
				p := testVerifyParams("222222", "z", testVerifyNow.Add(11*time.Hour))
				p.ConversationID = uuid.Must(uuid.NewV4())
				return p
			},
			expectResult: verification.ReserveRateLimited,
			expectDetail: "number_24h",
		},
		{
			name: "widget daily cap, first then again",
			prepare: func(t *testing.T, h *handler, mr *miniredis.Miniredis) *verification.ReserveParams {
				// set the widget counter at the cap without issuing 300 codes
				p := testVerifyParams("222222", "z", testVerifyNow)
				if err := h.Cache.Set(ctx, verifyReserveKeys(p)[5], verification.WidgetDailyMax, 0).Err(); err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
				return p
			},
			expectResult: verification.ReserveDailyCap,
			expectDetail: "first",
		},
		{
			name: "already verified",
			prepare: func(t *testing.T, h *handler, mr *miniredis.Miniredis) *verification.ReserveParams {
				testVerifyReserveOK(t, h, testVerifyParams("111111", "a", testVerifyNow))
				if res, err := h.VerificationVerify(ctx, testVerifyConversationID, "111111", true, testVerifyNow.Add(time.Second)); err != nil || res.Result != verification.ResultSuccess {
					t.Fatalf("Wrong match. expect: success, got: %v, %v", res, err)
				}
				p := testVerifyParams("222222", "b", testVerifyNow.Add(time.Hour))
				p.Phone = "+15550100002" // a different number is refused too
				return p
			},
			expectResult: verification.ReserveAlreadyVerified,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mr := newTestHandler(t)

			p := tt.prepare(t, h, mr)
			res, err := h.VerificationReserve(ctx, p)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.Result != tt.expectResult || res.Detail != tt.expectDetail {
				t.Errorf("Wrong match.\nexpect: %s %s\ngot: %s %s", tt.expectResult, tt.expectDetail, res.Result, res.Detail)
			}

			if tt.expectResult == verification.ReserveDailyCap {
				// the notice is only for the first time of the day
				res2, _ := h.VerificationReserve(ctx, p)
				if res2.Detail != "again" {
					t.Errorf("Wrong match. expect: again, got: %s", res2.Detail)
				}
			}
		})
	}
}

func Test_VerificationReserve_rejectedWritesNothing(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()

	first := testVerifyParams("111111", "a", testVerifyNow)
	testVerifyReserveOK(t, h, first)

	second := testVerifyParams("222222", "b", testVerifyNow.Add(time.Second))
	res, err := h.VerificationReserve(ctx, second)
	if err != nil || res.Result != verification.ReserveRateLimited {
		t.Fatalf("Wrong match. expect: rate_limited, got: %v, %v", res, err)
	}

	// a rejected reserve changed neither the counters nor the stored code.
	for i, key := range verifyReserveKeys(first)[2:6] {
		if got, _ := mr.Get(key); got != "1" {
			t.Errorf("Wrong match. counter %d expect: 1, got: %q", i, got)
		}
	}
	if got := mr.HGet(verifyStateKey(testVerifyConversationID), "code"); got != "111111" {
		t.Errorf("Wrong match. expect: the first code, got a different one")
	}
}

func Test_VerificationReserve_reissueInvalidatesThePreviousCode(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()

	testVerifyReserveOK(t, h, testVerifyParams("111111", "a", testVerifyNow))

	// a wrong code uses one attempt of the first issue.
	res, err := h.VerificationVerify(ctx, testVerifyConversationID, "000000", true, testVerifyNow.Add(time.Second))
	if err != nil || res.Result != verification.ResultMismatch || res.RemainingAttempts != 2 {
		t.Fatalf("Wrong match. expect: mismatch 2, got: %+v, %v", res, err)
	}

	mr.FastForward(time.Minute) // past the cooldown, which is a redis ttl
	testVerifyReserveOK(t, h, testVerifyParams("222222", "b", testVerifyNow.Add(time.Minute)))

	// the old code does not work, and costs an attempt of the new issue, which has 3 again.
	res, _ = h.VerificationVerify(ctx, testVerifyConversationID, "111111", true, testVerifyNow.Add(time.Minute+time.Second))
	if res.Result != verification.ResultMismatch || res.RemainingAttempts != 2 {
		t.Errorf("Wrong match. expect: mismatch 2, got: %+v", res)
	}
	res, _ = h.VerificationVerify(ctx, testVerifyConversationID, "222222", true, testVerifyNow.Add(time.Minute+2*time.Second))
	if res.Result != verification.ResultSuccess || res.PhoneNumber != "+15550100001" {
		t.Errorf("Wrong match. expect: success, got: %+v", res)
	}
}

func Test_VerificationVerify_flow(t *testing.T) {
	ctx := context.Background()

	t.Run("success is consumed once", func(t *testing.T) {
		h, mr := newTestHandler(t)
		testVerifyReserveOK(t, h, testVerifyParams("123456", "a", testVerifyNow))

		now := testVerifyNow.Add(time.Minute)
		res, err := h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, now)
		if err != nil || res.Result != verification.ResultSuccess || res.PhoneNumber != "+15550100001" || !res.ExpireAt.Equal(now.Add(verification.VerifiedTTL)) || res.RemainingAttempts != 3 {
			t.Fatalf("Wrong match. got: %+v, %v", res, err)
		}

		// the code and the attempts are gone; the ttl is the verified life
		key := verifyStateKey(testVerifyConversationID)
		if mr.HGet(key, "code") != "" || mr.HGet(key, "issue_id") != "" || mr.HGet(key, "attempts") != "" {
			t.Errorf("Wrong match. expect: the code is consumed")
		}
		// the life is fixed at 24 hours from the verification, written as a literal on purpose
		if got := mr.TTL(key); got != 24*time.Hour {
			t.Errorf("Wrong match. expect: %v, got: %v", 24*time.Hour, got)
		}
		if !res.ExpireAt.Equal(now.Add(24 * time.Hour)) {
			t.Errorf("Wrong match. expect: %v, got: %v", now.Add(24*time.Hour), res.ExpireAt)
		}

		// the same code again is not a second success, it reads the verified state
		res, _ = h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, now.Add(time.Second))
		if res.Result != verification.ResultAlreadyVerified || res.PhoneNumber != "+15550100001" {
			t.Errorf("Wrong match. expect: already_verified, got: %+v", res)
		}
		// a later check does not extend the life: the expire time is the one of the verification (fixed, not sliding).
		if !res.ExpireAt.Equal(now.Add(24*time.Hour)) || mr.TTL(key) != 24*time.Hour {
			t.Errorf("Wrong match. expect: %v, got: %v ttl: %v", now.Add(24*time.Hour), res.ExpireAt, mr.TTL(key))
		}
		// and an empty or malformed code does not hide the verified state
		res, _ = h.VerificationVerify(ctx, testVerifyConversationID, "", false, now.Add(time.Second))
		if res.Result != verification.ResultAlreadyVerified {
			t.Errorf("Wrong match. expect: already_verified, got: %+v", res)
		}

		st, _ := h.VerificationStatusGet(ctx, testVerifyConversationID, now.Add(time.Second))
		if st.State != verification.StateVerified || st.PhoneNumber != "+15550100001" {
			t.Errorf("Wrong match. got: %+v", st)
		}
	})

	t.Run("three wrong codes lock", func(t *testing.T) {
		h, _ := newTestHandler(t)
		testVerifyReserveOK(t, h, testVerifyParams("123456", "a", testVerifyNow))

		want := []struct {
			result    verification.VerifyResult
			remaining int
		}{
			{verification.ResultMismatch, 2},
			{verification.ResultMismatch, 1},
			{verification.ResultLocked, 0},
			{verification.ResultNone, 0},
		}
		for i, w := range want {
			res, err := h.VerificationVerify(ctx, testVerifyConversationID, "000000", true, testVerifyNow.Add(time.Second))
			if err != nil || res.Result != w.result || res.RemainingAttempts != w.remaining {
				t.Fatalf("Wrong match. step %d expect: %v %d, got: %+v, %v", i, w.result, w.remaining, res, err)
			}
		}

		// even the right code does not work after the lock
		res, _ := h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, testVerifyNow.Add(2*time.Second))
		if res.Result != verification.ResultNone {
			t.Errorf("Wrong match. expect: none, got: %+v", res)
		}
	})

	t.Run("malformed input does not use an attempt", func(t *testing.T) {
		h, _ := newTestHandler(t)
		testVerifyReserveOK(t, h, testVerifyParams("123456", "a", testVerifyNow))

		res, err := h.VerificationVerify(ctx, testVerifyConversationID, "", false, testVerifyNow.Add(time.Second))
		if err != nil || res.Result != verification.ResultInvalidFormat || res.RemainingAttempts != 3 {
			t.Fatalf("Wrong match. expect: invalid_format 3, got: %+v, %v", res, err)
		}
	})

	t.Run("expired within the grace, then none", func(t *testing.T) {
		h, mr := newTestHandler(t)
		testVerifyReserveOK(t, h, testVerifyParams("123456", "a", testVerifyNow))

		// the code expired, the state is still there for the grace
		late := testVerifyNow.Add(verification.CodeTTL + time.Second)
		st, _ := h.VerificationStatusGet(ctx, testVerifyConversationID, late)
		if st.State != verification.StateNone {
			t.Errorf("Wrong match. an expired pending is none, got: %+v", st)
		}
		res, err := h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, late)
		if err != nil || res.Result != verification.ResultExpired {
			t.Fatalf("Wrong match. expect: expired, got: %+v, %v", res, err)
		}
		res, _ = h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, late)
		if res.Result != verification.ResultNone {
			t.Errorf("Wrong match. expect: none, got: %+v", res)
		}

		// after the grace the key itself is gone
		mr.FastForward(time.Hour)
		testVerifyReserveOK(t, h, testVerifyParams("123456", "b", testVerifyNow.Add(time.Hour)))
		mr.FastForward(verification.CodeTTL + verification.StateGrace + time.Second)
		res, _ = h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, testVerifyNow.Add(time.Hour+time.Second))
		if res.Result != verification.ResultNone {
			t.Errorf("Wrong match. expect: none, got: %+v", res)
		}
	})

	t.Run("no state", func(t *testing.T) {
		h, _ := newTestHandler(t)
		res, err := h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, testVerifyNow)
		if err != nil || res.Result != verification.ResultNone {
			t.Errorf("Wrong match. expect: none, got: %+v, %v", res, err)
		}
		st, err := h.VerificationStatusGet(ctx, testVerifyConversationID, testVerifyNow)
		if err != nil || st.State != verification.StateNone {
			t.Errorf("Wrong match. expect: none, got: %+v, %v", st, err)
		}
	})
}

func Test_VerificationCancel(t *testing.T) {
	ctx := context.Background()

	t.Run("same issue, with refund", func(t *testing.T) {
		h, mr := newTestHandler(t)
		p := testVerifyParams("123456", "a", testVerifyNow)
		testVerifyReserveOK(t, h, p)

		ok, err := h.VerificationCancel(ctx, p, true)
		if err != nil || !ok {
			t.Fatalf("Wrong match. expect: true, got: %v, %v", ok, err)
		}

		keys := verifyReserveKeys(p)
		if mr.Exists(keys[0]) || mr.Exists(keys[1]) {
			t.Errorf("Wrong match. expect: the state and the cooldown are removed")
		}
		for i, key := range keys[2:6] {
			if got, _ := mr.Get(key); got != "0" {
				t.Errorf("Wrong match. counter %d expect: 0, got: %q", i, got)
			}
		}

		// idempotent, and the counters never go below zero
		ok, _ = h.VerificationCancel(ctx, p, true)
		if ok {
			t.Errorf("Wrong match. expect: false for the second cancel")
		}
		for i, key := range keys[2:6] {
			if got, _ := mr.Get(key); got != "0" {
				t.Errorf("Wrong match. counter %d expect: 0, got: %q", i, got)
			}
		}
	})

	t.Run("without refund the counters stay", func(t *testing.T) {
		h, mr := newTestHandler(t)
		p := testVerifyParams("123456", "a", testVerifyNow)
		testVerifyReserveOK(t, h, p)

		if ok, err := h.VerificationCancel(ctx, p, false); err != nil || !ok {
			t.Fatalf("Wrong match. expect: true, got: %v, %v", ok, err)
		}
		keys := verifyReserveKeys(p)
		if !mr.Exists(keys[1]) {
			t.Errorf("Wrong match. expect: the cooldown stays")
		}
		if got, _ := mr.Get(keys[2]); got != "1" {
			t.Errorf("Wrong match. expect: 1, got: %q", got)
		}
	})

	t.Run("another issue replaced it", func(t *testing.T) {
		h, mr := newTestHandler(t)
		first := testVerifyParams("111111", "a", testVerifyNow)
		testVerifyReserveOK(t, h, first)
		mr.FastForward(time.Minute)
		second := testVerifyParams("222222", "b", testVerifyNow.Add(time.Minute))
		testVerifyReserveOK(t, h, second)

		if ok, _ := h.VerificationCancel(ctx, first, true); ok {
			t.Errorf("Wrong match. expect: the cancel of a replaced issue is a no-op")
		}
		if res, _ := h.VerificationVerify(ctx, testVerifyConversationID, "222222", true, testVerifyNow.Add(2*time.Minute)); res.Result != verification.ResultSuccess {
			t.Errorf("Wrong match. expect: the second issue is intact, got: %+v", res)
		}
	})

	t.Run("does not remove a verified state", func(t *testing.T) {
		h, _ := newTestHandler(t)
		p := testVerifyParams("123456", "a", testVerifyNow)
		testVerifyReserveOK(t, h, p)
		if res, _ := h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, testVerifyNow.Add(time.Second)); res.Result != verification.ResultSuccess {
			t.Fatalf("Wrong match. expect: success, got: %+v", res)
		}

		if ok, _ := h.VerificationCancel(ctx, p, true); ok {
			t.Errorf("Wrong match. expect: a cancel after the check is a no-op")
		}
		st, _ := h.VerificationStatusGet(ctx, testVerifyConversationID, testVerifyNow.Add(2*time.Second))
		if st.State != verification.StateVerified {
			t.Errorf("Wrong match. expect: verified, got: %+v", st)
		}
	})

	t.Run("the window bucket is the one of the reserve", func(t *testing.T) {
		h, mr := newTestHandler(t)

		// reserve in the last second of a 10 minutes window, cancel with the same params after the
		// window has passed: the counter of the reserve window is the one that is given back.
		p := testVerifyParams("123456", "a", time.Date(2026, 12, 17, 10, 9, 59, 0, time.UTC))
		testVerifyReserveOK(t, h, p)
		keyBefore := verifyReserveKeys(p)[3]

		if ok, err := h.VerificationCancel(ctx, p, true); err != nil || !ok {
			t.Fatalf("Wrong match. expect: true, got: %v, %v", ok, err)
		}
		if got, _ := mr.Get(keyBefore); got != "0" {
			t.Errorf("Wrong match. expect: 0, got: %q", got)
		}

		// the next window has a different key
		next := *p
		next.Now = p.Now.Add(2 * time.Second)
		if verifyReserveKeys(&next)[3] == keyBefore {
			t.Errorf("Wrong match. expect: a different 10 minutes key in the next window")
		}
	})
}

func Test_VerificationStatusGet_unparsable(t *testing.T) {
	h, mr := newTestHandler(t)

	mr.HSet(verifyStateKey(testVerifyConversationID), "state", "verified", "phone", "+15550100001", "expire_ms", "not-a-number")
	// a broken record is an error, never a verified state; the caller leaves the variables out.
	st, err := h.VerificationStatusGet(context.Background(), testVerifyConversationID, testVerifyNow)
	if err == nil || st != nil {
		t.Errorf("Wrong match. expect: error, got: %+v, %v", st, err)
	}
}

func Test_Verification_redisError(t *testing.T) {
	h, mr := newTestHandler(t)
	mr.Close()

	ctx := context.Background()
	if _, err := h.VerificationReserve(ctx, testVerifyParams("123456", "a", testVerifyNow)); err == nil {
		t.Errorf("Wrong match. expect: error")
	}
	if _, err := h.VerificationCancel(ctx, testVerifyParams("123456", "a", testVerifyNow), true); err == nil {
		t.Errorf("Wrong match. expect: error")
	}
	if _, err := h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, testVerifyNow); err == nil {
		t.Errorf("Wrong match. expect: error")
	}
	if _, err := h.VerificationStatusGet(ctx, testVerifyConversationID, testVerifyNow); err == nil {
		t.Errorf("Wrong match. expect: error")
	}
}

func Test_verifyReserveKeys(t *testing.T) {
	p := testVerifyParams("123456", "a", testVerifyNow)
	keys := verifyReserveKeys(p)
	if len(keys) != 7 {
		t.Fatalf("Wrong match. expect: 7, got: %d", len(keys))
	}

	// the phone number is never in a key; the customer is.
	for _, key := range keys {
		if len(key) > 0 && contains(key, p.Phone) {
			t.Errorf("Wrong match. the key has the phone number: %s", key)
		}
	}
	if !contains(keys[3], p.CustomerID.String()) || !contains(keys[4], p.CustomerID.String()) {
		t.Errorf("Wrong match. expect: the number keys are per customer")
	}

	// another customer has other number keys
	other := *p
	other.CustomerID = uuid.Must(uuid.NewV4())
	if verifyReserveKeys(&other)[3] == keys[3] || verifyReserveKeys(&other)[4] == keys[4] {
		t.Errorf("Wrong match. expect: different number keys for another customer")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func Test_Verification_concurrentIssue(t *testing.T) {
	h, _ := newTestHandler(t)
	ctx := context.Background()

	const n = 20
	var wg sync.WaitGroup
	results := make(chan verification.Reserved, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p := testVerifyParams(fmt.Sprintf("%06d", i), fmt.Sprintf("issue-%d", i), testVerifyNow)
			res, err := h.VerificationReserve(ctx, p)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
				return
			}
			results <- *res
		}(i)
	}
	wg.Wait()
	close(results)

	ok, limited := 0, 0
	for r := range results {
		switch {
		case r.Result == verification.ReserveOK:
			ok++
		case r.Result == verification.ReserveRateLimited && r.Detail == "cooldown":
			limited++
		}
	}
	if ok != 1 || limited != n-1 {
		t.Errorf("Wrong match. expect: exactly one issue, got ok: %d, limited: %d", ok, limited)
	}
}

func Test_Verification_concurrentWrongCodes(t *testing.T) {
	h, _ := newTestHandler(t)
	ctx := context.Background()
	testVerifyReserveOK(t, h, testVerifyParams("123456", "a", testVerifyNow))

	const n = 10
	var wg sync.WaitGroup
	results := make(chan verification.VerifyResult, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := h.VerificationVerify(ctx, testVerifyConversationID, "000000", true, testVerifyNow.Add(time.Second))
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
	// no more than 3 attempts are ever counted, whatever the number of the callers.
	if count[verification.ResultMismatch] != 2 || count[verification.ResultLocked] != 1 || count[verification.ResultNone] != n-3 {
		t.Errorf("Wrong match. expect: 2 mismatch, 1 locked, %d none, got: %v", n-3, count)
	}
}

func Test_Verification_concurrentRightCode(t *testing.T) {
	h, _ := newTestHandler(t)
	ctx := context.Background()
	testVerifyReserveOK(t, h, testVerifyParams("123456", "a", testVerifyNow))

	const n = 8
	var wg sync.WaitGroup
	results := make(chan verification.VerifyResult, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, testVerifyNow.Add(time.Second))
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
}

func Test_Verification_concurrentIssueAndVerify(t *testing.T) {
	// issues and checks of one conversation at the same time end in a consistent state: a check
	// succeeds only with the code of the issue that is stored.
	h, _ := newTestHandler(t)
	ctx := context.Background()
	testVerifyReserveOK(t, h, testVerifyParams("111111", "a", testVerifyNow))

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			p := testVerifyParams("222222", fmt.Sprintf("b%d", i), testVerifyNow.Add(time.Minute))
			_, _ = h.VerificationReserve(ctx, p)
		}(i)
		go func() {
			defer wg.Done()
			_, _ = h.VerificationVerify(ctx, testVerifyConversationID, "111111", true, testVerifyNow.Add(time.Minute))
		}()
	}
	wg.Wait()

	st, err := h.VerificationStatusGet(ctx, testVerifyConversationID, testVerifyNow.Add(time.Minute+time.Second))
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	switch st.State {
	case verification.StatePending, verification.StateVerified, verification.StateNone:
	default:
		t.Errorf("Wrong match. unexpected state: %+v", st)
	}
}

func Test_Verification_numberLimitUnderConcurrency(t *testing.T) {
	// many conversations of one customer ask for the same number at the same time: the number
	// limit is never exceeded.
	h, _ := newTestHandler(t)
	ctx := context.Background()

	const n = 30
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p := testVerifyParams("123456", fmt.Sprintf("i%d", i), testVerifyNow)
			p.ConversationID = uuid.Must(uuid.NewV4())
			res, err := h.VerificationReserve(ctx, p)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
				return
			}
			if res.Result == verification.ReserveOK {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()

	if ok != verification.Number10mMax {
		t.Errorf("Wrong match. expect: %d, got: %d", verification.Number10mMax, ok)
	}
}

// Test_Verification_verifiedExpiresAfterTheCounter shows that a conversation whose verified state has expired is not
// refused by the counter of the issues of the conversation. The counter gets its life at the first issue, the verified
// state starts after it, so with the same length the counter expires first. This is a guard of the relation of the two
// constants (ConversationTTL <= VerifiedTTL), not a test of one value.
func Test_Verification_verifiedExpiresAfterTheCounter(t *testing.T) {
	ctx := context.Background()

	h, mr := newTestHandler(t)

	// one issue per conversation: a second issue is refused for as long as the counter lives.
	first := testVerifyParams("123456", "a", testVerifyNow)
	first.ConversationLimit = 1
	testVerifyReserveOK(t, h, first)

	now := testVerifyNow.Add(time.Minute)
	if res, err := h.VerificationVerify(ctx, testVerifyConversationID, "123456", true, now); err != nil || res.Result != verification.ResultSuccess {
		t.Fatalf("Wrong match. expect: success, got: %+v, %v", res, err)
	}

	// the verified state is the fixed 24 hours of the verification. Just before the end it still answers already_verified.
	mr.FastForward(24*time.Hour - 2*time.Second)
	again := testVerifyParams("654321", "b", now.Add(24*time.Hour-2*time.Second))
	again.ConversationLimit = 1
	if res, err := h.VerificationReserve(ctx, again); err != nil || res.Result != verification.ReserveAlreadyVerified {
		t.Fatalf("Wrong match. expect: already_verified, got: %+v, %v", res, err)
	}

	// after the end of it the conversation can ask for a new code: the counter is gone as well.
	mr.FastForward(4 * time.Second)
	again = testVerifyParams("654321", "b", now.Add(24*time.Hour+2*time.Second))
	again.ConversationLimit = 1
	testVerifyReserveOK(t, h, again)
}
