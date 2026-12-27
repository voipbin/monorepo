package activeflowhandler

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/verification"
)

// emailFaultDB answers the calls of the email verification that a test scripts; the others go to the real store.
// It is for the answers that only a parallel message or a broken store gives.
type emailFaultDB struct {
	*smsVerFakeDB

	reserve   func() (*verification.Reserved, error)
	attempt   func() (*verification.EmailVerified, error)
	progress  []*verification.EmailProgress // the answers in order; the last one stays
	failures  []string                      // the answers in order; the last one stays
	fail      func() (bool, error)
	cancelErr error
}

func (d *emailFaultDB) VerificationReserve(ctx context.Context, p *verification.ReserveParams) (*verification.Reserved, error) {
	if d.reserve != nil {
		return d.reserve()
	}
	return d.smsVerFakeDB.VerificationReserve(ctx, p)
}

func (d *emailFaultDB) VerificationCancel(ctx context.Context, p *verification.ReserveParams, refund bool) (bool, error) {
	if d.cancelErr != nil {
		return false, d.cancelErr
	}
	return d.smsVerFakeDB.VerificationCancel(ctx, p, refund)
}

func (d *emailFaultDB) VerificationEmailAttempt(ctx context.Context, id uuid.UUID, code string, limit int, now time.Time) (*verification.EmailVerified, error) {
	if d.attempt != nil {
		return d.attempt()
	}
	return d.smsVerFakeDB.VerificationEmailAttempt(ctx, id, code, limit, now)
}

func (d *emailFaultDB) VerificationEmailProgressGet(ctx context.Context, id uuid.UUID, now time.Time) (*verification.EmailProgress, error) {
	if len(d.progress) == 0 {
		return d.smsVerFakeDB.VerificationEmailProgressGet(ctx, id, now)
	}
	res := d.progress[0]
	if len(d.progress) > 1 {
		d.progress = d.progress[1:]
	}
	return res, nil
}

func (d *emailFaultDB) VerificationEmailFailureGet(ctx context.Context, id uuid.UUID) (string, error) {
	if len(d.failures) == 0 {
		return d.smsVerFakeDB.VerificationEmailFailureGet(ctx, id)
	}
	res := d.failures[0]
	if len(d.failures) > 1 {
		d.failures = d.failures[1:]
	}
	return res, nil
}

func (d *emailFaultDB) VerificationEmailFail(ctx context.Context, id uuid.UUID, reason string, dropState bool) (bool, error) {
	if d.fail != nil {
		return d.fail()
	}
	return d.smsVerFakeDB.VerificationEmailFail(ctx, id, reason, dropState)
}

func Test_emailVerification_faults(t *testing.T) {
	none := &verification.EmailProgress{State: verification.StateNone}
	pending := func(issues int) *verification.EmailProgress {
		return &verification.EmailProgress{State: verification.StatePending, PendingEmail: testAddress, FromVisitor: true, ConversationIssues: issues}
	}
	verified := &verification.EmailProgress{State: verification.StateVerified, Email: testAddress}

	reserved := func(result verification.ReserveResult, detail string) func(d *emailFaultDB) {
		return func(d *emailFaultDB) {
			d.reserve = func() (*verification.Reserved, error) {
				return &verification.Reserved{Result: result, Detail: detail}, nil
			}
		}
	}
	refusedAt := func(detail string, now *verification.EmailProgress) func(d *emailFaultDB) {
		return func(d *emailFaultDB) {
			reserved(verification.ReserveRateLimited, detail)(d)
			d.progress = []*verification.EmailProgress{none, now}
		}
	}
	checked := func(result verification.VerifyResult, after ...*verification.EmailProgress) func(d *emailFaultDB) {
		return func(d *emailFaultDB) {
			d.progress = append([]*verification.EmailProgress{pending(1)}, after...)
			d.attempt = func() (*verification.EmailVerified, error) { return &verification.EmailVerified{Result: result}, nil }
		}
	}

	tests := []struct {
		name   string
		text   string
		set    func(d *emailFaultDB)
		prompt string // the key of the expected prompt, empty for none
		reason string // verify.issue_reason
	}{
		{"the reserve fails", testAddress, func(d *emailFaultDB) {
			d.reserve = func() (*verification.Reserved, error) { return nil, fmt.Errorf("down") }
		}, verification.PromptKeyFailed, "internal"},
		{"failed in parallel", testAddress, reserved(verification.ReserveFailed, "daily_cap"), verification.PromptKeyFailed, "daily_cap"},
		{"verified in parallel", testAddress, func(d *emailFaultDB) {
			reserved(verification.ReserveAlreadyVerified, "")(d)
			d.progress = []*verification.EmailProgress{none, verified}
		}, "", ""},
		{"widget cap", testAddress, reserved(verification.ReserveDailyCap, "first"), verification.PromptKeyFailed, "daily_cap"},
		{"unknown reserve", testAddress, reserved("x", ""), verification.PromptKeyFailed, "internal"},
		{"cooldown without a code", testAddress, refusedAt("cooldown", none), verification.PromptKeyRetry, ""},
		{"cooldown with no send left", testAddress, refusedAt("cooldown", &verification.EmailProgress{State: verification.StateNone, ConversationIssues: 2}), verification.PromptKeyFailed, "retries_exhausted"},
		{"conversation limit", testAddress, refusedAt("conversation", none), verification.PromptKeyFailed, "retries_exhausted"},
		{"address limit", testAddress, refusedAt("number24h", none), verification.PromptKeyFailed, "rate_limited"},
		{"the cancel fails", testAddress, func(d *emailFaultDB) { d.cancelErr = fmt.Errorf("down") }, verification.PromptKeyFailed, "send_rejected"},
		{"the failure can not be recorded", testAddress, func(d *emailFaultDB) {
			reserved("x", "")(d)
			d.reserve = func() (*verification.Reserved, error) {
				return &verification.Reserved{Result: verification.ReserveDailyCap}, nil
			}
			d.fail = func() (bool, error) { return false, fmt.Errorf("down") }
		}, verification.PromptKeyFailed, "daily_cap"},
		{"verified while failing", testAddress, func(d *emailFaultDB) {
			reserved(verification.ReserveDailyCap, "")(d)
			d.progress = []*verification.EmailProgress{none, none, verified}
			d.fail = func() (bool, error) { return false, nil }
		}, "", ""},
		{"the check fails", smsVerCode, func(d *emailFaultDB) {
			d.progress = []*verification.EmailProgress{pending(1)}
			d.attempt = func() (*verification.EmailVerified, error) { return nil, fmt.Errorf("down") }
		}, verification.PromptKeyFailed, "internal"},
		{"unknown check result", smsVerCode, checked("x"), verification.PromptKeyFailed, "internal"},
		{"expired at the check with no send left", smsVerCode, checked(verification.ResultExpired, &verification.EmailProgress{State: verification.StateNone, ConversationIssues: 2}), verification.PromptKeyFailed, "code_expired"},
		{"state used by another message, verified", smsVerCode, checked(verification.ResultNone, verified), "", ""},
		{"state used by another message, new code", smsVerCode, checked(verification.ResultNone, pending(2)), verification.PromptKeyWrongCode, ""},
		{"state used by another message, gone", smsVerCode, checked(verification.ResultNone, none), verification.PromptKeyRetry, ""},
		{"state used by another message, no send left", smsVerCode, checked(verification.ResultNone, &verification.EmailProgress{State: verification.StateNone, ConversationIssues: 2}), verification.PromptKeyFailed, "retries_exhausted"},
		{"state used by another message, failed", smsVerCode, func(d *emailFaultDB) {
			checked(verification.ResultNone, none)(d)
			d.failures = []string{"", "retries_exhausted"}
		}, verification.PromptKeyFailed, "retries_exhausted"},
		{"the state can not be read", testAddress, func(d *emailFaultDB) { d.failProgress.Store(true) }, verification.PromptKeyCodeSent, ""},
		{"the failure can not be read", testAddress, func(d *emailFaultDB) { d.failFailureGet.Store(true) }, verification.PromptKeyCodeSent, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmailVerEnv(t)
			db := &emailFaultDB{smsVerFakeDB: e.db}
			e.h.db = db
			tt.set(db)
			if strings.HasPrefix(tt.name, "the cancel") {
				e.emailErr = cerrors.FailedPrecondition(commonoutline.ServiceNameEmailManager, "X", "x")
			}

			o := emailVerOptions{email: map[string]any{"email": verificationTemplateCollectEmail}}
			if tt.text == testAddress {
				o.email["email"] = testAddress
			}
			res := e.run(tt.text, tt.text, e.layout(o), 2)
			if res.err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", res.err)
			}
			if tt.prompt == "" {
				e.expectPrompts()
			} else {
				e.expectPrompts(ep(tt.prompt))
			}
			e.expectVars(res, map[string]string{verification.VariableIssueReason: tt.reason})
		})
	}
}

// A verified visitor passes; the run is stopped when an address can not be removed from the text.
func Test_emailVerification_alreadyVerified(t *testing.T) {
	e := newEmailVerEnv(t)
	e.say(testAddress, emailVerOptions{}, smsVerClosed)
	e.say(smsVerCode, emailVerOptions{}, smsVerAdvanced)

	res := e.run("write to "+testAddress, "x", e.layout(emailVerOptions{}), 2)
	if res.outcome != smsVerAdvanced {
		t.Errorf("Wrong match. got: %s, %v", res.outcome, res.err)
	}
	e.expectVars(res, map[string]string{verificationVariableText: ""})

	e.db.failVariableUpdate.Store(true)
	res = e.run("write to "+testAddress, "x", e.layout(emailVerOptions{}), 2)
	if res.err == nil {
		t.Errorf("Wrong match. expect: error")
	}
}

func Test_emailActions_options(t *testing.T) {
	e := newEmailVerEnv(t)

	// a prompt of the option replaces the default one.
	o := emailVerOptions{email: map[string]any{"email": testAddress, "prompts": map[string]any{"code_sent": "sent to you"}}}
	e.run("hello", "hello", e.layout(o), 2)
	e.expectPrompts("sent to you")

	for _, option := range []map[string]any{
		{"prompts": map[string]any{"x": "y"}},
		{"prompts": map[string]any{"ask_email": "your address?"}},
	} {
		e.resetAll()
		actions := e.layout(emailVerOptions{})
		actions[1].Option = option
		res := e.run("hello", "hello", actions, 1)
		if res.err != nil || res.outcome != smsVerClosed {
			t.Errorf("Wrong match. got: %s, %v", res.outcome, res.err)
		}
	}
	e.expectPrompts("your address?")
}

func Test_verificationCheck_emailStoreError(t *testing.T) {
	e := newEmailVerEnv(t)
	e.db.failProgress.Store(true)

	res := e.say("hello", emailVerOptions{}, smsVerClosed)
	expectPath(t, res.path, action.TypeVerificationCheck, action.TypeEmailCollect)
}

func Test_executeAction_emailActions(t *testing.T) {
	for _, index := range []int{1, 2} {
		e := newEmailVerEnv(t)
		actions := e.layout(emailVerOptions{})
		af := e.eaf("hello", "hello", actions)
		af.CurrentAction = actions[index]
		af.CurrentAction.Option = map[string]any{}

		res, err := e.h.executeAction(context.Background(), af)
		if err != nil || res == nil || res.ID != action.IDNext {
			t.Errorf("Wrong match. index: %d, got: %v, %v", index, res, err)
		}
	}
}
