package activeflowhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	cvconversation "monorepo/bin-conversation-manager/models/conversation"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/verification"
)

func Test_verificationCheck_exits(t *testing.T) {
	check := smsVerOptions{}

	t.Run("none goes to the none target", func(t *testing.T) {
		e := newSMSVerEnv(t)

		// the message stops at the collect, which asks for the number
		res := e.must("hello", check, smsVerClosed)
		if got := res.path; len(got) != 2 || got[0] != action.TypeVerificationCheck || got[1] != action.TypePhoneNumberCollect {
			t.Errorf("Wrong match. got: %v", got)
		}
		if len(e.sentSMS()) != 0 || e.failure() != "" {
			t.Errorf("Wrong match. the check sends nothing and records nothing")
		}
	})

	t.Run("pending goes to the pending target", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), check, smsVerClosed)

		res := e.msg("hello", check)
		if got := res.path; len(got) != 2 || got[1] != action.TypeSMSVerification {
			t.Errorf("Wrong match. got: %v", got)
		}
	})

	t.Run("verified goes to the next action", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), check, smsVerClosed)
		e.must(smsVerCode, check, smsVerAdvanced)

		e.reset()
		res := e.must("hello", check, smsVerAdvanced)
		if got := res.path; len(got) != 1 {
			t.Errorf("Wrong match. got: %v", got)
		}
		if len(e.sentPrompts()) != 0 {
			t.Errorf("Wrong match. nothing is sent")
		}
	})

	t.Run("a failed conversation goes to the pending target", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opts(map[string]any{"max_attempts": float64(1)})
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.must(smsVerWrongCode, o, smsVerClosed)

		// a question, the number again and a code: every message goes to the pending target, which fails at once.
		for _, text := range []string{"hello", smsVerPhone(2), smsVerWrongCode} {
			e.reset()
			failed := testutil.ToFloat64(promVerificationCheckTotal.WithLabelValues(verificationOutcomeFailed))
			none := testutil.ToFloat64(promVerificationCheckTotal.WithLabelValues(verificationOutcomeNone))
			issues := e.progress().ConversationIssues

			res := e.must(text, o, smsVerClosed)
			if got := res.path; len(got) != 2 || got[0] != action.TypeVerificationCheck || got[1] != action.TypeSMSVerification {
				t.Errorf("Wrong match. got: %v", got)
			}
			e.expectPrompts(dp(verification.PromptKeyFailed))
			if len(e.sentSMS()) != 0 || e.progress().ConversationIssues != issues || e.failure() != "retries_exhausted" {
				t.Errorf("Wrong match. nothing is sent or counted and the first reason is kept")
			}
			if got := testutil.ToFloat64(promVerificationCheckTotal.WithLabelValues(verificationOutcomeFailed)) - failed; got != 1 {
				t.Errorf("Wrong match. the outcome failed expect: 1, got: %v", got)
			}
			if got := testutil.ToFloat64(promVerificationCheckTotal.WithLabelValues(verificationOutcomeNone)) - none; got != 0 {
				t.Errorf("Wrong match. the outcome none expect: 0, got: %v", got)
			}
		}
	})

	t.Run("a failed conversation goes to the pending target and then the failure target", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opts(map[string]any{"max_attempts": float64(1), "failure_target_id": smsVerTargetID.String()})
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.must(smsVerWrongCode, o, smsVerMoved)

		for _, text := range []string{"hello", smsVerPhone(2)} {
			e.reset()
			res := e.must(text, o, smsVerMoved)
			if got := res.path; len(got) < 2 || got[0] != action.TypeVerificationCheck || got[1] != action.TypeSMSVerification {
				t.Errorf("Wrong match. got: %v", got)
			}
			if len(e.sentSMS()) != 0 {
				t.Errorf("Wrong match. nothing is sent")
			}
		}
	})

	t.Run("a text of the visitor that looks like a number or a code does not reach the failure flow", func(t *testing.T) {
		for _, withTarget := range []bool{true, false} {
			e := newSMSVerEnv(t)
			m := map[string]any{"max_attempts": float64(1)}
			expect := smsVerClosed
			if withTarget {
				m["failure_target_id"] = smsVerTargetID.String()
				expect = smsVerMoved
			}
			o := opts(m)
			e.must(smsVerPhone(1), o, smsVerClosed)
			e.must(smsVerWrongCode, o, expect)

			for _, text := range []string{smsVerPhone(2), smsVerCode} {
				res := e.must(text, o, expect)
				if got := e.variable(res, verificationVariableText); got != "" {
					t.Errorf("Wrong match. with target: %v, the text of the visitor is removed, got: %q", withTarget, got)
				}
			}

			// a question stays
			res := e.must("hello", o, expect)
			if got := e.variable(res, verificationVariableText); got != "hello" {
				t.Errorf("Wrong match. with target: %v, a question stays, got: %q", withTarget, got)
			}
		}
	})

	t.Run("the text of the visitor can not be removed in a failed conversation: the failed text is not sent", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opts(map[string]any{"max_attempts": float64(1)})
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.must(smsVerWrongCode, o, smsVerClosed)

		e.reset()
		e.db.failVariableUpdate.Store(true)
		res := e.msg(smsVerPhone(2), o)
		if res.err == nil {
			t.Errorf("Wrong match. expect: an error, the gate is not closed")
		}
		if len(e.sentPrompts()) != 0 || len(e.sentSMS()) != 0 {
			t.Errorf("Wrong match. nothing is sent, got: %q", e.sentPrompts())
		}
	})

	t.Run("a failure that was kept before this version is read", func(t *testing.T) {
		// a failure of the conversation that was recorded before this version: there is a flag and no state.
		e := newSMSVerEnv(t)
		e.mr.Set("verify:failed:"+smsTestConversationID.String(), "code_expired")

		res := e.must("hello", check, smsVerClosed)
		if got := res.path; len(got) != 2 || got[1] != action.TypeSMSVerification {
			t.Errorf("Wrong match. got: %v", got)
		}
		if got := e.variable(res, verification.VariableIssueReason); got != "code_expired" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("a verified conversation goes on before the failure is read", func(t *testing.T) {
		// the two do not exist together in the store: a failure never overwrites a verified state and a conversation
		// with a failure is never issued a code. The state is made here by hand to fix the order of the reads.
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), check, smsVerClosed)
		e.must(smsVerCode, check, smsVerAdvanced)
		e.mr.Set("verify:failed:"+smsTestConversationID.String(), "internal")

		e.reset()
		failed := testutil.ToFloat64(promVerificationCheckTotal.WithLabelValues(verificationOutcomeFailed))
		res := e.must("hello", check, smsVerAdvanced)
		if got := res.path; len(got) != 1 {
			t.Errorf("Wrong match. got: %v", got)
		}
		if got := testutil.ToFloat64(promVerificationCheckTotal.WithLabelValues(verificationOutcomeFailed)) - failed; got != 0 {
			t.Errorf("Wrong match. the failure is not read, got: %v", got)
		}
	})

	t.Run("a pending state goes to the pending target even with a failure next to it", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), check, smsVerClosed)
		if ok, err := e.db.cache.VerificationFail(context.Background(), smsTestConversationID, "internal", false); err != nil || !ok {
			t.Fatalf("Wrong match. got: %v, %v", ok, err)
		}

		pending := testutil.ToFloat64(promVerificationCheckTotal.WithLabelValues(verificationOutcomePending))
		res := e.msg("hello", check)
		if got := res.path; len(got) != 2 || got[1] != action.TypeSMSVerification {
			t.Errorf("Wrong match. the pending state decides, got: %v", got)
		}
		if got := testutil.ToFloat64(promVerificationCheckTotal.WithLabelValues(verificationOutcomePending)) - pending; got != 1 {
			t.Errorf("Wrong match. the outcome pending expect: 1, got: %v", got)
		}
	})

	t.Run("the failure can not be read: not verified, and nothing is sent", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opts(map[string]any{"max_attempts": float64(1)})
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.must(smsVerWrongCode, o, smsVerClosed)

		e.reset()
		e.db.failFailureGet.Store(true)
		errCount := testutil.ToFloat64(promVerificationCheckTotal.WithLabelValues(verificationOutcomeError))
		res := e.msg("hello", o)
		if res.err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", res.err)
		}
		if got := res.path; len(got) < 2 || got[1] != action.TypePhoneNumberCollect {
			t.Errorf("Wrong match. the none target is taken, got: %v", got)
		}
		if got := testutil.ToFloat64(promVerificationCheckTotal.WithLabelValues(verificationOutcomeError)) - errCount; got != 1 {
			t.Errorf("Wrong match. the outcome error expect: 1, got: %v", got)
		}
		if len(e.sentSMS()) != 0 {
			t.Errorf("Wrong match. nothing is sent")
		}
	})

	t.Run("a store error is not verified", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.mr.Close()

		res := e.msg("hello", check)
		if res.err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", res.err)
		}
		if got := res.path; len(got) < 2 || got[1] != action.TypePhoneNumberCollect {
			t.Errorf("Wrong match. got: %v", got)
		}
	})

	t.Run("a conversation that is not webchat is not verified and the store is not used", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.conv.Type = cvconversation.TypeLine

		res := e.msgFrom("hello", e.actions(check), 0)
		if got := res.path; len(got) < 2 || got[1] != action.TypePhoneNumberCollect {
			t.Errorf("Wrong match. got: %v", got)
		}
		if e.db.storeCalls.Load() != 0 {
			t.Errorf("Wrong match. the store is not used")
		}
	})

	t.Run("the conversation can not be read: not verified", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.convErr = errors.New("down")

		res := e.msgFrom("hello", e.actions(check), 0)
		if got := res.path; len(got) < 2 || got[1] != action.TypePhoneNumberCollect || e.db.storeCalls.Load() != 0 {
			t.Errorf("Wrong match. got: %v", got)
		}
	})
}

func Test_verificationCheck_closes(t *testing.T) {
	t.Run("an option that is not valid ends the run", func(t *testing.T) {
		e := newSMSVerEnv(t)

		res := e.msg("hello", smsVerOptions{check: map[string]any{"none_target_id": ""}})
		if res.err != nil || res.outcome != smsVerClosed || len(res.path) != 1 {
			t.Errorf("Wrong match. got: %v, %s, %v", res.err, res.outcome, res.path)
		}
		if e.db.storeCalls.Load() != 0 {
			t.Errorf("Wrong match. the store is not used")
		}
	})

	t.Run("a target that is not in the flow ends the run", func(t *testing.T) {
		e := newSMSVerEnv(t)

		res := e.msg("hello", smsVerOptions{check: map[string]any{"none_target_id": "bbbbbbbb-0000-11f0-8000-0000000000ff"}})
		if res.err != nil || res.outcome != smsVerClosed || len(res.path) != 1 {
			t.Errorf("Wrong match. got: %v, %s, %v", res.err, res.outcome, res.path)
		}
	})

	t.Run("the run can not be ended: the flow stops", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.db.failActiveflowUpdate.Store(true)

		res := e.msg("hello", smsVerOptions{check: map[string]any{"none_target_id": ""}})
		if res.err == nil {
			t.Errorf("Wrong match. expect: an error")
		}
	})

	t.Run("the target can not be set: the flow stops", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.db.failActiveflowUpdate.Store(true)

		res := e.msg("hello", smsVerOptions{})
		if res.err == nil {
			t.Errorf("Wrong match. expect: an error")
		}
	})
}

func Test_phoneNumberCollect(t *testing.T) {
	t.Run("a phone number is written and the flow goes on", func(t *testing.T) {
		for _, input := range []string{"+1 555 010 0001", "+1-555-010-0001", "  +15550100001  "} {
			e := newSMSVerEnv(t)

			res := e.msgFrom(input, e.actions(smsVerOptions{}), 1)
			if res.err != nil || len(res.path) < 2 || res.path[1] != action.TypeSMSVerification {
				t.Fatalf("Wrong match. input: %q, got: %v, %v", input, res.path, res.err)
			}
			if got := e.variable(res, verificationVariableCollectPhone); got != smsVerPhone(1) {
				t.Errorf("Wrong match. got: %q", got)
			}
			if got := e.variable(res, verificationVariableText); got != "" {
				t.Errorf("Wrong match. the number must not stay in the text, got: %q", got)
			}
			if len(e.sentPrompts()) != 1 || e.sentPrompts()[0] != dp(verification.PromptKeyCodeSent) {
				t.Errorf("Wrong match. the collect sends nothing, got: %q", e.sentPrompts())
			}
		}
	})

	t.Run("a text that looks like a number is invalid", func(t *testing.T) {
		for _, input := range []string{"+1 (555) 010-0001", "5550100001", "(555) 010-0001", "010.1234.5678", "123456789", "+15", "+1.2"} {
			e := newSMSVerEnv(t)

			res := e.msgFrom(input, e.actions(smsVerOptions{}), 1)
			if res.outcome != smsVerClosed || len(res.path) != 1 {
				t.Errorf("Wrong match. input: %q, got: %s, %v", input, res.outcome, res.path)
			}
			e.expectPrompts(dp(verification.PromptKeyInvalid))
			if got := e.variable(res, verificationVariableCollectPhone); got != "" {
				t.Errorf("Wrong match. input: %q, no number is written, got: %q", input, got)
			}
			if got := e.variable(res, verificationVariableText); got != input {
				t.Errorf("Wrong match. the text is kept, got: %q", got)
			}
		}
	})

	t.Run("anything else asks for the number", func(t *testing.T) {
		for _, input := range []string{"", "hello", "I have 3 questions", "+hello", "123456", "123", "(55) 012", "123456 is my code"} {
			e := newSMSVerEnv(t)

			res := e.msgFrom(input, e.actions(smsVerOptions{}), 1)
			if res.outcome != smsVerClosed {
				t.Errorf("Wrong match. input: %q, got: %s", input, res.outcome)
			}
			e.expectPrompts(dp(verification.PromptKeyAskPhone))
		}
	})

	t.Run("custom and empty prompts", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := smsVerOptions{collect: map[string]any{"prompts": map[string]any{"ask_phone": "Number? ${other_variable}", "invalid_number": ""}}}

		e.msgFrom("hello", e.actions(o), 1)
		e.expectPrompts("Number? other")

		e.reset()
		e.msgFrom("5550100001", e.actions(o), 1)
		e.expectPrompts()
	})

	t.Run("a conversation that is not webchat gets no text and no number", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.conv.Type = cvconversation.TypeLine

		res := e.msgFrom(smsVerPhone(1), e.actions(smsVerOptions{}), 1)
		if res.outcome != smsVerClosed || len(e.sentPrompts()) != 0 {
			t.Errorf("Wrong match. got: %s, %q", res.outcome, e.sentPrompts())
		}
		if got := e.variable(res, verificationVariableCollectPhone); got != "" || e.db.storeCalls.Load() != 0 {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("an option that is not valid ends the run", func(t *testing.T) {
		e := newSMSVerEnv(t)

		res := e.msgFrom(smsVerPhone(1), e.actions(smsVerOptions{collect: map[string]any{"prompts": "x"}}), 1)
		if res.outcome != smsVerClosed || len(e.sentPrompts()) != 0 {
			t.Errorf("Wrong match. got: %s, %q", res.outcome, e.sentPrompts())
		}
	})

	t.Run("the number can not be written: the flow stops", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.db.failVariableUpdate.Store(true)

		res := e.msgFrom(smsVerPhone(1), e.actions(smsVerOptions{}), 1)
		if res.err == nil {
			t.Errorf("Wrong match. expect: an error")
		}
	})
}

func Test_verificationClassify(t *testing.T) {
	tests := []struct {
		text   string
		shape  verificationShape
		expect string
	}{
		{"", verificationShapeOther, ""},
		{"hello", verificationShapeOther, ""},
		{"I have 3 questions", verificationShapeOther, ""},
		{"+15550100001", verificationShapePhone, "+15550100001"},
		{"+1 555 010 0001", verificationShapePhone, "+15550100001"},
		{"  +1-555-010-0001  ", verificationShapePhone, "+15550100001"},
		{"+1 (555) 010-0001", verificationShapeInvalidPhone, ""},
		{"+1.2", verificationShapeInvalidPhone, ""},
		{"+abc", verificationShapeOther, ""},
		{"+1 hello", verificationShapeOther, ""},
		{"5550100001", verificationShapeInvalidPhone, ""},
		{"555 010 0001", verificationShapeInvalidPhone, ""},
		{"(555) 010-0001", verificationShapeInvalidPhone, ""},
		{"010.1234.5678", verificationShapeInvalidPhone, ""},
		{"(555) 0123", verificationShapeInvalidPhone, ""},
		{"(55) 012", verificationShapeOther, ""},
		{"123-4567", verificationShapeInvalidPhone, ""},
		{"1234", verificationShapeOther, ""},
		{"123456", verificationShapeOther, ""},
		{"123456789", verificationShapeInvalidPhone, ""},
		{"123456 is my code", verificationShapeOther, ""},
	}

	for _, tt := range tests {
		shape, got := verificationClassifyPhone(tt.text)
		if shape != tt.shape || got != tt.expect {
			t.Errorf("Wrong match. text: %q, expect: %d %q, got: %d %q", tt.text, tt.shape, tt.expect, shape, got)
		}
	}
}

func Test_verificationCodeShape(t *testing.T) {
	tests := []struct {
		text   string
		expect string
		ok     bool
	}{
		{"123456", "123456", true},
		{" 123456 ", "123456", true},
		{"123 456", "123456", true},
		{"123-456", "123456", true},
		{"1234 5678", "12345678", true},
		{"1234", "1234", true},
		{"123", "", false},
		{"123456789", "", false},
		{"12a456", "", false},
		{"-123456", "", false},
		{"", "", false},
		{"123456 is my code", "", false},
	}

	for _, tt := range tests {
		got, ok := verificationCodeShape(tt.text)
		if got != tt.expect || ok != tt.ok {
			t.Errorf("Wrong match. text: %q, expect: %q %v, got: %q %v", tt.text, tt.expect, tt.ok, got, ok)
		}
	}

	for text, expect := range map[string]bool{"123456": true, "+15550100001": true, "5550100001": true, "hello": false, "": false, "I want a person": false} {
		if got := verificationSensitive(text); got != expect {
			t.Errorf("Wrong match. text: %q, expect: %v, got: %v", text, expect, got)
		}
	}
}
