package activeflowhandler

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// runAll runs the messages at the same time, each in its own activeflow as the conversation does, and returns the
// activeflows. A start gate makes them go together.
func (e *smsVerEnv) runAll(texts []string, option map[string]any) []*activeflow.Activeflow {
	e.t.Helper()

	afs := make([]*activeflow.Activeflow, len(texts))
	for i, text := range texts {
		afs[i] = e.af(text, option)
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, len(texts))
	for i := range afs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = e.exec(afs[i])
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			e.t.Fatalf("Wrong match. message %d expect: ok, got: %v", i, err)
		}
	}

	return afs
}

func (e *smsVerEnv) countVar(afs []*activeflow.Activeflow, key, value string) int {
	n := 0
	for _, af := range afs {
		if e.db.variable(af.ID, key) == value {
			n++
		}
	}
	return n
}

func smsVerRepeat(text string, n int) []string {
	res := make([]string, n)
	for i := range res {
		res[i] = text
	}
	return res
}

// The messages of a conversation are handled in parallel and in any order, on any number of instances. The state
// changes are the scripts of the store, so the limits hold. Run it with -race.
func Test_smsVerification_concurrent(t *testing.T) {
	const n = 30

	t.Run("the same number at once is one sms", func(t *testing.T) {
		e := newSMSVerEnv(t)

		e.runAll(smsVerRepeat(smsVerPhone(1), n), map[string]any{})
		if got := e.sentSMS(); len(got) != 1 {
			t.Errorf("Wrong match. expect: 1 sms, got: %d", len(got))
		}
		if got := e.progress().ConversationIssues; got != 1 {
			t.Errorf("Wrong match. expect: 1 issue, got: %d", got)
		}
		for _, p := range e.sentPrompts() {
			if p != dp(verification.PromptKeyCodeSent) {
				t.Errorf("Wrong match. got: %q", p)
			}
		}
		if len(e.sentPrompts()) != n {
			t.Errorf("Wrong match. expect: %d prompts, got: %d", n, len(e.sentPrompts()))
		}
	})

	t.Run("different numbers at once are one sms", func(t *testing.T) {
		e := newSMSVerEnv(t)

		texts := make([]string, n)
		for i := range texts {
			texts[i] = smsVerPhone(i + 1)
		}
		e.runAll(texts, map[string]any{})
		if got := e.sentSMS(); len(got) != 1 {
			t.Errorf("Wrong match. expect: 1 sms, got: %d", len(got))
		}
		if got := e.progress().ConversationIssues; got != 1 {
			t.Errorf("Wrong match. expect: 1 issue, got: %d", got)
		}
	})

	t.Run("wrong codes at once never use more than max_attempts", func(t *testing.T) {
		for _, attempts := range []int{1, 2, 3} {
			e := newSMSVerEnv(t)
			opt := map[string]any{"max_attempts": float64(attempts)}
			e.must(smsVerPhone(1), opt, smsVerClosed)

			afs := e.runAll(smsVerRepeat(smsVerWrongCode, n), opt)
			mismatch := e.countVar(afs, verification.VariableResult, "mismatch")
			locked := e.countVar(afs, verification.VariableResult, "locked")
			none := e.countVar(afs, verification.VariableResult, "none")
			if locked != 1 || mismatch != attempts-1 || mismatch+locked+none != n {
				t.Errorf("Wrong match. attempts: %d, mismatch: %d, locked: %d, none: %d", attempts, mismatch, locked, none)
			}
		}
	})

	t.Run("right codes at once verify once", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)
		e.reset()

		afs := e.runAll(smsVerRepeat(smsVerCode, n), map[string]any{})
		if got := e.countVar(afs, verification.VariableResult, "success"); got != 1 {
			t.Errorf("Wrong match. expect: 1 success, got: %d", got)
		}
		// the others read the verified state first (nothing to do) or lose the check (already_verified)
		if got := e.countVar(afs, verification.VariableResult, "already_verified"); got > n-1 {
			t.Errorf("Wrong match. got: %d already_verified", got)
		}
		e.expectPrompts(dp(verification.PromptKeyVerified))
		for _, af := range afs {
			if af.ForwardStackID != stack.IDEmpty || af.ForwardActionID != action.IDEmpty {
				t.Errorf("Wrong match. the flow must go on")
			}
			if e.db.variable(af.ID, verification.VariableResult) == "success" && e.db.variable(af.ID, smsVerificationVariableText) != "" {
				t.Errorf("Wrong match. the code of the verifying message stays in the variable")
			}
		}
	})

	t.Run("resends at once never go over max_retries", func(t *testing.T) {
		for _, retries := range []int{0, 1, 2, 4} {
			e := newSMSVerEnv(t)
			opt := map[string]any{"max_retries": float64(retries)}

			seq := 0
			for round := 0; round < 8; round++ {
				e.advance(verification.Cooldown + time.Second)

				texts := make([]string, 10)
				for i := range texts {
					seq++
					texts[i] = smsVerPhone(seq)
				}
				e.runAll(texts, opt)
			}

			if got := len(e.sentSMS()); got != retries+1 {
				t.Errorf("Wrong match. max_retries: %d, expect sends: %d, got: %d", retries, retries+1, got)
			}
			if got := e.progress().ConversationIssues; got != retries+1 {
				t.Errorf("Wrong match. max_retries: %d, expect issues: %d, got: %d", retries, retries+1, got)
			}
		}
	})
}

// The debug logs of the service print the substituted option and the variables. Nothing of the visitor and nothing of
// the code may be in them, in the stored option, in the update of the activeflow or in a variable, except the
// verified number that the flow asks for.
func Test_smsVerification_noLeak(t *testing.T) {
	const (
		visitorPhone = "+1 555 010 0001"
		fullPhone    = "+15550100001"
		nationalPart = "15550100001"
		wrongCode    = "654321"
	)
	secrets := []string{visitorPhone, fullPhone, nationalPart, smsVerCode, wrongCode, "5550100001"}

	std := logrus.StandardLogger()
	oldHooks := std.ReplaceHooks(make(logrus.LevelHooks))
	oldLevel, oldOut, oldFormatter := std.GetLevel(), std.Out, std.Formatter
	buf := &bytes.Buffer{}
	std.SetOutput(buf)
	std.SetLevel(logrus.DebugLevel)
	std.SetFormatter(&logrus.JSONFormatter{})
	std.AddHook(logredact.New())
	logredact.Reset()
	t.Cleanup(func() {
		std.ReplaceHooks(oldHooks)
		std.SetOutput(oldOut)
		std.SetLevel(oldLevel)
		std.SetFormatter(oldFormatter)
		logredact.Reset()
	})

	e := newSMSVerEnv(t)
	ctx := context.Background()
	opt := map[string]any{
		"message":           "Acme code ${verify.code}",
		"max_attempts":      float64(2),
		"failure_target_id": smsVerTargetID.String(),
		"prompts":           map[string]any{"code_sent": "Sent. ${verify.code}${voipbin.conversation_message.text}"},
	}

	var afs []*activeflow.Activeflow
	step := func(text string, expect smsVerOutcome) {
		af := e.af(text, opt)
		afs = append(afs, af)

		// the substitution and the log of the shared code, as updateNextAction does them
		v, err := e.h.variableHandler.Get(ctx, af.ID)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		act := &action.Action{ID: af.CurrentAction.ID, Type: action.TypeSMSVerification, Option: map[string]any{}}
		raw, _ := json.Marshal(opt)
		_ = json.Unmarshal(raw, &act.Option)
		e.h.substituteActionOption(ctx, act, v)
		af.CurrentAction = *act
		logrus.WithFields(logrus.Fields{"variable": v, "action": act}).Debugf("Substituted the action option. action_id: %s, action_type: %s", act.ID, act.Type)

		out, errExec := e.exec(af)
		if errExec != nil || out != expect {
			t.Fatalf("Wrong match. expect: %s, got: %s, %v", expect, out, errExec)
		}

		vAfter, _ := e.h.variableHandler.Get(ctx, af.ID)
		logrus.WithField("variable", vAfter).Debugf("The variables after the step.")
	}

	step("hello", smsVerClosed)
	step(visitorPhone, smsVerClosed)
	step(wrongCode, smsVerClosed)
	step(wrongCode, smsVerClosed) // locks, a send is left
	e.advance(verification.Cooldown + time.Second)
	step(visitorPhone, smsVerClosed)
	step(smsVerCode, smsVerAdvanced)

	if len(e.sentSMS()) != 2 {
		t.Fatalf("Wrong match. expect: 2 sms, got: %d", len(e.sentSMS()))
	}

	logs := buf.String()
	if logs == "" || !strings.Contains(logs, "Substituted the action option") {
		t.Fatalf("Wrong match. the debug logs are not captured")
	}
	for _, secret := range secrets {
		if strings.Contains(logs, secret) {
			t.Errorf("Wrong match. the logs have a value of the visitor or the code: %q", secret)
		}
	}

	// the updates of the activeflow (the current action and the stack are stored there)
	for _, upd := range e.db.updates {
		for _, secret := range secrets {
			if strings.Contains(upd, secret) {
				t.Errorf("Wrong match. an update of the activeflow has: %q", secret)
			}
		}
	}

	// the stored option and the variables of every activeflow
	for _, af := range afs {
		opts, _ := json.Marshal(af.CurrentAction)
		stacks, _ := json.Marshal(af.StackMap)
		for _, secret := range secrets {
			if strings.Contains(string(opts), secret) || strings.Contains(string(stacks), secret) {
				t.Errorf("Wrong match. the stored action has: %q", secret)
			}
		}

		v, _ := e.h.variableHandler.Get(ctx, af.ID)
		for k, val := range v.Variables {
			if k == verification.VariablePhoneNumber {
				continue
			}
			// the text of the visitor is the message of the visitor, set outside this action. The issued code must
			// not be in it when the flow goes on, and the other variables have none of the values.
			check := secrets
			if k == smsVerificationVariableText {
				check = []string{smsVerCode}
			}
			for _, secret := range check {
				if strings.Contains(val, secret) {
					t.Errorf("Wrong match. the variable %s has: %q", k, secret)
				}
			}
		}
	}

	// the prompts that the visitor got and the code in the sms
	for _, p := range e.sentPrompts() {
		for _, secret := range []string{smsVerCode, wrongCode, fullPhone} {
			if strings.Contains(p, secret) {
				t.Errorf("Wrong match. a prompt has: %q", secret)
			}
		}
	}
	if got := e.sentSMS(); got[0] != "Acme code "+smsVerCode {
		t.Errorf("Wrong match. got: %q", got)
	}
}
