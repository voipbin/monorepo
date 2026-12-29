package activeflowhandler

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/verification"
)

// A code that is waiting stays usable after the session was moved to the wait for another number.
func Test_VerificationAI_pendingCode_call(t *testing.T) {
	e := newAIEnv(t)
	ctx := context.Background()
	callID := uuid.Must(uuid.NewV4())
	e.telCall(callID)
	e.expectSMS(1)

	now := time.Now()
	smsCodeNow = func() time.Time { return now }
	t.Cleanup(func() { smsCodeNow = time.Now })

	start := func() *verification.AIResult {
		res, err := e.h.VerificationAIStart(ctx, aiCustomer, verification.ReferenceTypeCall, callID, uuid.Nil, verification.MethodSMS)
		if err != nil {
			t.Fatalf("start: %v", err)
		}
		return res
	}
	start()
	code := e.lastCode(t)
	now = now.Add(verification.Cooldown)
	for range 2 {
		// asked twice: the code is still kept.
		if res := start(); res.Status != verification.AIStatusContactRequired {
			t.Fatalf("again: %+v", res)
		}
	}

	var res *verification.AIResult
	for i, key := range code + "#" {
		res = e.press(t, callID, string(key), now.Add(time.Duration(i)*time.Millisecond))
		if !res.Consumed {
			t.Fatalf("key %d is not consumed", i)
		}
	}
	if res.Status != verification.AIStatusVerified {
		t.Errorf("code with '#': %+v", res)
	}
}

func Test_VerificationAI_pendingCode_wrongThenRight(t *testing.T) {
	e := newAIEnv(t)
	ctx := context.Background()
	callID := uuid.Must(uuid.NewV4())
	e.telCall(callID)
	e.expectSMS(1)

	now := time.Now()
	smsCodeNow = func() time.Time { return now }
	t.Cleanup(func() { smsCodeNow = time.Now })

	for range 2 {
		if _, err := e.h.VerificationAIStart(ctx, aiCustomer, verification.ReferenceTypeCall, callID, uuid.Nil, verification.MethodSMS); err != nil {
			t.Fatalf("start: %v", err)
		}
		now = now.Add(verification.Cooldown)
	}
	code := e.lastCode(t)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}

	at := now
	enter := func(keys string) (res *verification.AIResult) {
		for _, key := range keys {
			at = at.Add(time.Millisecond)
			res = e.press(t, callID, string(key), at)
		}
		return res
	}
	if res := enter(wrong + "#"); res.Status != verification.AIStatusCodeRequired {
		t.Fatalf("wrong code: %+v", res)
	}
	// the session still waits for another number: the code is entered with '#' again.
	if res := enter(code + "#"); res.Status != verification.AIStatusVerified {
		t.Errorf("right code: %+v", res)
	}
}

func Test_VerificationAI_pendingCode_webchatMethodSwitch(t *testing.T) {
	w := newAIWebchat(t)
	w.expectSMS(1)

	w.start(t, verification.MethodSMS)
	w.message(t, "+82 10-1234-5678", true)
	code := w.lastCode(t)
	if res := w.start(t, verification.MethodEmail); res.Status != verification.AIStatusContactRequired {
		t.Fatalf("switch: %+v", res)
	}
	if res := w.message(t, "which address? order 12", false); res.Consumed {
		t.Fatalf("a question is passed: %+v", res)
	}
	if res := w.message(t, "my order is 20261229001", false); res.Consumed {
		t.Fatalf("a long number is passed: %+v", res)
	}
	res := w.message(t, code, true)
	if res.Status != verification.AIStatusVerified || strings.Contains(res.Message, code) {
		t.Errorf("code of the first method: %+v", res)
	}
	s, err := w.h.db.VerificationAISessionGet(context.Background(), verification.ReferenceTypeConversation, w.conversationID)
	if err != nil || s.Method != verification.MethodSMS || s.Phase != verification.AIPhaseDone {
		t.Errorf("session: %+v, %v", s, err)
	}
}

func Test_VerificationAIInput_contactAndCode(t *testing.T) {
	w := newAIWebchat(t)
	w.expectSMS(1)

	w.start(t, verification.MethodSMS)
	w.message(t, "+82 10-1234-5678", true)
	code := w.lastCode(t)

	res := w.message(t, "+82 10-1234-5678 code "+code, true)
	if res.Status != verification.AIStatusVerified || strings.Contains(res.Message, code) {
		t.Errorf("number with the code: %+v", res)
	}
}

// After the earlier code is locked the session still waits for the contact of the method that was asked for.
func Test_VerificationAI_pendingCode_lockedKeepsAskedMethod(t *testing.T) {
	w := newAIWebchat(t)
	w.expectSMS(1)

	w.start(t, verification.MethodSMS)
	w.message(t, "+82 10-1234-5678", true)
	code := w.lastCode(t)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	w.start(t, verification.MethodEmail)

	var res *verification.AIResult
	for range verification.MaxAttempts {
		res = w.message(t, wrong, true)
	}
	if res.Status != verification.AIStatusFailed {
		t.Fatalf("locked: %+v", res)
	}
	s, err := w.h.db.VerificationAISessionGet(context.Background(), verification.ReferenceTypeConversation, w.conversationID)
	if err != nil || s.Method != verification.MethodEmail || s.Pending != "" {
		t.Errorf("session: %+v, %v", s, err)
	}
}
