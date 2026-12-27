package activeflowhandler

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"

	cvconversation "monorepo/bin-conversation-manager/models/conversation"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/verification"
)

// An email gate that can not be closed stops the activeflow: the next action is never returned.
func Test_emailActions_gateErrors(t *testing.T) {
	tests := []struct {
		name    string
		index   int
		pending bool
		text    string
		set     func(e *emailVerEnv)
	}{
		{"collect: the text can not be read", 1, false, "hello", func(e *emailVerEnv) { e.db.failVariableGet.Store(true) }},
		{"collect: the address can not be written", 1, false, testAddress, func(e *emailVerEnv) { e.db.failVariableUpdate.Store(true) }},
		{"verification: the text can not be read", 2, false, "hello", func(e *emailVerEnv) { e.db.failVariableGet.Store(true) }},
		{"verification: the code can not be removed", 2, true, smsVerWrongCode, func(e *emailVerEnv) { e.db.failVariableUpdate.Store(true) }},
		{"verification: the address can not be removed", 2, true, "Me <" + testAddress + ">", func(e *emailVerEnv) { e.db.failVariableUpdate.Store(true) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmailVerEnv(t)
			if tt.pending {
				e.say(testAddress, emailVerOptions{}, smsVerClosed)
			}

			actions := e.layout(emailVerOptions{})
			af := e.eaf(tt.text, tt.text, actions)
			af.CurrentAction = actions[tt.index]
			af.CurrentAction.Option = map[string]any{}
			if tt.index == 2 {
				af.CurrentAction.Option = map[string]any{"email": ""}
			}
			tt.set(e)

			res, err := e.h.executeAction(context.Background(), af)
			if err == nil || res != nil {
				t.Errorf("Wrong match. expect: error, got: %v, %v", res, err)
			}
		})
	}
}

// Only a verified visitor has verify.email.
func Test_emailVerification_pendingHasNoVerifiedAddress(t *testing.T) {
	e := newEmailVerEnv(t)
	e.say(testAddress, emailVerOptions{}, smsVerClosed)

	for _, text := range []string{"hello", testAddress, smsVerWrongCode} {
		res := e.say(text, emailVerOptions{}, smsVerClosed)
		e.expectVars(res, map[string]string{verification.VariableEmail: "", verification.VariableEmailState: "pending"})
	}
}

// A code inside other words does not stay in the variables of a visitor who is not verified.
func Test_emailVerification_codeInsideText(t *testing.T) {
	e := newEmailVerEnv(t)
	o := emailVerOptions{email: map[string]any{"failure_target_id": smsVerTargetID.String()}}
	e.say(testAddress, o, smsVerClosed)

	for _, text := range []string{smsVerCode + ".", "code " + smsVerCode, "my code: 123-456"} {
		res := e.say(text, o, smsVerClosed)
		e.expectVars(res, map[string]string{verificationVariableText: ""})
	}

	res := e.say("room 12", o, smsVerClosed)
	e.expectVars(res, map[string]string{verificationVariableText: "room 12"})

	// the same at the failure exit.
	e.say(smsVerWrongCode, o, smsVerClosed)
	e.say(smsVerWrongCode, o, smsVerClosed)
	e.say(smsVerWrongCode, o, smsVerClosed)
	e.advance(31 * time.Second)
	e.say(testAddress, o, smsVerClosed)
	e.say(smsVerWrongCode, o, smsVerClosed)
	e.say(smsVerWrongCode, o, smsVerClosed)
	e.say(smsVerWrongCode, o, smsVerMoved)
	res = e.say("it was "+smsVerCode, o, smsVerMoved)
	e.expectVars(res, map[string]string{verificationVariableText: ""})
}

// A conversation that is not webchat gets no prompt and no address from email_collect.
func Test_emailCollect_notWebchat(t *testing.T) {
	e := newEmailVerEnv(t)
	e.conv.Type = cvconversation.TypeLine

	for _, text := range []string{"hello", "a@b", testAddress} {
		res := e.run(text, text, e.layout(emailVerOptions{}), 1)
		if res.err != nil || res.outcome != smsVerClosed {
			t.Errorf("Wrong match. got: %s, %v", res.outcome, res.err)
		}
		e.expectVars(res, map[string]string{verificationVariableCollectEmail: ""})
	}
	if len(e.sentPrompts()) != 0 {
		t.Errorf("Wrong match. nothing is sent, got: %v", e.sentPrompts())
	}
}

// verification_check of the email method reads the failure of the email verification.
func Test_verificationCheck_emailFailure(t *testing.T) {
	e := newEmailVerEnv(t)
	e.emailErr = cerrors.FailedPrecondition(commonoutline.ServiceNameEmailManager, "X", "x")
	e.say(testAddress, emailVerOptions{}, smsVerClosed)

	res := e.say("hello", emailVerOptions{}, smsVerClosed)
	expectPath(t, res.path, action.TypeVerificationCheck, action.TypeEmailVerification)

	// the sms check of the same conversation is not sent to its verification.
	other := e.msg("hello", smsVerOptions{})
	expectPath(t, other.path, action.TypeVerificationCheck, action.TypePhoneNumberCollect)
}

// The addresses are registered for the log hook: they are removed also from a field that no rule knows.
func Test_emailActions_addressRegistered(t *testing.T) {
	tests := []struct {
		name   string
		start  int
		option map[string]any
		text   string
		secret string
	}{
		{"collected", 1, nil, testAddress, testAddress},
		{"not valid", 1, nil, "a..b@example.com", "a..b@example.com"},
		{"destination", 2, map[string]any{"email": "crm@example.com"}, "hello", "crm@example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureDebugLogs(t)
			e := newEmailVerEnv(t)
			e.run(tt.text, tt.text, e.layout(emailVerOptions{email: tt.option}), tt.start)

			logs.Reset()
			logrus.WithField("other", tt.secret).Info("a later entry")
			if strings.Contains(logs.String(), tt.secret) {
				t.Errorf("Wrong match. got: %s", logs.String())
			}
		})
	}
}

// The address does not stay in the text of the visitor after email_collect.
func Test_emailCollect_emptiesText(t *testing.T) {
	e := newEmailVerEnv(t)
	// the next action reads nothing of the visitor, so what is left is what email_collect left.
	actions := e.layout(emailVerOptions{})
	actions[2] = action.Action{ID: smsVerActionID, Type: action.TypeEmailVerification, Option: map[string]any{}}
	actions[1].NextID = smsVerStopID
	res := e.run(testAddress, testAddress, actions, 1)
	expectPath(t, res.path, action.TypeEmailCollect)
	e.expectVars(res, map[string]string{verificationVariableText: "", verificationVariableCollectEmail: testAddress})
}

// The failure exit stops the activeflow when the text can not be removed or the target can not be reached.
func Test_emailVerification_failureExitErrors(t *testing.T) {
	for _, target := range []map[string]any{{}, {"failure_target_id": smsVerTargetID.String()}} {
		e := newEmailVerEnv(t)
		e.emailErr = cerrors.FailedPrecondition(commonoutline.ServiceNameEmailManager, "X", "x")
		e.db.failVariableUpdate.Store(true)

		option := map[string]any{"email": testAddress}
		for k, v := range target {
			option[k] = v
		}
		res := e.run("room 1234", "x", e.layout(emailVerOptions{email: option}), 2)
		if res.err == nil {
			t.Errorf("Wrong match. target: %v, expect: error, got: %s", target, res.outcome)
		}
	}
}

// The text is removed also when the visitor message can not be read while a code is waiting.
func Test_emailVerification_messageReadFailsWhilePending(t *testing.T) {
	e := newEmailVerEnv(t)
	e.say(testAddress, emailVerOptions{}, smsVerClosed)
	e.listErr = fmt.Errorf("down")

	res := e.say(smsVerCode+" "+testAddress, emailVerOptions{}, smsVerClosed)
	e.expectVars(res, map[string]string{verificationVariableText: ""})
}
