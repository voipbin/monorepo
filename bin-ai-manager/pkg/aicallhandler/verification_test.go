package aicallhandler

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	cmdtmf "monorepo/bin-call-manager/models/dtmf"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	fmvariable "monorepo/bin-flow-manager/models/variable"
	fmverification "monorepo/bin-flow-manager/models/verification"
	pmpipecatcall "monorepo/bin-pipecat-manager/models/pipecatcall"

	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/mcpserver"
	"monorepo/bin-ai-manager/models/message"
	"monorepo/bin-ai-manager/models/tool"
	"monorepo/bin-ai-manager/pkg/aihandler"
	"monorepo/bin-ai-manager/pkg/dbhandler"
	"monorepo/bin-ai-manager/pkg/messagehandler"
)

var (
	vrfCustomerID = uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	vrfReference  = uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	vrfAIID       = uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")
)

func vrfAIcall(referenceType aicall.ReferenceType, referenceID uuid.UUID) *aicall.AIcall {
	return &aicall.AIcall{
		Identity:       commonidentity.Identity{ID: uuid.FromStringOrNil("44444444-4444-4444-8444-444444444444"), CustomerID: vrfCustomerID},
		AssistanceType: aicall.AssistanceTypeAI,
		AssistanceID:   vrfAIID,
		ReferenceType:  referenceType,
		ReferenceID:    referenceID,
	}
}

func Test_mcpVerifiedVisitorMeta(t *testing.T) {
	phone := &fmverification.AIStatusResult{Verified: true, PhoneNumber: "+821012345678"}
	both := &fmverification.AIStatusResult{Verified: true, PhoneNumber: "+821012345678", Email: "a@example.com"}

	tests := []struct {
		name          string
		gated         bool
		referenceType aicall.ReferenceType
		referenceID   uuid.UUID
		expectType    fmverification.ReferenceType // empty: the store is not asked
		status        *fmverification.AIStatusResult
		statusErr     error

		expectOK   bool
		expectMeta map[string]any
	}{
		{name: "no gate", referenceType: aicall.ReferenceTypeContactCase, referenceID: vrfReference, expectOK: true},
		{
			name: "verified call", gated: true, referenceType: aicall.ReferenceTypeCall, referenceID: vrfReference,
			expectType: fmverification.ReferenceTypeCall, status: phone, expectOK: true,
			expectMeta: map[string]any{"voipbin.net/verified_visitor": map[string]string{"phone_number": "+821012345678"}},
		},
		{
			name: "verified conversation", gated: true, referenceType: aicall.ReferenceTypeConversation, referenceID: vrfReference,
			expectType: fmverification.ReferenceTypeConversation, status: both, expectOK: true,
			expectMeta: map[string]any{"voipbin.net/verified_visitor": map[string]string{"phone_number": "+821012345678", "email": "a@example.com"}},
		},
		{name: "not verified or expired", gated: true, referenceType: aicall.ReferenceTypeCall, referenceID: vrfReference, expectType: fmverification.ReferenceTypeCall, status: &fmverification.AIStatusResult{}},
		{name: "verified without a value", gated: true, referenceType: aicall.ReferenceTypeCall, referenceID: vrfReference, expectType: fmverification.ReferenceTypeCall, status: &fmverification.AIStatusResult{Verified: true}},
		{name: "read failure", gated: true, referenceType: aicall.ReferenceTypeCall, referenceID: vrfReference, expectType: fmverification.ReferenceTypeCall, statusErr: errors.New("down")},
		{name: "no verification route", gated: true, referenceType: aicall.ReferenceTypeCall, referenceID: vrfReference, expectType: fmverification.ReferenceTypeCall, statusErr: requesthandler.ErrNotFound},
		{name: "empty id", gated: true, referenceType: aicall.ReferenceTypeCall},
		{name: "contact case", gated: true, referenceType: aicall.ReferenceTypeContactCase, referenceID: vrfReference},
		{name: "task", gated: true, referenceType: aicall.ReferenceTypeTask, referenceID: vrfReference},
		{name: "none", gated: true, referenceType: aicall.ReferenceTypeNone, referenceID: vrfReference},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			req := requesthandler.NewMockRequestHandler(mc)
			h := &aicallHandler{reqHandler: req}
			if tt.expectType != "" {
				req.EXPECT().FlowV1VerificationStatusGet(gomock.Any(), vrfCustomerID, tt.expectType, vrfReference).Return(tt.status, tt.statusErr)
			}

			meta, ok := h.mcpVerifiedVisitorMeta(context.Background(), vrfAIcall(tt.referenceType, tt.referenceID), &mcpserver.McpServer{RequireVerifiedVisitor: tt.gated})
			if ok != tt.expectOK || !reflect.DeepEqual(meta, tt.expectMeta) {
				t.Errorf("got: %v, %v, expected: %v, %v", meta, ok, tt.expectMeta, tt.expectOK)
			}
		})
	}
}

func Test_toolHandleRequestVerification(t *testing.T) {
	tests := []struct {
		name          string
		aiType        ai.Type
		toolNames     []tool.ToolName
		referenceType aicall.ReferenceType
		arguments     string
		startErr      error
		expectStart   bool

		expectResult  string
		expectMessage string
	}{
		{
			name: "named tool", toolNames: []tool.ToolName{tool.ToolNameRequestVerification}, referenceType: aicall.ReferenceTypeCall,
			arguments: `{"method":"sms","phone_number":"+15551234567","code":"000000"}`, expectStart: true,
			expectResult: "success", expectMessage: "code_required",
		},
		{
			name: "all includes it", toolNames: []tool.ToolName{tool.ToolNameAll}, referenceType: aicall.ReferenceTypeCall,
			arguments: `{"method":"sms"}`, expectStart: true, expectResult: "success", expectMessage: "code_required",
		},
		{
			name: "insight all", aiType: ai.TypeInsight, toolNames: []tool.ToolName{tool.ToolNameAll}, referenceType: aicall.ReferenceTypeCall,
			arguments: `{"method":"sms"}`, expectResult: "failed", expectMessage: "not enabled",
		},
		{
			name: "insight named", aiType: ai.TypeInsight, toolNames: []tool.ToolName{tool.ToolNameRequestVerification}, referenceType: aicall.ReferenceTypeCall,
			arguments: `{"method":"sms"}`, expectResult: "failed", expectMessage: "not enabled",
		},
		{
			name: "other tools only", toolNames: []tool.ToolName{tool.ToolNameSendEmail}, referenceType: aicall.ReferenceTypeCall,
			arguments: `{"method":"sms"}`, expectResult: "failed", expectMessage: "not enabled",
		},
		{
			name: "all and the name", toolNames: []tool.ToolName{tool.ToolNameAll, tool.ToolNameRequestVerification}, referenceType: aicall.ReferenceTypeCall,
			arguments: `{"method":"sms"}`, expectStart: true, expectResult: "success", expectMessage: "code_required",
		},
		{
			name: "contact case", toolNames: []tool.ToolName{tool.ToolNameRequestVerification}, referenceType: aicall.ReferenceTypeContactCase,
			arguments: `{"method":"sms"}`, expectResult: "success", expectMessage: "not_supported",
		},
		{
			name: "broken arguments", toolNames: []tool.ToolName{tool.ToolNameRequestVerification}, referenceType: aicall.ReferenceTypeCall,
			arguments: `{`, expectResult: "failed", expectMessage: "arguments",
		},
		{
			name: "start failure", toolNames: []tool.ToolName{tool.ToolNameRequestVerification}, referenceType: aicall.ReferenceTypeCall,
			arguments: `{"method":"sms"}`, expectStart: true, startErr: errors.New("down"), expectResult: "failed", expectMessage: "could not start",
		},
		{
			name: "no verification route", toolNames: []tool.ToolName{tool.ToolNameRequestVerification}, referenceType: aicall.ReferenceTypeCall,
			arguments: `{"method":"sms"}`, expectStart: true, startErr: requesthandler.ErrNotFound, expectResult: "failed", expectMessage: "could not start",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			req := requesthandler.NewMockRequestHandler(mc)
			aiH := aihandler.NewMockAIHandler(mc)
			h := &aicallHandler{reqHandler: req, aiHandler: aiH}
			aiType := tt.aiType
			if aiType == ai.TypeNone {
				aiType = ai.TypeNormal
			}
			aiH.EXPECT().Get(gomock.Any(), vrfAIID).Return(&ai.AI{Type: aiType, ToolNames: tt.toolNames}, nil)
			c := vrfAIcall(tt.referenceType, vrfReference)
			if tt.expectStart {
				req.EXPECT().FlowV1VerificationStart(gomock.Any(), vrfCustomerID, fmverification.ReferenceTypeCall, vrfReference, c.ActiveflowID, fmverification.MethodSMS).
					Return(&fmverification.AIResult{Status: fmverification.AIStatusCodeRequired, Target: "+82********78"}, tt.startErr)
			}

			res := h.toolHandleRequestVerification(context.Background(), c, &message.ToolCall{ID: "t1", Function: message.FunctionCall{Arguments: tt.arguments}})
			if res.Result != tt.expectResult || !strings.Contains(res.Message, tt.expectMessage) {
				t.Errorf("got: %s, %s", res.Result, res.Message)
			}
		})
	}
}

func Test_toolHandleSetVariables_verificationKey(t *testing.T) {
	mc := gomock.NewController(t)
	h := &aicallHandler{reqHandler: requesthandler.NewMockRequestHandler(mc)} // no write is expected
	c := vrfAIcall(aicall.ReferenceTypeCall, vrfReference)
	c.ActiveflowID = vrfReference

	for _, key := range []string{"verify.state", " Verify.phone_number"} {
		res := h.toolHandleSetVariables(context.Background(), c, &message.ToolCall{Function: message.FunctionCall{Arguments: `{"variables":{"` + key + `":"verified"}}`}})
		if res.Result != "failed" {
			t.Errorf("%q: %s", key, res.Result)
		}
	}
}

// A flow-manager without the verification route, during a deploy, has no verification: the message is handled as
// before.
func Test_startReferenceTypeConversation_noVerificationRoute(t *testing.T) {
	mc := gomock.NewController(t)
	req := requesthandler.NewMockRequestHandler(mc)
	h := &aicallHandler{reqHandler: req}
	a := &ai.AI{Identity: commonidentity.Identity{CustomerID: vrfCustomerID}, ToolNames: []tool.ToolName{tool.ToolNameRequestVerification}}

	gomock.InOrder(
		req.EXPECT().FlowV1VerificationInput(gomock.Any(), vrfCustomerID, vrfReference, vrfAIID).Return(nil, requesthandler.ErrNotFound),
		// the next step of the normal message: it stops the test here.
		req.EXPECT().FlowV1VariableGet(gomock.Any(), vrfAIID).Return(nil, errors.New("stop")),
	)
	_, err := h.startReferenceTypeConversation(context.Background(), uuid.Nil, a, aicall.AssistanceTypeAI, vrfAIID, vrfAIID, vrfReference, nil, uuid.Nil)
	if err == nil || !strings.Contains(err.Error(), "stop") {
		t.Errorf("expected the message to be handled, got: %v", err)
	}
}

// The verification reads the message before anything else, and the AI is not run when it fails.
func Test_startReferenceTypeConversation_verificationFailure(t *testing.T) {
	mc := gomock.NewController(t)
	req := requesthandler.NewMockRequestHandler(mc)
	h := &aicallHandler{reqHandler: req} // no other handler: nothing may be read or changed
	a := &ai.AI{Identity: commonidentity.Identity{CustomerID: vrfCustomerID}, ToolNames: []tool.ToolName{tool.ToolNameRequestVerification}}

	req.EXPECT().FlowV1VerificationInput(gomock.Any(), vrfCustomerID, vrfReference, vrfAIID).Return(nil, errors.New("down"))
	res, err := h.startReferenceTypeConversation(context.Background(), uuid.Nil, a, aicall.AssistanceTypeAI, vrfAIID, vrfAIID, vrfReference, nil, uuid.Nil)
	if err == nil || res != nil {
		t.Fatalf("expected an error, got: %v", res)
	}

	// the order: the input step, then the variables.
	gomock.InOrder(
		req.EXPECT().FlowV1VerificationInput(gomock.Any(), vrfCustomerID, vrfReference, vrfAIID).Return(&fmverification.AIResult{Consumed: true}, nil),
		req.EXPECT().FlowV1VariableGet(gomock.Any(), vrfAIID).Return(&fmvariable.Variable{}, nil),
	)
	if _, err := h.startReferenceTypeConversation(context.Background(), uuid.Nil, a, aicall.AssistanceTypeAI, vrfAIID, vrfAIID, vrfReference, nil, uuid.Nil); err == nil {
		t.Errorf("expected an error")
	}
}

// Only a normal AI that has the tool, by its name or by "all", passes a message of a conversation to the
// verification.
func Test_startReferenceTypeConversation_verificationTools(t *testing.T) {
	name := tool.ToolNameRequestVerification
	tests := []struct {
		name        string
		aiType      ai.Type
		toolNames   []tool.ToolName
		expectInput bool
	}{
		{"all", ai.TypeNormal, []tool.ToolName{tool.ToolNameAll}, true},
		{"all and the name", ai.TypeNormal, []tool.ToolName{tool.ToolNameAll, name}, true},
		{"named", ai.TypeNormal, []tool.ToolName{name}, true},
		{"other tools only", ai.TypeNormal, []tool.ToolName{tool.ToolNameSendEmail}, false},
		{"insight all", ai.TypeInsight, []tool.ToolName{tool.ToolNameAll}, false},
		{"insight named", ai.TypeInsight, []tool.ToolName{name}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			req := requesthandler.NewMockRequestHandler(mc)
			h := &aicallHandler{reqHandler: req}
			a := &ai.AI{Identity: commonidentity.Identity{CustomerID: vrfCustomerID}, Type: tt.aiType, ToolNames: tt.toolNames}

			// the variables are read after the input step: the error stops the test there.
			variables := req.EXPECT().FlowV1VariableGet(gomock.Any(), vrfAIID).Return(nil, errors.New("stop"))
			if tt.expectInput {
				variables.After(req.EXPECT().FlowV1VerificationInput(gomock.Any(), vrfCustomerID, vrfReference, vrfAIID).Return(&fmverification.AIResult{}, nil))
			}
			_, err := h.startReferenceTypeConversation(context.Background(), uuid.Nil, a, aicall.AssistanceTypeAI, vrfAIID, vrfAIID, vrfReference, nil, uuid.Nil)
			if err == nil || !strings.Contains(err.Error(), "stop") {
				t.Errorf("expected the variables to be read, got: %v", err)
			}
		})
	}
}

func Test_verificationNotice(t *testing.T) {
	got := verificationNotice(&fmverification.AIResult{
		Status: fmverification.AIStatusCodeRequired, Reason: "mismatch", Target: "+82********78", RemainingAttempts: 2, Message: "it is [removed]",
	})
	expect := "type: VERIFICATION_EVENT\nstatus: code_required\nreason: mismatch\ntarget: +82********78\nremaining_attempts: 2\nmessage: it is [removed]\n"
	if got != expect {
		t.Errorf("got: %q", got)
	}
}

// A key of a verification never reaches the AI. Without the field the key goes to the AI as before.
func Test_EventCMDTMFReceived_verification(t *testing.T) {
	tests := []struct {
		name         string
		verification *fmverification.AIResult
		expectSend   string
	}{
		{name: "consumed without an outcome", verification: &fmverification.AIResult{Consumed: true}},
		{name: "outcome", verification: &fmverification.AIResult{Consumed: true, Status: fmverification.AIStatusVerified}, expectSend: "type: VERIFICATION_EVENT\nstatus: verified\n"},
		{name: "normal key", expectSend: "type: DTMF_EVENT\ndigit: 7\nduration: 100\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newDTMFFixture(t)
			if tt.expectSend != "" {
				f.expectSend(tt.expectSend)
			} else {
				f.expectLookup()
			}
			f.h.EventCMDTMFReceived(context.Background(), &cmdtmf.DTMF{CallID: vrfReference, Digit: "7", Duration: 100, Verification: tt.verification})
		})
	}
}

type dtmfFixture struct {
	h       *aicallHandler
	db      *dbhandler.MockDBHandler
	req     *requesthandler.MockRequestHandler
	message *messagehandler.MockMessageHandler
	aicall  *aicall.AIcall
}

func newDTMFFixture(t *testing.T) *dtmfFixture {
	t.Helper()
	mc := gomock.NewController(t)
	f := &dtmfFixture{
		db:      dbhandler.NewMockDBHandler(mc),
		req:     requesthandler.NewMockRequestHandler(mc),
		message: messagehandler.NewMockMessageHandler(mc),
		aicall:  &aicall.AIcall{Status: aicall.StatusProgressing, PipecatcallID: vrfAIID},
	}
	f.h = &aicallHandler{db: f.db, reqHandler: f.req, messageHandler: f.message}

	return f
}

func (f *dtmfFixture) expectLookup() {
	f.db.EXPECT().AIcallGetByReferenceID(gomock.Any(), vrfReference).Return(f.aicall, nil)
}

func (f *dtmfFixture) expectSend(text string) {
	f.expectLookup()
	f.req.EXPECT().PipecatV1PipecatcallGet(gomock.Any(), vrfAIID).Return(&pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: vrfAIID}, HostID: "host"}, nil)
	f.message.EXPECT().Create(gomock.Any(), uuid.Nil, gomock.Any(), gomock.Any(), gomock.Any(), message.DirectionOutgoing, message.RoleUser, text, nil, "", gomock.Any()).Return(&message.Message{}, nil)
	f.req.EXPECT().PipecatV1Ping(gomock.Any(), "host").Return(nil)
	f.req.EXPECT().PipecatV1MessageSend(gomock.Any(), "host", vrfAIID, gomock.Any(), text, true, true).Return(nil, nil)
}
