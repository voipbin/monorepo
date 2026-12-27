package activeflowhandler

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	cvconversation "monorepo/bin-conversation-manager/models/conversation"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/verification"
)

const testAddress = "visitor.name@example.com"

func expectPath(t *testing.T, got []action.Type, want ...action.Type) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("Wrong match. path expect: %v, got: %v", want, got)
	}
}

func (e *emailVerEnv) expectVars(res *smsVerResult, want map[string]string) {
	e.t.Helper()
	for k, v := range want {
		if got := e.variable(res, k); got != v {
			e.t.Errorf("Wrong match. variable %s expect: %q, got: %q", k, v, got)
		}
	}
}

func Test_emailVerification_happyPath(t *testing.T) {
	logs := captureDebugLogs(t)
	e := newEmailVerEnv(t)

	res := e.say(testAddress, emailVerOptions{}, smsVerClosed)
	expectPath(t, res.path, action.TypeVerificationCheck, action.TypeEmailCollect, action.TypeEmailVerification)
	e.expectPrompts(ep(verification.PromptKeyCodeSent))
	sent := e.sent()
	want := testEmail{to: testAddress, subject: "Your verification code", content: "Your verification code is " + smsVerCode + "."}
	if len(sent) != 1 || sent[0] != want {
		t.Fatalf("Wrong match. expect: %+v, got: %+v", want, sent)
	}
	e.expectVars(res, map[string]string{
		verification.VariableIssueResult:   "sent",
		verification.VariableEmailState:    "pending",
		verificationVariableCollectEmail:   testAddress,
		verificationVariableText:           "",
		verification.VariableState:         "",
		verification.VariablePhoneNumber:   "",
		verification.VariableEmailExpireAt: smsTestNow.Add(600 * time.Second).Format(time.RFC3339),
		verification.VariableEmail:         "",
		verification.VariableCode:          "",
	})

	e.resetAll()
	res = e.say(smsVerCode, emailVerOptions{}, smsVerAdvanced)
	expectPath(t, res.path, action.TypeVerificationCheck, action.TypeEmailVerification)
	e.expectPrompts(ep(verification.PromptKeyVerified))
	e.expectVars(res, map[string]string{
		verification.VariableResult:      "success",
		verification.VariableEmailState:  "verified",
		verification.VariableEmail:       testAddress,
		verification.VariablePhoneNumber: "",
		verification.VariableState:       "",
		verificationVariableText:         "",
	})

	e.resetAll()
	res = e.say("when do you open?", emailVerOptions{}, smsVerAdvanced)
	expectPath(t, res.path, action.TypeVerificationCheck)
	e.expectVars(res, map[string]string{verificationVariableText: "when do you open?"})

	// neither the address nor the code is in a log.
	for _, secret := range []string{testAddress, smsVerCode} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("Wrong match. the log holds %q", secret)
		}
	}
	// and the code is in nothing that the activeflow keeps.
	for _, u := range e.db.updates {
		if strings.Contains(u, smsVerCode) {
			t.Errorf("Wrong match. the activeflow holds the code: %s", u)
		}
	}
}

func Test_emailVerification_texts(t *testing.T) {
	tests := []struct {
		name    string
		option  map[string]any
		subject string
		content string
	}{
		{"defaults for blank", map[string]any{"subject": " ", "message": "  "}, "Your verification code", "Your verification code is 123456."},
		{"subject with the code", map[string]any{"subject": "Code ${verify.code}\r\nfor ${other_variable}", "message": "Hi ${other_variable} ${verify.code}"}, "Code 123456  for other", "Hi other 123456"},
		{"message without the placeholder", map[string]any{"message": "Acme code"}, "Your verification code", "Acme code 123456"},
		{"code length 4", map[string]any{"code_length": float64(4), "message": "${verify.code}"}, "Your verification code", "0482"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmailVerEnv(t)
			e.say(testAddress, emailVerOptions{email: tt.option}, smsVerClosed)
			got := e.sent()
			if len(got) != 1 || got[0].subject != tt.subject || got[0].content != tt.content {
				t.Errorf("Wrong match. got: %+v", got)
			}
		})
	}
}

func Test_emailVerification_refusedTexts(t *testing.T) {
	tests := []struct {
		name   string
		option map[string]any
		reason string
	}{
		{"subject too long", map[string]any{"subject": strings.Repeat("a", 201)}, "message_too_long"},
		{"message too long", map[string]any{"message": strings.Repeat("a", 5000)}, "message_too_long"},
		{"not an address", map[string]any{"email": "Name <a@b.com>"}, "invalid_email"},
		{"code length", map[string]any{"code_length": float64(9)}, "invalid_code_length"},
		{"option", map[string]any{"max_attempts": float64(9)}, "internal"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmailVerEnv(t)
			res := e.say(testAddress, emailVerOptions{email: tt.option}, smsVerClosed)
			if len(e.sent()) != 0 {
				t.Errorf("Wrong match. nothing is sent")
			}
			e.expectVars(res, map[string]string{verification.VariableIssueReason: tt.reason, verification.VariableEmailState: "none"})
		})
	}
}

func Test_emailVerification_waitingAndResend(t *testing.T) {
	e := newEmailVerEnv(t)
	e.say(testAddress, emailVerOptions{}, smsVerClosed)

	// a question and a broken address use no attempt and keep the code.
	for _, text := range []string{"the mail did not arrive", "visitor@example", "Me <" + testAddress + ">"} {
		e.resetAll()
		res := e.say(text, emailVerOptions{}, smsVerClosed)
		e.expectPrompts(ep(verification.PromptKeyWaiting))
		if len(e.sent()) != 0 {
			t.Errorf("Wrong match. nothing is sent")
		}
		if verification.EmailInText(e.variable(res, verificationVariableText)) {
			t.Errorf("Wrong match. the address stays in the text")
		}
	}

	// within 30 seconds: the same address is told that the code was sent, another one has to wait.
	e.resetAll()
	e.say(strings.ToUpper(testAddress[:1])+testAddress[1:], emailVerOptions{}, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyCodeSent))
	e.resetAll()
	e.say("other@example.com", emailVerOptions{}, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyRetry))
	if len(e.sent()) != 0 {
		t.Errorf("Wrong match. nothing is sent")
	}

	// the address again: one new code by default, to the address that the visitor typed now.
	e.advance(31 * time.Second)
	e.resetAll()
	res := e.say("other@example.com", emailVerOptions{}, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyCodeSent))
	if got := e.sent(); len(got) != 1 || got[0].to != "other@example.com" {
		t.Errorf("Wrong match. got: %+v", got)
	}
	e.expectVars(res, map[string]string{verificationVariableText: ""})

	// no send is left.
	e.advance(31 * time.Second)
	e.resetAll()
	e.say(testAddress, emailVerOptions{}, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyNoResend))
	if len(e.sent()) != 0 || e.emailFailure() != "" {
		t.Errorf("Wrong match. nothing is sent or recorded")
	}
	e.resetAll()
	e.say(smsVerCode, emailVerOptions{}, smsVerAdvanced)
}

func Test_emailVerification_noRetries(t *testing.T) {
	e := newEmailVerEnv(t)
	o := emailVerOptions{email: map[string]any{"max_retries": float64(0)}}
	e.say(testAddress, o, smsVerClosed)
	e.advance(31 * time.Second)
	e.resetAll()
	e.say(testAddress, o, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyNoResend))
}

func Test_emailVerification_destination(t *testing.T) {
	tests := []struct {
		name   string
		option string
		vars   string // the value of other_variable
		expect string // the destination of the second send
	}{
		{"the address that the visitor typed", verificationTemplateCollectEmail, "", "typed@example.com"},
		{"an address of the flow", "crm@example.com", "", "crm@example.com"},
		{"a variable of the flow", "${other_variable}", "crm@example.com", "crm@example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmailVerEnv(t)
			e.other = tt.vars
			o := emailVerOptions{email: map[string]any{"email": tt.option, "email_from_collect": true}}
			// the first message is an address: collect writes it, then the code goes to the option.
			e.say("first@example.com", o, smsVerClosed)
			e.advance(31 * time.Second)

			// the variable of the flow is empty in the next run: the stored address is used.
			if tt.option == "${other_variable}" {
				e.other = ""
			}
			e.say("typed@example.com", o, smsVerClosed)
			got := e.sent()
			if len(got) != 2 || got[1].to != tt.expect {
				t.Errorf("Wrong match. got: %+v", got)
			}
		})
	}

	t.Run("no option and no state", func(t *testing.T) {
		e := newEmailVerEnv(t)
		res := e.run("hello", "hello", e.layout(emailVerOptions{}), 2)
		if res.outcome != smsVerClosed || len(e.sent()) != 0 {
			t.Errorf("Wrong match. got: %s", res.outcome)
		}
		e.expectPrompts(ep(verification.PromptKeyRetry))
	})
}

func Test_emailVerification_attempts(t *testing.T) {
	e := newEmailVerEnv(t)
	o := emailVerOptions{email: map[string]any{"failure_target_id": smsVerTargetID.String()}}
	e.say(testAddress, o, smsVerClosed)

	e.resetAll()
	res := e.say(smsVerWrongCode, o, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyWrongCode))
	e.expectVars(res, map[string]string{verification.VariableRemainingAttempts: "2", verification.VariableResult: "mismatch", verificationVariableText: ""})
	e.say(smsVerWrongCode, o, smsVerClosed)

	// the code is void and a send is left.
	e.resetAll()
	res = e.say(smsVerWrongCode, o, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyRetry))
	e.expectVars(res, map[string]string{verification.VariableEmailState: "none", verification.VariableResult: "locked"})

	e.advance(31 * time.Second)
	e.say(testAddress, o, smsVerClosed)
	e.say(smsVerWrongCode, o, smsVerClosed)
	e.say(smsVerWrongCode, o, smsVerClosed)
	res = e.say(smsVerWrongCode, o, smsVerMoved)
	e.expectVars(res, map[string]string{verification.VariableIssueReason: "retries_exhausted", verificationVariableText: ""})
	if got := e.emailFailure(); got != "retries_exhausted" {
		t.Errorf("Wrong match. got: %q", got)
	}

	// the failure is final: every later message goes to the failure flow.
	e.resetAll()
	e.say(testAddress, o, smsVerMoved)
	if len(e.sent()) != 0 {
		t.Errorf("Wrong match. nothing is sent")
	}
}

func Test_emailVerification_expired(t *testing.T) {
	o := emailVerOptions{email: map[string]any{"code_timeout": float64(60)}}

	t.Run("a send is left", func(t *testing.T) {
		e := newEmailVerEnv(t)
		e.say(testAddress, o, smsVerClosed)
		e.advance(61 * time.Second)
		e.resetAll()
		e.say(smsVerCode, o, smsVerClosed)
		e.expectPrompts(ep(verification.PromptKeyRetry))
		if e.emailFailure() != "" {
			t.Errorf("Wrong match. nothing is recorded")
		}
		e.resetAll()
		e.say(testAddress, o, smsVerClosed)
		e.expectPrompts(ep(verification.PromptKeyCodeSent))

		e.advance(61 * time.Second)
		e.resetAll()
		res := e.say(testAddress, o, smsVerClosed)
		e.expectPrompts(ep(verification.PromptKeyFailed))
		e.expectVars(res, map[string]string{verification.VariableIssueReason: "code_expired", verificationVariableText: ""})
		if got := e.emailFailure(); got != "code_expired" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("expired between the read and the check", func(t *testing.T) {
		e := newEmailVerEnv(t)
		e.say(testAddress, o, smsVerClosed)
		e.db.attemptExpired.Store(true)
		e.resetAll()
		e.say(smsVerCode, o, smsVerClosed)
		e.expectPrompts(ep(verification.PromptKeyRetry))
	})
}

func Test_emailVerification_sendError(t *testing.T) {
	typed := func(status func(commonoutline.ServiceName, string, string) *cerrors.VoipbinError) error {
		return status(commonoutline.ServiceNameEmailManager, "X", "x")
	}
	tests := []struct {
		name    string
		err     error
		reason  string
		failure string
	}{
		{"unverified customer", typed(cerrors.FailedPrecondition), "send_rejected", "send_rejected"},
		{"balance", typed(cerrors.PaymentRequired), "send_rejected", "send_rejected"},
		{"destination", typed(cerrors.InvalidArgument), "send_rejected", "send_rejected"},
		{"permission", typed(cerrors.PermissionDenied), "send_rejected", "send_rejected"},
		{"internal", typed(cerrors.Internal), "internal", ""},
		{"not found", requesthandler.ErrNotFound, "internal", ""},
		{"untyped bad request", requesthandler.ErrBadRequest, "internal", ""},
		{"echo", fmt.Errorf("refused: %s Your verification code is %s.", testAddress, smsVerCode), "internal", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureDebugLogs(t)
			e := newEmailVerEnv(t)
			e.emailErr = tt.err

			res := e.say(testAddress, emailVerOptions{}, smsVerClosed)
			e.expectPrompts(ep(verification.PromptKeyFailed))
			e.expectVars(res, map[string]string{verification.VariableIssueReason: tt.reason, verificationVariableText: ""})
			if got := e.emailFailure(); got != tt.failure {
				t.Errorf("Wrong match. got: %q", got)
			}
			if pg := e.emailProgress(); pg.State != verification.StateNone || pg.ConversationIssues != 1 {
				t.Errorf("Wrong match. the code is cancelled and the send is counted, got: %+v", pg)
			}
			for _, secret := range []string{testAddress, smsVerCode} {
				if strings.Contains(logs.String(), secret) {
					t.Errorf("Wrong match. the log holds %q", secret)
				}
			}
		})
	}
}

// An email verification does not open a SMS gate, and the other way round.
func Test_emailVerification_methodsAreApart(t *testing.T) {
	t.Run("verified by email", func(t *testing.T) {
		e := newEmailVerEnv(t)
		e.say(testAddress, emailVerOptions{}, smsVerClosed)
		e.say(smsVerCode, emailVerOptions{}, smsVerAdvanced)

		res := e.msg("hello", smsVerOptions{})
		expectPath(t, res.path, action.TypeVerificationCheck, action.TypePhoneNumberCollect)
		if res.outcome != smsVerClosed {
			t.Errorf("Wrong match. got: %s", res.outcome)
		}
		res = e.msgFrom("hello", e.actions(smsVerOptions{}), 2)
		if res.outcome != smsVerClosed {
			t.Errorf("Wrong match. sms_verification passed, got: %s", res.outcome)
		}
		if pg := e.progress(); pg.State != verification.StateNone {
			t.Errorf("Wrong match. got: %+v", pg)
		}
	})

	t.Run("verified by sms", func(t *testing.T) {
		e := newEmailVerEnv(t)
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
		e.must(smsVerCode, smsVerOptions{}, smsVerAdvanced)

		e.resetAll()
		res := e.say("hello", emailVerOptions{}, smsVerClosed)
		expectPath(t, res.path, action.TypeVerificationCheck, action.TypeEmailCollect)
		res = e.run("hello", "hello", e.layout(emailVerOptions{}), 2)
		if res.outcome != smsVerClosed {
			t.Errorf("Wrong match. email_verification passed, got: %s", res.outcome)
		}
		if pg := e.emailProgress(); pg.State != verification.StateNone {
			t.Errorf("Wrong match. got: %+v", pg)
		}
	})

	t.Run("a failure of one method does not fail the other", func(t *testing.T) {
		e := newEmailVerEnv(t)
		e.emailErr = cerrors.FailedPrecondition(commonoutline.ServiceNameEmailManager, "X", "x")
		e.say(testAddress, emailVerOptions{}, smsVerClosed)
		if e.failure() != "" || e.emailFailure() == "" {
			t.Errorf("Wrong match. got: %q, %q", e.failure(), e.emailFailure())
		}
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
		if len(e.sentSMS()) != 1 {
			t.Errorf("Wrong match. the sms is sent")
		}
	})
}

func Test_emailVerification_notWebchat(t *testing.T) {
	e := newEmailVerEnv(t)
	e.conv.Type = cvconversation.TypeLine
	o := emailVerOptions{email: map[string]any{"email": "crm@example.com"}}

	for start := 0; start < 3; start++ {
		res := e.run(testAddress, testAddress, e.layout(o), start)
		if res.err != nil || res.outcome != smsVerClosed {
			t.Errorf("Wrong match. got: %s, %v", res.outcome, res.err)
		}
	}
	if len(e.sent()) != 0 || len(e.sentPrompts()) != 0 {
		t.Errorf("Wrong match. nothing is sent")
	}

	// another reference is closed too.
	af := e.eaf(testAddress, testAddress, e.layout(o))
	af.ReferenceType = activeflow.ReferenceTypeCall
	if err := e.exec(af, e.layout(o)[2]); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if got := e.db.variable(af.ID, verification.VariableIssueReason); got != "not_supported" {
		t.Errorf("Wrong match. got: %q", got)
	}
}

// The address is read from the message that the visitor sent.
func Test_emailVerification_visitorMessage(t *testing.T) {
	t.Run("a variable reference in the message is refused", func(t *testing.T) {
		e := newEmailVerEnv(t)
		res := e.run("secret@example.com", "${other_variable}@example.com", e.layout(emailVerOptions{}), 1)
		if res.outcome != smsVerClosed || len(e.sent()) != 0 {
			t.Errorf("Wrong match. got: %s", res.outcome)
		}
		e.expectPrompts(ep(verification.PromptKeyInvalidEmail))
	})

	t.Run("the message can not be read", func(t *testing.T) {
		e := newEmailVerEnv(t)
		e.listErr = fmt.Errorf("down")
		res := e.say(testAddress, emailVerOptions{}, smsVerClosed)
		expectPath(t, res.path, action.TypeVerificationCheck, action.TypeEmailCollect)
		if len(e.sent()) != 0 {
			t.Errorf("Wrong match. nothing is sent")
		}

		// also while a code is waiting.
		e.listErr = nil
		e.say(testAddress, emailVerOptions{}, smsVerClosed)
		e.advance(31 * time.Second)
		e.listErr = fmt.Errorf("down")
		e.resetAll()
		e.say(testAddress, emailVerOptions{}, smsVerClosed)
		if len(e.sent()) != 0 || len(e.sentPrompts()) != 0 {
			t.Errorf("Wrong match. nothing is sent")
		}
	})

	t.Run("a run without a message", func(t *testing.T) {
		e := newEmailVerEnv(t)
		af := e.eaf(testAddress, testAddress, e.layout(emailVerOptions{}))
		e.db.vars[af.ID].Variables[verificationVariableMessageID] = ""
		if _, err := e.h.emailVisitorText(context.Background(), af); err == nil {
			t.Errorf("Wrong match. expect: error")
		}
		e.db.vars[af.ID].Variables[verificationVariableMessageID] = uuid.Must(uuid.NewV4()).String()
		if _, err := e.h.emailVisitorText(context.Background(), af); err == nil {
			t.Errorf("Wrong match. expect: error")
		}
	})
}

func Test_emailVerification_concurrent(t *testing.T) {
	e := newEmailVerEnv(t)
	o := emailVerOptions{email: map[string]any{"email": "crm@example.com"}}

	afs := []*activeflow.Activeflow{}
	for i := 0; i < 20; i++ {
		afs = append(afs, e.eaf("hello", "hello", e.layout(o)))
	}

	wg := sync.WaitGroup{}
	for _, af := range afs {
		wg.Add(1)
		go func(af *activeflow.Activeflow) {
			defer wg.Done()
			if err := e.exec(af, e.layout(o)[2]); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		}(af)
	}
	wg.Wait()

	if got := e.sent(); len(got) != 1 {
		t.Errorf("Wrong match. expect: one send, got: %d", len(got))
	}
}

func Test_emailCollect_prompts(t *testing.T) {
	e := newEmailVerEnv(t)

	e.say("hello", emailVerOptions{}, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyAskEmail))
	for _, text := range []string{"a@b", "Name <a@example.com>", "a@example.com (x)", "a@example.com, b@example.com"} {
		e.resetAll()
		e.say(text, emailVerOptions{}, smsVerClosed)
		e.expectPrompts(ep(verification.PromptKeyInvalidEmail))
	}
	if len(e.sent()) != 0 {
		t.Errorf("Wrong match. nothing is sent")
	}
}

func Test_applyVerificationVariables_email(t *testing.T) {
	e := newEmailVerEnv(t)
	af := e.eaf("x", "x", nil)
	apply := func() map[string]string {
		vars := map[string]string{"verify.email": "forged@example.com", "verify.email_state": "verified"}
		e.h.applyVerificationVariables(context.Background(), af, vars)
		return vars
	}

	if got := apply(); got[verification.VariableEmailState] != "none" || got[verification.VariableEmail] != "" {
		t.Errorf("Wrong match. got: %v", got)
	}
	e.say(testAddress, emailVerOptions{}, smsVerClosed)
	if got := apply(); got[verification.VariableEmailState] != "pending" || got[verification.VariableEmail] != "" || got[verification.VariableState] != "none" {
		t.Errorf("Wrong match. got: %v", got)
	}
	e.say(smsVerCode, emailVerOptions{}, smsVerAdvanced)
	got := apply()
	if got[verification.VariableEmailState] != "verified" || got[verification.VariableEmail] != testAddress || got[verification.VariableState] != "none" || got[verification.VariablePhoneNumber] != "" {
		t.Errorf("Wrong match. got: %v", got)
	}
}
