package activeflowhandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	"monorepo/bin-common-handler/pkg/requesthandler"

	mmmessage "monorepo/bin-message-manager/models/message"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/verification"
)

// The sms of every verification action is sent redacted, so that message-manager does not store its text. The mocks of
// these tests expect no ordinary send: a call of it fails the test.

const (
	smsRedactedSource = "+15550100999"
	smsRedactedDest   = "+15550100001"
)

func smsRedactedSourceOption() map[string]any {
	return map[string]any{"type": "tel", "target": smsRedactedSource}
}

func Test_verificationSMS_isSentRedacted(t *testing.T) {
	expectSource := commonaddress.Address{Type: commonaddress.TypeTel, Target: smsRedactedSource}

	t.Run("sms_code_issue", func(t *testing.T) {
		smsTestFixedRand(t)
		m := smsTestSetup(t)
		ctx := context.Background()
		af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{
			"phone_number": smsRedactedDest,
			"source":       smsRedactedSourceOption(),
			"message":      "Acme Corp. code: ${verify.code}.",
		})

		m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
		m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).Return(&verification.Reserved{Result: verification.ReserveOK}, nil)
		m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, &expectSource,
			[]commonaddress.Address{{Type: commonaddress.TypeTel, Target: smsRedactedDest}},
			"Acme Corp. code: "+smsTestCode+".").Return(&mmmessage.Message{}, nil)
		m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(nil)

		m.h.actionHandleSMSCodeIssue(ctx, af)
	})

	check := func(t *testing.T, e *smsVerEnv) {
		t.Helper()
		if got := e.sentSMS(); len(got) != 1 || got[0] != smsVerCode {
			t.Fatalf("Wrong match. body: %q", got)
		}
		if e.smsDest[0] != smsVerPhone(1) {
			t.Errorf("Wrong match. destination: %s", e.smsDest[0])
		}
		if src := e.smsFrom[0]; src == nil || *src != expectSource {
			t.Errorf("Wrong match. source: %+v", src)
		}
	}

	t.Run("sms_verification", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), smsVerOptions{sms: map[string]any{"source": smsRedactedSourceOption()}}, smsVerClosed)
		check(t, e)
	})

	t.Run("visitor_verification", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.vis(smsVerPhone(1), visSMS(map[string]any{"source": smsRedactedSourceOption()}), smsVerClosed)
		check(t, e)
	})
}

// A message-manager without the redacted route answers 404. The send fails, the counters are not given back and the
// text is not sent again with the ordinary send.
func Test_verificationSMS_noFallbackWithoutRedactedRoute(t *testing.T) {
	t.Run("sms_code_issue", func(t *testing.T) {
		smsTestFixedRand(t)
		m := smsTestSetup(t)
		ctx := context.Background()
		af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{
			"phone_number": smsRedactedDest,
		})

		m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
		m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).Return(&verification.Reserved{Result: verification.ReserveOK}, nil)
		m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).Return(nil, requesthandler.ErrNotFound)
		m.db.EXPECT().VerificationCancel(ctx, gomock.Any(), false).Return(true, nil)
		m.db.EXPECT().VerificationStatusGet(ctx, smsTestConversationID, smsTestNow).Return(&verification.Status{State: verification.StateNone}, nil)
		m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, map[string]string{
			verification.VariableIssueResult: "failed",
			verification.VariableIssueReason: "internal",
			verification.VariableSenderNote:  "",
			verification.VariableState:       "none",
			verification.VariableExpireAt:    "",
		}).Return(nil)

		m.h.actionHandleSMSCodeIssue(ctx, af)
	})

	check := func(t *testing.T, e *smsVerEnv, res *smsVerResult) {
		t.Helper()
		if got := e.variable(res, verification.VariableIssueReason); got != "internal" {
			t.Errorf("Wrong match. reason: %q", got)
		}
		if len(e.sentSMS()) != 0 {
			t.Errorf("Wrong match. sms: %q", e.sentSMS())
		}
		if pg := e.progress(); pg.ConversationIssues != 1 {
			t.Errorf("Wrong match. the send must stay counted, got: %+v", pg)
		}
	}

	t.Run("sms_verification", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.smsErr = requesthandler.ErrNotFound
		check(t, e, e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed))
	})

	t.Run("visitor_verification", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.smsErr = requesthandler.ErrNotFound
		check(t, e, e.vis(smsVerPhone(1), visSMS(map[string]any{"failure_target_id": nil}), smsVerClosed))
	})
}
