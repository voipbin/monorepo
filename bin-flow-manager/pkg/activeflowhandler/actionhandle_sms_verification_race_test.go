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

	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// runAll runs the messages at the same time, each in its own activeflow as the conversation does, from the first action
// of the layout. A start gate makes them go together.
func (e *smsVerEnv) runAll(texts []string, o smsVerOptions) []*smsVerResult {
	e.t.Helper()

	actions := e.actions(o)
	results := make([]*smsVerResult, len(texts))

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range texts {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i] = e.msgFrom(texts[i], actions, 0)
		}(i)
	}
	close(start)
	wg.Wait()

	for i, res := range results {
		if res.err != nil {
			e.t.Fatalf("Wrong match. message %d expect: ok, got: %v", i, res.err)
		}
	}

	return results
}

func (e *smsVerEnv) countVar(results []*smsVerResult, key, value string) int {
	n := 0
	for _, res := range results {
		if e.variable(res, key) == value {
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

		e.runAll(smsVerRepeat(smsVerPhone(1), n), smsVerOptions{})
		if got := e.sentSMS(); len(got) != 1 {
			t.Errorf("Wrong match. expect: 1 sms, got: %d", len(got))
		}
		if got := e.progress().ConversationIssues; got != 1 {
			t.Errorf("Wrong match. expect: 1 issue, got: %d", got)
		}
		// the number that arrives while the code waits is a wrong attempt, so the duplicates may use the attempts and
		// the failure is the only record that is allowed
		if f := e.failure(); f != "" && f != "retries_exhausted" {
			t.Errorf("Wrong match. got: %q", f)
		}
	})

	t.Run("different numbers at once are one sms", func(t *testing.T) {
		e := newSMSVerEnv(t)

		texts := make([]string, n)
		for i := range texts {
			texts[i] = smsVerPhone(i + 1)
		}
		e.runAll(texts, smsVerOptions{})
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
			o := opts(map[string]any{"max_attempts": float64(attempts)})
			e.must(smsVerPhone(1), o, smsVerClosed)

			results := e.runAll(smsVerRepeat(smsVerWrongCode, n), o)
			mismatch := e.countVar(results, verification.VariableResult, "mismatch")
			if mismatch != attempts-1 {
				t.Errorf("Wrong match. attempts: %d, expect: %d wrong answers, got: %d", attempts, attempts-1, mismatch)
			}
			if got := e.countVar(results, verification.VariableResult, "success"); got != 0 {
				t.Errorf("Wrong match. a wrong code is never a success")
			}
			if e.failure() != "retries_exhausted" {
				t.Errorf("Wrong match. attempts: %d, the failure is recorded, got: %q", attempts, e.failure())
			}
			if got := e.countVar(results, verification.VariableIssueReason, "retries_exhausted"); got < 1 {
				t.Errorf("Wrong match. attempts: %d, the failure is answered, got: %d", attempts, got)
			}
		}
	})

	t.Run("right codes at once verify once", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), smsVerOptions{}, smsVerClosed)
		e.reset()

		results := e.runAll(smsVerRepeat(smsVerCode, n), smsVerOptions{})
		if got := e.countVar(results, verification.VariableResult, "success"); got != 1 {
			t.Errorf("Wrong match. expect: 1 success, got: %d", got)
		}
		e.expectPrompts(dp(verification.PromptKeyVerified))
		for _, res := range results {
			if res.outcome != smsVerAdvanced {
				t.Errorf("Wrong match. the flow must go on, got: %s", res.outcome)
			}
			// the message that verified removed the code; a message that found the verified state is a text for
			// the main flow
			if e.variable(res, verification.VariableResult) == "success" && e.variable(res, verificationVariableText) != "" {
				t.Errorf("Wrong match. the code of the verifying message stays in the variable")
			}
		}
	})

	t.Run("resends at once never go over max_retries", func(t *testing.T) {
		for _, retries := range []int{0, 1, 2, 4} {
			e := newSMSVerEnv(t)
			o := opts(map[string]any{"max_retries": float64(retries), "max_attempts": float64(1)})

			seq := 0
			for round := 0; round < 8; round++ {
				e.advance(verification.Cooldown + time.Second)

				texts := make([]string, 10)
				for i := range texts {
					seq++
					texts[i] = smsVerPhone(seq)
				}
				e.runAll(texts, o)
			}

			if got := len(e.sentSMS()); got > retries+1 {
				t.Errorf("Wrong match. max_retries: %d, expect at most %d sends, got: %d", retries, retries+1, got)
			}
			if got := e.progress().ConversationIssues; got > retries+1 {
				t.Errorf("Wrong match. max_retries: %d, expect at most %d issues, got: %d", retries, retries+1, got)
			}
		}
	})
}

// The debug logs of the service print the substituted option and the variables. Nothing of the visitor and nothing of
// the code may be in them, and the code is in no stored option, update of the activeflow or variable.
func Test_smsVerification_noLeak(t *testing.T) {
	const (
		visitorPhone = "+1 555 010 0001"
		fullPhone    = "+15550100001"
		nationalPart = "15550100001"
		nationalNum  = "5550100001"
		wrongCode    = "654321"
	)
	secrets := []string{visitorPhone, fullPhone, nationalPart, nationalNum, smsVerCode, wrongCode}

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
	o := opts(map[string]any{
		"message":           "Acme code ${verify.code}",
		"max_attempts":      float64(2),
		"max_retries":       float64(1),
		"failure_target_id": smsVerTargetID.String(),
		"prompts":           map[string]any{"code_sent": "Sent. ${verify.code}${voipbin.conversation_message.text}"},
	})

	var results []*smsVerResult
	step := func(text string, expect smsVerOutcome) {
		res := e.msg(text, o)
		results = append(results, res)
		if res.err != nil || res.outcome != expect {
			t.Fatalf("Wrong match. expect: %s, got: %s, %v", expect, res.outcome, res.err)
		}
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
		for _, secret := range []string{smsVerCode, wrongCode} {
			if strings.Contains(upd, secret) {
				t.Errorf("Wrong match. an update of the activeflow has: %q", secret)
			}
		}
	}

	ctx := context.Background()
	for _, res := range results {
		// the code is in no stored option and in no stack; the number of the visitor is the option of the action
		opt, _ := json.Marshal(res.af.CurrentAction)
		stacks, _ := json.Marshal(res.af.StackMap)
		for _, secret := range []string{smsVerCode, wrongCode} {
			if strings.Contains(string(opt), secret) || strings.Contains(string(stacks), secret) {
				t.Errorf("Wrong match. the stored action has: %q", secret)
			}
		}

		v, _ := e.h.variableHandler.Get(ctx, res.af.ID)
		for k, val := range v.Variables {
			// the text of the visitor is the message of the visitor, set outside the actions: the issued code is not in
			// it when the flow goes on
			check := []string{smsVerCode, wrongCode}
			if k == verificationVariableText {
				check = []string{smsVerCode}
			}
			for _, secret := range check {
				if strings.Contains(val, secret) {
					t.Errorf("Wrong match. the variable %s has a code", k)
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

	// the run that issued the code stored the number of the visitor as an option, as the design allows, and the
	// variable of the collected number holds it for the flow
	var issued *activeflow.Activeflow
	for _, res := range results {
		if e.variable(res, verificationVariableCollectPhone) == fullPhone {
			issued = res.af
			break
		}
	}
	if issued == nil {
		t.Errorf("Wrong match. the collected number is a variable of the run")
	}
}
