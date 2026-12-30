package activeflowhandler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	mmmessage "monorepo/bin-message-manager/models/message"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/logredact"
	"monorepo/bin-flow-manager/pkg/stackmaphandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

func Test_smsCodeBuildBody_message(t *testing.T) {
	const code = "654321"

	tests := []struct {
		name    string
		message string
		expect  string
	}{
		{"empty message sends the code only", "", code},
		{"white space only sends the code only", " \t\r\n ", code},
		{"one placeholder", "Your code is ${verify.code}.", "Your code is 654321."},
		{"placeholder only", "${verify.code}", code},
		{"several placeholders", "${verify.code} / ${verify.code} / ${verify.code}", "654321 / 654321 / 654321"},
		{"no placeholder, the code is added to the end", "Your code is", "Your code is 654321"},
		{"trailing white space of the message is replaced by one space", "Your code is \n\n", "Your code is 654321"},
		{"Korean message with the placeholder", "인증번호는 ${verify.code}입니다.", "인증번호는 654321입니다."},
		{"Korean message without the placeholder", "인증번호는", "인증번호는 654321"},
		{"upper case is not the placeholder", "code ${VERIFY.CODE}", "code ${VERIFY.CODE} 654321"},
		{"mixed case is not the placeholder", "code ${Verify.code}", "code ${Verify.code} 654321"},
		{"space inside is not the placeholder", "code ${ verify.code }", "code ${ verify.code } 654321"},
		{"unclosed is not the placeholder", "code ${verify.code", "code ${verify.code 654321"},
		{"another token is not substituted again", "code ${voipbin.x} ${verify.code}", "code ${voipbin.x} 654321"},
		{"nested token", "${a${verify.code}}", "${a654321}"},
		{"the code is not substituted again", "${verify.code}${verify.code}", "654321654321"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := smsCodeBuildBody(tt.message, code)
			if got != tt.expect {
				t.Errorf("Wrong match.\nexpect: %q\ngot: %q", tt.expect, got)
			}
		})
	}
}

func Test_smsCodeBodyLength(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		expect int
	}{
		{"empty", "", 0},
		{"ascii", "abc", 3},
		{"Korean is one unit", "인증번호", 4},
		{"emoji is two units", "a😀", 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := smsCodeBodyLength(tt.body); got != tt.expect {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expect, got)
			}
		})
	}
}

// The limit is on the sent text: exactly 300 units pass, 301 are refused before the counters are used.
func Test_actionHandleSMSCodeIssue_length(t *testing.T) {
	tests := []struct {
		name         string
		message      string
		expectSent   bool
		expectLength int
	}{
		{"without the placeholder, 293 characters and the code are 300", strings.Repeat("a", 293), true, 300},
		{"without the placeholder, 294 characters are too long", strings.Repeat("a", 294), false, 0},
		{"with the placeholder, the replaced text is 300", strings.Repeat("a", 294) + "${verify.code}", true, 300},
		{"with the placeholder, 301", strings.Repeat("a", 295) + "${verify.code}", false, 0},
		{"emoji count twice", strings.Repeat("😀", 147) + "${verify.code}", true, 300},
		{"emoji count twice, 301", strings.Repeat("😀", 147) + "a${verify.code}", false, 0},
		{"Korean count once", strings.Repeat("가", 294) + "${verify.code}", true, 300},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			smsTestFixedRand(t)
			m := smsTestSetup(t)
			ctx := context.Background()
			af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{
				"phone_number": "+15550100001",
				"message":      tt.message,
			})

			m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)

			if tt.expectSent {
				m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).Return(&verification.Reserved{Result: verification.ReserveOK}, nil)
				m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).DoAndReturn(
					func(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ *commonaddress.Address, _ []commonaddress.Address, text string) (*mmmessage.Message, error) {
						if n := smsCodeBodyLength(text); n != tt.expectLength {
							t.Errorf("Wrong match. expect length: %d, got: %d", tt.expectLength, n)
						}
						return &mmmessage.Message{}, nil
					})
				m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(nil)
			} else {
				// no reserve and no send: the counters are not used and nothing is stored.
				m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, map[string]string{
					verification.VariableIssueResult: "failed",
					verification.VariableIssueReason: "message_too_long",
					verification.VariableSenderNote:  "",
				}).Return(nil)
			}

			m.h.actionHandleSMSCodeIssue(ctx, af)
		})
	}
}

// A message that holds a text that looks like an instruction is the text of the customer: it is sent as
// it is, and a token other than the placeholder is not substituted again by the handler.
func Test_actionHandleSMSCodeIssue_messageTextAndTokens(t *testing.T) {
	smsTestFixedRand(t)
	m := smsTestSetup(t)
	ctx := context.Background()

	// the option as the general substitution leaves it: the unknown token of the visitor value stays as text.
	af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{
		"phone_number": "+15550100001",
		"message":      "visitor typed ${voipbin.x} and ${verify.code}",
	})

	m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
	m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).Return(&verification.Reserved{Result: verification.ReserveOK}, nil)
	m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, nil, gomock.Any(), "visitor typed ${voipbin.x} and 123456").Return(&mmmessage.Message{}, nil)
	m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(nil)

	m.h.actionHandleSMSCodeIssue(ctx, af)

	// the handler does not write the body to the option.
	if got := af.CurrentAction.Option["message"]; got != "visitor typed ${voipbin.x} and ${verify.code}" {
		t.Errorf("Wrong match. the option was changed: %v", got)
	}
}

func Test_actionHandleSMSCodeIssue_messageNotAString(t *testing.T) {
	smsTestFixedRand(t)
	m := smsTestSetup(t)
	ctx := context.Background()
	af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{
		"phone_number": "+15550100001",
		"message":      12345.0,
	})

	m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, map[string]string{
		verification.VariableIssueResult: "failed",
		verification.VariableIssueReason: "internal",
		verification.VariableSenderNote:  "",
	}).Return(nil)

	m.h.actionHandleSMSCodeIssue(ctx, af)
}

// substituteActionOption tests use the real variable handler: the mock does not change the option.

func smsTestRealVariableHandler(t *testing.T, vars map[string]string) (*activeflowHandler, *variable.Variable) {
	t.Helper()

	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	db := dbhandler.NewMockDBHandler(mc)
	req := requesthandler.NewMockRequestHandler(mc)
	vr := variablehandler.NewVariableHandler(db, req)

	return &activeflowHandler{db: db, reqHandler: req, variableHandler: vr}, &variable.Variable{ID: smsTestActiveflowID, Variables: vars}
}

func Test_substituteActionOption(t *testing.T) {
	tests := []struct {
		name string
		typ  action.Type
		opt  map[string]any
		vars map[string]string

		expectOpt  map[string]any
		expectVars map[string]string
	}{
		{
			name:       "sms_code_issue keeps the placeholder and substitutes the other tokens",
			typ:        action.TypeSMSCodeIssue,
			opt:        map[string]any{"phone_number": "${p}", "message": "${shop}: code ${verify.code} ${verify.code} ${none}."},
			vars:       map[string]string{"p": "+15550100001", "shop": "Shop"},
			expectOpt:  map[string]any{"phone_number": "+15550100001", "message": "Shop: code ${verify.code} ${verify.code} ."},
			expectVars: map[string]string{"p": "+15550100001", "shop": "Shop"},
		},
		{
			name:       "an injected verify.code variable is not used and is not changed",
			typ:        action.TypeSMSCodeIssue,
			opt:        map[string]any{"message": "code ${verify.code}"},
			vars:       map[string]string{"verify.code": "999999"},
			expectOpt:  map[string]any{"message": "code ${verify.code}"},
			expectVars: map[string]string{"verify.code": "999999"},
		},
		{
			name:       "the other keys of sms_code_issue get no placeholder",
			typ:        action.TypeSMSCodeIssue,
			opt:        map[string]any{"phone_number": "${verify.code}", "message": "m"},
			vars:       map[string]string{},
			expectOpt:  map[string]any{"phone_number": "", "message": "m"},
			expectVars: map[string]string{},
		},
		{
			name:       "case and space variants are the general substitution (empty)",
			typ:        action.TypeSMSCodeIssue,
			opt:        map[string]any{"message": "a${VERIFY.CODE}b${ verify.code }c${Verify.Code}d"},
			vars:       map[string]string{},
			expectOpt:  map[string]any{"message": "abcd"},
			expectVars: map[string]string{},
		},
		{
			name:       "a nested token is consumed by the outer token of the general substitution",
			typ:        action.TypeSMSCodeIssue,
			opt:        map[string]any{"message": "${a${verify.code}}"},
			vars:       map[string]string{},
			expectOpt:  map[string]any{"message": "}"},
			expectVars: map[string]string{},
		},
		{
			name:       "another action type: verify.code is an empty string as before",
			typ:        action.TypeSleep,
			opt:        map[string]any{"message": "code ${verify.code}"},
			vars:       map[string]string{},
			expectOpt:  map[string]any{"message": "code "},
			expectVars: map[string]string{},
		},
		{
			name:       "another action type: an existing variable of the same name is used as before",
			typ:        action.TypeSleep,
			opt:        map[string]any{"message": "code ${verify.code}"},
			vars:       map[string]string{"verify.code": "flowvalue"},
			expectOpt:  map[string]any{"message": "code flowvalue"},
			expectVars: map[string]string{"verify.code": "flowvalue"},
		},
		{
			name:       "sms_code_issue without a message",
			typ:        action.TypeSMSCodeIssue,
			opt:        map[string]any{"phone_number": "${p}"},
			vars:       map[string]string{"p": "+15550100001"},
			expectOpt:  map[string]any{"phone_number": "+15550100001"},
			expectVars: map[string]string{"p": "+15550100001"},
		},
		{
			name:       "a message that is not a string is left to the general substitution",
			typ:        action.TypeSMSCodeIssue,
			opt:        map[string]any{"message": 12.0},
			vars:       map[string]string{},
			expectOpt:  map[string]any{"message": 12.0},
			expectVars: map[string]string{},
		},
		{
			name:       "sms_code_verify is not special",
			typ:        action.TypeSMSCodeVerify,
			opt:        map[string]any{"code": "${verify.code}"},
			vars:       map[string]string{},
			expectOpt:  map[string]any{"code": ""},
			expectVars: map[string]string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, v := smsTestRealVariableHandler(t, tt.vars)
			act := &action.Action{Type: tt.typ, Option: tt.opt}

			h.substituteActionOption(context.Background(), act, v)

			if fmt.Sprint(act.Option) != fmt.Sprint(tt.expectOpt) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectOpt, act.Option)
			}
			if fmt.Sprint(v.Variables) != fmt.Sprint(tt.expectVars) {
				t.Errorf("Wrong match. the variables were changed.\nexpect: %v\ngot: %v", tt.expectVars, v.Variables)
			}
		})
	}
}

func smsTestCloneActiveflow(t *testing.T, af *activeflow.Activeflow) *activeflow.Activeflow {
	t.Helper()

	tmp, err := json.Marshal(af)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	res := &activeflow.Activeflow{}
	if errUnmarshal := json.Unmarshal(tmp, res); errUnmarshal != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errUnmarshal)
	}

	return res
}

// Test_smsCodeIssue_codeStaysInTheHandler runs the real updateNextAction (the substitution, the stored
// action, the webhook and the debug logs of the service, with the log hook) and then the handler on the
// stored action. The code must be in the sent text only: not in the option, the stored fields, the
// webhook, the returned activeflow, the variables and the log output.
func Test_smsCodeIssue_codeStaysInTheHandler(t *testing.T) {
	const (
		visitorPhone = "+15550100001"
		shopValue    = "ACME-SHOP-VALUE"
		injected     = "999999"
	)

	// the standard logger as flow-manager runs it: debug level and the hook.
	std := logrus.StandardLogger()
	oldHooks := std.ReplaceHooks(make(logrus.LevelHooks))
	oldLevel, oldOut, oldFormatter := std.GetLevel(), std.Out, std.Formatter
	logs := &bytes.Buffer{}
	std.SetOutput(logs)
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
	notify := notifyhandler.NewMockNotifyHandler(mc)
	vr := variablehandler.NewVariableHandler(db, req)
	h := &activeflowHandler{
		db:              db,
		reqHandler:      req,
		notifyHandler:   notify,
		variableHandler: vr,
		stackmapHandler: stackmaphandler.NewStackmapHandler(),
	}
	ctx := context.Background()

	prevID := uuid.FromStringOrNil("aaaaaaaa-0000-11f0-8000-000000000010")
	nextID := uuid.FromStringOrNil("aaaaaaaa-0000-11f0-8000-000000000011")
	const template = "${shop} 인증번호 ${verify.code}입니다. ${shop}"

	stored := &activeflow.Activeflow{
		Identity:       commonidentity.Identity{ID: smsTestActiveflowID, CustomerID: smsTestCustomerID},
		Status:         activeflow.StatusRunning,
		ReferenceType:  activeflow.ReferenceTypeConversation,
		ReferenceID:    smsTestConversationID,
		CurrentStackID: stack.IDMain,
		CurrentAction:  action.Action{ID: prevID, Type: action.TypeSleep},
		StackMap: map[uuid.UUID]*stack.Stack{
			stack.IDMain: {
				ID: stack.IDMain,
				Actions: []action.Action{
					{ID: prevID, Type: action.TypeSleep},
					{ID: nextID, Type: action.TypeSMSCodeIssue, Option: map[string]any{
						"phone_number": "${voipbin.conversation_message.text}",
						"message":      template,
					}},
				},
			},
		},
	}

	// the cache returns a new object at every call, like the real db handler.
	db.EXPECT().ActiveflowGetWithLock(gomock.Any(), smsTestActiveflowID).DoAndReturn(func(context.Context, uuid.UUID) (*activeflow.Activeflow, error) {
		return smsTestCloneActiveflow(t, stored), nil
	})
	db.EXPECT().ActiveflowReleaseLock(gomock.Any(), smsTestActiveflowID).Return(nil)
	db.EXPECT().ActiveflowGet(gomock.Any(), smsTestActiveflowID).DoAndReturn(func(context.Context, uuid.UUID) (*activeflow.Activeflow, error) {
		return smsTestCloneActiveflow(t, stored), nil
	}).AnyTimes()

	// the variables, with a code variable that was injected from outside.
	vars := map[string]string{
		"voipbin.conversation_message.text": visitorPhone,
		"shop":                              shopValue,
		"verify.code":                       injected,
	}
	db.EXPECT().VariableGet(gomock.Any(), smsTestActiveflowID).DoAndReturn(func(context.Context, uuid.UUID) (*variable.Variable, error) {
		cp := map[string]string{}
		for k, v := range vars {
			cp[k] = v
		}
		return &variable.Variable{ID: smsTestActiveflowID, Variables: cp}, nil
	}).AnyTimes()
	var setVars []map[string]string
	db.EXPECT().VariableUpdate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, v *variable.Variable) error {
		setVars = append(setVars, v.Variables)
		vars = v.Variables
		return nil
	}).AnyTimes()

	var savedFields map[activeflow.Field]any
	db.EXPECT().ActiveflowUpdate(gomock.Any(), smsTestActiveflowID, gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID, fields map[activeflow.Field]any) error {
		savedFields = fields
		if v, ok := fields[activeflow.FieldCurrentAction].(action.Action); ok {
			stored.CurrentAction = v
		}
		if v, ok := fields[activeflow.FieldExecutedActions].([]action.Action); ok {
			stored.ExecutedActions = v
		}
		if v, ok := fields[activeflow.FieldStackMap].(map[uuid.UUID]*stack.Stack); ok {
			stored.StackMap = v
		}
		return nil
	})

	var webhooks []string
	notify.EXPECT().PublishWebhookEvent(gomock.Any(), smsTestCustomerID, activeflow.EventTypeActiveflowUpdated, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, _ string, data any) {
			tmp, _ := json.Marshal(data)
			webhooks = append(webhooks, string(tmp))
		})

	res, err := h.updateNextAction(ctx, smsTestActiveflowID, prevID)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the stored action has the placeholder and the substituted text, and the saved stack map keeps the original.
	wantOpt := shopValue + " 인증번호 ${verify.code}입니다. " + shopValue
	if got := res.CurrentAction.Option["message"]; got != wantOpt {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v", wantOpt, got)
	}
	orig := stored.StackMap[stack.IDMain].Actions[1].Option["message"]
	if orig != template {
		t.Errorf("Wrong match. the saved stack map was changed.\nexpect: %v\ngot: %v", template, orig)
	}

	// the handler runs on the stored action.
	sent := ""
	req.EXPECT().ConversationV1ConversationGet(gomock.Any(), smsTestConversationID).Return(smsTestConversation(), nil)
	db.EXPECT().VerificationReserve(gomock.Any(), gomock.Any()).Return(&verification.Reserved{Result: verification.ReserveOK}, nil)
	req.EXPECT().MessageV1MessageSendRedacted(gomock.Any(), uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ *commonaddress.Address, dst []commonaddress.Address, text string) (*mmmessage.Message, error) {
			sent = text
			if len(dst) != 1 || dst[0].Target != "+15550100001" {
				t.Errorf("Wrong match. destination: %v", dst)
			}
			return &mmmessage.Message{}, nil
		})
	h.actionHandleSMSCodeIssue(ctx, res)

	if want := shopValue + " 인증번호 " + smsTestCode + "입니다. " + shopValue; sent != want {
		t.Errorf("Wrong match.\nexpect: %q\ngot: %q", want, sent)
	}
	if strings.Contains(sent, injected) {
		t.Errorf("Wrong match. the injected variable was used: %q", sent)
	}

	// the code is nowhere else.
	if got := res.CurrentAction.Option["message"]; got != wantOpt {
		t.Errorf("Wrong match. the handler changed the option: %v", got)
	}
	outputs := map[string]string{"logs": logs.String()}
	for i, w := range webhooks {
		outputs[fmt.Sprintf("webhook %d", i)] = w
	}
	for k, v := range savedFields {
		tmp, _ := json.Marshal(v)
		outputs["saved "+string(k)] = string(tmp)
	}
	tmp, _ := json.Marshal(res)
	outputs["returned activeflow"] = string(tmp)
	for i, v := range setVars {
		tmp, _ := json.Marshal(v)
		outputs[fmt.Sprintf("variables %d", i)] = string(tmp)
	}
	for name, out := range outputs {
		if strings.Contains(out, smsTestCode) {
			t.Errorf("Wrong match. the code is in: %s", name)
		}
	}

	// the shared debug logs were written, and they do not have the substituted message or the number.
	if !strings.Contains(logs.String(), "Substituted the action option") {
		t.Errorf("Wrong match. expect: the debug log of the substituted option")
	}
	// the message option is masked as a whole (the variable map of the same log has the other values).
	for _, secret := range []string{"인증번호", visitorPhone, "15550100001"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("Wrong match. the log has %q", secret)
		}
	}
}

// The error of the send is logged by the handler. It has the shape of the request handler error (the
// text of the request wrapped); the text of the message must not be in the log even when the error
// carries it.
func Test_actionHandleSMSCodeIssue_sendErrorLogHasNoBody(t *testing.T) {
	std := logrus.StandardLogger()
	oldHooks := std.ReplaceHooks(make(logrus.LevelHooks))
	oldLevel, oldOut, oldFormatter := std.GetLevel(), std.Out, std.Formatter
	logs := &bytes.Buffer{}
	std.SetOutput(logs)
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
	m := smsTestSetup(t)
	ctx := context.Background()
	af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{
		"phone_number": "+15550100001",
		"message":      "인증번호${verify.code}입니다",
	})

	m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
	m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).Return(&verification.Reserved{Result: verification.ReserveOK}, nil)
	m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ *commonaddress.Address, _ []commonaddress.Address, text string) (*mmmessage.Message, error) {
			// a wrapped error that holds the text, the worst case.
			return nil, fmt.Errorf("could not send the request. data: %s: %w", text, requesthandler.ErrBadRequest)
		})
	m.db.EXPECT().VerificationCancel(ctx, gomock.Any(), false).Return(true, nil)
	m.db.EXPECT().VerificationStatusGet(ctx, smsTestConversationID, smsTestNow).Return(&verification.Status{State: verification.StateNone}, nil)
	m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(nil)

	m.h.actionHandleSMSCodeIssue(ctx, af)

	if strings.Contains(logs.String(), smsTestCode) {
		t.Errorf("Wrong match. the code is in the log: %s", logs.String())
	}
}
