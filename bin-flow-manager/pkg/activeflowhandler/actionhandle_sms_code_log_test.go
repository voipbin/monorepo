package activeflowhandler

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	mmmessage "monorepo/bin-message-manager/models/message"

	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/logredact"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

// Test_smsCode_debugLogsHaveNoSecrets runs the issue, the verify success and the verify failure
// paths at the debug level (the level that the service really uses) with the real variable handler
// and the log hook of the service. It checks that the output has neither the full phone number
// nor a code, while the other variables are still logged as before.
//
// The shared debug logs of the activeflow handler (the substituted option and the variable map)
// are emitted here in the same shape as pkg/activeflowhandler/db.go does.
func Test_smsCode_debugLogsHaveNoSecrets(t *testing.T) {
	const (
		visitorPhone = "+1 202 555 0123"
		fullPhone    = "+12025550123"
		visitorCode  = "987654"
		wrongCode    = "111222"
	)
	secrets := []string{fullPhone, visitorPhone, "2025550123", smsTestCode, visitorCode, wrongCode}

	// the standard logger as flow-manager runs it: debug level and the hook.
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

	smsTestFixedRand(t)
	mc := gomock.NewController(t)
	defer mc.Finish()

	db := dbhandler.NewMockDBHandler(mc)
	req := requesthandler.NewMockRequestHandler(mc)
	vr := variablehandler.NewVariableHandler(db, req)
	h := &activeflowHandler{db: db, reqHandler: req, variableHandler: vr}
	ctx := context.Background()

	// the store of the variables.
	stored := &variable.Variable{
		ID: smsTestActiveflowID,
		Variables: map[string]string{
			"voipbin.conversation_message.text": visitorPhone,
			"other_variable":                    "other-value-stays",
		},
	}
	db.EXPECT().VariableGet(gomock.Any(), smsTestActiveflowID).DoAndReturn(func(context.Context, uuid.UUID) (*variable.Variable, error) {
		res := &variable.Variable{ID: stored.ID, Variables: map[string]string{}}
		for k, v := range stored.Variables {
			res.Variables[k] = v
		}
		return res, nil
	}).AnyTimes()
	db.EXPECT().VariableUpdate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, v *variable.Variable) error {
		stored.Variables = v.Variables
		return nil
	}).AnyTimes()

	// emitLikeDB writes the two shared logs of db.go: the substituted action and the variables.
	emitLikeDB := func(act *action.Action) {
		v, err := vr.Get(ctx, smsTestActiveflowID)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		vr.SubstituteOption(ctx, act.Option, v)
		logrus.WithFields(logrus.Fields{
			"variable": v,
			"action":   act,
		}).Debugf("Substituted the action option. action_id: %s, action_type: %s", act.ID, act.Type)
		logrus.WithField("action", act).Debugf("Executing action handle. type: %s, action_id: %s", act.Type, act.ID)
	}

	// 1. issue: the number comes from the visitor message through the variable.
	issue := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{"phone_number": "${voipbin.conversation_message.text}"})
	emitLikeDB(&issue.CurrentAction)
	req.EXPECT().ConversationV1ConversationGet(gomock.Any(), smsTestConversationID).Return(smsTestConversation(), nil)
	db.EXPECT().VerificationReserve(gomock.Any(), gomock.Any()).Return(&verification.Reserved{Result: verification.ReserveOK}, nil)
	req.EXPECT().MessageV1MessageSendRedacted(gomock.Any(), uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).Return(&mmmessage.Message{}, nil)
	h.actionHandleSMSCodeIssue(ctx, issue)

	// 2. verify failure
	stored.Variables["voipbin.conversation_message.text"] = wrongCode
	verifyBad := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeVerify, map[string]any{"code": "${voipbin.conversation_message.text}"})
	emitLikeDB(&verifyBad.CurrentAction)
	db.EXPECT().VerificationVerify(gomock.Any(), smsTestConversationID, wrongCode, true, smsTestNow).
		Return(&verification.Verified{Result: verification.ResultMismatch, RemainingAttempts: 2}, nil)
	h.actionHandleSMSCodeVerify(ctx, verifyBad)

	// 3. verify success, then the next actions that print the verified number.
	stored.Variables["voipbin.conversation_message.text"] = visitorCode
	verifyOK := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeVerify, map[string]any{"code": "${voipbin.conversation_message.text}"})
	emitLikeDB(&verifyOK.CurrentAction)
	db.EXPECT().VerificationVerify(gomock.Any(), smsTestConversationID, visitorCode, true, smsTestNow).
		Return(&verification.Verified{Result: verification.ResultSuccess, PhoneNumber: fullPhone, ExpireAt: smsTestNow}, nil)
	h.actionHandleSMSCodeVerify(ctx, verifyOK)

	next := &action.Action{
		ID:     uuid.FromStringOrNil("aaaaaaaa-0000-11f0-8000-000000000009"),
		Type:   action.TypeSleep,
		Option: map[string]any{"text": "Your phone number ${verify.phone_number} is verified."},
	}
	emitLikeDB(next)

	// 4. the verified state of the conversation enters a new activeflow.
	db.EXPECT().VerificationStatusGet(gomock.Any(), smsTestConversationID, smsTestNow).
		Return(&verification.Status{State: verification.StateVerified, PhoneNumber: fullPhone, ExpireAt: smsTestNow}, nil)
	db.EXPECT().VariableCreate(gomock.Any(), gomock.Any()).Return(nil)
	created, err := h.variableCreate(ctx, smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeEmpty, nil), nil)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	logrus.WithField("variable", created).Debugf("Created a new variable. variable_id: %s", created.ID)

	// 5. the values in free text, as a log of any other path would print them.
	logrus.WithField("text", "sent code "+smsTestCode+" to "+fullPhone).Debugf("wrong try %s, typed %s", wrongCode, visitorCode)

	out := buf.String()
	if !strings.Contains(out, "Setting a variable.") || !strings.Contains(out, "Substituted the action option.") {
		t.Fatalf("Wrong match. expect: the debug logs of the shared paths are emitted, got: %s", out)
	}
	for _, s := range secrets {
		if strings.Contains(out, s) {
			t.Errorf("Wrong match. expect: %q is not in the logs, got: %s", s, out)
		}
	}
	if !strings.Contains(out, "other-value-stays") {
		t.Errorf("Wrong match. expect: the other variables are logged as before, got: %s", out)
	}
}

// Test_smsCode_freeTextIsNotRegistered checks that a visitor text that is not a phone number is
// not registered, so no other log is changed by it.
func Test_smsCode_freeTextIsNotRegistered(t *testing.T) {
	logredact.Reset()
	t.Cleanup(logredact.Reset)

	smsTestFixedRand(t)
	m := smsTestSetup(t)
	ctx := context.Background()

	af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{"phone_number": "Substituted the action option"})
	m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
	m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(nil)
	m.h.actionHandleSMSCodeIssue(ctx, af)

	buf := &bytes.Buffer{}
	l := logrus.New()
	l.SetOutput(buf)
	l.SetLevel(logrus.DebugLevel)
	l.AddHook(logredact.New())
	l.Debug("Substituted the action option. other customer")

	if !strings.Contains(buf.String(), "Substituted the action option") {
		t.Errorf("Wrong match. expect: an unrelated log is not changed, got: %s", buf.String())
	}
}

// Test_smsCode_registerPerPath checks each registration on its own: after only that step, the
// value that the step handles is redacted in a free text log.
func Test_smsCode_registerPerPath(t *testing.T) {
	const (
		rawPhone  = "+1 202 555 0123"
		fullPhone = "+12025550123"
	)

	redacted := func(t *testing.T, text string) string {
		t.Helper()
		buf := &bytes.Buffer{}
		l := logrus.New()
		l.SetOutput(buf)
		l.SetLevel(logrus.DebugLevel)
		l.AddHook(logredact.New())
		l.Debug(text)
		return buf.String()
	}

	tests := []struct {
		name   string
		run    func(m *smsTestMocks, ctx context.Context)
		secret []string
	}{
		{
			name: "issue only",
			run: func(m *smsTestMocks, ctx context.Context) {
				af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{"phone_number": rawPhone})
				m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
				m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).Return(&verification.Reserved{Result: verification.ReserveOK}, nil)
				m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).Return(&mmmessage.Message{}, nil)
				m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(nil)
				m.h.actionHandleSMSCodeIssue(ctx, af)
			},
			secret: []string{fullPhone, rawPhone, smsTestCode},
		},
		{
			name: "verify success only",
			run: func(m *smsTestMocks, ctx context.Context) {
				af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeVerify, map[string]any{"code": "987654"})
				m.db.EXPECT().VerificationVerify(ctx, smsTestConversationID, "987654", true, smsTestNow).
					Return(&verification.Verified{Result: verification.ResultSuccess, PhoneNumber: fullPhone, ExpireAt: smsTestNow}, nil)
				m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(nil)
				m.h.actionHandleSMSCodeVerify(ctx, af)
			},
			secret: []string{fullPhone, "987654"},
		},
		{
			name: "verified state of a new activeflow only",
			run: func(m *smsTestMocks, ctx context.Context) {
				af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeEmpty, nil)
				m.db.EXPECT().VerificationStatusGet(ctx, smsTestConversationID, smsTestNow).
					Return(&verification.Status{State: verification.StateVerified, PhoneNumber: fullPhone, ExpireAt: smsTestNow}, nil)
				m.h.applyVerificationVariables(ctx, af, map[string]string{})
			},
			secret: []string{fullPhone},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logredact.Reset()
			t.Cleanup(logredact.Reset)
			smsTestFixedRand(t)
			m := smsTestSetup(t)

			tt.run(m, context.Background())

			out := redacted(t, "free text: "+strings.Join(tt.secret, " | "))
			for _, s := range tt.secret {
				if strings.Contains(out, s) {
					t.Errorf("Wrong match. expect: %q is redacted after this step, got: %s", s, out)
				}
			}
		})
	}
}
