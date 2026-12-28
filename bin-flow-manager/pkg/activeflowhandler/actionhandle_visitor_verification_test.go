package activeflowhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	cvconversation "monorepo/bin-conversation-manager/models/conversation"
	cvmessage "monorepo/bin-conversation-manager/models/message"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/cachehandler"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// The tests of visitor_verification use the worlds of the SMS and the email tests (real store, real variable and stack
// handlers). The layout is one visitor_verification node, the main flow M, a stop and the failure flow F.

// visActions is the layout with the given option of visitor_verification. failure_target_id is F unless the option
// says another value; the value nil leaves it out.
func visActions(option map[string]any) []action.Action {
	opt := map[string]any{"failure_target_id": smsVerTargetID.String()}
	for k, v := range option {
		opt[k] = v
		if v == nil {
			delete(opt, k)
		}
	}

	return []action.Action{
		{ID: smsVerActionID, Type: action.TypeVisitorVerification, NextID: smsVerNextID, Option: opt},
		{ID: smsVerNextID, Type: action.TypeSleep},
		{ID: smsVerStopID, Type: action.TypeStop},
		{ID: smsVerTargetID, Type: action.TypeHangup},
	}
}

func visSMS(more map[string]any) map[string]any {
	res := map[string]any{"method": "sms"}
	for k, v := range more {
		res[k] = v
	}
	return res
}

func visEmail(more map[string]any) map[string]any {
	res := map[string]any{"method": "email"}
	for k, v := range more {
		res[k] = v
	}
	return res
}

const visVerifiedText = "Thank you. You are verified. How can we help you?"

// vis handles one visitor message and checks where the flow ends.
func (e *smsVerEnv) vis(text string, option map[string]any, expect smsVerOutcome) *smsVerResult {
	e.t.Helper()

	res := e.msgFrom(text, visActions(option), 0)
	if res.err != nil || res.outcome != expect {
		e.t.Fatalf("Wrong match. text: %q, expect: %s, got: %s, err: %v", text, expect, res.outcome, res.err)
	}
	return res
}

func (e *emailVerEnv) vis(text string, option map[string]any, expect smsVerOutcome) *smsVerResult {
	e.t.Helper()

	res := e.run(text, text, visActions(option), 0)
	if res.err != nil || res.outcome != expect {
		e.t.Fatalf("Wrong match. text: %q, expect: %s, got: %s, err: %v", text, expect, res.outcome, res.err)
	}
	return res
}

// expectText checks the variable of the text of the visitor after the message.
func (e *smsVerEnv) expectText(res *smsVerResult, want string) {
	e.t.Helper()

	if got := e.variable(res, verificationVariableText); got != want {
		e.t.Errorf("Wrong match. variable of the text. expect: %q, got: %q", want, got)
	}
}

func Test_visitorVerification_smsFullPath(t *testing.T) {
	e := newSMSVerEnv(t)
	o := visSMS(nil)

	// a question stays in the variable and the visitor is asked for the number
	res := e.vis("hello", o, smsVerClosed)
	e.expectPrompts(dp(verification.PromptKeyAskPhone))
	e.expectText(res, "hello")

	e.reset()
	res = e.vis("01012345678", o, smsVerClosed)
	e.expectPrompts(dp(verification.PromptKeyInvalid))
	e.expectText(res, "")

	e.reset()
	res = e.vis(smsVerPhone(1), o, smsVerClosed)
	e.expectPrompts(dp(verification.PromptKeyCodeSent))
	e.expectText(res, "")
	if len(e.sentSMS()) != 1 || e.smsDest[0] != smsVerPhone(1) {
		t.Fatalf("Wrong match. sms: %v, %v", e.sentSMS(), e.smsDest)
	}

	e.reset()
	res = e.vis(smsVerWrongCode, o, smsVerClosed)
	e.expectPrompts(dp(verification.PromptKeyWrongCode))
	e.expectText(res, "")
	e.vis(smsVerWrongCode, o, smsVerClosed)

	// the third wrong input drops the code; one send is left by default
	e.reset()
	e.vis(smsVerWrongCode, o, smsVerClosed)
	e.expectPrompts(dp(verification.PromptKeyRetry))

	e.advance(verification.Cooldown + time.Second)
	e.reset()
	e.vis(smsVerPhone(1), o, smsVerClosed)
	e.expectPrompts(dp(verification.PromptKeyCodeSent))

	// the message that verifies does not reach the main flow
	e.reset()
	res = e.vis(smsVerCode, o, smsVerClosed)
	e.expectPrompts(visVerifiedText)
	e.expectText(res, "")
	if got := e.variable(res, verification.VariablePhoneNumber); got != smsVerPhone(1) {
		t.Errorf("Wrong match. verify.phone_number: %q", got)
	}

	// every later message reaches the main flow with its text, also a number, a code and an address
	for _, text := range []string{"I have a question", smsVerPhone(2), "4321", "a@example.com"} {
		e.reset()
		res = e.vis(text, o, smsVerAdvanced)
		e.expectPrompts()
		e.expectText(res, text)
	}
}

func Test_visitorVerification_smsFailures(t *testing.T) {
	t.Run("attempts and sends used up", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := visSMS(map[string]any{"max_retries": float64(0), "max_attempts": float64(1)})

		e.vis(smsVerPhone(1), o, smsVerClosed)
		res := e.vis(smsVerWrongCode, o, smsVerMoved)
		e.expectText(res, "")
		if got := e.variable(res, verification.VariableIssueReason); got != "retries_exhausted" {
			t.Errorf("Wrong match. reason: %q", got)
		}

		// the failure is kept
		e.vis("hello", o, smsVerMoved)
		e.vis(smsVerPhone(1), o, smsVerMoved)
	})

	t.Run("without a failure target the failed text is sent", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := visSMS(map[string]any{"max_retries": float64(0), "max_attempts": float64(1), "failure_target_id": nil})

		e.vis(smsVerPhone(1), o, smsVerClosed)
		e.reset()
		e.vis(smsVerWrongCode, o, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyFailed))
	})

	t.Run("expired", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.vis(smsVerPhone(1), visSMS(nil), smsVerClosed)
		e.advance(601 * time.Second)
		res := e.vis(smsVerCode, visSMS(nil), smsVerMoved)
		if got := e.variable(res, verification.VariableIssueReason); got != "code_expired" {
			t.Errorf("Wrong match. reason: %q", got)
		}
	})
}

// an omitted or 0 code_timeout is 600 seconds and an omitted max_retries is 1; 0 max_retries is no send again.
func Test_visitorVerification_smsDefaults(t *testing.T) {
	for name, more := range map[string]map[string]any{"omitted": nil, "zero timeout": {"code_timeout": float64(0)}} {
		t.Run(name, func(t *testing.T) {
			e := newSMSVerEnv(t)
			o := visSMS(more)

			e.vis(smsVerPhone(1), o, smsVerClosed)
			if got, want := e.progress().ExpireAt.Unix(), time.Unix(0, e.now.Load()).Add(600*time.Second).Unix(); got != want {
				t.Errorf("Wrong match. expire: %d, expect: %d", got, want)
			}

			// the code is still good after 599 seconds
			e.advance(599 * time.Second)
			e.vis(smsVerCode, o, smsVerClosed)
			if e.progress().State != verification.StateVerified {
				t.Errorf("Wrong match. state: %s", e.progress().State)
			}
		})
	}

	t.Run("one send again by default", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := visSMS(map[string]any{"max_attempts": float64(1)})

		e.vis(smsVerPhone(1), o, smsVerClosed)
		e.vis(smsVerWrongCode, o, smsVerClosed)
		e.advance(verification.Cooldown + time.Second)
		e.vis(smsVerPhone(1), o, smsVerClosed)
		e.vis(smsVerWrongCode, o, smsVerMoved)
		if len(e.sentSMS()) != 2 {
			t.Errorf("Wrong match. sends: %d", len(e.sentSMS()))
		}
	})
}

func Test_visitorVerification_emailFullPath(t *testing.T) {
	e := newEmailVerEnv(t)
	o := visEmail(nil)

	res := e.vis("hello", o, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyAskEmail))
	e.expectText(res, "hello")

	e.resetAll()
	res = e.vis("visitor@example", o, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyInvalidEmail))
	e.expectText(res, "")

	e.resetAll()
	res = e.vis(testAddress, o, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyCodeSent))
	e.expectText(res, "")
	if got := e.sent(); len(got) != 1 || got[0].to != testAddress {
		t.Fatalf("Wrong match. emails: %v", got)
	}
	if pg := e.emailProgress(); !pg.FromVisitor || pg.ExpireAt.Unix() != time.Unix(0, e.now.Load()).Add(600*time.Second).Unix() {
		t.Errorf("Wrong match. progress: %+v", pg)
	}

	e.resetAll()
	e.vis("where is it", o, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyWaiting))

	e.resetAll()
	res = e.vis(smsVerWrongCode, o, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyWrongCode))
	e.expectText(res, "")

	// the address again after the cooldown is a new code
	e.advance(verification.Cooldown + time.Second)
	e.resetAll()
	e.vis(testAddress, o, smsVerClosed)
	if len(e.sent()) != 1 {
		t.Fatalf("Wrong match. emails: %d", len(e.sent()))
	}

	// no send left: the address again gets no_resend and the code stays
	e.advance(verification.Cooldown + time.Second)
	e.resetAll()
	e.vis(testAddress, o, smsVerClosed)
	e.expectPrompts(ep(verification.PromptKeyNoResend))

	e.resetAll()
	res = e.vis(smsVerCode, o, smsVerClosed)
	e.expectPrompts(visVerifiedText)
	e.expectText(res, "")
	if got := e.variable(res, verification.VariableEmail); got != testAddress {
		t.Errorf("Wrong match. verify.email: %q", got)
	}

	for _, text := range []string{"I have a question", testAddress, "4321", smsVerPhone(1)} {
		e.resetAll()
		res = e.vis(text, o, smsVerAdvanced)
		e.expectPrompts()
		e.expectText(res, text)
	}
}

func Test_visitorVerification_emailExpiryAndFailure(t *testing.T) {
	t.Run("an expired code is not a failure while a send is left", func(t *testing.T) {
		e := newEmailVerEnv(t)
		o := visEmail(nil)

		e.vis(testAddress, o, smsVerClosed)
		e.advance(601 * time.Second)
		e.resetAll()
		e.vis(smsVerCode, o, smsVerClosed)
		e.expectPrompts(ep(verification.PromptKeyRetry))
		e.vis(testAddress, o, smsVerClosed)
		e.advance(601 * time.Second)
		res := e.vis(smsVerCode, o, smsVerMoved)
		if got := e.variable(res, verification.VariableIssueReason); got != "code_expired" {
			t.Errorf("Wrong match. reason: %q", got)
		}
	})

	t.Run("attempts used up", func(t *testing.T) {
		e := newEmailVerEnv(t)
		o := visEmail(map[string]any{"max_retries": float64(0), "max_attempts": float64(1)})

		e.vis(testAddress, o, smsVerClosed)
		e.vis(smsVerWrongCode, o, smsVerMoved)
		e.vis(testAddress, o, smsVerMoved)
		if e.emailFailure() != "retries_exhausted" {
			t.Errorf("Wrong match. failure: %q", e.emailFailure())
		}
	})

	t.Run("the message can not be read", func(t *testing.T) {
		e := newEmailVerEnv(t)
		e.listErr = fmt.Errorf("down")

		res := e.vis(testAddress, visEmail(nil), smsVerClosed)
		e.expectPrompts()
		e.expectText(res, "")
		if len(e.sent()) != 0 {
			t.Errorf("Wrong match. emails: %d", len(e.sent()))
		}
	})
}

// a flow that decided the address has a waiting code; visitor_verification sends to what the visitor types.
func Test_visitorVerification_emailDestinationIsTheTypedAddress(t *testing.T) {
	e := newEmailVerEnv(t)

	fixed := []action.Action{
		{ID: smsVerActionID, Type: action.TypeEmailVerification, NextID: smsVerNextID, Option: map[string]any{"email": "fixed@example.com"}},
		{ID: smsVerNextID, Type: action.TypeSleep},
	}
	if res := e.run("hello", "hello", fixed, 0); res.err != nil || res.outcome != smsVerClosed {
		t.Fatalf("Wrong match. %s, %v", res.outcome, res.err)
	}
	e.advance(verification.Cooldown + time.Second)

	e.resetAll()
	e.vis(testAddress, visEmail(nil), smsVerClosed)
	if got := e.sent(); len(got) != 1 || got[0].to != testAddress {
		t.Errorf("Wrong match. emails: %v", got)
	}
	if pg := e.emailProgress(); !pg.FromVisitor || pg.PendingEmail != testAddress {
		t.Errorf("Wrong match. progress: %+v", pg)
	}
}

// a verification of one method is not one of the other.
func Test_visitorVerification_otherMethodDoesNotPass(t *testing.T) {
	t.Run("sms is not email", func(t *testing.T) {
		e := newEmailVerEnv(t)
		e.vis(smsVerPhone(1), visSMS(nil), smsVerClosed)
		e.vis(smsVerCode, visSMS(nil), smsVerClosed)
		e.vis("hi", visSMS(nil), smsVerAdvanced)

		e.resetAll()
		e.vis("hi", visEmail(nil), smsVerClosed)
		e.expectPrompts(ep(verification.PromptKeyAskEmail))
	})

	t.Run("email is not sms", func(t *testing.T) {
		e := newEmailVerEnv(t)
		e.vis(testAddress, visEmail(nil), smsVerClosed)
		e.vis(smsVerCode, visEmail(nil), smsVerClosed)
		e.vis("hi", visEmail(nil), smsVerAdvanced)

		e.resetAll()
		e.vis("hi", visSMS(nil), smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyAskPhone))
	})
}

func Test_visitorVerification_prompts(t *testing.T) {
	long := strings.Repeat("x", 400)

	for _, name := range []string{"sms", "email"} {
		contact := smsVerPhone(1)
		if name == "email" {
			contact = testAddress
		}

		t.Run(name+" own texts", func(t *testing.T) {
			e := newEmailVerEnv(t)
			o := map[string]any{"method": name, "prompts": map[string]any{
				"ask_contact": "ask", "invalid_contact": "bad", "code_sent": "sent", "wrong_code": "wrong",
				"waiting": "wait", "no_resend": "no", "retry": "again", "verified": "done", "failed": "over",
			}}

			e.vis("hello", o, smsVerClosed)
			invalid := "01012345678"
			if name == "email" {
				invalid = "a@b"
			}
			e.vis(invalid, o, smsVerClosed)
			e.vis(contact, o, smsVerClosed)
			e.vis(smsVerWrongCode, o, smsVerClosed)
			e.vis(smsVerCode, o, smsVerClosed)
			e.expectPrompts("ask", "bad", "sent", "wrong", "done")
		})

		t.Run(name+" own waiting, no_resend, retry and failed texts", func(t *testing.T) {
			e := newEmailVerEnv(t)
			o := map[string]any{"method": name, "failure_target_id": nil, "max_attempts": float64(1), "prompts": map[string]any{
				"code_sent": "", "waiting": "wait", "no_resend": "no", "retry": "again", "failed": "over",
			}}

			e.vis(contact, o, smsVerClosed)
			want := []string{"again", "over"}
			if name == "email" {
				e.vis("where is it", o, smsVerClosed)
				want = []string{"wait", "again", "no", "over"}
			}
			e.vis(smsVerWrongCode, o, smsVerClosed)
			e.advance(verification.Cooldown + time.Second)
			e.vis(contact, o, smsVerClosed)
			if name == "email" {
				e.advance(verification.Cooldown + time.Second)
				e.vis(contact, o, smsVerClosed)
			}
			e.vis(smsVerWrongCode, o, smsVerClosed)
			e.expectPrompts(want...)
		})

		t.Run(name+" too long verified text is the default", func(t *testing.T) {
			e := newEmailVerEnv(t)
			e.other = long
			o := map[string]any{"method": name, "prompts": map[string]any{"verified": "${other_variable}"}}

			e.vis(contact, o, smsVerClosed)
			e.resetAll()
			e.vis(smsVerCode, o, smsVerClosed)
			e.expectPrompts(visVerifiedText)
		})

		t.Run(name+" verified text that can not be substituted is the default", func(t *testing.T) {
			e := newEmailVerEnv(t)
			o := map[string]any{"method": name, "prompts": map[string]any{"verified": "${other_variable}"}}
			e.vis(contact, o, smsVerClosed)
			e.resetAll()

			db := &visHookDB{smsVerFakeDB: e.db}
			db.afterAttempt = func() { e.db.failVariableGet.Store(true) }
			e.h.db = db

			// the variables can not be read after the check, so only the prompt is looked at
			e.msgFrom(smsVerCode, visActions(o), 0)
			e.db.failVariableGet.Store(false)
			e.expectPrompts(visVerifiedText)
		})

		t.Run(name+" empty verified text sends nothing", func(t *testing.T) {
			e := newEmailVerEnv(t)
			o := map[string]any{"method": name, "prompts": map[string]any{"verified": ""}}
			e.vis(contact, o, smsVerClosed)
			e.resetAll()
			e.vis(smsVerCode, o, smsVerClosed)
			e.expectPrompts()
		})
	}
}

// visHookDB lets a test act as a message that runs at the same time: before the store call it changes the store, or it
// gives the answer itself.
type visHookDB struct {
	*smsVerFakeDB

	beforeReserve func()
	reserve       *verification.Reserved
	attempt       verification.VerifyResult
	attempted     func()
	afterAttempt  func()
	beforeFail    func()
}

func (d *visHookDB) VerificationReserve(ctx context.Context, p *verification.ReserveParams) (*verification.Reserved, error) {
	if d.beforeReserve != nil {
		d.beforeReserve()
	}
	if d.reserve != nil {
		return d.reserve, nil
	}
	return d.smsVerFakeDB.VerificationReserve(ctx, p)
}

func (d *visHookDB) VerificationAttempt(ctx context.Context, id uuid.UUID, code string, limit int, now time.Time) (*verification.Verified, error) {
	if d.attempted != nil {
		d.attempted()
	}
	if d.attempt != "" {
		return &verification.Verified{Result: d.attempt}, nil
	}
	res, err := d.smsVerFakeDB.VerificationAttempt(ctx, id, code, limit, now)
	if d.afterAttempt != nil {
		d.afterAttempt()
	}
	return res, err
}

func (d *visHookDB) VerificationEmailAttempt(ctx context.Context, id uuid.UUID, code string, limit int, now time.Time) (*verification.EmailVerified, error) {
	if d.attempted != nil {
		d.attempted()
	}
	if d.attempt != "" {
		return &verification.EmailVerified{Result: d.attempt}, nil
	}
	res, err := d.smsVerFakeDB.VerificationEmailAttempt(ctx, id, code, limit, now)
	if d.afterAttempt != nil {
		d.afterAttempt()
	}
	return res, err
}

func (d *visHookDB) VerificationFail(ctx context.Context, id uuid.UUID, reason string, dropState bool) (bool, error) {
	if d.beforeFail != nil {
		d.beforeFail()
		return false, nil
	}
	return d.smsVerFakeDB.VerificationFail(ctx, id, reason, dropState)
}

func (d *visHookDB) VerificationEmailFail(ctx context.Context, id uuid.UUID, reason string, dropState bool) (bool, error) {
	if d.beforeFail != nil {
		d.beforeFail()
		return false, nil
	}
	return d.smsVerFakeDB.VerificationEmailFail(ctx, id, reason, dropState)
}

// A run that finds out in the middle that another message verified the conversation ends with no text, whatever the
// text of its message is.
func Test_visitorVerification_verifiedByAnotherMessage(t *testing.T) {
	for _, method := range []string{"sms", "email"} {
		t.Run(method, func(t *testing.T) {
			contact := smsVerPhone(1)
			o := visSMS(nil)
			if method == "email" {
				contact, o = testAddress, visEmail(nil)
			}

			// verify marks the conversation verified in the store, as another message does.
			verify := func(e *emailVerEnv) {
				e.db.cache = &visVerifiedCache{CacheHandler: e.db.cache}
			}

			cases := map[string]struct {
				pending bool
				text    string
				set     func(e *emailVerEnv, db *visHookDB)
			}{
				"at the reserve": {false, contact, func(e *emailVerEnv, db *visHookDB) {
					db.beforeReserve = func() { verify(e) }
					db.reserve = &verification.Reserved{Result: verification.ReserveAlreadyVerified}
				}},
				"at a refused reserve": {false, contact, func(e *emailVerEnv, db *visHookDB) {
					db.beforeReserve = func() { verify(e) }
					db.reserve = &verification.Reserved{Result: verification.ReserveRateLimited, Detail: "cooldown"}
				}},
				"at the check": {true, smsVerWrongCode, func(e *emailVerEnv, db *visHookDB) {
					db.attempted = func() { verify(e) }
					db.attempt = verification.ResultAlreadyVerified
				}},
				"the state is gone at the check": {true, smsVerWrongCode, func(e *emailVerEnv, db *visHookDB) {
					db.attempted = func() { verify(e) }
					db.attempt = verification.ResultNone
				}},
				"at the record of the failure": {true, smsVerWrongCode, func(e *emailVerEnv, db *visHookDB) {
					db.attempt = verification.ResultLockedFinal
					db.beforeFail = func() { verify(e) }
				}},
			}
			if method == "email" {
				cases["expired at the check"] = struct {
					pending bool
					text    string
					set     func(e *emailVerEnv, db *visHookDB)
				}{true, smsVerWrongCode, func(e *emailVerEnv, db *visHookDB) {
					db.attempted = func() { verify(e) }
					db.attempt = verification.ResultExpired
				}}
			}

			for name, tc := range cases {
				t.Run(name, func(t *testing.T) {
					e := newEmailVerEnv(t)
					if tc.pending {
						e.vis(contact, o, smsVerClosed)
					}
					e.resetAll()

					db := &visHookDB{smsVerFakeDB: e.db}
					tc.set(e, db)
					e.h.db = db

					res := e.run(tc.text, tc.text, visActions(o), 0)
					if res.err != nil || res.outcome != smsVerClosed {
						t.Fatalf("Wrong match. expect: closed, got: %s, %v", res.outcome, res.err)
					}
					e.expectPrompts()
					if len(e.sentSMS()) != 0 || len(e.sent()) != 0 {
						t.Errorf("Wrong match. something was sent")
					}
				})
			}
		})
	}
}

// visVerifiedCache is a store in which the conversation is verified by both methods.
type visVerifiedCache struct {
	cachehandler.CacheHandler
}

func (c *visVerifiedCache) VerificationProgressGet(context.Context, uuid.UUID, time.Time) (*verification.Progress, error) {
	return &verification.Progress{State: verification.StateVerified, PhoneNumber: smsVerPhone(1)}, nil
}

func (c *visVerifiedCache) VerificationEmailProgressGet(context.Context, uuid.UUID, time.Time) (*verification.EmailProgress, error) {
	return &verification.EmailProgress{State: verification.StateVerified, Email: testAddress}, nil
}

// An error path never lets a visitor who is not verified go on.
func Test_visitorVerification_errorsNeverPass(t *testing.T) {
	for _, method := range []string{"sms", "email"} {
		contact := smsVerPhone(1)
		o := visSMS(nil)
		if method == "email" {
			contact, o = testAddress, visEmail(nil)
		}

		cases := map[string]struct {
			pending bool
			text    string
			set     func(e *emailVerEnv)
		}{
			"progress":            {false, contact, func(e *emailVerEnv) { e.db.failProgress.Store(true) }},
			"progress of a code":  {true, smsVerCode, func(e *emailVerEnv) { e.db.failProgress.Store(true) }},
			"failure get":         {false, "hello", func(e *emailVerEnv) { e.db.failFailureGet.Store(true) }},
			"attempt":             {true, smsVerCode, func(e *emailVerEnv) { e.db.failAttempt.Store(true) }},
			"reserve":             {false, contact, func(e *emailVerEnv) { e.h.db = &visErrDB{e.db} }},
			"conversation":        {false, contact, func(e *emailVerEnv) { e.convErr = fmt.Errorf("down") }},
			"not a webchat":       {false, contact, func(e *emailVerEnv) { e.conv.Type = cvconversation.TypeMessage }},
			"send":                {false, contact, func(e *emailVerEnv) { e.smsErr, e.emailErr = fmt.Errorf("x"), fmt.Errorf("x") }},
			"failure can not set": {true, smsVerWrongCode, func(e *emailVerEnv) { e.db.failFail.Store(true); e.db.attemptExpired.Store(true) }},
		}

		for name, tc := range cases {
			for _, target := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s %s target %v", method, name, target), func(t *testing.T) {
					e := newEmailVerEnv(t)
					if tc.pending {
						e.vis(contact, o, smsVerClosed)
					}
					tc.set(e)

					opt := map[string]any{}
					for k, v := range o {
						opt[k] = v
					}
					if !target {
						opt["failure_target_id"] = nil
					}

					res := e.run(tc.text, tc.text, visActions(opt), 0)
					if res.outcome == smsVerAdvanced {
						t.Fatalf("Wrong match. a visitor who is not verified went on. err: %v", res.err)
					}
					if !target && res.outcome == smsVerMoved {
						t.Fatalf("Wrong match. there is no target")
					}
				})
			}
		}

		t.Run(method+" the text can not be read", func(t *testing.T) {
			for _, option := range []map[string]any{o, {"method": method, "code_length": float64(3)}} {
				e := newEmailVerEnv(t)
				af := e.eaf(contact, contact, visActions(option))
				af.CurrentAction = visActions(option)[0]
				e.db.failVariableGet.Store(true)

				if err := e.h.actionHandleVisitorVerification(context.Background(), af); err == nil {
					t.Errorf("Wrong match. expect: error")
				}
				e.expectPrompts()
				if len(e.sent()) != 0 || len(e.sentSMS()) != 0 || af.ForwardActionID != action.IDEmpty {
					t.Errorf("Wrong match. something happened")
				}
			}
		})

		t.Run(method+" the text can not be removed", func(t *testing.T) {
			for _, option := range []map[string]any{o, {"method": method, "code_length": float64(3)}} {
				e := newEmailVerEnv(t)
				e.db.failVariableUpdate.Store(true)

				res := e.run(contact, contact, visActions(option), 0)
				if res.err == nil || res.outcome == smsVerAdvanced {
					t.Errorf("Wrong match. expect: error, got: %s", res.outcome)
				}
				if len(e.sent()) != 0 || len(e.sentSMS()) != 0 {
					t.Errorf("Wrong match. something was sent")
				}
			}
		})
	}
}

// visErrDB fails the reserve of an issue.
type visErrDB struct{ *smsVerFakeDB }

func (d *visErrDB) VerificationReserve(context.Context, *verification.ReserveParams) (*verification.Reserved, error) {
	return nil, fmt.Errorf("down")
}

// a conversation that is not a webchat conversation of the customer gets no text and the store is not touched.
func Test_visitorVerification_notWebchat(t *testing.T) {
	for _, o := range []map[string]any{visSMS(nil), visEmail(nil)} {
		e := newEmailVerEnv(t)
		e.conv.Type = cvconversation.TypeMessage

		res := e.vis(smsVerPhone(1), o, smsVerMoved)
		e.expectPrompts()
		e.expectText(res, "")
		if got := e.variable(res, verification.VariableIssueReason); got != "not_supported" {
			t.Errorf("Wrong match. reason: %q", got)
		}
		if e.db.storeCalls.Load() != 0 {
			t.Errorf("Wrong match. the store was used %d times", e.db.storeCalls.Load())
		}
	}
}

func Test_visitorVerification_badOption(t *testing.T) {
	tests := []struct {
		name   string
		option map[string]any
		reason string
	}{
		{"no method", map[string]any{}, "internal"},
		{"unknown method", map[string]any{"method": "voice"}, "internal"},
		{"sms code length", visSMS(map[string]any{"code_length": float64(3)}), "invalid_code_length"},
		{"email code length", visEmail(map[string]any{"code_length": float64(9)}), "invalid_code_length"},
		{"sms unknown prompt", visSMS(map[string]any{"prompts": map[string]any{"ask_phone": "x"}}), "internal"},
		{"email subject", visEmail(map[string]any{"subject": float64(1)}), "internal"},
		{"sms retries", visSMS(map[string]any{"max_retries": float64(5)}), "internal"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmailVerEnv(t)

			res := e.vis(smsVerPhone(1), tt.option, smsVerClosed)
			e.expectPrompts()
			e.expectText(res, "")
			if got := e.variable(res, verification.VariableIssueReason); got != tt.reason {
				t.Errorf("Wrong match. reason: %q, expect: %q", got, tt.reason)
			}
			if len(e.sent()) != 0 || len(e.sentSMS()) != 0 {
				t.Errorf("Wrong match. something was sent")
			}
		})
	}
}

// a contact in the option is not used, and the option of the other method is not looked at.
func Test_visitorVerification_optionThatIsNotUsed(t *testing.T) {
	t.Run("sms", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := visSMS(map[string]any{"phone_number": smsVerPhone(9), "subject": float64(1), "email": float64(1)})

		e.vis("hello", o, smsVerClosed)
		e.vis(smsVerPhone(1), o, smsVerClosed)
		if len(e.smsDest) != 1 || e.smsDest[0] != smsVerPhone(1) {
			t.Errorf("Wrong match. destinations: %v", e.smsDest)
		}
	})

	t.Run("email", func(t *testing.T) {
		e := newEmailVerEnv(t)
		o := visEmail(map[string]any{"email": "other@example.com", "source": "junk", "phone_number": float64(1)})

		e.vis("hello", o, smsVerClosed)
		e.vis(testAddress, o, smsVerClosed)
		if got := e.sent(); len(got) != 1 || got[0].to != testAddress {
			t.Errorf("Wrong match. emails: %v", got)
		}
	})
}

// the message of the option keeps the code placeholder through the substitution.
func Test_visitorVerification_messageAndSubject(t *testing.T) {
	e := newEmailVerEnv(t)
	o := visEmail(map[string]any{"subject": "Shop ${verify.code}", "message": "Code: ${verify.code} ${other_variable}"})

	e.vis(testAddress, o, smsVerClosed)
	got := e.sent()
	if len(got) != 1 || got[0].subject != "Shop "+smsVerCode || got[0].content != "Code: "+smsVerCode+" other" {
		t.Errorf("Wrong match. emails: %+v", got)
	}

	s := newSMSVerEnv(t)
	s.vis(smsVerPhone(1), visSMS(map[string]any{"message": "Code ${verify.code}"}), smsVerClosed)
	if body := s.sentSMS(); len(body) != 1 || body[0] != "Code "+smsVerCode {
		t.Errorf("Wrong match. sms: %v", body)
	}
}

// Neither the debug logs nor the stored action (current and executed) have the code or the whole contact.
func Test_visitorVerification_noLeak(t *testing.T) {
	// a wrong code that no id of the test contains.
	const wrong = "654321"

	for _, method := range []string{"sms", "email"} {
		t.Run(method, func(t *testing.T) {
			e := newEmailVerEnv(t)
			buf := captureDebugLogs(t)
			logredact.Reset()

			contact, secrets := smsVerPhone(1), []string{smsVerPhone(1), smsVerCode, wrong}
			option := visSMS(map[string]any{"message": "Acme ${verify.code}", "failure_target_id": nil})
			if method == "email" {
				contact, secrets = testAddress, []string{testAddress, smsVerCode, wrong}
				option = visEmail(map[string]any{"message": "Acme ${verify.code}", "failure_target_id": nil})
			}

			db := &visStoreDB{smsVerFakeDB: e.db}
			e.h.db = db
			mc := gomock.NewController(t)
			notify := notifyhandler.NewMockNotifyHandler(mc)
			var webhooks []string
			notify.EXPECT().PublishWebhookEvent(gomock.Any(), smsTestCustomerID, activeflow.EventTypeActiveflowUpdated, gomock.Any()).DoAndReturn(
				func(_ context.Context, _ uuid.UUID, _ string, data any) {
					tmp, _ := json.Marshal(data)
					webhooks = append(webhooks, string(tmp))
				}).AnyTimes()
			e.h.notifyHandler = notify

			var stored []string
			for i, text := range []string{"hello", contact, wrong, smsVerCode} {
				stored = append(stored, visExecute(t, e, db, i, text, option))
			}
			stored = append(stored, webhooks...)

			logs := buf.String()
			if !strings.Contains(logs, "Substituted the action option") {
				t.Fatalf("Wrong match. the debug logs are not captured")
			}
			for _, secret := range secrets {
				if strings.Contains(logs, secret) {
					t.Errorf("Wrong match. the logs have: %q", secret)
				}
				for _, s := range stored {
					if strings.Contains(s, secret) {
						t.Errorf("Wrong match. a stored activeflow has: %q", secret)
					}
				}
			}
			if !strings.Contains(stored[0], `"visitor_verification"`) {
				t.Errorf("Wrong match. the executed actions are not captured: %s", stored[0])
			}
		})
	}
}

// visStoreDB keeps the activeflow of one message, so that the real executor steps can run.
type visStoreDB struct {
	*smsVerFakeDB
	stored *activeflow.Activeflow
}

func (d *visStoreDB) clone() *activeflow.Activeflow {
	raw, _ := json.Marshal(d.stored)
	res := &activeflow.Activeflow{}
	_ = json.Unmarshal(raw, res)
	return res
}

func (d *visStoreDB) ActiveflowGetWithLock(context.Context, uuid.UUID) (*activeflow.Activeflow, error) {
	return d.clone(), nil
}

func (d *visStoreDB) ActiveflowGet(context.Context, uuid.UUID) (*activeflow.Activeflow, error) {
	return d.clone(), nil
}

func (d *visStoreDB) ActiveflowReleaseLock(context.Context, uuid.UUID) error { return nil }

// visExecute runs one message with the steps of the executor: the action is loaded and stored, the handler runs, and the
// next step moves the action to the executed actions. It returns the stored activeflow.
func visExecute(t *testing.T, e *emailVerEnv, db *visStoreDB, n int, text string, option map[string]any) string {
	t.Helper()
	ctx := context.Background()

	id := uuid.FromStringOrNil(fmt.Sprintf("eeeeeeee-0000-11f0-8000-%012d", n))
	msgID := uuid.FromStringOrNil(fmt.Sprintf("ffffffff-0000-11f0-8000-%012d", n))
	message := cvmessage.Message{ConversationID: smsTestConversationID, Direction: cvmessage.DirectionIncoming, Text: text}
	message.ID = msgID
	e.emu.Lock()
	e.messages[msgID] = message
	e.emu.Unlock()
	e.db.mu.Lock()
	e.db.vars[id] = &variable.Variable{ID: id, Variables: map[string]string{
		verificationVariableText:      text,
		verificationVariableMessageID: msgID.String(),
	}}
	e.db.mu.Unlock()

	startID := uuid.FromStringOrNil("eeeeeeee-0000-11f0-8000-999999999999")
	actions := append([]action.Action{{ID: startID, Type: action.TypeSleep}}, visActions(option)...)
	db.stored = &activeflow.Activeflow{
		Identity:       commonidentity.Identity{ID: id, CustomerID: smsTestCustomerID},
		Status:         activeflow.StatusRunning,
		ReferenceType:  activeflow.ReferenceTypeConversation,
		ReferenceID:    smsTestConversationID,
		CurrentStackID: stack.IDMain,
		CurrentAction:  actions[0],
		StackMap:       map[uuid.UUID]*stack.Stack{stack.IDMain: {ID: stack.IDMain, Actions: actions}},
	}
	e.h.db = db

	af, err := e.h.updateNextAction(ctx, id, startID)
	if err != nil {
		t.Fatalf("Wrong match. %v", err)
	}
	if errRun := e.h.actionHandleVisitorVerification(ctx, af); errRun != nil {
		t.Fatalf("Wrong match. %v", errRun)
	}
	if _, errNext := e.h.updateNextAction(ctx, id, af.CurrentAction.ID); errNext != nil {
		t.Fatalf("Wrong match. %v", errNext)
	}

	res, _ := json.Marshal(db.stored)
	return string(res)
}

// ActiveflowUpdate applies the updates to the stored activeflow.
func (d *visStoreDB) ActiveflowUpdate(_ context.Context, _ uuid.UUID, fields map[activeflow.Field]any) error {
	for k, v := range fields {
		switch k {
		case activeflow.FieldCurrentAction:
			d.stored.CurrentAction = v.(action.Action)
		case activeflow.FieldCurrentStackID:
			d.stored.CurrentStackID = v.(uuid.UUID)
		case activeflow.FieldForwardStackID:
			d.stored.ForwardStackID = v.(uuid.UUID)
		case activeflow.FieldForwardActionID:
			d.stored.ForwardActionID = v.(uuid.UUID)
		case activeflow.FieldStackMap:
			d.stored.StackMap = v.(map[uuid.UUID]*stack.Stack)
		case activeflow.FieldExecutedActions:
			d.stored.ExecutedActions = v.([]action.Action)
		}
	}
	return nil
}

// The messages of a conversation run in parallel: one code is sent, and no run that verifies or finds the conversation
// verified in the middle reaches the main flow. Run it with -race.
func Test_visitorVerification_concurrent(t *testing.T) {
	const n = 30

	t.Run("sms one send", func(t *testing.T) {
		e := newSMSVerEnv(t)
		results := e.visAll(smsVerRepeat(smsVerPhone(1), n), visSMS(nil))
		if len(e.sentSMS()) != 1 || e.progress().ConversationIssues != 1 {
			t.Errorf("Wrong match. sends: %d, issues: %d", len(e.sentSMS()), e.progress().ConversationIssues)
		}
		for _, res := range results {
			if res.outcome == smsVerAdvanced {
				t.Errorf("Wrong match. not verified, went on")
			}
		}
	})

	t.Run("sms right codes at once", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.vis(smsVerPhone(1), visSMS(nil), smsVerClosed)
		e.reset()

		results := e.visAll(smsVerRepeat(smsVerCode, n), visSMS(nil))
		success := 0
		for _, res := range results {
			// a run that starts verified goes on; the one that verified and the ones that found it in the middle end.
			result := e.variable(res, verification.VariableResult)
			if result == "success" {
				success++
			}
			if result != "" && res.outcome == smsVerAdvanced {
				t.Errorf("Wrong match. a run that checked the code went on: %s", result)
			}
		}
		if success != 1 {
			t.Errorf("Wrong match. success: %d", success)
		}
		e.expectPrompts(visVerifiedText)
	})
}

func (e *smsVerEnv) visAll(texts []string, option map[string]any) []*smsVerResult {
	e.t.Helper()

	actions := visActions(option)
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

// the options that are not defaults reach the functions of the method.
func Test_visitorVerification_optionsArePassed(t *testing.T) {
	t.Run("sms", func(t *testing.T) {
		e := newSMSVerEnv(t)
		source := map[string]any{"type": "tel", "target": smsVerPhone(7)}
		e.vis(smsVerPhone(1), visSMS(map[string]any{"source": source, "code_length": float64(4), "code_timeout": float64(30)}), smsVerClosed)

		if len(e.smsFrom) != 1 || e.smsFrom[0] == nil || e.smsFrom[0].Target != smsVerPhone(7) {
			t.Errorf("Wrong match. source: %+v", e.smsFrom)
		}
		if body := e.sentSMS(); len(body) != 1 || len(body[0]) != 4 {
			t.Errorf("Wrong match. sms: %v", body)
		}
		if got, want := e.progress().ExpireAt.Unix(), time.Unix(0, e.now.Load()).Add(30*time.Second).Unix(); got != want {
			t.Errorf("Wrong match. expire: %d, expect: %d", got, want)
		}
	})

	t.Run("email", func(t *testing.T) {
		e := newEmailVerEnv(t)
		e.vis(testAddress, visEmail(map[string]any{"message": "${verify.code}", "code_length": float64(4), "code_timeout": float64(30)}), smsVerClosed)

		if got := e.sent(); len(got) != 1 || len(got[0].content) != 4 {
			t.Errorf("Wrong match. emails: %+v", got)
		}
		if got, want := e.emailProgress().ExpireAt.Unix(), time.Unix(0, e.now.Load()).Add(30*time.Second).Unix(); got != want {
			t.Errorf("Wrong match. expire: %d, expect: %d", got, want)
		}
	})
}

// a failure that is stored is the answer to every later message, with both methods.
func Test_visitorVerification_storedFailure(t *testing.T) {
	for method, contact := range map[string]string{"sms": smsVerPhone(1), "email": testAddress} {
		t.Run(method, func(t *testing.T) {
			e := newEmailVerEnv(t)
			o := map[string]any{"method": method, "max_retries": float64(0), "max_attempts": float64(1)}

			e.vis(contact, o, smsVerClosed)
			e.vis(smsVerWrongCode, o, smsVerMoved)
			e.resetAll()
			for _, text := range []string{"hello", contact, smsVerCode} {
				res := e.vis(text, o, smsVerMoved)
				if got := e.variable(res, verification.VariableIssueReason); got != "retries_exhausted" {
					t.Errorf("Wrong match. reason: %q", got)
				}
			}
			e.expectPrompts()
			if len(e.sent()) != 0 || len(e.sentSMS()) != 0 {
				t.Errorf("Wrong match. something was sent")
			}
		})
	}
}

// the step of the executor: a visitor who is not verified does not get the next action, and a text that can not be
// removed is an error, which stops the activeflow.
func Test_executeAction_visitorVerification(t *testing.T) {
	for method, contact := range map[string]string{"sms": smsVerPhone(1), "email": testAddress} {
		t.Run(method, func(t *testing.T) {
			e := newEmailVerEnv(t)
			actions := visActions(map[string]any{"method": method})

			af := e.eaf("hello", "hello", actions)
			af.CurrentAction = actions[0]
			res, err := e.h.executeAction(context.Background(), af)
			if err != nil || res == nil || af.ForwardActionID == action.IDEmpty || af.ForwardActionID == smsVerNextID {
				t.Errorf("Wrong match. the run goes on: %v, %v, %s", res, err, af.ForwardActionID)
			}
			e.expectPrompts(map[string]string{"sms": dp(verification.PromptKeyAskPhone), "email": ep(verification.PromptKeyAskEmail)}[method])

			af = e.eaf(contact, contact, actions)
			af.CurrentAction = actions[0]
			e.db.failVariableUpdate.Store(true)
			res, err = e.h.executeAction(context.Background(), af)
			if err == nil || res != nil {
				t.Errorf("Wrong match. expect: error, got: %v, %v", res, err)
			}
		})
	}
}

// the values of a run of a verified visitor are registered for the log redaction.
func Test_visitorVerification_verifiedRunRegistersTheValues(t *testing.T) {
	for method, contact := range map[string]string{"sms": smsVerPhone(1), "email": testAddress} {
		t.Run(method, func(t *testing.T) {
			e := newEmailVerEnv(t)
			o := map[string]any{"method": method}
			e.vis(contact, o, smsVerClosed)
			e.vis(smsVerCode, o, smsVerClosed)

			for _, value := range []string{smsVerWrongCode, smsVerPhone(3), "other@example.com"} {
				buf := captureDebugLogs(t)
				logredact.Reset()

				e.vis(value, o, smsVerAdvanced)
				buf.Reset()
				logrus.Infof("value %s end", value)
				if strings.Contains(buf.String(), value) {
					t.Errorf("Wrong match. not registered: %q, %s", value, buf.String())
				}
			}
		})
	}
}

// parallel messages of one email conversation send one email and none of them reaches the main flow.
func Test_visitorVerification_concurrentEmail(t *testing.T) {
	const n = 30

	e := newEmailVerEnv(t)
	actions := visActions(visEmail(nil))

	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make([]*smsVerResult, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i] = e.run(testAddress, testAddress, actions, 0)
		}()
	}
	close(start)
	wg.Wait()

	for _, res := range results {
		if res.err != nil || res.outcome == smsVerAdvanced {
			t.Errorf("Wrong match. outcome: %s, err: %v", res.outcome, res.err)
		}
	}
	if len(e.sent()) != 1 || e.emailProgress().ConversationIssues != 1 {
		t.Errorf("Wrong match. sends: %d, issues: %d", len(e.sent()), e.emailProgress().ConversationIssues)
	}
}
