package activeflowhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"go.uber.org/mock/gomock"

	cmcall "monorepo/bin-call-manager/models/call"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	cvconversation "monorepo/bin-conversation-manager/models/conversation"
	mmmessage "monorepo/bin-message-manager/models/message"

	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

var errAIStore = errors.New("down")

type aiMockEnv struct {
	h    *activeflowHandler
	db   *dbhandler.MockDBHandler
	req  *requesthandler.MockRequestHandler
	vars *variablehandler.MockVariableHandler
	id   uuid.UUID
}

func newAIMockEnv(t *testing.T) *aiMockEnv {
	t.Helper()
	mc := gomock.NewController(t)
	e := &aiMockEnv{
		db:   dbhandler.NewMockDBHandler(mc),
		req:  requesthandler.NewMockRequestHandler(mc),
		vars: variablehandler.NewMockVariableHandler(mc),
		id:   uuid.Must(uuid.NewV4()),
	}
	e.h = &activeflowHandler{db: e.db, reqHandler: e.req, variableHandler: e.vars}

	settle := verificationAIDigitSettle
	verificationAIDigitSettle = 0
	t.Cleanup(func() { verificationAIDigitSettle = settle })

	return e
}

func (e *aiMockEnv) call(err error) {
	e.req.EXPECT().CallV1CallGet(gomock.Any(), e.id).Return(&cmcall.Call{
		Identity:    commonidentity.Identity{ID: e.id, CustomerID: aiCustomer},
		Direction:   cmcall.DirectionOutgoing,
		Status:      cmcall.StatusProgressing,
		Destination: commonaddress.Address{Type: commonaddress.TypeTel, Target: aiCallerPhone},
	}, err).AnyTimes()
}

func (e *aiMockEnv) state(st *verification.Status, err error) {
	e.db.EXPECT().VerificationStatusGet(gomock.Any(), e.id, gomock.Any()).Return(st, err)
}

func (e *aiMockEnv) session(s *verification.AISession, err error) {
	e.db.EXPECT().VerificationAISessionGet(gomock.Any(), gomock.Any(), e.id).Return(s, err)
}

func (e *aiMockEnv) set(err error) {
	e.db.EXPECT().VerificationAISessionSet(gomock.Any(), gomock.Any(), e.id, gomock.Any()).Return(err)
}

func Test_VerificationAIStart_errors(t *testing.T) {
	ctx := context.Background()
	start := func(e *aiMockEnv, referenceType verification.ReferenceType) (*verification.AIResult, error) {
		return e.h.VerificationAIStart(ctx, aiCustomer, referenceType, e.id, uuid.Nil, verification.MethodSMS)
	}
	none := &verification.Status{}
	verified := &verification.Status{State: verification.StateVerified, PhoneNumber: aiCallerPhone, ExpireAt: time.Now().Add(time.Hour)}
	verifiedEmail := &verification.Status{Email: &verification.EmailStatus{State: verification.StateVerified, Email: "a@example.com", ExpireAt: time.Now().Add(time.Hour)}}

	tests := []struct {
		name          string
		referenceType verification.ReferenceType
		prepare       func(e *aiMockEnv)
		status        verification.AIStatus // empty: an error is expected
	}{
		{"call read", verification.ReferenceTypeCall, func(e *aiMockEnv) { e.call(errAIStore) }, ""},
		{"state read", verification.ReferenceTypeCall, func(e *aiMockEnv) { e.call(nil); e.state(nil, errAIStore) }, ""},
		{"verified by phone", verification.ReferenceTypeCall, func(e *aiMockEnv) { e.call(nil); e.state(verified, nil) }, verification.AIStatusVerified},
		{"verified by email", verification.ReferenceTypeCall, func(e *aiMockEnv) { e.call(nil); e.state(verifiedEmail, nil) }, verification.AIStatusVerified},
		{"session read", verification.ReferenceTypeCall, func(e *aiMockEnv) { e.call(nil); e.state(none, nil); e.session(nil, errAIStore) }, ""},
		{"waits for a contact", verification.ReferenceTypeCall, func(e *aiMockEnv) {
			e.call(nil)
			e.state(none, nil)
			e.session(&verification.AISession{Phase: verification.AIPhaseContact}, nil)
		}, verification.AIStatusContactRequired},
		{"conversation read", verification.ReferenceTypeConversation, func(e *aiMockEnv) {
			e.req.EXPECT().ConversationV1ConversationGet(gomock.Any(), e.id).Return(nil, errAIStore)
		}, ""},
		{"conversation of another channel", verification.ReferenceTypeConversation, func(e *aiMockEnv) {
			e.req.EXPECT().ConversationV1ConversationGet(gomock.Any(), e.id).Return(&cvconversation.Conversation{
				Identity: commonidentity.Identity{ID: e.id, CustomerID: aiCustomer},
				Type:     cvconversation.TypeLine,
			}, nil)
		}, verification.AIStatusNotSupported},
		{"ask write", verification.ReferenceTypeConversation, func(e *aiMockEnv) {
			e.req.EXPECT().ConversationV1ConversationGet(gomock.Any(), e.id).Return(&cvconversation.Conversation{
				Identity: commonidentity.Identity{ID: e.id, CustomerID: aiCustomer},
				Type:     cvconversation.TypeWebchat,
				Self:     commonaddress.Address{Target: aiOther.String()},
			}, nil)
			e.state(none, nil)
			e.session(nil, nil)
			e.set(errAIStore)
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAIMockEnv(t)
			tt.prepare(e)
			res, err := start(e, tt.referenceType)
			if tt.status == "" {
				if err == nil {
					t.Errorf("expected an error: %+v", res)
				}
				return
			}
			if err != nil || res.Status != tt.status {
				t.Errorf("got: %+v, %v", res, err)
			}
		})
	}
}

// The outcomes of a send move the session.
func Test_verificationAISend_outcomes(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name     string
		result   verification.ReserveResult
		sendErr  error
		setErr   error
		sets     int
		status   verification.AIStatus
		hasError bool
	}{
		{name: "session write failure", result: verification.ReserveOK, sets: 1, setErr: errAIStore, hasError: true},
		{name: "already verified", result: verification.ReserveAlreadyVerified, status: verification.AIStatusVerified},
		{name: "rate limited", result: verification.ReserveRateLimited, status: verification.AIStatusFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAIMockEnv(t)
			e.db.EXPECT().VerificationReserve(gomock.Any(), gomock.Any()).Return(&verification.Reserved{Result: tt.result}, nil).AnyTimes()
			e.req.EXPECT().MessageV1MessageSendRedacted(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&mmmessage.Message{}, tt.sendErr).AnyTimes()
			e.db.EXPECT().VerificationStatusGet(gomock.Any(), e.id, gomock.Any()).Return(&verification.Status{}, nil).AnyTimes()
			e.db.EXPECT().VerificationAISessionSet(gomock.Any(), gomock.Any(), e.id, gomock.Any()).Return(tt.setErr).Times(tt.sets)

			res, err := e.h.verificationAISend(ctx, logrus.NewEntry(logrus.New()), &verificationAIReference{referenceType: verification.ReferenceTypeCall, referenceID: e.id, customerID: aiCustomer, limitID: aiCustomer}, verification.MethodSMS, aiCallerPhone, nil)
			if tt.hasError != (err != nil) {
				t.Fatalf("error: %v", err)
			}
			if err == nil && res.Status != tt.status {
				t.Errorf("status: %+v", res)
			}
		})
	}
}

func Test_verificationAIAttempt(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		method verification.Method
		result verification.VerifyResult
		err    error
		setErr error
		status verification.AIStatus
		phase  verification.AIPhase // empty: the session is not written
	}{
		{name: "sms success", method: verification.MethodSMS, result: verification.ResultSuccess, status: verification.AIStatusVerified, phase: verification.AIPhaseDone},
		{name: "sms mismatch", method: verification.MethodSMS, result: verification.ResultMismatch, status: verification.AIStatusCodeRequired},
		{name: "sms locked", method: verification.MethodSMS, result: verification.ResultLocked, status: verification.AIStatusFailed, phase: verification.AIPhaseContact},
		{name: "email success", method: verification.MethodEmail, result: verification.ResultSuccess, status: verification.AIStatusVerified, phase: verification.AIPhaseDone},
		{name: "sms store", method: verification.MethodSMS, err: errAIStore},
		{name: "email store", method: verification.MethodEmail, err: errAIStore},
		{name: "session write", method: verification.MethodSMS, result: verification.ResultSuccess, setErr: errAIStore, phase: verification.AIPhaseDone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAIMockEnv(t)
			if tt.method == verification.MethodEmail {
				e.db.EXPECT().VerificationEmailAttempt(gomock.Any(), e.id, "123456", verification.ConversationMax, gomock.Any()).Return(&verification.EmailVerified{Result: tt.result}, tt.err)
			} else {
				e.db.EXPECT().VerificationAttempt(gomock.Any(), e.id, "123456", verification.ConversationMax, gomock.Any()).Return(&verification.Verified{Result: tt.result}, tt.err)
			}
			if tt.phase != "" {
				e.db.EXPECT().VerificationAISessionSet(gomock.Any(), gomock.Any(), e.id, gomock.Any()).DoAndReturn(
					func(_ context.Context, _ verification.ReferenceType, _ uuid.UUID, s *verification.AISession) error {
						if s.Phase != tt.phase {
							t.Errorf("phase: %s", s.Phase)
						}
						return tt.setErr
					})
			}

			res, err := e.h.verificationAIAttempt(ctx, &verificationAIReference{referenceType: verification.ReferenceTypeCall, referenceID: e.id}, &verification.AISession{Method: tt.method, Phase: verification.AIPhaseCode}, "123456")
			if (tt.err != nil || tt.setErr != nil) != (err != nil) {
				t.Fatalf("error: %v", err)
			}
			if err == nil && res.Status != tt.status {
				t.Errorf("status: %+v", res)
			}
		})
	}
}

func Test_VerificationAIDigit_errors(t *testing.T) {
	ctx := context.Background()
	code := &verification.AISession{Phase: verification.AIPhaseCode, CodeLength: 6}

	tests := []struct {
		name     string
		digit    string
		prepare  func(e *aiMockEnv)
		consumed bool
		hasError bool
	}{
		{name: "session read", digit: "1", prepare: func(e *aiMockEnv) { e.session(nil, errAIStore) }, hasError: true},
		{name: "call read", digit: "1", prepare: func(e *aiMockEnv) { e.session(code, nil); e.call(errAIStore) }, hasError: true},
		{name: "unknown key", digit: "A", consumed: true, prepare: func(e *aiMockEnv) { e.session(code, nil); e.call(nil) }},
		{name: "add", digit: "1", hasError: true, prepare: func(e *aiMockEnv) {
			e.session(code, nil)
			e.call(nil)
			e.db.EXPECT().VerificationAIDigitAdd(gomock.Any(), gomock.Any(), e.id, gomock.Any(), "1", gomock.Any()).Return(verification.DigitResult(""), errAIStore)
		}},
		{name: "claim", digit: "1", hasError: true, prepare: func(e *aiMockEnv) {
			e.session(code, nil)
			e.call(nil)
			e.db.EXPECT().VerificationAIDigitAdd(gomock.Any(), gomock.Any(), e.id, gomock.Any(), "1", gomock.Any()).Return(verification.DigitResultReady, nil)
			e.db.EXPECT().VerificationAIDigitClaim(gomock.Any(), gomock.Any(), e.id, gomock.Any()).Return("", errAIStore)
		}},
		{name: "claimed by another", digit: "1", consumed: true, prepare: func(e *aiMockEnv) {
			e.session(code, nil)
			e.call(nil)
			e.db.EXPECT().VerificationAIDigitAdd(gomock.Any(), gomock.Any(), e.id, gomock.Any(), "1", gomock.Any()).Return(verification.DigitResultReady, nil)
			e.db.EXPECT().VerificationAIDigitClaim(gomock.Any(), gomock.Any(), e.id, gomock.Any()).Return("", nil)
		}},
		{name: "session read after the claim", digit: "1", hasError: true, prepare: func(e *aiMockEnv) {
			gomock.InOrder(
				e.db.EXPECT().VerificationAISessionGet(gomock.Any(), gomock.Any(), e.id).Return(code, nil),
				e.db.EXPECT().VerificationAISessionGet(gomock.Any(), gomock.Any(), e.id).Return(nil, errAIStore),
			)
			e.call(nil)
			e.db.EXPECT().VerificationAIDigitAdd(gomock.Any(), gomock.Any(), e.id, gomock.Any(), "1", gomock.Any()).Return(verification.DigitResultReady, nil)
			e.db.EXPECT().VerificationAIDigitClaim(gomock.Any(), gomock.Any(), e.id, gomock.Any()).Return("123456", nil)
			e.db.EXPECT().VerificationAIDigitRelease(gomock.Any(), gomock.Any(), e.id, gomock.Any()).Return(errAIStore)
		}},
		{name: "session gone after the claim", digit: "1", consumed: true, prepare: func(e *aiMockEnv) {
			gomock.InOrder(
				e.db.EXPECT().VerificationAISessionGet(gomock.Any(), gomock.Any(), e.id).Return(code, nil),
				e.db.EXPECT().VerificationAISessionGet(gomock.Any(), gomock.Any(), e.id).Return(nil, nil),
			)
			e.call(nil)
			e.db.EXPECT().VerificationAIDigitAdd(gomock.Any(), gomock.Any(), e.id, gomock.Any(), "1", gomock.Any()).Return(verification.DigitResultReady, nil)
			e.db.EXPECT().VerificationAIDigitClaim(gomock.Any(), gomock.Any(), e.id, gomock.Any()).Return("123456", nil)
			e.db.EXPECT().VerificationAIDigitRelease(gomock.Any(), gomock.Any(), e.id, gomock.Any()).Return(errAIStore)
		}},
		{name: "check failure", digit: "1", hasError: true, prepare: func(e *aiMockEnv) {
			e.db.EXPECT().VerificationAISessionGet(gomock.Any(), gomock.Any(), e.id).Return(code, nil).Times(2)
			e.call(nil)
			e.db.EXPECT().VerificationAIDigitAdd(gomock.Any(), gomock.Any(), e.id, gomock.Any(), "1", gomock.Any()).Return(verification.DigitResultReady, nil)
			e.db.EXPECT().VerificationAIDigitClaim(gomock.Any(), gomock.Any(), e.id, gomock.Any()).Return("123456", nil)
			e.db.EXPECT().VerificationAIDigitRelease(gomock.Any(), gomock.Any(), e.id, gomock.Any()).Return(errAIStore)
			e.db.EXPECT().VerificationAttempt(gomock.Any(), e.id, "123456", gomock.Any(), gomock.Any()).Return(nil, errAIStore)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAIMockEnv(t)
			tt.prepare(e)
			res, err := e.h.VerificationAIDigit(ctx, aiCustomer, e.id, tt.digit, time.Time{})
			if tt.hasError != (err != nil) {
				t.Fatalf("error: %v", err)
			}
			if err == nil && res.Consumed != tt.consumed {
				t.Errorf("result: %+v", res)
			}
		})
	}
}

func Test_VerificationAIInput_errors(t *testing.T) {
	ctx := context.Background()
	contact := &verification.AISession{Method: verification.MethodSMS, Phase: verification.AIPhaseContact}

	webchat := func(e *aiMockEnv) {
		e.req.EXPECT().ConversationV1ConversationGet(gomock.Any(), e.id).Return(&cvconversation.Conversation{
			Identity: commonidentity.Identity{ID: e.id, CustomerID: aiCustomer},
			Type:     cvconversation.TypeWebchat,
			Self:     commonaddress.Address{Target: aiOther.String()},
		}, nil)
	}
	tests := []struct {
		name    string
		prepare func(e *aiMockEnv)
	}{
		{"session read", func(e *aiMockEnv) { e.session(nil, errAIStore) }},
		{"conversation read", func(e *aiMockEnv) {
			e.session(contact, nil)
			e.req.EXPECT().ConversationV1ConversationGet(gomock.Any(), e.id).Return(nil, errAIStore)
		}},
		{"not a webchat", func(e *aiMockEnv) {
			e.session(contact, nil)
			e.req.EXPECT().ConversationV1ConversationGet(gomock.Any(), e.id).Return(&cvconversation.Conversation{
				Identity: commonidentity.Identity{ID: e.id, CustomerID: aiCustomer},
				Type:     cvconversation.TypeLine,
			}, nil)
		}},
		{"variables", func(e *aiMockEnv) {
			e.session(contact, nil)
			webchat(e)
			e.vars.EXPECT().Get(gomock.Any(), gomock.Any()).Return(nil, errAIStore)
		}},
		{"run of another conversation", func(e *aiMockEnv) {
			e.session(contact, nil)
			webchat(e)
			e.vars.EXPECT().Get(gomock.Any(), gomock.Any()).Return(&variable.Variable{Variables: map[string]string{variableActiveflowReferenceID: aiOther.String()}}, nil)
		}},
		{"message read", func(e *aiMockEnv) {
			e.session(contact, nil)
			webchat(e)
			e.vars.EXPECT().Get(gomock.Any(), gomock.Any()).Return(&variable.Variable{Variables: map[string]string{
				variableActiveflowReferenceID: e.id.String(), verificationVariableMessageID: aiOther.String(),
			}}, nil).Times(2)
			e.req.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(1), gomock.Any()).Return(nil, errAIStore)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAIMockEnv(t)
			tt.prepare(e)
			if res, err := e.h.VerificationAIInput(ctx, aiCustomer, e.id, uuid.Nil); err == nil {
				t.Errorf("expected an error: %+v", res)
			}
		})
	}
}

func Test_verificationAIMask(t *testing.T) {
	for in, expect := range map[string]string{"": "", "@example.com": "***@example.com", "ab@example.com": "a***@example.com"} {
		if got := verificationAIMask(in); got != expect {
			t.Errorf("%q: %q", in, got)
		}
	}
	if got := verificationAIContact("mail me at nobody@", verification.MethodEmail); got != "" {
		t.Errorf("email: %q", got)
	}
	if got := verificationAIContact("call +1234567890123456789012", verification.MethodSMS); got != "" {
		t.Errorf("phone: %q", got)
	}
}
