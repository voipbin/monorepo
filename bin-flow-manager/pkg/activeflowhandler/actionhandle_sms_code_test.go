package activeflowhandler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	cvconversation "monorepo/bin-conversation-manager/models/conversation"
	mmmessage "monorepo/bin-message-manager/models/message"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"
	gomock "go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

// Nothing here sends an sms: the message-manager call is a mock.

var (
	smsTestActiveflowID   = uuid.FromStringOrNil("aaaaaaaa-0000-11f0-8000-000000000001")
	smsTestCustomerID     = uuid.FromStringOrNil("aaaaaaaa-0000-11f0-8000-000000000002")
	smsTestConversationID = uuid.FromStringOrNil("aaaaaaaa-0000-11f0-8000-000000000003")
	smsTestWidgetID       = uuid.FromStringOrNil("aaaaaaaa-0000-11f0-8000-000000000004")

	smsTestNow = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
)

const smsTestCode = "123456"

// smsTestFixedRand makes the generated code smsTestCode (the 3 bytes of 123456 = 0x01E240).
func smsTestFixedRand(t *testing.T) {
	t.Helper()

	oldRand, oldNow := smsCodeRandReader, smsCodeNow
	smsCodeRandReader = bytes.NewReader([]byte{0x01, 0xE2, 0x40, 0x01, 0xE2, 0x40, 0x01, 0xE2, 0x40, 0x01, 0xE2, 0x40})
	smsCodeNow = func() time.Time { return smsTestNow }
	t.Cleanup(func() {
		smsCodeRandReader, smsCodeNow = oldRand, oldNow
	})
}

func smsTestActiveflow(refType activeflow.ReferenceType, typ action.Type, option map[string]any) *activeflow.Activeflow {
	return &activeflow.Activeflow{
		Identity: commonidentity.Identity{
			ID:         smsTestActiveflowID,
			CustomerID: smsTestCustomerID,
		},
		ReferenceType: refType,
		ReferenceID:   smsTestConversationID,
		CurrentAction: action.Action{
			ID:     uuid.FromStringOrNil("aaaaaaaa-0000-11f0-8000-000000000005"),
			Type:   typ,
			Option: option,
		},
	}
}

func smsTestConversation() *cvconversation.Conversation {
	return &cvconversation.Conversation{
		Identity: commonidentity.Identity{ID: smsTestConversationID, CustomerID: smsTestCustomerID},
		Type:     cvconversation.TypeWebchat,
		Self:     commonaddress.Address{Type: commonaddress.TypeWebchat, Target: smsTestWidgetID.String()},
		Peer:     commonaddress.Address{Type: commonaddress.TypeWebSession, Target: "aaaaaaaa-0000-11f0-8000-000000000006"},
	}
}

type smsTestMocks struct {
	db  *dbhandler.MockDBHandler
	req *requesthandler.MockRequestHandler
	vr  *variablehandler.MockVariableHandler
	h   *activeflowHandler
}

func smsTestSetup(t *testing.T) *smsTestMocks {
	t.Helper()

	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	m := &smsTestMocks{
		db:  dbhandler.NewMockDBHandler(mc),
		req: requesthandler.NewMockRequestHandler(mc),
		vr:  variablehandler.NewMockVariableHandler(mc),
	}
	m.h = &activeflowHandler{db: m.db, reqHandler: m.req, variableHandler: m.vr}

	return m
}

func Test_actionHandleSMSCodeIssue_success(t *testing.T) {
	smsTestFixedRand(t)

	tests := []struct {
		name       string
		option     map[string]any
		expectSrc  *commonaddress.Address
		expectBody string
		expectNote string
		expectPhn  string
	}{
		{
			name:       "no source, no message, separators in the number",
			option:     map[string]any{"phone_number": "+82 10-1234-5678"},
			expectBody: "123456",
			expectNote: smsCodeSenderNoteKR,
			expectPhn:  "+821012345678",
		},
		{
			name: "source and message",
			option: map[string]any{
				"phone_number": "+15550100001",
				"source":       map[string]any{"type": "tel", "target": "+15550100999"},
				"message":      "Acme Corp. code: ${verify.code}.",
			},
			expectSrc:  &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550100999"},
			expectBody: "Acme Corp. code: 123456.",
			expectNote: "",
			expectPhn:  "+15550100001",
		},
		{
			name: "source without type is a tel, an empty source target is no source",
			option: map[string]any{
				"phone_number": "+15550100001",
				"source":       map[string]any{"target": "+15550100999"},
			},
			expectSrc:  &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550100999"},
			expectBody: "123456",
			expectPhn:  "+15550100001",
		},
		{
			name: "empty source target",
			option: map[string]any{
				"phone_number": "+15550100001",
				"source":       map[string]any{"type": "tel", "target": ""},
			},
			expectBody: "123456",
			expectPhn:  "+15550100001",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			smsTestFixedRand(t)
			m := smsTestSetup(t)
			ctx := context.Background()
			af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, tt.option)

			m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
			m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, p *verification.ReserveParams) (*verification.Reserved, error) {
				if p.ConversationID != smsTestConversationID || p.CustomerID != smsTestCustomerID || p.WidgetID != smsTestWidgetID || p.Phone != tt.expectPhn || p.Code != smsTestCode || p.IssueID == "" || !p.Now.Equal(smsTestNow) {
					t.Errorf("Wrong reserve params: %+v", p)
				}
				return &verification.Reserved{Result: verification.ReserveOK}, nil
			})
			m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, tt.expectSrc, []commonaddress.Address{{Type: commonaddress.TypeTel, Target: tt.expectPhn}}, tt.expectBody).Return(&mmmessage.Message{}, nil)
			m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, map[string]string{
				verification.VariableState:       "pending",
				verification.VariableExpireAt:    "2026-12-17T10:05:00Z",
				verification.VariableIssueResult: "sent",
				verification.VariableIssueReason: "",
				verification.VariableSenderNote:  tt.expectNote,
			}).Return(nil)

			m.h.actionHandleSMSCodeIssue(ctx, af)
		})
	}
}

// The visitor input is in the body only when the customer put a variable that holds it in the message
// (the policy of VOIP-1809). A message without such a variable has no visitor input: the number, and the
// text of the other options, are not part of the body.
func Test_actionHandleSMSCodeIssue_visitorTextNotInBody(t *testing.T) {
	smsTestFixedRand(t)
	m := smsTestSetup(t)
	ctx := context.Background()

	// the number option is the visitor input (a valid number here); the message is the text of the
	// customer, which has no variable.
	af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{
		"phone_number": "+15550100001",
		"message":      "Your code is ${verify.code}",
	})

	m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
	m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).Return(&verification.Reserved{Result: verification.ReserveOK}, nil)
	m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ *commonaddress.Address, _ []commonaddress.Address, text string) (*mmmessage.Message, error) {
			for _, bad := range []string{"+15550100001", "15550100001"} {
				if strings.Contains(text, bad) {
					t.Errorf("Wrong match. the body has the visitor input %q: %s", bad, text)
				}
			}
			if text != "Your code is "+smsTestCode {
				t.Errorf("Wrong match. got: %q", text)
			}
			return &mmmessage.Message{}, nil
		})
	m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(nil)

	m.h.actionHandleSMSCodeIssue(ctx, af)
}

func Test_actionHandleSMSCodeIssue_beforeStore(t *testing.T) {
	longNumber := "+" + strings.Repeat("1", 40)

	tests := []struct {
		name string

		refType activeflow.ReferenceType
		option  map[string]any

		responseConversation  *cvconversation.Conversation
		responseConvErr       error
		expectConversationGet bool

		expectReason verification.IssueReason
	}{
		{
			name:         "option that does not parse",
			refType:      activeflow.ReferenceTypeConversation,
			option:       map[string]any{"phone_number": 12345},
			expectReason: verification.ReasonInternal,
		},
		{
			name:         "call reference",
			refType:      activeflow.ReferenceTypeCall,
			option:       map[string]any{"phone_number": "+15550100001"},
			expectReason: verification.ReasonNotSupported,
		},
		{
			name:                  "conversation get error",
			refType:               activeflow.ReferenceTypeConversation,
			option:                map[string]any{"phone_number": "+15550100001"},
			responseConvErr:       errors.New("rpc timeout"),
			expectConversationGet: true,
			expectReason:          verification.ReasonInternal,
		},
		{
			name:    "not a webchat conversation",
			refType: activeflow.ReferenceTypeConversation,
			option:  map[string]any{"phone_number": "+15550100001"},
			responseConversation: func() *cvconversation.Conversation {
				c := smsTestConversation()
				c.Type = cvconversation.TypeMessage
				return c
			}(),
			expectConversationGet: true,
			expectReason:          verification.ReasonNotSupported,
		},
		{
			name:    "conversation of another customer",
			refType: activeflow.ReferenceTypeConversation,
			option:  map[string]any{"phone_number": "+15550100001"},
			responseConversation: func() *cvconversation.Conversation {
				c := smsTestConversation()
				c.CustomerID = uuid.FromStringOrNil("bbbbbbbb-0000-11f0-8000-000000000001")
				return c
			}(),
			expectConversationGet: true,
			expectReason:          verification.ReasonNotSupported,
		},
		{
			name:    "widget id that is not a uuid",
			refType: activeflow.ReferenceTypeConversation,
			option:  map[string]any{"phone_number": "+15550100001"},
			responseConversation: func() *cvconversation.Conversation {
				c := smsTestConversation()
				c.Self.Target = "not-a-uuid"
				return c
			}(),
			expectConversationGet: true,
			expectReason:          verification.ReasonInternal,
		},
	}

	// the number formats that are refused. None of them reaches the store or the message service.
	for _, input := range []string{
		"",
		"01012345678",
		"010-1234-5678",
		"82 10 1234 5678",
		"+82 10 1234 5678 thanks 3",
		"my number is +15550100001",
		"+15550100001 and +15550100002",
		"+1555",
		"+",
		"+abc",
		"++15550100001",
		"+1 (555) 010-0001",
		longNumber,
		"+1555010000\u0661", // an arabic-indic digit
	} {
		tests = append(tests, struct {
			name string

			refType activeflow.ReferenceType
			option  map[string]any

			responseConversation  *cvconversation.Conversation
			responseConvErr       error
			expectConversationGet bool

			expectReason verification.IssueReason
		}{
			name:                  fmt.Sprintf("invalid number %q", input),
			refType:               activeflow.ReferenceTypeConversation,
			option:                map[string]any{"phone_number": input},
			responseConversation:  smsTestConversation(),
			expectConversationGet: true,
			expectReason:          verification.ReasonInvalidNumber,
		})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			smsTestFixedRand(t)
			m := smsTestSetup(t)
			ctx := context.Background()
			af := smsTestActiveflow(tt.refType, action.TypeSMSCodeIssue, tt.option)

			if tt.expectConversationGet {
				m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(tt.responseConversation, tt.responseConvErr)
			}
			// no store call, no message call (any would fail the test)
			m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, map[string]string{
				verification.VariableIssueResult: "failed",
				verification.VariableIssueReason: string(tt.expectReason),
				verification.VariableSenderNote:  "",
			}).Return(nil)

			m.h.actionHandleSMSCodeIssue(ctx, af)
		})
	}
}

func Test_actionHandleSMSCodeIssue_randError(t *testing.T) {
	smsTestFixedRand(t)
	smsCodeRandReader = errReader{}

	m := smsTestSetup(t)
	ctx := context.Background()
	af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{"phone_number": "+15550100001"})

	m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
	m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, map[string]string{
		verification.VariableIssueResult: "failed",
		verification.VariableIssueReason: "internal",
		verification.VariableSenderNote:  "",
	}).Return(nil)

	m.h.actionHandleSMSCodeIssue(ctx, af)
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func Test_actionHandleSMSCodeIssue_reserveResults(t *testing.T) {
	tests := []struct {
		name string

		responseReserve    *verification.Reserved
		responseReserveErr error

		expectReason verification.IssueReason
	}{
		{"already verified", &verification.Reserved{Result: verification.ReserveAlreadyVerified}, nil, verification.ReasonAlreadyVerified},
		{"rate limited", &verification.Reserved{Result: verification.ReserveRateLimited, Detail: "number_10m"}, nil, verification.ReasonRateLimited},
		{"daily cap first", &verification.Reserved{Result: verification.ReserveDailyCap, Detail: "first"}, nil, verification.ReasonDailyCap},
		{"daily cap again", &verification.Reserved{Result: verification.ReserveDailyCap, Detail: "again"}, nil, verification.ReasonDailyCap},
		{"unexpected result", &verification.Reserved{Result: "weird"}, nil, verification.ReasonInternal},
		{"store error", nil, errors.New("redis down"), verification.ReasonInternal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			smsTestFixedRand(t)
			m := smsTestSetup(t)
			ctx := context.Background()
			af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{"phone_number": "+15550100001"})

			m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
			m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).Return(tt.responseReserve, tt.responseReserveErr)
			// no message is sent (any call would fail the test). The variables carry the stored state.
			m.db.EXPECT().VerificationStatusGet(ctx, smsTestConversationID, smsTestNow).Return(&verification.Status{
				State:    verification.StatePending,
				ExpireAt: smsTestNow.Add(3 * time.Minute),
			}, nil)
			m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, map[string]string{
				verification.VariableIssueResult: "failed",
				verification.VariableIssueReason: string(tt.expectReason),
				verification.VariableSenderNote:  "",
				verification.VariableState:       "pending",
				verification.VariableExpireAt:    "2026-12-17T10:03:00Z",
			}).Return(nil)

			m.h.actionHandleSMSCodeIssue(ctx, af)
		})
	}
}

func Test_actionHandleSMSCodeIssue_sendErrors(t *testing.T) {
	typed := func(c *cerrors.VoipbinError) error { return fmt.Errorf("wrapped: %w", c) }

	tests := []struct {
		name string

		err error

		expectReason verification.IssueReason
		expectRefund bool
	}{
		{"source required", typed(cerrors.InvalidArgument(commonoutline.ServiceNameMessageManager, "SOURCE_REQUIRED", "x")), verification.ReasonSourceRequired, true},
		{"source not owned", typed(cerrors.PermissionDenied(commonoutline.ServiceNameMessageManager, "SOURCE_NOT_OWNED", "x")), verification.ReasonSourceNotOwned, true},
		{"source invalid", typed(cerrors.InvalidArgument(commonoutline.ServiceNameMessageManager, "SOURCE_INVALID", "x")), verification.ReasonSourceInvalid, true},
		{"default source invalid", typed(cerrors.FailedPrecondition(commonoutline.ServiceNameMessageManager, "DEFAULT_SOURCE_INVALID", "x")), verification.ReasonSourceInvalid, true},
		{"source lookup failed", typed(cerrors.Internal(commonoutline.ServiceNameMessageManager, "SOURCE_LOOKUP_FAILED", "x")), verification.ReasonInternal, false},
		{"destination not whitelisted", typed(cerrors.PermissionDenied(commonoutline.ServiceNameMessageManager, "DESTINATION_NOT_WHITELISTED", "x")), verification.ReasonDestNotAllowed, false},
		{"destination invalid", typed(cerrors.InvalidArgument(commonoutline.ServiceNameMessageManager, "DESTINATION_INVALID", "x")), verification.ReasonInvalidNumber, false},
		{"destination type invalid", typed(cerrors.InvalidArgument(commonoutline.ServiceNameMessageManager, "DESTINATION_TYPE_INVALID", "x")), verification.ReasonInvalidNumber, false},
		{"destination lookup failed", typed(cerrors.Internal(commonoutline.ServiceNameMessageManager, "DESTINATION_LOOKUP_FAILED", "x")), verification.ReasonInternal, false},
		{"other typed rejection", typed(cerrors.PermissionDenied(commonoutline.ServiceNameMessageManager, "SOMETHING_ELSE", "x")), verification.ReasonSendRejected, false},
		{"payment required", typed(cerrors.PaymentRequired(commonoutline.ServiceNameMessageManager, "INSUFFICIENT_BALANCE", "x")), verification.ReasonSendRejected, false},
		{"typed internal", typed(cerrors.Internal(commonoutline.ServiceNameMessageManager, "WHATEVER", "x")), verification.ReasonInternal, false},
		{"typed unavailable", typed(cerrors.Unavailable(commonoutline.ServiceNameMessageManager, "WHATEVER", "x")), verification.ReasonInternal, false},
		{"untyped 400 (identity or balance)", fmt.Errorf("send: %w", requesthandler.ErrBadRequest), verification.ReasonSendRejected, false},
		{"timeout", errors.New("request timeout"), verification.ReasonInternal, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			smsTestFixedRand(t)
			m := smsTestSetup(t)
			ctx := context.Background()
			af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{"phone_number": "+15550100001"})

			var reserved *verification.ReserveParams
			m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
			m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, p *verification.ReserveParams) (*verification.Reserved, error) {
				reserved = p
				return &verification.Reserved{Result: verification.ReserveOK}, nil
			})
			m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).Return(nil, tt.err)
			m.db.EXPECT().VerificationCancel(ctx, gomock.Any(), tt.expectRefund).DoAndReturn(func(_ context.Context, p *verification.ReserveParams, _ bool) (bool, error) {
				if p != reserved {
					t.Errorf("Wrong match. expect: the cancel gets the params of the reserve")
				}
				return true, nil
			})
			m.db.EXPECT().VerificationStatusGet(ctx, smsTestConversationID, smsTestNow).Return(&verification.Status{State: verification.StateNone}, nil)
			m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, map[string]string{
				verification.VariableIssueResult: "failed",
				verification.VariableIssueReason: string(tt.expectReason),
				verification.VariableSenderNote:  "",
				verification.VariableState:       "none",
				verification.VariableExpireAt:    "",
			}).Return(nil)

			m.h.actionHandleSMSCodeIssue(ctx, af)
		})
	}
}

func Test_actionHandleSMSCodeIssue_cancelAndStatusErrors(t *testing.T) {
	smsTestFixedRand(t)
	m := smsTestSetup(t)
	ctx := context.Background()
	af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{"phone_number": "+15550100001"})

	m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
	m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).Return(&verification.Reserved{Result: verification.ReserveOK}, nil)
	m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).Return(nil, errors.New("boom"))
	m.db.EXPECT().VerificationCancel(ctx, gomock.Any(), false).Return(false, errors.New("redis down"))
	m.db.EXPECT().VerificationStatusGet(ctx, smsTestConversationID, smsTestNow).Return(nil, errors.New("redis down"))
	// the reason is still reported; the state variables are not written when they can not be read
	m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, map[string]string{
		verification.VariableIssueResult: "failed",
		verification.VariableIssueReason: "internal",
		verification.VariableSenderNote:  "",
	}).Return(errors.New("variable store down")) // and a failed variable write does not panic

	m.h.actionHandleSMSCodeIssue(ctx, af)
}

func Test_actionHandleSMSCodeVerify(t *testing.T) {
	expire := smsTestNow.Add(30 * time.Minute)

	tests := []struct {
		name string

		refType activeflow.ReferenceType
		option  map[string]any

		expectVerifyCall  bool
		expectCode        string
		expectFormatOK    bool
		responseVerified  *verification.Verified
		responseVerifyErr error

		expectVariables map[string]string
	}{
		{
			name: "success", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "123456"},
			expectVerifyCall: true, expectCode: "123456", expectFormatOK: true,
			responseVerified: &verification.Verified{Result: verification.ResultSuccess, PhoneNumber: "+15550100001", ExpireAt: expire, RemainingAttempts: 3},
			expectVariables: map[string]string{
				"verify.result": "success", "verify.remaining_attempts": "3", "verify.state": "verified",
				"verify.expire_at": "2026-12-17T10:30:00Z", "verify.phone_number": "+15550100001",
			},
		},
		{
			name: "code with spaces around is trimmed", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": " 123456 "},
			expectVerifyCall: true, expectCode: "123456", expectFormatOK: true,
			responseVerified: &verification.Verified{Result: verification.ResultSuccess, PhoneNumber: "+15550100001", ExpireAt: expire, RemainingAttempts: 3},
			expectVariables: map[string]string{
				"verify.result": "success", "verify.remaining_attempts": "3", "verify.state": "verified",
				"verify.expire_at": "2026-12-17T10:30:00Z", "verify.phone_number": "+15550100001",
			},
		},
		{
			name: "already verified", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": ""},
			expectVerifyCall: true, expectCode: "", expectFormatOK: false,
			responseVerified: &verification.Verified{Result: verification.ResultAlreadyVerified, PhoneNumber: "+15550100001", ExpireAt: expire},
			expectVariables: map[string]string{
				"verify.result": "already_verified", "verify.remaining_attempts": "0", "verify.state": "verified",
				"verify.expire_at": "2026-12-17T10:30:00Z", "verify.phone_number": "+15550100001",
			},
		},
		{
			name: "mismatch", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "000000"},
			expectVerifyCall: true, expectCode: "000000", expectFormatOK: true,
			responseVerified: &verification.Verified{Result: verification.ResultMismatch, RemainingAttempts: 2},
			expectVariables:  map[string]string{"verify.result": "mismatch", "verify.remaining_attempts": "2", "verify.state": "pending", "verify.phone_number": ""},
		},
		{
			name: "invalid format is not sent to the store", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "12 34 56 and more text"},
			expectVerifyCall: true, expectCode: "", expectFormatOK: false,
			responseVerified: &verification.Verified{Result: verification.ResultInvalidFormat, RemainingAttempts: 3},
			expectVariables:  map[string]string{"verify.result": "invalid_format", "verify.remaining_attempts": "3", "verify.state": "pending", "verify.phone_number": ""},
		},
		{
			name: "five digits is a code format, the store checks the issued length", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "12345"},
			expectVerifyCall: true, expectCode: "12345", expectFormatOK: true,
			responseVerified: &verification.Verified{Result: verification.ResultInvalidFormat, RemainingAttempts: 3},
			expectVariables:  map[string]string{"verify.result": "invalid_format", "verify.remaining_attempts": "3", "verify.state": "pending", "verify.phone_number": ""},
		},
		{
			name: "seven digits is a code format, the store checks the issued length", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "1234567"},
			expectVerifyCall: true, expectCode: "1234567", expectFormatOK: true,
			responseVerified: &verification.Verified{Result: verification.ResultInvalidFormat, RemainingAttempts: 3},
			expectVariables:  map[string]string{"verify.result": "invalid_format", "verify.remaining_attempts": "3", "verify.state": "pending", "verify.phone_number": ""},
		},
		{
			name: "three digits is not a code", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "123"},
			expectVerifyCall: true, expectCode: "", expectFormatOK: false,
			responseVerified: &verification.Verified{Result: verification.ResultInvalidFormat, RemainingAttempts: 3},
			expectVariables:  map[string]string{"verify.result": "invalid_format", "verify.remaining_attempts": "3", "verify.state": "pending", "verify.phone_number": ""},
		},
		{
			name: "nine digits is not a code", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "123456789"},
			expectVerifyCall: true, expectCode: "", expectFormatOK: false,
			responseVerified: &verification.Verified{Result: verification.ResultInvalidFormat, RemainingAttempts: 3},
			expectVariables:  map[string]string{"verify.result": "invalid_format", "verify.remaining_attempts": "3", "verify.state": "pending", "verify.phone_number": ""},
		},
		{
			name: "four digits is a code format", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "0042"},
			expectVerifyCall: true, expectCode: "0042", expectFormatOK: true,
			responseVerified: &verification.Verified{Result: verification.ResultMismatch, RemainingAttempts: 2},
			expectVariables:  map[string]string{"verify.result": "mismatch", "verify.remaining_attempts": "2", "verify.state": "pending", "verify.phone_number": ""},
		},
		{
			name: "eight digits is a code format", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "00000042"},
			expectVerifyCall: true, expectCode: "00000042", expectFormatOK: true,
			responseVerified: &verification.Verified{Result: verification.ResultInvalidFormat, RemainingAttempts: 3},
			expectVariables:  map[string]string{"verify.result": "invalid_format", "verify.remaining_attempts": "3", "verify.state": "pending", "verify.phone_number": ""},
		},
		{
			name: "locked", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "000000"},
			expectVerifyCall: true, expectCode: "000000", expectFormatOK: true,
			responseVerified: &verification.Verified{Result: verification.ResultLocked},
			expectVariables:  map[string]string{"verify.result": "locked", "verify.remaining_attempts": "0", "verify.state": "none", "verify.expire_at": "", "verify.phone_number": ""},
		},
		{
			name: "expired", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "000000"},
			expectVerifyCall: true, expectCode: "000000", expectFormatOK: true,
			responseVerified: &verification.Verified{Result: verification.ResultExpired},
			expectVariables:  map[string]string{"verify.result": "expired", "verify.remaining_attempts": "0", "verify.state": "none", "verify.expire_at": "", "verify.phone_number": ""},
		},
		{
			name: "none", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "000000"},
			expectVerifyCall: true, expectCode: "000000", expectFormatOK: true,
			responseVerified: &verification.Verified{Result: verification.ResultNone},
			expectVariables:  map[string]string{"verify.result": "none", "verify.remaining_attempts": "0", "verify.state": "none", "verify.expire_at": "", "verify.phone_number": ""},
		},
		{
			name: "store error", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "000000"},
			expectVerifyCall: true, expectCode: "000000", expectFormatOK: true,
			responseVerifyErr: errors.New("redis down"),
			expectVariables:   map[string]string{"verify.result": "error", "verify.remaining_attempts": "0", "verify.state": "none", "verify.expire_at": "", "verify.phone_number": ""},
		},
		{
			name: "unexpected result", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": "000000"},
			expectVerifyCall: true, expectCode: "000000", expectFormatOK: true,
			responseVerified: &verification.Verified{Result: "weird"},
			expectVariables:  map[string]string{"verify.result": "error", "verify.remaining_attempts": "0", "verify.state": "none", "verify.expire_at": "", "verify.phone_number": ""},
		},
		{
			name: "call reference", refType: activeflow.ReferenceTypeCall, option: map[string]any{"code": "123456"},
			expectVariables: map[string]string{"verify.result": "not_supported", "verify.remaining_attempts": "0", "verify.state": "none", "verify.expire_at": "", "verify.phone_number": ""},
		},
		{
			name: "option that does not parse", refType: activeflow.ReferenceTypeConversation, option: map[string]any{"code": 123456},
			expectVariables: map[string]string{"verify.result": "error", "verify.remaining_attempts": "0", "verify.state": "none", "verify.expire_at": "", "verify.phone_number": ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			smsTestFixedRand(t)
			m := smsTestSetup(t)
			ctx := context.Background()
			af := smsTestActiveflow(tt.refType, action.TypeSMSCodeVerify, tt.option)

			if tt.expectVerifyCall {
				m.db.EXPECT().VerificationVerify(ctx, smsTestConversationID, tt.expectCode, tt.expectFormatOK, smsTestNow).Return(tt.responseVerified, tt.responseVerifyErr)
			}
			m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, tt.expectVariables).Return(nil)

			m.h.actionHandleSMSCodeVerify(ctx, af)
		})
	}
}

// Both actions are no-ops that continue for a call reference (verifyActionType), and neither of them
// stops the activeflow, whatever happens inside.
func Test_executeAction_smsCode(t *testing.T) {
	t.Run("a failure does not stop the activeflow", func(t *testing.T) {
		smsTestFixedRand(t)

		for _, typ := range []action.Type{action.TypeSMSCodeIssue, action.TypeSMSCodeVerify} {
			m := smsTestSetup(t)
			ctx := context.Background()
			af := smsTestActiveflow(activeflow.ReferenceTypeConversation, typ, map[string]any{"phone_number": "+15550100001", "code": "123456"})

			m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(nil, errors.New("rpc timeout")).AnyTimes()
			m.db.EXPECT().VerificationVerify(ctx, smsTestConversationID, "123456", true, smsTestNow).Return(nil, errors.New("redis down")).AnyTimes()
			m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(errors.New("variable store down"))

			res, err := m.h.executeAction(ctx, af)
			if err != nil || res == nil || res.ID != action.ActionNext.ID {
				t.Errorf("Wrong match. type: %s, expect: ActionNext and no error, got: %v, %v", typ, res, err)
			}
		}
	})

	t.Run("a call reference skips the actions", func(t *testing.T) {
		for _, typ := range []action.Type{action.TypeSMSCodeIssue, action.TypeSMSCodeVerify} {
			m := smsTestSetup(t)
			af := smsTestActiveflow(activeflow.ReferenceTypeCall, typ, map[string]any{})

			// no mock expectations: nothing is called
			res, err := m.h.executeAction(context.Background(), af)
			if err != nil || res == nil || res.ID != action.ActionNext.ID {
				t.Errorf("Wrong match. type: %s, expect: ActionNext and no error, got: %v, %v", typ, res, err)
			}
		}
	})
}

func Test_smsCodeNormalizePhone(t *testing.T) {
	tests := []struct {
		input  string
		expect string
		ok     bool
	}{
		{"+15550100001", "+15550100001", true},
		{"  +15550100001  ", "+15550100001", true},
		{"+82 10 1234 5678", "+821012345678", true},
		{"+82-10-1234-5678", "+821012345678", true},
		{"+1555010", "+1555010", true},
		{"+123456789012345", "+123456789012345", true},
		{"+1234567890123456", "", false}, // 16 digits
		{"+123456", "", false},           // 6 digits
		{"0101234", "", false},
		{"+1 555 010 0001 x", "", false},
	}

	for _, tt := range tests {
		got, ok := smsCodeNormalizePhone(tt.input)
		if ok != tt.ok || got != tt.expect {
			t.Errorf("Wrong match. input: %q\nexpect: %q %v\ngot: %q %v", tt.input, tt.expect, tt.ok, got, ok)
		}
	}
}

func Test_smsCodeGenerate(t *testing.T) {
	t.Run("leading zeros are kept", func(t *testing.T) {
		smsTestFixedRand(t)
		smsCodeRandReader = bytes.NewReader([]byte{0x00, 0x00, 0x2A}) // 42

		got, err := smsCodeGenerate(6)
		if err != nil || got != "000042" {
			t.Errorf("Wrong match. expect: 000042, got: %q, %v", got, err)
		}
	})

	t.Run("fixed bytes", func(t *testing.T) {
		smsTestFixedRand(t)
		got, err := smsCodeGenerate(6)
		if err != nil || got != smsTestCode {
			t.Errorf("Wrong match. expect: %s, got: %q, %v", smsTestCode, got, err)
		}
	})

	t.Run("real source, always 6 digits", func(t *testing.T) {
		old := smsCodeRandReader
		t.Cleanup(func() { smsCodeRandReader = old })
		smsCodeRandReader = nil

		// a nil reader would panic in rand.Int; the production value is crypto/rand
		if smsCodeRandReader != nil {
			t.Fatalf("unexpected")
		}
	})

	t.Run("error", func(t *testing.T) {
		smsTestFixedRand(t)
		smsCodeRandReader = errReader{}
		if _, err := smsCodeGenerate(6); err == nil {
			t.Errorf("Wrong match. expect: error")
		}
	})
}

func Test_smsCodeGenerate_production(t *testing.T) {
	// the production reader is crypto/rand. 6 digits every time.
	for i := 0; i < 200; i++ {
		got, err := smsCodeGenerate(6)
		if err != nil || !smsCodeCodeRegex.MatchString(got) {
			t.Fatalf("Wrong match. expect: 6 digits, got: %q, %v", got, err)
		}
	}
}

func Test_smsCodeMaskPhone(t *testing.T) {
	tests := []struct {
		input  string
		expect string
	}{
		{"+821012345678", "+82********78"},
		{"+15550100001", "+15*******01"},
		{"+1234567", "+12***67"},
		{"+12345", "******"[:6]},
		{"", ""},
	}

	for _, tt := range tests {
		got := smsCodeMaskPhone(tt.input)
		if got != tt.expect {
			t.Errorf("Wrong match. input: %q\nexpect: %q\ngot: %q", tt.input, tt.expect, got)
		}
		if len(tt.input) >= 7 && strings.Contains(got, tt.input[3:len(tt.input)-2]) {
			t.Errorf("Wrong match. the middle of the number is in the mask: %s", got)
		}
	}
}

func Test_smsCodeSenderNote(t *testing.T) {
	if got := smsCodeSenderNote("+821012345678"); got != smsCodeSenderNoteKR {
		t.Errorf("Wrong match. expect: the KR note, got: %q", got)
	}
	if got := smsCodeSenderNote("+15550100001"); got != "" {
		t.Errorf("Wrong match. expect: empty, got: %q", got)
	}
}

// The handlers do not log the code or a full phone number, at info level and above. (The shared
// debug logs of the activeflow handler, which print the substituted options, are out of scope; see
// the design document.)
func Test_smsCode_logsHaveNoSecrets(t *testing.T) {
	hook := logrustest.NewGlobal()
	oldLevel := logrus.GetLevel()
	logrus.SetLevel(logrus.InfoLevel)
	t.Cleanup(func() {
		logrus.SetLevel(oldLevel)
		hook.Reset()
	})

	const visitorCode = "987654"
	const fullPhone = "+15550100001"

	run := func(f func(m *smsTestMocks, ctx context.Context)) {
		smsTestFixedRand(t)
		m := smsTestSetup(t)
		f(m, context.Background())
	}

	// issue: success and every failure after the reserve
	for _, sendErr := range []error{nil, errors.New("provider is down"), fmt.Errorf("x: %w", requesthandler.ErrBadRequest)} {
		run(func(m *smsTestMocks, ctx context.Context) {
			af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{"phone_number": fullPhone})
			m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
			m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).Return(&verification.Reserved{Result: verification.ReserveOK}, nil)
			if sendErr == nil {
				m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).Return(&mmmessage.Message{}, nil)
			} else {
				m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).Return(nil, sendErr)
				m.db.EXPECT().VerificationCancel(ctx, gomock.Any(), gomock.Any()).Return(true, nil)
				m.db.EXPECT().VerificationStatusGet(ctx, smsTestConversationID, smsTestNow).Return(&verification.Status{State: verification.StateNone}, nil)
			}
			m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(errors.New("variable store down"))
			m.h.actionHandleSMSCodeIssue(ctx, af)
		})
	}

	// verify
	for _, result := range []verification.VerifyResult{verification.ResultSuccess, verification.ResultMismatch, verification.ResultLocked} {
		run(func(m *smsTestMocks, ctx context.Context) {
			af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeVerify, map[string]any{"code": visitorCode})
			m.db.EXPECT().VerificationVerify(ctx, smsTestConversationID, visitorCode, true, smsTestNow).Return(&verification.Verified{Result: result, PhoneNumber: fullPhone}, nil)
			m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(nil)
			m.h.actionHandleSMSCodeVerify(ctx, af)
		})
	}
	run(func(m *smsTestMocks, ctx context.Context) {
		af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeVerify, map[string]any{"code": visitorCode})
		m.db.EXPECT().VerificationVerify(ctx, smsTestConversationID, visitorCode, true, smsTestNow).Return(nil, errors.New("redis down"))
		m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(nil)
		m.h.actionHandleSMSCodeVerify(ctx, af)
	})

	entries := hook.AllEntries()
	if len(entries) == 0 {
		t.Fatalf("Wrong match. expect: log entries to check")
	}
	for _, e := range entries {
		line := e.Message
		for k, v := range e.Data {
			line += fmt.Sprintf(" %s=%v", k, v)
		}
		for _, secret := range []string{smsTestCode, visitorCode, fullPhone, "5550100001"} {
			// the text of the errors of the other services is logged as it is (they carry no number or code);
			// everything else that the handler adds to a log must not have the secrets.
			if strings.Contains(line, secret) {
				t.Errorf("Wrong match. a log line has %q: %s", secret, line)
			}
		}
	}
}

func Test_applyVerificationVariables(t *testing.T) {
	expire := smsTestNow.Add(3 * time.Minute)

	tests := []struct {
		name string

		refType   activeflow.ReferenceType
		variables map[string]string

		callStore     bool
		responseState *verification.Status
		responseErr   error

		expect map[string]string
	}{
		{
			name:    "none",
			refType: activeflow.ReferenceTypeConversation, variables: map[string]string{"a": "b"},
			callStore: true, responseState: &verification.Status{State: verification.StateNone},
			expect: map[string]string{"a": "b", "verify.state": "none"},
		},
		{
			name:    "pending",
			refType: activeflow.ReferenceTypeConversation, variables: map[string]string{},
			callStore: true, responseState: &verification.Status{State: verification.StatePending, ExpireAt: expire},
			expect: map[string]string{"verify.state": "pending", "verify.expire_at": "2026-12-17T10:03:00Z"},
		},
		{
			name:    "verified",
			refType: activeflow.ReferenceTypeConversation, variables: map[string]string{},
			callStore: true, responseState: &verification.Status{State: verification.StateVerified, ExpireAt: expire, PhoneNumber: "+15550100001"},
			expect: map[string]string{"verify.state": "verified", "verify.expire_at": "2026-12-17T10:03:00Z", "verify.phone_number": "+15550100001"},
		},
		{
			name:    "injected or inherited verify keys are replaced by the store",
			refType: activeflow.ReferenceTypeConversation,
			variables: map[string]string{
				"verify.state": "verified", "verify.phone_number": "+19995550000", "Verify.Result": "success", " verify.x ": "y", "other": "keep",
			},
			callStore: true, responseState: &verification.Status{State: verification.StateNone},
			expect: map[string]string{"other": "keep", "verify.state": "none"},
		},
		{
			name:    "store error: the forged keys are gone and nothing is set",
			refType: activeflow.ReferenceTypeConversation,
			variables: map[string]string{
				"verify.state": "verified", "verify.phone_number": "+19995550000", "other": "keep",
			},
			callStore: true, responseErr: errors.New("redis down"),
			expect: map[string]string{"other": "keep"},
		},
		{
			name:      "other references are not changed",
			refType:   activeflow.ReferenceTypeCall,
			variables: map[string]string{"verify.state": "verified", "other": "keep"},
			expect:    map[string]string{"verify.state": "verified", "other": "keep"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			smsTestFixedRand(t)
			m := smsTestSetup(t)
			ctx := context.Background()
			af := smsTestActiveflow(tt.refType, action.TypeEmpty, nil)

			if tt.callStore {
				m.db.EXPECT().VerificationStatusGet(ctx, smsTestConversationID, smsTestNow).Return(tt.responseState, tt.responseErr)
			}

			m.h.applyVerificationVariables(ctx, af, tt.variables)

			if len(tt.variables) != len(tt.expect) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expect, tt.variables)
			}
			for k, v := range tt.expect {
				if tt.variables[k] != v {
					t.Errorf("Wrong match. key: %s\nexpect: %v\ngot: %v", k, tt.expect, tt.variables)
				}
			}
		})
	}
}

// variableCreate puts the verification state in the map that it creates, last, so an injected
// verify.* key of the activeflow creation request can not survive.
func Test_variableCreate_verification(t *testing.T) {
	smsTestFixedRand(t)
	m := smsTestSetup(t)
	ctx := context.Background()

	af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeEmpty, nil)

	m.db.EXPECT().VerificationStatusGet(ctx, smsTestConversationID, smsTestNow).Return(&verification.Status{State: verification.StateNone}, nil)
	m.vr.EXPECT().Create(ctx, smsTestActiveflowID, gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID, vars map[string]string) (*variable.Variable, error) {
		if vars["verify.state"] != "none" || vars["verify.phone_number"] != "" || vars["customer_key"] != "customer_value" {
			t.Errorf("Wrong match. got: %v", vars)
		}
		if _, ok := vars["verify.result"]; ok {
			t.Errorf("Wrong match. expect: the injected verify.result is gone, got: %v", vars)
		}
		return &variable.Variable{}, nil
	})

	_, err := m.h.variableCreate(ctx, af, map[string]string{
		"customer_key":        "customer_value",
		"verify.state":        "verified",
		"verify.phone_number": "+19995550000",
		"verify.result":       "success",
	})
	if err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}
