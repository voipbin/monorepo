package cachehandler

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2/server"
	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/verification"
)

func testEmailParams(address string, issueID string, now time.Time) *verification.ReserveParams {
	p := testVerifyParams("123456", issueID, now)
	p.Phone = ""
	p.Method = verification.MethodEmail
	p.Email = address

	return p
}

func Test_VerificationEmail_keysAreApart(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()

	testVerifyReserveOK(t, h, testEmailParams("a@example.com", "e1", testVerifyNow))
	for _, k := range mr.Keys() {
		if !strings.HasPrefix(k, "verifyemail:") {
			t.Errorf("Wrong match. got: %s", k)
		}
	}
	if got := mr.HGet(verifyKey(verifyEmailPrefix, "state", testVerifyConversationID), "origin"); got != originFlow {
		t.Errorf("Wrong match. got: %q", got)
	}

	// the sms store is not touched: neither the cooldown nor the state is shared.
	testVerifyReserveOK(t, h, testVerifyParams("654321", "s1", testVerifyNow))
	if got := mr.HGet(verifyStateKey(testVerifyConversationID), "origin"); got != "" {
		t.Errorf("Wrong match. the sms state has no origin, got: %q", got)
	}

	res, err := h.VerificationEmailAttempt(ctx, testVerifyConversationID, "123456", 5, testVerifyNow)
	if err != nil || res.Result != verification.ResultSuccess || res.Email != "a@example.com" {
		t.Fatalf("Wrong match. got: %+v, %v", res, err)
	}
	st, err := h.VerificationStatusGet(ctx, testVerifyConversationID, testVerifyNow)
	if err != nil || st.State != verification.StatePending || st.PhoneNumber != "" || st.Email == nil || st.Email.State != verification.StateVerified || st.Email.Email != "a@example.com" {
		t.Errorf("Wrong match. got: %+v, %v", st, err)
	}

	// an email state that can not be read leaves the sms result.
	mr.Del(verifyKey(verifyEmailPrefix, "state", testVerifyConversationID))
	if errSet := mr.Set(verifyKey(verifyEmailPrefix, "state", testVerifyConversationID), "x"); errSet != nil {
		t.Fatalf("Wrong match. got: %v", errSet)
	}
	st, err = h.VerificationStatusGet(ctx, testVerifyConversationID, testVerifyNow)
	if err != nil || st.State != verification.StatePending || st.Email != nil {
		t.Errorf("Wrong match. got: %+v, %v", st, err)
	}
	if _, errProgress := h.VerificationEmailProgressGet(ctx, testVerifyConversationID, testVerifyNow); errProgress == nil {
		t.Errorf("Wrong match. expect: error")
	}
}

func Test_VerificationEmail_progressAndFail(t *testing.T) {
	h, _ := newTestHandler(t)
	ctx := context.Background()

	p := testEmailParams("a@example.com", "e1", testVerifyNow)
	p.FromVisitor = true
	testVerifyReserveOK(t, h, p)

	pg, err := h.VerificationEmailProgressGet(ctx, testVerifyConversationID, testVerifyNow)
	if err != nil || pg.State != verification.StatePending || pg.PendingEmail != "a@example.com" || !pg.FromVisitor || pg.ConversationIssues != 1 {
		t.Fatalf("Wrong match. got: %+v, %v", pg, err)
	}

	written, err := h.VerificationEmailFail(ctx, testVerifyConversationID, "send_rejected", true)
	if err != nil || !written {
		t.Fatalf("Wrong match. got: %v, %v", written, err)
	}
	if got, errGet := h.VerificationEmailFailureGet(ctx, testVerifyConversationID); errGet != nil || got != "send_rejected" {
		t.Errorf("Wrong match. got: %q, %v", got, errGet)
	}
	if got, errGet := h.VerificationFailureGet(ctx, testVerifyConversationID); errGet != nil || got != "" {
		t.Errorf("Wrong match. the sms verification has no failure, got: %q, %v", got, errGet)
	}

	res, err := h.VerificationReserve(ctx, testEmailParams("a@example.com", "e2", testVerifyNow.Add(time.Minute)))
	if err != nil || res.Result != verification.ReserveFailed {
		t.Errorf("Wrong match. got: %+v, %v", res, err)
	}
}

// The address limit counts one mailbox, however it is written, across the conversations of a customer.
func Test_VerificationEmail_addressLimit(t *testing.T) {
	h, _ := newTestHandler(t)
	ctx := context.Background()

	addresses := []string{"a@example.com", "A@Example.com", "a+1@example.com", "a+2@example.com"}
	for i, address := range addresses {
		p := testEmailParams(address, fmt.Sprintf("e%d", i), testVerifyNow)
		p.ConversationID = uuid.Must(uuid.NewV4())
		res, err := h.VerificationReserve(ctx, p)
		if err != nil {
			t.Fatalf("Wrong match. got: %v", err)
		}
		want := verification.ReserveOK
		if i == verification.Number10mMax {
			want = verification.ReserveRateLimited
		}
		if res.Result != want {
			t.Errorf("Wrong match. address: %s, expect: %s, got: %+v", address, want, res)
		}
	}
}

func Test_VerificationEmail_storeErrors(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()
	mr.SetError("down")

	if _, err := h.VerificationEmailAttempt(ctx, testVerifyConversationID, "123456", 1, testVerifyNow); err == nil {
		t.Errorf("Wrong match. expect: error")
	}
	if _, err := h.VerificationEmailProgressGet(ctx, testVerifyConversationID, testVerifyNow); err == nil {
		t.Errorf("Wrong match. expect: error")
	}
}

// The origin of the address can not be read: it is an error, not an address of the flow or of the visitor.
func Test_VerificationEmail_originError(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()
	testVerifyReserveOK(t, h, testEmailParams("a@example.com", "e1", testVerifyNow))

	mr.Server().SetPreHook(func(c *server.Peer, cmd string, _ ...string) bool {
		if strings.EqualFold(cmd, "HGET") {
			c.WriteError("down")
			return true
		}
		return false
	})
	if _, err := h.VerificationEmailProgressGet(ctx, testVerifyConversationID, testVerifyNow); err == nil {
		t.Errorf("Wrong match. expect: error")
	}
}
