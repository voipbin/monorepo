package activeflowhandler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cvconversation "monorepo/bin-conversation-manager/models/conversation"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/verification"
)

// The tests run the three actions in the standard layout on a real store (miniredis): one message is one new activeflow
// that starts at the first action.

func Test_smsVerification_happyPath(t *testing.T) {
	e := newSMSVerEnv(t)

	// the visitor sends the number: check (none) -> collect -> sms_verification issues the code
	res := e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
	if got := res.path; len(got) != 3 || got[0] != action.TypeVerificationCheck || got[1] != action.TypePhoneNumberCollect || got[2] != action.TypeSMSVerification {
		t.Errorf("Wrong match. got: %v", got)
	}
	e.expectPrompts(dp(verification.PromptKeyCodeSent))
	if got := e.sentSMS(); len(got) != 1 || got[0] != smsVerCode {
		t.Errorf("Wrong match. expect: the code only, got: %q", got)
	}
	if got := e.variable(res, verification.VariableIssueResult); got != "sent" {
		t.Errorf("Wrong match. got: %q", got)
	}
	if got := e.variable(res, verification.VariableState); got != "pending" {
		t.Errorf("Wrong match. got: %q", got)
	}
	if got := e.variable(res, verificationVariableText); got != "" {
		t.Errorf("Wrong match. the number must not stay in the text, got: %q", got)
	}
	pg := e.progress()
	if pg.State != verification.StatePending || pg.PendingPhone != smsVerPhone(1) || pg.ConversationIssues != 1 {
		t.Errorf("Wrong match. got: %+v", pg)
	}
	if !pg.ExpireAt.Equal(smsTestNow.Add(300 * time.Second)) {
		t.Errorf("Wrong match. the code lives for 300 seconds by default, got: %v", pg.ExpireAt)
	}

	// the code: check (pending) -> sms_verification verifies -> the main flow
	e.reset()
	res = e.must(smsVerCode, smsVerOptions{}, smsVerAdvanced)
	if got := res.path; len(got) != 2 || got[0] != action.TypeVerificationCheck || got[1] != action.TypeSMSVerification {
		t.Errorf("Wrong match. got: %v", got)
	}
	e.expectPrompts(dp(verification.PromptKeyVerified))
	if len(e.sentSMS()) != 0 {
		t.Errorf("Wrong match. nothing is sent")
	}
	if got := e.variable(res, verification.VariableResult); got != "success" {
		t.Errorf("Wrong match. got: %q", got)
	}
	if got := e.variable(res, verification.VariablePhoneNumber); got != smsVerPhone(1) {
		t.Errorf("Wrong match. got: %q", got)
	}
	if got := e.variable(res, verificationVariableText); got != "" {
		t.Errorf("Wrong match. the code must not stay in the text, got: %q", got)
	}
	if got := e.variable(res, verification.VariableCode); got != "" {
		t.Errorf("Wrong match. the code is in no variable, got: %q", got)
	}
	if pg := e.progress(); pg.State != verification.StateVerified {
		t.Errorf("Wrong match. got: %+v", pg)
	}

	// the next messages go straight to the main flow; a question stays in the text
	e.reset()
	res = e.must("when do you open?", smsVerOptions{}, smsVerAdvanced)
	if got := res.path; len(got) != 1 || got[0] != action.TypeVerificationCheck {
		t.Errorf("Wrong match. got: %v", got)
	}
	if got := e.variable(res, verificationVariableText); got != "when do you open?" {
		t.Errorf("Wrong match. got: %q", got)
	}
	if len(e.sentPrompts()) != 0 {
		t.Errorf("Wrong match. nothing is sent to a verified visitor")
	}
}

func Test_smsVerification_askForTheNumber(t *testing.T) {
	e := newSMSVerEnv(t)

	res := e.must("hello", smsVerOptions{}, smsVerClosed)
	if got := res.path; len(got) != 2 || got[1] != action.TypePhoneNumberCollect {
		t.Errorf("Wrong match. got: %v", got)
	}
	e.expectPrompts(dp(verification.PromptKeyAskPhone))
	if got := e.variable(res, verificationVariableText); got != "hello" {
		t.Errorf("Wrong match. a question stays, got: %q", got)
	}
	if len(e.sentSMS()) != 0 || e.progress().ConversationIssues != 0 || e.failure() != "" {
		t.Errorf("Wrong match. nothing is sent, reserved or recorded")
	}

	for _, text := range []string{"+1 (555) 010-0001", "5550100001", "010-1234-5678", "+1abc"} {
		e.reset()
		e.must(text, smsVerOptions{}, smsVerClosed)
		if text == "+1abc" {
			e.expectPrompts(dp(verification.PromptKeyAskPhone))
		} else {
			e.expectPrompts(dp(verification.PromptKeyInvalid))
		}
	}
	if len(e.sentSMS()) != 0 || e.progress().ConversationIssues != 0 {
		t.Errorf("Wrong match. nothing is sent or reserved")
	}
}

func Test_smsVerification_issueMessage(t *testing.T) {
	tests := []struct {
		name       string
		option     map[string]any
		expectBody string
	}{
		{"code only", map[string]any{}, smsVerCode},
		{"message with the placeholder", map[string]any{"message": "Acme: ${verify.code}."}, "Acme: 123456."},
		{"message without the placeholder", map[string]any{"message": "Acme code"}, "Acme code 123456"},
		{"blank message", map[string]any{"message": "  "}, smsVerCode},
		{"code length 4", map[string]any{"code_length": float64(4)}, "0482"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSMSVerEnv(t)

			e.must(smsVerPhone(1), opts(tt.option), smsVerClosed)
			if got := e.sentSMS(); len(got) != 1 || got[0] != tt.expectBody {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.expectBody, got)
			}
		})
	}
}

func Test_smsVerification_codeTimeout(t *testing.T) {
	t.Run("the timeout of the option is the life of the code", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), opts(map[string]any{"code_timeout": float64(10)}), smsVerClosed)

		pg := e.progress()
		if !pg.ExpireAt.Equal(smsTestNow.Add(10 * time.Second)) {
			t.Errorf("Wrong match. got: %v", pg.ExpireAt)
		}
		if ttl := e.mr.TTL(verifyStateKeyForTest()); ttl < 23*time.Hour {
			t.Errorf("Wrong match. the state outlives the code until the next message consumes it, got: %v", ttl)
		}
	})

	// the first run after the expiry fails, whatever the number of the sends that are left
	for _, retries := range []float64{0, 4} {
		t.Run("expired code fails", func(t *testing.T) {
			e := newSMSVerEnv(t)
			o := opts(map[string]any{"code_timeout": float64(10), "max_retries": retries})
			e.must(smsVerPhone(1), o, smsVerClosed)
			e.reset()
			e.advance(11 * time.Second)

			res := e.must(smsVerCode, o, smsVerClosed)
			e.expectPrompts(dp(verification.PromptKeyFailed))
			if got := e.variable(res, verification.VariableIssueReason); got != "code_expired" {
				t.Errorf("Wrong match. got: %q", got)
			}
			if got := e.failure(); got != "code_expired" {
				t.Errorf("Wrong match. the failure is recorded in the store, got: %q", got)
			}
			if pg := e.progress(); pg.State != verification.StateNone {
				t.Errorf("Wrong match. the expired state is consumed, got: %+v", pg)
			}
		})
	}

	t.Run("the check of the expired code is a pending exit", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opts(map[string]any{"code_timeout": float64(10)})
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.advance(11 * time.Second)

		res := e.msg("hello", o)
		if got := res.path; len(got) != 2 || got[1] != action.TypeSMSVerification {
			t.Errorf("Wrong match. the expired code goes to sms_verification, got: %v", got)
		}
	})
}

func Test_smsVerification_attempts(t *testing.T) {
	t.Run("wrong codes count down, then the code is void", func(t *testing.T) {
		for _, tt := range []struct {
			name  string
			max   any
			wrong int
		}{{"default 3", nil, 3}, {"2", float64(2), 2}, {"1", float64(1), 1}} {
			e := newSMSVerEnv(t)
			o := map[string]any{}
			if tt.max != nil {
				o["max_attempts"] = tt.max
			}
			e.must(smsVerPhone(1), opts(o), smsVerClosed)

			for i := 1; i < tt.wrong; i++ {
				e.reset()
				res := e.must(smsVerWrongCode, opts(o), smsVerClosed)
				e.expectPrompts(dp(verification.PromptKeyWrongCode))
				if got := e.variable(res, verification.VariableResult); got != "mismatch" {
					t.Errorf("Wrong match. %s expect: mismatch, got: %q", tt.name, got)
				}
			}

			// the last one is the end: no send is left, so the visitor fails
			e.reset()
			res := e.must(smsVerWrongCode, opts(o), smsVerClosed)
			e.expectPrompts(dp(verification.PromptKeyFailed))
			if got := e.variable(res, verification.VariableIssueReason); got != "retries_exhausted" {
				t.Errorf("Wrong match. %s got: %q", tt.name, got)
			}
			if e.failure() != "retries_exhausted" {
				t.Errorf("Wrong match. %s the failure is recorded", tt.name)
			}
		}
	})

	t.Run("an input that is not a code is a wrong attempt", func(t *testing.T) {
		for _, text := range []string{"what is this?", "1234", "12345678", "+15550100001", ""} {
			e := newSMSVerEnv(t)
			e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
			e.reset()

			res := e.must(text, smsVerOptions{}, smsVerClosed)
			e.expectPrompts(dp(verification.PromptKeyWrongCode))
			if got := e.variable(res, verification.VariableRemainingAttempts); got != "2" {
				t.Errorf("Wrong match. text: %q, expect: 2, got: %q", text, got)
			}
			if pg := e.progress(); pg.State != verification.StatePending {
				t.Errorf("Wrong match. the code stays, got: %+v", pg)
			}
		}
	})

	t.Run("the right code with separators", func(t *testing.T) {
		for _, input := range []string{"123456", "123 456", "123-456", " 123456 "} {
			e := newSMSVerEnv(t)
			e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
			e.reset()

			res := e.must(input, smsVerOptions{}, smsVerAdvanced)
			e.expectPrompts(dp(verification.PromptKeyVerified))
			if got := e.variable(res, verificationVariableText); got != "" {
				t.Errorf("Wrong match. got: %q", got)
			}
		}
	})
}

func Test_smsVerification_retries(t *testing.T) {
	t.Run("the attempts of a code are used and a send is left", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opts(map[string]any{"max_retries": float64(1), "max_attempts": float64(1)})
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.reset()

		// the code is dropped, the visitor is not verified and nothing is recorded
		res := e.must(smsVerWrongCode, o, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyRetry))
		if got := e.variable(res, verification.VariableResult); got != "locked" {
			t.Errorf("Wrong match. got: %q", got)
		}
		if e.failure() != "" || e.progress().State != verification.StateNone {
			t.Errorf("Wrong match. nothing is recorded and the state is none")
		}

		// the visitor sends the number again: a new code (the cooldown of the store passed)
		e.advance(verification.Cooldown + time.Second)
		e.reset()
		res = e.must(smsVerPhone(1), o, smsVerClosed)
		if got := res.path; len(got) != 3 || got[2] != action.TypeSMSVerification {
			t.Errorf("Wrong match. got: %v", got)
		}
		if len(e.sentSMS()) != 1 {
			t.Errorf("Wrong match. expect a new code, got: %d", len(e.sentSMS()))
		}

		// the second code is wrong too: no send is left
		e.reset()
		res = e.must(smsVerWrongCode, o, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyFailed))
		if got := e.variable(res, verification.VariableIssueReason); got != "retries_exhausted" {
			t.Errorf("Wrong match. got: %q", got)
		}
		if e.failure() != "retries_exhausted" {
			t.Errorf("Wrong match. the failure is recorded")
		}
	})

	t.Run("the number sent again inside the cooldown is a retry prompt", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opts(map[string]any{"max_retries": float64(1), "max_attempts": float64(1)})
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.must(smsVerWrongCode, o, smsVerClosed) // locked: the code is dropped
		e.reset()

		// no code is waiting, the limit is not reached: retry, nothing is sent or recorded
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyRetry))
		if len(e.sentSMS()) != 0 || e.failure() != "" {
			t.Errorf("Wrong match. nothing is sent or recorded")
		}
	})

	t.Run("max_retries sends and no more", func(t *testing.T) {
		for _, retries := range []float64{0, 1, 4} {
			e := newSMSVerEnv(t)
			o := opts(map[string]any{"max_retries": retries, "max_attempts": float64(1)})

			sends := int(retries) + 1
			for n := 1; n <= sends; n++ {
				e.advance(verification.Cooldown + time.Second)
				e.must(smsVerPhone(n), o, smsVerClosed)
				e.must(smsVerWrongCode, o, smsVerClosed)
			}
			if got := len(e.sentSMS()); got != sends {
				t.Errorf("Wrong match. max_retries: %v, expect sends: %d, got: %d", retries, sends, got)
			}
			if e.failure() != "retries_exhausted" {
				t.Errorf("Wrong match. max_retries: %v, the last wrong code is the failure, got: %q", retries, e.failure())
			}

			// a new number is not sent
			e.advance(verification.Cooldown + time.Second)
			e.reset()
			e.must(smsVerPhone(2), o, smsVerClosed)
			if len(e.sentSMS()) != 0 {
				t.Errorf("Wrong match. max_retries: %v, nothing is sent after the failure", retries)
			}
		}
	})
}

func Test_smsVerification_failureIsKept(t *testing.T) {
	e := newSMSVerEnv(t)
	o := opts(map[string]any{"max_attempts": float64(1)})
	e.must(smsVerPhone(1), o, smsVerClosed)
	e.must(smsVerWrongCode, o, smsVerClosed)
	if e.failure() != "retries_exhausted" {
		t.Fatalf("Wrong match. got: %q", e.failure())
	}

	// the number again: the action fails at once, nothing is sent, the counter is not used
	e.advance(verification.Cooldown + time.Second)
	e.reset()
	issues := e.progress().ConversationIssues
	res := e.must(smsVerPhone(2), o, smsVerClosed)
	e.expectPrompts(dp(verification.PromptKeyFailed))
	if got := e.variable(res, verification.VariableIssueReason); got != "retries_exhausted" {
		t.Errorf("Wrong match. got: %q", got)
	}
	if len(e.sentSMS()) != 0 || e.progress().ConversationIssues != issues {
		t.Errorf("Wrong match. nothing is sent or counted")
	}

	// a question goes to the pending target of the check too, which fails at once: nothing asks for the number again
	e.reset()
	res = e.must("hello", o, smsVerClosed)
	if got := res.path; len(got) != 2 || got[0] != action.TypeVerificationCheck || got[1] != action.TypeSMSVerification {
		t.Errorf("Wrong match. got: %v", got)
	}
	e.expectPrompts(dp(verification.PromptKeyFailed))
	if len(e.sentSMS()) != 0 || e.progress().ConversationIssues != issues {
		t.Errorf("Wrong match. nothing is sent or counted")
	}

	// the code of the earlier code does not help
	e.reset()
	res = e.must(smsVerCode, o, smsVerClosed)
	if got := res.path; len(got) != 2 || got[1] != action.TypeSMSVerification {
		t.Errorf("Wrong match. got: %v", got)
	}
	e.expectPrompts(dp(verification.PromptKeyFailed))
}

func Test_smsVerification_failureTarget(t *testing.T) {
	o := func() smsVerOptions {
		return opts(map[string]any{"max_attempts": float64(1), "failure_target_id": smsVerTargetID.String()})
	}

	t.Run("the failure goes to the target and a code is removed from the text", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), o(), smsVerClosed)

		res := e.must(smsVerWrongCode, o(), smsVerMoved)
		if len(e.sentPrompts()) != 1 { // the code_sent prompt of the first message only
			t.Errorf("Wrong match. the failed text is not sent when the flow moves on, got: %q", e.sentPrompts())
		}
		if got := e.variable(res, verification.VariableIssueResult); got != "failed" {
			t.Errorf("Wrong match. got: %q", got)
		}
		if got := e.variable(res, verificationVariableText); got != "" {
			t.Errorf("Wrong match. the code shape is removed, got: %q", got)
		}
		if e.failure() != "retries_exhausted" {
			t.Errorf("Wrong match. got: %q", e.failure())
		}
	})

	t.Run("a question is kept for the next actions", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), o(), smsVerClosed)

		res := e.must("I want to talk to a person", o(), smsVerMoved)
		if got := e.variable(res, verificationVariableText); got != "I want to talk to a person" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("the next run of the action fails at once to the target", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), o(), smsVerClosed)
		e.must(smsVerWrongCode, o(), smsVerMoved)

		e.advance(verification.Cooldown + time.Second)
		e.reset()
		e.must(smsVerPhone(2), o(), smsVerMoved)
		if len(e.sentSMS()) != 0 {
			t.Errorf("Wrong match. nothing is sent")
		}
	})

	t.Run("a target that is not in the flow ends the run with the failed text", func(t *testing.T) {
		e := newSMSVerEnv(t)
		oo := opts(map[string]any{"max_attempts": float64(1), "failure_target_id": "bbbbbbbb-0000-11f0-8000-0000000000ff"})
		e.must(smsVerPhone(1), oo, smsVerClosed)
		e.reset()

		e.must(smsVerWrongCode, oo, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyFailed))
	})
}

// a run that reaches the action without a collected number sends nothing, counts nothing and records nothing.
func Test_smsVerification_noCollectedNumber(t *testing.T) {
	e := newSMSVerEnv(t)

	res := e.msgFrom("hello", e.actions(smsVerOptions{}), 2)
	if res.outcome != smsVerClosed {
		t.Errorf("Wrong match. got: %s", res.outcome)
	}
	e.expectPrompts(dp(verification.PromptKeyRetry))
	if len(e.sentSMS()) != 0 || e.progress().ConversationIssues != 0 || e.failure() != "" {
		t.Errorf("Wrong match. nothing is sent, counted or recorded")
	}
}

func Test_smsVerification_limits(t *testing.T) {
	t.Run("the same number 3 times in 10 minutes", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opts(map[string]any{"max_retries": float64(4), "max_attempts": float64(1)})

		for n := 1; n <= 3; n++ {
			e.advance(verification.Cooldown + time.Second)
			e.must(smsVerPhone(1), o, smsVerClosed)
			e.must(smsVerWrongCode, o, smsVerClosed)
		}

		e.advance(verification.Cooldown + time.Second)
		e.reset()
		res := e.must(smsVerPhone(1), o, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyFailed))
		if got := e.variable(res, verification.VariableIssueReason); got != "rate_limited" {
			t.Errorf("Wrong match. got: %q", got)
		}
		if len(e.sentSMS()) != 0 || e.failure() != "rate_limited" {
			t.Errorf("Wrong match. nothing is sent and the failure is recorded")
		}
	})

	t.Run("a waiting code is not a failure of a resend", func(t *testing.T) {
		e := newSMSVerEnv(t)
		// two numbers in a row: the reserve of the second is refused by the cooldown, the first code waits. The second
		// message never reaches the sms_verification issue path through the check (the check sends it to the code
		// path), so start at the action as a parallel message does.
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
		e.reset()

		e.db.progressOnce = &verification.Progress{State: verification.StateNone} // the snapshot of a parallel message
		e.msgFrom(smsVerPhone(1), e.actions(smsVerOptions{}), 1)                  // collect -> sms_verification
		e.expectPrompts(dp(verification.PromptKeyCodeSent))
		if len(e.sentSMS()) != 0 {
			t.Errorf("Wrong match. nothing is sent again")
		}

		e.reset()
		e.db.progressOnce = &verification.Progress{State: verification.StateNone}
		e.msgFrom(smsVerPhone(2), e.actions(smsVerOptions{}), 1)
		e.expectPrompts(dp(verification.PromptKeyRetry))
		if e.failure() != "" || e.progress().PendingPhone != smsVerPhone(1) {
			t.Errorf("Wrong match. the first code stays and nothing is recorded")
		}
	})
}

func Test_smsVerification_sendFailures(t *testing.T) {
	tests := []struct {
		name         string
		err          error
		expectReason string
	}{
		{"source required", cerrors.InvalidArgument(commonoutline.ServiceNameMessageManager, "SOURCE_REQUIRED", "x"), "source_required"},
		{"destination not allowed", cerrors.InvalidArgument(commonoutline.ServiceNameMessageManager, "DESTINATION_NOT_WHITELISTED", "x"), "destination_not_allowed"},
		{"destination invalid", cerrors.InvalidArgument(commonoutline.ServiceNameMessageManager, "DESTINATION_INVALID", "x"), "invalid_number"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSMSVerEnv(t)
			e.smsErr = tt.err

			res := e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
			e.expectPrompts(dp(verification.PromptKeyFailed))
			if got := e.variable(res, verification.VariableIssueReason); got != tt.expectReason {
				t.Errorf("Wrong match. expect: %s, got: %q", tt.expectReason, got)
			}
			if e.failure() != tt.expectReason {
				t.Errorf("Wrong match. the failure is recorded, got: %q", e.failure())
			}
			if pg := e.progress(); pg.State != verification.StateNone {
				t.Errorf("Wrong match. the pending code is cancelled, got: %+v", pg)
			}
		})
	}
}

// an error that is not the fault of the visitor takes the failure exit of that run only: nothing is recorded and the
// next message can try again.
func Test_smsVerification_internalErrorWritesNoFailure(t *testing.T) {
	t.Run("the send fails with an unknown error", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.smsErr = errors.New("boom")

		res := e.must(smsVerPhone(1), smsVerOptions{sms: map[string]any{"max_retries": float64(1)}}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyFailed))
		if got := e.variable(res, verification.VariableIssueReason); got != "internal" {
			t.Errorf("Wrong match. got: %q", got)
		}
		if e.failure() != "" {
			t.Errorf("Wrong match. no failure is recorded, got: %q", e.failure())
		}

		// the send works again: the next message sends the code
		e.smsErr = nil
		e.advance(time.Minute)
		e.reset()
		e.must(smsVerPhone(1), smsVerOptions{sms: map[string]any{"max_retries": float64(1)}}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyCodeSent))
		if pg := e.progress(); pg.State != verification.StatePending {
			t.Errorf("Wrong match. a code is waiting, got: %+v", pg)
		}
	})

	t.Run("the counters of the sends are kept: with max_retries 0 the next number ends the verification", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.smsErr = errors.New("boom")
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
		if e.failure() != "" {
			t.Fatalf("Wrong match. no failure is recorded, got: %q", e.failure())
		}

		e.smsErr = nil
		e.advance(time.Minute)
		e.reset()
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
		if len(e.sentSMS()) != 0 || e.failure() != "retries_exhausted" {
			t.Errorf("Wrong match. nothing is sent and the end of the sends is recorded, got: %q %q", e.sentSMS(), e.failure())
		}
	})

	t.Run("the check fails with a store error", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)

		e.db.failAttempt.Store(true)
		e.reset()
		e.must(smsVerCode, smsVerOptions{}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyFailed))
		if e.failure() != "" {
			t.Errorf("Wrong match. no failure is recorded, got: %q", e.failure())
		}

		// the store works again: the same code is checked and verifies
		e.db.failAttempt.Store(false)
		e.reset()
		e.must(smsVerCode, smsVerOptions{}, smsVerAdvanced)
	})
}

func Test_smsVerification_untrusted(t *testing.T) {
	t.Run("a conversation that is not webchat never reaches the store", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.conv.Type = cvconversation.TypeLine

		// the check sends it to the collect, which ends the run without a text
		res := e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
		if got := res.path; len(got) != 2 {
			t.Errorf("Wrong match. got: %v", got)
		}
		if len(e.sentPrompts()) != 0 || len(e.sentSMS()) != 0 || e.db.storeCalls.Load() != 0 {
			t.Errorf("Wrong match. nothing is sent and the store is not used, calls: %d", e.db.storeCalls.Load())
		}
		if got := e.variable(res, verificationVariableCollectPhone); got != "" {
			t.Errorf("Wrong match. no number is collected, got: %q", got)
		}

		// sms_verification itself fails closed with a reason, without a text and without a flag
		e.reset()
		res = e.msgFrom(smsVerPhone(1), e.actions(smsVerOptions{}), 2)
		if res.outcome != smsVerClosed || e.variable(res, verification.VariableIssueReason) != "not_supported" {
			t.Errorf("Wrong match. got: %s, %q", res.outcome, e.variable(res, verification.VariableIssueReason))
		}
		if len(e.sentPrompts()) != 0 || len(e.sentSMS()) != 0 || e.db.storeCalls.Load() != 0 {
			t.Errorf("Wrong match. nothing is sent and the store is not used, calls: %d", e.db.storeCalls.Load())
		}
	})

	t.Run("another customer", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.conv.CustomerID = smsTestWidgetID

		res := e.msgFrom(smsVerPhone(1), e.actions(smsVerOptions{}), 2)
		if e.variable(res, verification.VariableIssueReason) != "not_supported" || e.db.storeCalls.Load() != 0 {
			t.Errorf("Wrong match. got: %q", e.variable(res, verification.VariableIssueReason))
		}
	})

	t.Run("the conversation can not be read", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.convErr = errors.New("down")

		res := e.msgFrom(smsVerPhone(1), e.actions(smsVerOptions{}), 2)
		if e.variable(res, verification.VariableIssueReason) != "internal" || e.db.storeCalls.Load() != 0 || len(e.sentSMS()) != 0 {
			t.Errorf("Wrong match. got: %q", e.variable(res, verification.VariableIssueReason))
		}
	})

	t.Run("a failure target is taken without a text", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.conv.Type = cvconversation.TypeLine

		o := opts(map[string]any{"failure_target_id": smsVerTargetID.String()})
		res := e.msgFrom(smsVerPhone(1), e.actions(o), 2)
		if res.outcome != smsVerMoved || len(e.sentPrompts()) != 0 {
			t.Errorf("Wrong match. got: %s, %q", res.outcome, e.sentPrompts())
		}
	})
}

func Test_smsVerification_optionRecheck(t *testing.T) {
	// a flow that was saved before the validation: the action refuses it before anything is sent
	tests := []struct {
		name   string
		option map[string]any
		reason string
	}{
		{"code length", map[string]any{"code_length": float64(3)}, "invalid_code_length"},
		{"max retries", map[string]any{"max_retries": float64(9)}, "internal"},
		{"code timeout", map[string]any{"code_timeout": float64(5)}, "internal"},
		{"prompt of another action", map[string]any{"prompts": map[string]any{"ask_phone": "x"}}, "internal"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSMSVerEnv(t)

			res := e.msgFrom(smsVerPhone(1), e.actions(opts(tt.option)), 2)
			if res.outcome != smsVerClosed || e.variable(res, verification.VariableIssueReason) != tt.reason {
				t.Errorf("Wrong match. got: %s, %q", res.outcome, e.variable(res, verification.VariableIssueReason))
			}
			if len(e.sentSMS()) != 0 || len(e.sentPrompts()) != 0 || e.db.storeCalls.Load() != 0 || e.failure() != "" {
				t.Errorf("Wrong match. nothing is sent, the store is not used and nothing is recorded")
			}
		})
	}
}

func Test_smsVerification_prompts(t *testing.T) {
	t.Run("custom, empty and substituted prompts", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opts(map[string]any{
			"prompts": map[string]any{
				"code_sent":  "Sent. [${verify.code}] [${voipbin.conversation_message.text}] [${other_variable}]",
				"wrong_code": "",
			},
		})

		e.must(smsVerPhone(1), o, smsVerClosed)
		e.expectPrompts("Sent. [] [] [other]")

		e.reset()
		e.must(smsVerWrongCode, o, smsVerClosed)
		e.expectPrompts() // an empty prompt sends nothing
	})

	t.Run("a prompt that is too long after the substitution is the default text", func(t *testing.T) {
		for _, tt := range []struct {
			name   string
			value  string
			expect string
		}{
			{"300 fits", strings.Repeat("v", 300), strings.Repeat("v", 300)},
			{"301 is too long", strings.Repeat("v", 301), dp(verification.PromptKeyCodeSent)},
		} {
			e := newSMSVerEnv(t)
			e.other = tt.value

			e.must(smsVerPhone(1), opts(map[string]any{"prompts": map[string]any{"code_sent": "${other_variable}"}}), smsVerClosed)
			if got := e.sentPrompts(); len(got) != 1 || got[0] != tt.expect {
				t.Errorf("Wrong match. %s, got: %q", tt.name, got)
			}
		}
	})
}

func Test_smsVerification_failClosed(t *testing.T) {
	t.Run("the text of the visitor can not be removed: the flow stops", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)

		e.db.failVariableUpdate.Store(true)
		res := e.msg(smsVerCode, smsVerOptions{})
		if res.err == nil || res.outcome == smsVerAdvanced {
			t.Errorf("Wrong match. expect: an error, got: %v, %s", res.err, res.outcome)
		}
	})

	t.Run("the target can not be set: the flow stops", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opts(map[string]any{"max_attempts": float64(1), "failure_target_id": smsVerTargetID.String()})
		e.must(smsVerPhone(1), o, smsVerClosed)

		e.db.failActiveflowUpdate.Store(true)
		res := e.msg(smsVerWrongCode, o)
		if res.err == nil {
			t.Errorf("Wrong match. expect: an error")
		}
	})

	t.Run("the run can not be ended: the flow stops", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.db.failActiveflowUpdate.Store(true)

		res := e.msg("hello", smsVerOptions{})
		if res.err == nil {
			t.Errorf("Wrong match. expect: an error")
		}
	})

	t.Run("the check fails: the visitor is not verified", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)

		e.db.failAttempt.Store(true)
		e.reset()
		res := e.must(smsVerCode, smsVerOptions{}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyFailed))
		if got := e.variable(res, verification.VariableIssueReason); got != "internal" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("the failure can not be recorded: the failure exit is taken", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)

		e.db.failAttempt.Store(true)
		e.db.failFail.Store(true)
		e.reset()
		e.must(smsVerCode, smsVerOptions{}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyFailed))
		if e.failure() != "" {
			t.Errorf("Wrong match. nothing is recorded")
		}
	})
}

// a message that a parallel message verified: the failure is never written over a verified state.
func Test_smsVerification_verifiedByAParallelMessage(t *testing.T) {
	t.Run("the failure does not overwrite the verified state", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
		e.must(smsVerCode, smsVerOptions{}, smsVerAdvanced)

		// a stale snapshot says that a code is waiting; the check of the store tells the truth
		e.db.progressOnce = &verification.Progress{State: verification.StatePending}
		e.db.attemptExpired.Store(true)
		e.reset()
		res := e.msgFrom(smsVerCode, e.actions(smsVerOptions{}), 2)
		if res.outcome != smsVerAdvanced || e.failure() != "" {
			t.Errorf("Wrong match. the visitor is verified, got: %s, %q", res.outcome, e.failure())
		}
		if len(e.sentPrompts()) != 0 {
			t.Errorf("Wrong match. no failed text for a verified visitor, got: %q", e.sentPrompts())
		}
		if got := e.variable(res, verificationVariableText); got != "" {
			t.Errorf("Wrong match. the code is removed, got: %q", got)
		}
	})

	t.Run("the issue of a verified conversation goes on", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
		e.must(smsVerCode, smsVerOptions{}, smsVerAdvanced)

		e.db.progressOnce = &verification.Progress{State: verification.StateNone}
		e.reset()
		res := e.msgFrom(smsVerPhone(2), e.actions(smsVerOptions{}), 1)
		if res.outcome != smsVerAdvanced || len(e.sentSMS()) != 0 {
			t.Errorf("Wrong match. got: %s", res.outcome)
		}
		if got := e.variable(res, verification.VariableState); got != "verified" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})
}

func Test_smsVerification_afterAParallelMessage(t *testing.T) {
	// the check finds no state: a parallel message used it first
	t.Run("a parallel message used the last attempt: the failure is answered", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opts(map[string]any{"max_attempts": float64(1)})
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.must(smsVerWrongCode, o, smsVerClosed) // the failure is recorded, the state is gone

		e.db.progressOnce = &verification.Progress{State: verification.StatePending}
		e.reset()
		res := e.msgFrom(smsVerWrongCode, e.actions(o), 2)
		e.expectPrompts(dp(verification.PromptKeyFailed))
		if got := e.variable(res, verification.VariableIssueReason); got != "retries_exhausted" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("no failure and a send is left: retry", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opts(map[string]any{"max_retries": float64(1)})

		e.db.progressOnce = &verification.Progress{State: verification.StatePending}
		e.msgFrom(smsVerWrongCode, e.actions(o), 2)
		e.expectPrompts(dp(verification.PromptKeyRetry))
	})

	t.Run("no failure and no send is left: failed", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed) // one issue, the limit is 1
		e.mr.FlushAll()                                       // the state is gone; so is the counter. Count again.
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
		e.mr.Del(verifyStateKeyForTest())
		e.reset()

		e.db.progressOnce = &verification.Progress{State: verification.StatePending}
		res := e.msgFrom(smsVerWrongCode, e.actions(smsVerOptions{}), 2)
		e.expectPrompts(dp(verification.PromptKeyFailed))
		if got := e.variable(res, verification.VariableIssueReason); got != "retries_exhausted" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})
}

func Test_smsVerification_substituteOption(t *testing.T) {
	e := newSMSVerEnv(t)

	af := e.af("123456", e.actions(smsVerOptions{}))
	vars, _ := e.h.variableHandler.Get(context.Background(), af.ID)
	vars.Variables[verificationVariableCollectPhone] = smsVerPhone(1)

	act := action.Action{ID: smsVerActionID, Type: action.TypeSMSVerification, Option: map[string]any{
		"phone_number":      smsVerPhoneTemplate,
		"message":           "Code ${verify.code} for ${other_variable}",
		"failure_target_id": "${voipbin.conversation_message.text}",
		"prompts":           map[string]any{"failed": "Sorry ${other_variable}"},
	}}
	e.h.substituteActionOption(context.Background(), &act, vars)

	if act.Option["phone_number"] != smsVerPhone(1) {
		t.Errorf("Wrong match. the phone number is substituted, got: %v", act.Option["phone_number"])
	}
	if act.Option["message"] != "Code ${verify.code} for other" {
		t.Errorf("Wrong match. the placeholder survives, got: %v", act.Option["message"])
	}
	if act.Option["failure_target_id"] != "" {
		t.Errorf("Wrong match. the text of the visitor is empty in the option, got: %v", act.Option["failure_target_id"])
	}
	prompts, _ := act.Option["prompts"].(map[string]any)
	if prompts["failed"] != "Sorry ${other_variable}" {
		t.Errorf("Wrong match. the prompts stay templates, got: %v", prompts)
	}

	collect := action.Action{ID: smsVerCollectID, Type: action.TypePhoneNumberCollect, Option: map[string]any{
		"prompts": map[string]any{"ask_phone": "Hi ${other_variable}"},
	}}
	e.h.substituteActionOption(context.Background(), &collect, vars)
	if p, _ := collect.Option["prompts"].(map[string]any); p["ask_phone"] != "Hi ${other_variable}" {
		t.Errorf("Wrong match. the prompts stay templates, got: %v", collect.Option)
	}
}

func Test_smsVerification_mediaType(t *testing.T) {
	for _, typ := range []action.Type{action.TypeVerificationCheck, action.TypePhoneNumberCollect, action.TypeSMSVerification} {
		medias, ok := action.MapRequiredMediasByType[typ]
		if !ok || len(medias) != 1 || medias[0] != action.MediaTypeNone {
			t.Errorf("Wrong match. type: %s, got: %v", typ, medias)
		}
		if _, ok := actionDispatchTarget[typ]; !ok {
			t.Errorf("Wrong match. type: %s has no dispatch target", typ)
		}
	}
}

func verifyStateKeyForTest() string {
	return "verify:state:" + smsTestConversationID.String()
}

// the gate is closed when a handler that reads the text of the visitor can not do its step: the executor gets the
// error and no action follows. verification_check reads no text and takes none_target_id when the store fails.
func Test_executeAction_verificationGateIsClosedOnError(t *testing.T) {
	for _, typ := range []action.Type{action.TypeSMSVerification, action.TypePhoneNumberCollect} {
		t.Run(string(typ), func(t *testing.T) {
			e := newSMSVerEnv(t)
			acts := e.actions(smsVerOptions{})
			af := e.af(smsVerPhone(1), acts)
			for _, a := range acts {
				if a.Type == typ {
					af.CurrentAction = a
				}
			}

			e.db.failVariableGet.Store(true)
			res, err := e.h.executeAction(context.Background(), af)
			if err == nil || res != nil {
				t.Errorf("Wrong match. the gate must be closed with an error. res: %v, err: %v", res, err)
			}
		})
	}
}

// verification_check sends a conversation without a state to none_target_id: when that move can not be stored, the
// executor gets the error and no action follows.
func Test_executeAction_verificationCheckGateIsClosedOnError(t *testing.T) {
	e := newSMSVerEnv(t)
	acts := e.actions(smsVerOptions{})
	af := e.af(smsVerPhone(1), acts)
	af.CurrentAction = acts[0]
	if af.CurrentAction.Type != action.TypeVerificationCheck {
		t.Fatalf("Wrong match. the first action is the check, got: %s", af.CurrentAction.Type)
	}

	e.db.failActiveflowUpdate.Store(true)
	res, err := e.h.executeAction(context.Background(), af)
	if err == nil || res != nil {
		t.Errorf("Wrong match. the gate must be closed with an error. res: %v, err: %v", res, err)
	}
}

// a visitor who is verified already: the text of the visitor (a code or a number) is removed and the flow goes on.
func Test_smsVerification_verifiedAtTheStartRemovesText(t *testing.T) {
	e := newSMSVerEnv(t)
	e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
	e.must(smsVerCode, smsVerOptions{}, smsVerAdvanced)

	e.reset()
	res := e.msgFrom(smsVerCode, e.actions(smsVerOptions{}), 2)
	if res.err != nil || res.outcome != smsVerAdvanced {
		t.Fatalf("Wrong match. got: %s, %v", res.outcome, res.err)
	}
	if got := e.variable(res, verificationVariableText); got != "" {
		t.Errorf("Wrong match. the text is removed, got: %q", got)
	}
	if len(e.sentSMS()) != 0 || len(e.sentPrompts()) != 0 {
		t.Errorf("Wrong match. nothing is sent, got: %q %q", e.sentSMS(), e.sentPrompts())
	}
}

// not being able to read the state never lets a visitor pass: the code is issued, not skipped.
func Test_smsVerification_progressErrorIsNotVerified(t *testing.T) {
	e := newSMSVerEnv(t)
	e.db.failProgress.Store(true)
	e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
	if got := len(e.sentSMS()); got != 1 {
		t.Errorf("Wrong match. the code is issued. got: %d", got)
	}
	if p := e.progress(); p != nil && p.State == verification.StateVerified {
		t.Errorf("Wrong match. the visitor must not be verified")
	}
}

// the number sent again at the limit of the sends is a failure, not a retry.
func Test_smsVerification_cooldownAtTheLimitFails(t *testing.T) {
	e := newSMSVerEnv(t)
	o := opts(map[string]any{"max_retries": 0, "max_attempts": 1})
	e.must(smsVerPhone(1), o, smsVerClosed)
	e.must(smsVerWrongCode, o, smsVerClosed)
	e.reset()
	e.must(smsVerPhone(1), o, smsVerClosed)
	if e.failure() == "" {
		t.Errorf("Wrong match. the failure is recorded at the limit of the sends")
	}
}
