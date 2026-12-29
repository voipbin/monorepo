package activeflowhandler

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"go.uber.org/mock/gomock"

	cmcall "monorepo/bin-call-manager/models/call"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	mmmessage "monorepo/bin-message-manager/models/message"

	"monorepo/bin-flow-manager/models/verification"
)

// aiSIPCall is a call whose other party has to type a number.
func (e *aiEnv) aiSIPCall(t *testing.T) uuid.UUID {
	t.Helper()
	callID := uuid.Must(uuid.NewV4())
	e.call(callID, commonaddress.Address{Type: commonaddress.TypeSIP, Target: "a@example.com"}, cmcall.StatusProgressing)
	e.start(t, callID, verification.AIStatusContactRequired)
	return callID
}

func (e *aiEnv) start(t *testing.T, callID uuid.UUID, want verification.AIStatus) {
	t.Helper()
	res, err := e.h.VerificationAIStart(context.Background(), aiCustomer, verification.ReferenceTypeCall, callID, uuid.Nil, verification.MethodSMS)
	if err != nil || res.Status != want {
		t.Fatalf("start: %+v, %v, expected: %s", res, err, want)
	}
}

func (e *aiEnv) typeKeys(t *testing.T, callID uuid.UUID, keys string) *verification.AIResult {
	t.Helper()
	var res *verification.AIResult
	for _, k := range keys {
		time.Sleep(time.Millisecond) // every key has its own pressed time.
		res = e.press(t, callID, string(k), time.Now())
	}
	return res
}

// Many '#' of one call wait one at a time.
func Test_VerificationAIDigit_oneWaitPerCall(t *testing.T) {
	e := newAIEnv(t)
	callID := e.aiSIPCall(t)
	e.expectSMS(0)

	sleep := verificationAIDigitSleep
	t.Cleanup(func() { verificationAIDigitSleep = sleep })
	verificationAIDigitSettle = time.Second

	mu := sync.Mutex{}
	waiting, most := 0, 0
	verificationAIDigitSleep = func(d time.Duration) {
		mu.Lock()
		waiting++
		if waiting > most {
			most = waiting
		}
		mu.Unlock()
		time.Sleep(d)
		mu.Lock()
		waiting--
		mu.Unlock()
	}

	wg := sync.WaitGroup{}
	for range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := e.h.VerificationAIDigit(context.Background(), aiCustomer, callID, "#", time.Now())
			if err != nil || !res.Consumed {
				t.Errorf("digit: %+v, %v", res, err)
			}
		}()
		time.Sleep(125 * time.Millisecond)
	}
	wg.Wait()

	if most != 1 {
		t.Errorf("waits at the same time: %d, expected: 1", most)
	}
}

// Keys that are pressed while a code is being sent do not count as wrong numbers and do not send again.
func Test_VerificationAIDigit_keysDuringSend(t *testing.T) {
	e := newAIEnv(t)
	callID := e.aiSIPCall(t)

	sending, finish := make(chan struct{}), make(chan struct{})
	e.req.EXPECT().MessageV1MessageSendRedacted(gomock.Any(), uuid.Nil, aiCustomer, gomock.Nil(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, _, _ uuid.UUID, _ *commonaddress.Address, _ []commonaddress.Address, _ string) (*mmmessage.Message, error) {
			close(sending)
			<-finish
			return &mmmessage.Message{}, nil
		}).Times(1)

	number := strings.TrimPrefix(aiCallerPhone, "+")
	e.typeKeys(t, callID, number)

	done := make(chan *verification.AIResult)
	go func() {
		res, err := e.h.VerificationAIDigit(context.Background(), aiCustomer, callID, "#", time.Now())
		if err != nil {
			t.Errorf("digit: %v", err)
		}
		done <- res
	}()
	<-sending

	for range 3 {
		if res := e.typeKeys(t, callID, "#"); !res.Consumed || res.Status != "" {
			t.Errorf("a key during the send: %+v", res)
		}
	}
	close(finish)
	if res := <-done; res == nil || res.Status != verification.AIStatusCodeRequired {
		t.Errorf("send: %+v", res)
	}

	s, err := e.h.db.VerificationAISessionGet(context.Background(), verification.ReferenceTypeCall, callID)
	if err != nil || s.Phase != verification.AIPhaseCode || s.InvalidCount != 0 {
		t.Errorf("session: %+v, %v", s, err)
	}
}

// Keys do not extend the session, and after three numbers that can not be used the keys are normal keys again.
func Test_VerificationAIDigit_wrongNumbers(t *testing.T) {
	e := newAIEnv(t)
	logs := aiLogs(t)
	callID := e.aiSIPCall(t)
	e.expectSMS(0)
	key := "verify:ai:call:" + callID.String()
	full := e.mr.TTL(key)
	e.mr.FastForward(time.Minute)

	for i := range 2 {
		res := e.typeKeys(t, callID, "#")
		if res.Status != verification.AIStatusContactRequired || res.Reason != string(verification.ReasonInvalidNumber) {
			t.Fatalf("wrong number %d: %+v", i+1, res)
		}
		if ttl := e.mr.TTL(key); ttl != full-time.Minute {
			t.Errorf("ttl: %s, expected: %s", ttl, full-time.Minute)
		}
	}

	// the AI asks again: the count stays.
	e.start(t, callID, verification.AIStatusContactRequired)

	res := e.typeKeys(t, callID, "12#")
	if res.Status != verification.AIStatusFailed || res.Reason != string(verification.ReasonInvalidNumber) || !res.Consumed {
		t.Fatalf("third wrong number: %+v", res)
	}
	if ttl := e.mr.TTL(key); ttl != full-time.Minute {
		t.Errorf("ttl: %s, expected: %s", ttl, full-time.Minute)
	}
	for _, k := range []string{"1", "#"} {
		if res := e.typeKeys(t, callID, k); res.Consumed {
			t.Errorf("a key after the failure is a normal key: %+v", res)
		}
	}
	// a new request of the AI starts over.
	e.start(t, callID, verification.AIStatusContactRequired)
	if res := e.typeKeys(t, callID, "#"); res.Status != verification.AIStatusContactRequired {
		t.Errorf("after a new start: %+v", res)
	}
	assertNotLogged(t, logs, "+12")
}

// A code that is sent starts the count and the life of the session over.
func Test_VerificationAIDigit_sendResets(t *testing.T) {
	e := newAIEnv(t)
	callID := e.aiSIPCall(t)
	e.expectSMS(1)
	key := "verify:ai:call:" + callID.String()
	full := e.mr.TTL(key)

	e.typeKeys(t, callID, "#")
	e.typeKeys(t, callID, "#")
	e.mr.FastForward(time.Minute)
	if res := e.typeKeys(t, callID, strings.TrimPrefix(aiCallerPhone, "+")+"#"); res.Status != verification.AIStatusCodeRequired {
		t.Fatalf("send: %+v", res)
	}
	s, err := e.h.db.VerificationAISessionGet(context.Background(), verification.ReferenceTypeCall, callID)
	if err != nil || s.InvalidCount != 0 {
		t.Errorf("session: %+v, %v", s, err)
	}
	if ttl := e.mr.TTL(key); ttl != full {
		t.Errorf("ttl: %s, expected: %s", ttl, full)
	}
}

// Every typed number that the sender refuses counts, and a webchat message does not count and renews the session.
func Test_verificationAISend_count(t *testing.T) {
	refused := cerrors.PermissionDenied(commonoutline.ServiceNameMessageManager, "DESTINATION_NOT_WHITELISTED", "x")

	tests := []struct {
		name          string
		referenceType verification.ReferenceType
		keyInput      bool
		destination   string
		sendErr       error
		reason        verification.IssueReason

		expectCount int
		expectRenew bool
	}{
		{"typed number that is not allowed", verification.ReferenceTypeCall, true, aiCallerPhone, refused, verification.ReasonDestNotAllowed, 1, false},
		{"webchat number that can not be used", verification.ReferenceTypeConversation, false, "+12", nil, verification.ReasonInvalidNumber, 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e := newAIEnv(t)
			id := uuid.Must(uuid.NewV4())
			if tt.sendErr != nil {
				e.req.EXPECT().MessageV1MessageSendRedacted(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, tt.sendErr)
			}
			waiting := &verification.AISession{Method: verification.MethodSMS, Phase: verification.AIPhaseContact}
			if err := e.h.db.VerificationAISessionSet(ctx, tt.referenceType, id, waiting); err != nil {
				t.Fatalf("set: %v", err)
			}
			key := "verify:ai:" + string(tt.referenceType) + ":" + id.String()
			full := e.mr.TTL(key)
			e.mr.FastForward(time.Minute)

			ref := &verificationAIReference{referenceType: tt.referenceType, referenceID: id, customerID: aiCustomer, limitID: aiCustomer, keyInput: tt.keyInput}
			res, err := e.h.verificationAISend(ctx, logrus.NewEntry(logrus.New()), ref, verification.MethodSMS, tt.destination, waiting)
			if err != nil || res.Status != verification.AIStatusContactRequired || res.Reason != string(tt.reason) {
				t.Fatalf("send: %+v, %v", res, err)
			}
			s, err := e.h.db.VerificationAISessionGet(ctx, tt.referenceType, id)
			if err != nil || s.InvalidCount != tt.expectCount {
				t.Errorf("session: %+v, %v", s, err)
			}
			if renewed := e.mr.TTL(key) == full; renewed != tt.expectRenew {
				t.Errorf("renewed: %v, ttl: %s", renewed, e.mr.TTL(key))
			}
		})
	}
}

// A typed code, right or wrong too often, does not extend the session.
func Test_VerificationAIDigit_codeKeepsTTL(t *testing.T) {
	tests := []struct {
		name   string
		right  bool
		times  int
		expect verification.AIStatus
	}{
		{"right code", true, 1, verification.AIStatusVerified},
		{"wrong code until locked", false, 3, verification.AIStatusFailed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAIEnv(t)
			callID := uuid.Must(uuid.NewV4())
			e.telCall(callID)
			e.expectSMS(1)
			e.start(t, callID, verification.AIStatusCodeRequired)
			key := "verify:ai:call:" + callID.String()
			full := e.mr.TTL(key)
			e.mr.FastForward(time.Minute)

			code := e.lastCode(t)
			if !tt.right {
				code = "000000"
				if e.lastCode(t) == code {
					code = "111111"
				}
			}
			var res *verification.AIResult
			for range tt.times {
				res = e.typeKeys(t, callID, code)
			}
			if res.Status != tt.expect {
				t.Fatalf("result: %+v", res)
			}
			if ttl := e.mr.TTL(key); ttl != full-time.Minute {
				t.Errorf("ttl: %s, expected: %s", ttl, full-time.Minute)
			}
		})
	}
}

// A new request of the AI while the code is being typed changes nothing.
func Test_VerificationAIStart_call_whileTyping(t *testing.T) {
	e := newAIEnv(t)
	callID := uuid.Must(uuid.NewV4())
	e.telCall(callID)
	e.expectSMS(1)
	e.start(t, callID, verification.AIStatusCodeRequired)

	now := smsCodeNow
	t.Cleanup(func() { smsCodeNow = now })
	at := time.Now()
	smsCodeNow = func() time.Time { return at }

	code := e.lastCode(t)
	at = at.Add(verification.Cooldown) // the cooldown is over.
	e.typeKeys(t, callID, code[:3])
	at = at.Add(verification.AIDigitIdle - time.Second)
	e.start(t, callID, verification.AIStatusCodeRequired)
	if res := e.typeKeys(t, callID, code[3:]); res.Status != verification.AIStatusVerified {
		t.Errorf("the typed code must be complete: %+v", res)
	}
}

// Without keys for a while, a new request asks for another number as before.
func Test_VerificationAIStart_call_afterTyping(t *testing.T) {
	e := newAIEnv(t)
	callID := uuid.Must(uuid.NewV4())
	e.telCall(callID)
	e.expectSMS(1)
	e.start(t, callID, verification.AIStatusCodeRequired)

	now := smsCodeNow
	t.Cleanup(func() { smsCodeNow = now })
	at := time.Now().Add(verification.Cooldown)
	smsCodeNow = func() time.Time { return at }

	e.typeKeys(t, callID, "1")
	at = at.Add(verification.AIDigitIdle)
	e.start(t, callID, verification.AIStatusContactRequired)
}
