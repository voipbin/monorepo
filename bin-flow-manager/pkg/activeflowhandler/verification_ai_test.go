package activeflowhandler

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"go.uber.org/mock/gomock"

	cmcall "monorepo/bin-call-manager/models/call"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	cvconversation "monorepo/bin-conversation-manager/models/conversation"
	cvmessage "monorepo/bin-conversation-manager/models/message"
	ememail "monorepo/bin-email-manager/models/email"
	mmmessage "monorepo/bin-message-manager/models/message"

	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/cachehandler"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

var (
	aiCustomer = uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	aiOther    = uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
)

const aiCallerPhone = "+821012345678"

type aiEnv struct {
	h    *activeflowHandler
	req  *requesthandler.MockRequestHandler
	vars *variablehandler.MockVariableHandler
	mr   *miniredis.Miniredis

	mu     sync.Mutex
	bodies []string // texts of the sent sms and emails
}

func newAIEnv(t *testing.T) *aiEnv {
	t.Helper()
	mc := gomock.NewController(t)
	mr := miniredis.RunT(t)
	req := requesthandler.NewMockRequestHandler(mc)
	vars := variablehandler.NewMockVariableHandler(mc)

	settle := verificationAIDigitSettle
	verificationAIDigitSettle = 0
	t.Cleanup(func() { verificationAIDigitSettle = settle })

	e := &aiEnv{req: req, vars: vars, mr: mr}
	e.h = &activeflowHandler{
		db:              dbhandler.NewHandler(nil, cachehandler.NewHandler(mr.Addr(), "", 0)),
		reqHandler:      req,
		variableHandler: vars,
	}

	return e
}

func (e *aiEnv) call(callID uuid.UUID, source commonaddress.Address, status cmcall.Status) {
	e.req.EXPECT().CallV1CallGet(gomock.Any(), callID).Return(&cmcall.Call{
		Identity:  commonidentity.Identity{ID: callID, CustomerID: aiCustomer},
		Direction: cmcall.DirectionIncoming,
		Status:    status,
		Source:    source,
	}, nil).AnyTimes()
}

func (e *aiEnv) telCall(callID uuid.UUID) {
	e.call(callID, commonaddress.Address{Type: commonaddress.TypeTel, Target: aiCallerPhone}, cmcall.StatusProgressing)
}

func (e *aiEnv) expectSMS(times int) {
	e.req.EXPECT().MessageV1MessageSendRedacted(gomock.Any(), uuid.Nil, aiCustomer, gomock.Nil(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, _, _ uuid.UUID, _ *commonaddress.Address, _ []commonaddress.Address, text string) (*mmmessage.Message, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.bodies = append(e.bodies, text)
			return &mmmessage.Message{}, nil
		}).Times(times)
}

var aiCodeRegex = regexp.MustCompile(`[0-9]{6}`)

func (e *aiEnv) lastCode(t *testing.T) string {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.bodies) == 0 {
		t.Fatalf("nothing was sent")
	}
	return aiCodeRegex.FindString(e.bodies[len(e.bodies)-1])
}

func (e *aiEnv) press(t *testing.T, callID uuid.UUID, digit string, at time.Time) *verification.AIResult {
	t.Helper()
	res, err := e.h.VerificationAIDigit(context.Background(), aiCustomer, callID, digit, at)
	if err != nil {
		t.Fatalf("digit: %v", err)
	}
	return res
}

func aiLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	out, level := logrus.StandardLogger().Out, logrus.GetLevel()
	logrus.SetOutput(buf)
	logrus.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() {
		logrus.SetOutput(out)
		logrus.SetLevel(level)
		logrus.SetOutput(io.Writer(out))
	})
	return buf
}

func assertNotLogged(t *testing.T, buf *bytes.Buffer, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if s != "" && strings.Contains(buf.String(), s) {
			t.Errorf("the logs hold %q:\n%s", s, buf.String())
		}
	}
}

func Test_VerificationAIStart_call(t *testing.T) {
	tel := commonaddress.Address{Type: commonaddress.TypeTel, Target: aiCallerPhone}
	tests := []struct {
		name     string
		customer uuid.UUID
		source   commonaddress.Address
		status   cmcall.Status
		method   verification.Method
		sends    int
		expect   verification.AIStatus
	}{
		{"sms to the caller", aiCustomer, tel, cmcall.StatusProgressing, verification.MethodSMS, 1, verification.AIStatusCodeRequired},
		{"email is not supported on a call", aiCustomer, tel, cmcall.StatusProgressing, verification.MethodEmail, 0, verification.AIStatusNotSupported},
		{"unknown method", aiCustomer, tel, cmcall.StatusProgressing, verification.Method("x"), 0, verification.AIStatusNotSupported},
		{"sip caller types a number", aiCustomer, commonaddress.Address{Type: commonaddress.TypeSIP, Target: "a@example.com"}, cmcall.StatusProgressing, verification.MethodSMS, 0, verification.AIStatusContactRequired},
		{"anonymous caller types a number", aiCustomer, commonaddress.Address{Type: commonaddress.TypeTel, Target: "anonymous"}, cmcall.StatusProgressing, verification.MethodSMS, 0, verification.AIStatusContactRequired},
		{"ended call", aiCustomer, tel, cmcall.StatusHangup, verification.MethodSMS, 0, verification.AIStatusNotSupported},
		{"call of another customer", aiOther, tel, cmcall.StatusProgressing, verification.MethodSMS, 0, verification.AIStatusNotSupported},
		{"no customer", uuid.Nil, tel, cmcall.StatusProgressing, verification.MethodSMS, 0, verification.AIStatusNotSupported},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAIEnv(t)
			logs := aiLogs(t)
			callID := uuid.Must(uuid.NewV4())
			e.call(callID, tt.source, tt.status)
			e.expectSMS(tt.sends)

			res, err := e.h.VerificationAIStart(context.Background(), tt.customer, verification.ReferenceTypeCall, callID, uuid.Nil, tt.method)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.Status != tt.expect {
				t.Errorf("status: %s, expected: %s", res.Status, tt.expect)
			}
			if res.Target == aiCallerPhone {
				t.Errorf("the target is not masked")
			}
			if tt.sends > 0 {
				assertNotLogged(t, logs, e.lastCode(t), aiCallerPhone)
			}
		})
	}
}

// The keys arrive out of order, twice, and are handled by two instances. The code is checked once, and the next call
// is not verified.
func Test_VerificationAIDigit_orderAndReplicas(t *testing.T) {
	e := newAIEnv(t)
	logs := aiLogs(t)
	ctx := context.Background()
	callID := uuid.Must(uuid.NewV4())
	e.telCall(callID)
	e.expectSMS(1)

	if res := e.press(t, callID, "1", time.Now()); res.Consumed {
		t.Fatalf("a key without a verification must not be consumed")
	}

	if _, err := e.h.VerificationAIStart(ctx, aiCustomer, verification.ReferenceTypeCall, callID, uuid.Nil, verification.MethodSMS); err != nil {
		t.Fatalf("start: %v", err)
	}
	code := e.lastCode(t)
	second := &activeflowHandler{
		db:         dbhandler.NewHandler(nil, cachehandler.NewHandler(e.mr.Addr(), "", 0)),
		reqHandler: e.req,
	}

	base := time.Now()
	order := []int{3, 0, 5, 1, 4, 2}
	results := make(chan *verification.AIResult, len(order)*2)
	wg := sync.WaitGroup{}
	for _, i := range order {
		for _, h := range []*activeflowHandler{e.h, second} {
			wg.Add(1)
			go func(h *activeflowHandler, i int) {
				defer wg.Done()
				res, err := h.VerificationAIDigit(ctx, aiCustomer, callID, string(code[i]), base.Add(time.Duration(i)*time.Millisecond))
				if err != nil {
					t.Errorf("digit: %v", err)
					return
				}
				results <- res
			}(h, i)
		}
	}
	wg.Wait()
	close(results)

	verified, outcomes := 0, 0
	for res := range results {
		if !res.Consumed {
			t.Errorf("every key of the code is consumed: %+v", res)
		}
		if res.Status != verification.AIStatusNone {
			outcomes++
		}
		if res.Status == verification.AIStatusVerified {
			verified++
		}
	}
	if verified != 1 || outcomes != 1 {
		t.Fatalf("expected one verification and one outcome, got %d and %d", verified, outcomes)
	}

	got, err := e.h.VerificationAIGet(ctx, aiCustomer, verification.ReferenceTypeCall, callID)
	if err != nil || !got.Verified || got.PhoneNumber != aiCallerPhone {
		t.Fatalf("not verified: %+v, %v", got, err)
	}
	// a key that was pressed before the completion and is handled late stays consumed; a later one is a normal key.
	if res := e.press(t, callID, "#", base.Add(2*time.Millisecond)); !res.Consumed {
		t.Errorf("a late key must be consumed")
	}
	if res := e.press(t, callID, "1", base.Add(time.Minute)); res.Consumed {
		t.Errorf("a key after the verification is a normal key")
	}

	// a new call starts from nothing.
	next := uuid.Must(uuid.NewV4())
	e.telCall(next)
	if got, err := e.h.VerificationAIGet(ctx, aiCustomer, verification.ReferenceTypeCall, next); err != nil || got.Verified {
		t.Errorf("a new call must not be verified: %+v, %v", got, err)
	}
	assertNotLogged(t, logs, code, aiCallerPhone)
}

// A number is typed: '#' is handled before the last digit of the number, '*' restarts, and the send is done once.
func Test_VerificationAIDigit_typedNumber(t *testing.T) {
	e := newAIEnv(t)
	verificationAIDigitSettle = 200 * time.Millisecond
	ctx := context.Background()
	callID := uuid.Must(uuid.NewV4())
	e.call(callID, commonaddress.Address{Type: commonaddress.TypeExtension, Target: "1000"}, cmcall.StatusProgressing)
	e.expectSMS(1)

	res, err := e.h.VerificationAIStart(ctx, aiCustomer, verification.ReferenceTypeCall, callID, uuid.Nil, verification.MethodSMS)
	if err != nil || res.Status != verification.AIStatusContactRequired {
		t.Fatalf("start: %+v, %v", res, err)
	}

	base := time.Now()
	at := func(i int) time.Time { return base.Add(time.Duration(i) * time.Millisecond) }
	e.press(t, callID, "9", at(1))
	e.press(t, callID, "*", at(2))

	number := "821012345678"
	for i := 0; i < len(number)-1; i++ {
		e.press(t, callID, string(number[i]), at(10+i))
	}
	done := make(chan *verification.AIResult)
	go func() {
		r, errDigit := e.h.VerificationAIDigit(ctx, aiCustomer, callID, "#", at(100))
		if errDigit != nil {
			t.Errorf("digit: %v", errDigit)
		}
		done <- r
	}()
	time.Sleep(20 * time.Millisecond)
	e.press(t, callID, string(number[len(number)-1]), at(10+len(number)-1))

	got := <-done
	if got.Status != verification.AIStatusCodeRequired || !got.Consumed {
		t.Fatalf("result: %+v", got)
	}
	if strings.Contains(got.Target, "10123456") {
		t.Errorf("the target is not masked: %s", got.Target)
	}
	// the redelivered '#' does nothing.
	if r := e.press(t, callID, "#", at(100)); !r.Consumed || r.Status != verification.AIStatusNone {
		t.Errorf("redelivered key: %+v", r)
	}
}

func Test_VerificationAIStart_call_again(t *testing.T) {
	e := newAIEnv(t)
	ctx := context.Background()
	callID := uuid.Must(uuid.NewV4())
	e.telCall(callID)
	e.expectSMS(1)

	now := time.Now()
	smsCodeNow = func() time.Time { return now }
	t.Cleanup(func() { smsCodeNow = time.Now })

	start := func() verification.AIStatus {
		res, err := e.h.VerificationAIStart(ctx, aiCustomer, verification.ReferenceTypeCall, callID, uuid.Nil, verification.MethodSMS)
		if err != nil {
			t.Fatalf("start: %v", err)
		}
		return res.Status
	}
	if got := start(); got != verification.AIStatusCodeRequired {
		t.Fatalf("first: %s", got)
	}
	if got := start(); got != verification.AIStatusCodeRequired {
		t.Errorf("before the cooldown the code is still waited for: %s", got)
	}
	now = now.Add(verification.Cooldown)
	if got := start(); got != verification.AIStatusContactRequired {
		t.Errorf("after the cooldown another number is typed: %s", got)
	}
}

// The number limit and the daily limit of the customer are not reset by a new call.
func Test_VerificationAIStart_limits(t *testing.T) {
	e := newAIEnv(t)
	ctx := context.Background()
	e.expectSMS(verification.Number10mMax)

	now := time.Date(2026, 12, 29, 12, 1, 0, 0, time.UTC)
	smsCodeNow = func() time.Time { return now }
	t.Cleanup(func() { smsCodeNow = time.Now })

	start := func() *verification.AIResult {
		callID := uuid.Must(uuid.NewV4())
		e.telCall(callID)
		res, err := e.h.VerificationAIStart(ctx, aiCustomer, verification.ReferenceTypeCall, callID, uuid.Nil, verification.MethodSMS)
		if err != nil {
			t.Fatalf("start: %v", err)
		}
		return res
	}
	for i := 0; i < verification.Number10mMax; i++ {
		if res := start(); res.Status != verification.AIStatusCodeRequired {
			t.Fatalf("send %d: %+v", i, res)
		}
	}
	if res := start(); res.Status != verification.AIStatusFailed || res.Reason != string(verification.ReasonRateLimited) {
		t.Errorf("number limit: %+v", res)
	}

	key := fmt.Sprintf("verify:widget:%s:%d", aiCustomer, now.Unix()/86400)
	if !e.mr.Exists(key) {
		t.Fatalf("the daily counter of the customer is not used: %v", e.mr.Keys())
	}
	if err := e.mr.Set(key, fmt.Sprint(verification.WidgetDailyMax)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * verification.Number24hWindow)
	key = fmt.Sprintf("verify:widget:%s:%d", aiCustomer, now.Unix()/86400)
	if err := e.mr.Set(key, fmt.Sprint(verification.WidgetDailyMax)); err != nil {
		t.Fatal(err)
	}
	if res := start(); res.Status != verification.AIStatusFailed || res.Reason != string(verification.ReasonDailyCap) {
		t.Errorf("daily limit: %+v", res)
	}
}

func Test_VerificationAIGet_refusals(t *testing.T) {
	ctx := context.Background()

	t.Run("expired state", func(t *testing.T) {
		e := newAIEnv(t)
		callID := uuid.Must(uuid.NewV4())
		e.telCall(callID)
		e.mr.HSet("verify:state:"+callID.String(), "state", "verified", "phone", aiCallerPhone, "expire_ms", fmt.Sprint(time.Now().Add(-time.Second).UnixMilli()))
		res, err := e.h.VerificationAIGet(ctx, aiCustomer, verification.ReferenceTypeCall, callID)
		if err != nil || res.Verified || res.PhoneNumber != "" {
			t.Errorf("an expired state is not verified: %+v, %v", res, err)
		}
	})
	t.Run("store failure", func(t *testing.T) {
		e := newAIEnv(t)
		callID := uuid.Must(uuid.NewV4())
		e.telCall(callID)
		e.mr.SetError("broken")
		if res, err := e.h.VerificationAIGet(ctx, aiCustomer, verification.ReferenceTypeCall, callID); err == nil {
			t.Errorf("a store failure is an error: %+v", res)
		}
	})
	t.Run("call read failure", func(t *testing.T) {
		e := newAIEnv(t)
		callID := uuid.Must(uuid.NewV4())
		e.req.EXPECT().CallV1CallGet(gomock.Any(), callID).Return(nil, fmt.Errorf("down"))
		if res, err := e.h.VerificationAIGet(ctx, aiCustomer, verification.ReferenceTypeCall, callID); err == nil {
			t.Errorf("a read failure is an error: %+v", res)
		}
	})
	t.Run("empty id and unknown type", func(t *testing.T) {
		e := newAIEnv(t)
		for _, refType := range []verification.ReferenceType{verification.ReferenceTypeCall, "task"} {
			res, err := e.h.VerificationAIGet(ctx, aiCustomer, refType, uuid.Nil)
			if err != nil || res.Verified {
				t.Errorf("empty id: %+v, %v", res, err)
			}
		}
		if res, err := e.h.VerificationAIGet(ctx, aiCustomer, "task", uuid.Must(uuid.NewV4())); err != nil || res.Verified {
			t.Errorf("unknown type: %+v, %v", res, err)
		}
	})
	t.Run("conversation of another channel", func(t *testing.T) {
		e := newAIEnv(t)
		id := uuid.Must(uuid.NewV4())
		e.req.EXPECT().ConversationV1ConversationGet(gomock.Any(), id).Return(&cvconversation.Conversation{
			Identity: commonidentity.Identity{ID: id, CustomerID: aiCustomer},
			Type:     cvconversation.TypeMessage,
		}, nil)
		if res, err := e.h.VerificationAIGet(ctx, aiCustomer, verification.ReferenceTypeConversation, id); err != nil || res.Verified {
			t.Errorf("not a webchat: %+v, %v", res, err)
		}
	})
}

type aiWebchat struct {
	*aiEnv
	conversationID uuid.UUID
	activeflowID   uuid.UUID
	widgetID       uuid.UUID
}

func newAIWebchat(t *testing.T) *aiWebchat {
	t.Helper()
	w := &aiWebchat{aiEnv: newAIEnv(t), conversationID: uuid.Must(uuid.NewV4()), activeflowID: uuid.Must(uuid.NewV4()), widgetID: uuid.Must(uuid.NewV4())}
	w.req.EXPECT().ConversationV1ConversationGet(gomock.Any(), w.conversationID).Return(&cvconversation.Conversation{
		Identity: commonidentity.Identity{ID: w.conversationID, CustomerID: aiCustomer},
		Type:     cvconversation.TypeWebchat,
		Self:     commonaddress.Address{Target: w.widgetID.String()},
	}, nil).AnyTimes()

	return w
}

// message runs the input step for a visitor message. scrubbed tells whether the variable must be emptied.
func (w *aiWebchat) message(t *testing.T, text string, scrubbed bool) *verification.AIResult {
	t.Helper()
	messageID := uuid.Must(uuid.NewV4())
	w.vars.EXPECT().Get(gomock.Any(), w.activeflowID).Return(&variable.Variable{Variables: map[string]string{
		variableActiveflowReferenceID: w.conversationID.String(),
		verificationVariableMessageID: messageID.String(),
		verificationVariableText:      text,
	}}, nil).Times(2)
	w.req.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(1), gomock.Any()).Return([]cvmessage.Message{{
		Identity:       commonidentity.Identity{ID: messageID},
		ConversationID: w.conversationID,
		Direction:      cvmessage.DirectionIncoming,
		Text:           text,
	}}, nil)
	if scrubbed {
		w.vars.EXPECT().SetVariable(gomock.Any(), w.activeflowID, map[string]string{verificationVariableText: ""}).Return(nil)
	}
	res, err := w.h.VerificationAIInput(context.Background(), aiCustomer, w.conversationID, w.activeflowID)
	if err != nil {
		t.Fatalf("input: %v", err)
	}
	return res
}

func (w *aiWebchat) start(t *testing.T, method verification.Method) *verification.AIResult {
	t.Helper()
	res, err := w.h.VerificationAIStart(context.Background(), aiCustomer, verification.ReferenceTypeConversation, w.conversationID, w.activeflowID, method)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return res
}

func Test_VerificationAIInput(t *testing.T) {
	w := newAIWebchat(t)
	logs := aiLogs(t)
	w.expectSMS(1)

	// without a session nothing is read.
	if res, err := w.h.VerificationAIInput(context.Background(), aiCustomer, w.conversationID, w.activeflowID); err != nil || res.Consumed {
		t.Fatalf("no session: %+v, %v", res, err)
	}
	if res := w.start(t, verification.MethodSMS); res.Status != verification.AIStatusContactRequired {
		t.Fatalf("start: %+v", res)
	}
	if res := w.message(t, "why do you need my number?", false); res.Consumed {
		t.Fatalf("a question is passed: %+v", res)
	}
	res := w.message(t, "my number is +82 10-1234-5678 thanks", true)
	if !res.Consumed || res.Status != verification.AIStatusCodeRequired || strings.Contains(res.Message, "1234") {
		t.Fatalf("contact: %+v", res)
	}
	code := w.lastCode(t)

	if res := w.start(t, verification.MethodSMS); res.Status != verification.AIStatusCodeRequired {
		t.Errorf("a code waits: %+v", res)
	}
	if res := w.message(t, "how long does it take? 5 minutes?", false); res.Consumed {
		t.Fatalf("a question is passed: %+v", res)
	}
	// more digits than a code: it does not reach the AI and no attempt is used.
	res = w.message(t, "코드는 "+code+"5", true)
	if !res.Consumed || res.Status != verification.AIStatusCodeRequired || strings.Contains(res.Message, code) {
		t.Fatalf("digits: %+v", res)
	}
	res = w.message(t, "코드는 "+code+"이에요, 주문 확인해 주세요", true)
	if !res.Consumed || res.Status != verification.AIStatusVerified || strings.Contains(res.Message, code) || !strings.Contains(res.Message, "주문 확인") {
		t.Fatalf("code: %+v", res)
	}

	got, err := w.h.VerificationAIGet(context.Background(), aiCustomer, verification.ReferenceTypeConversation, w.conversationID)
	if err != nil || got.PhoneNumber != aiCallerPhone {
		t.Fatalf("not verified: %+v, %v", got, err)
	}
	if res, err := w.h.VerificationAIInput(context.Background(), aiCustomer, w.conversationID, w.activeflowID); err != nil || res.Consumed {
		t.Errorf("done session: %+v, %v", res, err)
	}
	assertNotLogged(t, logs, code, aiCallerPhone)
}

func Test_VerificationAIInput_wrongCodeAndScrubFailure(t *testing.T) {
	w := newAIWebchat(t)
	w.req.EXPECT().EmailV1EmailSendRedacted(gomock.Any(), aiCustomer, w.activeflowID, gomock.Any(), gomock.Any(), gomock.Any()).Return(&ememail.Email{}, nil)

	w.start(t, verification.MethodEmail)
	res := w.message(t, "제 메일은 visitor@example.com입니다", true)
	if res.Status != verification.AIStatusCodeRequired || strings.Contains(res.Message, "visitor@") || res.Target != "v***@example.com" {
		t.Fatalf("email: %+v", res)
	}
	res = w.message(t, "00 00 00", true)
	if res.Status != verification.AIStatusCodeRequired && res.Status != verification.AIStatusVerified {
		t.Fatalf("wrong code: %+v", res)
	}

	// the variable can not be emptied: the AI must not run.
	messageID := uuid.Must(uuid.NewV4())
	w.vars.EXPECT().Get(gomock.Any(), w.activeflowID).Return(&variable.Variable{Variables: map[string]string{
		variableActiveflowReferenceID: w.conversationID.String(),
		verificationVariableMessageID: messageID.String(),
	}}, nil).Times(2)
	w.req.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(1), gomock.Any()).Return([]cvmessage.Message{{
		Identity: commonidentity.Identity{ID: messageID}, ConversationID: w.conversationID, Direction: cvmessage.DirectionIncoming, Text: "123456",
	}}, nil)
	w.vars.EXPECT().SetVariable(gomock.Any(), w.activeflowID, gomock.Any()).Return(fmt.Errorf("down"))
	if res, err := w.h.VerificationAIInput(context.Background(), aiCustomer, w.conversationID, w.activeflowID); err == nil {
		t.Errorf("expected an error: %+v", res)
	}
}

func Test_verificationAICode(t *testing.T) {
	// numbers that are not a split code are not read as one.
	for _, text := range []string{"2026-12-29", "12/31/2026", "1,000,000 won", "82 10 1234 5678"} {
		if code, _ := verificationAICode(text, 6); code != "" {
			t.Errorf("%q: %q", text, code)
		}
	}
	for _, text := range []string{"123 - 456", "(123) 456", "123~456", "123\n\n\n456", "123 456 5 minutes", "123-456 (1 try)"} {
		if code, long := verificationAICode(text, 6); !long || code != "123456" || strings.ContainsAny(verificationAIRedact(text), "0123456789") {
			t.Errorf("%q: %q, %v, %q", text, code, long, verificationAIRedact(text))
		}
	}

	tests := []struct {
		text string
		code string
		long bool
	}{
		{"123456", "123456", true},
		{"the code is 123456.", "123456", true},
		{"123 456", "123456", true},
		{"123-456", "123456", true},
		{"1 2 3 4 5 6", "123456", true},
		{"123\n456", "123456", true},
		{"１２３４５６", "123456", true},
		{"123456 5 minutes left?", "123456", true},
		{"1234567", "", true},
		{"order 12345 please", "", false},
		{"see you at 5", "", false},
	}
	for _, tt := range tests {
		code, long := verificationAICode(tt.text, 6)
		if code != tt.code || long != tt.long {
			t.Errorf("%q: got (%q, %v), expected (%q, %v)", tt.text, code, long, tt.code, tt.long)
		}
		if long && strings.Contains(verificationAIRedact(tt.text), "1234") {
			t.Errorf("%q: the redacted text holds digits: %q", tt.text, verificationAIRedact(tt.text))
		}
	}
}
