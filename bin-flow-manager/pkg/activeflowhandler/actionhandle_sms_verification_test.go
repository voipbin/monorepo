package activeflowhandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	cvconversation "monorepo/bin-conversation-manager/models/conversation"
	cvmessage "monorepo/bin-conversation-manager/models/message"
	mmmessage "monorepo/bin-message-manager/models/message"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/cachehandler"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/stackmaphandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

// The tests of sms_verification run the real handler on a real store (miniredis), the real variable handler and the
// real stack handler. The databases of the variables and of the activeflow are in memory. The requests are mocks:
// nothing here sends a message.

const (
	smsVerCode      = "123456"
	smsVerWrongCode = "000000"
)

// smsVerLoopReader gives the bytes of smsVerCode to the code generator, to any number of goroutines.
type smsVerLoopReader struct {
	mu  sync.Mutex
	pos int
}

func (r *smsVerLoopReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	pattern := []byte{0x01, 0xE2, 0x40}
	for i := range p {
		p[i] = pattern[r.pos%len(pattern)]
		r.pos++
	}

	return len(p), nil
}

// smsVerFakeDB is the dbhandler of the tests: the verification calls go to the real store, the rest is in memory.
type smsVerFakeDB struct {
	dbhandler.DBHandler // the methods that are not defined here are not used by the tests

	cache cachehandler.CacheHandler

	mu         sync.Mutex
	vars       map[uuid.UUID]*variable.Variable
	updates    []string // json of the fields of the activeflow updates
	storeCalls atomic.Int64

	failVariableUpdate   atomic.Bool
	failActiveflowUpdate atomic.Bool

	// progressOnce is returned by the next ProgressGet instead of the store (a snapshot that is out of date).
	progressOnce *verification.Progress
}

func (d *smsVerFakeDB) VerificationReserve(ctx context.Context, p *verification.ReserveParams) (*verification.Reserved, error) {
	d.storeCalls.Add(1)
	return d.cache.VerificationReserve(ctx, p)
}

func (d *smsVerFakeDB) VerificationCancel(ctx context.Context, p *verification.ReserveParams, refund bool) (bool, error) {
	d.storeCalls.Add(1)
	return d.cache.VerificationCancel(ctx, p, refund)
}

func (d *smsVerFakeDB) VerificationVerify(ctx context.Context, id uuid.UUID, code string, formatOK bool, now time.Time) (*verification.Verified, error) {
	d.storeCalls.Add(1)
	return d.cache.VerificationVerify(ctx, id, code, formatOK, now)
}

func (d *smsVerFakeDB) VerificationStatusGet(ctx context.Context, id uuid.UUID, now time.Time) (*verification.Status, error) {
	d.storeCalls.Add(1)
	return d.cache.VerificationStatusGet(ctx, id, now)
}

func (d *smsVerFakeDB) VerificationProgressGet(ctx context.Context, id uuid.UUID, now time.Time) (*verification.Progress, error) {
	d.storeCalls.Add(1)

	d.mu.Lock()
	once := d.progressOnce
	d.progressOnce = nil
	d.mu.Unlock()
	if once != nil {
		return once, nil
	}

	return d.cache.VerificationProgressGet(ctx, id, now)
}

func (d *smsVerFakeDB) VariableGet(ctx context.Context, id uuid.UUID) (*variable.Variable, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	v, ok := d.vars[id]
	if !ok {
		return nil, fmt.Errorf("no variable")
	}

	res := &variable.Variable{ID: v.ID, Variables: map[string]string{}}
	for k, val := range v.Variables {
		res.Variables[k] = val
	}
	return res, nil
}

func (d *smsVerFakeDB) VariableUpdate(ctx context.Context, t *variable.Variable) error {
	if d.failVariableUpdate.Load() {
		return fmt.Errorf("variable update failed")
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	cp := &variable.Variable{ID: t.ID, Variables: map[string]string{}}
	for k, val := range t.Variables {
		cp.Variables[k] = val
	}
	d.vars[t.ID] = cp
	return nil
}

func (d *smsVerFakeDB) ActiveflowUpdate(ctx context.Context, id uuid.UUID, fields map[activeflow.Field]any) error {
	if d.failActiveflowUpdate.Load() {
		return fmt.Errorf("activeflow update failed")
	}

	b, _ := json.Marshal(fields)
	d.mu.Lock()
	d.updates = append(d.updates, string(b))
	d.mu.Unlock()
	return nil
}

func (d *smsVerFakeDB) variable(id uuid.UUID, key string) string {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.vars[id].Variables[key]
}

// smsVerEnv is the world of a test: one conversation, any number of activeflows (one per visitor message).
type smsVerEnv struct {
	t  *testing.T
	mr *miniredis.Miniredis
	db *smsVerFakeDB
	h  *activeflowHandler

	mu       sync.Mutex
	prompts  []string // the texts that were sent to the visitor, in order
	smsBody  []string // the bodies of the sms
	smsDest  []string
	smsErr   error
	promptEr error

	now      atomic.Int64 // unix nano
	conv     *cvconversation.Conversation
	convErr  error
	convGets atomic.Int64
	seq      atomic.Int64
}

func newSMSVerEnv(t *testing.T) *smsVerEnv {
	t.Helper()

	e := &smsVerEnv{t: t, mr: miniredis.RunT(t), conv: smsTestConversation()}
	e.now.Store(smsTestNow.UnixNano())

	oldRand, oldNow := smsCodeRandReader, smsCodeNow
	smsCodeRandReader = &smsVerLoopReader{}
	smsCodeNow = func() time.Time { return time.Unix(0, e.now.Load()).UTC() }
	t.Cleanup(func() { smsCodeRandReader, smsCodeNow = oldRand, oldNow })

	e.db = &smsVerFakeDB{cache: cachehandler.NewHandler(e.mr.Addr(), "", 0), vars: map[uuid.UUID]*variable.Variable{}}

	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)
	req := requesthandler.NewMockRequestHandler(mc)

	req.EXPECT().ConversationV1ConversationGet(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, uuid.UUID) (*cvconversation.Conversation, error) {
		e.convGets.Add(1)
		if e.convErr != nil {
			return nil, e.convErr
		}
		return e.conv, nil
	}).AnyTimes()

	req.EXPECT().ConversationV1MessageSend(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID, text string, _ any) (*cvmessage.Message, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.prompts = append(e.prompts, text)
		return &cvmessage.Message{}, e.promptEr
	}).AnyTimes()

	req.EXPECT().MessageV1MessageSend(gomock.Any(), uuid.Nil, smsTestCustomerID, gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ *commonaddress.Address, dest []commonaddress.Address, body string) (*mmmessage.Message, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.smsErr != nil {
				return nil, e.smsErr
			}
			e.smsBody = append(e.smsBody, body)
			e.smsDest = append(e.smsDest, dest[0].Target)
			return &mmmessage.Message{}, nil
		}).AnyTimes()

	e.h = &activeflowHandler{
		db:              e.db,
		reqHandler:      req,
		variableHandler: variablehandler.NewVariableHandler(e.db, req),
		stackmapHandler: stackmaphandler.NewStackmapHandler(),
	}

	return e
}

// advance moves the clock and the cooldown of the store forward.
func (e *smsVerEnv) advance(d time.Duration) {
	e.now.Add(int64(d))
	e.mr.FastForward(d)
}

func (e *smsVerEnv) sentPrompts() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.prompts...)
}

func (e *smsVerEnv) sentSMS() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.smsBody...)
}

func (e *smsVerEnv) reset() {
	e.mu.Lock()
	e.prompts, e.smsBody, e.smsDest = nil, nil, nil
	e.mu.Unlock()
}

var (
	smsVerNextID   = uuid.FromStringOrNil("bbbbbbbb-0000-11f0-8000-000000000011")
	smsVerTargetID = uuid.FromStringOrNil("bbbbbbbb-0000-11f0-8000-000000000012")
	smsVerActionID = uuid.FromStringOrNil("bbbbbbbb-0000-11f0-8000-000000000010")
)

// af creates the activeflow of one visitor message: the main stack has the verification action, the next action
// and the target of a failure.
func (e *smsVerEnv) af(text string, option map[string]any) *activeflow.Activeflow {
	id := uuid.FromStringOrNil(fmt.Sprintf("cccccccc-0000-11f0-8000-%012d", e.seq.Add(1)))
	e.db.mu.Lock()
	e.db.vars[id] = &variable.Variable{ID: id, Variables: map[string]string{
		smsVerificationVariableText: text,
		"other_variable":            "other",
	}}
	e.db.mu.Unlock()

	act := action.Action{ID: smsVerActionID, Type: action.TypeSMSVerification, Option: option}
	return &activeflow.Activeflow{
		Identity:       commonidentity.Identity{ID: id, CustomerID: smsTestCustomerID},
		ReferenceType:  activeflow.ReferenceTypeConversation,
		ReferenceID:    smsTestConversationID,
		CurrentStackID: stack.IDMain,
		CurrentAction:  act,
		StackMap: map[uuid.UUID]*stack.Stack{
			stack.IDMain: {ID: stack.IDMain, Actions: []action.Action{
				act,
				{ID: smsVerNextID, Type: action.TypeSleep},
				{ID: smsVerTargetID, Type: action.TypeHangup},
			}},
		},
	}
}

type smsVerOutcome string

const (
	smsVerAdvanced smsVerOutcome = "advanced" // the flow goes on to the next action
	smsVerClosed   smsVerOutcome = "closed"   // the run ends
	smsVerMoved    smsVerOutcome = "moved"    // the flow goes to the failure target
)

// run handles one visitor message and tells where the flow goes.
func (e *smsVerEnv) run(text string, option map[string]any) (*activeflow.Activeflow, smsVerOutcome, error) {
	e.t.Helper()

	af := e.af(text, option)
	out, err := e.exec(af)
	return af, out, err
}

func (e *smsVerEnv) exec(af *activeflow.Activeflow) (smsVerOutcome, error) {
	if err := e.h.actionHandleSMSVerification(context.Background(), af); err != nil {
		return "", err
	}

	switch {
	case af.ForwardActionID == smsVerTargetID:
		return smsVerMoved, nil
	case af.ForwardStackID != stack.IDEmpty && af.ForwardStackID != stack.IDMain:
		return smsVerClosed, nil
	}
	return smsVerAdvanced, nil
}

func smsVerPhone(n int) string { return fmt.Sprintf("+1555010%04d", n) }

func (e *smsVerEnv) must(text string, option map[string]any, expect smsVerOutcome) *activeflow.Activeflow {
	e.t.Helper()

	af, out, err := e.run(text, option)
	if err != nil || out != expect {
		e.t.Fatalf("Wrong match. text length: %d, expect: %s, got: %s, err: %v", len(text), expect, out, err)
	}
	return af
}

func (e *smsVerEnv) expectPrompts(want ...string) {
	e.t.Helper()

	got := e.sentPrompts()
	if len(got) != len(want) {
		e.t.Fatalf("Wrong match. expect prompts: %q, got: %q", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			e.t.Errorf("Wrong match. prompt %d expect: %q, got: %q", i, want[i], got[i])
		}
	}
}

func (e *smsVerEnv) progress() *verification.Progress {
	e.t.Helper()

	pg, err := e.db.cache.VerificationProgressGet(context.Background(), smsTestConversationID, time.Unix(0, e.now.Load()).UTC())
	if err != nil {
		e.t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	return pg
}

func dp(key string) string { return verification.DefaultPrompts[key] }

func Test_smsVerification_classify(t *testing.T) {
	tests := []struct {
		text   string
		shape  smsVerificationShape
		expect string
	}{
		{"", smsVerificationShapeOther, ""},
		{"hello", smsVerificationShapeOther, ""},
		{"I have 3 questions", smsVerificationShapeOther, ""},
		{"+15550100001", smsVerificationShapePhone, "+15550100001"},
		{"+1 555 010 0001", smsVerificationShapePhone, "+15550100001"},
		{"  +1-555-010-0001  ", smsVerificationShapePhone, "+15550100001"},
		{"+1 (555) 010-0001", smsVerificationShapeInvalidPhone, ""},
		{"+abc", smsVerificationShapeInvalidPhone, ""},
		{"+1 hello", smsVerificationShapeInvalidPhone, ""},
		{"5550100001", smsVerificationShapeInvalidPhone, ""},
		{"555 010 0001", smsVerificationShapeInvalidPhone, ""},
		{"(555) 010-0001", smsVerificationShapeInvalidPhone, ""},
		{"010.1234.5678", smsVerificationShapeInvalidPhone, ""},
		{"123456", smsVerificationShapeCode, "123456"},
		{"123 456", smsVerificationShapeCode, "123456"},
		{"123-456", smsVerificationShapeCode, "123456"},
		{"1234 5678", smsVerificationShapeCode, "12345678"},
		{"(555) 0123", smsVerificationShapeInvalidPhone, ""},
		{"(55) 012", smsVerificationShapeOther, ""},
		{"123-4567", smsVerificationShapeCode, "1234567"},
		{"1234", smsVerificationShapeCode, "1234"},
		{"123", smsVerificationShapeOther, ""},
		{"123456789", smsVerificationShapeInvalidPhone, ""},
		{"123456 is my code", smsVerificationShapeOther, ""},
	}

	for _, tt := range tests {
		shape, got := smsVerificationClassify(tt.text)
		if shape != tt.shape || got != tt.expect {
			t.Errorf("Wrong match. text: %q, expect: %d %q, got: %d %q", tt.text, tt.shape, tt.expect, shape, got)
		}
	}
}

func Test_smsVerification_askAndInvalid(t *testing.T) {
	e := newSMSVerEnv(t)

	// no state: the visitor is asked for the number, the store is not changed
	af := e.must("hello", map[string]any{}, smsVerClosed)
	e.expectPrompts(dp(verification.PromptKeyAskPhone))
	if len(e.sentSMS()) != 0 || e.progress().ConversationIssues != 0 {
		t.Errorf("Wrong match. nothing is sent or reserved")
	}
	if got := e.db.variable(af.ID, smsVerificationVariableText); got != "hello" {
		t.Errorf("Wrong match. a question stays. got: %q", got)
	}
	if got := e.db.variable(af.ID, verification.VariableIssueResult); got != "" {
		t.Errorf("Wrong match. expect no issue result, got: %q", got)
	}

	// numbers that can not be used: no store call, no sms, no issue used
	for _, text := range []string{"+1 (555) 010-0001", "5550100001", "010-1234-5678", "+abc"} {
		e.reset()
		e.must(text, map[string]any{}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyInvalid))
	}
	if len(e.sentSMS()) != 0 || e.progress().ConversationIssues != 0 {
		t.Errorf("Wrong match. nothing is sent or reserved")
	}
}

func Test_smsVerification_issue(t *testing.T) {
	tests := []struct {
		name       string
		option     map[string]any
		expectBody string
	}{
		{"code only", map[string]any{}, smsVerCode},
		{"message with the placeholder", map[string]any{"message": "Acme: ${verify.code}."}, "Acme: 123456."},
		{"message without the placeholder", map[string]any{"message": "Acme code"}, "Acme code 123456"},
		{"code length 4", map[string]any{"code_length": float64(4)}, "0482"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSMSVerEnv(t)

			af := e.must(smsVerPhone(1), tt.option, smsVerClosed)

			if got := e.sentSMS(); len(got) != 1 || got[0] != tt.expectBody {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.expectBody, got)
			}
			e.expectPrompts(dp(verification.PromptKeyCodeSent))

			pg := e.progress()
			if pg.State != verification.StatePending || pg.PendingPhone != smsVerPhone(1) || pg.ConversationIssues != 1 {
				t.Errorf("Wrong match. got: %+v", pg)
			}
			if got := e.db.variable(af.ID, verification.VariableIssueResult); got != "sent" {
				t.Errorf("Wrong match. expect: sent, got: %q", got)
			}
			if got := e.db.variable(af.ID, verification.VariableState); got != "pending" {
				t.Errorf("Wrong match. expect: pending, got: %q", got)
			}
		})
	}
}

func Test_smsVerification_codeAndAttempts(t *testing.T) {
	t.Run("a code with separators is accepted and the next action runs", func(t *testing.T) {
		for _, input := range []string{"123456", "123 456", "123-456", " 123456 "} {
			e := newSMSVerEnv(t)
			e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)
			e.reset()

			af := e.must(input, map[string]any{}, smsVerAdvanced)
			e.expectPrompts(dp(verification.PromptKeyVerified))
			if got := e.db.variable(af.ID, verification.VariableResult); got != "success" {
				t.Errorf("Wrong match. expect: success, got: %q", got)
			}
			if got := e.db.variable(af.ID, verification.VariablePhoneNumber); got != smsVerPhone(1) {
				t.Errorf("Wrong match. got: %q", got)
			}
			if got := e.db.variable(af.ID, smsVerificationVariableText); got != "" {
				t.Errorf("Wrong match. the code must not stay in the variable, got: %q", got)
			}
			if pg := e.progress(); pg.State != verification.StateVerified {
				t.Errorf("Wrong match. got: %+v", pg)
			}
		}
	})

	t.Run("a wrong code counts down and the code is void after max_attempts", func(t *testing.T) {
		tests := []struct {
			name        string
			maxAttempts any
			wrongs      int // wrong codes before the lock
		}{
			{"default 3", nil, 3},
			{"2", float64(2), 2},
			{"1", float64(1), 1},
		}
		for _, tt := range tests {
			e := newSMSVerEnv(t)
			opt := map[string]any{}
			if tt.maxAttempts != nil {
				opt["max_attempts"] = tt.maxAttempts
			}
			e.must(smsVerPhone(1), opt, smsVerClosed)

			for i := 1; i < tt.wrongs; i++ {
				e.reset()
				af := e.must(smsVerWrongCode, opt, smsVerClosed)
				e.expectPrompts(dp(verification.PromptKeyWrongCode))
				if got := e.db.variable(af.ID, verification.VariableResult); got != "mismatch" {
					t.Errorf("Wrong match. %s expect: mismatch, got: %q", tt.name, got)
				}
			}

			// the last one locks, a new send is possible (2 sends are left)
			e.reset()
			af := e.must(smsVerWrongCode, opt, smsVerClosed)
			e.expectPrompts(dp(verification.PromptKeyRetry))
			if got := e.db.variable(af.ID, verification.VariableResult); got != "locked" {
				t.Errorf("Wrong match. %s expect: locked, got: %q", tt.name, got)
			}
			if got := e.progress().State; got != verification.StateNone {
				t.Errorf("Wrong match. expect: none, got: %s", got)
			}
		}
	})

	t.Run("a code of another length does not use an attempt", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)
		e.reset()

		af := e.must("1234", map[string]any{}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyWrongCode))
		if got := e.db.variable(af.ID, verification.VariableResult); got != "invalid_format" {
			t.Errorf("Wrong match. got: %q", got)
		}
		if got := e.db.variable(af.ID, verification.VariableRemainingAttempts); got != "3" {
			t.Errorf("Wrong match. expect: 3, got: %q", got)
		}
	})

	t.Run("a question while a code is waiting", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)
		e.reset()

		e.must("what is this?", map[string]any{}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyWrongCode))
	})

	t.Run("a code without a pending code asks for the number", func(t *testing.T) {
		e := newSMSVerEnv(t)

		af := e.must(smsVerCode, map[string]any{}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyAskPhone))
		if got := e.db.variable(af.ID, verification.VariableResult); got != "none" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("an expired code is a new send", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)
		e.reset()
		e.advance(verification.CodeTTL + time.Second)

		af := e.must(smsVerCode, map[string]any{}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyRetry))
		_ = af
	})
}

func Test_smsVerification_resendAndRetries(t *testing.T) {
	t.Run("the same number during the cooldown does not send again", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)
		e.reset()

		af := e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyCodeSent))
		if len(e.sentSMS()) != 0 {
			t.Errorf("Wrong match. expect no sms, got: %q", e.sentSMS())
		}
		if got := e.db.variable(af.ID, verification.VariableIssueReason); got != "rate_limited" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("another number during the cooldown", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)
		e.reset()

		e.must(smsVerPhone(2), map[string]any{}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyRetry))
		if len(e.sentSMS()) != 0 || e.progress().PendingPhone != smsVerPhone(1) {
			t.Errorf("Wrong match. the first code stays")
		}
	})

	t.Run("a resend after the cooldown replaces the code", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)
		e.advance(verification.Cooldown + time.Second)
		e.reset()

		e.must(smsVerPhone(2), map[string]any{}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyCodeSent))
		if len(e.sentSMS()) != 1 || e.progress().PendingPhone != smsVerPhone(2) || e.progress().ConversationIssues != 2 {
			t.Errorf("Wrong match. got: %+v", e.progress())
		}
	})

	// max_retries: the first send and max_retries more, never more than ConversationMax
	tests := []struct {
		name       string
		maxRetries any
		sends      int
	}{
		{"default 2", nil, 3},
		{"0 is no resend", float64(0), 1},
		{"1", float64(1), 2},
		{"4", float64(4), 5},
	}
	for _, tt := range tests {
		t.Run("max_retries "+tt.name, func(t *testing.T) {
			e := newSMSVerEnv(t)
			opt := map[string]any{}
			if tt.maxRetries != nil {
				opt["max_retries"] = tt.maxRetries
			}

			for n := 1; n <= tt.sends; n++ {
				e.advance(verification.Cooldown + time.Second)
				e.must(smsVerPhone(n), opt, smsVerClosed)
			}
			if got := len(e.sentSMS()); got != tt.sends {
				t.Fatalf("Wrong match. expect sends: %d, got: %d", tt.sends, got)
			}

			// the code that waits is still valid: a new number gets no send and the visitor can use the code
			e.advance(verification.Cooldown + time.Second)
			e.reset()
			e.must(smsVerPhone(99), opt, smsVerClosed)
			if len(e.sentSMS()) != 0 {
				t.Errorf("Wrong match. no send over the limit, got: %q", e.sentSMS())
			}
			e.expectPrompts(dp(verification.PromptKeyRetry))
			if got := e.progress().ConversationIssues; got != tt.sends {
				t.Errorf("Wrong match. issues expect: %d, got: %d", tt.sends, got)
			}

			// the last code is checked and it is right
			e.must(smsVerCode, opt, smsVerAdvanced)
		})
	}
}

func Test_smsVerification_exhausted(t *testing.T) {
	// the limit is 1 send (max_retries 0): after the code is void the visitor is sent to the failure path
	opt := func() map[string]any {
		return map[string]any{"max_retries": float64(0), "max_attempts": float64(1)}
	}

	t.Run("locked at the limit ends with the failed text", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), opt(), smsVerClosed)
		e.reset()

		af := e.must(smsVerWrongCode, opt(), smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyFailed))
		if got := e.db.variable(af.ID, verification.VariableIssueReason); got != "retries_exhausted" {
			t.Errorf("Wrong match. got: %q", got)
		}
		if got := e.db.variable(af.ID, verification.VariableIssueResult); got != "failed" {
			t.Errorf("Wrong match. got: %q", got)
		}
		if got := e.db.variable(af.ID, verification.VariableResult); got != "locked" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("any message after that goes to the failure path, a question stays in the variable", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opt()
		o["failure_target_id"] = smsVerTargetID.String()
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.must(smsVerWrongCode, o, smsVerMoved)
		e.reset()

		af := e.must("I need a human", o, smsVerMoved)
		if len(e.sentPrompts()) != 0 {
			t.Errorf("Wrong match. a failure target gets no text, got: %q", e.sentPrompts())
		}
		if got := e.db.variable(af.ID, smsVerificationVariableText); got != "I need a human" {
			t.Errorf("Wrong match. a question stays for the next actions, got: %q", got)
		}
		if got := e.db.variable(af.ID, verification.VariableIssueReason); got != "retries_exhausted" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("a number or a code that goes to the failure target is removed from the variable", func(t *testing.T) {
		for _, text := range []string{smsVerPhone(5), "999999"} {
			e := newSMSVerEnv(t)
			o := opt()
			o["failure_target_id"] = smsVerTargetID.String()
			e.must(smsVerPhone(1), o, smsVerClosed)
			e.must(smsVerWrongCode, o, smsVerMoved)

			af := e.must(text, o, smsVerMoved)
			if got := e.db.variable(af.ID, smsVerificationVariableText); got != "" {
				t.Errorf("Wrong match. expect an empty text, got: %q", got)
			}
		}
	})

	t.Run("a failure target that is not in the flow ends with the failed text", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opt()
		o["failure_target_id"] = "dddddddd-0000-11f0-8000-000000000001"
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.must(smsVerWrongCode, o, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyCodeSent), dp(verification.PromptKeyFailed))
	})

	t.Run("an empty failure target is no target", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opt()
		o["failure_target_id"] = ""
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.must(smsVerWrongCode, o, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyCodeSent), dp(verification.PromptKeyFailed))
	})

	t.Run("an expired code at the limit", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), opt(), smsVerClosed)
		e.reset()
		e.advance(verification.CodeTTL + time.Second)

		af := e.must(smsVerCode, opt(), smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyFailed))
		if got := e.db.variable(af.ID, verification.VariableIssueReason); got != "retries_exhausted" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("a visitor who is verified is not sent to the failure path", func(t *testing.T) {
		e := newSMSVerEnv(t)
		o := opt()
		e.must(smsVerPhone(1), o, smsVerClosed)
		e.must(smsVerCode, o, smsVerAdvanced)
		e.reset()

		af := e.must("hello", o, smsVerAdvanced)
		if len(e.sentPrompts()) != 0 {
			t.Errorf("Wrong match. no text, got: %q", e.sentPrompts())
		}
		if got := e.db.variable(af.ID, smsVerificationVariableText); got != "hello" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})
}

func Test_smsVerification_verifiedReentry(t *testing.T) {
	e := newSMSVerEnv(t)
	e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)
	e.must(smsVerCode, map[string]any{}, smsVerAdvanced)
	e.reset()
	storeCalls := e.db.storeCalls.Load()

	for _, text := range []string{"hello", smsVerCode, smsVerPhone(2)} {
		af := e.must(text, map[string]any{}, smsVerAdvanced)
		if got := e.db.variable(af.ID, smsVerificationVariableText); got != text {
			t.Errorf("Wrong match. the variable stays. got: %q", got)
		}
	}
	if len(e.sentPrompts()) != 0 || len(e.sentSMS()) != 0 {
		t.Errorf("Wrong match. nothing is sent")
	}
	if got := e.db.storeCalls.Load() - storeCalls; got != 3 {
		t.Errorf("Wrong match. expect only the 3 reads, got: %d calls", got)
	}
}

func Test_smsVerification_alreadyVerifiedRace(t *testing.T) {
	// the snapshot is out of date: another message verified the conversation between the read and the issue
	e := newSMSVerEnv(t)
	e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)
	e.must(smsVerCode, map[string]any{}, smsVerAdvanced)
	e.reset()

	e.db.progressOnce = &verification.Progress{State: verification.StateNone}
	af := e.must(smsVerPhone(2), map[string]any{}, smsVerAdvanced)
	if len(e.sentPrompts()) != 0 || len(e.sentSMS()) != 0 {
		t.Errorf("Wrong match. nothing is sent")
	}
	if got := e.db.variable(af.ID, smsVerificationVariableText); got != "" {
		t.Errorf("Wrong match. the number is removed, got: %q", got)
	}
	if got := e.db.variable(af.ID, verification.VariableState); got != "verified" {
		t.Errorf("Wrong match. got: %q", got)
	}
	if got := e.db.variable(af.ID, verification.VariablePhoneNumber); got != smsVerPhone(1) {
		t.Errorf("Wrong match. expect the verified number, got: %q", got)
	}
	if got := e.db.variable(af.ID, verification.VariableIssueResult); got != "" {
		t.Errorf("Wrong match. a verified visitor has no failed issue, got: %q", got)
	}

	// the same with a code
	e.db.progressOnce = &verification.Progress{State: verification.StatePending}
	af = e.must("654321", map[string]any{}, smsVerAdvanced)
	if got := e.db.variable(af.ID, verification.VariableResult); got != "already_verified" {
		t.Errorf("Wrong match. got: %q", got)
	}
	if got := e.db.variable(af.ID, smsVerificationVariableText); got != "" {
		t.Errorf("Wrong match. got: %q", got)
	}
}

func Test_smsVerification_untrustedConversation(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(e *smsVerEnv)
		af     func(e *smsVerEnv) *activeflow.Activeflow
		reason string
	}{
		{"call reference", func(e *smsVerEnv) {}, func(e *smsVerEnv) *activeflow.Activeflow {
			af := e.af(smsVerPhone(1), map[string]any{})
			af.ReferenceType = activeflow.ReferenceTypeCall
			return af
		}, "not_supported"},
		{"another customer", func(e *smsVerEnv) { e.conv.CustomerID = uuid.FromStringOrNil("eeeeeeee-0000-11f0-8000-000000000001") }, nil, "not_supported"},
		{"not a webchat", func(e *smsVerEnv) { e.conv.Type = cvconversation.TypeLine }, nil, "not_supported"},
		{"no widget", func(e *smsVerEnv) { e.conv.Self.Target = "x" }, nil, "internal"},
		{"conversation error", func(e *smsVerEnv) { e.convErr = errors.New("down") }, nil, "internal"},
	}

	for _, tt := range tests {
		for _, withTarget := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s target=%v", tt.name, withTarget), func(t *testing.T) {
				e := newSMSVerEnv(t)
				tt.setup(e)

				opt := map[string]any{}
				if withTarget {
					opt["failure_target_id"] = smsVerTargetID.String()
				}
				var af *activeflow.Activeflow
				if tt.af != nil {
					af = tt.af(e)
					af.CurrentAction.Option = opt
				} else {
					af = e.af(smsVerPhone(1), opt)
				}

				expect := smsVerClosed
				if withTarget {
					expect = smsVerMoved
				}
				out, err := e.exec(af)
				if err != nil || out != expect {
					t.Fatalf("Wrong match. expect: %s, got: %s, %v", expect, out, err)
				}

				if len(e.sentPrompts()) != 0 || len(e.sentSMS()) != 0 {
					t.Errorf("Wrong match. nothing is sent to a conversation that is not trusted")
				}
				if got := e.db.storeCalls.Load(); got != 0 {
					t.Errorf("Wrong match. the store is not used, got: %d calls", got)
				}
				if got := e.db.variable(af.ID, verification.VariableIssueReason); got != tt.reason {
					t.Errorf("Wrong match. expect: %s, got: %q", tt.reason, got)
				}
				if got := e.db.variable(af.ID, verification.VariableState); got != "none" {
					t.Errorf("Wrong match. got: %q", got)
				}
				wantText := smsVerPhone(1)
				if withTarget {
					wantText = ""
				}
				if got := e.db.variable(af.ID, smsVerificationVariableText); got != wantText {
					t.Errorf("Wrong match. expect an empty or kept text by the target, got: %q", got)
				}
			})
		}
	}
}

func Test_smsVerification_optionRecheck(t *testing.T) {
	tests := []struct {
		name   string
		option map[string]any
		reason string
	}{
		{"code length", map[string]any{"code_length": float64(3)}, "invalid_code_length"},
		{"negative retries", map[string]any{"max_retries": float64(-1)}, "internal"},
		{"retries over", map[string]any{"max_retries": float64(9)}, "internal"},
		{"attempts over", map[string]any{"max_attempts": float64(99)}, "internal"},
		{"bad prompts", map[string]any{"prompts": map[string]any{"x": "y"}}, "internal"},
		{"bad target", map[string]any{"failure_target_id": "abc"}, "internal"},
		{"its own target", map[string]any{"failure_target_id": smsVerActionID.String()}, "internal"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSMSVerEnv(t)

			af := e.must(smsVerPhone(1), tt.option, smsVerClosed)
			if len(e.sentPrompts()) != 0 || len(e.sentSMS()) != 0 || e.db.storeCalls.Load() != 0 || e.convGets.Load() != 0 {
				t.Errorf("Wrong match. nothing is sent and nothing is read")
			}
			if got := e.db.variable(af.ID, verification.VariableIssueReason); got != tt.reason {
				t.Errorf("Wrong match. expect: %s, got: %q", tt.reason, got)
			}
		})
	}
}

func Test_smsVerification_sendFailures(t *testing.T) {
	typed := func(c *cerrors.VoipbinError) error { return fmt.Errorf("wrapped: %w", c) }

	tests := []struct {
		name         string
		err          error
		expectReason string
		expectPrompt string
		expectIssues int // after the failure
	}{
		{"destination invalid", typed(cerrors.InvalidArgument(commonoutline.ServiceNameMessageManager, "DESTINATION_INVALID", "x")), "invalid_number", verification.PromptKeyInvalid, 1},
		{"source not owned is refunded", typed(cerrors.PermissionDenied(commonoutline.ServiceNameMessageManager, "SOURCE_NOT_OWNED", "x")), "source_not_owned", verification.PromptKeyFailed, 0},
		{"destination not allowed", typed(cerrors.PermissionDenied(commonoutline.ServiceNameMessageManager, "DESTINATION_NOT_WHITELISTED", "x")), "destination_not_allowed", verification.PromptKeyFailed, 1},
		{"unknown error", errors.New("boom"), "internal", verification.PromptKeyFailed, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSMSVerEnv(t)
			e.smsErr = tt.err

			af := e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)
			e.expectPrompts(dp(tt.expectPrompt))
			if got := e.db.variable(af.ID, verification.VariableIssueReason); got != tt.expectReason {
				t.Errorf("Wrong match. expect: %s, got: %q", tt.expectReason, got)
			}
			if got := e.progress(); got.ConversationIssues != tt.expectIssues || got.State != verification.StateNone {
				t.Errorf("Wrong match. got: %+v", got)
			}
		})
	}

	t.Run("a refused destination at the limit ends the run", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.smsErr = typed(cerrors.InvalidArgument(commonoutline.ServiceNameMessageManager, "DESTINATION_INVALID", "x"))

		af := e.must(smsVerPhone(1), map[string]any{"max_retries": float64(0)}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyFailed))
		if got := e.db.variable(af.ID, verification.VariableIssueReason); got != "retries_exhausted" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})

	t.Run("the limits of a number end the run", func(t *testing.T) {
		e := newSMSVerEnv(t)
		opt := map[string]any{"max_retries": float64(4)}

		for n := 1; n <= verification.Number10mMax; n++ {
			e.advance(verification.Cooldown + time.Second)
			e.must(smsVerPhone(1), opt, smsVerClosed)
		}
		e.advance(verification.Cooldown + time.Second)
		e.reset()

		// the code of the 3rd send waits: the same number is told that the code was sent
		e.must(smsVerPhone(1), opt, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyCodeSent))

		// without a waiting code the limit of the number ends the run
		e.must(smsVerWrongCode, opt, smsVerClosed)
		e.must(smsVerWrongCode, opt, smsVerClosed)
		e.must(smsVerWrongCode, opt, smsVerClosed)
		e.reset()
		e.advance(verification.Cooldown + time.Second)
		af := e.must(smsVerPhone(1), opt, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyFailed))
		if got := e.db.variable(af.ID, verification.VariableIssueReason); got != "rate_limited" {
			t.Errorf("Wrong match. got: %q", got)
		}
	})
}

func Test_smsVerification_prompts(t *testing.T) {
	t.Run("custom texts and an empty text sends nothing", func(t *testing.T) {
		e := newSMSVerEnv(t)
		opt := map[string]any{"prompts": map[string]any{
			"ask_phone": "Number please",
			"code_sent": "",
			"verified":  "",
		}}

		e.must("hi", opt, smsVerClosed)
		e.must(smsVerPhone(1), opt, smsVerClosed)
		e.must(smsVerCode, opt, smsVerAdvanced)
		e.expectPrompts("Number please")
	})

	t.Run("a null value is the default", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must("hi", map[string]any{"prompts": map[string]any{"ask_phone": nil}}, smsVerClosed)
		e.expectPrompts(dp(verification.PromptKeyAskPhone))
	})

	t.Run("the code and the text of the visitor are never in a prompt", func(t *testing.T) {
		e := newSMSVerEnv(t)
		opt := map[string]any{"prompts": map[string]any{
			"code_sent": "Sent [${verify.code}] [${voipbin.conversation_message.text}] [${other_variable}] [${unknown}]",
		}}

		// the variables hold a code and a text, also from outside
		af := e.af(smsVerPhone(1), opt)
		e.db.mu.Lock()
		e.db.vars[af.ID].Variables[verification.VariableCode] = "777777"
		e.db.mu.Unlock()

		if out, err := e.exec(af); err != nil || out != smsVerClosed {
			t.Fatalf("Wrong match. got: %s, %v", out, err)
		}
		e.expectPrompts("Sent [] [] [other] []")
	})

	t.Run("a text that is too long or empty after the substitution", func(t *testing.T) {
		e := newSMSVerEnv(t)

		// empty after the substitution: nothing is sent
		e.must("hi", map[string]any{"prompts": map[string]any{"ask_phone": "${voipbin.conversation_message.text}"}}, smsVerClosed)
		e.must("hi", map[string]any{"prompts": map[string]any{"ask_phone": " ${unknown} "}}, smsVerClosed)
		e.expectPrompts()

		// the template is short, the text is long: the default text is sent
		af := e.af("hi", map[string]any{"prompts": map[string]any{"ask_phone": "${long}"}})
		e.db.mu.Lock()
		e.db.vars[af.ID].Variables["long"] = strings.Repeat("a", verification.PromptMaxLength+1)
		e.db.mu.Unlock()
		if out, err := e.exec(af); err != nil || out != smsVerClosed {
			t.Fatalf("Wrong match. got: %s, %v", out, err)
		}
		e.expectPrompts(dp(verification.PromptKeyAskPhone))
	})

	t.Run("a prompt that fails to send does not stop the flow", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.promptEr = errors.New("down")
		e.must("hi", map[string]any{}, smsVerClosed)
	})
}

func Test_smsVerification_failClosed(t *testing.T) {
	t.Run("the run can not be ended", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.db.failActiveflowUpdate.Store(true)

		if _, _, err := e.run("hello", map[string]any{}); err == nil {
			t.Errorf("Wrong match. expect an error")
		}
	})

	t.Run("the text of the visitor can not be removed", func(t *testing.T) {
		e := newSMSVerEnv(t)
		e.must(smsVerPhone(1), map[string]any{}, smsVerClosed)

		e.db.failVariableUpdate.Store(true)
		if _, _, err := e.run(smsVerCode, map[string]any{}); err == nil {
			t.Errorf("Wrong match. expect an error")
		}
	})

	t.Run("the failure target can not be set", func(t *testing.T) {
		e := newSMSVerEnv(t)
		opt := map[string]any{"max_retries": float64(0), "max_attempts": float64(1), "failure_target_id": smsVerTargetID.String()}
		e.must(smsVerPhone(1), opt, smsVerClosed)
		e.must(smsVerWrongCode, opt, smsVerMoved)

		e.db.failActiveflowUpdate.Store(true)
		if _, _, err := e.run("hello", opt); err == nil {
			t.Errorf("Wrong match. expect an error")
		}
	})

	t.Run("the text of the visitor can not be read", func(t *testing.T) {
		e := newSMSVerEnv(t)
		af := e.af("x", map[string]any{})
		delete(e.db.vars, af.ID)

		if _, err := e.exec(af); err == nil {
			t.Errorf("Wrong match. expect an error")
		}
	})
}

func Test_smsVerification_substituteOption(t *testing.T) {
	e := newSMSVerEnv(t)
	ctx := context.Background()

	vars := &variable.Variable{ID: smsTestActiveflowID, Variables: map[string]string{
		smsVerificationVariableText: smsVerPhone(7),
		verification.VariableCode:   "777777",
		"name":                      "Acme",
		"target":                    smsVerTargetID.String(),
	}}
	act := &action.Action{Type: action.TypeSMSVerification, Option: map[string]any{
		"message":           "${name} code ${verify.code} ${voipbin.conversation_message.text}",
		"source":            map[string]any{"type": "tel", "target": "${name}${voipbin.conversation_message.text}${verify.code}"},
		"failure_target_id": "${target}",
		"prompts": map[string]any{
			"code_sent": "${verify.code} ${voipbin.conversation_message.text} ${name}",
		},
	}}

	e.h.substituteActionOption(ctx, act, vars)

	if got := act.Option["message"]; got != "Acme code ${verify.code} " {
		t.Errorf("Wrong match. got: %q", got)
	}
	if got := act.Option["failure_target_id"]; got != smsVerTargetID.String() {
		t.Errorf("Wrong match. got: %q", got)
	}
	if got := act.Option["source"].(map[string]any)["target"]; got != "Acme" {
		t.Errorf("Wrong match. got: %q", got)
	}
	// the prompts stay templates until they are sent
	if got := act.Option["prompts"].(map[string]any)["code_sent"]; got != "${verify.code} ${voipbin.conversation_message.text} ${name}" {
		t.Errorf("Wrong match. got: %q", got)
	}
	// the stored variables are not changed
	if vars.Variables[verification.VariableCode] != "777777" || vars.Variables[smsVerificationVariableText] != smsVerPhone(7) {
		t.Errorf("Wrong match. the variables changed: %+v", vars.Variables)
	}

	// the option of the other actions does not change
	other := &action.Action{Type: action.TypeSMSCodeIssue, Option: map[string]any{"message": "x ${voipbin.conversation_message.text}", "phone_number": "${name}"}}
	e.h.substituteActionOption(ctx, other, vars)
	if other.Option["message"] != "x "+smsVerPhone(7) || other.Option["phone_number"] != "Acme" {
		t.Errorf("Wrong match. got: %+v", other.Option)
	}
}

func Test_smsVerification_mediaType(t *testing.T) {
	medias := action.MapRequiredMediasByType[action.TypeSMSVerification]
	if len(medias) != 1 || medias[0] != action.MediaTypeNone {
		t.Fatalf("Wrong match. got: %v", medias)
	}

	// the action reaches the handler in every reference, so a gate is never skipped
	h := &activeflowHandler{}
	for refType := range activeflow.MapActionMediaTypeByReferenceType {
		af := &activeflow.Activeflow{ReferenceType: refType, CurrentAction: action.Action{Type: action.TypeSMSVerification}}
		if !h.verifyActionType(af) {
			t.Errorf("Wrong match. the action is skipped in the reference: %s", refType)
		}
	}
}

// the wire of the option into the struct, with the max_retries that is 0 and that is left out.
func Test_smsVerification_optionParse(t *testing.T) {
	var zero, absent action.OptionSMSVerification
	if err := smsCodeParseOption(map[string]any{"max_retries": float64(0)}, &zero); err != nil || zero.MaxRetries == nil || *zero.MaxRetries != 0 {
		t.Errorf("Wrong match. got: %+v, %v", zero, err)
	}
	if err := smsCodeParseOption(map[string]any{}, &absent); err != nil || absent.MaxRetries != nil {
		t.Errorf("Wrong match. got: %+v, %v", absent, err)
	}
}

// the reserve refuses while the snapshot said that a send was left: the answer is the one of the store.
func Test_smsVerification_reserveRefusedAtTheLimit(t *testing.T) {
	opt := map[string]any{"max_retries": float64(0), "max_attempts": float64(1)}

	tests := []struct {
		name     string
		cooldown bool // the cooldown is still running
	}{
		{"cooldown", true},
		{"conversation limit", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSMSVerEnv(t)
			e.must(smsVerPhone(1), opt, smsVerClosed)
			e.must(smsVerWrongCode, opt, smsVerClosed) // locks the only code
			if !tt.cooldown {
				e.advance(verification.Cooldown + time.Second)
			}
			e.reset()

			e.db.progressOnce = &verification.Progress{State: verification.StateNone}
			af := e.must(smsVerPhone(2), opt, smsVerClosed)
			e.expectPrompts(dp(verification.PromptKeyFailed))
			if got := e.db.variable(af.ID, verification.VariableIssueReason); got != "retries_exhausted" {
				t.Errorf("Wrong match. got: %q", got)
			}
			if len(e.sentSMS()) != 0 {
				t.Errorf("Wrong match. expect no sms")
			}
		})
	}
}

// a code that waited when the snapshot was taken is gone when it is checked: the visitor is told to ask again.
func Test_smsVerification_codeGoneAfterTheSnapshot(t *testing.T) {
	e := newSMSVerEnv(t)

	e.db.progressOnce = &verification.Progress{State: verification.StatePending}
	af := e.must(smsVerCode, map[string]any{}, smsVerClosed)
	e.expectPrompts(dp(verification.PromptKeyRetry))
	if got := e.db.variable(af.ID, verification.VariableResult); got != "none" {
		t.Errorf("Wrong match. got: %q", got)
	}
}
