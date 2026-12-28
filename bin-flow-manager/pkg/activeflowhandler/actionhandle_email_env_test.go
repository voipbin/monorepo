package activeflowhandler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	cvmessage "monorepo/bin-conversation-manager/models/message"
	ememail "monorepo/bin-email-manager/models/email"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// The tests of the email actions use the world of the SMS tests (real store, real variable and stack handlers) with
// the standard layout of the email verification. The requests are mocks: nothing here sends an email.

func (d *smsVerFakeDB) VerificationEmailAttempt(ctx context.Context, id uuid.UUID, code string, limit int, now time.Time) (*verification.EmailVerified, error) {
	if d.failAttempt.Load() {
		return nil, fmt.Errorf("attempt failed")
	}
	if d.attemptExpired.Load() {
		return &verification.EmailVerified{Result: verification.ResultExpired}, nil
	}
	return d.cache.VerificationEmailAttempt(ctx, id, code, limit, now)
}

func (d *smsVerFakeDB) VerificationEmailFail(ctx context.Context, id uuid.UUID, reason string, dropState bool) (bool, error) {
	if d.failFail.Load() {
		return false, fmt.Errorf("fail failed")
	}
	return d.cache.VerificationEmailFail(ctx, id, reason, dropState)
}

func (d *smsVerFakeDB) VerificationEmailFailureGet(ctx context.Context, id uuid.UUID) (string, error) {
	if d.failFailureGet.Load() {
		return "", fmt.Errorf("failure get failed")
	}
	return d.cache.VerificationEmailFailureGet(ctx, id)
}

func (d *smsVerFakeDB) VerificationEmailProgressGet(ctx context.Context, id uuid.UUID, now time.Time) (*verification.EmailProgress, error) {
	if d.failProgress.Load() {
		return nil, fmt.Errorf("progress failed")
	}
	return d.cache.VerificationEmailProgressGet(ctx, id, now)
}

type testEmail struct {
	to      string
	subject string
	content string
}

type emailVerEnv struct {
	*smsVerEnv

	emu      sync.Mutex
	emails   []testEmail
	emailErr error
	messages map[uuid.UUID]cvmessage.Message
	listErr  error
}

func newEmailVerEnv(t *testing.T) *emailVerEnv {
	t.Helper()

	e := &emailVerEnv{smsVerEnv: newSMSVerEnv(t), messages: map[uuid.UUID]cvmessage.Message{}}
	logredact.Reset()
	t.Cleanup(logredact.Reset)

	req := e.h.reqHandler.(*requesthandler.MockRequestHandler)
	req.EXPECT().EmailV1EmailSendRedacted(gomock.Any(), smsTestCustomerID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, _ uuid.UUID, dest []commonaddress.Address, subject string, content string) (*ememail.Email, error) {
			e.emu.Lock()
			defer e.emu.Unlock()
			if e.emailErr != nil {
				return nil, e.emailErr
			}
			e.emails = append(e.emails, testEmail{to: dest[0].Target, subject: subject, content: content})
			return &ememail.Email{}, nil
		}).AnyTimes()
	req.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(1), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ uint64, filters map[cvmessage.Field]any) ([]cvmessage.Message, error) {
			e.emu.Lock()
			defer e.emu.Unlock()
			if e.listErr != nil {
				return nil, e.listErr
			}
			if filters[cvmessage.FieldConversationID] != smsTestConversationID || filters[cvmessage.FieldDirection] != cvmessage.DirectionIncoming || filters[cvmessage.FieldDeleted] != false {
				return nil, fmt.Errorf("unexpected filters: %v", filters)
			}
			m, ok := e.messages[filters[cvmessage.FieldID].(uuid.UUID)]
			if !ok {
				return []cvmessage.Message{}, nil
			}
			return []cvmessage.Message{m}, nil
		}).AnyTimes()

	return e
}

func (e *emailVerEnv) sent() []testEmail {
	e.emu.Lock()
	defer e.emu.Unlock()
	return append([]testEmail(nil), e.emails...)
}

// emailVerOptions are the options of a test layout.
type emailVerOptions struct {
	email map[string]any // the option of email_verification; email is filled in when it is not given
}

func (e *emailVerEnv) layout(o emailVerOptions) []action.Action {
	verify := map[string]any{"email": verificationTemplateCollectEmail}
	for k, v := range o.email {
		verify[k] = v
	}

	return []action.Action{
		{ID: smsVerCheckID, Type: action.TypeVerificationCheck, NextID: smsVerNextID, Option: map[string]any{
			"method": "email", "pending_target_id": smsVerActionID.String(), "none_target_id": smsVerCollectID.String(),
		}},
		{ID: smsVerCollectID, Type: action.TypeEmailCollect, Option: map[string]any{}},
		{ID: smsVerActionID, Type: action.TypeEmailVerification, NextID: smsVerNextID, Option: verify},
		{ID: smsVerNextID, Type: action.TypeSleep},
		{ID: smsVerStopID, Type: action.TypeStop},
		{ID: smsVerTargetID, Type: action.TypeHangup},
	}
}

// eaf creates the activeflow of one visitor message with the given stored message text.
func (e *emailVerEnv) eaf(text string, raw string, actions []action.Action) *activeflow.Activeflow {
	n := e.seq.Add(1)
	id := uuid.FromStringOrNil(fmt.Sprintf("cccccccc-0000-11f0-8000-%012d", n))
	msgID := uuid.FromStringOrNil(fmt.Sprintf("dddddddd-0000-11f0-8000-%012d", n))

	e.emu.Lock()
	m := cvmessage.Message{ConversationID: smsTestConversationID, Direction: cvmessage.DirectionIncoming, Text: raw}
	m.ID = msgID
	e.messages[msgID] = m
	e.emu.Unlock()

	e.db.mu.Lock()
	e.db.vars[id] = &variable.Variable{ID: id, Variables: map[string]string{
		verificationVariableText:      text,
		verificationVariableMessageID: msgID.String(),
		"other_variable":              e.other,
	}}
	e.db.mu.Unlock()

	return &activeflow.Activeflow{
		Identity:       commonidentity.Identity{ID: id, CustomerID: smsTestCustomerID},
		ReferenceType:  activeflow.ReferenceTypeConversation,
		ReferenceID:    smsTestConversationID,
		CurrentStackID: stack.IDMain,
		StackMap:       map[uuid.UUID]*stack.Stack{stack.IDMain: {ID: stack.IDMain, Actions: actions}},
	}
}

func (e *emailVerEnv) exec(af *activeflow.Activeflow, act action.Action) error {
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
	logrus.WithFields(logrus.Fields{"variable": v, "action": &cp}).Debugf("Substituted the action option. action_id: %s, action_type: %s", cp.ID, cp.Type)
	af.CurrentAction = cp
	af.ForwardStackID, af.ForwardActionID = stack.IDEmpty, action.IDEmpty

	var errRun error
	switch act.Type {
	case action.TypeVerificationCheck:
		errRun = e.h.actionHandleVerificationCheck(ctx, af)
	case action.TypeEmailCollect:
		errRun = e.h.actionHandleEmailCollect(ctx, af)
	case action.TypeEmailVerification:
		errRun = e.h.actionHandleEmailVerification(ctx, af)
	case action.TypeVisitorVerification:
		errRun = e.h.actionHandleVisitorVerification(ctx, af)
	default:
		return fmt.Errorf("unexpected action type: %s", act.Type)
	}

	if after, errGet := e.h.variableHandler.Get(ctx, af.ID); errGet == nil {
		logrus.WithFields(logrus.Fields{"variable": after, "current_action": &af.CurrentAction}).Debugf("The variables after the action.")
	}
	return errRun
}

// run handles one visitor message from the action with the given index. text is the variable and raw the message.
func (e *emailVerEnv) run(text string, raw string, actions []action.Action, start int) *smsVerResult {
	e.t.Helper()

	af := e.eaf(text, raw, actions)
	res := &smsVerResult{af: af}
	cur := actions[start]
	for steps := 0; steps < 10; steps++ {
		res.path = append(res.path, cur.Type)
		if res.err = e.exec(af, cur); res.err != nil {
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
		for _, a := range actions {
			if a.ID == next {
				cur = a
			}
		}
	}

	res.err = fmt.Errorf("the flow does not end")
	return res
}

// say handles a message whose variable is the message itself, and checks where the flow ends.
func (e *emailVerEnv) say(text string, o emailVerOptions, expect smsVerOutcome) *smsVerResult {
	e.t.Helper()

	res := e.run(text, text, e.layout(o), 0)
	if res.err != nil || res.outcome != expect {
		e.t.Fatalf("Wrong match. expect: %s, got: %s, path: %v, err: %v", expect, res.outcome, res.path, res.err)
	}
	return res
}

func (e *emailVerEnv) emailProgress() *verification.EmailProgress {
	e.t.Helper()

	pg, err := e.db.cache.VerificationEmailProgressGet(context.Background(), smsTestConversationID, time.Unix(0, e.now.Load()).UTC())
	if err != nil {
		e.t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	return pg
}

func (e *emailVerEnv) emailFailure() string {
	e.t.Helper()

	got, err := e.db.cache.VerificationEmailFailureGet(context.Background(), smsTestConversationID)
	if err != nil {
		e.t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	return got
}

func (e *emailVerEnv) resetAll() {
	e.reset()
	e.emu.Lock()
	e.emails = nil
	e.emu.Unlock()
}

// captureDebugLogs sets the standard logger as flow-manager runs it: debug level and the log hook.
func captureDebugLogs(t *testing.T) *bytes.Buffer {
	t.Helper()

	std := logrus.StandardLogger()
	oldHooks := std.ReplaceHooks(make(logrus.LevelHooks))
	oldLevel, oldOut, oldFormatter := std.GetLevel(), std.Out, std.Formatter
	buf := &bytes.Buffer{}
	std.SetOutput(buf)
	std.SetLevel(logrus.DebugLevel)
	std.SetFormatter(&logrus.JSONFormatter{})
	std.AddHook(logredact.New())
	t.Cleanup(func() {
		std.ReplaceHooks(oldHooks)
		std.SetOutput(oldOut)
		std.SetLevel(oldLevel)
		std.SetFormatter(oldFormatter)
	})

	return buf
}

func ep(key string) string { return verification.DefaultEmailPrompts[key] }
