package activeflowhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	cvconversation "monorepo/bin-conversation-manager/models/conversation"
	cvmessage "monorepo/bin-conversation-manager/models/message"
	mmmessage "monorepo/bin-message-manager/models/message"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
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

// The tests of the three actions run the real handler on a real store (miniredis), the real variable handler and the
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
	failAttempt          atomic.Bool
	attemptExpired       atomic.Bool // VerificationAttempt answers expired without reading the store
	failFail             atomic.Bool
	failVariableGet      atomic.Bool
	failProgress         atomic.Bool
	failFailureGet       atomic.Bool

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

func (d *smsVerFakeDB) VerificationAttempt(ctx context.Context, id uuid.UUID, code string, limit int, now time.Time) (*verification.Verified, error) {
	d.storeCalls.Add(1)
	if d.failAttempt.Load() {
		return nil, fmt.Errorf("attempt failed")
	}
	if d.attemptExpired.Load() {
		return &verification.Verified{Result: verification.ResultExpired}, nil
	}
	return d.cache.VerificationAttempt(ctx, id, code, limit, now)
}

func (d *smsVerFakeDB) VerificationFail(ctx context.Context, id uuid.UUID, reason string, dropState bool) (bool, error) {
	d.storeCalls.Add(1)
	if d.failFail.Load() {
		return false, fmt.Errorf("fail failed")
	}
	return d.cache.VerificationFail(ctx, id, reason, dropState)
}

func (d *smsVerFakeDB) VerificationFailureGet(ctx context.Context, id uuid.UUID) (string, error) {
	d.storeCalls.Add(1)
	if d.failFailureGet.Load() {
		return "", fmt.Errorf("failure get failed")
	}
	return d.cache.VerificationFailureGet(ctx, id)
}

func (d *smsVerFakeDB) VerificationProgressGet(ctx context.Context, id uuid.UUID, now time.Time) (*verification.Progress, error) {
	d.storeCalls.Add(1)
	if d.failProgress.Load() {
		return nil, fmt.Errorf("progress failed")
	}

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
	if d.failVariableGet.Load() {
		return nil, fmt.Errorf("variable get failed")
	}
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
	smsFrom  []*commonaddress.Address
	smsErr   error
	promptEr error

	now      atomic.Int64 // unix nano
	conv     *cvconversation.Conversation
	convErr  error
	convGets atomic.Int64
	seq      atomic.Int64

	other string // the value of the variable other_variable in the activeflows of the test
}

func newSMSVerEnv(t *testing.T) *smsVerEnv {
	t.Helper()

	e := &smsVerEnv{t: t, mr: miniredis.RunT(t), conv: smsTestConversation(), other: "other"}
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

	req.EXPECT().MessageV1MessageSendRedacted(gomock.Any(), uuid.Nil, smsTestCustomerID, gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, _ uuid.UUID, src *commonaddress.Address, dest []commonaddress.Address, body string) (*mmmessage.Message, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.smsErr != nil {
				return nil, e.smsErr
			}
			e.smsBody = append(e.smsBody, body)
			e.smsDest = append(e.smsDest, dest[0].Target)
			e.smsFrom = append(e.smsFrom, src)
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

// the actions of the standard layout of the three actions (docs/plans/VOIP-1811-three-actions-design.md 2.4).
var (
	smsVerCheckID   = uuid.FromStringOrNil("bbbbbbbb-0000-11f0-8000-000000000020")
	smsVerCollectID = uuid.FromStringOrNil("bbbbbbbb-0000-11f0-8000-000000000021")
	smsVerActionID  = uuid.FromStringOrNil("bbbbbbbb-0000-11f0-8000-000000000022")
	smsVerNextID    = uuid.FromStringOrNil("bbbbbbbb-0000-11f0-8000-000000000023") // M: the main flow
	smsVerStopID    = uuid.FromStringOrNil("bbbbbbbb-0000-11f0-8000-000000000024") // S
	smsVerTargetID  = uuid.FromStringOrNil("bbbbbbbb-0000-11f0-8000-000000000025") // F: the failure flow
)

// smsVerPhoneTemplate is the phone number option of the standard layout.
const smsVerPhoneTemplate = "${voipbin.collect.phone_number}"

// smsVerOptions are the options of the three actions of a test. A nil map is an empty option.
type smsVerOptions struct {
	check   map[string]any // the targets are filled in
	collect map[string]any
	sms     map[string]any // phone_number is filled in
}

func (e *smsVerEnv) actions(o smsVerOptions) []action.Action {
	check := map[string]any{"pending_target_id": smsVerActionID.String(), "none_target_id": smsVerCollectID.String()}
	for k, v := range o.check {
		check[k] = v
	}

	sms := map[string]any{"phone_number": smsVerPhoneTemplate}
	for k, v := range o.sms {
		sms[k] = v
	}

	collect := map[string]any{}
	for k, v := range o.collect {
		collect[k] = v
	}

	return []action.Action{
		{ID: smsVerCheckID, Type: action.TypeVerificationCheck, NextID: smsVerNextID, Option: check},
		{ID: smsVerCollectID, Type: action.TypePhoneNumberCollect, Option: collect},
		{ID: smsVerActionID, Type: action.TypeSMSVerification, NextID: smsVerNextID, Option: sms},
		{ID: smsVerNextID, Type: action.TypeSleep},
		{ID: smsVerStopID, Type: action.TypeStop},
		{ID: smsVerTargetID, Type: action.TypeHangup},
	}
}

// af creates the activeflow of one visitor message: the main stack has the layout and the variables have the text.
func (e *smsVerEnv) af(text string, actions []action.Action) *activeflow.Activeflow {
	id := uuid.FromStringOrNil(fmt.Sprintf("cccccccc-0000-11f0-8000-%012d", e.seq.Add(1)))
	e.db.mu.Lock()
	e.db.vars[id] = &variable.Variable{ID: id, Variables: map[string]string{
		verificationVariableText: text,
		"other_variable":         e.other,
	}}
	e.db.mu.Unlock()

	return &activeflow.Activeflow{
		Identity:       commonidentity.Identity{ID: id, CustomerID: smsTestCustomerID},
		ReferenceType:  activeflow.ReferenceTypeConversation,
		ReferenceID:    smsTestConversationID,
		CurrentStackID: stack.IDMain,
		StackMap: map[uuid.UUID]*stack.Stack{
			stack.IDMain: {ID: stack.IDMain, Actions: actions},
		},
	}
}

type smsVerOutcome string

const (
	smsVerAdvanced smsVerOutcome = "advanced" // the flow reached the main flow M
	smsVerClosed   smsVerOutcome = "closed"   // the run ends
	smsVerMoved    smsVerOutcome = "moved"    // the flow reached the failure flow F
)

// smsVerResult is what one visitor message did.
type smsVerResult struct {
	af      *activeflow.Activeflow
	outcome smsVerOutcome
	path    []action.Type // the actions that ran, in order
	err     error
}

// exec runs one action the way the executor does: the option is substituted with the variables first, then the handler
// runs. It returns where the flow goes.
func (e *smsVerEnv) execAction(af *activeflow.Activeflow, act action.Action) error {
	ctx := context.Background()

	v, err := e.h.variableHandler.Get(ctx, af.ID)
	if err != nil {
		return err
	}
	cp := act
	cp.Option = map[string]any{}
	raw, _ := json.Marshal(act.Option)
	_ = json.Unmarshal(raw, &cp.Option)
	e.h.substituteActionOption(ctx, &cp, v)
	// the shared debug logs print the substituted action and the variables
	logrus.WithFields(logrus.Fields{"variable": v, "action": &cp}).Debugf("Substituted the action option. action_id: %s, action_type: %s", cp.ID, cp.Type)
	af.CurrentAction = cp
	af.ForwardStackID, af.ForwardActionID = stack.IDEmpty, action.IDEmpty

	var errRun error
	switch act.Type {
	case action.TypeVerificationCheck:
		errRun = e.h.actionHandleVerificationCheck(ctx, af)
	case action.TypePhoneNumberCollect:
		errRun = e.h.actionHandlePhoneNumberCollect(ctx, af)
	case action.TypeSMSVerification:
		errRun = e.h.actionHandleSMSVerification(ctx, af)
	case action.TypeVisitorVerification:
		errRun = e.h.actionHandleVisitorVerification(ctx, af)
	default:
		return fmt.Errorf("unexpected action type: %s", act.Type)
	}

	if vAfter, errGet := e.h.variableHandler.Get(ctx, af.ID); errGet == nil {
		logrus.WithField("variable", vAfter).Debugf("The variables after the action.")
	}
	return errRun
}

// msg handles one visitor message from the first action of the layout, as the new activeflow of the message does.
func (e *smsVerEnv) msg(text string, o smsVerOptions) *smsVerResult {
	e.t.Helper()
	return e.msgFrom(text, e.actions(o), 0)
}

// msgFrom is msg for the given layout, starting at the action with the given index.
func (e *smsVerEnv) msgFrom(text string, actions []action.Action, start int) *smsVerResult {
	e.t.Helper()

	af := e.af(text, actions)
	res := &smsVerResult{af: af}

	cur := actions[start]
	for steps := 0; steps < 10; steps++ {
		res.path = append(res.path, cur.Type)
		if res.err = e.execAction(af, cur); res.err != nil {
			return res
		}

		var next uuid.UUID
		switch {
		case af.ForwardStackID != stack.IDEmpty && af.ForwardStackID != stack.IDMain:
			res.outcome = smsVerClosed
			return res
		case af.ForwardActionID != action.IDEmpty:
			next = af.ForwardActionID
		case cur.NextID != uuid.Nil:
			next = cur.NextID
		default:
			for i := range actions {
				if actions[i].ID == cur.ID && i+1 < len(actions) {
					next = actions[i+1].ID
				}
			}
		}

		switch next {
		case smsVerNextID, smsVerStopID:
			res.outcome = smsVerAdvanced
			return res
		case smsVerTargetID:
			res.outcome = smsVerMoved
			return res
		}

		found := false
		for _, a := range actions {
			if a.ID == next {
				cur, found = a, true
			}
		}
		if !found {
			e.t.Errorf("Wrong match. the next action is not in the layout: %s", next)
			res.err = fmt.Errorf("the next action is not in the layout")
			return res
		}
	}

	e.t.Errorf("Wrong match. the flow does not end")
	res.err = fmt.Errorf("the flow does not end")
	return res
}

// must handles a message and checks where the flow ends.
func (e *smsVerEnv) must(text string, o smsVerOptions, expect smsVerOutcome) *smsVerResult {
	e.t.Helper()

	res := e.msg(text, o)
	if res.err != nil || res.outcome != expect {
		e.t.Fatalf("Wrong match. text length: %d, expect: %s, got: %s, path: %v, err: %v", len(text), expect, res.outcome, res.path, res.err)
	}
	return res
}

func smsVerPhone(n int) string { return fmt.Sprintf("+1555010%04d", n) }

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

func (e *smsVerEnv) failure() string {
	e.t.Helper()

	got, err := e.db.cache.VerificationFailureGet(context.Background(), smsTestConversationID)
	if err != nil {
		e.t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	return got
}

func (e *smsVerEnv) variable(res *smsVerResult, key string) string {
	return e.db.variable(res.af.ID, key)
}

func dp(key string) string { return verification.DefaultPrompts[key] }

func opts(sms map[string]any) smsVerOptions { return smsVerOptions{sms: sms} }
